"""Original-ID financial checks for funded hot lanes and an ordinary control wallet."""
from collections import Counter, defaultdict
import hashlib
import json

from common import REQUEST, require, strict_json, valid_number

MAX_QUOTA = 2 ** 53 - 1


def integer(value, minimum=0, maximum=MAX_QUOTA):
    require(type(value) is int and minimum <= value <= maximum, "invalid bounded financial integer")
    return value


def indexed(rows, fields=("request_id",)):
    result = {}
    for row in rows:
        key = tuple(row[field] for field in fields)
        require(key not in result, "duplicate immutable identity: " + repr(key))
        result[key] = row
    return result


def digest(values):
    return hashlib.sha256(json.dumps(values, ensure_ascii=False, separators=(",", ":")).encode()).hexdigest()


def verify_projection(owners, data, context):
    expected = {key: row for key, row in owners.items() if row["state"] in ("settled", "lane_settled_v1")}
    events, applied, current = (indexed(data[name]) for name in ("outbox", "pg-applied", "ch-current"))
    deliveries = indexed(data["deliveries"])
    for name, rows in (("outbox", events), ("PG applied", applied), ("ClickHouse current", current), ("delivery ACK", deliveries)):
        require(rows.keys() == expected.keys(), name + " IDs differ from all genuine settled owners")
    require(data["ch-conflicts"] == [], "ClickHouse retains conflicting original tuples")
    require(data["sinks"] == [{"sink_id": context["sink_id"], "destination_hash": digest([
        context["endpoint"], context["database"], context["table"], context["namespace"]])}], "analytical destination changed")
    buckets, wire = defaultdict(lambda: [0, 0]), {}
    for key, owner in expected.items():
        event = events[key]
        for field in ("request_id", "user_id", "token_id", "source", "actual_quota"):
            require(type(event[field]) is type(owner[field]) and event[field] == owner[field],
                    "outbox tuple differs from its original owner: " + key[0])
        require(event["version"] == 1 and type(event["version"]) is int, "invalid projection version")
        settled_at = integer(event["settled_at"], 1)
        pg_hash = digest([1, key[0], event["user_id"], event["token_id"], event["source"], event["actual_quota"], settled_at])
        require(event["payload_hash"] == pg_hash and applied[key] == {"request_id": key[0], "payload_hash": pg_hash},
                "PG outbox/applied hash does not bind the complete tuple")
        require(integer(event["delivered_at"], 1) >= settled_at and event["created_at"] == settled_at,
                "PG projection remains pending or changed source time")
        ack = deliveries[key]
        require(ack["sink_id"] == context["sink_id"] and ack["payload_hash"] == pg_hash
                and integer(ack["generation"], 1) > 0 and integer(ack["delivered_at"], 1) >= settled_at
                and ack["delivered_at"] < integer(ack["lease_until"], 1)
                and ack["failure_code"] == "" and integer(ack["retry_after"]) == 0,
                "analytical delivery has no complete original ACK")
        row = {"namespace": context["namespace"], "request_id": key[0], "user_id": event["user_id"],
               "source": event["source"], "actual_quota": event["actual_quota"], "settled_at": settled_at, "version": 1}
        row["payload_hash"] = digest([context["namespace"], key[0], row["user_id"], row["source"], row["actual_quota"], settled_at, 1])
        wire[key] = row
        require(current[key] == row and all(type(current[key][field]) is type(value) for field, value in row.items()),
                "ClickHouse canonical full tuple differs from PG source")
        bucket = (settled_at // 900 * 900, event["user_id"], event["token_id"], event["source"])
        buckets[bucket][0] += 1
        buckets[bucket][1] += event["actual_quota"]
    raw_counts = Counter()
    for row in data["ch-raw"]:
        key = (row["request_id"],)
        require(key in wire and row == wire[key] and all(type(row[field]) is type(value) for field, value in wire[key].items()),
                "ClickHouse raw has an orphan or conflicting replay")
        raw_counts[key] += 1
    require(raw_counts.keys() == expected.keys(), "ClickHouse raw original IDs are incomplete")
    got_buckets = indexed(data["pg-buckets"], ("bucket_start", "user_id", "token_id", "source"))
    require(got_buckets.keys() == buckets.keys(), "PG aggregate bucket identities differ")
    for key, value in buckets.items():
        require([got_buckets[key]["request_count"], got_buckets[key]["total_quota"]] == value,
                "PG aggregate bucket differs from exact-ID recomputation")
    return {"settled_original_ids": len(expected), "clickhouse_raw_rows": sum(raw_counts.values()),
            "identical_replays": sum(raw_counts.values()) - len(expected), "pg_buckets": len(buckets)}


def verify_finances(fixture, clients, mocks, data):
    require(not data["lane-log-pending"], "original lane usage log corrections remain pending after drain")
    owners = indexed(data["owners"])
    grants = indexed(data["grants"], ("lane_id", "funding_epoch"))
    transfers = indexed(data["funding-transfers"], ("lane_id", "funding_epoch"))
    returns = indexed([*data["returns"], *data["used-returns"]], ("lane_id", "funding_epoch"))
    settlements, cancellations, usage_evidence = (indexed(data[name]) for name in ("settlements", "cancellations", "usage-evidence"))
    usage = indexed([row for row in data["usage"] if row["type"] == 2])
    client_ids = {key[0]: row for key, row in indexed([row for row in clients if row.get("request_id")]).items()}
    client_markers = {key[0]: row for key, row in indexed(clients, ("fixture_id",)).items()}
    mock_ids = {key[0]: row for key, row in indexed(mocks, ("upstream_attempt_id",)).items()}
    received_arrivals = {row["fixture_id"] for row in mocks}
    expected_quota = integer(fixture["pricing"]["actual_quota"], 1, 2 ** 31 - 1)
    require(expected_quota == 14 and fixture["pricing"]["prompt_tokens"] == 128
            and fixture["pricing"]["completion_tokens"] == 16, "fixture price oracle is not the pinned 128+16*4 at 0.075")
    settled, lane_settled, refunded = {}, {}, {}
    by_user, by_token = Counter(), Counter()
    owner_by_arrival, owner_by_upstream = {}, {}
    ledger_by_request, ledger_by_operation = defaultdict(list), defaultdict(list)
    indexed(data["ledger"], ("ledger_id",))
    for row in data["ledger"]:
        integer(row["operation_id"], 1)
        require(type(row["delta"]) is int and -MAX_QUOTA <= row["delta"] <= MAX_QUOTA and row["account"] == "paid",
                "paid-only fixture acquired a foreign funding component")
        require(integer(row["balance_after"]) - integer(row["balance_before"]) == row["delta"], "ledger transition does not conserve")
        ledger_by_operation[row["operation_id"]].append(row)
        if row.get("request_id"):
            ledger_by_request[row["request_id"]].append(row)
    for key, owner in owners.items():
        rid = key[0]
        require(isinstance(rid, str) and REQUEST.fullmatch(rid), "invalid original owner ID")
        log = usage.get(key)
        client = client_ids.get(rid)
        if client is None and log:
            upstream = mock_ids.get(log["upstream_request_id"])
            client = client_markers.get(upstream["fixture_id"]) if upstream else None
        require(client is not None, "financial owner cannot be tied to an original arrival: " + rid)
        require(not client.get("request_id") or client["request_id"] == rid,
                "financial owner conflicts with the known original client request ID")
        require(client["fixture_id"] not in owner_by_arrival,
                "one original arrival was assigned multiple financial owners")
        owner_by_arrival[client["fixture_id"]] = rid
        identity = fixture["keys"][client["account"]]
        require(owner["user_id"] == identity["user_id"] and owner["token_id"] == identity["token_id"],
                "owner switched original account or Key")
        path = identity["billing_path"]
        source = "lane_paid_v1" if path == "funded_lane" else "wallet"
        require(owner["source"] == source, "actual financial owner bypassed the declared billing path")
        terminal = owner["state"] in ("lane_settled_v1", "settled")
        require(terminal or owner["state"] in ("lane_refunded_v1", "refunded", "released"),
                "owner remains financially unresolved after drain: " + rid)
        require(owner["next_retry_at"] == 0 and owner["settlement_log_retry_at"] == 0, "owner retains deferred recovery work")
        actual = integer(owner["actual_quota"], 0, 2 ** 31 - 1)
        if terminal:
            require(actual == expected_quota and log is not None, "settled owner lacks exact independently priced usage")
            require(all(log[field] == expected for field, expected in (("user_id", owner["user_id"]),
                ("token_id", owner["token_id"]), ("channel_id", fixture["channel_id"]), ("quota", actual),
                ("prompt_tokens", 128), ("completion_tokens", 16))), "usage log changed original identity or quota")
            upstream = mock_ids.get(log["upstream_request_id"])
            require(upstream and upstream["fixture_id"] == client["fixture_id"] and upstream["terminal"] is True,
                    "financial usage does not match the actual upstream attempt")
            require(upstream["upstream_attempt_id"] not in owner_by_upstream,
                    "one actual upstream attempt was charged by multiple financial owners")
            owner_by_upstream[upstream["upstream_attempt_id"]] = rid
            require(integer(client["requested_max_tokens"], 1, 2 ** 31 - 1)
                    == integer(upstream["requested_max_tokens"], 1, 2 ** 31 - 1)
                    == integer(identity["max_tokens"], 1, 2 ** 31 - 1),
                    "actual upstream output limit differs from the original client and fixture")
            if client["outcome"] == "success":
                require(log["upstream_request_id"] == client["upstream_attempt_id"], "billed a different successful upstream attempt")
            settled[key] = owner
            by_user[owner["user_id"]] += actual
            by_token[owner["token_id"]] += actual
        else:
            require(actual == 0 and log is None and client["outcome"] != "success", "refunded owner contradicts terminal usage")
            refunded[key] = owner
        if source == "lane_paid_v1":
            grant_key = (owner["lane_id_v1"], owner["lane_epoch_v1"])
            grant = grants.get(grant_key)
            require(grant is not None and owner["lane_generation_v1"] == grant["holder_generation"]
                    and all(owner[field] == grant[field] for field in ("user_id", "token_id", "token_fingerprint")),
                    "lane owner does not belong to its immutable original grant")
            require(all(owner[owner_field] == grant[grant_field] == identity[grant_field]
                for owner_field, grant_field in (("lane_token_revision_v1", "token_revision"),
                    ("lane_user_auth_version_v1", "user_auth_version"), ("lane_user_revision_v1", "user_revision"))),
                "lane owner changed its original authorization revision")
            require(not ledger_by_request[rid], "lane request acquired a per-request root wallet ledger mutation")
            require(owner["bonus"] == 0 and owner["reward"] == 0 and owner["paid"] == owner["source_held"]
                    == owner["token_held"] == owner["pre_consumed"] and integer(owner["paid"], 1) >= actual,
                    "lane owner original paid/Key reservation changed")
            if terminal:
                lane_settled[key] = owner
                quote = strict_json(owner["lane_quote_v1"]) if isinstance(owner["lane_quote_v1"], str) else owner["lane_quote_v1"]
                outbound = quote["outbound_digest"]
                require(isinstance(outbound, list) and len(outbound) == 32
                        and all(type(value) is int and 0 <= value <= 255 for value in outbound),
                        "lane frozen quote has no exact outbound body digest")
                require(bytes(outbound).hex() == upstream["request_body_sha256"]
                        and quote["output_limit"] == client["requested_max_tokens"],
                        "actual upstream body or output limit differs from the original frozen quote")
                event, evidence = settlements.get(key), usage_evidence.get(key)
                require(event is not None and evidence is not None and key not in cancellations, "lane settlement lacks durable owner/usage/event chain")
                require(all(event[field] == expected for field, expected in (("lane_id", grant_key[0]), ("funding_epoch", grant_key[1]),
                    ("holder_generation", grant["holder_generation"]), ("user_id", owner["user_id"]), ("token_id", owner["token_id"]),
                    ("channel_id", fixture["channel_id"]), ("actual_quota", actual), ("reserved_quota", owner["source_held"]),
                    ("prompt_tokens", 128), ("completion_tokens", 16), ("total_tokens", 144))), "lane event tuple differs from original usage")
                require(evidence["review_reason"] == "" and evidence["rounded_quota_decimal"] == str(actual)
                        and evidence["quote_digest"] == event["quote_digest"]
                        and evidence["reserved_quota"] == event["reserved_quota"], "durable evidence changed frozen quote or rounded charge")
                require(event["paid_available_after"] == event["paid_available_before"] + event["reserved_quota"] - actual
                        and event["key_available_after"] == event["key_available_before"] + event["reserved_quota"] - actual
                        and event["held_after"] == event["held_before"] - event["reserved_quota"]
                        and event["spent_after"] == event["spent_before"] + actual
                        and event["open_after"] == event["open_before"] - 1, "lane event counter transition is not exact")
            else:
                require(client["fixture_id"] not in received_arrivals,
                        "never-dispatched lane cancellation already reached the actual upstream")
                require(key in cancellations and key not in settlements and key not in usage_evidence,
                        "lane refund lacks original never-dispatched cancellation")
        else:
            rows = ledger_by_request[rid]
            require(rows and all(row["user_id"] == owner["user_id"] and row["reference_type"] == "relay"
                    and row["reference_id"] == rid for row in rows) and sum(row["delta"] for row in rows) == -actual,
                    "ordinary control per-ID ledger does not reconcile")
    require(usage.keys() == settled.keys() and settlements.keys() == lane_settled.keys()
            and usage_evidence.keys() == lane_settled.keys(), "durable usage or lane events contain orphan IDs")
    require(cancellations.keys() == {key for key, row in refunded.items() if row["source"] == "lane_paid_v1"},
            "cancellation IDs differ from refunded lane owners")
    lane_applied = indexed(data["lane-applied"])
    require(lane_applied.keys() == lane_settled.keys() and not data["lane-pending"],
            "lane statistics original IDs are incomplete after drain")
    lane_totals = defaultdict(lambda: [0, 0, 0, 0, 0])
    total_fields = ("lane_id", "funding_epoch", "holder_generation", "user_id", "token_id", "channel_id")
    for key, applied in lane_applied.items():
        event = settlements[key]
        require(all(applied[field] == event[field] for field in (*total_fields, "actual_quota", "prompt_tokens", "completion_tokens", "total_tokens")),
                "lane statistics tuple differs from its exact settlement event")
        total = lane_totals[tuple(applied[field] for field in total_fields)]
        for n, value in enumerate((1, applied["actual_quota"], applied["prompt_tokens"], applied["completion_tokens"], applied["total_tokens"])):
            total[n] += value
    stored_totals = indexed(data["lane-totals"], total_fields)
    require(stored_totals.keys() == lane_totals.keys(), "lane aggregate identities differ from exact applied IDs")
    for key, total in lane_totals.items():
        require([stored_totals[key][field] for field in ("request_count", "total_quota", "prompt_tokens", "completion_tokens", "total_tokens")] == total,
                "lane aggregate counters differ from original-ID recomputation")
    for row in clients:
        if row["outcome"] == "success":
            require((row["request_id"],) in settled, "successful request is missing its settled original owner")
    require(grants and grants.keys() == transfers.keys() == returns.keys(), "all original grants must have one funding and one reconciled close")
    grant_spent = Counter()
    for row in settlements.values():
        grant_spent[(row["lane_id"], row["funding_epoch"])] += row["actual_quota"]
    for key, grant in grants.items():
        for field in ("paid_available", "key_available", "held", "spent", "paid_returned", "key_returned", "paid_budget", "key_budget", "open_requests"):
            integer(grant[field], 0, 2 ** 31 - 1)
        require(grant["paid_available"] + grant["held"] + grant["spent"] + grant["paid_returned"] == grant["paid_budget"]
                and grant["key_available"] + grant["held"] + grant["spent"] + grant["key_returned"] == grant["key_budget"],
                "grant wallet/Key conservation failed")
        require(grant["phase"] == "drained" and grant["held"] == grant["open_requests"] == grant["paid_available"] == grant["key_available"] == 0,
                "grant remains funded or has an unresolved long stream after close")
        require(grant["spent"] == grant_spent[key], "grant spent differs from original settlement IDs")
        transfer, returned = transfers[key], returns[key]
        for receipt in (transfer, returned):
            require(all(receipt[field] == grant[field] for field in ("lane_id", "funding_epoch", "holder_generation", "user_id", "token_id", "token_fingerprint")),
                    "grant allocation/return changed original source or Key")
        require(transfer["transfer_id"] == grant["funding_transfer_id"] == returned["funding_transfer_id"]
                and transfer["amount"] == grant["paid_budget"] == grant["key_budget"]
                and returned["amount"] == grant["paid_returned"] == grant["key_returned"], "grant transfer/return amount differs")
        for receipt, sign in ((transfer, -1), (returned, 1)):
            amount = integer(receipt["amount"])
            require(receipt["paid_after"] - receipt["paid_before"] == sign * amount
                    and receipt["key_remaining_after"] - receipt["key_remaining_before"] == sign * amount,
                    "allocation/return did not change the exact original wallet and Key together")
            ledger = ledger_by_operation[receipt["ledger_operation_id"]] if receipt.get("ledger_operation_id") else []
            require((not ledger and amount == 0) or (len(ledger) == 1 and ledger[0]["user_id"] == grant["user_id"]
                    and ledger[0]["delta"] == sign * amount and ledger[0]["request_id"] == ""),
                    "allocation/return has no exact original root ledger receipt")
    users_before, users_after = (indexed(data[name], ("id",)) for name in ("wallets-before", "wallets-after"))
    tokens_before, tokens_after = (indexed(data[name], ("id",)) for name in ("tokens-before", "tokens-after"))
    require(users_before.keys() == users_after.keys() == {(value["user_id"],) for value in fixture["keys"].values()}, "wallet snapshot identity changed")
    require(tokens_before.keys() == tokens_after.keys() == {(value["token_id"],) for value in fixture["keys"].values()}, "Key snapshot identity changed")
    for key, before in users_before.items():
        after = users_after[key]
        require(before["quota_paid"] - after["quota_paid"] == by_user[key[0]]
                and before["quota"] - after["quota"] == by_user[key[0]]
                and after["used_quota"] - before["used_quota"] == by_user[key[0]]
                and before["quota_bonus"] == after["quota_bonus"] == 0 and before["quota_reward"] == after["quota_reward"] == 0,
                "closed grants plus ordinary charges do not conserve the original root wallet")
        require(sum(row["delta"] for row in data["ledger"] if row["user_id"] == key[0]) == -by_user[key[0]],
                "root ledger sum differs from original request recomputation")
    for key, before in tokens_before.items():
        after = tokens_after[key]
        require(before["user_id"] == after["user_id"] and before["remain_quota"] - after["remain_quota"] == by_token[key[0]]
                and after["used_quota"] - before["used_quota"] == by_token[key[0]], "original finite Key accounting does not conserve")
    return owners, {"owners": len(owners), "lane_settled": len(lane_settled), "ordinary_settled": len(settled) - len(lane_settled),
                    "refunded": len(refunded), "closed_grants": len(grants), "quota": sum(by_user.values())}


def verify_traces(fixture, clients, owners, traces, limits):
    terminal = indexed([row for row in traces if row.get("phase") == "terminal"])
    successful = {(row["request_id"],): row for row in clients if row["outcome"] == "success"}
    lane_successful = {key: row for key, row in successful.items()
                      if fixture["keys"][row["account"]]["billing_path"] == "funded_lane"}
    require(lane_successful, "no successful funded lane request was observed for actual lock instrumentation")
    require(lane_successful.keys() <= terminal.keys(), "successful request lacks actual per-ID runtime instrumentation")
    lane_locks, lane_token_locks, ordinary_locks, queues, batches = [], [], [], [], Counter()
    phases = {field: [] for field in ("reserve_ms", "dispatch_ms", "observe_ms", "settle_ms")}
    for key, client in successful.items():
        if key not in terminal:
            continue
        row, owner = terminal[key], owners[key]
        require(row.get("schema") == "funded-lanes-trace-v1" and row["source"] == owner["source"]
                and row["user_id"] == owner["user_id"] and row["token_id"] == owner["token_id"],
                "runtime trace is not bound to the actual original owner")
        wallet_locks = integer(row["root_wallet_lock_count"])
        token_locks = integer(row["root_token_lock_count"])
        if fixture["keys"][client["account"]]["billing_path"] == "funded_lane":
            require(row["lane_id"] == owner["lane_id_v1"] and row["funding_epoch"] == owner["lane_epoch_v1"]
                    and row["holder_generation"] == owner["lane_generation_v1"], "runtime trace used a different lane generation")
            require(wallet_locks <= limits["max_lane_root_wallet_locks"] and token_locks <= limits["max_lane_root_token_locks"],
                    "actual lane request still acquired a root wallet/Key write lock")
            lane_locks.append(wallet_locks)
            lane_token_locks.append(token_locks)
        else:
            ordinary_locks.append(wallet_locks)
        for field in ("reserve_ms", "dispatch_ms", "observe_ms", "settle_ms", "settlement_queue_ms"):
            require(valid_number(row[field]), "missing actual phase/queue timing")
            if field in phases:
                phases[field].append(row[field])
        for field in ("write_fence_ms", "headers_wait_ms"):
            if field in row:
                require(valid_number(row[field]), "invalid measured write fence or headers timing")
                phases.setdefault(field, []).append(row[field])
        require(integer(row["batch_size"], 1, 32) > 0 and isinstance(row["batch_id"], str) and row["batch_id"],
                "missing actual settlement transaction batch identity")
        queues.append(row["settlement_queue_ms"])
        batches[(row["batch_id"], row["batch_size"])] += 1
    from common import distribution
    queue = distribution(queues)
    require(queue["p95"] is not None and queue["p95"] <= limits["max_settlement_queue_p95_ms"], "settlement collector queue exceeds declared p95")
    return {"lane_requests": len(lane_locks), "lane_root_wallet_locks": sum(lane_locks),
        "lane_root_token_locks": sum(lane_token_locks),
        "ordinary_instrumented_requests": len(ordinary_locks), "ordinary_root_wallet_locks": sum(ordinary_locks),
        "settlement_queue_ms": queue, "batch_size": distribution([size for _, size in batches]),
        "distinct_batches": len(batches), "phase_ms": {name: distribution(values) for name, values in phases.items()}}


def verify_batches(fixture, clients, owners, traces):
    expected = {row["request_id"] for row in clients if row["outcome"] == "success"
                and fixture["keys"][row["account"]]["billing_path"] == "wallet"}
    observed, sizes, queues, settle = set(), [], [], []
    wallet_locks, token_locks, statements = 0, 0, 0
    for row in traces:
        ids = row["request_ids"]
        require(isinstance(ids, list) and len(set(ids)) == len(ids) == integer(row["batch_size"], 1, 8),
                "batch lacks its unique original request IDs")
        require(all((rid,) in owners and owners[(rid,)]["source"] == "wallet" for rid in ids),
                "ordinary settlement batch contains a foreign source")
        require(integer(row["ticket_count"], len(ids)) > 0 and integer(row["settlement_calls"], 1) > 0,
                "batch trace has no actual settlement work")
        require(valid_number(row["oldest_queue_wait_ms"]) and valid_number(row["settle_ms"]), "batch timings are missing")
        shares = indexed(row["requests"])
        require(shares.keys() == {(rid,) for rid in ids}, "batch per-ID lock/SQL allocation omitted an owner")
        for field, counter in (("root_wallet_lock_share", "root_wallet_lock_acquisitions"),
                               ("root_token_lock_share", "root_token_lock_acquisitions"),
                               ("sql_statement_share", "sql_statements")):
            require(all(valid_number(part[field]) for part in shares.values()) and
                    abs(sum(part[field] for part in shares.values()) - integer(row[counter])) < 1e-6,
                    "per-ID allocated work does not equal actual batch work")
        observed.update(ids)
        sizes.append(row["batch_size"])
        queues.append(row["oldest_queue_wait_ms"])
        settle.append(row["settle_ms"])
        wallet_locks += row["root_wallet_lock_acquisitions"]
        token_locks += row["root_token_lock_acquisitions"]
        statements += row["sql_statements"]
    require(expected and expected <= observed, "ordinary successful owners lack actual terminal batch observations")
    from common import distribution
    return {"original_ids_observed": len(observed), "batch_size": distribution(sizes), "oldest_queue_wait_ms": distribution(queues),
        "settlement_ms": distribution(settle), "actual_wallet_locks": wallet_locks, "actual_token_locks": token_locks,
        "actual_settlement_sql_statements": statements,
        "per_request_mean_wallet_lock_share": wallet_locks / len(observed),
        "semantics": "shared transaction work allocated across original owners; excludes reserve/dispatch and durable intent"}
