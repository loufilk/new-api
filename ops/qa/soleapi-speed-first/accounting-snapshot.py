#!/usr/bin/env python3
"""Export non-secret accounting evidence from the owned loopback QA database."""
import argparse
import gzip
import hashlib
import json
import os
from pathlib import Path
import subprocess

DSN = "postgres://qa@127.0.0.1:56561/coreupgrade?sslmode=disable"
SQL = """
SELECT jsonb_build_object(
 'at',extract(epoch from clock_timestamp()),
 'users',(SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT id,username,quota,quota_paid,quota_bonus,quota_reward,used_quota,request_count FROM users WHERE id IN (5301,5302) ORDER BY id) x),
 'tokens',(SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT id,user_id,remain_quota,used_quota FROM tokens WHERE id IN (5401,5402) ORDER BY id) x),
 'receipts',(SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT user_id,count(*) AS receipts,count(DISTINCT request_id) AS request_ids,sum(quota) AS quota,sum(prompt_tokens) AS prompt_tokens,sum(completion_tokens) AS completion_tokens FROM speed_billing_receipts WHERE user_id IN (5301,5302) GROUP BY user_id ORDER BY user_id) x),
 'buckets',(SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT user_id,sum(quota) AS quota,sum(request_count) AS requests,sum(prompt_tokens) AS prompt_tokens,sum(completion_tokens) AS completion_tokens FROM speed_billing_usage_buckets WHERE user_id IN (5301,5302) AND token_id=0 AND channel_id=0 AND model_name='' AND use_group='' AND node_name='' GROUP BY user_id ORDER BY user_id) x),
 'logs',(SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT user_id,count(*) AS logs,sum(quota) AS quota FROM logs WHERE user_id IN (5301,5302) AND type=2 GROUP BY user_id ORDER BY user_id) x),
 'legacy_quota_data',(SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT user_id,sum(count) AS requests,sum(quota) AS quota FROM quota_data WHERE user_id IN (5301,5302) GROUP BY user_id ORDER BY user_id) x),
 'database',(SELECT to_jsonb(x) FROM (SELECT xact_commit,xact_rollback,blks_read,blks_hit,tup_returned,tup_fetched,tup_inserted,tup_updated,deadlocks,temp_bytes,blk_read_time,blk_write_time FROM pg_stat_database WHERE datname='coreupgrade') x)
);
"""


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--pg-bin", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    env = {key: val for key, val in os.environ.items() if not key.startswith("PG")}
    env.update(PGCONNECT_TIMEOUT="3", PGPASSFILE="/dev/null", PGSERVICEFILE="/dev/null")
    result = subprocess.run([str(args.pg_bin / "psql"), DSN, "-XqAt", "-v", "ON_ERROR_STOP=1"],
                            input=SQL, text=True, capture_output=True, env=env)
    if result.returncode:
        raise SystemExit("Isolated accounting snapshot failed: " + result.stderr[:500])
    snapshot = json.loads(result.stdout)
    receipt_sql = "COPY (SELECT event_id,request_id,user_id,token_id,quota,created_at,funding_source FROM speed_billing_receipts WHERE user_id IN (5301,5302) ORDER BY created_at,event_id) TO STDOUT WITH (FORMAT CSV, HEADER TRUE);"
    receipt_result = subprocess.run([str(args.pg_bin / "psql"), DSN, "-Xq", "-v", "ON_ERROR_STOP=1"],
                                    input=receipt_sql, text=True, capture_output=True, env=env, timeout=30)
    if receipt_result.returncode:
        raise SystemExit("Isolated per-request receipt export failed")
    receipt_path = args.output.with_suffix(".receipts.csv.gz")
    with receipt_path.open("wb") as raw:
        with gzip.GzipFile(fileobj=raw, mode="wb", compresslevel=6, mtime=0) as compressed:
            compressed.write(receipt_result.stdout.encode())
    snapshot["receipt_export"] = {"file": receipt_path.name, "sha256": hashlib.sha256(receipt_path.read_bytes()).hexdigest()}
    args.output.write_text(json.dumps(snapshot, indent=2) + "\n")
    print(args.output.name)


if __name__ == "__main__":
    main()
