#!/usr/bin/env python3
"""Check recorded capsule metadata, never runtime isolation or release acceptance."""

import argparse
from bisect import bisect_left
import hashlib
import json
import os
from pathlib import Path
import re
import stat


PROFILE = "newapi-core-offline-fixture-v1"
MANIFEST_KEYS = {"format", "image", "source_sha", "tree", "binary_sha", "version",
                 "cpus", "memory_mib", "files", "bootstrap"}
HOST_KEYS = {"profile", "image_content_id", "manifest_sha256", "network_mode",
             "ports_published", "readonly_input", "nonrecursive_mounts",
             "daemon_log_driver", "nonroot", "cpus", "memory_mib"}
GUEST_KEYS = {"profile", "source_sha", "source_tree", "manifest_sha256", "image_digest",
              "interfaces", "routes_off_loopback", "nonroot", "capabilities",
              "no_new_privileges", "seccomp_filter_active", "exact_private_guest_binds",
              "guest_submounts"}
MANIFEST_LIMIT = 8 * 1024 * 1024
RECEIPT_LIMIT = 32 * 1024
MODES = {"0444", "0555", "0644", "0755", "0600", "0700"}
HARNESS = "source/ops/qa/core-upgrade/"
REQUIRED_FILES = {HARNESS + name for name in (
    "offline-fixture-launch.sh", "run.sh", "compare.py", "gates.py", "harness.py", "load_clock.py", "redis_pause.py",
    "metrics.py", "preflight.py", "price_oracle.py", "reconcile.py", "sample.py", "seed.go", "summarize.py")}
REQUIRED_FILES |= {"artifacts/gateway", "artifacts/seed", "runtime/go/bin/go"}
REQUIRED_FILES |= {"runtime/pg18/usr/lib/postgresql/18/bin/" + name for name in
                   ("postgres", "initdb", "pg_ctl", "psql", "pg_dump", "createdb")}
REQUIRED_FILES |= {"runtime/redis-oci/usr/local/bin/redis-server",
                   "runtime/redis-oci/usr/local/bin/redis-cli"}


class InvalidEvidence(ValueError):
    """Only fixed, sanitized reason codes may cross the command boundary."""


def need(ok, code):
    if not ok:
        raise InvalidEvidence(code)


def hex_value(value, length):
    return type(value) is str and re.fullmatch(r"[0-9a-f]{%d}" % length, value) is not None


def object_record(pairs):
    record = {}
    for key, value in pairs:
        need(key not in record, "duplicate_json_key")
        record[key] = value
    return record


def reject_constant(_value):
    raise InvalidEvidence("nonfinite_json_value")


def reject_float(_value):
    # No receipt or manifest field admits a float. Reject the raw token before
    # coercion, including finite-looking exponents that overflow Python floats.
    raise InvalidEvidence("json_float_value")


def read_json(path, limit):
    # No imports from the application, subprocesses, sockets or runtime commands.
    # Linux O_NOFOLLOW protects the final path component, not any parent. The
    # caller must use a private immutable evidence directory on a trusted host.
    flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK
    descriptor = os.open(path, flags)
    with os.fdopen(descriptor, "rb") as source:
        before = os.fstat(source.fileno())
        need(stat.S_ISREG(before.st_mode) and before.st_nlink == 1,
             "not_single_regular_file")
        need(0 < before.st_size <= limit, "json_size_limit")
        raw = source.read(limit + 1)
        after = os.fstat(source.fileno())
        need(len(raw) == before.st_size and len(raw) <= limit and
             (before.st_size, before.st_mtime_ns, before.st_ctime_ns) ==
             (after.st_size, after.st_mtime_ns, after.st_ctime_ns), "evidence_changed")
    value = json.loads(raw, object_pairs_hook=object_record,
                       parse_constant=reject_constant, parse_float=reject_float)
    need(type(value) is dict, "json_object_required")
    return value, hashlib.sha256(raw).hexdigest()


