import copy
import json
import pathlib
import tempfile
import unittest

from compare import FORMAL_BASELINE_REVISION, FORMAL_HARNESS_FILES, FORMAL_RUNTIME, compare, formal_leg_findings
from gates import FORMAL_PROFILE
import test_gates
from reconcile import reconcile
from qualify_single import integrated_runtime_findings
from test_reconcile import declare_accounting, export_fixture, speed_fixture, write_export


class ComparisonTest(unittest.TestCase):
    def pair(self, mutate=lambda _: None, *, formal=False, pins=None, alias=False, modes=(None, None)):
        h, a, b = "a" * 40, FORMAL_BASELINE_REVISION, "c" * 40

        def binary(revision):
            return {"revision": revision, "sha256": revision + "0" * 24,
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
                                         "arrival_seconds": 60, "unissued_after_stop": 0, "active_after_drain": 0},
                            "reconciliation": {"mismatch_count": 0, "unresolved_count": 0, "clients": 100, "success_checked": 100},
                            "groups": {}, "resources": {}}}
        def accounting_fixture(clients, mode):
            if mode == "speed_first":
                return speed_fixture(clients)
            legacy = export_fixture(clients)
            return declare_accounting(legacy, "strict") if mode == "strict" else legacy

        fixture.update(accounting_fixture(test_gates.LoadGateTest().raw_sample()[1], modes[0]))
        fixture.update({"drain-status.txt": "pre_shutdown=quiet_before_shutdown\nload_exit=0\ngateway_exit=0\nexport_exit=0\ngate=drained\n",
                        "unresolved-owners.jsonl": "", "pending-projection.jsonl": "",
                        "mock-final.json": {"kind": "coreqa-mock-v1", "pid": 1, "active": 0, "received": 100, "accepted": 100}})
        fixture["client.summary.json"] = copy.deepcopy(fixture["result.json"]["arrivals"])
        # Seal both pristine copies before mutating candidate evidence: tests
        # may substitute raw bytes but may not regenerate a successful summary.
        with tempfile.TemporaryDirectory() as pristine:
            write_export(pathlib.Path(pristine), fixture)
            exact_reconciliation = reconcile(pristine)
            self.assertEqual(exact_reconciliation["mismatch_count"], 0, exact_reconciliation["errors"])
        fixture["reconciliation.json"] = exact_reconciliation
        fixture["result.json"]["reconciliation"] = copy.deepcopy(exact_reconciliation)
        right = copy.deepcopy(fixture)
        right["result.json"]["binary_source_commit"] = b
        right["preflight.json"]["binaries"]["QA_BINARY"] = binary(b)
        # Model independent captures without reusing a run ID. The test data
        # stays entirely artificial and preserves each three-way witness join.
        new_clients = copy.deepcopy(right["client.jsonl"])
        for n, row in enumerate(new_clients, start=1):
            row["fixture_id"] = row["fixture_id"].replace("123456abcdef", "abcdef123456", 1)
            row["request_id"] = "other-" + row["request_id"]
            row["upstream_attempt_id"] = f"chatcmpl-coreqa-{20000+n:032x}"
        if modes[0] is not None:
            # New accounting mode fixtures model independently sealed right-leg
            # receipts, witnesses and capture IDs, with no cross-mode leftovers.
            for name in accounting_fixture([], modes[0]):
                right.pop(name, None)
        right.update(accounting_fixture(new_clients, modes[1]))
        if modes != (None, None):
            with tempfile.TemporaryDirectory() as pristine:
                write_export(pathlib.Path(pristine), right)
                exact = reconcile(pristine)
                self.assertEqual((exact["mismatch_count"], exact["unresolved_count"]), (0, 0), exact["errors"])
            right["reconciliation.json"] = exact
            right["result.json"]["reconciliation"] = copy.deepcopy(exact)
        right["client.summary.json"]["run"] = right["result.json"]["arrivals"]["run"] = "abcdef123456"
        mutate(right)
        with tempfile.TemporaryDirectory() as temporary:
            left_dir, right_dir = pathlib.Path(temporary, "left"), pathlib.Path(temporary, "right")
            for directory, contents in ((left_dir, fixture), (right_dir, right)):
                directory.mkdir()
                write_export(directory, contents)
                for name in ("runtime-config.txt", "pg-settings.txt"):
                    if name not in contents:
                        (directory / name).write_text("identical\n")
                provenance = contents["preflight.json"]
                target = provenance["binaries"]["QA_BINARY"]
                bootstrap = provenance["binaries"].get("QA_BOOTSTRAP", target)
                (directory / "source-commit.txt").write_text(provenance["harness_revision"])
                (directory / "binary-source-commit.txt").write_text(target["revision"])
                (directory / "binary-version.txt").write_text(target["version"])
                for name, binary_record in (("status.json", target), ("bootstrap-status.json", bootstrap)):
                    (directory / name).write_text(json.dumps({"success": True, "data": {"version": binary_record["version"]}}))
            baseline_sha, candidate_sha = (a, b) if pins is None else pins
            target_dir = right_dir / ".." / "left" if alias else right_dir
            return compare(left_dir, target_dir, formal=formal, baseline_sha=baseline_sha, candidate_sha=candidate_sha)

    def test_same_conditions_different_binary(self):
        result = self.pair()
        self.assertTrue(result["same_recorded_conditions"])
        self.assertEqual(result["legs"]["candidate"]["blocking_findings"], [])
        self.assertEqual(result["qualification_status"], "diagnostic_only_not_qualification")
        self.assertIs(result["formal_qualification_passed"], False)

    def test_speed_comparison_requires_matching_declared_and_reconciled_diagnostics(self):
        pair = self.pair(modes=("speed_first", "speed_first"))
        self.assertTrue(pair["same_recorded_conditions"], pair["condition_mismatches"])
        self.assertEqual(pair["qualification_status"], "diagnostic_only_not_qualification")
        self.assertFalse(pair["formal_qualification_passed"])
        self.assertTrue(all(not leg["blocking_findings"] for leg in pair["legs"].values()), pair["legs"])
        self.assertIsNotNone(pair["cohort_delta_candidate_minus_baseline"])
        mixed = self.pair(modes=("strict", "speed_first"))
        self.assertIn("accounting_mode", mixed["condition_mismatches"])
        self.assertIsNone(mixed["cohort_delta_candidate_minus_baseline"])
        changed = self.pair(lambda evidence: evidence["speed-receipts.jsonl"][0].update(token_id=5402),
                            modes=("speed_first", "speed_first"))
        self.assertTrue(changed["legs"]["candidate"]["blocking_findings"])
        self.assertIsNone(changed["cohort_delta_candidate_minus_baseline"])

    def test_formal_entrypoints_reject_explicit_speed(self):
        pair = self.pair(formal=True, modes=("speed_first", "speed_first"))
        self.assertFalse(pair["formal_qualification_passed"])
        self.assertTrue(all("speed_first accounting is diagnostic-only, not formal qualification"
                            in leg["blocking_findings"] for leg in pair["legs"].values()))
        with tempfile.TemporaryDirectory() as temporary:
            root = pathlib.Path(temporary)
            evidence = speed_fixture([])
            evidence["pg-settings.txt"] = "18.6\non\non\non\n100\n"
            write_export(root, evidence)
            self.assertIn("speed_first accounting is diagnostic-only, not formal qualification",
                          integrated_runtime_findings(root, {"harness_sha256": {}}))

    def test_cohorts_are_recomputed_not_copied_from_result_groups(self):
        result = self.pair(lambda x: x["result.json"].update(groups={"control": {"planned": 900, "success": 900}}))
        actual = result["legs"]["candidate"]["cohorts_from_raw_first_attempts"]
        self.assertEqual(actual["control"]["scheduled"], 1)
        self.assertEqual(actual["control"]["first_success"], 1)
        self.assertEqual(actual["hot_short"]["scheduled"], 89)
        self.assertEqual(result["cohort_delta_candidate_minus_baseline"]["control"]["first_success"], 0)

    def test_duplicate_cohort_is_unavailable_not_rounded_into_totals(self):
        result = self.pair(lambda x: x["client.jsonl"].append(copy.deepcopy(x["client.jsonl"][0])))
        leg = result["legs"]["candidate"]
        self.assertIsNone(leg["cohorts_from_raw_first_attempts"])
        self.assertIsNone(result["cohort_delta_candidate_minus_baseline"])
        self.assertTrue(any("invalid raw cohort evidence" in reason for reason in leg["blocking_findings"]))

    def test_latency_recomputed_from_raw_not_producer_percentiles(self):
        result = self.pair(lambda x: x["result.json"].update(groups={"all": {"first_ms": {"p99": -999}}}))
        leg = result["legs"]["candidate"]
        actual = leg["latency_from_raw_first_attempts"]["cohorts"]["all"]
        self.assertEqual(actual["first_ms"]["p99"], 30)
        self.assertEqual(actual["first_ms"]["samples"], 100)
        self.assertEqual(actual["non_upstream_first_ms"]["p99"], 10)
        self.assertEqual(leg["blocking_findings"], [])
        self.assertIs(leg["legacy_groups_are_unverified_producer_summaries"], True)

    def test_invalid_latency_cannot_pass_comparison_with_valid_ledger(self):
        for mutate in (lambda x: x["client.jsonl"][0].pop("duration_ms"),
                       lambda x: x["client.jsonl"][0].update(duration_ms=1),
                       lambda x: x["upstream.jsonl"][0].pop("duration_ms"),
                       lambda x: x["upstream.jsonl"][0].update(duration_ms=1)):
            with self.subTest(mutate=mutate):
                leg = self.pair(mutate)["legs"]["candidate"]
                self.assertIsNone(leg["latency_from_raw_first_attempts"])
                self.assertTrue(any("invalid raw latency evidence" in reason for reason in leg["blocking_findings"]))

    def test_duplicate_transport_identity_suppresses_numeric_cohorts(self):
        for key in ("request_id", "upstream_attempt_id"):
            with self.subTest(key=key):
                result = self.pair(lambda x: x["client.jsonl"][-1].update({key: x["client.jsonl"][0][key]}))
                self.assertIsNotNone(result["legs"]["baseline"]["cohorts_from_raw_first_attempts"])
                self.assertIsNone(result["legs"]["candidate"]["cohorts_from_raw_first_attempts"])
                self.assertIsNone(result["cohort_delta_candidate_minus_baseline"])

    def test_mismatched_conditions_keep_raw_counts_but_suppress_deltas(self):
        for mutate, mismatch in (
            (lambda x: x["preflight.json"].update(harness_sha256={"run.sh": "other"}), "harness_sha256"),
            (lambda x: x["client.summary.json"].update(max_inflight=2400), "raw_load.max_inflight"),
        ):
            with self.subTest(mismatch=mismatch):
                result = self.pair(mutate)
                self.assertFalse(result["same_recorded_conditions"])
                self.assertIn(mismatch, result["condition_mismatches"])
                for leg in result["legs"].values():
                    self.assertEqual(leg["cohorts_from_raw_first_attempts"]["control"]["first_success"], 1)
                self.assertIsNone(result["cohort_delta_candidate_minus_baseline"])

    def test_same_short_profile_cannot_qualify_even_if_both_legs_agree(self):
        result = self.pair(formal=True)
        self.assertTrue(result["same_recorded_conditions"])
        self.assertIs(result["formal_qualification_passed"], False)
        self.assertEqual(result["qualification_status"], "formal_profile_failed")
        for leg in result["legs"].values():
            self.assertIn("formal profile requires rpm=3000", leg["blocking_findings"])

    def test_formal_rejects_self_compare_and_wrong_pinned_binaries(self):
        def reused_capture(x):
            x["result.json"]["arrivals"]["run"] = "123456abcdef"
            x["client.summary.json"]["run"] = "123456abcdef"
            x["preflight.json"]["binaries"]["QA_BINARY"]["sha256"] = FORMAL_BASELINE_REVISION + "0" * 24
        result = self.pair(reused_capture, formal=True, pins=("a"*40, "b"*40))
        self.assertIs(result["formal_qualification_passed"], False)
        self.assertIn("formal requires two independent evidence runs", result["condition_mismatches"])
        self.assertIn("formal requires two distinct captured executable digests", result["condition_mismatches"])
        self.assertIn("formal binary revisions differ from explicitly pinned baseline and candidate SHAs", result["condition_mismatches"])
        self.assertIn("formal baseline is not the locked CORE production source revision", result["condition_mismatches"])
        unpinned = self.pair(formal=True, pins=(None, None))
        self.assertIn("formal requires distinct explicitly pinned baseline and candidate source SHAs", unpinned["condition_mismatches"])

        alias = self.pair(formal=True, alias=True)
        self.assertIn("formal requires two independent evidence runs", alias["condition_mismatches"])
        self.assertIn("formal reuses raw capture identity: request_id", alias["condition_mismatches"])
        self.assertIn("formal reuses raw capture identity: upstream_attempt_id", alias["condition_mismatches"])
        self.assertIn("formal binary revisions differ from explicitly pinned baseline and candidate SHAs", alias["condition_mismatches"])

        reused_binary = self.pair(lambda x: x["preflight.json"]["binaries"]["QA_BINARY"].update(
            revision=FORMAL_BASELINE_REVISION, sha256=FORMAL_BASELINE_REVISION+"0"*24), formal=True)
        self.assertNotIn("formal requires two independent evidence runs", reused_binary["condition_mismatches"])
        self.assertIn("formal binary revisions differ from explicitly pinned baseline and candidate SHAs", reused_binary["condition_mismatches"])
        self.assertIn("formal requires two distinct captured executable digests", reused_binary["condition_mismatches"])

    def test_formal_leg_requires_manifest_actual_runtime_profile_and_two_wire_timings(self):
        # Narrow positive fixture for the formal leg helper. The independent
        # raw gate (covered elsewhere) still requires all 91,800 first starts.
        _, rows, _ = test_gates.LoadGateTest().raw_sample()
        row = rows[0]
        row.update(started_ms=1, schedule_lag_ms=1, duration_ms=120050)
        evidence = {"client.summary.json": dict(FORMAL_PROFILE, arrival_seconds=1800.1),
                    "client.jsonl": [row],
                    "upstream.jsonl": [{"fixture_id": row["fixture_id"], "upstream_attempt_id": row["upstream_attempt_id"],
                                        "terminal": True, "duration_ms": 120001}],
                    "runtime-config.txt": " ".join(f"{k}={v}" for k, v in FORMAL_RUNTIME.items()),
                    "pg-settings.txt": "18.6 (fixture)\non\non\non\n100\n"}
        provenance = {"harness_revision": "a" * 40, "redis": "Redis server v=8.8.0 sha=synthetic",
                      "harness_sha256": dict.fromkeys(FORMAL_HARNESS_FILES, "a" * 64)}
        with tempfile.TemporaryDirectory() as temporary:
            root = pathlib.Path(temporary)
            write_export(root, evidence)
            self.assertEqual(formal_leg_findings(root, provenance), [])
            wrong_config = dict(evidence)
            wrong_config["runtime-config.txt"] += " reservation_mode=enforce"
            write_export(root, wrong_config)
            self.assertTrue(formal_leg_findings(root, provenance))
            write_export(root, evidence)
            self.assertTrue(formal_leg_findings(root, {**provenance, "harness_sha256": {}}))
            damaged = copy.deepcopy(evidence)
            damaged["upstream.jsonl"][0]["duration_ms"] = 1000
            write_export(root, damaged)
            self.assertTrue(formal_leg_findings(root, provenance))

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

    def test_successful_saved_summary_cannot_hide_raw_ledger_or_mock_corruption(self):
        for mutate in (lambda x: x["usage.jsonl"][0].update(upstream_request_id="different-wire-attempt"),
                       lambda x: x["upstream.jsonl"].pop(),
                       lambda x: x["ledger.jsonl"][1].update(reason="billing_refund")):
            with self.subTest(mutate=mutate):
                findings = self.pair(mutate)["legs"]["candidate"]["blocking_findings"]
                self.assertIn("saved reconciliation differs from independently recomputed raw joins", findings)

    def test_clean_ledger_does_not_substitute_for_complete_drain(self):
        for mutate in (lambda x: x.update({"drain-status.txt": "gate=not_drained\n"}),
                       lambda x: x.update({"pending-projection.jsonl": [{"request_id": "hot-0"}]}),
                       lambda x: x["mock-final.json"].update(active=True),
                       lambda x: x["mock-final.json"].update(received=101),
                       lambda x: x["client.summary.json"].update(active_after_drain=1)):
            self.assertTrue(self.pair(mutate)["legs"]["candidate"]["blocking_findings"])


if __name__ == "__main__":
    unittest.main()
