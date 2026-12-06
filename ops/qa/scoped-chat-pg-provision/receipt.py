"""Strict source-only evidence receiver for one scoped PG acceptance run.

Not a launcher, process certifier, permission gate, or financial result.
The consumer must supply independently observed host and immutable-stage facts.
"""
from __future__ import annotations

import hashlib
import json
import re


FORMAT = "newapi-scoped-chat-provision-receipt-v1"
LAUNCH_PROFILE = "newapi-scoped-chat-pg-provision-v1"
MARKER = "scoped_chat_external_e2e_wrapper_verified_v1"
# Outer compiled test capture; its internal Go child has a separate 32-KiB cap.
CAPTURE_LIMIT = 64 << 10
PHASES = ("roles", "read_runtime_oid", "schema", "seal", "runtime_readback")
TEST_BINARY = "runtime/tests/scoped-chat-original-pg.test"
TEST_ARGS = ("-test.run=^TestScopedChatOriginalPGFreshHold$", "-test.count=1",
             "-test.parallel=1", "-test.timeout=60s")
INVENTORY_PATH = "artifacts/lifecycle-runtime.json"


class Refused(ValueError):
    """Fixed labels only, never echo private evidence or process output."""


def require(condition, reason):
    if not condition:
        raise Refused(reason)


def strict_object(raw, limit=32768):
    require(type(raw) is bytes and 0 < len(raw) <= limit, "receipt_extent")
    def unique(pairs):
        obj = {}
        for key, value in pairs:
            require(key not in obj, "duplicate_receipt_key")
            obj[key] = value
        return obj
    def bad_constant(_value):
        raise Refused("receipt_nonfinite")
    try:
        obj = json.loads(raw.decode("utf-8"), object_pairs_hook=unique, parse_constant=bad_constant)
    except (UnicodeError, ValueError, RecursionError) as exc:
        if isinstance(exc, Refused):
            raise
        raise Refused("invalid_receipt_json") from None
    require(type(obj) is dict, "receipt_not_object")
    return obj


def exact_fields(obj, fields):
    require(type(obj) is dict and set(obj) == set(fields), "receipt_fields")


def exact_values(obj, fixed):
    require(type(obj) is dict and all(k in obj and type(obj[k]) is type(v) and obj[k] == v
                                     for k, v in fixed.items()), "receipt_values")


def sha256(raw):
    return hashlib.sha256(raw).hexdigest()


def hexstring(value, n):
    return type(value) is str and len(value) == n and re.fullmatch(r"[0-9a-f]+", value) is not None


def observe_test_marker(raw, *, overflow):
    """A bounded ephemeral capture; never retain or forward the raw output."""
    require(type(overflow) is bool and not overflow, "test_output_truncated")
    require(type(raw) is bytes and 0 < len(raw) <= CAPTURE_LIMIT and
            raw.endswith(b"\n") and b"\r" not in raw and b"\x00" not in raw,
            "test_output_framing")
    lines = raw.split(b"\n")
    require(lines.count(MARKER.encode("ascii")) == 1, "test_marker_count")
    # A nonzero exit is independently checked by the controller. Refuse an
    # exact Go terminal failure even if some other line says verified.
    require(b"FAIL" not in lines, "test_terminal_failure")
    return {"outer_marker": MARKER, "outer_marker_count": 1, "test_output_truncated": False}


SOURCE = "source/ops/qa/scoped-chat-pg-provision/receipt.py"
LAUNCH_SOURCE = "source/ops/qa/scoped-chat-pg-provision/launch.py"
LIFECYCLE_SOURCE = "source/ops/qa/scoped-chat-pg-provision/lifecycle_contract.py"
PROVISION_SOURCE = "source/ops/qa/scoped-chat-pg-provision/provision.py"
RUNNER_SOURCE = "source/ops/qa/scoped-chat-pg-provision/runner.py"
BOOTSTRAP_SOURCE = "source/ops/qa/scoped-chat-pg-provision/bootstrap.py"
SEAL_SOURCE = "source/ops/qa/scoped-chat-pg-provision/seal.py"
SCHEMA_MANIFEST = "source/ops/qa/scoped-chat-pg-base/source-manifest.json"
SCHEMA_ARTIFACT = "artifacts/base-source.json"
DEPENDENCY_REVIEW = "artifacts/lifecycle-dependency-review.json"
POSTGRES_BINARY = "runtime/pg18.6/bin/postgres"
INVENTORY_FORMAT = "newapi-scoped-chat-lifecycle-v1"
PG_TOOLS = tuple("runtime/pg18.6/bin/" + name for name in
                 ("initdb", "postgres", "pg_ctl", "psql", "pg_isready", "pg_controldata"))


def file_pin(files, key, modes):
    entry = files.get(key)
    exact_fields(entry, ("sha256", "mode"))
    require(hexstring(entry["sha256"], 64) and entry["mode"] in modes, "evidence_file_pin")
    return entry["sha256"]