def validate_manifest(cfg):
    need(set(cfg) == MANIFEST_KEYS and cfg["format"] == PROFILE, "manifest_schema")
    need(type(cfg["image"]) is str and re.fullmatch(
        r"[a-z0-9][a-z0-9./_-]*@sha256:[0-9a-f]{64}", cfg["image"]), "image_pin")
    need(all(hex_value(cfg[key], 40) for key in ("source_sha", "tree", "binary_sha")),
         "source_pin")
    need(type(cfg["version"]) is str and re.fullmatch(r"[a-zA-Z0-9._+-]{1,120}", cfg["version"])
         and cfg["version"].endswith("+g" + cfg["binary_sha"][:12]), "version_pin")
    need(type(cfg["cpus"]) is int and 1 <= cfg["cpus"] <= 32 and
         type(cfg["memory_mib"]) is int and 1024 <= cfg["memory_mib"] <= 65536,
         "resource_budget")
    boot = cfg["bootstrap"]
    if boot is not None:
        need(type(boot) is dict and set(boot) == {"sha", "version"} and
             hex_value(boot["sha"], 40) and type(boot["version"]) is str and
             re.fullmatch(r"[a-zA-Z0-9._+-]{1,120}", boot["version"]) and
             boot["version"].endswith("+g" + boot["sha"][:12]), "bootstrap_pin")
    files = cfg["files"]
    need(type(files) is dict and 0 < len(files) <= 100000 and REQUIRED_FILES <= files.keys(),
         "file_inventory")
    artifacts = {"artifacts/gateway", "artifacts/seed"}
    if boot is not None:
        artifacts.add("artifacts/bootstrap")
    need({name for name in files if name.startswith("artifacts/")} == artifacts,
         "artifact_inventory")
    for name, spec in files.items():
        need(re.fullmatch(r"[a-zA-Z0-9_@.+/-]+", name) and
             not any(part in ("", ".", "..", ".env", ".aws", ".ssh", ".kube", ".netrc",
                              ".pgpass", ".pg_service.conf") for part in name.split("/")) and
             name.startswith(("source/", "runtime/", "artifacts/")), "file_name")
        need(type(spec) is dict and set(spec) == {"sha256", "mode"} and
             hex_value(spec["sha256"], 64) and type(spec["mode"]) is str and
             spec["mode"] in MODES, "file_descriptor")
    # A regular file cannot be another listed file's directory. Search the
    # first lexicographic member of each slash-delimited prefix range: a sibling
    # like source/x-extra may otherwise hide source/x/y from an adjacent check.
    names = sorted(files)
    for name in names:
        prefix = name + "/"
        i = bisect_left(names, prefix)
        need(i == len(names) or not names[i].startswith(prefix), "file_ancestor_collision")
    executable_files = artifacts | {HARNESS + "run.sh", "runtime/go/bin/go"}
    executable_files |= {name for name in REQUIRED_FILES if name.startswith((
        "runtime/pg18/", "runtime/redis-oci/"))}
    need(all(int(files[name]["mode"], 8) & 0o111 for name in executable_files), "executable_mode")


