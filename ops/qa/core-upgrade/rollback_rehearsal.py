#!/usr/bin/env python3
"""Witness old-artifact startup refusal after an owned, offline upgrade."""
import asyncio
import json
import os
import pathlib
import socket
import subprocess

from preflight import sha256


ROLLBACK_STATE = """SELECT json_build_object(
 'system_identifier',(SELECT system_identifier::text FROM pg_control_system()),
 'database_oid',(SELECT oid::bigint FROM pg_database WHERE datname=current_database()),
 'receipts',(SELECT json_agg(t) FROM (SELECT role,binary_sha256,run_id FROM core_im21_schema_receipts ORDER BY role)t),
 'users',(SELECT json_agg(t) FROM (SELECT id,quota,quota_paid,quota_bonus,quota_reward,used_quota,auth_version FROM users ORDER BY id)t),
 'tokens',(SELECT json_agg(t) FROM (SELECT id,user_id,remain_quota,used_quota,status,unlimited_quota FROM tokens ORDER BY id)t),
 'owners',coalesce((SELECT json_agg(t) FROM (SELECT * FROM billing_finalizations ORDER BY request_id)t),'[]'),
 'ledger',coalesce((SELECT json_agg(t) FROM (SELECT * FROM balance_ledger ORDER BY id)t),'[]'),
 'operations',coalesce((SELECT json_agg(t) FROM (SELECT * FROM balance_ledger_operations ORDER BY id)t),'[]'),
 'logs',coalesce((SELECT json_agg(t) FROM (SELECT * FROM logs ORDER BY id)t),'[]'))"""


async def reject_old_startup(c, stage, legacy_dsn):
    """Run the actual pinned old executable without giving it a new receipt."""
    cases = {
        "candidate-receipt": (56568, "missing or invalid im21 primary receipt for this executable/schema"),
        "retired-login": (56569, 'role "newapi_legacy_runtime" is not permitted to log in'),
    }
    if stage not in cases or legacy_dsn != "postgres://newapi_legacy_runtime@127.0.0.1:56561/coreupgrade?sslmode=disable":
        raise ValueError("rollback probe requires an explicit owned-fixture stage and old login")
    port, expected_error = cases[stage]
    binary = pathlib.Path(os.environ["QA_BOOTSTRAP_BINARY"])
    provenance = json.loads((c.output / "preflight.json").read_text())
    baseline = provenance["binaries"]["QA_BOOTSTRAP"]
    if baseline["sha256"] != sha256(binary) or baseline["revision"] == provenance["harness_revision"]:
        raise ValueError("rollback probe requires the independently pinned old executable")
    name = "rollback-" + stage
    before = json.loads(c.sql("BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY; " + ROLLBACK_STATE + "; COMMIT"))
    (c.output / (name + "-before.json")).write_text(json.dumps(before, indent=2))
    with socket.socket() as vacant:
        vacant.bind(("127.0.0.1", port))
    proc = c.launch(name, [binary, "--port", port, "--log-dir", c.output / (name + "-logs")], {
        "SQL_DSN": legacy_dsn, "PORT": str(port), "NODE_NAME": name,
        "NODE_TYPE": "slave", "NEWAPI_PROCESS_PROFILE": "core-v1", "NEWAPI_PROCESS_ROLE": "gateway",
        "CORE_IM21_MIGRATION_MODE": "serve", "CORE_IM21_ROLLOUT_MODE": "active",
        "CORE_IM21_RELEASE_ID": c.release,
    })
    probes = 0
    try:
        deadline = asyncio.get_running_loop().time() + 30
        while proc.poll() is None:
            with socket.socket() as probe:
                probe.settimeout(.1)
                if probe.connect_ex(("127.0.0.1", port)) == 0:
                    raise ValueError("old executable exposed an HTTP listener after the cutover barrier")
            probes += 1
            if asyncio.get_running_loop().time() >= deadline:
                raise ValueError("old executable did not reject startup within the probe deadline")
            await asyncio.sleep(.01)
        log = c.output / (name + ".log")
        text = log.read_text()
        if proc.returncode != 1 or expected_error not in text:
            raise ValueError("old executable did not reject the expected upgrade barrier")
        if stage == "retired-login" and "SQLSTATE 28000" not in text:
            raise ValueError("retired login refusal was not witnessed from PostgreSQL")
        with socket.socket() as vacant:
            vacant.bind(("127.0.0.1", port))
        after = json.loads(c.sql("BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY; " + ROLLBACK_STATE + "; COMMIT"))
        (c.output / (name + "-after.json")).write_text(json.dumps(after, indent=2))
        if after != before:
            raise ValueError("refused old executable changed financial state or migration receipts")
        result = {
            "stage": stage, "pid": proc.pid, "port": port, "exit_code": proc.returncode,
            "port_probes": probes, "accepted_connections": 0, "expected_error": expected_error,
            "source_sha": baseline["revision"], "binary_sha256": baseline["sha256"],
            "candidate_sha": provenance["harness_revision"], "log": log.name, "log_sha256": sha256(log),
            "before": name + "-before.json", "after": name + "-after.json",
            "system_identifier": before["system_identifier"], "database_oid": before["database_oid"],
        }
        (c.output / (name + "-result.json")).write_text(json.dumps(result, indent=2))
        c.record("old_executable_startup_rejected", **result)
    finally:
        if proc.poll() is None:
            proc.terminate()
            try:
                await asyncio.to_thread(proc.wait, timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
                await asyncio.to_thread(proc.wait, timeout=5)
            c.record("rollback_probe_failed_process_stopped", pid=proc.pid, exit_code=proc.returncode)
