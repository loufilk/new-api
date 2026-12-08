#!/usr/bin/env python3
"""Read-only accounting snapshots for the six owned synthetic UI users.

Run through run-local.py's control hook, in its PostgreSQL network namespace.
This driver makes no model requests and selects explicit financial columns only.
"""

import argparse
import hashlib
import json
import os
import re
import subprocess
import sys
from collections import defaultdict
from pathlib import Path


QA = Path(__file__).resolve().parent
REPO = QA.parents[2]
TASK_RUNTIME = Path("/workspace/scratch/7d6b6c3a08e2/runtime")
PSQL = REPO.parent / "runtime/postgresql-18.6/bin/psql"
USER_IDS = tuple(range(88101, 88107))
DATABASE = "speed_canvas_ui"
PORT = 56561
BASELINE_NAME = "ui-billing-baseline.json"
TABLE_KEYS = {"users": "id", "keys": "id", "subscriptions": "id", "receipts": "event_id",
              "consume_logs": "id", "ledger": "id", "operations": "id"}
FIELDS = {
    "users": ("users", "id,quota,quota_paid,quota_bonus,quota_reward,used_quota,request_count", "id"),
    "keys": ("tokens", "id,user_id,status,used_quota,remain_quota,unlimited_quota,deleted_at", "user_id"),
    "subscriptions": ("user_subscriptions", "id,user_id,plan_id,amount_total,amount_used,quota_period,status,start_time,end_time,last_reset_time,next_reset_time", "user_id"),
    "receipts": ("speed_billing_receipts", "event_id,request_id,user_id,token_id,channel_id,model_name,prompt_tokens,completion_tokens,adjustment,quota,funding_source,created_at", "user_id"),
    "consume_logs": ("logs", "id,user_id,created_at,type,model_name,quota,prompt_tokens,completion_tokens,is_stream,channel_id,token_id,request_id", "user_id"),
    "ledger": ("balance_ledger", "id,operation_id,user_id,account,delta,balance_before,balance_after,total_before,total_after,reference_type,request_id,created_at", "user_id"),
    "operations": ("balance_ledger_operations", "id,user_id,operation,total_before,total_after,created_at", "user_id"),
}


def query_text():
    user_ids = ",".join(str(value) for value in USER_IDS)
    parts = ["'database',current_database()", "'server_version',current_setting('server_version')",
             "'transaction_read_only',current_setting('transaction_read_only')",
             "'transaction_isolation',current_setting('transaction_isolation')",
             "'captured_at_utc',to_char(statement_timestamp() AT TIME ZONE 'UTC','YYYY-MM-DD\"T\"HH24:MI:SS.US\"Z\"')"]
    for name, (table, columns, user_field) in FIELDS.items():
        condition = f"{user_field} IN ({user_ids})"
        if name == "consume_logs":
            condition += " AND type=2"
        parts.append(f"'{name}',COALESCE((SELECT jsonb_agg(to_jsonb(q) ORDER BY {TABLE_KEYS[name]}) FROM (SELECT {columns} FROM {table} WHERE {condition}) q),'[]'::jsonb)")
    return "BEGIN TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY;\nSELECT jsonb_build_object(\n" + ",\n".join(parts) + ");\nCOMMIT;\n"


SQL = query_text()


def write_new(path, value, private=False):
    path.parent.mkdir(parents=True, exist_ok=True)
    descriptor = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600 if private else 0o644)
    with os.fdopen(descriptor, "w") as handle:
        json.dump(value, handle, ensure_ascii=False, indent=2)
        handle.write("\n")


def capture():
    environment = {name: value for name, value in os.environ.items() if not name.startswith("PG")}
    environment.update({"PGCONNECT_TIMEOUT": "5", "PGPASSFILE": "/dev/null", "PGSERVICEFILE": "/dev/null"})
    result = subprocess.run([str(PSQL), "-XqAt", "-h", "127.0.0.1", "-p", str(PORT), "-U", "qa",
                             "-d", DATABASE, "-v", "ON_ERROR_STOP=1"], input=SQL, text=True,
                            capture_output=True, env=environment, timeout=20)
    if result.returncode:
        # Error diagnostics can include a statement. Keep public output fixed.
        raise RuntimeError("The fixed read-only PostgreSQL snapshot failed (exit " + str(result.returncode) + ")")
    value = json.loads(result.stdout)
    value.update({"schema_version": 1, "owned_user_ids": list(USER_IDS), "postgres_port": PORT,
                  "sql_sha256": hashlib.sha256(SQL.encode()).hexdigest(),
                  "driver_sha256": hashlib.sha256(Path(__file__).read_bytes()).hexdigest()})
    validate_snapshot(value)
    return value


