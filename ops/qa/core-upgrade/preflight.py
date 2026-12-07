#!/usr/bin/env python3
"""Read-only provenance and resource checks. Never starts services or a test."""
import argparse
import hashlib
import json
import os
import pathlib
import re
from query_mode_evidence import configured_mode
import subprocess


def require(condition, message):
    if not condition:
        raise ValueError(message)


def build_settings(text):
    settings = {}
    for line in text.splitlines():
        if line.strip().startswith("build\t"):
            key, sep, value = line.strip()[6:].partition("=")
            if sep:
                require(key not in settings, "duplicate Go build setting: " + key)
                settings[key] = value
    return settings


def verify_build(text, revision):
    require(re.fullmatch(r"[0-9a-f]{40}", revision), "full source revision required")
    settings = build_settings(text)
    require(settings.get("vcs") == "git", "binary has no Git build provenance")
    require(settings.get("vcs.revision") == revision, "binary source revision mismatch")
    require(settings.get("vcs.modified") == "false", "binary built from modified source")
    return settings


def verify_version(actual, expected, revision):
    require(isinstance(actual, str) and isinstance(expected, str), "version must be a string")
    require(actual.strip() == expected, "executable or status version mismatch")
    require(expected.endswith("+g" + revision[:12]), "version suffix disagrees with source")


def sha256(path):
    result = hashlib.sha256()
    with open(path, "rb") as source:
        for chunk in iter(lambda: source.read(1024 * 1024), b""):
            result.update(chunk)
    return result.hexdigest()


def connection_budget(plan):
    """Account for every simultaneous process and every distinct application pool."""
    def integer(value, name, minimum=0):
        require(type(value) is int and value >= minimum, name + " must be an integer")
        return value
    maximum = integer(plan["pg_max_connections"], "pg_max_connections", 1)
    reserved = integer(plan["pg_reserved_connections"], "pg_reserved_connections")
    recovery = integer(plan["operator_and_recovery_reserve"], "operator_and_recovery_reserve", 1)
    other = integer(plan["other_clients_max"], "other_clients_max")
    require(plan.get("includes_surge_and_old_workers") is True,
            "inventory must include overlap, old workers, migrations and surge")
    nodes = plan["process_groups"]
    require(isinstance(nodes, list) and nodes, "empty process inventory")
    total = other
    names = set()
    for node in nodes:
        name = node["name"]
        require(isinstance(name, str) and name and name not in names, "duplicate/invalid process name")
        names.add(name)
        instances = integer(node["simultaneous_instances"], "simultaneous_instances", 1)
        primary = integer(node["primary_pool_max"], "primary_pool_max", 1)
        require(type(node["log_uses_primary_pool"]) is bool, "explicit log pool sharing required")
        log = integer(node["separate_log_pool_max"], "separate_log_pool_max")
        require((log == 0) if node["log_uses_primary_pool"] else (log > 0),
                "separate LOG_SQL_DSN is an additional pool, even on the same database")
        extra = integer(node["other_pools_max"], "other_pools_max")
        total += instances * (primary + log + extra)
    available = maximum - reserved - recovery
    return {"declared_client_max": total, "available_client_slots": available,
            "headroom": available - total, "accepted": total <= available,
            "meaning": "declared connection budget only; no performance or deployment approval"}


