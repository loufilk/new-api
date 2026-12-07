"""Evidence-integrity cases; these are not measurements of gateway capacity."""
import asyncio
import gzip
import hashlib
import json
from pathlib import Path
import tempfile
import sys
import time
import unittest

from common import EvidenceWriter, loopback_url, read_rows, strict_json
from check import pool_evidence, postgres_evidence
from campaign import capture_stdout
from performance import evaluate, verify_transport
from workload import USAGE, read_stream, schedule_count


def transport_fixture():
    clock = {"schema": "funded-lanes-load-clock-v1", "counter": "perf_counter", "fixture_id": "abcdef123456",
        "run": "123456abcdef", "rpm": 60, "control_rpm": 60, "plateau_seconds": 40,
        "stream_seconds": 1, "long_every": 10, "planned": {"hot": 40, "control": 40}, "max_schedule_lag_ms": 500}
    clients, mocks = [], []
    for who in ("hot", "control"):
        for n in range(40):
            long = who == "hot" and n % 10 == 0
            marker = f"fundedqa:{clock['fixture_id']}:{clock['run']}:{who}:{'long' if long else 'short'}:{n}"
            attempt = "chatcmpl-fundedlane-" + f"{n + (100 if who == 'control' else 0):032x}"
            duration = 1000 if long else 20
            clients.append({"fixture_id": marker, "account": who, "attempt": 1, "stream": long,
                "scheduled_ms": n * 1000, "schedule_lag_ms": 1, "started_ms": n * 1000 + 1,
                "duration_ms": duration + 10, "first_ms": 20, "request_id": who + "_" + str(n),
                "outcome": "success", "status": 200, "terminal": True, "usage": USAGE, "upstream_attempt_id": attempt})
            mocks.append({"fixture_id": marker, "upstream_attempt_id": attempt, "terminal": True, "stream": long,
                "usage": USAGE, "headers_ms": 10, "first_ms": 10, "duration_ms": duration})
    limits = {"window_seconds": 10, "warmup_seconds": 10, "min_steady_windows": 2,
        "min_first_success_ratio": .99, "min_steady_completion_ratio": .95,
        "max_first_p95_ms": {name: 1000 for name in ("hot_short", "hot_sse", "control")},
        "max_terminal_overhead_p95_ms": {name: 1000 for name in ("hot_short", "hot_sse", "control")},
        "max_backlog_growth_per_minute": {name: 1 for name in ("hot_short", "hot_sse", "control")}}
    return clock, clients, mocks, limits