def verify_leg(contract, approved_digest, host_receipt, guest_receipt):
    need(hex_value(approved_digest, 64), "approved_manifest_digest_required")
    cfg, digest = read_json(contract, MANIFEST_LIMIT)
    need(digest == approved_digest, "unapproved_manifest")
    validate_manifest(cfg)
    host, host_digest = read_json(host_receipt, RECEIPT_LIMIT)
    guest, guest_digest = read_json(guest_receipt, RECEIPT_LIMIT)
    need(set(host) == HOST_KEYS and set(guest) == GUEST_KEYS, "receipt_schema")
    need(host["profile"] == guest["profile"] == PROFILE and
         host["manifest_sha256"] == guest["manifest_sha256"] == digest, "receipt_manifest_binding")
    need(type(host["image_content_id"]) is str and re.fullmatch(
        r"sha256:[0-9a-f]{64}", host["image_content_id"]) and
         guest["image_digest"] == cfg["image"], "receipt_image_binding")
    need(guest["source_sha"] == cfg["source_sha"] and guest["source_tree"] == cfg["tree"],
         "receipt_source_binding")
    need(type(host["cpus"]) is int and host["cpus"] == cfg["cpus"] and
         type(host["memory_mib"]) is int and host["memory_mib"] == cfg["memory_mib"],
         "receipt_resource_binding")
    need(host["network_mode"] == "none" and host["daemon_log_driver"] == "none" and
         host["ports_published"] is False and all(host[key] is True for key in
         ("readonly_input", "nonrecursive_mounts", "nonroot")), "host_policy")
    need(guest["interfaces"] == ["lo"] and all(guest[key] is False for key in
         ("routes_off_loopback", "capabilities", "guest_submounts")) and
         all(guest[key] is True for key in ("nonroot", "no_new_privileges",
             "seccomp_filter_active", "exact_private_guest_binds")), "guest_policy")
    return cfg, host, {"manifest_sha256": digest, "host_receipt_sha256": host_digest,
                       "guest_receipt_sha256": guest_digest,
                       "harness_revision": cfg["source_sha"], "harness_tree": cfg["tree"],
                       "binary_revision": cfg["binary_sha"]}


def verify_pair(baseline, candidate):
    """Arguments are (contract path, approved SHA256, host path, guest path)."""
    left, left_host, left_record = verify_leg(*baseline)
    right, right_host, right_record = verify_leg(*candidate)
    need(left["binary_sha"] != right["binary_sha"] and
         left["files"]["artifacts/gateway"]["sha256"] !=
         right["files"]["artifacts/gateway"]["sha256"], "distinct_binaries_required")
    need(all(left[key] == right[key] for key in
         ("image", "source_sha", "tree", "cpus", "memory_mib", "bootstrap")),
         "different_recorded_conditions")
    need(left_host["image_content_id"] == right_host["image_content_id"], "different_image_content")
    common_left = {name: spec for name, spec in left["files"].items() if name != "artifacts/gateway"}
    common_right = {name: spec for name, spec in right["files"].items() if name != "artifacts/gateway"}
    need(common_left == common_right and left["files"]["artifacts/gateway"]["mode"] ==
         right["files"]["artifacts/gateway"]["mode"], "different_staging_descriptors")
    return {"status": "recorded_metadata_consistent_only", "recorded_metadata_consistent": True,
            "runtime_evidence_bound": False, "isolation_authenticated": False,
            "formal_qualification_passed": False, "baseline": left_record, "candidate": right_record,
            "limitation": "Pre-launch receipts contain no fresh run nonce, completed-run seal or artifact hashes. "
                          "They can be copied or fabricated and do not prove a run, isolation, settlement, performance "
                          "or actual staged file bytes. The formal comparator must be evaluated separately."}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for leg in ("baseline", "candidate"):
        parser.add_argument("--" + leg + "-contract", type=Path, required=True)
        parser.add_argument("--" + leg + "-manifest-sha256", required=True)
        parser.add_argument("--" + leg + "-host", type=Path, required=True)
        parser.add_argument("--" + leg + "-guest", type=Path, required=True)
    args = parser.parse_args()
    try:
        def leg(name):
            return tuple(getattr(args, name + "_" + suffix) for suffix in
                         ("contract", "manifest_sha256", "host", "guest"))
        print(json.dumps(verify_pair(leg("baseline"), leg("candidate")), indent=2))
        return 0  # Metadata consistency ONLY; never a release/acceptance exit code.
    except InvalidEvidence as exc:
        code = str(exc)
    except (AttributeError, OSError, TypeError, KeyError, ValueError, UnicodeError, RecursionError):
        code = "unreadable_or_invalid_evidence"
    print(json.dumps({"status": "invalid_recorded_metadata", "reason": code,
                      "recorded_metadata_consistent": False, "runtime_evidence_bound": False,
                      "isolation_authenticated": False, "formal_qualification_passed": False}))
    return 2


if __name__ == "__main__":
    raise SystemExit(main())
