import json
import pathlib
import tempfile
import unittest
from unittest import mock

from analytics_runtime import Analytics


class OutageLifecycleTest(unittest.TestCase):
    def test_restart_evidence_survives_missing_delivery_cohort(self):
        with tempfile.TemporaryDirectory() as temporary:
            runner = Analytics.__new__(Analytics)
            runner.root = pathlib.Path(temporary)
            process = mock.Mock(pid=41)
            process.wait.return_value = -9
            runner.processes = {"clickhouse": process}
            runner.ch_rows = mock.Mock(return_value=[{"rows": 12}])
            runner.rows = mock.Mock(return_value=[])
            restarted = {"pid": 42, "ready_counter": 913.0}
            runner.start_ch = mock.Mock(return_value=restarted)
            clock = {"started_counter": 0.0, "started_wall": 1700000000.0}
            with mock.patch("analytics_runtime.time.perf_counter", side_effect=[900.0, 911.0, 912.0]), \
                 mock.patch("analytics_runtime.time.time", return_value=1700000912.0), \
                 mock.patch("analytics_runtime.socket.create_connection", side_effect=ConnectionRefusedError):
                with self.assertRaisesRegex(ValueError, "unconfirmed delivery cohort"):
                    runner.outage(clock, 900, 10)
            saved = json.loads((runner.root / "fault.json").read_text())
            self.assertEqual(saved["exit"], -9)
            self.assertTrue(saved["connection_refused"])
            self.assertEqual(saved["restarted"], restarted)
            self.assertEqual(saved["after_restart_rows"], 12)
            self.assertNotIn("failed_ids", saved)
            self.assertFalse((runner.root / "fault-deliveries.jsonl").exists())


if __name__ == "__main__":
    unittest.main()
