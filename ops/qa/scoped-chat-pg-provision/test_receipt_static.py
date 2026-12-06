"""Authored source-only receipt examples. Not execution or real evidence."""
from copy import deepcopy
import importlib.util
import json
from pathlib import Path
import unittest

PATH = Path(__file__).with_name("receipt.py")
spec = importlib.util.spec_from_file_location("scoped_receipt_source", PATH)
r = importlib.util.module_from_spec(spec)
spec.loader.exec_module(r)


def encode(value):
    return json.dumps(value, sort_keys=True).encode("utf-8") + b"\n"


def packet():
    identity = {"source_sha": "1" * 40, "source_tree": "2" * 40,
                "image": "example.invalid/qa@sha256:" + "3" * 64}
    pg_names = ("initdb", "postgres", "pg_ctl", "psql", "pg_isready", "pg_controldata")
    runtime = sorted(["runtime/pg18.6/bin/" + name for name in pg_names] +
                     [r.TEST_BINARY, "runtime/pg18.6/lib/libpq.so", "runtime/pg18.6/share/postgres.bki"])
    inv = {"format": "newapi-scoped-chat-lifecycle-v1", **identity, "postgres_version_num": 180006,
           "runtime_files": runtime, "dependency_review_sha256": "4" * 64,
           "test_build": {**{k: identity[k] for k in ("source_sha", "source_tree")},
                          "package": "./e2e/billingrecovery", "tag": "scoped_chat_original_pg_qa",
                          "go_version": "go1.27.4", "path": r.TEST_BINARY, "sha256": "5" * 64,
                          "args": ["-test.run=^TestScopedChatOriginalPGFreshHold$", "-test.count=1",
                                   "-test.parallel=1", "-test.timeout=60s"]}}
    inv_raw = encode(inv)
    files = {name: {"mode": "0555", "sha256": "6" * 64} for name in runtime}
    files[r.TEST_BINARY]["sha256"] = "5" * 64
    files.update({name: {"mode": "0444", "sha256": "7" * 64} for name in (
        r.SOURCE, r.LAUNCH_SOURCE, r.LIFECYCLE_SOURCE, r.PROVISION_SOURCE, r.SCHEMA_ARTIFACT,
        r.RUNNER_SOURCE, r.BOOTSTRAP_SOURCE, r.SEAL_SOURCE, r.SCHEMA_MANIFEST,
    )})
    files[r.DEPENDENCY_REVIEW] = {"mode": "0444", "sha256": "4" * 64}
    files[r.INVENTORY_PATH] = {"mode": "0444", "sha256": r.sha256(inv_raw)}
    outer = {"format": "newapi-scoped-chat-pg-provision-v1", **identity, "cpus": 4, "memory_mib": 4096,
             "files": files}
    raw = encode(outer)
    shared = {**identity, "run_id": "8" * 64, "contract_sha256": r.sha256(raw)}
    staging = ["122", "squashfs", "7:33", "2", "/"]
    host = {"format": "newapi-scoped-chat-pg-provision-v1", **shared, "container_id": "9" * 64,
            "image_content_id": "sha256:" + "b" * 64, "network": "none", "host_mount_count": 2,
            "nonrecursive_mounts": True, "ports_published": False, "cpus": 4, "memory_mib": 4096,
            "pids_limit": 256, "immutable_snapshot_fs": "squashfs", "staging_identity": staging,
            "launcher_sha256": "7" * 64}
    guest = {"format": "newapi-scoped-chat-pg-provision-v1", **shared, "nonroot": True,
             "network": "none", "interfaces": ["lo"], "two_private_mounts": True,
             "no_new_privileges": True, "seccomp": True, "immutable_snapshot_fs": "squashfs",
             "checked_provision_source": True}
    guest_raw = encode(guest)
    runner = {"format": "newapi-scoped-chat-provision-receipt-v1", **shared,
              "acceptance": "passed", "guest_receipt_sha256": r.sha256(guest_raw),
              "test_binary_sha256": "5" * 64, "postgres_binary_sha256": "6" * 64,
              "lifecycle_inventory_sha256": r.sha256(inv_raw), "schema_artifact_sha256": "7" * 64,
              "postgresql_version_num": 180006, "system_identifier": "18446744073709500007",
              "phases": ["roles", "read_runtime_oid", "schema", "seal", "runtime_readback"],
              "bootstrap_disconnected": True, "test_starts": 1, "test_exit_code": 0,
              "outer_marker": "scoped_chat_external_e2e_wrapper_verified_v1",
              "outer_marker_count": 1, "test_output_truncated": False, "test_timed_out": False,
              "test_cancelled": False, "test_descendants_gone": True, "owned_pg_reaped": True,
              "pg_stop_forced": False, "pgdata_storage": "private-tmpfs",
              "persistent_crash_acceptance": False}
    observed = {"run_id": "8" * 64, "container_id": "9" * 64, "image_content_id": "sha256:" + "b" * 64,
                "staging_identity": list(staging), "state": "exited", "pid": 0, "exit_code": 0,
                "oom_killed": False, "timed_out": False, "cancelled": False, "forced_stop": False,
                "identity_revalidated": True, "staging_unchanged": True,
                "failure_artifact_present": False, "cleanup_mode": "remove-exited",
                "started_monotonic_ns": 17, "observed_exit_monotonic_ns": 73, "deadline_monotonic_ns": 100}
    return {"approved_contract_raw": raw, "approved_contract_sha256": r.sha256(raw),
            "approved_inventory_raw": inv_raw, "host_receipt_raw": encode(host),
            "guest_receipt_raw": guest_raw, "runner_receipt_raw": encode(runner), "host_observation": observed}


def change_json(data, key, **fields):
    result = deepcopy(data)
    obj = json.loads(result[key])
    obj.update(fields)
    result[key] = encode(obj)
    return result


