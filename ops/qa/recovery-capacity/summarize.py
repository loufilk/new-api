#!/usr/bin/env python3
"""Offline aggregate-only reader for the existing wallet_lock_timing contract."""
import bisect
import json
import sys

BASE = "240fecb5781a0e5066433a5bb9879621b3d53450"
MARKER = b"wallet_lock_timing "
MAX_LINE = 65536
OPS = ("reservation", "settlement", "recovery_settlement")
METRICS = (
    "tx_return_us", "pool_and_begin_us", "before_wallet_query_us",
    "wallet_lock_query_us", "after_lock_query_to_tx_return_us",
    "transaction_callback_us", "callback_to_tx_return_us",
)
LIMITS = (0, 100, 250, 500, 1000, 2000, 5000, 10000, 20000,
          50000, 100000, 250000, 500000, 1000000, 5000000, 60000000)
REQUIRED = {"operation", "commit_acknowledged", "tx_return_us"}
ALLOWED = set(METRICS) | REQUIRED


def unique_object(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError("duplicate field")
        result[key] = value
    return result


def read_record(raw):
    row = json.loads(raw.decode("utf-8"), object_pairs_hook=unique_object)
    if not isinstance(row, dict) or not REQUIRED <= row.keys() or not row.keys() <= ALLOWED:
        raise ValueError("unsupported schema")
    if row["operation"] not in OPS or type(row["commit_acknowledged"]) is not bool:
        raise ValueError("unsupported category")
    for key in METRICS:
        if key in row and (type(row[key]) is not int or not 0 <= row[key] <= 2**63 - 1):
            raise ValueError("invalid duration")
        if key in row and row[key] > row["tx_return_us"]:
            raise ValueError("invalid stage duration")
    return row


def empty_histogram():
    return {"samples": 0, "sum_us": 0, "max_us": None, "bins": [0] * (len(LIMITS) + 1)}


def observe(histogram, value):
    histogram["samples"] += 1
    histogram["sum_us"] += value
    histogram["max_us"] = value if histogram["max_us"] is None else max(histogram["max_us"], value)
    histogram["bins"][bisect.bisect_left(LIMITS, value)] += 1


def upper_quantile(histogram, percent):
    target = (histogram["samples"] * percent + 99) // 100
    if not target:
        return None
    count = 0
    for index, value in enumerate(histogram["bins"]):
        count += value
        if count >= target:
            return LIMITS[index] if index < len(LIMITS) else None
    return None


def summarize(stream):
    groups = {op: {ack: {"records": 0, "metrics": {key: empty_histogram() for key in METRICS}}
                   for ack in ("acknowledged", "unacknowledged")} for op in OPS}
    counts = {"input_lines": 0, "ignored_lines": 0, "oversized_lines": 0,
              "invalid_records": 0, "accepted_records": 0}
    while True:
        line = stream.readline(MAX_LINE + 1)
        if not line:
            break
        counts["input_lines"] += 1
        if len(line) > MAX_LINE:
            counts["oversized_lines"] += 1
            while not line.endswith(b"\n"):
                line = stream.readline(MAX_LINE + 1)
                if not line:
                    break
            continue
        if MARKER not in line:
            counts["ignored_lines"] += 1
            continue
        try:
            row = read_record(line.split(MARKER, 1)[1].strip())
        except (UnicodeError, ValueError, TypeError, RecursionError):
            counts["invalid_records"] += 1
            continue
        group = groups[row["operation"]]["acknowledged" if row["commit_acknowledged"] else "unacknowledged"]
        group["records"] += 1
        counts["accepted_records"] += 1
        for key in METRICS:
            if key in row:
                observe(group["metrics"][key], row[key])
    for operation in groups.values():
        for group in operation.values():
            for histogram in group["metrics"].values():
                for percent in (50, 95, 99):
                    histogram[f"p{percent}_upper_bound_us"] = upper_quantile(histogram, percent)
    return {
        "schema": "newapi-wallet-stage-aggregate-v1", "contract_base": BASE,
        "counts": counts, "groups": groups,
        "noncumulative_bin_upper_bounds_us": [*LIMITS, None],
        "limitations": [
            "Sampled transactions, not unique requests; retries/replays are not deduplicated.",
            "Unacknowledged is not proof of rollback; missing stages are not zero.",
            "Pool-and-begin includes checkout, connection setup and BEGIN, not pure pool wait.",
            "Wallet query includes lock wait, SQL execution, transport and scan.",
            "After-wallet-query is a client-side hold proxy, not the exact server release instant.",
            "Pre-settlement snapshot, recovery claim, failure recording, cache refresh and total recovery pass are outside these samples.",
            "No DBStats checkout counters exist in this source contract; pool attribution remains unproved.",
            "Percentiles are fixed-bucket upper bounds; null means no samples or overflow bucket. Inspect counts and bins.",
            "This report is not an admission, capacity, financial or performance acceptance gate.",
        ],
    }


def main():
    try:
        report = summarize(sys.stdin.buffer)
    except OSError:
        print('{"schema":"newapi-wallet-stage-aggregate-v1","error":"input_unreadable"}')
        return 2
    print(json.dumps(report, separators=(",", ":"), sort_keys=True))
    counts = report["counts"]
    return 2 if counts["invalid_records"] or counts["oversized_lines"] or not counts["accepted_records"] else 0


if __name__ == "__main__":
    raise SystemExit(main())
