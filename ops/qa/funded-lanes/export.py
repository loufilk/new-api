#!/usr/bin/env python3
"""Export raw rows in one read-only PG snapshot from the owned fixture identity."""
import argparse
import os
from pathlib import Path
import subprocess

from common import EvidenceWriter, evidence_minimum_mib, read_json, require, strict_json, write_json

AFTER = {
    "owners": "SELECT request_id,user_id,token_id,token_fingerprint,source,state,actual_quota,pre_consumed,source_held,token_held,paid,bonus,reward,lane_id_v1,lane_epoch_v1,lane_generation_v1,lane_quote_v1,lane_token_revision_v1,lane_user_auth_version_v1,lane_user_revision_v1,last_error_code,next_retry_at,settlement_log_retry_at,attempts FROM billing_finalizations ORDER BY request_id",
    "grants": "SELECT * FROM billing_lane_grants_v1 ORDER BY lane_id,funding_epoch",
    "funding-transfers": "SELECT * FROM billing_lane_transfers_v1 ORDER BY transfer_id",
    "returns": "SELECT * FROM billing_lane_returns_v1 ORDER BY return_id",
    "used-returns": "SELECT * FROM billing_lane_used_returns_v1 ORDER BY return_id",
    "settlements": "SELECT * FROM billing_lane_settlement_events_v1 ORDER BY request_id",
    "cancellations": "SELECT * FROM billing_lane_cancellation_events_v1 ORDER BY request_id",
    "usage-evidence": "SELECT * FROM billing_lane_usage_evidence_v1 ORDER BY request_id",
    "lane-applied": "SELECT * FROM billing_lane_projection_applied_v1 ORDER BY request_id",
    "lane-pending": "SELECT * FROM billing_lane_projection_pending_v1 ORDER BY request_id",
    "lane-totals": "SELECT * FROM billing_lane_projection_totals_v1 ORDER BY lane_id,funding_epoch",
    "lane-log-pending": "SELECT * FROM billing_lane_log_pending_v1 ORDER BY request_id",
    "ledger": "SELECT l.id AS ledger_id,l.operation_id,o.idempotency_key,l.request_id,l.user_id,l.account,l.delta,l.balance_before,l.balance_after,o.operation,l.reference_type,l.reference_id,l.reason FROM balance_ledger l JOIN balance_ledger_operations o ON o.id=l.operation_id ORDER BY l.id",
    "usage": 'SELECT id AS log_id,request_id,upstream_request_id,user_id,token_id,channel_id,quota,prompt_tokens,completion_tokens,type,model_name,"group",other FROM logs ORDER BY id',
    "outbox": "SELECT * FROM billing_projection_events ORDER BY request_id",
    "pg-applied": "SELECT * FROM billing_projection_applied ORDER BY request_id",
    "pg-buckets": "SELECT * FROM billing_projection_buckets ORDER BY bucket_start,user_id,token_id,source",
    "deliveries": "SELECT * FROM billing_projection_deliveries ORDER BY sink_id,request_id",
    "sinks": "SELECT * FROM billing_projection_sinks ORDER BY sink_id",
}


def export(args):
    infra = read_json(args.infra)
    require(infra.get("synthetic_only") is True and infra.get("schema") == "funded-lanes-fixture-v1",
            "only the owned disposable PG fixture can be exported")
    require(all(type(x) is int and x > 0 for x in (*args.users, *args.tokens)), "integer fixture identities required")
    env = {**os.environ, "LD_LIBRARY_PATH": infra["pg_lib_dir"], "PGCONNECT_TIMEOUT": "3"}
    psql = [str(Path(infra["pg_bin_dir"]) / "psql"), infra["pg_dsn"], "-XqAt", "-v", "ON_ERROR_STOP=1"]
    identity_query = "SELECT json_build_object('system_identifier',system_identifier::text,'database_oid',(SELECT oid::text FROM pg_database WHERE datname=current_database())) FROM pg_control_system()"
    actual = strict_json(subprocess.check_output([*psql, "-c", identity_query], env=env, text=True, timeout=10))
    require(actual == infra["pg_identity"], "actual PG identity differs from the owned process manifest")
    output = args.output.resolve()
    output.mkdir(mode=0o700, exist_ok=True)
    queries = {
        "wallets-" + args.phase: "SELECT id,quota,quota_paid,quota_bonus,quota_reward,used_quota FROM users WHERE id IN (" + ",".join(map(str, args.users)) + ") ORDER BY id",
        "tokens-" + args.phase: "SELECT id,user_id,remain_quota,used_quota FROM tokens WHERE id IN (" + ",".join(map(str, args.tokens)) + ") ORDER BY id",
    }
    if args.phase == "after":
        queries.update(AFTER)
    writers = {name: EvidenceWriter(output / (name + ".jsonl.gz"), args.min_free_mib * 1024 ** 2) for name in queries}
    transaction = "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY; SET LOCAL statement_timeout='45s';\n"
    transaction += "\n".join("SELECT json_build_object('table','" + name + "','row',row_to_json(t)) FROM (" + query + ")t;" for name, query in queries.items())
    transaction += "\nCOMMIT;\n"
    try:
        with (output / (args.phase + "-export.stderr.log")).open("w") as errors:
            child = subprocess.Popen([*psql, "-c", transaction], env=env, stdout=subprocess.PIPE, stderr=errors, text=True)
            try:
                for line in child.stdout:
                    if line.strip():
                        record = strict_json(line)
                        require(record["table"] in writers, "unexpected export stream table")
                        writers[record["table"]].emit(record["row"])
                require(child.wait(timeout=55) == 0, "PG snapshot export failed; see export stderr")
            except BaseException:
                if child.poll() is None:
                    child.terminate()
                    child.wait(timeout=10)
                raise
        write_json(output / (args.phase + "-snapshot.json"), {"schema": "funded-lanes-pg-export-v1",
            "phase": args.phase, "fixture_id": infra["fixture_id"], "pg_identity": actual,
            "tables": {name: writer.count for name, writer in writers.items()}})
    finally:
        for writer in writers.values():
            writer.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--infra", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--phase", choices=("before", "after"), required=True)
    parser.add_argument("--users", type=lambda text: [int(x) for x in text.split(",")], default=[5301, 5302])
    parser.add_argument("--tokens", type=lambda text: [int(x) for x in text.split(",")], default=[5401, 5402])
    parser.add_argument("--min-free-mib", type=int, default=evidence_minimum_mib())
    export(parser.parse_args())


if __name__ == "__main__":
    main()
