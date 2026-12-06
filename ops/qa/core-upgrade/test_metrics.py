"""Synthetic evidence-only cases. No service, load or database is started."""
import copy
import unittest

from metrics import distribution, latency_evidence
import test_gates
from test_reconcile import export_fixture


class RawMetricsTest(unittest.TestCase):
    def fixture(self):
        summary, clients, _ = test_gates.LoadGateTest().raw_sample()
        return summary, clients, export_fixture(clients)["upstream.jsonl"]

    def test_nearest_rank_and_empty_samples(self):
        self.assertEqual(distribution(range(1, 101)), {"samples": 100, "p50": 50, "p95": 95, "p99": 99})
        self.assertEqual(distribution([]), {"samples": 0, "p50": None, "p95": None, "p99": None})

    def test_raw_cohorts_and_in_window_completed_throughput(self):
        summary, clients, upstream = self.fixture()
        result = latency_evidence(summary, clients, upstream)
        self.assertEqual(result["percentile_method"], "nearest-rank")
        groups = result["cohorts"]
        self.assertEqual({name: groups[name]["first_ms"]["samples"] for name in groups},
                         {"all": 100, "control": 1, "hot_short": 89, "hot_sse": 10})
        self.assertEqual(groups["all"]["first_ms"]["p99"], 30)
        self.assertEqual(groups["all"]["terminal_ms"]["p99"], 40)
        self.assertEqual(groups["all"]["non_upstream_first_ms"]["p99"], 10)
        self.assertEqual(groups["all"]["completion_rpm_during_arrivals"], 100)
        self.assertEqual(groups["all"]["completed_after_arrivals"], 0)

    def test_residual_pairs_same_attempt_not_subtracted_percentiles(self):
        summary, clients, upstream = self.fixture()
        clients[0].update(first_ms=1000, duration_ms=1001)
        upstream[0].update(first_ms=100, duration_ms=101)
        clients[1].update(first_ms=100, duration_ms=1001)
        upstream[1].update(first_ms=1000, duration_ms=1001)
        actual = latency_evidence(summary, clients, upstream)["cohorts"]["all"]
        self.assertEqual(actual["non_upstream_first_ms"]["p99"], 10)
        self.assertEqual(actual["negative_non_upstream_samples"], 1)
        # Diagnostic disclosure keeps the negative pair; the independent
        # existing ledger gate still rejects negative timing evidence.
        self.assertEqual(actual["first_ms"]["p99"], 100)

    def test_failure_and_missing_keep_full_scheduled_denominator(self):
        summary, clients, upstream = self.fixture()
        clients[-1].update(outcome="gateway_reject", status=429, terminal=False)
        clients.pop(1)
        group = latency_evidence(summary, clients, upstream)["cohorts"]
        self.assertEqual(group["all"]["scheduled"], 100)
        self.assertEqual(group["all"]["first_success"], 98)
        self.assertEqual(group["all"]["not_success_or_missing"], 2)
        self.assertEqual(group["control"]["first_ms"]["samples"], 0)
        self.assertIsNone(group["control"]["first_ms"]["p95"])
        self.assertEqual(group["control"]["completion_rpm_during_arrivals"], 0)
        # Extra upstream/charge witnesses remain the reconciler's blocking
        # responsibility; this descriptive metric cannot bless the run.

    def test_late_sse_terminal_is_counted_but_not_in_window_throughput(self):
        summary, clients, upstream = self.fixture()
        clients[0]["duration_ms"] = 120000
        groups = latency_evidence(summary, clients, upstream)["cohorts"]
        self.assertEqual(groups["all"]["first_success"], 100)
        self.assertEqual(groups["all"]["completed_after_arrivals"], 1)
        self.assertEqual(groups["all"]["completion_rpm_during_arrivals"], 99)
        self.assertEqual(groups["hot_sse"]["completed_after_arrivals"], 1)
        self.assertEqual(groups["hot_short"]["completed_after_arrivals"], 0)

    def test_missing_duplicate_or_mismatched_wire_pair_rejected(self):
        for mutate in (
            lambda u: u.pop(0),
            lambda u: u.append(copy.deepcopy(u[0])),
            lambda u: u[0].update(fixture_id="coreqa:abcdef123456:hot:long:0"),
            lambda u: u[0].update(upstream_attempt_id="not-a-native-id"),
            lambda u: u[0].update(terminal=False),
        ):
            with self.subTest(mutate=mutate):
                summary, clients, upstream = self.fixture()
                mutate(upstream)
                with self.assertRaises(ValueError):
                    latency_evidence(summary, clients, upstream)

    def test_missing_nonfinite_boolean_negative_timings_rejected(self):
        for who, key in (("client", "first_ms"), ("client", "duration_ms"),
                         ("client", "started_ms"), ("mock", "first_ms"), ("mock", "duration_ms")):
            for value in (None, True, -1, float("nan"), float("inf"), "30"):
                with self.subTest(who=who, key=key, value=value):
                    summary, clients, upstream = self.fixture()
                    (clients if who == "client" else upstream)[0][key] = value
                    with self.assertRaises(ValueError):
                        latency_evidence(summary, clients, upstream)

    def test_terminal_before_first_content_rejected(self):
        for who, too_short in (("client", 29), ("mock", 19)):
            with self.subTest(who=who):
                summary, clients, upstream = self.fixture()
                (clients if who == "client" else upstream)[0]["duration_ms"] = too_short
                with self.assertRaises(ValueError):
                    latency_evidence(summary, clients, upstream)


if __name__ == "__main__":
    unittest.main()