def validate_snapshot(snapshot):
    if snapshot.get("schema_version") != 1 or snapshot.get("database") != DATABASE or snapshot.get("postgres_port") != PORT:
        raise RuntimeError("Snapshot does not belong to the fixed QA database")
    if snapshot.get("transaction_read_only") != "on" or snapshot.get("transaction_isolation") != "repeatable read":
        raise RuntimeError("Snapshot was not captured in the required read-only transaction")
    if snapshot.get("owned_user_ids") != list(USER_IDS) or sorted(row["id"] for row in snapshot["users"]) != list(USER_IDS):
        raise RuntimeError("The six owned synthetic users were not all present")
    if not str(snapshot.get("server_version", "")).startswith("18.6"):
        raise RuntimeError("Snapshot is not from PostgreSQL 18.6")
    for name, (_, columns, _) in FIELDS.items():
        allowed = set(columns.split(","))
        for row in snapshot[name]:
            if set(row) != allowed or (row.get("user_id", row.get("id")) not in USER_IDS):
                raise RuntimeError("Snapshot row exceeds the financial field or owned-user allowlist")


def indexed(rows, key="id"):
    return {row[key]: row for row in rows}


def grouped(rows, key):
    result = defaultdict(list)
    for row in rows:
        result[key(row)].append(row)
    return result


def seeded_display_log(row):
    return re.fullmatch(r"qa-ui-(root|member|agent|mfa|reset|reset_alias)-[0-9]+", row["request_id"] or "") is not None


