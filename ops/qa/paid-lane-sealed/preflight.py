#!/usr/bin/env python3
"""Offline, read-only consistency gate for a sealed paid-lane fixture capture.

This does not connect to PostgreSQL, acquire a fence, migrate, or enable lanes.
A passing capture is NOT current isolation/production-release authorization.
"""
import argparse
import hashlib
import ipaddress
import json
import re
import subprocess
from pathlib import Path


class Rejected(ValueError):
    pass


def require(condition, reason):
    if not condition:
        raise Rejected(reason)


def unique_json_object(pairs):
    obj = {}
    for key, value in pairs:
        require(key not in obj, "duplicate_json_key")
        obj[key] = value
    return obj


def read_json(path):
    limit = 1024 * 1024
    with Path(path).open("rb") as source:
        raw = source.read(limit + 1)
    require(len(raw) <= limit, "capture_or_contract_too_large")
    value = json.loads(raw, object_pairs_hook=unique_json_object)
    require(isinstance(value, dict), "object_required")
    return value, hashlib.sha256(raw).hexdigest()


def git(repo, *args):
    return subprocess.check_output(
        ["git", "--no-optional-locks", "-c", "core.fsmonitor=false", "-C", str(repo), *args],
        stderr=subprocess.DEVNULL, text=True,
    ).strip()


def validate(contract, evidence, evidence_hash, repo):
    require(contract.get("schema") == "paid-lane-sealed-contract/v1", "contract_schema")
    require(evidence.get("schema") == "paid-lane-sealed-capture/v1", "capture_schema")
    require(contract.get("purpose") == "isolated-fixture-only", "fixture_scope_required")
    require(evidence_hash == contract.get("capture_sha256"), "unapproved_capture")
    for key in ("commit", "tree"):
        require(re.fullmatch(r"[0-9a-f]{40}", contract.get(key, "")) is not None,
                "full_git_identity_required")
        require(evidence.get(key) == contract[key], "capture_source_mismatch")
    require(git(repo, "rev-parse", "HEAD") == contract["commit"], "wrong_commit")
    require(git(repo, "rev-parse", "HEAD^{tree}") == contract["tree"], "wrong_tree")
    require(not git(repo, "status", "--porcelain", "--untracked-files=all"), "dirty_tree")
    db = evidence.get("postgres", {})
    require(isinstance(db, dict), "postgres_capture_required")
    name = contract.get("database", "")
    require(re.fullmatch(r"newapi_lane_fixture_[a-z0-9_]{1,40}", name) is not None,
            "disposable_fixture_name_required")
    require(db.get("database") == name, "wrong_database")
    # A loopback address is supplementary, NOT proof of isolation: a tunnel can
    # still point elsewhere. Require separately reviewed disposable-cluster ID.
    require(ipaddress.ip_address(db.get("server_address", "")).is_loopback,
            "non_loopback_fixture")
    cluster = contract.get("disposable_cluster_id", "")
    require(isinstance(cluster, str) and 8 <= len(cluster) <= 128,
            "disposable_cluster_identity_required")
    require(db.get("disposable_cluster_id") == cluster, "wrong_fixture_cluster")
    require(type(db.get("server_version_num")) is int and
            db["server_version_num"] == 180006, "requires_postgresql_18_6")
    require(db.get("fixture_mode") == "isolated", "fixture_guc_required")
    require(evidence.get("redis_enabled") is False, "shared_cache_forbidden")
    require(evidence.get("lane_activation_allowed") is False, "lane_must_stay_sealed")
    require(evidence.get("real_upstream_allowed") is False, "real_upstream_forbidden")
    roles = contract.get("old_writer_roles")
    require(isinstance(roles, list) and roles and all(isinstance(x, str) and
            re.fullmatch(r"[a-z_][a-z0-9_]{0,62}", x) for x in roles), "writer_inventory_required")
    require(len(roles) == len(set(roles)), "duplicate_writer_inventory")
    rows = evidence.get("old_writers")
    require(isinstance(rows, list) and all(isinstance(r, dict) for r in rows),
            "writer_capture_required")
    require(len(rows) == len(roles) and {r.get("role") for r in rows} == set(roles),
            "incomplete_writer_capture")
    for row in rows:
        for field in ("can_login", "superuser", "owns_database", "owns_money_relations",
                      "effective_money_write", "membership_escalation"):
            require(row.get(field) is False, "old_writer_not_fenced:" + field)
        for field in ("active_sessions", "prepared_transactions"):
            require(type(row.get(field)) is int and row[field] == 0,
                    "old_writer_not_drained:" + field)
    return {"capture_consistent": True, "commit": contract["commit"],
            "tree": contract["tree"], "capture_sha256": evidence_hash,
            "activation_allowed": False, "live_fence_verified": False,
            "production_qualified": False}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--contract", required=True, type=Path)
    parser.add_argument("--evidence", required=True, type=Path)
    parser.add_argument("--repository", required=True, type=Path)
    args = parser.parse_args()
    try:
        contract, _ = read_json(args.contract)
        evidence, digest = read_json(args.evidence)
        result = validate(contract, evidence, digest, args.repository)
    except (ValueError, TypeError, KeyError, OSError, RecursionError, subprocess.SubprocessError) as exc:
        # Do not echo paths, JSON, DSNs, role names, or subprocess output.
        reason = str(exc) if isinstance(exc, Rejected) else "invalid_or_unreadable_input"
        print(json.dumps({"capture_consistent": False, "reason": reason,
                          "activation_allowed": False, "live_fence_verified": False,
                          "production_qualified": False}))
        return 2
    print(json.dumps(result, sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
