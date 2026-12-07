"""Offline evidence rejection tests, not a PG protocol or capacity result."""
import hashlib
import io
import unittest
from unittest.mock import patch

from query_mode_evidence import CACHE_MODE, capture_mode, configured_mode, verify_mode


class NativeQueryModeEvidenceTest(unittest.TestCase):
    digest = "a" * 64
    line = "[SYS] test | billing_account_admission_query_mode=pgx-cache-v1"

    def proof(self, raw=None, start=0, confirmations=None):
        raw = (self.line + "\n").encode() if raw is None else raw
        return {"schema": "coreqa-native-query-mode-v1", "mode": CACHE_MODE, "pid": 21,
                "role": "gateway", "binary_sha256": self.digest,
                "process_environment_value": CACHE_MODE,
                "log_start_offset": start, "log_end_offset": len(raw),
                "startup_segment_sha256": hashlib.sha256(raw[start:]).hexdigest(),
                "startup_confirmations": [self.line] if confirmations is None else confirmations}

    def test_explicit_mode_does_not_silently_accept_typos(self):
        self.assertEqual(configured_mode({}), "simple")
        self.assertEqual(configured_mode({"QA_ACCOUNT_ADMISSION_QUERY_MODE": CACHE_MODE}), CACHE_MODE)
        for raw in ("simple", "on", "true", "pgx-cache-v1 ", "PGX-CACHE-V1"):
            with self.subTest(raw=raw), self.assertRaises(ValueError):
                configured_mode({"QA_ACCOUNT_ADMISSION_QUERY_MODE": raw})

    def test_process_environment_and_successful_startup_are_both_required(self):
        raw = (self.line + "\n").encode()
        self.assertEqual(verify_mode(self.proof(), CACHE_MODE, self.digest, raw, "gateway"), self.proof())
        mutations = ({"process_environment_value": ""}, {"startup_confirmations": []},
                     {"startup_confirmations": [self.line + " extra"]}, {"pid": True},
                     {"binary_sha256": "b" * 64}, {"role": "worker"}, {"mode": "simple"})
        for mutation in mutations:
            with self.subTest(mutation=mutation), self.assertRaises(ValueError):
                verify_mode({**self.proof(), **mutation}, CACHE_MODE, self.digest, raw, "gateway")
        with self.assertRaises(ValueError):
            verify_mode(self.proof(), CACHE_MODE, self.digest, b"unrelated startup", "gateway")
        with self.assertRaises(ValueError):
            verify_mode(self.proof(), CACHE_MODE, self.digest, None, "gateway")

    def test_simple_evidence_cannot_be_relabelled_as_plan_reuse(self):
        raw = b"ordinary startup\n"
        simple = self.proof(raw, confirmations=[])
        simple.update(mode="simple", process_environment_value="")
        verify_mode(simple, "simple", self.digest, raw, "gateway")
        with self.assertRaises(ValueError):
            verify_mode(simple, CACHE_MODE, self.digest, raw, "gateway")
        with self.assertRaises(ValueError):
            verify_mode(self.proof(), "simple", self.digest, (self.line + "\n").encode(), "gateway")

    def test_previous_boot_marker_cannot_confirm_the_new_boot(self):
        previous = (self.line + "\nold process stopped\n").encode()
        current = b"new process started before mode initialization\n"
        raw = previous + current
        for confirmations in ([], [self.line]):
            with self.subTest(confirmations=confirmations), self.assertRaises(ValueError):
                verify_mode(self.proof(raw, len(previous), confirmations), CACHE_MODE, self.digest, raw, "gateway")
        # A real marker in the new range succeeds even if the previous process
        # used another mode. Later runtime lines remain outside the witness.
        previous = b"billing_account_admission_query_mode=simple\n"
        raw = previous + (self.line + "\n").encode()
        proof = self.proof(raw, len(previous))
        verify_mode(proof, CACHE_MODE, self.digest, raw + b"later runtime logs\n", "gateway")
        verify_mode(proof, CACHE_MODE, self.digest, raw[len(previous):], "gateway", startup_log_is_fragment=True)

    def test_capture_uses_only_the_supplied_launch_offset(self):
        previous = (self.line + "\n").encode()
        environment = b"BILLING_ACCOUNT_ADMISSION_QUERY_MODE=pgx-cache-v1\0NEWAPI_PROCESS_ROLE=gateway\0"
        for current, accepted in ((b"new boot with no marker\n", False), ((self.line + "\n").encode(), True)):
            def read_bytes(path):
                return environment if str(path) == "/proc/21/environ" else previous + current
            with self.subTest(accepted=accepted), patch("query_mode_evidence.pathlib.Path.read_bytes", autospec=True, side_effect=read_bytes), \
                    patch("query_mode_evidence.pathlib.Path.open", return_value=io.BytesIO(b"actual executable")):
                if accepted:
                    proof = capture_mode(21, CACHE_MODE, "owned.log", "gateway", len(previous))
                    self.assertEqual((proof["log_start_offset"], proof["log_end_offset"]), (len(previous), len(previous + current)))
                    self.assertEqual(proof["startup_segment_sha256"], hashlib.sha256(current).hexdigest())
                else:
                    with self.assertRaises(ValueError):
                        capture_mode(21, CACHE_MODE, "owned.log", "gateway", len(previous))

    def test_foreign_pid_changed_bytes_ranges_and_omitted_markers_fail(self):
        raw = (self.line + "\n").encode()
        with self.assertRaises(ValueError):
            verify_mode(self.proof(), CACHE_MODE, self.digest, raw, "gateway", expected_pid=22)
        verify_mode(self.proof(), CACHE_MODE, self.digest, raw, "gateway", expected_pid=21)
        for mutation in ({"log_start_offset": True}, {"log_start_offset": -1},
                         {"log_end_offset": -1}, {"log_end_offset": len(raw) + 1},
                         {"startup_segment_sha256": "f" * 64}):
            with self.subTest(mutation=mutation), self.assertRaises(ValueError):
                verify_mode({**self.proof(), **mutation}, CACHE_MODE, self.digest, raw, "gateway")
        with self.assertRaises(ValueError):
            verify_mode(self.proof(), CACHE_MODE, self.digest, raw.replace(b"test", b"evil"), "gateway")
        with self.assertRaises(ValueError):
            verify_mode(self.proof(), CACHE_MODE, self.digest, raw + b"extra", "gateway", startup_log_is_fragment=True)
        two_markers = raw + raw
        proof = self.proof(two_markers, confirmations=[self.line, self.line])
        verify_mode(proof, CACHE_MODE, self.digest, two_markers, "gateway")
        proof["startup_confirmations"].pop()
        with self.assertRaises(ValueError):
            verify_mode(proof, CACHE_MODE, self.digest, two_markers, "gateway")
