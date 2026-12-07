import copy
import unittest

from redis_pause import plan_times, validate_report


class FaultEvidenceTest(unittest.TestCase):
    def sample(self):
        plan = {"mode": "owned-redis-pause-v1", "at_seconds": [10]}
        result = {"mode": plan["mode"], "completed": True, "completed_pauses": 1}
        events = [{"event": event, "scheduled_seconds": 10, "elapsed_seconds": elapsed}
                  for event, elapsed in [("stopped", 10.01), ("resumed", 13.01), ("recovered", 13.02)]]
        events[-1]["ping"] = "PONG"
        return plan, result, events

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

    def test_fault_outside_arrival_window_is_refused(self):
        self.assertEqual(plan_times("600,1200", 1800), [600, 1200])
        for raw in ("", "0", "1800", "1785", "10,10", "20,10", "-1", "3.5"):
            with self.subTest(raw=raw), self.assertRaises(ValueError):
                plan_times(raw, 1800)


if __name__ == "__main__":
    unittest.main()
