#!/usr/bin/env python3
"""Reproducible full-app upgrade and account-cap challenge in a fresh cluster."""
import asyncio
import json
import os
import socket
import subprocess
import sys
import uuid

from account_cap_challenge import SNAPSHOT, verify_challenge
from preflight import source_preflight, verify_version
from rollback_rehearsal import ROLLBACK_STATE, reject_old_startup
from roles_rehearsal import BALANCES, TOKENS, Campaign, DSN, HERE, ROOT


async def reject_invalid_startup_options(c, config):
    """Prove the actual selected launch paths reject a stored invalid option."""
    # This port has not served baseline traffic, so bind probes cannot confuse
    # the baseline listener's TIME_WAIT sockets with a live candidate listener.
    port = 56567
    option_sql = "SELECT row_to_json(t) FROM (SELECT key,value FROM options WHERE key='quota_setting.output_reserve_mode')t"
    original = c.sql(option_sql)
    if json.loads(original) != {"key": "quota_setting.output_reserve_mode", "value": "enforce"}:
        raise ValueError("strict-startup fixture requires the original seeded enforce option")
    before = json.loads(c.sql(SNAPSHOT))
    prefix = "strict-options-with-cap" if config else "strict-options-without-cap"
    (c.output / (prefix + "-before.json")).write_text(original + "\n")
    (c.output / (prefix + "-financial-before.json")).write_text(json.dumps(before, indent=2))
    bad = "synthetic-invalid-startup-quota-mode"
    changed = c.sql("UPDATE options SET value='" + bad + "' WHERE key='quota_setting.output_reserve_mode' AND value='enforce' RETURNING key")
    if changed != "quota_setting.output_reserve_mode":
        raise ValueError("strict-startup option injection did not update exactly the original row")
    (c.output / (prefix + "-injected.json")).write_text(c.sql(option_sql) + "\n")
    launch_env = dict(c.common_env)
    evidence = c.output / "strict-options-startup.json"
    results = json.loads(evidence.read_text()) if evidence.exists() else []
    proc = None
    try:
        cases = (("strict-core-cap", True, True), ("strict-combined-cap", False, True)) if config else (
            ("strict-core-without-cap", True, False),)
        for name, standalone, cap in cases:
            c.common_env.update(launch_env)
            c.common_env.update(BILLING_ACCOUNT_ADMISSION_CONFIG_JSON=config if cap else "",
                                NODE_TYPE="slave", NEWAPI_PROCESS_PROFILE="", NEWAPI_PROCESS_ROLE="combined",
                                CORE_IM21_MIGRATION_MODE="serve", CORE_IM21_ROLLOUT_MODE="active",
                                CORE_IM21_RELEASE_ID=c.release)
            with socket.socket() as vacant:
                vacant.bind(("127.0.0.1", port))
            proc = c.start_app(name, port, role="gateway" if standalone else None)
            probes = 0
            deadline = asyncio.get_running_loop().time() + 30
            while proc.poll() is None:
                with socket.socket() as probe:
                    probe.settimeout(.1)
                    accepted = probe.connect_ex(("127.0.0.1", port)) == 0
                probes += 1
                if accepted:
                    raise ValueError("invalid stored option exposed an HTTP listener")
                if asyncio.get_running_loop().time() >= deadline:
                    raise ValueError("invalid stored option did not abort startup promptly")
                await asyncio.sleep(.01)
            text = (c.output / (name + ".log")).read_text()
            fixed_error = "failed to initialize resources: startup quota reservation options are invalid"
            if proc.returncode != 1 or fixed_error not in text or bad in text:
                raise ValueError("selected runtime did not exit with the fixed strict-options error")
            with socket.socket() as vacant:
                vacant.bind(("127.0.0.1", port))
            if json.loads(c.sql(SNAPSHOT)) != before:
                raise ValueError("failed option startup changed financial history")
            row = {"name": name, "pid": proc.pid, "port": port, "standalone": standalone, "account_admission": cap,
                   "exit_code": proc.returncode, "port_probes": probes, "accepted_connections": 0,
                   "error": fixed_error, "log": name + ".log"}
            results.append(row)
            evidence.write_text(json.dumps(results, indent=2))
            c.record("invalid_options_startup_rejected", **row)
    finally:
        if proc is not None and proc.poll() is None:
            # Do not repair the stored option underneath a failed live launch.
            proc.terminate()
            try:
                await asyncio.to_thread(proc.wait, timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
                await asyncio.to_thread(proc.wait, timeout=5)
            c.record("invalid_options_failed_process_stopped", pid=proc.pid, exit_code=proc.returncode)
        c.common_env.clear()
        c.common_env.update(launch_env)
        restored = c.sql("UPDATE options SET value='enforce' WHERE key='quota_setting.output_reserve_mode' AND value='" + bad + "' RETURNING key")
        if restored != "quota_setting.output_reserve_mode" or c.sql(option_sql) != original:
            raise ValueError("strict-startup fixture failed to restore the original option")
        (c.output / (prefix + "-restored.json")).write_text(c.sql(option_sql) + "\n")
        after = json.loads(c.sql(SNAPSHOT))
        (c.output / (prefix + "-financial-after.json")).write_text(json.dumps(after, indent=2))
        if after != before:
            raise ValueError("strict-startup fixture changed financial history")


async def reject_missing_admission_configuration(c):
    """An upgraded process cannot use enrolled credentials without its manifest."""
    port = 56570
    before = json.loads(c.sql(ROLLBACK_STATE))
    (c.output / "missing-admission-before.json").write_text(json.dumps(before, indent=2))
    launch_env = dict(c.common_env)
    results = []
    proc = None
    try:
        for role in ("gateway", "admin", "worker", "combined"):
            c.common_env.update(launch_env)
            c.common_env.update(BILLING_ACCOUNT_ADMISSION_CONFIG_JSON="", NODE_TYPE="slave",
                                NEWAPI_PROCESS_PROFILE="", NEWAPI_PROCESS_ROLE="combined",
                                CORE_IM21_MIGRATION_MODE="serve", CORE_IM21_ROLLOUT_MODE="active",
                                CORE_IM21_RELEASE_ID=c.release)
            with socket.socket() as vacant:
                vacant.bind(("127.0.0.1", port))
            name = "missing-admission-" + role
            proc = c.start_app(name, port, role=None if role == "combined" else role)
            probes = 0
            deadline = asyncio.get_running_loop().time() + 30
            while proc.poll() is None:
                with socket.socket() as probe:
                    probe.settimeout(.1)
                    if probe.connect_ex(("127.0.0.1", port)) == 0:
                        raise ValueError("missing admission manifest exposed an HTTP listener")
                probes += 1
                if asyncio.get_running_loop().time() >= deadline:
                    raise ValueError("missing admission manifest did not abort startup")
                await asyncio.sleep(.01)
            fixed_error = "failed to initialize resources: account admission configuration is required for this database"
            if proc.returncode != 1 or fixed_error not in (c.output / (name + ".log")).read_text():
                raise ValueError("process did not reject an omitted admission manifest")
            with socket.socket() as vacant:
                vacant.bind(("127.0.0.1", port))
            if json.loads(c.sql(ROLLBACK_STATE)) != before:
                raise ValueError("missing-manifest startup changed financial state or schema receipts")
            row = {"role": role, "pid": proc.pid, "port": port, "exit_code": proc.returncode,
                   "port_probes": probes, "accepted_connections": 0, "error": fixed_error, "log": name + ".log"}
            results.append(row)
            (c.output / "missing-admission-startup.json").write_text(json.dumps(results, indent=2))
            c.record("missing_admission_startup_rejected", **row)
    finally:
        if proc is not None and proc.poll() is None:
            proc.terminate()
            try:
                await asyncio.to_thread(proc.wait, timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
                await asyncio.to_thread(proc.wait, timeout=5)
            c.record("missing_admission_failed_process_stopped", pid=proc.pid, exit_code=proc.returncode)
        c.common_env.clear()
        c.common_env.update(launch_env)
        after = json.loads(c.sql(ROLLBACK_STATE))
        (c.output / "missing-admission-after.json").write_text(json.dumps(after, indent=2))
        if after != before:
            raise ValueError("missing-manifest startup changed financial state or schema receipts")


async def run(c):
    provenance = source_preflight(ROOT, c.output)
    revision = os.environ["QA_BINARY_REVISION"]
    if revision != provenance["harness_revision"]:
        raise ValueError("admission rehearsal requires one committed candidate/helper/harness SHA")
    (c.output / "preflight.json").write_text(json.dumps(provenance, indent=2))
    for port in (56561, 56562, 56563, 56564, 56565, 56566, 56567, 56568, 56569, 56570):
        with socket.socket() as probe:
            probe.bind(("127.0.0.1", port))
    c.command([c.pg / "initdb", "-D", c.output / "pgdata", "-L", c.runtime / "pg18/usr/share/postgresql/18", "-U", "qa", "-A", "trust", "--no-locale", "--encoding=UTF8"], capture_output=True)
    c.command([c.pg / "pg_ctl", "-D", c.output / "pgdata", "-l", c.output / "pg.log", "-o", "-p 56561 -h 127.0.0.1 -c unix_socket_directories= -c max_connections=100", "-w", "start"], capture_output=True)
    c.pg_started = True
    c.command([c.pg / "psql", "postgres://qa@127.0.0.1:56561/postgres?sslmode=disable", "-XqAt", "-v", "ON_ERROR_STOP=1", "-c", "CREATE ROLE newapi_legacy_runtime LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION"], capture_output=True)
    c.command([c.pg / "createdb", "-h", "127.0.0.1", "-p", "56561", "-U", "qa", "-O", "newapi_legacy_runtime", "coreupgrade"], capture_output=True)
    c.launch("redis", [c.redis, "--port", "56562", "--bind", "127.0.0.1", "--protected-mode", "yes", "--appendonly", "yes", "--appendfsync", "everysec", "--dir", c.output, "--daemonize", "no"])
    legacy_dsn = "postgres://newapi_legacy_runtime@127.0.0.1:56561/coreupgrade?sslmode=disable"
    c.common_env["SQL_DSN"] = legacy_dsn
    c.start_app("baseline", 56563, binary=os.environ["QA_BOOTSTRAP_BINARY"])
    await c.ready("baseline", 56563, "/api/status")
    with c.http.open("http://127.0.0.1:56563/api/status", timeout=5) as response:
        status = json.load(response)
    verify_version(status["data"]["version"], os.environ["QA_BOOTSTRAP_VERSION"], os.environ["QA_BOOTSTRAP_REVISION"])
    (c.output / "bootstrap-status.json").write_text(json.dumps(status))
    await c.stop("baseline")
    seed_env = {**c.common_env, "SQL_DSN": DSN, "QA_RESERVATION_MODE": "enforce"}
    with (c.output / "seed.log").open("w") as output:
        subprocess.run([os.environ["QA_SEED_BINARY"], str(c.output / "fixture.private.json")], env=seed_env, check=True, cwd=c.output, timeout=60, stdout=output, stderr=subprocess.STDOUT)
    initial = c.sql(BALANCES), c.sql(TOKENS)
    (c.output / "balances-before.csv").write_text(initial[0] + "\n")
    (c.output / "tokens-before.jsonl").write_text(initial[1] + "\n")
    for number in (1, 2):
        migrator = c.launch("migrator-" + str(number), [c.candidate, "--log-dir", c.output / "migration-logs"], {"CORE_IM21_MIGRATION_MODE": "migrate", "CORE_IM21_ROLLOUT_MODE": "active", "CORE_IM21_RELEASE_ID": c.release, "SQL_DSN": legacy_dsn})
        if await asyncio.to_thread(migrator.wait, timeout=120) != 0:
            raise ValueError("candidate migration failed")
        if initial != (c.sql(BALANCES), c.sql(TOKENS)):
            raise ValueError("managed migration changed original balances")
        c.record("migration_preserved_balances", iteration=number)
    await reject_old_startup(c, "candidate-receipt", legacy_dsn)
    await reject_invalid_startup_options(c, "")
    admission_env = {**seed_env, "QA_SEED_ACTION": "admission", "QA_SOURCE_ROOT": str(ROOT), "QA_BINARY": c.candidate}
    with (c.output / "admission-fixture.log").open("w") as output:
        subprocess.run([os.environ["QA_SEED_BINARY"], str(c.output / "admission-runtime.json")], env=admission_env, check=True, cwd=c.output, timeout=65, stdout=output, stderr=subprocess.STDOUT)
    if initial != (c.sql(BALANCES), c.sql(TOKENS)):
        raise ValueError("offline credential handoff changed original balances")
    config = (c.output / "admission-runtime.json").read_text()
    c.common_env.update(SQL_DSN="postgres://newapi_core_runtime@127.0.0.1:56561/coreupgrade?sslmode=disable", BILLING_ACCOUNT_ADMISSION_CONFIG_JSON=config)
    await reject_old_startup(c, "retired-login", legacy_dsn)
    await reject_missing_admission_configuration(c)
    await reject_invalid_startup_options(c, config)
    c.launch("mock", [sys.executable, HERE / "harness.py", "mock", "--output", c.output / "upstream.jsonl", "--stream-seconds", "5"])
    await c.ready("mock", 56564, "/state")
    for name, port in (("worker", 56566), ("admin", 56565), ("gateway", 56563)):
        c.start_app(name, port, role=name)
        await c.ready(name, port)
    sessions = c.sql("SELECT row_to_json(t) FROM (SELECT DISTINCT application_name,usename FROM pg_stat_activity WHERE datname='coreupgrade' AND application_name LIKE 'coreqa-%' ORDER BY application_name,usename)t")
    (c.output / "role-sessions.jsonl").write_text(sessions + "\n")
    if {(r["application_name"], r["usename"]) for r in map(json.loads, sessions.splitlines())} != {
            ("coreqa-" + role, "newapi_core_runtime") for role in ("gateway", "admin", "worker")}:
        raise ValueError("actual role sessions do not use the restricted runtime login")
    # Create actual prior history so the challenge must preserve it exactly.
    from aiohttp import ClientSession, ClientTimeout
    fixture = json.loads((c.output / "fixture.private.json").read_text())
    async with ClientSession(timeout=ClientTimeout(total=30), trust_env=False) as client:
        first = await c.request(client, fixture, uuid.uuid4().hex[:12], "hot", 0)
    await c.wait_receipt(first["request_id"], lambda r: r["state"] == "settled" and r["actual_quota"] == 14 and r["next_retry_at"] == 0 and r["settlement_log_retry_at"] == 0)
    challenge = c.launch("account-cap-challenge", [sys.executable, HERE / "account_cap_challenge.py", "--output", c.output / "challenge", "--fixture", c.output / "fixture.private.json", "--config", c.output / "admission-runtime.json", "--upstream-log", c.output / "upstream.jsonl", "--gateway-pid", c.processes["gateway"].pid, "--gateway-log", c.output / "gateway.log", "--mock-pid", c.processes["mock"].pid],
                         {"SQL_DSN": DSN, "QA_RUN_AUTHORIZED": "yes", "QA_RUNTIME": str(c.runtime), "QA_BINARY": c.candidate, "QA_BINARY_REVISION": revision, "QA_ACCOUNT_ADMISSION_QUERY_MODE": "" if c.query_mode == "simple" else c.query_mode})
    if await asyncio.to_thread(challenge.wait, timeout=180) != 0:
        raise ValueError("two-Key account-cap challenge failed; preserve the original evidence and owners")
    for name in ("gateway", "admin", "worker"):
        await c.stop(name)
    final = json.loads(c.sql(SNAPSHOT))
    (c.output / "financial-after-shutdown.json").write_text(json.dumps(final, indent=2))
    observed = json.loads((c.output / "challenge/snapshots.json").read_text())["final"]
    if final != observed:
        raise ValueError("financial state changed after successful challenge drain")
    with (HERE / "export.sql").open() as export:
        c.command([c.pg / "psql", DSN, "-XqAt", "-v", "ON_ERROR_STOP=1"], stdin=export, capture_output=True)
    if (c.output / "unresolved-owners.jsonl").read_text() or (c.output / "pending-projection.jsonl").read_text():
        raise ValueError("rehearsal left unresolved financial or projection owners")
    findings = verify_challenge(c.output / "challenge", revision, provenance["binaries"]["QA_BINARY"]["sha256"], c.query_mode)
    report = {"passed": not findings, "findings": findings, "source_sha": revision, "baseline_sha": os.environ["QA_BOOTSTRAP_REVISION"],
              "account_admission_query_mode": c.query_mode,
              "migration_runs": 2, "roles": ["gateway", "admin", "worker"], "challenge_directory": "challenge", "financial_owners": len(final["owners"]),
              "strict_options_evidence": "strict-options-startup.json",
              "missing_admission_evidence": "missing-admission-startup.json",
              "rollback_barrier_evidence": ["rollback-candidate-receipt-result.json", "rollback-retired-login-result.json"]}
    (c.output / "admission-rehearsal-result.json").write_text(json.dumps(report, indent=2))
    if findings:
        raise ValueError("; ".join(findings))
    print(json.dumps(report, indent=2), flush=True)


if __name__ == "__main__":
    campaign = Campaign()
    try:
        asyncio.run(run(campaign))
    finally:
        campaign.cleanup()
