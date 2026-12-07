import unittest
import copy

from gates import FORMAL_PROFILE, formal_profile_findings, formal_timing_findings, load_findings, raw_findings, schedule_counts
from test_reconcile import client_row


class LoadGateTest(unittest.TestCase):
    def summary(self):
        return {"planned": 100, "outcomes": {"success": 100}, "retry_count": 0,
                "interrupted": False, "arrival_seconds": 60.1, "rpm": 99, "control_rpm": 1,
                "plateau_seconds": 60, "unissued_after_stop": 0,
                "run": "123456abcdef", "long_every": 10}

    def raw_sample(self):
        summary = self.summary()
        clients = []
        for who, count in schedule_counts(summary).items():
            rate = summary["rpm"] if who == "hot" else summary["control_rpm"]
            for n in range(count):
                long = who == "hot" and n % summary["long_every"] == 0
                clients.append(client_row(n, who,
                    fixture_id=f"coreqa:{summary['run']}:{who}:{'long' if long else 'short'}:{n}",
                    stream=long, duration_ms=40, scheduled_ms=n * 60000 / rate, started_ms=n * 60000 / rate + 1))
        ledger = {"evidence_schema": 2, "clients": 100, "success_checked": 100, "paired_first_timings": 100,
                  "undispatched_rejects_checked": 0, "mismatch_count": 0, "unresolved_count": 0}
        return summary, clients, ledger

    def test_exact_success_threshold_without_dropped_starts(self):
        s = self.summary()
        s["outcomes"] = {"success": 99, "gateway_reject": 1}
        self.assertEqual(load_findings(s), [])
        s["outcomes"] = {"success": 98, "gateway_reject": 2}
        self.assertIn("fewer than 99 percent first-attempt successes", load_findings(s))

    def test_missed_start_cannot_hide_behind_99_percent(self):
        s = self.summary()
        s["outcomes"] = {"success": 99, "generator_unsent": 1}
        self.assertIn("load generator missed starts", load_findings(s))

    def test_stop_window_replay_and_invalid_counters(self):
        for change in ({"interrupted": True}, {"arrival_seconds": 59.9},
                       {"retry_count": 1}, {"unissued_after_stop": 1},
                       {"planned": 0}, {"outcomes": {"success": 101, "failure": -1}}):
            with self.subTest(change=change):
                s = self.summary()
                s.update(change)
                self.assertTrue(load_findings(s))

    def test_missing_nonfinite_or_boolean_evidence_fails_closed(self):
        for change in ({"arrival_seconds": float("nan")}, {"plateau_seconds": float("inf")},
                       {"arrival_seconds": None}, {"plateau_seconds": False}, {"retry_count": False}):
            with self.subTest(change=change):
                s = self.summary()
                s.update(change)
                self.assertTrue(load_findings(s))
        self.assertTrue(load_findings({}))
        self.assertTrue(load_findings(None))

    def test_schedule_floors_each_flow_and_rejects_shrunken_denominator(self):
        self.assertEqual(schedule_counts({"rpm": 3, "control_rpm": 3, "plateau_seconds": 30}), {"hot": 1, "control": 1})
        summary = self.summary()
        summary.update(rpm=3000, control_rpm=60, plateau_seconds=1800, arrival_seconds=1800)
        self.assertEqual(sum(schedule_counts(summary).values()), 91800)
        self.assertIn("planned count differs from independent schedules", load_findings(summary))
        for key in ("rpm", "control_rpm", "plateau_seconds"):
            for value in (float("nan"), float("inf"), True, -1):
                bad = self.summary()
                bad[key] = value
                self.assertTrue(load_findings(bad))

    def test_raw_first_attempt_schedule_and_reconciliation_must_agree(self):
        s, clients, ledger = self.raw_sample()
        self.assertEqual(raw_findings(s, clients, ledger), [])
        mutations = [lambda c: c.pop(), lambda c: c.append(copy.deepcopy(c[0])),
                     lambda c: c[0].update(attempt=2), lambda c: c[0].update(request_id=c[1]["request_id"]),
                     lambda c: c[0].pop("upstream_attempt_id"),
                     lambda c: c[0].update(upstream_attempt_id=c[1]["upstream_attempt_id"]),
                     lambda c: c[0].update(scheduled_ms=float("nan")), lambda c: c[0].update(stream=False),
                     lambda c: c[0].update(outcome="gateway_reject"), lambda c: c[0].update(terminal=False),
                     lambda c: c[0].update(account="control")]
        for mutate in mutations:
            candidate = copy.deepcopy(clients)
            mutate(candidate)
            self.assertTrue(raw_findings(s, candidate, ledger))
        for key in ("evidence_schema", "clients", "success_checked", "paired_first_timings", "undispatched_rejects_checked"):
            bad = copy.deepcopy(ledger)
            bad[key] = 99
            self.assertTrue(raw_findings(s, clients, bad))

    def test_formal_parameters_are_not_self_defined(self):
        fixed = dict(FORMAL_PROFILE, arrival_seconds=1800.2)
        self.assertEqual(formal_profile_findings(fixed), [])
        self.assertEqual(schedule_counts(fixed), {"hot": 90000, "control": 1800})
        for change in ({"rpm": 3001}, {"control_rpm": 0}, {"plateau_seconds": 120},
                       {"stream_seconds": 119}, {"long_every": 11}, {"planned": 90000},
                       {"max_inflight": 2501}, {"max_schedule_lag_ms": 501},
                       {"arrival_seconds": 1799.99}, {"arrival_seconds": 1800.51}, {"rpm": 3000.0}):
            with self.subTest(change=change):
                self.assertTrue(formal_profile_findings({**fixed, **change}))

    def test_formal_sse_lifetime_comes_from_bound_raw_records(self):
        client = client_row(stream=True, duration_ms=120050, scheduled_ms=0, started_ms=1.1, schedule_lag_ms=1.0)
        upstream = {"fixture_id": client["fixture_id"], "upstream_attempt_id": client["upstream_attempt_id"],
                    "terminal": True, "duration_ms": 120001}
        self.assertEqual(formal_timing_findings([client], [upstream]), [])
        for changed in ({"duration_ms": 119999.9}, {"terminal": False}, {"upstream_attempt_id": "wrong"}):
            self.assertTrue(formal_timing_findings([client], [{**upstream, **changed}]))
        for changed in ({"duration_ms": 119999.9}, {"started_ms": 501}, {"schedule_lag_ms": True}):
            self.assertTrue(formal_timing_findings([{**client, **changed}], [upstream]))