def _approved_binding(contract_raw, approved_sha, inventory_raw):
    """The SHA comes from explicit approval, never from receipt packets."""
    require(hexstring(approved_sha, 64) and type(contract_raw) is bytes and
            0 < len(contract_raw) <= 8 << 20 and sha256(contract_raw) == approved_sha,
            "unapproved_evidence_contract")
    outer = strict_object(contract_raw, 8 << 20)
    exact_fields(outer, ("format", "source_sha", "source_tree", "cpus", "memory_mib", "image", "files"))
    require(outer["format"] == LAUNCH_PROFILE and hexstring(outer["source_sha"], 40) and
            hexstring(outer["source_tree"], 40) and type(outer["image"]) is str and
            re.fullmatch(r"[a-z0-9][a-z0-9./_-]*@sha256:[0-9a-f]{64}", outer["image"]) is not None,
            "approved_candidate_identity")
    require(type(outer["cpus"]) is int and 1 <= outer["cpus"] <= 32 and
            type(outer["memory_mib"]) is int and 1024 <= outer["memory_mib"] <= 65536 and
            type(outer["files"]) is dict, "approved_resource_or_inventory_shape")
    files = outer["files"]
    modes = ("0400", "0444", "0500", "0555")
    required = {file: file_pin(files, file, modes) for file in (
        SOURCE, LAUNCH_SOURCE, LIFECYCLE_SOURCE, PROVISION_SOURCE,
        RUNNER_SOURCE, BOOTSTRAP_SOURCE, SEAL_SOURCE, SCHEMA_MANIFEST,
        SCHEMA_ARTIFACT, DEPENDENCY_REVIEW, INVENTORY_PATH,
    )}
    test_sha = file_pin(files, TEST_BINARY, ("0555",))
    postgres_sha = file_pin(files, POSTGRES_BINARY, ("0555",))
    require(type(inventory_raw) is bytes and 0 < len(inventory_raw) <= 2 << 20 and
            sha256(inventory_raw) == required[INVENTORY_PATH], "unapproved_runtime_inventory")
    inv = strict_object(inventory_raw, 2 << 20)
    exact_fields(inv, ("format", "image", "source_sha", "source_tree", "postgres_version_num",
                       "runtime_files", "dependency_review_sha256", "test_build"))
    pinned_identity = {key: outer[key] for key in ("source_sha", "source_tree", "image")}
    exact_values(inv, {**pinned_identity, "format": INVENTORY_FORMAT, "postgres_version_num": 180006,
                       "dependency_review_sha256": required[DEPENDENCY_REVIEW]})
    runtime = inv["runtime_files"]
    require(type(runtime) is list and 7 <= len(runtime) <= 20000 and all(type(path) is str for path in runtime)
            and runtime == sorted(set(runtime)) and {TEST_BINARY, *PG_TOOLS} <= set(runtime)
            and set(runtime) == {name for name in files if name.startswith("runtime/")}, "runtime_inventory_binding")
    require(any(path.startswith("runtime/pg18.6/lib/") for path in runtime) and
            any(path.startswith("runtime/pg18.6/share/") for path in runtime), "missing_runtime_closure")
    for path in runtime:
        if path in PG_TOOLS or path == TEST_BINARY:
            file_pin(files, path, ("0555",))
            continue
        require(path.startswith(("runtime/pg18.6/lib/", "runtime/pg18.6/share/")) and
                re.fullmatch(r"[A-Za-z0-9_@.+/-]+", path) is not None and
                all(p not in ("", ".", "..") for p in path.split("/")), "unexpected_runtime_inventory_path")
        file_pin(files, path, ("0444", "0555"))
    build = inv["test_build"]
    expected_build = {"source_sha": outer["source_sha"], "source_tree": outer["source_tree"],
                      "package": "./e2e/billingrecovery", "tag": "scoped_chat_original_pg_qa",
                      "go_version": "go1.27.4", "path": TEST_BINARY,
                      "sha256": test_sha, "args": list(TEST_ARGS)}
    exact_fields(build, expected_build)
    exact_values(build, expected_build)
    return {
        **pinned_identity, "contract_sha256": approved_sha,
        "cpus": outer["cpus"], "memory_mib": outer["memory_mib"], "test_binary_sha256": test_sha,
        "postgres_binary_sha256": postgres_sha, "launcher_sha256": required[LAUNCH_SOURCE],
        "lifecycle_inventory_sha256": required[INVENTORY_PATH], "schema_artifact_sha256": required[SCHEMA_ARTIFACT],
    }


