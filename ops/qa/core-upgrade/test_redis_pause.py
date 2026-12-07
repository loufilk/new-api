import copy
import pathlib
import tempfile
import unittest

from load_clock import publish_load_clock, read_load_clock
from redis_pause import plan_times, validate_load_fault_evidence, validate_report


class FaultEvidenceTest(unittest.TestCase):
    def sample(self):
        clock = {"schema": "coreqa-load-clock-v1", "run": "123456abcdef", "pid": 42,
                 "counter": "perf_counter", "started_counter": 10000, "started_wall": 1700000000, "plateau_seconds": 60}
        plan = {"mode": "owned-redis-pause-v1", "at_seconds": [10], "duration": 60,
                "pause_seconds": 3, "pid": 43, "load_clock": clock}
        result = {"mode": plan["mode"], "completed": True, "completed_pauses": 1, "load_run": clock["run"]}
        events = [{"event": event, "scheduled_seconds": 10, "elapsed_seconds": elapsed, "pid": 43,
                   "counter_seconds": 10000 + elapsed, "wall_seconds": 1700000000 + elapsed}
                  for event, elapsed in [("stopped", 10.01), ("resumed", 13.01), ("recovered", 13.02)]]
        events[0]["process_state"] = "T"
        events[-1]["ping"] = "PONG"
        return plan, result, events

    def traffic(self):
        plan, result, events = self.sample()
        clock = copy.deepcopy(plan["load_clock"])
        summary = {"run": clock["run"], "plateau_seconds": 60, "load_clock": clock}
        clients, upstream = [], []
        for account in ("hot", "control"):
            for started in (8, 11, 14):
                number = len(clients)
                fixture = f"coreqa:{clock['run']}:{account}:short:{number}"
                attempt = f"chatcmpl-coreqa-{number+1:032x}"
                row = {"fixture_id": fixture, "account": account, "stream": False,
                       "outcome": "success", "terminal": True, "started_ms": started * 1000,
                       "started_counter": 10000 + started, "started_wall": 1700000000 + started,
                       "duration_ms": 50, "upstream_attempt_id": attempt}
                clients.append(row)
                upstream.append({"fixture_id": fixture, "upstream_attempt_id": attempt, "terminal": True,
                                 "start_counter": 10000 + started + .001, "start_wall": 1700000000 + started + .001,
                                 "duration_ms": 40})
        clients.append({**clients[0], "fixture_id": f"coreqa:{clock['run']}:hot:long:6", "stream": True,
                        "started_ms": 1000, "started_counter": 10001, "started_wall": 1700000001,
                        "duration_ms": 20000, "upstream_attempt_id": f"chatcmpl-coreqa-{7:032x}"})
        upstream.append({**upstream[0], "fixture_id": clients[-1]["fixture_id"],
                         "upstream_attempt_id": clients[-1]["upstream_attempt_id"],
                         "start_counter": 10001.001, "start_wall": 1700000001.001, "duration_ms": 19999})
        return [plan, result, events, clock, summary, clients, upstream]

    def test_missing_short_wrong_or_unrecovered_fault_is_not_acceptance(self):
        plan, result, events = self.sample()
        self.assertEqual(validate_report(plan, result, events), [])
        for field, value in [("event", "running"), ("elapsed_seconds", 10.3), ("scheduled_seconds", 11)]:
            damaged = copy.deepcopy(events)
            damaged[1][field] = value
            self.assertTrue(validate_report(plan, result, damaged))
        self.assertTrue(validate_report(plan, result, events[:-1]))
        events[-1]["ping"] = "ERR"
        self.assertTrue(validate_report(plan, result, events))

    def test_late_after_load_wrong_clock_or_unbounded_recovery_fails(self):
        for delta in (2, 3600):
            plan, result, events = self.sample()
            for row in events:
                for key in ("elapsed_seconds", "counter_seconds", "wall_seconds"):
                    row[key] += delta
            self.assertTrue(validate_report(plan, result, events))
        for mutation in (lambda p, r, e: p.update(duration=1800),
                         lambda p, r, e: r.update(load_run="abcdef123456"),
                         lambda p, r, e: r.update(completed_pauses=True),
                         lambda p, r, e: e[0].update(process_state="S"),
                         lambda p, r, e: e[0].pop("counter_seconds"),
                         lambda p, r, e: e[0].update(wall_seconds=1),
                         lambda p, r, e: e[-1].update(elapsed_seconds=59, counter_seconds=10059, wall_seconds=1700000059)):
            sample = self.sample()
            mutation(*sample)
            self.assertTrue(validate_report(*sample))

    def test_pause_is_joined_to_original_load_and_terminal_traffic(self):
        sample = self.traffic()
        self.assertEqual(validate_load_fault_evidence(*sample), [])
        mutations = (lambda s: s[3].update(run="abcdef123456"),
                     lambda s: s[4].pop("load_clock"),
                     lambda s: s[5][0].pop("started_counter"),
                     lambda s: s[6][0].update(start_counter=20000),
                     lambda s: s[5].pop(4),  # Control has no actual launch during the pause.
                     lambda s: s[5].pop(5),  # Control never returns after Redis recovery.
                     lambda s: s[5].pop(3),  # No control success immediately before the pause.
                     lambda s: s[5][-1].update(duration_ms=2000),
                     lambda s: s[6][-1].update(terminal=False),
                     lambda s: s[6].append(copy.deepcopy(s[6][0])))
        for mutate in mutations:
            with self.subTest(mutation=mutate):
                damaged = copy.deepcopy(sample)
                mutate(damaged)
                self.assertTrue(validate_load_fault_evidence(*damaged))

    def test_actual_clock_is_atomically_published_once_and_not_replaced(self):
        with tempfile.TemporaryDirectory() as temporary:
            path = pathlib.Path(temporary, "load-clock.json")
            first = publish_load_clock(path, "123456abcdef", 1800)
            self.assertEqual(read_load_clock(path), first)
            with self.assertRaises(FileExistsError):
                publish_load_clock(path, "abcdef123456", 1800)
            self.assertEqual(read_load_clock(path), first)
            self.assertEqual(list(path.parent.iterdir()), [path])

    def test_fault_outside_arrival_window_is_refused(self):
        self.assertEqual(plan_times("600,1200", 1800), [600, 1200])
        for raw in ("", "0", "1800", "1785", "10,10", "20,10", "-1", "3.5"):
            with self.subTest(raw=raw), self.assertRaises(ValueError):
                plan_times(raw, 1800)


if __name__ == "__main__":
    unittest.main()
