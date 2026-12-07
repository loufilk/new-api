"""Source regressions; not executed during the consolidated implementation pause."""

import copy
import hashlib
import json
from pathlib import Path
import tempfile
import unittest

from capsule_receipts import (HARNESS, InvalidEvidence, MANIFEST_LIMIT, PROFILE,
                              RECEIPT_LIMIT, REQUIRED_FILES, read_json, verify_pair)


def fixture_manifest(binary, artifact):
    files = {name: {"sha256": "a" * 64, "mode": "0755"} for name in REQUIRED_FILES}
    files["artifacts/gateway"]["sha256"] = artifact * 64
    return {"format": PROFILE, "image": "local/qa@sha256:" + "b" * 64,
            "source_sha": "c" * 40, "tree": "d" * 40, "binary_sha": binary * 40,
            "version": "fixture+g" + binary * 12, "cpus": 4, "memory_mib": 8192,
            "files": files, "bootstrap": None}


class CapsuleReceiptsTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.left = fixture_manifest("1", "2")
        self.right = fixture_manifest("3", "4")
        self.serial = 0

    def write_leg(self, cfg, change_host=None, change_guest=None):
        directory = self.root / str(self.serial)
        self.serial += 1
        directory.mkdir()
        raw = json.dumps(cfg).encode()
        digest = hashlib.sha256(raw).hexdigest()
        host = {"profile": PROFILE, "image_content_id": "sha256:" + "e" * 64,
                "manifest_sha256": digest, "network_mode": "none", "ports_published": False,
                "readonly_input": True, "nonrecursive_mounts": True, "daemon_log_driver": "none",
                "nonroot": True, "cpus": cfg["cpus"], "memory_mib": cfg["memory_mib"]}
        guest = {"profile": PROFILE, "source_sha": cfg["source_sha"], "source_tree": cfg["tree"],
                 "manifest_sha256": digest, "image_digest": cfg["image"], "interfaces": ["lo"],
                 "routes_off_loopback": False, "nonroot": True, "capabilities": False,
                 "no_new_privileges": True, "seccomp_filter_active": True,
                 "exact_private_guest_binds": True, "guest_submounts": False}
        if change_host:
            change_host(host)
        if change_guest:
            change_guest(guest)
        contract, host_path, guest_path = (directory / name for name in
                                         ("contract.json", "host.json", "guest.json"))
        contract.write_bytes(raw)
        host_path.write_text(json.dumps(host))
        guest_path.write_text(json.dumps(guest))
        return contract, digest, host_path, guest_path

    def assert_invalid(self, left, right, reason=None):
        with self.assertRaises(InvalidEvidence) as raised:
            verify_pair(left, right)
        if reason:
            self.assertEqual(str(raised.exception), reason)

    def test_valid_metadata_does_not_claim_acceptance_or_execution(self):
        baseline, candidate = self.write_leg(self.left), self.write_leg(self.right)
        self.assertNotEqual(baseline[1], candidate[1])
        result = verify_pair(baseline, candidate)
        self.assertEqual(result["status"], "recorded_metadata_consistent_only")
        self.assertTrue(result["recorded_metadata_consistent"])
        for key in ("runtime_evidence_bound", "isolation_authenticated", "formal_qualification_passed"):
            self.assertIs(result[key], False)

    def test_supplied_pin_is_not_replaced_with_file_digest(self):
        left = self.write_leg(self.left)
        self.assert_invalid((left[0], "0" * 64, left[2], left[3]), self.write_leg(self.right),
                            "unapproved_manifest")

    def test_swapped_receipts_are_rejected(self):
        left, right = self.write_leg(self.left), self.write_leg(self.right)
        self.assert_invalid((left[0], left[1], right[2], left[3]), right, "receipt_manifest_binding")
        self.assert_invalid((left[0], left[1], left[2], right[3]), right, "receipt_manifest_binding")

    def test_metrics_source_cannot_be_omitted_from_approved_capsule(self):
        del self.left["files"][HARNESS + "metrics.py"]
        self.assert_invalid(self.write_leg(self.left), self.write_leg(self.right), "file_inventory")

    def test_source_image_and_budget_must_bind_to_each_approved_contract(self):
        for target, key, value in (("host", "image_content_id", "mutable-image"),
                                   ("host", "cpus", 8), ("host", "memory_mib", 4096),
                                   ("guest", "source_sha", "f" * 40),
                                   ("guest", "source_tree", "f" * 40),
                                   ("guest", "image_digest", "local/qa:latest")):
            with self.subTest(target=target, key=key):
                mutation = lambda obj, k=key, v=value: obj.update({k: v})
                right = self.write_leg(self.right, **{"change_" + target: mutation})
                self.assert_invalid(self.write_leg(self.left), right)

    def test_policy_flags_are_exact_boolean_not_truthy(self):
        for target, flags in (("host", {"ports_published": False, "readonly_input": True,
                                         "nonrecursive_mounts": True, "nonroot": True}),
                              ("guest", {"routes_off_loopback": False, "nonroot": True,
                                          "capabilities": False, "no_new_privileges": True,
                                          "seccomp_filter_active": True, "guest_submounts": False,
                                          "exact_private_guest_binds": True})):
            for flag, value in flags.items():
                for bad in (int(value), str(value).lower(), not value):
                    with self.subTest(target=target, flag=flag, bad=bad):
                        mutation = lambda obj, k=flag, v=bad: obj.update({k: v})
                        right = self.write_leg(self.right, **{"change_" + target: mutation})
                        self.assert_invalid(self.write_leg(self.left), right)

    def test_routes_logging_interfaces_and_completion_fields_fail_closed(self):
        cases = (("host", "network_mode", "bridge"), ("host", "daemon_log_driver", "json-file"),
                 ("guest", "interfaces", ["lo", "eth0"]), ("guest", "interfaces", "lo"),
                 ("host", "completed", True), ("guest", "run_nonce", "fabricated"))
        for target, key, value in cases:
            with self.subTest(target=target, key=key):
                mutation = lambda obj, k=key, v=value: obj.update({k: v})
                self.assert_invalid(self.write_leg(self.left), self.write_leg(
                    self.right, **{"change_" + target: mutation}))

    def test_missing_receipt_field_is_not_defaulted(self):
        self.assert_invalid(self.write_leg(self.left), self.write_leg(
            self.right, change_host=lambda host: host.pop("readonly_input")), "receipt_schema")

    def test_same_binary_is_not_a_baseline_candidate_comparison(self):
        self.assert_invalid(self.write_leg(self.left), self.write_leg(self.left), "distinct_binaries_required")
        right = copy.deepcopy(self.right)
        right["files"]["artifacts/gateway"] = copy.deepcopy(self.left["files"]["artifacts/gateway"])
        self.assert_invalid(self.write_leg(self.left), self.write_leg(right), "distinct_binaries_required")

    def test_cross_leg_conditions_include_runtime_harness_seed_and_image_content(self):
        for key, value in (("cpus", 8), ("memory_mib", 4096), ("source_sha", "e" * 40),
                           ("tree", "e" * 40), ("image", "local/qa@sha256:" + "f" * 64)):
            with self.subTest(key=key):
                right = copy.deepcopy(self.right)
                right[key] = value
                self.assert_invalid(self.write_leg(self.left), self.write_leg(right), "different_recorded_conditions")
        for name in (HARNESS + "gates.py", "artifacts/seed", "runtime/go/bin/go"):
            with self.subTest(name=name):
                right = copy.deepcopy(self.right)
                right["files"][name]["sha256"] = "f" * 64
                self.assert_invalid(self.write_leg(self.left), self.write_leg(right), "different_staging_descriptors")
        self.assert_invalid(self.write_leg(self.left), self.write_leg(self.right,
            change_host=lambda host: host.update(image_content_id="sha256:" + "f" * 64)), "different_image_content")

    def test_inventory_paths_missing_tools_and_unexpected_artifacts(self):
        for name in ("source/../secret", "source/.env", "runtime//tool", "/runtime/tool", "artifacts/extra"):
            with self.subTest(name=name):
                right = copy.deepcopy(self.right)
                right["files"][name] = {"sha256": "f" * 64, "mode": "0600"}
                self.assert_invalid(self.write_leg(self.left), self.write_leg(right))
        right = copy.deepcopy(self.right)
        right["files"].pop("runtime/go/bin/go")
        self.assert_invalid(self.write_leg(self.left), self.write_leg(right), "file_inventory")

    def test_regular_file_cannot_be_a_directory_even_with_intervening_siblings(self):
        extra = {"source/x": {"sha256": "f" * 64, "mode": "0644"},
                 "source/x-extra": {"sha256": "f" * 64, "mode": "0644"},
                 "source/x.more": {"sha256": "f" * 64, "mode": "0644"}}
        left, right = copy.deepcopy(self.left), copy.deepcopy(self.right)
        left["files"].update(extra)
        right["files"].update(extra)
        self.assertTrue(verify_pair(self.write_leg(left), self.write_leg(right))[
            "recorded_metadata_consistent"])
        right["files"]["source/x/nested/y"] = {"sha256": "f" * 64, "mode": "0644"}
        self.assert_invalid(self.write_leg(left), self.write_leg(right), "file_ancestor_collision")

    def test_integer_budgets_and_executable_mode_are_strict(self):
        for key, value in (("cpus", True), ("memory_mib", "8192")):
            with self.subTest(key=key, value=value):
                right = copy.deepcopy(self.right)
                right[key] = value
                self.assert_invalid(self.write_leg(self.left), self.write_leg(right), "resource_budget")
        right = copy.deepcopy(self.right)
        right["cpus"] = 4.0
        self.assert_invalid(self.write_leg(self.left), self.write_leg(right), "json_float_value")
        right = copy.deepcopy(self.right)
        right["files"]["artifacts/gateway"]["mode"] = "0644"
        self.assert_invalid(self.write_leg(self.left), self.write_leg(right), "executable_mode")

    def test_duplicate_keys_rejected_even_in_nested_object(self):
        for raw in (b'{"a":1,"a":2}', b'{"files":{"a":1,"a":2}}'):
            path = self.root / "duplicate.json"
            path.write_bytes(raw)
            with self.assertRaisesRegex(InvalidEvidence, "duplicate_json_key"):
                read_json(path, RECEIPT_LIMIT)

    def test_nonfinite_json_and_size_limits_rejected(self):
        path = self.root / "invalid.json"
        for value in ("NaN", "Infinity", "-Infinity"):
            path.write_text('{"value":' + value + '}')
            with self.assertRaisesRegex(InvalidEvidence, "nonfinite_json_value"):
                read_json(path, RECEIPT_LIMIT)
        for limit in (RECEIPT_LIMIT, MANIFEST_LIMIT):
            path.write_bytes(b" " * (limit + 1))
            with self.assertRaisesRegex(InvalidEvidence, "json_size_limit"):
                read_json(path, limit)

    def test_raw_floats_rejected_before_numeric_conversion(self):
        path = self.root / "float.json"
        for raw in (b'{"value":4.0}', b'{"value":4e0}', b'{"nested":{"value":1e9999}}',
                    b'{"value":-1e9999}'):
            with self.subTest(raw=raw):
                path.write_bytes(raw)
                with self.assertRaisesRegex(InvalidEvidence, "json_float_value"):
                    read_json(path, RECEIPT_LIMIT)

    def test_symlink_and_hardlink_are_not_evidence_files(self):
        actual = self.root / "actual.json"
        actual.write_text('{"ok":true}')
        link = self.root / "link.json"
        link.symlink_to(actual)
        with self.assertRaises(OSError):
            read_json(link, RECEIPT_LIMIT)
        link.unlink()
        link.hardlink_to(actual)
        with self.assertRaisesRegex(InvalidEvidence, "not_single_regular_file"):
            read_json(actual, RECEIPT_LIMIT)


if __name__ == "__main__":
    unittest.main()
