#!/usr/bin/env python3
"""Offline consistency checks, not a runner, compatibility grant or release gate."""
import argparse
import hashlib
import json
from pathlib import Path
import re

from capsule_receipts import InvalidEvidence, hex_value, need, read_json
from reconcile import check_owner, integer, wallet_operations, WALLET_MAX

FORMAT = "core-lifecycle-records-v1"
STAGES = ("baseline", "upgrade", "rollback", "reupgrade")
IMAGE_KEYS = {"revision", "image", "content_id", "binary_sha256", "version"}
FIELDS = ("username", "model_name", "use_group", "node_name")
HARNESS = ("lifecycle.py", "capsule_receipts.py", "reconcile.py", "price_oracle.py")
LIMIT = 64 * 1024 * 1024


def shape(value, keys, code):
    need(type(value) is dict and set(value) == set(keys), code)


def same_record(left, right):
    # JSON structural equality must not treat True as 1 (Python dict equality does).
    return json.dumps(left, sort_keys=True, separators=(",", ":")) == json.dumps(right, sort_keys=True, separators=(",", ":"))


def identifier(value):
    return type(value) is str and re.fullmatch(r"[a-zA-Z0-9_-]{1,64}", value) is not None


def index(rows, key, code):
    need(type(rows) is list and len(rows) <= 100000, code)
    out = {}
    for row in rows:
        need(type(row) is dict and ((type(row.get(key)) is int and row[key] > 0) or
             (type(row.get(key)) is str and re.fullmatch(r"[A-Za-z0-9_.:-]{1,150}", row[key])))
             and row[key] not in out, code)
        out[row[key]] = row
    return out