def _host_binding(live, pinned):
    """Parameters measured by the launcher, not read back from JSON evidence.

    Keeping live observations separate prevents a serialized receipt from
    representing its own authorization, container identity or elapsed time.
    """
    expected = {
        "state": "exited", "pid": 0, "exit_code": 0, "oom_killed": False,
        "timed_out": False, "cancelled": False, "forced_stop": False, "identity_revalidated": True,
        "staging_unchanged": True, "failure_artifact_present": False, "cleanup_mode": "remove-exited",
    }
    exact_fields(live, (*expected, "run_id", "container_id", "image_content_id", "staging_identity",
                        "started_monotonic_ns", "observed_exit_monotonic_ns", "deadline_monotonic_ns"))
    exact_values(live, expected)
    require(hexstring(live["run_id"], 64) and live["run_id"] != "0" * 64 and
            hexstring(live["container_id"], 64) and type(live["image_content_id"]) is str and
            re.fullmatch(r"sha256:[0-9a-f]{64}", live["image_content_id"]) is not None, "host_run_identity")
    stage = live["staging_identity"]
    require(type(stage) is list and len(stage) == 5 and all(type(x) is str for x in stage)
            and re.fullmatch(r"[1-9][0-9]{0,19}", stage[0]) is not None and stage[1] in ("squashfs", "erofs")
            and re.fullmatch(r"[0-9]{1,10}:[0-9]{1,10}", stage[2]) is not None
            and re.fullmatch(r"[1-9][0-9]{0,19}", stage[3]) is not None and stage[4] == "/",
            "host_immutable_identity")
    start, observed, deadline = (live[k] for k in ("started_monotonic_ns", "observed_exit_monotonic_ns",
                                                  "deadline_monotonic_ns"))
    require(all(type(t) is int for t in (start, observed, deadline))
            and 0 < start < observed < deadline and deadline - start <= 300_000_000_000,
            "host_terminal_deadline")
    return {
        "format": LAUNCH_PROFILE, **{key: pinned[key] for key in ("contract_sha256", "source_sha", "source_tree",
                                                                     "image", "launcher_sha256", "cpus", "memory_mib")},
        "run_id": live["run_id"], "container_id": live["container_id"], "image_content_id": live["image_content_id"],
        "network": "none", "host_mount_count": 2, "nonrecursive_mounts": True, "ports_published": False,
        "pids_limit": 256, "immutable_snapshot_fs": stage[1], "staging_identity": list(stage),
    }


def _guest_binding(host):
    return {
        "format": LAUNCH_PROFILE, **{key: host[key] for key in ("run_id", "contract_sha256", "source_sha",
                                                              "source_tree", "image", "immutable_snapshot_fs")},
        "nonroot": True, "network": "none", "interfaces": ["lo"], "two_private_mounts": True,
        "no_new_privileges": True, "seccomp": True, "checked_provision_source": True,
    }


def _runner_binding(pinned, host, guest_raw):
    return {
        "format": FORMAT, "acceptance": "passed", "run_id": host["run_id"], "guest_receipt_sha256": sha256(guest_raw),
        **{key: pinned[key] for key in ("contract_sha256", "source_sha", "source_tree", "image",
                                       "test_binary_sha256", "lifecycle_inventory_sha256", "schema_artifact_sha256",
                                       "postgres_binary_sha256")},
        "postgresql_version_num": 180006, "phases": list(PHASES), "bootstrap_disconnected": True,
        "test_starts": 1, "test_exit_code": 0, "outer_marker": MARKER, "outer_marker_count": 1,
        "test_output_truncated": False, "test_timed_out": False, "test_cancelled": False,
        "test_descendants_gone": True, "owned_pg_reaped": True, "pg_stop_forced": False,
        "pgdata_storage": "private-tmpfs", "persistent_crash_acceptance": False,
    }


def validate_completed_run(*, approved_contract_raw, approved_contract_sha256, approved_inventory_raw,
                           host_receipt_raw, guest_receipt_raw, runner_receipt_raw, host_observation):
    """Cross-bind one precise fixture result; call only after verified cleanup.

    The caller must be the reviewed launcher with independently observed live
    measurements, a verified immutable stage, one checked local OCI capsule,
    exclusively owned evidence files and exact configured launch provenance.
    The source-only module cannot certify callers, signatures, execution,
    durability beyond private tmpfs, why a postmaster stopped, nor production.
    """
    pinned = _approved_binding(approved_contract_raw, approved_contract_sha256, approved_inventory_raw)
    host = _host_binding(host_observation, pinned)
    actual_host = strict_object(host_receipt_raw)
    exact_fields(actual_host, host)
    exact_values(actual_host, host)
    actual_guest = strict_object(guest_receipt_raw)
    guest = _guest_binding(host)
    exact_fields(actual_guest, guest)
    exact_values(actual_guest, guest)
    runner = _runner_binding(pinned, host, guest_receipt_raw)
    actual_runner = strict_object(runner_receipt_raw)
    exact_fields(actual_runner, (*runner, "system_identifier"))
    exact_values(actual_runner, runner)
    system_id = actual_runner["system_identifier"]
    require(type(system_id) is str and re.fullmatch(r"[1-9][0-9]{0,19}", system_id) is not None
            and int(system_id) < 2**64, "owned_system_identifier")
    return {"acceptance": "same-run-isolated-fixture-evidence-matched",
            "run_id": host["run_id"], "container_id": host["container_id"],
            "contract_sha256": pinned["contract_sha256"], "source_sha": pinned["source_sha"],
            "source_tree": pinned["source_tree"], "image": pinned["image"],
            "test_binary_sha256": pinned["test_binary_sha256"], "runner_receipt_sha256": sha256(runner_receipt_raw),
            "fixture_marker_count": 1, "pg_stop_causation_proven": False,
            "persistent_crash_acceptance": False}