def reconcile(snapshot, baseline):
    differences, observations = [], []
    checks = 0

    def equal(label, actual, expected, **context):
        nonlocal checks
        checks += 1
        if actual != expected:
            differences.append({"check": label, **context, "actual": actual, "expected": expected})

    if baseline:
        selected = {name: [row for row in snapshot[name] if row[key] not in indexed(baseline[name], key)]
                    for name, key in TABLE_KEYS.items()}
        for name in ("receipts", "consume_logs", "ledger", "operations"):
            old = indexed(baseline[name], TABLE_KEYS[name])
            current = indexed(snapshot[name], TABLE_KEYS[name])
            changed = [value for value in old if value not in current or current[value] != old[value]]
            equal("prior_immutable_rows_unchanged", changed, [], table=name)
    else:
        selected = snapshot
        observations.append("No prior baseline: this is historical per-request reconciliation; no total balance before/after measurement is claimed.")

    receipts = selected["receipts"]
    by_request = grouped(receipts, lambda row: (row["user_id"], row["request_id"]))
    logs = grouped(snapshot["consume_logs"], lambda row: (row["user_id"], row["request_id"]))
    ledgers = grouped(snapshot["ledger"], lambda row: (row["user_id"], row["request_id"]))
    details = []
    for (user_id, request_id), events in sorted(by_request.items()):
        consume = logs[(user_id, request_id)]
        wallet_rows = [row for row in ledgers[(user_id, request_id)] if row["reference_type"] == "speed_relay"]
        base_events = [row for row in events if not row["adjustment"]]
        adjustments = [row for row in events if row["adjustment"]]
        wallet_quota = sum(row["quota"] for row in events if row["funding_source"] == "wallet")
        subscription_quota = sum(row["quota"] for row in events if row["funding_source"] == "subscription")
        start = len(differences)
        context = {"user_id": user_id, "request_id": request_id}
        if adjustments:
            observations.append({**context, "note": "Adjustment event present; consume-log count is compared only for base requests and refund ledger differences remain explicit."})
        if base_events:
            equal("one_base_receipt", len(base_events), 1, **context)
            equal("one_consume_log", len(consume), 1, **context)
            if len(base_events) == 1 and len(consume) == 1:
                event, log = base_events[0], consume[0]
                for field in ("user_id", "token_id", "channel_id", "model_name", "quota", "prompt_tokens", "completion_tokens"):
                    equal("receipt_log_" + field, log[field], event[field], **context)
        # A fresh request has all its ledger rows in the interval. Adjustments
        # of a request that predates baseline must use only the new ledger rows.
        if baseline:
            new_ledger_ids = {row["id"] for row in selected["ledger"]}
            wallet_rows = [row for row in wallet_rows if row["id"] in new_ledger_ids]
        equal("wallet_receipts_equal_ledger_debits", -sum(row["delta"] for row in wallet_rows), wallet_quota, **context)
        unknown = sorted({row["funding_source"] for row in events} - {"wallet", "subscription"})
        equal("known_funding_source", unknown, [], **context)
        details.append({**context, "event_ids": [row["event_id"] for row in events],
                        "consume_log_ids": [row["id"] for row in consume],
                        "ledger_ids": [row["id"] for row in wallet_rows],
                        "key_ids": sorted({row["token_id"] for row in events}),
                        "key_counter_required": any(row["token_id"] > 0 for row in events),
                        "wallet_quota": wallet_quota, "subscription_quota": subscription_quota,
                        "net_quota": sum(row["quota"] for row in events),
                        "adjustment_count": len(adjustments), "passed": len(differences) == start})

    all_receipt_ids = {(row["user_id"], row["request_id"]) for row in snapshot["receipts"]}
    missing_receipts = [row["id"] for row in selected["consume_logs"]
                        if not seeded_display_log(row) and (row["user_id"], row["request_id"]) not in all_receipt_ids]
    equal("nonfixture_consume_logs_have_receipts", missing_receipts, [])
    operations = indexed(snapshot["operations"])
    ledger_by_operation = grouped(snapshot["ledger"], lambda row: row["operation_id"])
    for row in selected["ledger"]:
        equal("ledger_row_balance_delta", row["balance_after"] - row["balance_before"], row["delta"], ledger_id=row["id"])
        equal("ledger_operation_exists", row["operation_id"] in operations, True, ledger_id=row["id"])
    for operation in selected["operations"]:
        rows = ledger_by_operation[operation["id"]]
        equal("operation_rows_total", sum(row["delta"] for row in rows), operation["total_after"] - operation["total_before"], operation_id=operation["id"])

    user_deltas, key_deltas, subscription_deltas = [], [], []
    if baseline:
        old_users = indexed(baseline["users"])
        for user in snapshot["users"]:
            user_id = user["id"]
            old = old_users[user_id]
            changes = {field: user[field] - old[field] for field in ("quota", "quota_paid", "quota_bonus", "quota_reward", "used_quota", "request_count")}
            events = [row for row in receipts if row["user_id"] == user_id]
            rows = [row for row in selected["ledger"] if row["user_id"] == user_id]
            equal("wallet_total_matches_accounts", user["quota"], user["quota_paid"] + user["quota_bonus"] + user["quota_reward"], user_id=user_id)
            equal("wallet_delta_matches_all_ledger", changes["quota"], sum(row["delta"] for row in rows), user_id=user_id)
            for account in ("paid", "bonus", "reward"):
                equal("wallet_account_delta_matches_ledger", changes["quota_" + account], sum(row["delta"] for row in rows if row["account"] == account), user_id=user_id, account=account)
            equal("user_used_delta_matches_receipts", changes["used_quota"], sum(row["quota"] for row in events), user_id=user_id)
            equal("user_count_delta_matches_base_receipts", changes["request_count"], sum(not row["adjustment"] for row in events), user_id=user_id)
            user_deltas.append({"user_id": user_id, "delta": changes})
        old_keys = indexed(baseline["keys"])
        for key in snapshot["keys"]:
            if key["id"] not in old_keys:
                observations.append({"key_id": key["id"], "note": "New key has no baseline counter; current value retained without claiming a measured delta."})
                continue
            change = key["used_quota"] - old_keys[key["id"]]["used_quota"]
            expected = sum(row["quota"] for row in receipts if row["token_id"] == key["id"] and row["user_id"] == key["user_id"])
            equal("key_used_delta_matches_receipts", change, expected, key_id=key["id"], user_id=key["user_id"])
            key_deltas.append({"key_id": key["id"], "user_id": key["user_id"], "used_quota_delta": change,
                               "remain_quota_delta": key["remain_quota"] - old_keys[key["id"]]["remain_quota"]})
        old_subscriptions = indexed(baseline["subscriptions"])
        stable_users = set(USER_IDS)
        for subscription in snapshot["subscriptions"]:
            old = old_subscriptions.get(subscription["id"])
            if old is None or old["quota_period"] != subscription["quota_period"]:
                stable_users.discard(subscription["user_id"])
                observations.append({"subscription_id": subscription["id"], "note": "Subscription added or period changed; aggregate usage delta is not attributed across allowance generations."})
                continue
            subscription_deltas.append({"subscription_id": subscription["id"], "user_id": subscription["user_id"],
                                        "quota_period": subscription["quota_period"],
                                        "amount_used_delta": subscription["amount_used"] - old["amount_used"]})
        current_subscription_ids = set(indexed(snapshot["subscriptions"]))
        for old in baseline["subscriptions"]:
            if old["id"] not in current_subscription_ids:
                stable_users.discard(old["user_id"])
                observations.append({"subscription_id": old["id"], "note": "Subscription removed; usage delta cannot be measured from the retained rows."})
        for user_id in sorted(stable_users):
            equal("subscription_usage_delta_matches_receipts", sum(row["amount_used_delta"] for row in subscription_deltas if row["user_id"] == user_id),
                  sum(row["quota"] for row in receipts if row["user_id"] == user_id and row["funding_source"] == "subscription"), user_id=user_id)

    return {"status": ("passed" if baseline else "history_only") if not differences else "differences_found",
            "balance_delta_measured": baseline is not None, "checks": checks, "differences": differences,
            "baseline_captured_at_utc": baseline["captured_at_utc"] if baseline else None,
            "after_captured_at_utc": snapshot["captured_at_utc"],
            "scope": "new rows since baseline" if baseline else "all retained owned synthetic-user history",
            "selected_counts": {name: len(selected[name]) for name in TABLE_KEYS},
            "base_request_count": sum(not row["adjustment"] for row in receipts),
            "request_details": details, "user_deltas": user_deltas, "key_deltas": key_deltas,
            "subscription_deltas": subscription_deltas,
            "seeded_display_logs_excluded": sum(seeded_display_log(row) for row in selected["consume_logs"]),
            "observations": observations,
            "funding_rules": "Wallet receipts match ledger debits; subscription receipts match aggregate stable-period usage deltas. Token ID 0 requires no API-key counter. Receipt payloads are never selected, so no exact subscription ID is inferred per receipt."}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--state-dir", type=Path, required=True)
    parser.add_argument("--output-dir", type=Path, required=True)
    parser.add_argument("--phase", choices=("baseline", "after"), required=True)
    args = parser.parse_args()
    state = args.state_dir.resolve()
    if state.parent != TASK_RUNTIME.resolve() or not state.name.startswith("local-") or (state / "owner").read_text().strip() != "speed-canvas-local-preview-v1":
        raise SystemExit("Only the owned local UI fixture is supported")
    output = args.output_dir.resolve()
    if not output.is_relative_to(QA / "results/local"):
        raise SystemExit("Output must be a new directory under the local QA evidence tree")
    baseline_path = state / BASELINE_NAME
    if args.phase == "baseline" and baseline_path.exists():
        raise SystemExit("A baseline already exists; preserve it for the after phase")
    snapshot = capture()
    write_new(output / "snapshot.json", snapshot)
    if args.phase == "baseline":
        write_new(baseline_path, snapshot, private=True)
        summary = {"status": "baseline_captured", "balance_delta_measured": False,
                   "captured_at_utc": snapshot["captured_at_utc"],
                   "counts": {name: len(snapshot[name]) for name in TABLE_KEYS}}
    else:
        baseline = json.loads(baseline_path.read_text()) if baseline_path.exists() else None
        if baseline:
            validate_snapshot(baseline)
        summary = reconcile(snapshot, baseline)
    summary.update({"phase": args.phase, "database": DATABASE, "owned_user_ids": list(USER_IDS),
                    "read_only": True, "driver_sha256": snapshot["driver_sha256"], "sql_sha256": snapshot["sql_sha256"]})
    write_new(output / "summary.json", summary)
    print(json.dumps({"status": summary["status"], "phase": args.phase,
                      "differences": len(summary.get("differences", [])), "output_dir": str(output)}))
    return 1 if summary["status"] == "differences_found" else 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as error:
        # Do not emit captured database text or private runtime file contents.
        print(json.dumps({"status": "failed", "error_type": type(error).__name__,
                          "message": str(error) if isinstance(error, RuntimeError) else "Read-only driver could not complete"}), file=sys.stderr)
        sys.exit(1)