def source_preflight(root, evidence):
    env = {key: os.environ[key] for key in ("PATH", "LD_LIBRARY_PATH") if key in os.environ}
    env["HOME"] = str(evidence / "home")
    def output(*args):
        return subprocess.check_output(args, cwd=root, env=env, text=True, stderr=subprocess.STDOUT).strip()
    require(os.environ.get("QA_RUN_AUTHORIZED") == "yes", "no authorization to launch this test batch")
    revision = os.environ.get("QA_HARNESS_REVISION", "")
    require(re.fullmatch(r"[0-9a-f]{40}", revision), "QA_HARNESS_REVISION must be a full SHA")
    require(output("git", "rev-parse", "HEAD") == revision, "harness revision mismatch")
    require(not output("git", "status", "--porcelain", "--untracked-files=all"),
            "commit and push all source before testing; source tree is not clean")
    pg = output("postgres", "--version")
    redis = output("redis-server", "--version")
    require(re.search(r"PostgreSQL\) 18\.6(?:\s|$)", pg), "qualification requires PostgreSQL 18.6")
    require(re.search(r"\bv=8\.8\.0(?:\s|$)", redis), "qualification requires Redis 8.8.0")
    report = {"harness_revision": revision, "harness_tree": output("git", "rev-parse", "HEAD^{tree}"), "postgres": pg, "redis": redis,
              "go": output("go", "version"), "binaries": {}, "account_admission_query_mode": configured_mode()}
    if report["account_admission_query_mode"] != "simple":
        require(os.environ.get("QA_CORE_PROFILE") == "core-v1" and os.environ.get("QA_ACCOUNT_CAP") == "1",
                "native query plan reuse requires actual core roles and account admission")
    for prefix in ("QA_BINARY", "QA_SEED", "QA_BOOTSTRAP"):
        variable = prefix if prefix == "QA_BINARY" else prefix + "_BINARY"
        path = os.environ.get(variable)
        if prefix == "QA_BOOTSTRAP" and not path:
            continue
        require(path and pathlib.Path(path).is_absolute(), variable + " is required and absolute")
        source = os.environ.get(prefix + "_REVISION", "")
        if prefix == "QA_SEED":
            require(source == revision, "seed must come from the pinned common harness revision")
        build = output("go", "version", "-m", path)
        settings = verify_build(build, source)
        record = {"revision": source, "sha256": sha256(path), "build_settings": settings}
        if prefix != "QA_SEED":
            version = output(path, "--version")
            verify_version(version, os.environ.get(prefix + "_VERSION", ""), source)
            record["version"] = version
        report["binaries"][prefix] = record
    analytics = os.environ.get("QA_ANALYTICS_PROFILE", "off")
    require(analytics in ("off", "pg-ch-v1"), "unknown isolated analytical profile")
    if analytics == "pg-ch-v1":
        require(os.environ.get("QA_CORE_PROFILE") == "core-v1" and os.environ.get("QA_ACCOUNT_CAP") == "1",
                "analytical load requires actual core roles and ordinary account admission")
        require(report["binaries"]["QA_BINARY"]["revision"] == revision,
                "integrated analytical app must use the exact harness candidate")
        report["component_binaries"] = {}
        for variable in ("QA_PROJECTION_BINARY", "QA_EXPORTER_BINARY"):
            path = os.environ.get(variable, "")
            require(path and pathlib.Path(path).is_absolute(), variable + " is required and absolute")
            settings = verify_build(output("go", "version", "-m", path), revision)
            report["component_binaries"][variable] = {"revision": revision, "sha256": sha256(path), "build_settings": settings}
        path = os.environ.get("QA_CLICKHOUSE_BINARY", "")
        require(path and pathlib.Path(path).is_absolute(), "absolute owned ClickHouse executable required")
        version = output(path, "--version")
        require(re.search(r"\b26\.11\.12\.3\b", version), "qualification requires ClickHouse 26.11.12.3")
        report["clickhouse"] = {"sha256": sha256(path), "version": version}
        report["source_asset_sha256"] = {"ops/upgrade/data/clickhouse-projection.sql": sha256(root / "ops/upgrade/data/clickhouse-projection.sql")}
    # Hash every tracked harness file, not merely a handful of extensions.
    names = output("git", "ls-files", "ops/qa/core-upgrade").splitlines()
    report["harness_sha256"] = {name: sha256(root / name) for name in names}
    return report


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    pre = sub.add_parser("source")
    pre.add_argument("--root", type=pathlib.Path, required=True)
    pre.add_argument("--evidence", type=pathlib.Path, required=True)
    status = sub.add_parser("status")
    status.add_argument("--file", type=pathlib.Path, required=True)
    status.add_argument("--version", required=True)
    status.add_argument("--revision", required=True)
    budget = sub.add_parser("budget")
    budget.add_argument("plan", type=pathlib.Path)
    args = parser.parse_args()
    try:
        if args.command == "source":
            result = source_preflight(args.root.resolve(), args.evidence.resolve())
        elif args.command == "status":
            data = json.loads(args.file.read_text())
            require(data.get("success") is True, "status is not successful")
            verify_version(data["data"]["version"], args.version, args.revision)
            result = {"version_agrees": True, "not_a_readiness_or_accounting_check": True}
        else:
            result = connection_budget(json.loads(args.plan.read_text()))
        print(json.dumps(result, indent=2))
        return 0 if result.get("accepted", True) else 2
    except (ValueError, KeyError, TypeError, OSError, subprocess.CalledProcessError) as exc:
        print(json.dumps({"accepted": False, "error": str(exc)}))
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
