#!/usr/bin/env python3
"""Observe genuine terminal owners/logs before grant close; never change recovery rows."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import time

from common import read_json, require, strict_json, write_json


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--infra", type=Path, required=True)
    parser.add_argument("--timeout-seconds", type=int, default=180)
    parser.add_argument("--analytics", action="store_true")
    args = parser.parse_args()
    infra = read_json(args.infra)
    require(infra.get("synthetic_only") is True, "owned fixture required")
    root = Path(infra["root"])
    env = {**os.environ, "LD_LIBRARY_PATH": infra["pg_lib_dir"], "PGOPTIONS": "-c statement_timeout=5000 -c lock_timeout=500"}
    sql = """SELECT json_build_object(
      'owners',(SELECT count(*) FROM billing_finalizations),
      'unresolved',(SELECT count(*) FROM billing_finalizations WHERE state NOT IN ('settled','refunded','released','lane_settled_v1','lane_refunded_v1') OR next_retry_at<>0 OR settlement_log_retry_at<>0),
      'usage_missing',(SELECT count(*) FROM billing_finalizations o WHERE state IN ('settled','lane_settled_v1') AND NOT EXISTS(SELECT 1 FROM logs l WHERE l.request_id=o.request_id AND l.type=2)),
      'lane_statistics_pending',(SELECT count(*) FROM billing_lane_projection_pending_v1),
      'lane_log_pending',(SELECT count(*) FROM billing_lane_log_pending_v1),
      'lane_log_parked',(SELECT count(*) FROM billing_lane_log_pending_v1 WHERE next_retry_at=0),
      'lane_log_errors',(SELECT coalesce(json_object_agg(last_error_code,n),'{}') FROM
        (SELECT last_error_code,count(*) n FROM billing_lane_log_pending_v1 GROUP BY last_error_code)s),
      'projection_pending',(SELECT count(*) FROM billing_projection_events WHERE delivered_at=0),
      'export_pending',(SELECT count(*) FROM billing_projection_events e WHERE NOT EXISTS(SELECT 1 FROM billing_projection_deliveries d WHERE d.request_id=e.request_id AND d.delivered_at>0)))"""
    deadline, samples = time.monotonic() + args.timeout_seconds, []
    while True:
        result = subprocess.run([str(Path(infra["pg_bin_dir"]) / "psql"), infra["pg_dsn"], "-XqAt", "-v", "ON_ERROR_STOP=1", "-c", sql],
            env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, timeout=10)
        require(result.returncode == 0, "read-only financial drain probe failed")
        row = strict_json(result.stdout)
        row["observed_wall"] = time.time()
        if samples:
            prior = samples[max(0, len(samples) - 10)]
            elapsed = row["observed_wall"] - prior["observed_wall"]
            require(elapsed > 0, "drain observation clock moved backwards")
            row["observed_drain_rates"] = {}
            for name in ("unresolved", "lane_statistics_pending", "lane_log_pending", "projection_pending", "export_pending"):
                rate = (prior[name] - row[name]) / elapsed
                row["observed_drain_rates"][name] = {"rows_per_second": rate,
                    "remaining_seconds_at_observed_rate": row[name] / rate if rate > 0 else None}
        samples.append(row)
        write_json(root / "drain-observations.json", samples)
        require(row["lane_log_parked"] == 0,
                "original lane log jobs are parked and require diagnosis: " + json.dumps(row["lane_log_errors"]))
        if row["owners"] > 0 and row["unresolved"] == row["usage_missing"] == row["lane_statistics_pending"] == row["lane_log_pending"] == 0 and (
                not args.analytics or row["projection_pending"] == row["export_pending"] == 0):
            print(json.dumps(row))
            return
        require(time.monotonic() < deadline, "original owner/usage/projection work remained after the drain deadline")
        time.sleep(1)


if __name__ == "__main__":
    main()
