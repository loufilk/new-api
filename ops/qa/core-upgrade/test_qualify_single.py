"""Offline negative qualification cases, never a shortened formal load run."""
import copy
import json
import pathlib
import tempfile
import unittest

from compare import FORMAL_HARNESS_FILES, FORMAL_RUNTIME
from analytics_evidence import ANALYTICS_FILES, ANALYTICS_RUNTIME
from qualify_single import integrated_runtime_findings, qualify
from reconcile import reconcile
import test_gates
from test_reconcile import export_fixture, write_export
from test_admission_evidence import admission_fixture, admission_trace


class SingleCandidateEvidenceTest(unittest.TestCase):
    revision = "c" * 40

    def fixture(self):
        summary, clients, _ = test_gates.LoadGateTest().raw_sample()
        summary.update(stream_seconds=120, max_inflight=2500, max_schedule_lag_ms=500, active_after_drain=0)
        for row in clients:
            row["schedule_lag_ms"] = 1
            if row["stream"]:
                row["duration_ms"] = 120050
        evidence = export_fixture(clients)
        for row, mock, usage in zip(clients, evidence["upstream.jsonl"], evidence["usage.jsonl"]):
            if row["stream"]:
                mock["duration_ms"] = 120001
            metadata = json.loads(usage["other"])
            metadata["admin_info"] = {"output_reservation": {"mode": "enforce", "status": "reserved"},
                                      "account_admission": admission_trace()}
            usage["other"] = json.dumps(metadata)

        def binary(revision):
            return {"revision": revision, "sha256": revision + "0" * 24, "version": "im.22+g" + revision[:12],
                    "build_settings": {"vcs": "git", "vcs.revision": revision, "vcs.modified": "false"}}

        candidate, old = binary(self.revision), binary("b" * 40)
        required = FORMAL_HARNESS_FILES | ANALYTICS_FILES | {"ops/qa/core-upgrade/" + name for name in
                                          ("load_clock.py", "redis_pause.py", "qualify_single.py", "roles_rehearsal.py", "admission_fixture.go", "admission_evidence.py", "admission_snapshot.sql", "account_cap_challenge.py", "ack_loss_evidence.py")}
        provenance = {"harness_revision": self.revision, "harness_sha256": dict.fromkeys(required, "d" * 64),
                      "postgres": "postgres (PostgreSQL) 18.6", "redis": "Redis server v=8.8.0",
                      "binaries": {"QA_BINARY": candidate, "QA_SEED": candidate, "QA_BOOTSTRAP": old}}
        runtime = {**FORMAL_RUNTIME, **ANALYTICS_RUNTIME, "reservation_mode": "enforce", "core_profile": "core-v1",
                   "account_cap": "1", "worker_pool_open": "10", "admin_pool_open": "10", "wallet_lock_sample_per_mille": "0"}
        evidence.update({
            "client.summary.json": summary, "preflight.json": provenance,
            "source-commit.txt": self.revision, "binary-source-commit.txt": self.revision,
            "bootstrap-source-commit.txt": old["revision"],
            "seed-source-commit.txt": self.revision, "binary-version.txt": candidate["version"],
            "status.json": {"success": True, "data": {"version": candidate["version"]}},
            "bootstrap-status.json": {"success": True, "data": {"version": old["version"]}},
            "runtime-config.txt": " ".join(key + "=" + value for key, value in runtime.items()),
            "pg-settings.txt": "18.6 (isolated)\non\non\non\n100\n",
            "resources.jsonl": [{"pg": {"db": {"numbackends": 7}, "blocked": 2}}],
            "faults-plan.json": {"mode": "off"}, "faults-result.json": {"mode": "off", "completed": True}, "faults.jsonl": [],
            "roles-status.json": {"profile": "core-v1", "account_cap": 1, "gateway_exit": 0, "worker_exit": 0, "admin_exit": 0},
            "unresolved-owners.jsonl": "", "pending-projection.jsonl": "",
            "drain-status.txt": "pre_shutdown=quiet_before_shutdown\nload_exit=0\ngateway_exit=0\nexport_exit=0\ngate=drained\n",
            "mock-final.json": {"kind": "coreqa-mock-v1", "pid": 1, "active": 0, "received": 100, "accepted": 100},
            "result.json": {"source_commit": self.revision, "binary_source_commit": self.revision, "run_kind": "upgrade",
                            "arrivals": copy.deepcopy(summary), "groups": {"control": {"success": 99999}},
                            "resources": {"max_pg_connections": 99999}},
        })
        evidence.update(admission_fixture(candidate["sha256"]))
        return evidence

    def run_fixture(self, mutation=lambda evidence: None):
        evidence = self.fixture()
        with tempfile.TemporaryDirectory() as temporary:
            root = pathlib.Path(temporary)
            write_export(root, evidence)
            ledger = reconcile(root)
            self.assertEqual((ledger["mismatch_count"], ledger["unresolved_count"]), (0, 0))
            evidence["reconciliation.json"] = ledger
            evidence["result.json"]["reconciliation"] = copy.deepcopy(ledger)
            mutation(evidence)
            write_export(root, evidence)
            return qualify(root, self.revision, "b" * 40)

    def test_reports_raw_cohorts_latencies_and_resources_without_trusting_groups(self):
        result = self.run_fixture()
        self.assertFalse(result["passed"])  # This small fixture cannot pass the 30-minute gate.
        self.assertEqual(result["cohorts_from_raw_first_attempts"]["control"]["first_success"], 1)
        self.assertEqual(result["latency_from_raw_first_attempts"]["cohorts"]["control"]["first_ms"]["p99"], 30)
        self.assertEqual(result["resources"]["max_pg_connections"], 7)
        self.assertNotIn("groups", result)
        self.assertFalse(any("provenance" in finding or "actual PostgreSQL" in finding
                             or "integrated formal profile" in finding for finding in result["findings"]))

    def test_actual_server_durability_and_fixed_role_settings_are_required(self):
        evidence = self.fixture()
        with tempfile.TemporaryDirectory() as temporary:
            root = pathlib.Path(temporary)
            write_export(root, evidence)
            self.assertEqual(integrated_runtime_findings(root, evidence["preflight.json"]), [])
            for settings in ("18.7\non\non\non\n100\n", "18.6\noff\non\non\n100\n",
                             "18.6\non\noff\non\n100\n", "18.6\non\non\noff\n100\n", "18.6\non\non\non\n50\n"):
                (root / "pg-settings.txt").write_text(settings)
                self.assertTrue(integrated_runtime_findings(root, evidence["preflight.json"]))
            write_export(root, evidence)
            (root / "runtime-config.txt").write_text(evidence["runtime-config.txt"].replace("core_profile=core-v1", "core_profile=off"))
            self.assertTrue(integrated_runtime_findings(root, evidence["preflight.json"]))
            write_export(root, evidence)
            (root / "runtime-config.txt").write_text(evidence["runtime-config.txt"] + " account_cap=1")
            with self.assertRaises(ValueError):
                integrated_runtime_findings(root, evidence["preflight.json"])

    def test_started_versions_dirty_build_and_upgrade_kind_are_not_just_claims(self):
        mutations = (lambda e: e["status.json"]["data"].update(version="other+g" + "c" * 12),
                     lambda e: e["bootstrap-status.json"]["data"].update(version=e["preflight.json"]["binaries"]["QA_BINARY"]["version"]),
                     lambda e: e["preflight.json"]["binaries"]["QA_BINARY"]["build_settings"].update({"vcs.modified": "true"}),
                     lambda e: e["result.json"].update(run_kind="fresh-seeded"))
        for mutation in mutations:
            with self.subTest(mutation=mutation):
                report = self.run_fixture(mutation)
                self.assertFalse(report["passed"])
                self.assertTrue(any("provenance" in finding or "run kind" in finding for finding in report["findings"]))

    def test_missing_actual_server_record_fails_closed(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = pathlib.Path(temporary)
            evidence = self.fixture()
            write_export(root, evidence)
            (root / "pg-settings.txt").unlink()
            with self.assertRaises(FileNotFoundError):
                integrated_runtime_findings(root, evidence["preflight.json"])
