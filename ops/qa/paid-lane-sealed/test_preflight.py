"""Offline regression source only; no PostgreSQL, Redis, network or writes.

Test execution is deliberately deferred while the owner's test hold is active.
"""
import copy
import importlib.util
import io
import json
import unittest
from contextlib import redirect_stdout
from pathlib import Path
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("sealed_preflight", Path(__file__).with_name("preflight.py"))
preflight = importlib.util.module_from_spec(spec)
spec.loader.exec_module(preflight)


class FixtureCaptureGateTests(unittest.TestCase):
    def setUp(self):
        self.contract = {
            "schema": "paid-lane-sealed-contract/v1", "purpose": "isolated-fixture-only",
            "commit": "a" * 40, "tree": "b" * 40, "capture_sha256": "c" * 64,
            "database": "newapi_lane_fixture_unit", "disposable_cluster_id": "synthetic-cluster",
            "old_writer_roles": ["old_gateway", "old_worker"],
        }
        self.capture = {
            "schema": "paid-lane-sealed-capture/v1", "commit": "a" * 40, "tree": "b" * 40,
            "redis_enabled": False, "lane_activation_allowed": False, "real_upstream_allowed": False,
            "postgres": {"database": "newapi_lane_fixture_unit", "server_address": "127.0.0.1",
                         "disposable_cluster_id": "synthetic-cluster", "server_version_num": 180006,
                         "fixture_mode": "isolated"},
            "old_writers": [{"role": role, "can_login": False, "superuser": False,
                             "owns_database": False, "owns_money_relations": False,
                             "effective_money_write": False, "membership_escalation": False,
                             "active_sessions": 0, "prepared_transactions": 0}
                            for role in self.contract["old_writer_roles"]],
        }

    def check(self, contract=None, capture=None, digest="c" * 64, git_values=None):
        # Never shell out even when these tests are eventually run.
        with patch.object(preflight, "git", side_effect=git_values or ["a" * 40, "b" * 40, ""]):
            return preflight.validate(contract or self.contract, capture or self.capture, digest, Path("unused"))

    def test_consistency_never_grants_activation_or_live_fence(self):
        result = self.check()
        self.assertTrue(result["capture_consistent"])
        for key in ("activation_allowed", "live_fence_verified", "production_qualified"):
            self.assertIs(result[key], False)

    def test_wrong_approved_capture_digest(self):
        with self.assertRaisesRegex(preflight.Rejected, "unapproved_capture"):
            self.check(digest="d" * 64)

    def test_wrong_commit_tree_and_dirty_tree(self):
        for values in (["d" * 40], ["a" * 40, "d" * 40], ["a" * 40, "b" * 40, "?? extra.py"]):
            with self.subTest(values=values), self.assertRaises(preflight.Rejected):
                self.check(git_values=values)

    def test_capture_source_identity(self):
        for field in ("commit", "tree"):
            capture = copy.deepcopy(self.capture)
            capture[field] = "d" * 40
            with self.subTest(field=field), self.assertRaises(preflight.Rejected):
                self.check(capture=capture)

    def test_non_fixture_scope(self):
        contract = copy.deepcopy(self.contract)
        contract["purpose"] = "production"
        with self.assertRaises(preflight.Rejected):
            self.check(contract=contract)

    def test_wrong_database_version_host_cluster_or_mode(self):
        for field, value in (("database", "newapi"), ("server_version_num", 190000),
                             ("server_address", "203.0.113.10"), ("fixture_mode", ""),
                             ("disposable_cluster_id", "another-cluster")):
            capture = copy.deepcopy(self.capture)
            capture["postgres"][field] = value
            with self.subTest(field=field), self.assertRaises(preflight.Rejected):
                self.check(capture=capture)

    def test_old_writer_bool_fences_are_not_optional_or_truthy(self):
        for field in ("can_login", "superuser", "owns_database", "owns_money_relations",
                      "effective_money_write", "membership_escalation"):
            for value in (True, 0, "false", None):
                capture = copy.deepcopy(self.capture)
                capture["old_writers"][0][field] = value
                with self.subTest(field=field, value=value), self.assertRaises(preflight.Rejected):
                    self.check(capture=capture)

    def test_old_writer_live_sessions_and_prepared_transactions(self):
        for field in ("active_sessions", "prepared_transactions"):
            for value in (1, -1, False, "0", None):
                capture = copy.deepcopy(self.capture)
                capture["old_writers"][0][field] = value
                with self.subTest(field=field, value=value), self.assertRaises(preflight.Rejected):
                    self.check(capture=capture)

    def test_inventory_cannot_omit_or_duplicate_a_writer(self):
        for rows in ([], self.capture["old_writers"][:1], [self.capture["old_writers"][0]] * 2):
            capture = copy.deepcopy(self.capture)
            capture["old_writers"] = rows
            with self.subTest(rows=rows), self.assertRaises(preflight.Rejected):
                self.check(capture=capture)

    def test_no_cache_or_activation_or_real_upstream(self):
        for field in ("redis_enabled", "lane_activation_allowed", "real_upstream_allowed"):
            capture = copy.deepcopy(self.capture)
            capture[field] = True
            with self.subTest(field=field), self.assertRaises(preflight.Rejected):
                self.check(capture=capture)


class InputBoundaryTests(unittest.TestCase):
    def test_duplicate_object_keys_at_every_depth(self):
        for payload in (
            b'{"schema":"first","schema":"second"}',
            b'{"postgres":{"fixture_mode":"wrong","fixture_mode":"isolated"}}',
            b'{"old_writers":[{"can_login":true,"can_login":false}]}',
        ):
            with self.subTest(payload=payload):
                with patch.object(Path, "open", return_value=io.BytesIO(payload)):
                    with self.assertRaisesRegex(preflight.Rejected, "^duplicate_json_key$"):
                        preflight.read_json(Path("input.json"))

    def test_rejection_output_never_verifies_live_fence(self):
        output = io.StringIO()
        with patch("sys.argv", ["preflight.py", "--contract", "contract.json",
                               "--evidence", "capture.json", "--repository", "repo"]):
            with patch.object(preflight, "read_json", side_effect=preflight.Rejected("duplicate_json_key")):
                with redirect_stdout(output):
                    self.assertEqual(preflight.main(), 2)
        self.assertEqual(json.loads(output.getvalue()), {
            "capture_consistent": False, "reason": "duplicate_json_key",
            "activation_allowed": False, "live_fence_verified": False,
            "production_qualified": False,
        })

    def test_git_disables_optional_index_locking_and_fsmonitor(self):
        with patch.object(preflight.subprocess, "check_output", return_value="\n") as invoke:
            self.assertEqual(preflight.git(Path("repo"), "status", "--porcelain"), "")
        invoke.assert_called_once_with(
            ["git", "--no-optional-locks", "-c", "core.fsmonitor=false",
             "-C", "repo", "status", "--porcelain"],
            stderr=preflight.subprocess.DEVNULL, text=True,
        )


if __name__ == "__main__":
    unittest.main()