class EvidenceTests(unittest.TestCase):
    def test_duplicate_json_and_nonfinite_are_rejected(self):
        for raw in ('{"quota":1,"quota":2}', '{"time":NaN}', '{"time":Infinity}'):
            with self.subTest(raw=raw), self.assertRaises(ValueError):
                strict_json(raw)

    def test_previous_workspace_and_nonloopback_ports_are_refused(self):
        for url in ("http://127.0.0.1:55470", "http://127.0.0.1:56564", "http://localhost:57001", "https://127.0.0.1:57001", "http://example.com:57001"):
            with self.subTest(url=url), self.assertRaises(ValueError):
                loopback_url(url)
        self.assertEqual(loopback_url("http://127.0.0.1:57001"), 57001)

    def test_gzip_original_rows_and_overwrite_guard(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "raw.jsonl.gz"
            writer = EvidenceWriter(path, min_free_bytes=0)
            writer.emit({"request_id": "original_1", "quota": 14})
            writer.close()
            self.assertEqual(list(read_rows(path)), [{"request_id": "original_1", "quota": 14}])
            with self.assertRaises(ValueError):
                EvidenceWriter(path, min_free_bytes=0)

    def test_schedule_count_uses_exact_arrivals(self):
        self.assertEqual(schedule_count(3000, 1800), 90000)
        self.assertEqual(schedule_count(60, 1800), 1800)
        self.assertEqual(schedule_count(61, 1), 2)

    def test_same_actual_pool_cannot_claim_isolation(self):
        rows = []
        for name in ("gateway", "background"):
            for n in (1, 2):
                rows.append({"schema": "funded-lanes-pool-v1", "pool_name": name, "pool_identity": "same",
                    "sample_wall_ns": n, "wait_count": n, "wait_duration_ns": n * 1000000, "in_use": 2, "max_open": 8})
        with self.assertRaisesRegex(ValueError, "share"):
            pool_evidence(rows, ["gateway", "background"])
        for row in rows:
            row["pool_identity"] = row["pool_name"]
        self.assertEqual(pool_evidence(rows, ["gateway", "background"])["gateway"]["wait_count"], 1)

    def test_failed_pg_probe_cannot_claim_zero_waits(self):
        with self.assertRaisesRegex(ValueError, "observation failed"):
            postgres_evidence([{"schema": "funded-lanes-pg-sample-v1", "sample_error": "unavailable"}])


class CompressedProcessEvidence(unittest.IsolatedAsyncioTestCase):
    async def test_abrupt_exit_and_restart_retain_all_original_stdout_bytes(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "gateway.log.gz"
            complete = b""
            for index in range(2):
                payload = bytes([index, 10, 255]) * 24000
                code = "import os,signal,sys; data=bytes([%d,10,255])*24000; sys.stdout.buffer.write(data); sys.stdout.flush()" % index
                if index:
                    code += "; os.kill(os.getpid(),signal.SIGKILL)"
                child = await asyncio.create_subprocess_exec(sys.executable, "-c", code, stdout=asyncio.subprocess.PIPE)
                capture = asyncio.create_task(capture_stdout(child.stdout, path))
                self.assertEqual(await child.wait(), -9 if index else 0)
                observed = await capture
                self.assertEqual(observed["stdout_bytes"], len(payload))
                self.assertEqual(observed["stdout_sha256"], hashlib.sha256(payload).hexdigest())
                complete += payload
            self.assertEqual(gzip.open(path, "rb").read(), complete)


class ArrivalGates(unittest.TestCase):
    def test_complete_well_paced_evidence(self):
        clock, clients, mocks, limits = transport_fixture()
        self.assertTrue(evaluate(clock, clients, mocks, limits)["accepted"])

    def test_native_headers_wait_is_reported_separately_without_hiding_end_to_end_time(self):
        clock, clients, mocks, limits = transport_fixture()
        clock["headers_delay_seconds"] = 2
        for row in clients:
            row["first_ms"] += 2000
            row["duration_ms"] += 2000
        for row in mocks:
            row["headers_delay_seconds"] = 2
            for name in ("headers_ms", "first_ms", "duration_ms"):
                row[name] += 2000
        result = evaluate(clock, clients, mocks, limits)
        self.assertFalse(result["accepted"])
        self.assertEqual(result["cohorts"]["control"]["first_ms"]["p95"], 2020)
        self.assertEqual(result["cohorts"]["control"]["first_overhead_ms"]["p95"], 10)
        self.assertEqual(result["cohorts"]["control"]["native_headers_ms"]["p95"], 2010)
        self.assertTrue(any("overall_first_ms_p95" in failure for failure in result["failures"]))
        self.assertFalse(any("first_overhead_ms" in failure for failure in result["failures"]))

    def test_declared_delay_cannot_replace_actual_upstream_wait(self):
        clock, clients, mocks, _ = transport_fixture()
        clock["headers_delay_seconds"] = 2
        with self.assertRaisesRegex(ValueError, "actual upstream headers wait"):
            verify_transport(clock, clients, mocks)

    def test_eventual_success_does_not_hide_sustained_backlog(self):
        clock, clients, mocks, limits = transport_fixture()
        limits["max_terminal_overhead_p95_ms"]["hot_short"] = 100000
        for row in clients:
            if row["account"] == "hot" and not row["stream"]:
                row["duration_ms"] = 100 + row["scheduled_ms"] * 1.5
        result = evaluate(clock, clients, mocks, limits)
        self.assertEqual(result["cohorts"]["hot_short"]["success_ratio"], 1)
        self.assertFalse(result["accepted"])
        self.assertIn("hot_short:growing_steady_backlog", result["failures"])
        self.assertTrue(any("steady_completion_deficit" in item for item in result["failures"]))

    def test_missing_arrival_cannot_lower_denominator(self):
        clock, clients, mocks, _ = transport_fixture()
        with self.assertRaisesRegex(ValueError, "omits"):
            verify_transport(clock, clients[:-1], mocks[:-1])

    def test_retried_upstream_is_rejected_even_if_client_succeeded(self):
        clock, clients, mocks, _ = transport_fixture()
        replay = {**mocks[0], "upstream_attempt_id": "chatcmpl-fundedlane-" + "f" * 32}
        with self.assertRaisesRegex(ValueError, "retried"):
            verify_transport(clock, clients, [*mocks, replay])

    def test_long_sse_cannot_be_relabelled_short(self):
        clock, clients, mocks, _ = transport_fixture()
        mocks[0]["duration_ms"] = 100
        with self.assertRaisesRegex(ValueError, "shortened"):
            verify_transport(clock, clients, mocks)

    def test_unissued_arrivals_fail_schedule_gate(self):
        clock, clients, mocks, limits = transport_fixture()
        clients[1] = {key: value for key, value in clients[1].items() if key in (
            "fixture_id", "account", "attempt", "stream", "scheduled_ms", "schedule_lag_ms")}
        clients[1]["outcome"] = "generator_unsent"
        result = evaluate(clock, clients, [row for n, row in enumerate(mocks) if n != 1], limits)
        self.assertFalse(result["accepted"])
        self.assertIn("hot_short:generator_could_not_keep_arrival_schedule", result["failures"])


class Lines:
    def __init__(self, lines):
        self.lines = lines

    async def __aiter__(self):
        for line in self.lines:
            yield line


class StreamParsing(unittest.IsolatedAsyncioTestCase):
    def frames(self):
        common = {"id": "chatcmpl-fundedlane-" + "a" * 32}
        return [b"data: " + json.dumps({**common, "choices": [{"delta": {"content": "x"}, "finish_reason": None}]}).encode() + b"\n", b"\n",
            b"data: " + json.dumps({**common, "choices": [{"delta": {}, "finish_reason": "stop"}], "usage": USAGE}).encode() + b"\n", b"\n",
            b"data: [DONE]\n", b"\n"]

    async def test_terminal_usage_and_done_are_all_required(self):
        response = type("Response", (), {"content": Lines(self.frames())})()
        row = {}
        self.assertTrue(await read_stream(response, row, time.perf_counter()))
        response = type("Response", (), {"content": Lines(self.frames()[:-2])})()
        self.assertFalse(await read_stream(response, {}, time.perf_counter()))

    async def test_data_after_done_is_rejected(self):
        response = type("Response", (), {"content": Lines(self.frames() + self.frames()[:2])})()
        with self.assertRaisesRegex(ValueError, "after SSE terminal"):
            await read_stream(response, {}, time.perf_counter())

    async def test_original_attempt_cannot_switch(self):
        frames = self.frames()
        frames[2] = frames[2].replace(b"a" * 32, b"b" * 32)
        response = type("Response", (), {"content": Lines(frames)})()
        with self.assertRaisesRegex(ValueError, "attempt changed"):
            await read_stream(response, {}, time.perf_counter())


if __name__ == "__main__":
    unittest.main()
