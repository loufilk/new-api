import unittest
import copy

from gates import load_findings, raw_findings, schedule_counts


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
                clients.append({"fixture_id": f"coreqa:{summary['run']}:{who}:{'long' if long else 'short'}:{n}",
                                "account": who, "attempt": 1, "stream": long, "scheduled_ms": n * 60000 / rate,
                                "outcome": "success", "status": 200, "terminal": True, "request_id": f"{who}-{n}"})
        ledger = {"clients": 100, "success_checked": 100, "mismatch_count": 0, "unresolved_count": 0}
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
                     lambda c: c[0].update(scheduled_ms=float("nan")), lambda c: c[0].update(stream=False),
                     lambda c: c[0].update(outcome="gateway_reject"), lambda c: c[0].update(terminal=False),
                     lambda c: c[0].update(account="control")]
        for mutate in mutations:
            candidate = copy.deepcopy(clients)
            mutate(candidate)
            self.assertTrue(raw_findings(s, candidate, ledger))
        for key in ("clients", "success_checked"):
            bad = copy.deepcopy(ledger)
            bad[key] = 99
            self.assertTrue(raw_findings(s, clients, bad))
