#!/usr/bin/env python3
"""Read-only reconciliation of a complete, synthetic sealed-lane capture.

Never connects to a database, enables a lane, sends upstream, or writes files.
Run (ONLY after the test hold is lifted):
  python3 ops/qa/paid-lane-sealed/reconcile.py --contract approved.json \
      --capture synthetic.json --repository /path/to/exact/clean/checkout

The separately reviewed contract pins the byte hashes of capture and harness,
source commit/tree, fixture name, and exact request ID inventory. Capture v1 is a
closed synthetic epoch: every funding/reserve/refund/settlement/return, retained
owner, root balance and observed replay is included, with no unrelated root
mutations. Normalized rows are explicit fixture evidence, NOT direct SQL dumps.
`movements` captures reserve/refund pre/post grant counters; `settlements`
projects immutable event rows; `ledger` projects the operation/ledger join.
`sequence` is capture order, not a PostgreSQL transaction ID or commit proof.
All integer quota values remain integers, never float or scientific notation.
Replay snapshots are captured after the final-state export (not interleaved),
so each no-op proof must match that same final owner/grant/root snapshot.
Keep contract/capture files outside the checked source tree to preserve its
clean-tree requirement. This verifier never creates either file automatically.

This proves only consistency of the supplied corpus. It cannot establish
physical exactly-once dispatch, durability, source provenance, price correctness,
production readiness, or completeness of a real database/export. A matching
hash merely identifies reviewed bytes. Run preflight separately for its distinct
isolation-capture contract. See test_reconcile.py for the full synthetic schema.
"""
import argparse
import hashlib
import json
import re
import subprocess
from pathlib import Path

MAX_QUOTA = 2147483647
MAX_WALLET = 9007199254740991
MAX_BYTES = 16 * 1024 * 1024
BINDING = {"lane_id", "funding_epoch", "holder_generation", "user_id", "token_id",
           "token_fingerprint", "token_revision", "user_auth_version", "user_revision"}
COUNTERS = {"paid_available", "key_available", "held", "spent", "open_requests",
            "paid_returned", "key_returned"}
STATES = {"lane_held_v1", "lane_dispatched_v1", "lane_unknown_v1", "lane_observed_v1",
          "lane_review_v1", "lane_settled_v1", "lane_refunded_v1"}


class Rejected(ValueError):
    pass


def require(condition, reason):
    if not condition:
        raise Rejected(reason)


def shape(value, fields):
    require(type(value) is dict and set(value) == set(fields), "unexpected_or_missing_fields")


def integer(value, low=0, high=MAX_QUOTA):
    require(type(value) is int and low <= value <= high, "invalid_integer")
    return value


def identity(value):
    require(type(value) is str and re.fullmatch(r"[A-Za-z0-9_-]{1,64}", value), "invalid_identifier")
    return value


def digest(value, length=64):
    require(type(value) is str and re.fullmatch(r"[a-f0-9]{%d}" % length, value), "invalid_digest")
    return value


def binding(row):
    shape(row, BINDING)
    identity(row["lane_id"])
    digest(row["token_fingerprint"])
    for field in BINDING - {"lane_id", "token_fingerprint"}:
        integer(row[field], 1, MAX_WALLET)
    return row["lane_id"], row["funding_epoch"]


def counters(row):
    shape(row, COUNTERS)
    for value in row.values():
        integer(value)
    require((row["open_requests"] == 0) == (row["held"] == 0) and
            row["open_requests"] <= row["held"], "invalid_held_count")


def unique_rows(rows, key):
    require(type(rows) is list and len(rows) <= 100000, "invalid_row_list")
    result = {}
    for row in rows:
        require(type(row) is dict and key in row, "invalid_row")
        value = row[key]
        require(type(value) in (str, int) and type(value) is not bool, "invalid_row_key")
        require(value not in result, "duplicate_row_identity")
        result[value] = row
    return result


def no_duplicate_keys(pairs):
    result = {}
    for key, value in pairs:
        require(key not in result, "duplicate_json_key")
        result[key] = value
    return result