def validate_pins(pins):
    shape(pins, {"format", "images", "environment", "harness", "accounts",
                 "requests", "long_rows", "max_lock_wait_ms", "max_lock_sample_gap_ms"}, "pin_schema")
    need(pins["format"] == FORMAT, "pin_format")
    shape(pins["images"], {"baseline", "candidate", "rollback"}, "image_roles")
    for image in pins["images"].values():
        shape(image, IMAGE_KEYS, "image_schema")
        need(hex_value(image["revision"], 40) and hex_value(image["binary_sha256"], 64), "image_hash")
        need(type(image["image"]) is str and re.fullmatch(
            r"[a-z0-9][a-z0-9./_-]*@sha256:[0-9a-f]{64}", image["image"]) is not None and
             type(image["content_id"]) is str and re.fullmatch(
                 r"sha256:[0-9a-f]{64}", image["content_id"]), "image_digest")
        need(type(image["version"]) is str and re.fullmatch(r"[A-Za-z0-9._+-]{1,120}", image["version"])
             and image["version"].endswith("+g" + image["revision"][:12]), "image_version")
    for key in ("revision", "image", "content_id", "binary_sha256"):
        need(len({v[key] for v in pins["images"].values()}) == 3, "distinct_approved_images")
    env = pins["environment"]
    shape(env, {"pg_system_id", "database_oid", "redis_run_id", "postgres_version",
                "redis_version", "fsync", "full_page_writes", "synchronous_commit"}, "environment_schema")
    need(type(env["pg_system_id"]) is str and re.fullmatch(r"[1-9][0-9]{0,19}", env["pg_system_id"])
         and integer(env["database_oid"], 1, 2**32-1) and hex_value(env["redis_run_id"], 40), "cluster_identity")
    need(env["postgres_version"] == "18.6" and env["redis_version"] == "8.8.0" and
         all(env[k] == "on" for k in ("fsync", "full_page_writes", "synchronous_commit")), "version_durability")
    shape(pins["harness"], HARNESS, "harness_inventory")
    need(all(hex_value(v, 64) for v in pins["harness"].values()), "harness_hash")
    need(integer(pins["max_lock_wait_ms"], 1, 3600000) and
         integer(pins["max_lock_sample_gap_ms"], 1, 10000), "lock_bound")
    accounts = index(pins["accounts"], "user_id", "account_identity")
    need(0 < len(accounts) <= 128, "account_count")
    keys = set()
    for account in accounts.values():
        shape(account, {"user_id", "token_id", "quota", "paid", "bonus", "reward", "user_used_quota", "remain_quota", "used_quota"}, "account_schema")
        need(all(integer(account[k], 1, WALLET_MAX) for k in ("user_id", "token_id")) and
             all(integer(account[k], 0, WALLET_MAX) for k in ("quota", "paid", "bonus", "reward", "user_used_quota", "remain_quota", "used_quota"))
             and account["quota"] == account["paid"] and account["bonus"] == account["reward"] == 0
             and account["token_id"] not in keys, "account_values")
        keys.add(account["token_id"])
    requests = index(pins["requests"], "request_id", "planned_request_identity")
    need(0 < len(requests) <= 10000, "request_count")
    for request in requests.values():
        shape(request, {"request_id", "stage", "user_id", "token_id", "kind", "held", "actual", "body_sha256", "body_bytes"}, "request_schema")
        need(identifier(request["request_id"]) and request["stage"] in STAGES and
             request["kind"] in ("settled", "rejected", "unknown") and
             integer(request["user_id"], 1, WALLET_MAX) and request["user_id"] in accounts and
             integer(request["token_id"], 1, WALLET_MAX) and
             request["token_id"] == accounts[request["user_id"]]["token_id"], "planned_owner")
        need(integer(request["held"]) and integer(request["actual"]) and
             hex_value(request["body_sha256"], 64) and integer(request["body_bytes"], 1, 1048576), "planned_amount_or_body")
        need((request["kind"] == "settled" and request["held"] > 0 and request["actual"] > 0) or
             (request["kind"] == "unknown" and request["held"] > 0 and request["actual"] == 0) or
             (request["kind"] == "rejected" and request["held"] == request["actual"] == 0), "planned_state")
    need(all(any(r["stage"] == stage and r["kind"] == "settled" for r in requests.values())
             for stage in STAGES) and any(r["stage"] == "baseline" and r["kind"] == "unknown"
             for r in requests.values()) and any(r["kind"] == "rejected" for r in requests.values()),
         "required_lifecycle_writes")
    rows = index(pins["long_rows"], "row_id", "long_row_identity")
    for row in rows.values():
        shape(row, {"row_id", "stage", "values"}, "long_row_schema")
        shape(row["values"], FIELDS, "long_field_schema")
        need(row["stage"] in STAGES and all(type(v) is str and 64 < len(v) <= 1024 and
             "\x00" not in v for v in row["values"].values()), "long_field_values")
    need(all(any(row["stage"] == stage for row in rows.values()) for stage in STAGES), "long_stage_coverage")
    return accounts, requests, rows


def validate_process(process, image, used):
    shape(process, {"container_id", "image", "version_stdout", "status_version", "started_ms", "stopped_ms"}, "process_schema")
    need(hex_value(process["container_id"], 64) and process["container_id"] not in used, "process_identity")
    used.add(process["container_id"])
    need(same_record(process["image"], image) and process["version_stdout"] == process["status_version"] == image["version"],
         "process_image_or_version")
    need(integer(process["started_ms"], 0, WALLET_MAX) and
         integer(process["stopped_ms"], process["started_ms"] + 1, WALLET_MAX), "process_interval")


