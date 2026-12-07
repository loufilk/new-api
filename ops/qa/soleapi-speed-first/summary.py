#!/usr/bin/env python3
"""Join original upstream IDs to measure first-byte gateway overhead by cohort."""
import argparse
import collections
import json
import math
import pathlib


def distribution(values):
    values = sorted(values)
    return {
        str(q): values[max(0, math.ceil(len(values) * q) - 1)] if values else None
        for q in (.5, .95, .99)
    }


def summarize(directory):
    clients = [json.loads(line) for line in (directory / "client.jsonl").read_text().splitlines() if line]
    upstream = {}
    repeated_ids = 0
    for line in (directory / "mock.jsonl").read_text().splitlines():
        row = json.loads(line)
        identity = row["upstream_attempt_id"]
        repeated_ids += identity in upstream
        upstream[identity] = row
    summary = {}
    for cohort in ("hot", "control"):
        rows = [row for row in clients if row["account"] == cohort]
        good = [row for row in rows if row["outcome"] == "success"]
        joined = [(row, upstream[row["upstream_attempt_id"]]) for row in good
                  if row.get("upstream_attempt_id") in upstream]
        summary[cohort] = {
            "requests": len(rows),
            "outcomes": dict(collections.Counter(row["outcome"] for row in rows)),
            "first_ms": distribution([row["first_ms"] for row in good]),
            "first_minus_mock_ms": distribution([row["first_ms"] - mock["first_ms"] for row, mock in joined]),
            "schedule_lag_ms": distribution([row["schedule_lag_ms"] for row in rows]),
            "matched_upstream_requests": len(joined),
            "rejections": dict(collections.Counter(str(row.get("error_code")) for row in rows
                                                  if row["outcome"] == "gateway_reject")),
        }
    summary["mock_attempts"] = len(upstream)
    summary["repeated_mock_ids"] = repeated_ids
    return summary


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=pathlib.Path, help="directory containing client.jsonl and mock.jsonl")
    args = parser.parse_args()
    summary = summarize(args.directory)
    (args.directory / "speed-summary.json").write_text(json.dumps(summary, indent=2) + "\n")
    print(json.dumps(summary, indent=2))