def read_json(path):
    with Path(path).open("rb") as source:
        raw = source.read(MAX_BYTES + 1)
    require(len(raw) <= MAX_BYTES, "input_too_large")
    return json.loads(raw, object_pairs_hook=no_duplicate_keys), hashlib.sha256(raw).hexdigest()


def git(repo, *args):
    return subprocess.check_output(
        ["git", "--no-optional-locks", "-c", "core.fsmonitor=false", "-C", str(repo), *args],
        text=True, stderr=subprocess.DEVNULL,
    ).strip()


def validate(contract, capture, capture_hash, harness_hash, repo):
    shape(contract, {"schema", "purpose", "commit", "tree", "capture_sha256", "harness_sha256",
                     "fixture", "expected_request_ids"})
    require(contract["schema"] == "paid-lane-reconcile-contract/v1" and
            contract["purpose"] == "synthetic-isolated-only", "unsupported_contract")
    require(capture_hash == digest(contract["capture_sha256"]) and
            harness_hash == digest(contract["harness_sha256"]), "unapproved_bytes")
    for field in ("commit", "tree"):
        digest(contract[field], 40)
    require(git(repo, "rev-parse", "HEAD") == contract["commit"] and
            git(repo, "rev-parse", "HEAD^{tree}") == contract["tree"], "wrong_source")
    require(not git(repo, "status", "--porcelain", "--untracked-files=all"), "dirty_source")
    shape(capture, {"schema", "purpose", "fixture", "commit", "tree", "grants", "funding",
                    "owners", "movements", "settlements", "dispatches", "returns", "ledger",
                    "wallets", "keys", "replays", "receipt_replays", "rejections"})
    require(capture["schema"] == "paid-lane-reconcile-capture/v1" and
            capture["purpose"] == "synthetic-isolated-only", "unsupported_capture")
    require(type(contract["fixture"]) is str and
            re.fullmatch(r"synthetic_[a-z0-9_]{1,48}", contract["fixture"]), "synthetic_fixture_required")
    require(all(capture[k] == contract[k] for k in ("fixture", "commit", "tree")), "capture_source_mismatch")
    expected = contract["expected_request_ids"]
    require(type(expected) is list and 0 < len(expected) <= 100000, "request_inventory_required")
    require(all(identity(x) for x in expected) and len(expected) == len(set(expected)), "duplicate_expected_id")
    owners = unique_rows(capture["owners"], "request_id")
    rejects = unique_rows(capture["rejections"], "request_id")
    require(not (owners.keys() & rejects.keys()) and set(expected) == owners.keys() | rejects.keys(),
            "request_inventory_mismatch")
    dispatches = unique_rows(capture["dispatches"], "request_id")
    for row in dispatches.values():
        shape(row, {"request_id", "attempts"})
        identity(row["request_id"])
        integer(row["attempts"], 1, 1)
        require(row["request_id"] in owners, "dispatch_without_owner")
    for row in rejects.values():
        shape(row, {"request_id", "upstream_attempts", "charged_quota", "reserved_quota"})
        for field in ("upstream_attempts", "charged_quota", "reserved_quota"):
            integer(row[field], 0, 0)

    wallets = unique_rows(capture["wallets"], "user_id")
    keys = unique_rows(capture["keys"], "token_id")
    for row in wallets.values():
        shape(row, {"user_id", "paid_before", "paid_after"})
        integer(row["user_id"], 1, MAX_WALLET)
        for field in ("paid_before", "paid_after"):
            integer(row[field], 0, MAX_WALLET)
    for row in keys.values():
        shape(row, {"user_id", "token_id", "token_fingerprint", "remaining_before", "remaining_after",
                    "used_before", "used_after"})
        integer(row["user_id"], 1, MAX_WALLET)
        integer(row["token_id"], 1, MAX_WALLET)
        digest(row["token_fingerprint"])
        for field in ("remaining_before", "remaining_after", "used_before", "used_after"):
            integer(row[field], 0, MAX_WALLET)
        require(row["used_before"] == row["used_after"], "root_key_used_mutated")
    wallet_now = {key: row["paid_before"] for key, row in wallets.items()}
    key_now = {key: row["remaining_before"] for key, row in keys.items()}
    grants, live_lanes, generations = {}, set(), set()
    require(type(capture["grants"]) is list and capture["grants"], "grants_required")
    for row in capture["grants"]:
        shape(row, {"binding", "funding_transfer_id", "paid_budget", "key_budget", "phase", "final"})
        grant_id = binding(row["binding"])
        require(grant_id not in grants, "duplicate_grant")
        integer(row["paid_budget"], 1)
        require(type(row["key_budget"]) is int and row["key_budget"] == row["paid_budget"], "budget_mismatch")
        identity(row["funding_transfer_id"])
        require(row["phase"] in ("open", "stopped", "drained"), "invalid_grant_phase")
        generation = (row["binding"]["lane_id"], row["binding"]["holder_generation"])
        require(generation not in generations, "duplicate_grant_generation")
        generations.add(generation)
        if row["phase"] != "drained":
            require(row["binding"]["lane_id"] not in live_lanes, "duplicate_live_lane")
            live_lanes.add(row["binding"]["lane_id"])
        counters(row["final"])
        grants[grant_id] = row
    require({g["binding"]["user_id"] for g in grants.values()} == wallets.keys() and
            {g["binding"]["token_id"] for g in grants.values()} == keys.keys(), "root_inventory_mismatch")
    funding = unique_rows(capture["funding"], "transfer_id")
    returns = unique_rows(capture["returns"], "return_id")
    ledger = unique_rows(capture["ledger"], "operation_id")
    require({g["funding_transfer_id"] for g in grants.values()} == funding.keys() and
            len(funding) == len(grants), "funding_inventory_mismatch")
    root_changes, sequences, ledger_used, returned_grants = [], set(), set(), set()
    for kind, rows in (("funding", funding.values()), ("return", returns.values())):
        for row in rows:
            ref_key = "transfer_id" if kind == "funding" else "return_id"
            fields = {ref_key, "binding", "sequence", "amount", "paid_before", "paid_after",
                      "key_remaining_before", "key_remaining_after", "key_used", "ledger_operation_id"}
            if kind == "return":
                fields.add("funding_transfer_id")
            shape(row, fields)
            identity(row[ref_key])
            grant_id = binding(row["binding"])
            require(grant_id in grants and row["binding"] == grants[grant_id]["binding"], "funding_owner_mismatch")
            g, b = grants[grant_id], row["binding"]
            integer(row["amount"], 1)
            require(row["amount"] == g["paid_budget"], "funding_amount_mismatch")
            for field in ("paid_before", "paid_after", "key_remaining_before", "key_remaining_after", "key_used"):
                integer(row[field], 0, MAX_WALLET)
            integer(row["sequence"], 1, MAX_WALLET)
            require(row["sequence"] not in sequences, "duplicate_sequence")
            sequences.add(row["sequence"])
            root_changes.append((row["sequence"], kind, row))
            integer(row["ledger_operation_id"], 1, MAX_WALLET)
            require(row["ledger_operation_id"] in ledger and row["ledger_operation_id"] not in ledger_used,
                    "missing_or_reused_ledger")
            ledger_used.add(row["ledger_operation_id"])
            entry = ledger[row["ledger_operation_id"]]
            shape(entry, {"operation_id", "user_id", "operation", "idempotency_key", "account", "delta",
                          "balance_before", "balance_after", "reason", "reference_type", "reference_id", "request_id"})
            integer(entry["user_id"], 1, MAX_WALLET)
            for field in ("balance_before", "balance_after"):
                integer(entry[field], 0, MAX_WALLET)
            sign, operation, prefix, reason, ref_type = (-1, "debit", "lane:allocation:v1:", "lane_allocation_v1", "lane_allocation")
            if kind == "return":
                sign, operation, prefix, reason, ref_type = (1, "credit", "lane:unused-return:v1:", "lane_unused_return_v1", "lane_unused_return")
                require(grant_id not in returned_grants and row["funding_transfer_id"] == g["funding_transfer_id"] and
                        g["phase"] == "drained", "unused_return_identity_mismatch")
                returned_grants.add(grant_id)
            else:
                require(row["transfer_id"] == g["funding_transfer_id"], "funding_reference_mismatch")
            require(type(entry["delta"]) is int and entry["delta"] == sign * row["amount"] and
                    entry["user_id"] == b["user_id"] and entry["operation"] == operation and
                    entry["idempotency_key"] == prefix + row[ref_key] and entry["account"] == "paid" and
                    entry["balance_before"] == row["paid_before"] and entry["balance_after"] == row["paid_after"] and
                    entry["reason"] == reason and entry["reference_type"] == ref_type and
                    entry["reference_id"] == row[ref_key] and entry["request_id"] == "", "ledger_mismatch")
            require(row["paid_after"] - row["paid_before"] == sign * row["amount"] and
                    row["key_remaining_after"] - row["key_remaining_before"] == sign * row["amount"], "root_delta_mismatch")
            key = keys[b["token_id"]]
            require(key["user_id"] == b["user_id"] and key["token_fingerprint"] == b["token_fingerprint"] and
                    key["used_before"] == row["key_used"], "original_key_mismatch")
    require(ledger.keys() == ledger_used, "extra_ledger_operation")
    root_seen = set()
    for _, kind, row in sorted(root_changes):
        b = row["binding"]
        gid = (b["lane_id"], b["funding_epoch"])
        require(row["paid_before"] == wallet_now[b["user_id"]] and
                row["key_remaining_before"] == key_now[b["token_id"]], "root_snapshot_chain")
        if kind == "funding":
            root_seen.add(gid)
        else:
            require(gid in root_seen, "return_before_funding")
        wallet_now[b["user_id"]] = row["paid_after"]
        key_now[b["token_id"]] = row["key_remaining_after"]
    require(all(wallet_now[k] == r["paid_after"] for k, r in wallets.items()) and
            all(key_now[k] == r["remaining_after"] for k, r in keys.items()), "root_final_mismatch")

    owner_grants = {}
    requests_by_grant = {gid: [] for gid in grants}
    for rid, row in owners.items():
        shape(row, {"request_id", "binding", "source", "state", "source_held", "token_held", "pre_consumed",
                    "paid", "bonus", "reward", "actual_quota", "quote_digest", "channel_id", "usage",
                    "subscription_id", "subscription_period", "task_id", "task_public_id",
                    "settlement_recovery", "next_retry_at", "settlement_log_retry_at"})
        identity(rid)
        gid = binding(row["binding"])
        require(gid in grants and row["binding"] == grants[gid]["binding"], "request_owner_mismatch")
        owner_grants[rid] = gid
        requests_by_grant[gid].append(rid)
        require(row["source"] == "lane_paid_v1" and row["state"] in STATES, "invalid_owner_state")
        cap = integer(row["source_held"], 1)
        for field in ("token_held", "pre_consumed", "paid"):
            require(type(row[field]) is int and row[field] == cap, "reserve_source_mismatch")
        for field in ("bonus", "reward", "subscription_id", "subscription_period", "task_id",
                      "next_retry_at", "settlement_log_retry_at"):
            integer(row[field], 0, 0)
        require(row["task_public_id"] == "" and row["settlement_recovery"] == "", "ordinary_worker_collision")
        integer(row["channel_id"], 1, MAX_WALLET)
        actual = integer(row["actual_quota"])
        digest(row["quote_digest"])
        state = row["state"]
        if state in ("lane_held_v1", "lane_refunded_v1"):
            require(rid not in dispatches, "undispatched_state_was_dispatched")
        else:
            require(rid in dispatches, "missing_dispatch_observation")
        if state in ("lane_held_v1", "lane_dispatched_v1", "lane_unknown_v1", "lane_refunded_v1"):
            require(actual == 0 and row["usage"] is None, "unconfirmed_usage_mutation")
        else:
            usage = row["usage"]
            shape(usage, {"proof_kind", "quote_digest", "outbound_digest", "terminal_response_digest",
                          "prompt_tokens", "completion_tokens", "total_tokens", "reserved_quota",
                          "rounded_quota_decimal", "review_reason"})
            require(usage["proof_kind"] == "native_openai_chat_buffered_v1" and
                    usage["quote_digest"] == row["quote_digest"] and
                    type(usage["reserved_quota"]) is int and usage["reserved_quota"] == cap, "usage_owner_mismatch")
            for field in ("outbound_digest", "terminal_response_digest"):
                require(digest(usage[field]) != "0" * 64, "empty_usage_digest")
            prompt = integer(usage["prompt_tokens"], 1)
            completion = integer(usage["completion_tokens"])
            require(integer(usage["total_tokens"], 1) == prompt + completion, "usage_total_mismatch")
            rounded = usage["rounded_quota_decimal"]
            require(type(rounded) is str and re.fullmatch(r"[1-9][0-9]{0,127}", rounded), "invalid_rounded_quota")
            amount = int(rounded)
            require(actual == (amount if amount <= MAX_QUOTA else 0), "usage_charge_mismatch")
            if state == "lane_review_v1":
                require(usage["review_reason"] in ("quota_domain_overflow", "reserved_quota_exceeded", "output_limit_exceeded"), "review_reason_required")
                if usage["review_reason"] == "quota_domain_overflow":
                    require(amount > MAX_QUOTA, "invalid_overflow_review")
                if usage["review_reason"] == "reserved_quota_exceeded":
                    require(cap < amount <= MAX_QUOTA, "invalid_cap_review")
            else:
                require(usage["review_reason"] == "" and 1 <= actual <= cap, "settlement_not_authoritative")

    settlements = unique_rows(capture["settlements"], "request_id")
    require(type(capture["movements"]) is list, "invalid_movements")
    transitions = []
    for kind, rows in (("movement", capture["movements"]), ("settlement", settlements.values())):
        for row in rows:
            fields = {"request_id", "binding", "sequence", "before", "after"}
            fields |= {"action"} if kind == "movement" else {"reserved_quota", "actual_quota", "quote_digest", "channel_id", "prompt_tokens", "completion_tokens", "total_tokens"}
            shape(row, fields)
            rid = identity(row["request_id"])
            require(rid in owners and row["binding"] == owners[rid]["binding"], "transition_owner_mismatch")
            binding(row["binding"])
            integer(row["sequence"], 1, MAX_WALLET)
            require(row["sequence"] not in sequences, "duplicate_sequence")
            sequences.add(row["sequence"])
            counters(row["before"])
            counters(row["after"])
            action = "settle" if kind == "settlement" else row["action"]
            require(action in ("reserve", "refund", "settle"), "unsupported_transition")
            if kind == "movement":
                require(action != "settle", "settle_event_required")
            if action == "settle":
                owner = owners[rid]
                require(owner["state"] == "lane_settled_v1", "event_without_terminal_owner")
                for field, expected_value in (("reserved_quota", owner["source_held"]), ("actual_quota", owner["actual_quota"]),
                                               ("channel_id", owner["channel_id"]),
                                               ("prompt_tokens", owner["usage"]["prompt_tokens"]),
                                               ("completion_tokens", owner["usage"]["completion_tokens"]),
                                               ("total_tokens", owner["usage"]["total_tokens"])):
                    require(type(row[field]) is int and row[field] == expected_value, "settlement_evidence_mismatch")
                require(row["quote_digest"] == owner["quote_digest"], "settlement_quote_mismatch")
            transitions.append((row["sequence"], action, row))
    now = {gid: {"paid_available": g["paid_budget"], "key_available": g["key_budget"], "held": 0,
                 "spent": 0, "open_requests": 0, "paid_returned": 0, "key_returned": 0} for gid, g in grants.items()}
    reserved, terminal, offsets = set(), set(), set()
    for sequence, action, row in sorted(transitions):
        rid = row["request_id"]
        gid, owner = owner_grants[rid], owners[rid]
        require(sequence > funding[grants[gid]["funding_transfer_id"]]["sequence"], "request_before_funding")
        require(row["before"] == now[gid] and gid not in returned_grants, "grant_snapshot_chain")
        after = dict(now[gid])
        cap = owner["source_held"]
        if action == "reserve":
            require(rid not in reserved, "duplicate_reserve")
            reserved.add(rid)
            after["paid_available"] -= cap
            after["key_available"] -= cap
            after["held"] += cap
            after["open_requests"] += 1
        else:
            require(rid in reserved and rid not in terminal, "invalid_or_duplicate_terminal")
            terminal.add(rid)
            actual = owner["actual_quota"] if action == "settle" else 0
            if action == "refund":
                require(owner["state"] == "lane_refunded_v1" and rid not in dispatches, "unsafe_refund")
            else:
                offset = (gid, after["spent"])
                require(offset not in offsets, "duplicate_settlement_offset")
                offsets.add(offset)
            after["paid_available"] += cap - actual
            after["key_available"] += cap - actual
            after["held"] -= cap
            after["open_requests"] -= 1
            after["spent"] += actual
        counters(after)
        require(after == row["after"], "grant_delta_mismatch")
        now[gid] = after
    require(reserved == owners.keys(), "reserve_inventory_mismatch")
    require(settlements.keys() == {rid for rid, row in owners.items() if row["state"] == "lane_settled_v1"}, "settlement_inventory_mismatch")
    require(terminal == {rid for rid, row in owners.items() if row["state"] in ("lane_settled_v1", "lane_refunded_v1")}, "terminal_inventory_mismatch")
    for gid, g in grants.items():
        related = requests_by_grant[gid]
        if gid in returned_grants:
            require(not related, "unused_return_has_historical_owner")
            now[gid].update(paid_available=0, key_available=0, paid_returned=g["paid_budget"], key_returned=g["key_budget"])
        require((g["phase"] == "drained") == (gid in returned_grants), "drained_receipt_mismatch")
        require(now[gid] == g["final"], "grant_final_mismatch")
        retained = [owners[rid] for rid in related if rid not in terminal]
        require(g["final"]["held"] == sum(row["source_held"] for row in retained) and
                g["final"]["open_requests"] == len(retained), "held_owner_sum_mismatch")
        require(g["final"]["spent"] == sum(owners[rid]["actual_quota"] for rid in related if rid in settlements), "spent_owner_sum_mismatch")
        for prefix in ("paid", "key"):
            require(g["final"][prefix + "_available"] + g["final"]["held"] + g["final"]["spent"] +
                    g["final"][prefix + "_returned"] == g[prefix + "_budget"], "conservation_mismatch")
    require(type(capture["replays"]) is list, "invalid_replays")
    for row in capture["replays"]:
        shape(row, {"request_id", "operation", "binding", "before", "after", "upstream_attempt_delta", "new_ledger_rows", "new_settlement_events"})
        binding(row["binding"])
        require(row["request_id"] in owners and row["binding"] == owners[row["request_id"]]["binding"], "replay_owner_mismatch")
        require(row["operation"] in ("reserve", "observe", "settle", "refund"), "unsupported_replay")
        for field in ("upstream_attempt_delta", "new_ledger_rows", "new_settlement_events"):
            integer(row[field], 0, 0)
        for snapshot in (row["before"], row["after"]):
            shape(snapshot, {"grant", "root_paid", "root_key_remaining", "root_key_used", "owner_state", "actual_quota"})
            counters(snapshot["grant"])
            for field in ("root_paid", "root_key_remaining", "root_key_used"):
                integer(snapshot[field], 0, MAX_WALLET)
            integer(snapshot["actual_quota"])
            require(snapshot["owner_state"] in STATES, "invalid_replay_state")
        require(row["before"] == row["after"], "replay_mutated_money_or_owner")
        b = row["binding"]
        owner = owners[row["request_id"]]
        require(row["after"] == {
            "grant": now[owner_grants[row["request_id"]]], "root_paid": wallet_now[b["user_id"]],
            "root_key_remaining": key_now[b["token_id"]], "root_key_used": keys[b["token_id"]]["used_after"],
            "owner_state": owner["state"], "actual_quota": owner["actual_quota"],
        }, "replay_not_bound_to_final_capture")
    require(type(capture["receipt_replays"]) is list, "invalid_receipt_replays")
    for row in capture["receipt_replays"]:
        shape(row, {"kind", "reference_id", "binding", "before", "after", "receipt_before", "receipt_after",
                    "upstream_attempt_delta", "new_ledger_rows", "new_settlement_events"})
        require(row["kind"] in ("funding", "return"), "unsupported_receipt_replay")
        table = funding if row["kind"] == "funding" else returns
        require(type(row["reference_id"]) is str and row["reference_id"] in table, "receipt_replay_missing_origin")
        receipt = table[row["reference_id"]]
        binding(row["binding"])
        # Python numeric equality treats True, 1 and 1.0 as equal. The receipt
        # is already strictly validated above; preserve its exact JSON types.
        canonical_receipt = json.dumps(receipt, sort_keys=True, separators=(",", ":"))
        require(row["binding"] == receipt["binding"] and row["receipt_before"] == receipt and
                row["receipt_after"] == receipt and
                json.dumps(row["receipt_before"], sort_keys=True, separators=(",", ":")) == canonical_receipt and
                json.dumps(row["receipt_after"], sort_keys=True, separators=(",", ":")) == canonical_receipt,
                "receipt_replay_rebound")
        b = row["binding"]
        gid = (b["lane_id"], b["funding_epoch"])
        expected_snapshot = {"grant": now[gid], "root_paid": wallet_now[b["user_id"]],
                             "root_key_remaining": key_now[b["token_id"]],
                             "root_key_used": keys[b["token_id"]]["used_after"]}
        for snapshot in (row["before"], row["after"]):
            shape(snapshot, expected_snapshot)
            counters(snapshot["grant"])
            for field in ("root_paid", "root_key_remaining", "root_key_used"):
                integer(snapshot[field], 0, MAX_WALLET)
            require(snapshot == expected_snapshot, "receipt_replay_mutated_money")
        for field in ("upstream_attempt_delta", "new_ledger_rows", "new_settlement_events"):
            integer(row[field], 0, 0)
    return {"capture_consistent": True, "commit": contract["commit"], "tree": contract["tree"],
            "capture_sha256": capture_hash, "harness_sha256": harness_hash,
            "request_count": len(expected), "settled_count": len(settlements),
            "retained_count": len(owners) - len(terminal), "rejected_count": len(rejects),
            "observed_replay_count": len(capture["replays"]),
            "observed_receipt_replay_count": len(capture["receipt_replays"]),
            "physical_exactly_once_verified": False, "durability_verified": False,
            "price_recomputed": False, "activation_allowed": False, "production_qualified": False}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--contract", required=True, type=Path)
    parser.add_argument("--capture", required=True, type=Path)
    parser.add_argument("--repository", required=True, type=Path)
    args = parser.parse_args()
    try:
        contract, _ = read_json(args.contract)
        capture, capture_hash = read_json(args.capture)
        harness_hash = hashlib.sha256(Path(__file__).read_bytes()).hexdigest()
        result = validate(contract, capture, capture_hash, harness_hash, args.repository)
    except (ValueError, TypeError, KeyError, OSError, RecursionError, subprocess.SubprocessError) as exc:
        # No DSNs, identities, input snippets, secrets, paths or subprocess output.
        reason = str(exc) if isinstance(exc, Rejected) else "invalid_or_unreadable_input"
        result = {"capture_consistent": False, "reason": reason, "activation_allowed": False,
                  "physical_exactly_once_verified": False, "durability_verified": False,
                  "price_recomputed": False, "production_qualified": False}
        print(json.dumps(result, sort_keys=True))
        return 2
    print(json.dumps(result, sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