def verify_records(pins, evidence):
    accounts, planned, long_planned = validate_pins(pins)
    shape(evidence, {"format", "stages"}, "evidence_schema")
    need(evidence["format"] == FORMAT and type(evidence["stages"]) is list and len(evidence["stages"]) == 4,
         "four_stages_required")
    used_containers, prior_end, prior_generation = set(), -1, 0
    windows = {}
    previous = {"receipts": {}, "ledger": {}, "usage": {}, "upstream": {}, "clients": {}}
    counts = []
    for position, stage in enumerate(evidence["stages"]):
        shape(stage, {"name", "environment", "serving", "migration", "lock_samples", "field_types",
                      "long_rows", "clients", "upstream", "receipts", "ledger", "usage", "balances",
                      "snapshot_ms", "poststop", "writer_events"}, "stage_schema")
        name = STAGES[position]
        need(stage["name"] == name and same_record(stage["environment"], pins["environment"]), "stage_order_or_environment")
        image = pins["images"]["candidate" if name in ("upgrade", "reupgrade") else name]
        serving = stage["serving"]
        validate_process(serving, image, used_containers)
        need(serving["started_ms"] > prior_end and integer(stage["snapshot_ms"], serving["started_ms"], serving["stopped_ms"] - 1),
             "stage_overlap_or_snapshot")
        windows[name] = (serving["started_ms"], stage["snapshot_ms"])
        migration = stage["migration"]
        if name == "rollback":
            need(migration is None, "rollback_migration_forbidden")
        else:
            shape(migration, {"container_id", "image", "started_ms", "stopped_ms", "exit_code"}, "migration_schema")
            need(hex_value(migration["container_id"], 64) and migration["container_id"] not in used_containers and
                 same_record(migration["image"], image) and type(migration["exit_code"]) is int and migration["exit_code"] == 0,
                 "migration_identity")
            used_containers.add(migration["container_id"])
            need(integer(migration["started_ms"], prior_end + 1, WALLET_MAX) and
                 integer(migration["stopped_ms"], migration["started_ms"] + 1, serving["started_ms"] - 1), "migration_interval")
        locks = stage["lock_samples"]
        need(type(locks) is list and len(locks) >= 2, "lock_samples_required")
        first = migration["started_ms"] if migration else serving["started_ms"]
        previous_sample = -1
        for sample in locks:
            shape(sample, {"at_ms", "waiting_pid", "blocker_pids", "wait_ms"}, "lock_sample_schema")
            need(integer(sample["at_ms"], previous_sample + 1, stage["snapshot_ms"]) and
                 integer(sample["waiting_pid"], 0, 2**31-1) and type(sample["blocker_pids"]) is list and
                 all(integer(pid, 1) for pid in sample["blocker_pids"]) and
                 len(set(sample["blocker_pids"])) == len(sample["blocker_pids"]) and
                 integer(sample["wait_ms"], 0, pins["max_lock_wait_ms"]), "lock_sample_values")
            need((sample["waiting_pid"] == 0 and sample["blocker_pids"] == [] and sample["wait_ms"] == 0) or
                 (sample["waiting_pid"] > 0 and sample["blocker_pids"] and
                  sample["waiting_pid"] not in sample["blocker_pids"]), "lock_sample_consistency")
            need(previous_sample < 0 or sample["at_ms"] - previous_sample <= pins["max_lock_sample_gap_ms"],
                 "lock_sample_gap")
            previous_sample = sample["at_ms"]
        need(locks[0]["at_ms"] <= first and first - locks[0]["at_ms"] <= pins["max_lock_sample_gap_ms"]
             and locks[-1]["at_ms"] == stage["snapshot_ms"], "lock_window_coverage")
        need(stage["field_types"] == dict.fromkeys(FIELDS, "text"), "long_field_type")
        eligible_rows = {rid: r for rid, r in long_planned.items() if STAGES.index(r["stage"]) <= position}
        actual_rows = index(stage["long_rows"], "row_id", "long_row_duplicate")
        need(set(actual_rows) == set(eligible_rows), "long_row_missing_or_extra")
        for rid, row in actual_rows.items():
            shape(row, {"row_id", "values"}, "long_snapshot_schema")
            need(row["values"] == eligible_rows[rid]["values"], "long_field_truncated_or_changed")
        eligible = {rid: r for rid, r in planned.items() if STAGES.index(r["stage"]) <= position}
        clients = index(stage["clients"], "request_id", "client_identity")
        owners = index(stage["receipts"], "request_id", "receipt_identity")
        ledger = index(stage["ledger"], "ledger_id", "ledger_identity")
        index(stage["ledger"], "operation_id", "operation_duplicate")
        index(stage["ledger"], "idempotency_key", "idempotency_duplicate")
        usage = index(stage["usage"], "log_id", "usage_identity")
        need(all(integer(r[k], 1, WALLET_MAX) for r in ledger.values() for k in ("ledger_id", "operation_id", "user_id"))
             and all(integer(r["log_id"], 1, WALLET_MAX) for r in usage.values()), "raw_primary_key_type")
        upstream = index(stage["upstream"], "upstream_attempt_id", "upstream_identity")
        need(set(clients) == set(eligible) and set(owners) == {r for r, v in eligible.items() if v["kind"] != "rejected"},
             "request_missing_or_extra")
        for table, current in (("receipts", owners), ("ledger", ledger), ("usage", usage), ("upstream", upstream), ("clients", clients)):
            need(all(key in current and same_record(current[key], old) for key, old in previous[table].items()), "historical_record_lost_or_changed")
            previous[table] = current
        for rows in (ledger.values(), usage.values(), upstream.values()):
            need(all(r.get("request_id") in eligible for r in rows), "unplanned_record")
        charged = dict.fromkeys(accounts, 0)
        used = dict.fromkeys(accounts, 0)
        for rid, request in eligible.items():
            uid, tid, kind = request["user_id"], request["token_id"], request["kind"]
            c = clients[rid]
            shape(c, {"request_id", "attempt", "upstream_attempt_id", "status", "outcome", "terminal", "started_ms", "finished_ms"}, "client_schema")
            request_start, request_end = windows[request["stage"]]
            need(type(c["attempt"]) is int and c["attempt"] == 1 and type(c["status"]) is int and
                 c["terminal"] is (kind == "settled") and integer(c["started_ms"], request_start, request_end) and
                 integer(c["finished_ms"], c["started_ms"], request_end), "client_retry_or_status_or_timing")
            money = sorted((r for r in ledger.values() if r.get("request_id") == rid), key=lambda r: r["ledger_id"])
            logs = [r for r in usage.values() if r.get("request_id") == rid]
            calls = [r for r in upstream.values() if r.get("request_id") == rid]
            if kind == "rejected":
                need(not money and not logs and not calls and c["upstream_attempt_id"] is None and
                     c["outcome"] == "gateway_reject" and 400 <= c["status"] < 600, "rejected_was_dispatched_or_charged")
                continue
            receipt = owners[rid]
            need(integer(receipt.get("user_id"), 1, WALLET_MAX) and integer(receipt.get("token_id"), 1, WALLET_MAX)
                 and check_owner(receipt, uid, tid) and receipt["pre_consumed"] == request["held"] and
                 receipt["actual_quota"] == request["actual"] and receipt["state"] ==
                 ("settled" if kind == "settled" else "delivery_unknown_v2"), "original_owner_or_state")
            need(len(calls) == 1 and c["upstream_attempt_id"] == calls[0]["upstream_attempt_id"] and
                 identifier(c["upstream_attempt_id"]), "single_upstream_receipt")
            call = calls[0]
            shape(call, {"request_id", "upstream_attempt_id", "body_sha256", "body_bytes", "complete_request_body", "terminal"}, "mock_schema")
            need(call["body_sha256"] == request["body_sha256"] and type(call["body_bytes"]) is int and
                 call["body_bytes"] == request["body_bytes"] and
                 call["complete_request_body"] is True and call["terminal"] is (kind == "settled"), "mock_receipt")
            if kind == "settled":
                need(c["status"] == 200 and c["outcome"] == "success" and len(logs) == 1 and
                     logs[0].get("upstream_request_id") == c["upstream_attempt_id"] and
                     integer(logs[0].get("user_id"), uid, uid) and integer(logs[0].get("token_id"), tid, tid) and
                     type(logs[0].get("quota")) is int and logs[0]["quota"] == request["actual"] and
                     type(logs[0].get("type")) is int and logs[0]["type"] == 2 and
                     wallet_operations(money, rid, uid, request["held"], request["actual"], False), "settlement_mismatch")
                debit = request["actual"]
                used[uid] += debit
            else:
                need(c["outcome"] == "stream_failure" and 200 <= c["status"] < 600 and not logs and
                     wallet_operations(money, rid, uid, request["held"], request["held"], False), "unknown_released_or_replayed")
                debit = request["held"]
            need(-sum(r["delta"] for r in money) == debit, "ledger_debit_mismatch")
            charged[uid] += debit
        balances = index(stage["balances"], "user_id", "balance_identity")
        need(set(balances) == set(accounts), "balance_population")
        for uid, initial in accounts.items():
            expected = dict(initial, quota=initial["quota"]-charged[uid], paid=initial["paid"]-charged[uid],
                            user_used_quota=initial["user_used_quota"]+used[uid],
                            remain_quota=initial["remain_quota"]-charged[uid], used_quota=initial["used_quota"]+charged[uid])
            need(all(v >= 0 for v in expected.values()) and same_record(balances[uid], expected), "balance_or_key_conservation")
        events = stage["writer_events"]
        need(type(events) is list and len(events) >= 2, "writer_events_required")
        start, end = serving["started_ms"], stage["snapshot_ms"]
        claims, completed, generations = {}, set(), set()
        for event in events:
            shape(event, {"at_ms", "container_id", "generation", "kind", "request_id"}, "writer_event_schema")
            rid = event["request_id"]
            need(integer(event["at_ms"], start, end) and event["container_id"] == serving["container_id"] and
                 integer(event["generation"], prior_generation + 1) and event["kind"] in ("claim", "complete") and
                 rid in eligible and eligible[rid]["stage"] == name and eligible[rid]["kind"] == "settled",
                 "writer_event_binding")
            generations.add(event["generation"])
            if event["kind"] == "claim":
                need(rid not in claims, "duplicate_worker_claim")
                claims[rid] = event["at_ms"]
            else:
                need(rid in claims and rid not in completed and event["at_ms"] > claims[rid], "worker_completion_order")
                completed.add(rid)
        need(len(generations) == 1 and claims and set(claims) == completed, "writer_operation_missing")
        prior_generation = next(iter(generations))
        poststop = stage["poststop"]
        fields = {"environment", "field_types", "long_rows", "clients", "upstream", "receipts", "ledger", "usage", "balances"}
        shape(poststop, fields | {"at_ms"}, "poststop_schema")
        need(integer(poststop["at_ms"], serving["stopped_ms"] + 1, WALLET_MAX) and
             all(same_record(poststop[field], stage[field]) for field in fields), "late_or_missing_poststop_records")
        prior_end = poststop["at_ms"]
        counts.append({"stage": name, "requests": len(clients), "ledger_rows": len(ledger),
                       "preserved_unknown": sum(r["kind"] == "unknown" for r in eligible.values()),
                       "long_rows": len(actual_rows)})
    return {"result": "recorded_evidence_consistent", "scope": "synthetic_paid_wallet_four_stage",
            "runtime_verified": False, "compatible_rollback_qualified": False,
            "production_approved": False, "fault_coverage_verified": False, "pricing_oracle_verified": False, "stages": counts}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--pins", required=True)
    parser.add_argument("--approved-pins-sha256", required=True)
    parser.add_argument("--evidence", required=True)
    args = parser.parse_args()
    try:
        need(hex_value(args.approved_pins_sha256, 64), "external_pin_digest_required")
        pins, pin_hash = read_json(args.pins, LIMIT)
        need(pin_hash == args.approved_pins_sha256, "pin_digest_mismatch")
        validate_pins(pins)
        root = Path(__file__).resolve().parent
        for name, expected in pins["harness"].items():
            need(hashlib.sha256((root / name).read_bytes()).hexdigest() == expected, "harness_changed")
        evidence, evidence_hash = read_json(args.evidence, LIMIT)
        result = verify_records(pins, evidence)
        result.update(pins_sha256=pin_hash, evidence_sha256=evidence_hash)
        print(json.dumps(result, sort_keys=True))
        return 0
    except (InvalidEvidence, OSError, ValueError, KeyError, TypeError, OverflowError) as exc:
        code = str(exc) if isinstance(exc, InvalidEvidence) else "invalid_or_unreadable_evidence"
        print(json.dumps({"result": "rejected", "reason": code, "runtime_verified": False,
                          "production_approved": False}, sort_keys=True))
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
