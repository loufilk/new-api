#!/usr/bin/env python3
"""Reconcile the isolated speed fixture using an explicit non-secret file list."""

import argparse
import csv
import gzip
import hashlib
import json
import math
from collections import Counter, defaultdict
from datetime import datetime, timezone
from decimal import Decimal, ROUND_HALF_UP
from pathlib import Path


def open_input(path, mode="rt"):
    """Prefer the logical file, otherwise read its same-named gzip archive."""
    source = path if path.is_file() else path.with_name(path.name + ".gz")
    options = {} if "b" in mode else {"encoding": "utf-8", "newline": ""}
    if source.suffix == ".gz":
        return gzip.open(source, mode, **options)
    return source.open(mode, **options)


def input_exists(path):
    return path.is_file() or path.with_name(path.name + ".gz").is_file()


def input_sha256(path):
    digest = hashlib.sha256()
    with open_input(path, "rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(block)
    return digest.hexdigest()


def read_json(path):
    with open_input(path) as stream:
        return json.load(stream)


def read_jsonl(path):
    with open_input(path) as stream:
        return [json.loads(line) for line in stream if line.strip()]


def duplicates(values):
    counts = Counter(values)
    repeated = {value: count for value, count in counts.items() if count > 1}
    return {
        "distinct_duplicated_ids": len(repeated),
        "extra_rows": sum(count - 1 for count in repeated.values()),
        "examples": dict(sorted(repeated.items())[:10]),
    }


def distribution(values):
    ordered = sorted(float(value) for value in values if value is not None)
    if not ordered:
        return {"samples": 0}
    return {
        "samples": len(ordered),
        "min": ordered[0],
        "p50": ordered[math.ceil(len(ordered) * 0.50) - 1],
        "p95": ordered[math.ceil(len(ordered) * 0.95) - 1],
        "p99": ordered[math.ceil(len(ordered) * 0.99) - 1],
        "max": ordered[-1],
        "mean": sum(ordered) / len(ordered),
        "negative_samples": sum(value < 0 for value in ordered),
    }


def samples(values):
    return {"count": len(values), "examples": sorted(values)[:10]}


def successful(row):
    return row.get("outcome") == "success" and row.get("status") == 200


def index_unique(rows, key, label):
    output = {}
    for row in rows or []:
        identifier = row[key]
        if identifier in output:
            raise ValueError(f"ambiguous {label}: duplicate {key}={identifier}")
        output[identifier] = row
    return output


def account_identities(before):
    identities = {}
    for user in before["users"]:
        name = user["username"]
        if not name.startswith("coreqa_"):
            continue
        account = name.removeprefix("coreqa_")
        tokens = [token for token in before["tokens"] if token["user_id"] == user["id"]]
        if len(tokens) != 1 or account in identities:
            raise ValueError(f"ambiguous public fixture identity for {account}")
        identities[account] = {"user_id": user["id"], "token_id": tokens[0]["id"]}
    return identities


def contract_quota(contract):
    if contract["mode"] != "ratio" or contract["rounding"] != "positive-half-away-from-zero":
        raise ValueError("unsupported explicit fixture pricing contract")
    raw = (
        Decimal(contract["prompt_tokens"])
        + Decimal(contract["completion_tokens"]) * Decimal(contract["completion_ratio"])
    ) * Decimal(contract["model_ratio"]) * Decimal(contract["group_ratio"])
    if raw < 0:
        raise ValueError("fixture contract must produce a positive charge")
    return raw, int(raw.quantize(Decimal("1"), rounding=ROUND_HALF_UP))


def latency_summary(rows, mock_by_attempt):
    paired = []
    missing = 0
    mismatched = 0
    for row in rows:
        matches = mock_by_attempt.get(row.get("upstream_attempt_id"), [])
        if len(matches) != 1 or row.get("first_ms") is None or matches[0].get("first_ms") is None:
            missing += 1
            continue
        if matches[0]["fixture_id"] != row["fixture_id"]:
            mismatched += 1
            continue
        paired.append(row["first_ms"] - matches[0]["first_ms"])
    return {
        "requests": len(rows),
        "successes": sum(successful(row) for row in rows),
        "outcomes": dict(Counter(str(row.get("outcome")) for row in rows)),
        "ttfb_ms": distribution(row.get("first_ms") for row in rows),
        "paired_first_minus_mock_ms": distribution(paired),
        "schedule_lag_ms": distribution(row.get("schedule_lag_ms") for row in rows),
        "unmatched_first_byte_pairs": missing,
        "mismatched_fixture_pairs": mismatched,
    }


def phase_report(root, phase, contract):
    clients = read_jsonl(root / phase / "client.jsonl")
    mocks = read_jsonl(root / phase / "mock.jsonl")
    summary = read_json(root / phase / "client.summary.json")
    clock = read_json(root / phase / "load-clock.json")
    by_attempt = defaultdict(list)
    for mock in mocks:
        by_attempt[mock.get("upstream_attempt_id")].append(mock)
    client_fixture_ids = {row["fixture_id"] for row in clients}
    mock_fixture_ids = {row["fixture_id"] for row in mocks}
    account_report = {}
    for account in sorted({row["account"] for row in clients}):
        account_rows = [row for row in clients if row["account"] == account]
        per_minute = defaultdict(list)
        for row in account_rows:
            per_minute[int(row["scheduled_ms"] // 60000)].append(row)
        account_report[account] = latency_summary(account_rows, by_attempt)
        account_report[account]["per_minute"] = [
            {"minute": minute + 1, "scheduled_start_seconds": minute * 60,
             **latency_summary(rows, by_attempt)}
            for minute, rows in sorted(per_minute.items())
        ]
    mock_contract_errors = [
        row["fixture_id"] for row in mocks
        if row.get("input") != contract["prompt_tokens"]
        or row.get("output") != contract["completion_tokens"]
        or row.get("model") != contract["model"]
    ]
    result = {
        "load_clock": clock,
        "planned_requests": summary["planned"],
        "client_rows": len(clients),
        "client_rows_minus_planned": len(clients) - summary["planned"],
        "retry_count": summary["retry_count"],
        "arrival_seconds": summary.get("arrival_seconds"),
        "drain_seconds": summary.get("drain_seconds"),
        "active_after_drain": summary.get("active_after_drain"),
        "duplicate_client_fixture_ids": duplicates(row["fixture_id"] for row in clients),
        "duplicate_client_request_ids": duplicates(row["request_id"] for row in clients if row.get("request_id")),
        "successes_without_request_id": sum(successful(row) and not row.get("request_id") for row in clients),
        "mock_attempts": len(mocks),
        "duplicate_mock_fixture_ids": duplicates(row["fixture_id"] for row in mocks),
        "duplicate_mock_attempt_ids": duplicates(row["upstream_attempt_id"] for row in mocks),
        "client_fixture_ids_without_mock": samples(client_fixture_ids - mock_fixture_ids),
        "mock_fixture_ids_without_client": samples(mock_fixture_ids - client_fixture_ids),
        "mock_contract_errors": samples(mock_contract_errors),
        "accounts": account_report,
    }
    stat_path = root / phase / "stat.jsonl"
    if input_exists(stat_path):
        stat_rows = read_jsonl(stat_path)
        stat_by_minute = defaultdict(list)
        for row in stat_rows:
            stat_by_minute[int(row["scheduled_seconds"] // 60)].append(row)
        result["control_stat_queries"] = {
            "queries": len(stat_rows),
            "successful": sum(row.get("status") == 200 and row.get("success") is True for row in stat_rows),
            "duration_ms": distribution(row.get("duration_ms") for row in stat_rows),
            "schedule_lag_ms": distribution(row.get("schedule_lag_ms") for row in stat_rows),
            "per_minute": [
                {"minute": minute + 1, "queries": len(rows),
                 "successful": sum(row.get("status") == 200 and row.get("success") is True for row in rows),
                 "duration_ms": distribution(row.get("duration_ms") for row in rows)}
                for minute, rows in sorted(stat_by_minute.items())
            ],
        }
    return result, clients


def snapshot_comparison(before, after, clients, identities, contract, expected_quota):
    before_users = index_unique(before["users"], "id", "before user")
    after_users = index_unique(after["users"], "id", "after user")
    before_tokens = index_unique(before["tokens"], "id", "before token")
    after_tokens = index_unique(after["tokens"], "id", "after token")
    comparisons = {}
    for account, identity in identities.items():
        count = sum(successful(row) and row["account"] == account for row in clients)
        quota = count * expected_quota
        user_id, token_id = identity["user_id"], identity["token_id"]
        checks = {}
        for column, expected in {
            "quota": -quota, "quota_paid": -quota, "quota_bonus": 0, "quota_reward": 0,
            "used_quota": quota, "request_count": count,
        }.items():
            actual = after_users[user_id][column] - before_users[user_id][column]
            checks[f"user.{column}"] = {"actual_delta": actual, "expected_delta": expected, "error": actual - expected}
        for column, expected in {"remain_quota": -quota, "used_quota": quota}.items():
            actual = after_tokens[token_id][column] - before_tokens[token_id][column]
            checks[f"token.{column}"] = {"actual_delta": actual, "expected_delta": expected, "error": actual - expected}
        for section, expected_columns in {
            "buckets": {"quota": quota, "requests": count,
                        "prompt_tokens": count * contract["prompt_tokens"],
                        "completion_tokens": count * contract["completion_tokens"]},
            "receipts": {"quota": quota, "receipts": count, "request_ids": count,
                         "prompt_tokens": count * contract["prompt_tokens"],
                         "completion_tokens": count * contract["completion_tokens"]},
        }.items():
            earlier = index_unique(before.get(section), "user_id", f"before {section}").get(user_id, {})
            later = index_unique(after.get(section), "user_id", f"after {section}").get(user_id, {})
            for column, expected in expected_columns.items():
                actual = later.get(column, 0) - earlier.get(column, 0)
                checks[f"{section}.{column}"] = {"actual_delta": actual, "expected_delta": expected, "error": actual - expected}
        comparisons[account] = {
            **identity, "successful_requests": count, "expected_quota": quota,
            "mismatched_fields": sum(check["error"] != 0 for check in checks.values()), "checks": checks,
        }
    return comparisons


def receipt_reconciliation(path, clients, identities, expected_quota):
    required = {"event_id", "request_id", "user_id", "token_id", "quota", "created_at", "funding_source"}
    with open_input(path) as stream:
        reader = csv.DictReader(stream)
        if not required.issubset(set(reader.fieldnames or [])):
            raise ValueError("receipt export lacks required public columns")
        receipts = [{key: row[key] for key in required} for row in reader]
    for row in receipts:
        for key in ("user_id", "token_id", "quota", "created_at"):
            row[key] = int(row[key])
    by_request = defaultdict(list)
    for row in receipts:
        by_request[row["request_id"]].append(row)
    by_client_request = defaultdict(list)
    for row in clients:
        if row.get("request_id"):
            by_client_request[row["request_id"]].append(row)
    expected_clients = {key: rows[0] for key, rows in by_client_request.items() if any(successful(row) for row in rows)}
    expected_ids, actual_ids = set(expected_clients), set(by_request)
    wrong_user, wrong_token, wrong_quota, wrong_source = [], [], [], []
    for request_id in sorted(expected_ids & actual_ids):
        client = expected_clients[request_id]
        identity = identities[client["account"]]
        for row in by_request[request_id]:
            public_row = {key: row[key] for key in ("event_id", "request_id", "user_id", "token_id", "quota", "funding_source")}
            if row["user_id"] != identity["user_id"]:
                wrong_user.append(public_row)
            if row["token_id"] != identity["token_id"]:
                wrong_token.append(public_row)
            if row["quota"] != expected_quota:
                wrong_quota.append(public_row)
            if row["funding_source"] != "wallet":
                wrong_source.append(public_row)
    result = {
        "status": "complete", "receipt_rows": len(receipts), "successful_unique_client_request_ids": len(expected_ids),
        "empty_receipt_event_ids": sum(not row["event_id"] for row in receipts),
        "empty_receipt_request_ids": sum(not row["request_id"] for row in receipts),
        "missing_receipt_request_ids": samples(expected_ids - actual_ids),
        "unexpected_receipt_request_ids": samples(actual_ids - expected_ids),
        "duplicate_receipt_request_ids": duplicates(row["request_id"] for row in receipts),
        "duplicate_receipt_event_ids": duplicates(row["event_id"] for row in receipts),
        "duplicate_client_request_ids": duplicates(row["request_id"] for row in clients if row.get("request_id")),
        "wrong_user_rows": {"count": len(wrong_user), "examples": wrong_user[:10]},
        "wrong_token_rows": {"count": len(wrong_token), "examples": wrong_token[:10]},
        "wrong_quota_rows": {"count": len(wrong_quota), "examples": wrong_quota[:10]},
        "wrong_funding_source_rows": {"count": len(wrong_source), "examples": wrong_source[:10]},
        "total_receipt_quota": sum(row["quota"] for row in receipts),
        "expected_client_quota": sum(successful(row) for row in clients) * expected_quota,
    }
    result["receipt_quota_minus_expected"] = result["total_receipt_quota"] - result["expected_client_quota"]
    result["by_account"] = {}
    for account, identity in identities.items():
        owned = [row for row in receipts if row["user_id"] == identity["user_id"]]
        account_ids = {request_id for request_id, row in expected_clients.items() if row["account"] == account}
        actual_account_ids = {row["request_id"] for row in owned}
        result["by_account"][account] = {
            **identity, "rows": len(owned), "quota": sum(row["quota"] for row in owned),
            "missing_client_ids": samples(account_ids - actual_account_ids),
            "unexpected_client_ids": samples(actual_account_ids - account_ids),
        }
    return result, receipts


def cross_source_comparison(before, after, receipts, identities):
    users_before = index_unique(before["users"], "id", "before user")
    users_after = index_unique(after["users"], "id", "after user")
    keys_before = index_unique(before["tokens"], "id", "before token")
    keys_after = index_unique(after["tokens"], "id", "after token")
    buckets_before = index_unique(before.get("buckets"), "user_id", "before bucket")
    buckets_after = index_unique(after.get("buckets"), "user_id", "after bucket")
    result = {}
    for account, identity in identities.items():
        user_id, token_id = identity["user_id"], identity["token_id"]
        user_receipt_quota = sum(row["quota"] for row in receipts if row["user_id"] == user_id)
        token_receipt_quota = sum(row["quota"] for row in receipts if row["token_id"] == token_id)
        wallet_debit = users_before[user_id]["quota"] - users_after[user_id]["quota"]
        token_debit = keys_before[token_id]["remain_quota"] - keys_after[token_id]["remain_quota"]
        bucket_quota = buckets_after.get(user_id, {}).get("quota", 0) - buckets_before.get(user_id, {}).get("quota", 0)
        result[account] = {
            "wallet_debit": wallet_debit, "user_receipt_quota": user_receipt_quota,
            "wallet_minus_receipts": wallet_debit - user_receipt_quota,
            "token_debit": token_debit, "token_receipt_quota": token_receipt_quota,
            "token_minus_receipts": token_debit - token_receipt_quota,
            "total_bucket_quota": bucket_quota, "bucket_minus_receipts": bucket_quota - user_receipt_quota,
        }
    return result


def write_latency_outputs(root, phase):
    fields = ["phase", "account", "minute", "requests", "successes", "ttfb_p95_ms", "ttfb_p99_ms",
              "first_minus_mock_p95_ms", "first_minus_mock_p99_ms", "schedule_lag_p95_ms", "schedule_lag_p99_ms"]
    with (root / "latency-per-minute.csv").open("w", encoding="utf-8", newline="") as stream:
        writer = csv.DictWriter(stream, fieldnames=fields)
        writer.writeheader()
        for account, detail in phase["accounts"].items():
            for minute in detail["per_minute"]:
                writer.writerow({
                    "phase": "phase300", "account": account, "minute": minute["minute"],
                    "requests": minute["requests"], "successes": minute["successes"],
                    "ttfb_p95_ms": minute["ttfb_ms"]["p95"], "ttfb_p99_ms": minute["ttfb_ms"]["p99"],
                    "first_minus_mock_p95_ms": minute["paired_first_minus_mock_ms"]["p95"],
                    "first_minus_mock_p99_ms": minute["paired_first_minus_mock_ms"]["p99"],
                    "schedule_lag_p95_ms": minute["schedule_lag_ms"]["p95"],
                    "schedule_lag_p99_ms": minute["schedule_lag_ms"]["p99"],
                })
    if "control_stat_queries" in phase:
        (root / "background-stat-summary.json").write_text(
            json.dumps(phase["control_stat_queries"], ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--directory", type=Path, required=True, help="Completed, public fixture evidence directory")
    parser.add_argument("--stage", choices=("phase60", "final"), required=True)
    args = parser.parse_args()
    root = args.directory.resolve()
    contract = read_json(root / "fixture-contract.json")
    before = read_json(root / "before.json")
    after60 = read_json(root / "after60.json")
    identities = account_identities(before)
    raw_quota, expected_quota = contract_quota(contract)
    phases = ("phase60", "phase300") if args.stage == "final" else ("phase60",)
    with open_input(root / "source-commit.txt") as stream:
        source_commit = stream.read().strip()
    report = {
        "schema": "soleapi-speed-independent-reconciliation-v1",
        "generated_at_utc": datetime.now(timezone.utc).isoformat(),
        "stage": args.stage, "source_commit": source_commit,
        "pricing": {"contract": contract, "formula": "(prompt_tokens + completion_tokens * completion_ratio) * model_ratio * group_ratio",
                    "raw_quota": str(raw_quota), "rounded_quota_per_request": expected_quota},
        "identity_source": "before.json users.username coreqa_<account> plus the unique token owned by that user",
        "identities": identities,
        "latency_method": {"quantiles": "nearest-rank: sorted[ceil(n*p)-1]", "unit": "milliseconds",
                           "minute_assignment": "floor(client scheduled_ms / 60000); minutes are 1-based",
                           "ttfb": "client first_ms", "paired_difference": "client first_ms minus mock first_ms, joined by upstream_attempt_id and confirmed fixture_id; includes local transport and scheduling, without clamping negative values"},
        "phases": {},
    }
    phase_clients = {}
    used = ["fixture-contract.json", "before.json", "after60.json", "source-commit.txt"]
    for phase in phases:
        report["phases"][phase], phase_clients[phase] = phase_report(root, phase, contract)
        used += [f"{phase}/{name}" for name in ("client.jsonl", "mock.jsonl", "client.summary.json", "load-clock.json")]
        if input_exists(root / phase / "stat.jsonl"):
            used.append(f"{phase}/stat.jsonl")
    report["after60_vs_before"] = snapshot_comparison(before, after60, phase_clients["phase60"], identities, contract, expected_quota)
    if args.stage == "final":
        after300 = read_json(root / "after300.json")
        all_clients = phase_clients["phase60"] + phase_clients["phase300"]
        report["after300_vs_before_cumulative"] = snapshot_comparison(before, after300, all_clients, identities, contract, expected_quota)
        report["after300_vs_after60_incremental"] = snapshot_comparison(after60, after300, phase_clients["phase300"], identities, contract, expected_quota)
        report["receipt_rows"], receipts = receipt_reconciliation(root / "after300.receipts.csv", all_clients, identities, expected_quota)
        report["cross_source_cumulative"] = cross_source_comparison(before, after300, receipts, identities)
        used += ["after300.json", "after300.receipts.csv"]
    else:
        report["receipt_rows"] = {"status": "awaiting_after300_export", "row_level_checks_available": False}
    report["input_hash_basis"] = "SHA256 of uncompressed logical file contents; compression does not change the logical filename or digest"
    report["inputs_sha256"] = {name: input_sha256(root / name) for name in used}
    report["script_sha256"] = hashlib.sha256(Path(__file__).read_bytes()).hexdigest()
    target = root / ("reconciliation.json" if args.stage == "final" else "reconciliation-phase60.json")
    target.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n")
    if args.stage == "final":
        write_latency_outputs(root, report["phases"]["phase300"])
    print(json.dumps({"output": str(target), "stage": args.stage, "quota_per_request": expected_quota,
                      "requests": {phase: len(rows) for phase, rows in phase_clients.items()},
                      "after60_mismatched_fields": sum(row["mismatched_fields"] for row in report["after60_vs_before"].values()),
                      "receipt_rows_status": report["receipt_rows"]["status"]}, ensure_ascii=False))


if __name__ == "__main__":
    main()
