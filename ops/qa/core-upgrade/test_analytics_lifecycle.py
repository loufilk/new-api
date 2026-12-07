import json
import os
import pathlib
import select
import signal
import subprocess
import sys
import tempfile
import time
import unittest
from unittest import mock

from analytics_evidence import verify_completion
from analytics_runtime import Analytics, main


class TimeoutChild:
    """A bounded shutdown timeout without sleeping for a production deadline."""
    pid = 900001

    def __init__(self, kill_error=False):
        self.returncode = None
        self.kill_error = kill_error

    def poll(self):
        return self.returncode

    def terminate(self):
        pass

    def wait(self, timeout):
        if self.returncode is None:
            raise subprocess.TimeoutExpired("controlled-timeout-child", timeout)
        return self.returncode

    def kill(self):
        if self.kill_error:
            raise PermissionError("controlled kill failure")
        self.returncode = -signal.SIGKILL


class OutageLifecycleTest(unittest.TestCase):
    def controlled_child(self, exit_code):
        # All three are real, individually waited local children. No database,
        # HTTP listener or analytical financial fixture is simulated by them.
        child = subprocess.Popen([
            sys.executable, "-u", "-c",
            "import signal,sys\n"
            "signal.signal(signal.SIGTERM, lambda *_: sys.exit(int(sys.argv[1])))\n"
            "print('ready', flush=True)\n"
            "while True: signal.pause()\n", str(exit_code)],
            stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        self.addCleanup(self.reap_child, child)
        self.assertTrue(select.select([child.stdout], [], [], 5)[0], "controlled child did not become ready")
        self.assertEqual(child.stdout.readline(), b"ready\n")
        return child

    @staticmethod
    def reap_child(child):
        if child.poll() is None:
            child.kill()
        child.wait(timeout=5)
        child.stdout.close()
        child.stderr.close()

    def runtime_fixture(self, clickhouse=None, clickhouse_exit=0):
        self.enterContext(mock.patch.dict(os.environ, {"QA_CH_OUTAGE_AT_SECONDS": "1", "QA_CH_OUTAGE_SECONDS": "1"}))
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        path = pathlib.Path(temporary.name)
        runner = Analytics.__new__(Analytics)
        runner.evidence = path / "evidence"
        runner.evidence.mkdir()
        runner.root = runner.evidence / "analytics"
        runner.root.mkdir()
        runner.source = path / "source"
        source = runner.source / "ops/qa/core-upgrade"
        source.mkdir(parents=True)
        (source / "analytics_snapshot.sql").write_text("SELECT 1;\n")
        (runner.evidence / "analytics-drain.request").touch()
        runner.logs, runner.env = [], dict(os.environ)
        runner.processes = {"projector": self.controlled_child(0), "exporter": self.controlled_child(0),
                            "clickhouse": clickhouse if clickhouse is not None else self.controlled_child(clickhouse_exit)}
        runner.context = {"processes": {key: {"pid": process.pid} for key, process in runner.processes.items()}}
        runner.fault = {"restarted": {"pid": runner.processes["clickhouse"].pid, "counter": time.perf_counter()}}
        runner.initialize = mock.Mock()
        runner.rows = mock.Mock(return_value=[{"events": 1, "local_pending": 0, "sink_pending": 0}])
        runner.ch_rows = mock.Mock(return_value=[])
        return runner

    def test_completion_follows_actual_zero_exit_of_all_three_children(self):
        runner = self.runtime_fixture()
        self.assertIsNone(runner.processes["clickhouse"].poll())
        # Only the unrelated PG export command is stubbed; stop/poll/wait are real.
        with mock.patch("analytics_runtime.subprocess.run") as export:
            runner.run()
        export.assert_called_once()
        result = json.loads((runner.root / "result.json").read_text())
        self.assertIs(result["completed"], True)
        self.assertEqual(result["exits"], {"projector": 0, "exporter": 0, "clickhouse": 0})
        self.assertEqual(result["pids"], {key: child.pid for key, child in runner.processes.items()})
        for child in runner.processes.values():
            self.assertEqual(child.poll(), 0)
        self.assertEqual(runner.cleanup(), [])
        cleanup = json.loads((runner.root / "cleanup.json").read_text())
        self.assertEqual(cleanup["errors"], [])
        self.assertEqual({key: row["returncode"] for key, row in cleanup["processes"].items()}, result["exits"])
        verify_completion(result, runner.context, runner.fault, cleanup)

    def test_nonzero_clickhouse_exit_cannot_complete_or_erase_original_failure(self):
        runner = self.runtime_fixture(clickhouse_exit=7)
        with mock.patch("analytics_runtime.subprocess.run"), self.assertRaisesRegex(ValueError, "clickhouse did not shut down cleanly"):
            runner.run()
        self.assertEqual(runner.processes["clickhouse"].returncode, 7)
        self.assertFalse((runner.root / "result.json").exists())
        failure = b'{"message":"original shutdown failure"}\n'
        (runner.root / "failure.json").write_bytes(failure)
        errors = runner.cleanup()
        self.assertEqual(errors, [{"process": "clickhouse", "error_type": "UnexpectedExit", "returncode": 7}])
        cleanup = json.loads((runner.root / "cleanup.json").read_text())
        self.assertEqual(cleanup["processes"]["clickhouse"]["returncode"], 7)
        self.assertEqual((runner.root / "failure.json").read_bytes(), failure)

    def test_shutdown_timeout_and_forced_kill_do_not_publish_completion(self):
        runner = self.runtime_fixture(clickhouse=TimeoutChild())
        with mock.patch("analytics_runtime.subprocess.run"), self.assertRaisesRegex(ValueError, "clickhouse did not drain"):
            runner.run()
        self.assertFalse((runner.root / "result.json").exists())
        self.assertEqual(runner.processes["clickhouse"].returncode, -signal.SIGKILL)
        self.assertTrue(runner.cleanup())
        cleanup = json.loads((runner.root / "cleanup.json").read_text())
        self.assertEqual(cleanup["processes"]["clickhouse"]["returncode"], -signal.SIGKILL)
        self.assertTrue(cleanup["errors"])

    def test_cleanup_preserves_unknown_exit_and_original_failure_when_kill_fails(self):
        runner = self.runtime_fixture(clickhouse=TimeoutChild(kill_error=True))
        runner.run = mock.Mock(side_effect=ValueError("original readback failure"))
        with mock.patch("analytics_runtime.Analytics", return_value=runner), \
             mock.patch("analytics_runtime.signal.signal"), \
             mock.patch.dict(os.environ, {"QA_RUN_AUTHORIZED": "yes", "QA_ANALYTICS_PROFILE": "pg-ch-v1"}), \
             mock.patch.object(sys, "argv", ["analytics_runtime.py", str(runner.evidence), "--source", str(runner.source)]):
            self.assertEqual(main(), 3)
        self.assertFalse((runner.root / "result.json").exists())
        failure = json.loads((runner.root / "failure.json").read_text())
        self.assertEqual((failure["error_type"], failure["message"]), ("ValueError", "original readback failure"))
        cleanup = json.loads((runner.root / "cleanup.json").read_text())
        self.assertIsNone(cleanup["processes"]["clickhouse"]["returncode"])
        self.assertEqual(cleanup["errors"], [{"process": "clickhouse", "error_type": "PermissionError", "message": "controlled kill failure"}])

    def test_cleanup_failure_cannot_return_success_from_main(self):
        runner = self.runtime_fixture(clickhouse=TimeoutChild(kill_error=True))
        runner.run = mock.Mock()
        with mock.patch("analytics_runtime.Analytics", return_value=runner), \
             mock.patch("analytics_runtime.signal.signal"), \
             mock.patch.dict(os.environ, {"QA_RUN_AUTHORIZED": "yes", "QA_ANALYTICS_PROFILE": "pg-ch-v1"}), \
             mock.patch.object(sys, "argv", ["analytics_runtime.py", str(runner.evidence), "--source", str(runner.source)]):
            self.assertEqual(main(), 3)
        self.assertFalse((runner.root / "result.json").exists())
        self.assertFalse((runner.root / "failure.json").exists())
        cleanup = json.loads((runner.root / "cleanup.json").read_text())
        self.assertTrue(cleanup["errors"])

    def test_log_close_failure_after_zero_exits_is_rejected_by_controller_and_evidence(self):
        runner = self.runtime_fixture()
        log = mock.Mock()
        log.close.side_effect = OSError("controlled log close failure")
        runner.logs = [log]
        with mock.patch("analytics_runtime.Analytics", return_value=runner), \
             mock.patch("analytics_runtime.subprocess.run"), \
             mock.patch("analytics_runtime.signal.signal"), \
             mock.patch.dict(os.environ, {"QA_RUN_AUTHORIZED": "yes", "QA_ANALYTICS_PROFILE": "pg-ch-v1"}), \
             mock.patch.object(sys, "argv", ["analytics_runtime.py", str(runner.evidence), "--source", str(runner.source)]):
            self.assertEqual(main(), 3)
        result = json.loads((runner.root / "result.json").read_text())
        cleanup = json.loads((runner.root / "cleanup.json").read_text())
        self.assertEqual(result["exits"], {"projector": 0, "exporter": 0, "clickhouse": 0})
        self.assertEqual(cleanup["errors"], [{"log_index": 0, "error_type": "OSError", "message": "controlled log close failure"}])
        with self.assertRaisesRegex(ValueError, "cleanup recorded errors"):
            verify_completion(result, runner.context, runner.fault, cleanup)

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
