#!/usr/bin/env python3
"""Prepare a fresh owned runtime using the real candidate migrator and installers."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import secrets
import subprocess
import time
from types import SimpleNamespace
from urllib.parse import urlsplit, urlunsplit

from common import evidence_minimum_mib, fixture_contract, read_json, require, sha256, strict_json, write_json
from export import export


def run(argv, env, root, name, stdin=None, timeout=180):
    with (root / (name + ".log")).open("ab") as output:
        result = subprocess.run([str(x) for x in argv], input=stdin, env=env, cwd=root,
            stdout=output, stderr=subprocess.STDOUT, timeout=timeout)
    require(result.returncode == 0, name + " failed; see owned log")


def setup(args):
    infra = read_json(args.infra)
    require(infra["schema"] == "funded-lanes-fixture-v1" and infra["synthetic_only"] is True,
            "owned PG/Redis fixture manifest required")
    root = Path(infra["root"])
    require(not (root / "runtime-env.private.json").exists(), "setup cannot replace an existing runtime")
    psql = str(Path(infra["pg_bin_dir"]) / "psql")
    environment = {key: value for key, value in os.environ.items() if key in ("PATH", "LANG", "TMPDIR")}
    environment.update(LD_LIBRARY_PATH=infra["pg_lib_dir"], GOMAXPROCS="2", PGCONNECT_TIMEOUT="3")

    def sql(statement):
        result = subprocess.run([psql, infra["pg_dsn"], "-XqAt", "-v", "ON_ERROR_STOP=1", "-c", statement],
            env=environment, cwd=root, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, timeout=60)
        require(result.returncode == 0, "owned bootstrap SQL failed: " + result.stderr[-1800:])
        return result.stdout.strip()

    identity = strict_json(sql("SELECT json_build_object('system_identifier',system_identifier::text,'database_oid',(SELECT oid::text FROM pg_database WHERE datname=current_database())) FROM pg_control_system()"))
    require(identity == infra["pg_identity"], "bootstrap actual PG identity changed")
    require(sql("SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind='r'") == "0",
            "bootstrap requires a fresh empty database")
    bootstrap_password, runtime_password = secrets.token_hex(24), secrets.token_hex(24)
    # Passwords are locally generated hexadecimal constants. SQL identifiers are
    # fixed and valid only in the separately initialized fixture cluster.
    sql("CREATE ROLE funded_data_owner NOLOGIN NOSUPERUSER NOINHERIT NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS; "
        "CREATE ROLE funded_control_owner NOLOGIN NOSUPERUSER NOINHERIT NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS; "
        "CREATE ROLE funded_policy_owner NOLOGIN NOSUPERUSER NOINHERIT NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS; "
        "CREATE ROLE funded_bootstrap LOGIN NOSUPERUSER NOINHERIT NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD '" + bootstrap_password + "'; "
        "CREATE ROLE funded_runtime LOGIN NOSUPERUSER NOINHERIT NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD '" + runtime_password + "'; "
        "ALTER DATABASE funded_lanes OWNER TO funded_data_owner; ALTER SCHEMA public OWNER TO funded_data_owner; "
        "REVOKE ALL ON DATABASE funded_lanes FROM PUBLIC; REVOKE ALL ON SCHEMA public FROM PUBLIC; "
        "GRANT CONNECT ON DATABASE funded_lanes TO funded_bootstrap,funded_runtime; "
        "GRANT USAGE,CREATE ON SCHEMA public TO funded_bootstrap; "
        "GRANT USAGE ON SCHEMA public TO funded_runtime,funded_control_owner,funded_policy_owner")
    url = urlsplit(infra["pg_dsn"])

    def dsn(login, password):
        return urlunsplit((url.scheme, login + ":" + password + "@127.0.0.1:" + str(url.port), url.path, url.query, ""))

    bootstrap_dsn, runtime_dsn = dsn("funded_bootstrap", bootstrap_password), dsn("funded_runtime", runtime_password)
    release = secrets.token_hex(16)
    migration_env = {**environment, "SQL_DSN": bootstrap_dsn, "LOG_SQL_DSN": "", "NODE_TYPE": "master",
        "SESSION_SECRET": secrets.token_hex(32), "CORE_IM21_MIGRATION_MODE": "migrate", "CORE_IM21_ROLLOUT_MODE": "active",
        "CORE_IM21_RELEASE_ID": release, "GIN_MODE": "release", "SQL_MAX_OPEN_CONNS": "8", "SQL_MAX_IDLE_CONNS": "2"}
    run([args.candidate, "--log-dir", root / "migration-logs"], migration_env, root, "candidate-migration")
    seed_env = {**environment, "SQL_DSN": bootstrap_dsn, "QA_FUNDED_SYNTHETIC_FIXTURE": "1",
        "QA_PG_SYSTEM_IDENTIFIER": identity["system_identifier"], "QA_PG_DATABASE_OID": identity["database_oid"],
        "QA_FIXTURE_ID": infra["fixture_id"], "QA_MOCK_ORIGIN": args.mock_origin, "QA_GATEWAY_ORIGIN": args.gateway_origin}
    run([args.seed, root / "fixture.private.json"], seed_env, root, "seed")
    export(SimpleNamespace(infra=args.infra, output=root / "financial", phase="before", users=[5301, 5302], tokens=[5401, 5402], min_free_mib=evidence_minimum_mib()))
    sql("REASSIGN OWNED BY funded_bootstrap TO funded_data_owner; "
        "REVOKE ALL ON ALL TABLES IN SCHEMA public FROM funded_bootstrap; "
        "REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM funded_bootstrap; "
        "REVOKE ALL ON SCHEMA public FROM funded_bootstrap; REVOKE ALL ON DATABASE funded_lanes FROM funded_bootstrap; "
        "ALTER ROLE funded_bootstrap NOLOGIN; "
        "GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA public TO funded_runtime; "
        "GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA public TO funded_runtime; "
        "REVOKE INSERT,UPDATE,DELETE ON public.core_im21_schema_receipts FROM funded_runtime; "
        "REVOKE EXECUTE ON FUNCTION pg_catalog.pg_control_system() FROM PUBLIC; "
        "GRANT EXECUTE ON FUNCTION pg_catalog.pg_control_system() TO funded_control_owner")
    roles = strict_json(sql("SELECT json_object_agg(rolname,oid::bigint) FROM pg_roles WHERE rolname IN('funded_runtime','funded_control_owner','funded_policy_owner','funded_bootstrap')"))
    candidate_hash = sha256(args.candidate)
    variables = {"lane_runtime": "funded_runtime", "lane_owner": "funded_control_owner", "lane_policy_owner": "funded_policy_owner",
        "lane_system_identifier": identity["system_identifier"], "lane_database_oid": identity["database_oid"], "lane_generation": "1",
        "lane_candidate_sha256": candidate_hash, "lane_retired_login_ids": json.dumps([roles["funded_bootstrap"]], separators=(",", ":"))}
    command = [psql, infra["pg_dsn"], "-Xq", "-v", "ON_ERROR_STOP=1"]
    for key, value in variables.items():
        command.extend(["-v", key + "=" + value])
    for name in ("00-install-writer-epoch.sql", "01-install.sql"):
        run([*command, "-f", args.source_root / "ops" / "upgrade" / "lane-runtime-v1" / name], environment, root, "install-" + name, timeout=100)
    sql("INSERT INTO public.billing_account_admission_policies(user_id,enabled,max_pending,max_reserved_quota,revision) VALUES "
        "(5301,true,4096,100000000,1),(5302,true,64,10000000,1); "
        "INSERT INTO newapi_funded_lane_control_v1.accounts(user_id,enabled,policy_revision,max_pending,max_reserved_quota) VALUES (5301,true,1,4096,100000000)")
    base_config = {"system_identifier": identity["system_identifier"], "database_oid": int(identity["database_oid"]),
        "login_oid": roles["funded_runtime"], "owner_oid": roles["funded_control_owner"], "generation": 1,
        "candidate_sha256": candidate_hash, "retired_login_oids": [roles["funded_bootstrap"]]}
    ordinary = {"version": "ordinary-wallet-v1", **base_config, "allowed_upstream_origins": [args.mock_origin]}
    mock_source = args.source_root / "ops" / "qa" / "funded-lanes" / "workload.py"
    funded = {"runtime": {"version": "funded-lane-v1", **base_config}, "user_ids": [5301], "providers": [{
        "id": "owned-mock-" + infra["fixture_id"], "evidence_sha256": sha256(mock_source), "evidence_reference": str(mock_source),
        "protocol": "native-openai-text-bounded-v1", "channel_id": 5501, "origin": args.mock_origin, "model": "gpt-4o-mini",
        "credential_sha256": hashlib.sha256(b"synthetic-funded-lane-provider").hexdigest(), "organization": "",
        "billing_policy_version": "fundedqa-fixed-128-16-v1", "max_billed_input_tokens": 128, "max_billed_output_tokens": 16}],
        "request_connections": args.request_connections, "control_connections": 4, "trace": True}
    runtime_env = {"SQL_DSN": runtime_dsn, "LOG_SQL_DSN": "", "REDIS_CONN_STRING": infra["redis_url"],
        "SESSION_SECRET": migration_env["SESSION_SECRET"], "NODE_TYPE": "slave", "NODE_NAME": "fundedqa-gateway",
        "NEWAPI_PROCESS_PROFILE": "core-v1", "NEWAPI_PROCESS_ROLE": "gateway", "CORE_IM21_MIGRATION_MODE": "serve",
        "CORE_IM21_ROLLOUT_MODE": "active", "CORE_IM21_RELEASE_ID": release, "HTTP_BIND_ADDRESS": "127.0.0.1",
        "GIN_MODE": "release", "GLOBAL_API_RATE_LIMIT": "30000", "GLOBAL_API_RATE_LIMIT_DURATION": "60",
        "TRUSTED_PROXIES": "none", "MEMORY_CACHE_ENABLED": "true", "SHUTDOWN_TIMEOUT_SECONDS": "180",
        "SQL_MAX_OPEN_CONNS": "16", "SQL_MAX_IDLE_CONNS": "16", "GOMAXPROCS": "2",
        "BILLING_SHADOW_PROJECTION_ENABLED": "true", "WALLET_LOCK_TIMING_SAMPLE_PERMILLE": "1000",
        "BILLING_SETTLEMENT_BATCH_CONFIG_JSON": json.dumps({"max_batch": 8, "window_ms": 10, "max_pending": 4096,
            "workers": 2, "transaction_timeout_ms": 2000, "trace": True}, separators=(",", ":")),
        "BILLING_ACCOUNT_ADMISSION_CONFIG_JSON": json.dumps(ordinary, separators=(",", ":")),
        "BILLING_FUNDED_LANE_CONFIG_JSON": json.dumps(funded, separators=(",", ":"))}
    write_json(root / "ordinary-runtime.json", ordinary)
    write_json(root / "funded-runtime.json", funded)
    write_json(root / "runtime-env.private.json", runtime_env)
    keys = fixture_contract(root / "fixture.private.json")["keys"]["hot"]
    grants = []
    for number in range(args.lanes):
        ref = {"lane_id": "qa_" + infra["fixture_id"] + "_" + str(number), "epoch": 1, "generation": 1,
            **{key: keys[key] for key in ("user_id", "token_id", "token_fingerprint", "token_revision", "user_auth_version", "user_revision")}}
        grants.append({"action": "fund", "grant": ref, "transfer_id": "fund_" + infra["fixture_id"] + "_" + str(number),
            "quota": args.grant_quota, "lease_expires_at": int(time.time()) + 7200, "max_pending": 4096 // args.lanes,
            "max_reserved_quota": args.grant_quota})
    write_json(root / "grant-commands.json", grants)
    write_json(root / "bootstrap.json", {"schema": "funded-lanes-bootstrap-v1", "fixture_id": infra["fixture_id"],
        "pg_identity": identity, "candidate_sha256": candidate_hash, "seed_sha256": sha256(args.seed),
        "retired_real_bootstrap_oid": roles["funded_bootstrap"], "runtime_login_oid": roles["funded_runtime"],
        "grant_count": args.lanes, "per_grant_quota": args.grant_quota, "grants_funded": False,
        "request_connections": args.request_connections})
    print(str(root / "runtime-env.private.json"))


def operate(args):
    infra = read_json(args.infra)
    root = Path(infra["root"])
    expected = read_json(root / "bootstrap.json")
    require(sha256(args.candidate) == expected["candidate_sha256"], "operator executable changed after installer")
    env = {**os.environ, **read_json(root / "runtime-env.private.json"), "LD_LIBRARY_PATH": infra["pg_lib_dir"]}
    grants = read_json(root / "grant-commands.json")
    receipts = []
    for number, original in enumerate(grants):
        command = original if args.action == "fund" else {"action": "close", "grant": original["grant"],
            "return_id": "return_" + infra["fixture_id"] + "_" + str(number), "funding_transfer_id": original["transfer_id"]}
        wire = json.dumps(command, separators=(",", ":")).encode()
        log_path = root / (args.action + "-" + str(number) + ".log")
        with log_path.open("wb") as output:
            result = subprocess.run([str(args.candidate), "funded-lane"], input=wire, env=env, cwd=root,
                stdout=output, stderr=subprocess.STDOUT, timeout=60)
        require(result.returncode == 0, "candidate " + args.action + " failed; see " + log_path.name)
        rows = []
        for line in log_path.read_text().splitlines():
            if line.startswith("{"):
                value = strict_json(line)
                if value.get("schema") == "funded-lane-maintenance-v1":
                    rows.append(value)
        require(len(rows) == 1 and rows[0]["action"] == args.action and rows[0]["result"].get("Committed") is True,
                "operator has no exact committed candidate receipt")
        receipts.append(rows[0])
        write_json(root / (args.action + "-receipts.json"), receipts)
    print(str(root / (args.action + "-receipts.json")))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="action", required=True)
    prepare = sub.add_parser("setup")
    for command in (prepare, sub.add_parser("fund"), sub.add_parser("close")):
        command.add_argument("--infra", type=Path, required=True)
        command.add_argument("--candidate", type=Path, required=True)
    prepare.add_argument("--seed", type=Path, required=True)
    prepare.add_argument("--source-root", type=Path, required=True)
    prepare.add_argument("--mock-origin", required=True)
    prepare.add_argument("--gateway-origin", required=True)
    prepare.add_argument("--lanes", type=int, default=64)
    prepare.add_argument("--grant-quota", type=int, default=1000000)
    prepare.add_argument("--request-connections", type=int, default=16)
    args = parser.parse_args()
    if args.action == "setup":
        require(1 <= args.lanes <= 64 and 4096 % args.lanes == 0 and 1 <= args.grant_quota <= 100000000 // args.lanes,
                "grant budgets must fit the separately enrolled account cap")
        require(2 <= args.request_connections <= 64, "funded request connections must be 2..64")
        setup(args)
    else:
        operate(args)


if __name__ == "__main__":
    main()
