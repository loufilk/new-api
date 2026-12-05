import copy
import json
import pathlib
import tempfile
import unittest

from compare import compare
import test_gates


class ComparisonTest(unittest.TestCase):
    def pair(self, mutate=lambda _: None):
        h, a, b = "a" * 40, "b" * 40, "c" * 40

        def binary(revision):
            return {"revision": revision, "sha256": revision,
                    "version": "im.22+g" + revision[:12],
                    "build_settings": {"GOOS": "linux", "GOARCH": "amd64", "vcs": "git",
                                       "vcs.revision": revision, "vcs.modified": "false"}}

        fixture = {
            "preflight.json": {"harness_revision": h, "harness_sha256": {"run.sh": "s"},
                               "postgres": "18.6", "redis": "8.8.0", "go": "1.27.4",
                               "binaries": {"QA_SEED": binary(h), "QA_BINARY": binary(a)}},
            "result.json": {"source_commit": h, "binary_source_commit": a, "run_kind": "fresh-seeded",
                            "arrivals": {"rpm": 99, "control_rpm": 1, "plateau_seconds": 60,
                                         "stream_seconds": 120, "long_every": 10, "planned": 100,
                                         "run": "123456abcdef",
                                         "max_inflight": 2500, "max_schedule_lag_ms": 500,
                                         "outcomes": {"success": 100}, "retry_count": 0, "interrupted": False,
                                         "arrival_seconds": 60, "unissued_after_stop": 0},
                            "reconciliation": {"mismatch_count": 0, "unresolved_count": 0, "clients": 100, "success_checked": 100},
                            "groups": {}, "resources": {}}}
        fixture["client.summary.json"] = copy.deepcopy(fixture["result.json"]["arrivals"])
        fixture["reconciliation.json"] = copy.deepcopy(fixture["result.json"]["reconciliation"])
        fixture["client.jsonl"] = test_gates.LoadGateTest().raw_sample()[1]
        right = copy.deepcopy(fixture)
        right["result.json"]["binary_source_commit"] = b
        right["preflight.json"]["binaries"]["QA_BINARY"] = binary(b)
        mutate(right)
        with tempfile.TemporaryDirectory() as temporary:
            left_dir, right_dir = pathlib.Path(temporary, "left"), pathlib.Path(temporary, "right")
            for directory, contents in ((left_dir, fixture), (right_dir, right)):
                directory.mkdir()
                for name, value in contents.items():
                    (directory / name).write_text("".join(json.dumps(row) + "\n" for row in value) if name == "client.jsonl" else json.dumps(value))
                for name in ("runtime-config.txt", "pg-settings.txt", "fixture-contract.json", "pricing-options-before.jsonl", "pricing-options-after.jsonl"):
                    (directory / name).write_text("identical\n")
                provenance = contents["preflight.json"]
                target = provenance["binaries"]["QA_BINARY"]
                bootstrap = provenance["binaries"].get("QA_BOOTSTRAP", target)
                (directory / "source-commit.txt").write_text(provenance["harness_revision"])
                (directory / "binary-source-commit.txt").write_text(target["revision"])
                (directory / "binary-version.txt").write_text(target["version"])
                for name, binary_record in (("status.json", target), ("bootstrap-status.json", bootstrap)):
                    (directory / name).write_text(json.dumps({"success": True, "data": {"version": binary_record["version"]}}))
            return compare(left_dir, right_dir)

    def test_same_conditions_different_binary(self):
        result = self.pair()
        self.assertTrue(result["same_recorded_conditions"])
        self.assertEqual(result["legs"]["candidate"]["blocking_findings"], [])

    def test_changed_harness_or_seed_cannot_be_equivalent(self):
        for mutate in (lambda x: x["preflight.json"].update(harness_revision="changed"),
                       lambda x: x["preflight.json"]["binaries"]["QA_SEED"].update(sha256="changed")):
            self.assertFalse(self.pair(mutate)["same_recorded_conditions"])

    def test_http_success_with_pending_settlement_fails_gate(self):
        result = self.pair(lambda x: x["result.json"]["reconciliation"].update(unresolved_count=1))
        self.assertIn("ledger discrepancy or unresolved state", result["legs"]["candidate"]["blocking_findings"])

    def test_cancelled_window_and_replay_not_accepted(self):
        for change in ({"interrupted": True}, {"retry_count": 1}, {"planned": 200}, {"arrival_seconds": 10}):
            result = self.pair(lambda x: x["result.json"]["arrivals"].update(change))
            self.assertTrue(result["legs"]["candidate"]["blocking_findings"])

    def test_result_cannot_claim_another_source_revision(self):
        for key in ("source_commit", "binary_source_commit"):
            with self.subTest(key=key):
                result = self.pair(lambda x: x["result.json"].update({key: "d" * 40}))
                self.assertTrue(result["legs"]["candidate"]["blocking_findings"])

    def test_dirty_binary_fails_even_when_two_legs_match(self):
        result = self.pair(lambda x: x["preflight.json"]["binaries"]["QA_BINARY"]["build_settings"].update({"vcs.modified": "true"}))
        self.assertTrue(result["legs"]["candidate"]["blocking_findings"])

    def test_upgrade_bootstrap_is_not_fresh_seeded_equivalence(self):
        def mutate(x):
            x["preflight.json"]["binaries"]["QA_BOOTSTRAP"] = copy.deepcopy(x["preflight.json"]["binaries"]["QA_BINARY"])
            x["result.json"]["run_kind"] = "upgrade"
        result = self.pair(mutate)
        self.assertIn("bootstrap presence", result["condition_mismatches"])
        self.assertFalse(result["legs"]["candidate"]["blocking_findings"])

    def test_single_leg_load_threshold_is_not_ledger_success(self):
        for outcomes in ({"success": 98, "gateway_reject": 2}, {"success": 99, "generator_unsent": 1}):
            with self.subTest(outcomes=outcomes):
                result = self.pair(lambda x: x["result.json"]["arrivals"].update(outcomes=outcomes))
                self.assertTrue(result["legs"]["candidate"]["blocking_findings"])

    def test_tiny_summary_cannot_claim_full_3000rpm_plateau(self):
        def mutate(x):
            for key in ("client.summary.json",):
                x[key].update(rpm=3000, control_rpm=60, plateau_seconds=1800, arrival_seconds=1800)
            x["result.json"]["arrivals"] = copy.deepcopy(x["client.summary.json"])
        findings = self.pair(mutate)["legs"]["candidate"]["blocking_findings"]
        self.assertIn("planned count differs from independent schedules", findings)
        self.assertIn("raw client count differs from configured schedules", findings)

    def test_raw_replay_missing_rows_and_result_ledger_disagreement(self):
        for mutate in (lambda x: x["client.jsonl"].pop(),
                       lambda x: x["client.jsonl"][0].update(attempt=2),
                       lambda x: x["reconciliation.json"].update(success_checked=99)):
            self.assertTrue(self.pair(mutate)["legs"]["candidate"]["blocking_findings"])


if __name__ == "__main__":
    unittest.main()