class ReceiptSource(unittest.TestCase):
    def expect_refused(self, data):
        with self.assertRaises(r.Refused):
            r.validate_completed_run(**data)

    def test_full_fictional_agreement_is_matching_only(self):
        result = r.validate_completed_run(**packet())
        self.assertEqual(result["acceptance"], "same-run-isolated-fixture-evidence-matched")
        self.assertEqual(result["fixture_marker_count"], 1)
        self.assertFalse(result["pg_stop_causation_proven"])
        self.assertFalse(result["persistent_crash_acceptance"])
        self.assertNotIn("system_identifier", result)

    def test_source_only_receipt_and_file_presence_exit_zero_not_enough(self):
        for obj in ({}, {"format": "newapi-scoped-chat-lifecycle-v1", "kind": "source-contract-only",
                         "runtime_verified": False, "stage": "closed", "test_start_transitions": 1,
                         "failure_category": None, "acceptance": "not-run"}):
            data = packet()
            data["runner_receipt_raw"] = encode(obj)
            self.expect_refused(data)

    def test_expected_wrapper_exactly_once_and_complete(self):
        marker = r.MARKER.encode()
        self.assertEqual(r.observe_test_marker(marker + b"\nPASS\n", overflow=False)["outer_marker_count"], 1)
        variants = (b"PASS\n", b" " + marker + b"\nPASS\n", marker, marker + b"\n" + marker,
                    marker + b"\n" + marker + b"\n", marker + b"\nFAIL\n", marker + b"\r\n",
                    marker + b"\n" + b"a" * r.CAPTURE_LIMIT)
        for raw in variants:
            with self.subTest(size=len(raw)), self.assertRaises(r.Refused):
                r.observe_test_marker(raw, overflow=False)
        with self.assertRaises(r.Refused):
            r.observe_test_marker(marker + b"\nPASS\n", overflow=True)

    def test_runner_cannot_replace_approval_source_or_artifact_pins(self):
        for field, value in (("contract_sha256", "a" * 64), ("source_sha", "a" * 40),
                             ("source_tree", "a" * 40), ("image", "example.invalid/qa:latest"),
                             ("postgresql_version_num", 180007), ("test_binary_sha256", "a" * 64),
                             ("schema_artifact_sha256", "a" * 64), ("postgres_binary_sha256", "a" * 64),
                             ("lifecycle_inventory_sha256", "a" * 64)):
            with self.subTest(field=field):
                self.expect_refused(change_json(packet(), "runner_receipt_raw", **{field: value}))

    def test_run_and_guest_bytes_link_across_three_receipts(self):
        data = packet()
        for key in ("host_receipt_raw", "guest_receipt_raw", "runner_receipt_raw"):
            self.expect_refused(change_json(data, key, run_id="e" * 64))
        different_serialization = dict(data, guest_receipt_raw=data["guest_receipt_raw"] + b"\n")
        self.expect_refused(different_serialization)
        self.expect_refused(change_json(data, "runner_receipt_raw", guest_receipt_sha256="e" * 64))

    def test_host_exit_and_budget_require_independent_observations(self):
        for key, value in (("state", "running"), ("pid", 300), ("exit_code", False), ("oom_killed", True),
                           ("timed_out", True), ("cancelled", True), ("forced_stop", True),
                           ("identity_revalidated", False), ("staging_unchanged", False),
                           ("failure_artifact_present", True), ("cleanup_mode", "force-remove"),
                           ("observed_exit_monotonic_ns", 100), ("deadline_monotonic_ns", 301_000_000_000)):
            data = packet()
            data["host_observation"][key] = value
            with self.subTest(key=key):
                self.expect_refused(data)

    def test_host_cannot_be_self_observed_from_serialized_evidence(self):
        data = packet()
        data["host_observation"] = json.loads(data["host_receipt_raw"])
        self.expect_refused(data)
        data = packet()
        data["host_observation"]["container_id"] = "a" * 64
        self.expect_refused(data)

    def test_runner_refuses_replay_timeout_cancel_and_forced_pg_stop(self):
        for key, value in (("test_starts", 2), ("test_starts", True), ("outer_marker_count", 2),
                           ("test_exit_code", 2), ("test_output_truncated", True),
                           ("test_timed_out", True), ("test_cancelled", True),
                           ("bootstrap_disconnected", False), ("test_descendants_gone", False),
                           ("owned_pg_reaped", False), ("pg_stop_forced", True),
                           ("persistent_crash_acceptance", True)):
            with self.subTest(key=key):
                self.expect_refused(change_json(packet(), "runner_receipt_raw", **{key: value}))

    def test_runner_refuses_partial_phase_secret_extra_or_forged_id(self):
        for fields in ({"phases": ["roles", "schema", "runtime_readback"]},
                       {"system_identifier": "18446744073709551616"},
                       {"system_identifier": "00018"}, {"password": "do-not-print"},
                       {"stderr": "redact-me"}, {"fence_nonce": "f" * 64}):
            self.expect_refused(change_json(packet(), "runner_receipt_raw", **fields))

    def test_strict_json_duplicate_nonfinite_or_input_drift(self):
        for raw in (b'{"kind":"passed","kind":"not-run"}', b'{"x":{"p":1,"p":2}}',
                    b'{"x":NaN}', b'{"x":"\xff"}', b"[]" * 17000):
            with self.subTest(size=len(raw)), self.assertRaises(r.Refused):
                r.strict_object(raw)
        data = packet()
        self.expect_refused(dict(data, approved_contract_sha256="e" * 64))
        self.expect_refused(dict(data, approved_inventory_raw=data["approved_inventory_raw"] + b"\n"))


if __name__ == "__main__":
    unittest.main()
