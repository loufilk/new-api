"""Causal witnesses for abrupt worker loss and original-receipt recovery."""
import signal
import unittest
from unittest.mock import Mock

from roles_rehearsal import Campaign, verify_recovery_writer


class RecoveryWriterTest(unittest.TestCase):
    def test_admin_old_worker_duplicate_and_missing_writers_cannot_claim_takeover(self):
        row = {"request_id": "original-1", "backend_pid": 44, "application_name": "coreqa-worker-replacement"}
        self.assertEqual(verify_recovery_writer([row], "original-1", "coreqa-worker-replacement"), row)
        for rows in ([], [row, row], [{**row, "application_name": "coreqa-admin"}],
                     [{**row, "application_name": "coreqa-worker"}], [{**row, "request_id": "replayed-2"}],
                     [{**row, "backend_pid": True}], [{**row, "backend_pid": 0}]):
            with self.subTest(rows=rows), self.assertRaisesRegex(ValueError, "replacement worker"):
                verify_recovery_writer(rows, "original-1", "coreqa-worker-replacement")


class WorkerCrashTest(unittest.IsolatedAsyncioTestCase):
    async def test_worker_must_be_alive_and_exit_from_sigkill(self):
        for before, after in ((None, -signal.SIGKILL), (0, 0), (None, 0), (None, -signal.SIGTERM)):
            with self.subTest(before=before, after=after):
                campaign = Campaign.__new__(Campaign)
                worker = Mock(pid=123)
                worker.poll.return_value = before
                worker.wait.return_value = after
                campaign.processes = {"worker": worker}
                campaign.record = Mock()
                if before is None and after == -signal.SIGKILL:
                    await campaign.crash_worker()
                    worker.kill.assert_called_once()
                    campaign.record.assert_called_once_with("worker_crashed", pid=123, exit_code=-signal.SIGKILL)
                else:
                    with self.assertRaises(RuntimeError):
                        await campaign.crash_worker()
                    campaign.record.assert_not_called()
                if before is not None:
                    worker.kill.assert_not_called()
