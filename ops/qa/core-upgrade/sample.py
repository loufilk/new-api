#!/usr/bin/env python3
"""Lightweight resource observations; never the exact queue or ledger gate.

The owned isolated database's activity and relation statistics are sampled, not
its receipt rows. Receipt counts are explicitly unavailable at each sample;
quiet-drain and terminal repeatable-read export retain exact evidence in run.sh.
Only lock-waiting backends in the exact current database contribute to blocked;
blockers themselves may hold shared objects elsewhere in the isolated cluster.
Observation can miss short waits. Relation estimates/counters can lag or reset;
none is a receipt/state count or a before/after conservation proof. This query
uses a catalog stats view, so it never relies on a receipt index or heap scan.
"""
import json
import pathlib
import subprocess
import sys
import time
import urllib.request

ISOLATED_DB = "postgres://qa@127.0.0.1:56561/coreupgrade?sslmode=disable"
PG_QUERY = """
WITH database_sample AS MATERIALIZED (
    SELECT datid, numbackends, xact_commit, xact_rollback, deadlocks,
           temp_bytes, blks_read, blks_hit
    FROM pg_catalog.pg_stat_database
    WHERE datname = pg_catalog.current_database()
), activity_sample AS MATERIALIZED (
    SELECT pid, state, wait_event_type, wait_event
    FROM pg_catalog.pg_stat_activity
    WHERE datid = (SELECT datid FROM database_sample)
      AND pid <> pg_catalog.pg_backend_pid()
), lock_waiters AS MATERIALIZED (
    SELECT pid FROM activity_sample WHERE wait_event_type = 'Lock'
)
SELECT pg_catalog.json_build_object(
    'activity', (SELECT pg_catalog.json_agg(s) FROM (
        SELECT state, wait_event_type, wait_event, count(*)
        FROM activity_sample GROUP BY 1, 2, 3
    ) s),
    'blocked', (SELECT count(*) FROM lock_waiters
        WHERE pg_catalog.cardinality(pg_catalog.pg_blocking_pids(pid)) > 0),
    'db', (SELECT pg_catalog.row_to_json(s) FROM (
        SELECT numbackends, xact_commit, xact_rollback, deadlocks,
               temp_bytes, blks_read, blks_hit FROM database_sample
    ) s),
    'receipts', NULL::pg_catalog.json,
    'receipt_counts_status', 'not_scanned_exact_export_separate',
    'receipt_table_estimates', (SELECT pg_catalog.row_to_json(s) FROM (
        SELECT n_live_tup, n_dead_tup, n_tup_ins, n_tup_upd
        FROM pg_catalog.pg_stat_user_tables
        WHERE schemaname = 'public' AND relname = 'billing_finalizations'
    ) s)
)
"""


def postgres_sample():
    try:
        result = subprocess.run(
            ["psql", ISOLATED_DB, "-XAt", "-v", "ON_ERROR_STOP=1", "-c", PG_QUERY],
            capture_output=True, text=True, timeout=3,
        )
        if result.returncode != 0:
            return {"query_error": result.returncode}
        witness = json.loads(result.stdout)
        if (type(witness) is not dict or type(witness.get("db")) is not dict or
                type(witness.get("blocked")) is not int or witness["blocked"] < 0):
            return {"query_error": "incomplete_sample"}
        return witness
    except (OSError, subprocess.TimeoutExpired, ValueError, RecursionError):
        return {"query_error": "timeout_or_invalid_json"}


def main():
    out_path, *raw_pids = sys.argv[1:]
    pids = [int(pid) for pid in raw_pids]
    with open(out_path, "w", buffering=1) as out:
        while True:
            row = {"time": time.time(), "processes": {}}
            for pid in pids:
                try:
                    stat = pathlib.Path(f"/proc/{pid}/stat").read_text().split()
                    row["processes"][pid] = {
                        "cpu_user_ticks": int(stat[13]), "cpu_system_ticks": int(stat[14]),
                        "rss_pages": int(stat[23]), "threads": int(stat[19]),
                        "fd": len(list(pathlib.Path(f"/proc/{pid}/fd").iterdir())),
                    }
                except (FileNotFoundError, ProcessLookupError):
                    row["processes"][pid] = {"exited": True}
            row["pg"] = postgres_sample()
            try:
                with urllib.request.urlopen("http://127.0.0.1:56564/state", timeout=2) as response:
                    row["upstream"] = json.load(response)
            except Exception:
                row["upstream"] = {"error": "state_unavailable"}
            row["loadavg"] = pathlib.Path("/proc/loadavg").read_text().strip()
            row["memory_kb"] = {
                line.split(":")[0]: int(line.split()[1])
                for line in pathlib.Path("/proc/meminfo").read_text().splitlines()
                if line.startswith(("MemTotal:", "MemAvailable:", "SwapFree:"))
            }
            out.write(json.dumps(row, separators=(",", ":")) + "\n")
            time.sleep(2)


if __name__ == "__main__":
    main()
