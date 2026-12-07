"""Offline negative qualification cases, never a shortened formal load run."""
import copy
import hashlib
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
                                          ("load_clock.py", "redis_pause.py", "qualify_single.py", "roles_rehearsal.py", "admission_fixture.go", "admission_evidence.py", "admission_snapshot.sql", "account_cap_challenge.py", "ack_loss_evidence.py", "query_mode_evidence.py")}
        provenance = {"harness_revision": self.revision, "harness_sha256": dict.fromkeys(required, "d" * 64),
                      "postgres": "postgres (PostgreSQL) 18.6", "redis": "Redis server v=8.8.0",
                      "binaries": {"QA_BINARY": candidate, "QA_SEED": candidate, "QA_BOOTSTRAP": old}}
        runtime = {**FORMAL_RUNTIME, **ANALYTICS_RUNTIME, "reservation_mode": "enforce", "core_profile": "core-v1",
                   "account_cap": "1", "worker_pool_open": "10", "admin_pool_open": "10", "wallet_lock_sample_per_mille": "0",
                   "account_admission_query_mode": "simple"}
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

    def test_cached_mode_requires_each_actual_role_and_its_successful_startup(self):
        evidence = self.fixture()
        provenance = evidence["preflight.json"]
        provenance["account_admission_query_mode"] = "pgx-cache-v1"
        evidence["runtime-config.txt"] = evidence["runtime-config.txt"].replace(
            "account_admission_query_mode=simple", "account_admission_query_mode=pgx-cache-v1")
        evidence["analytics/core-processes.jsonl"] = []
        for pid, role in enumerate(("gateway", "admin", "worker"), 10):
            line = "[SYS] test | billing_account_admission_query_mode=pgx-cache-v1"
            evidence[role + ".log"] = line
            evidence[role + "-query-mode.jsonl"] = [{"schema": "coreqa-native-query-mode-v1", "mode": "pgx-cache-v1",
                "pid": pid, "role": role, "binary_sha256": provenance["binaries"]["QA_BINARY"]["sha256"],
                "process_environment_value": "pgx-cache-v1", "startup_confirmations": [line],
                "log_start_offset": 0, "log_end_offset": len(line.encode()),
                "startup_segment_sha256": hashlib.sha256(line.encode()).hexdigest()}]
            evidence["analytics/core-processes.jsonl"].append({
                "role": role, "pid": pid, "sha256": provenance["binaries"]["QA_BINARY"]["sha256"]})
        with tempfile.TemporaryDirectory() as temporary:
            root = pathlib.Path(temporary)
            (root / "analytics").mkdir()
            write_export(root, evidence)
            self.assertEqual(integrated_runtime_findings(root, provenance, "pgx-cache-v1"), [])
            self.assertTrue(integrated_runtime_findings(root, provenance, "simple"))
            for role in ("gateway", "admin", "worker"):
                write_export(root, evidence)
                (root / (role + "-query-mode.jsonl")).unlink()
                self.assertTrue(integrated_runtime_findings(root, provenance, "pgx-cache-v1"))
                write_export(root, evidence)
                (root / (role + ".log")).write_text("startup before query-mode initialization")
                self.assertTrue(integrated_runtime_findings(root, provenance, "pgx-cache-v1"))
                write_export(root, evidence)
                old = (root / (role + ".log")).read_bytes()
                current = b"restarted process before query-mode initialization\n"
                witness = copy.deepcopy(evidence[role + "-query-mode.jsonl"][0])
                witness.update(log_start_offset=len(old), log_end_offset=len(old + current),
                               startup_segment_sha256=hashlib.sha256(current).hexdigest())
                (root / (role + ".log")).write_bytes(old + current)
                (root / (role + "-query-mode.jsonl")).write_text(json.dumps(witness) + "\n")
                self.assertTrue(integrated_runtime_findings(root, provenance, "pgx-cache-v1"))
                write_export(root, evidence)
                foreign = {**evidence[role + "-query-mode.jsonl"][0], "pid": 999}
                (root / (role + "-query-mode.jsonl")).write_text(json.dumps(foreign) + "\n")
                findings = integrated_runtime_findings(root, provenance, "pgx-cache-v1")
                self.assertTrue(any("process multiset" in finding for finding in findings))

            # Each actual restart contributes exactly one witness to both
            # independent collectors; compare multiplicity, not just a set.
            restarted = copy.deepcopy(evidence)
            old = restarted["gateway.log"].encode()
            marker = line.replace("test", "restarted")
            segment = ("\n" + marker + "\n").encode()
            restarted["gateway.log"] = (old + segment).decode()
            restarted["gateway-query-mode.jsonl"].append({
                **restarted["gateway-query-mode.jsonl"][0], "pid": 99,
                "log_start_offset": len(old), "log_end_offset": len(old + segment),
                "startup_segment_sha256": hashlib.sha256(segment).hexdigest(), "startup_confirmations": [marker]})
            restarted["analytics/core-processes.jsonl"].append({
                "role": "gateway", "pid": 99, "sha256": provenance["binaries"]["QA_BINARY"]["sha256"]})
            write_export(root, restarted)
            self.assertEqual(integrated_runtime_findings(root, provenance, "pgx-cache-v1"), [])
            restarted["gateway-query-mode.jsonl"].append(copy.deepcopy(restarted["gateway-query-mode.jsonl"][-1]))
            write_export(root, restarted)
            self.assertTrue(any("process multiset" in finding for finding in
                                integrated_runtime_findings(root, provenance, "pgx-cache-v1")))
