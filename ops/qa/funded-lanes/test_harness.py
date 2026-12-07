"""Evidence-integrity cases; these are not measurements of gateway capacity."""
import asyncio
import gzip
import hashlib
import json
from pathlib import Path
import tempfile
import threading
import sys
import time
import unittest
from unittest import mock

from analytics import fixture_namespace
from common import (EvidenceWriter, argv_fingerprint, loopback_url, process_identity, read_json,
                    read_rows, sha256, strict_json, verify_process, write_json)
from check import formal_profile_evidence, graceful_evidence, pool_evidence, postgres_evidence
from campaign import Campaign, capture_stdout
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
    def test_owned_namespace_meets_actual_exporter_identifier_contract(self):
        namespace = fixture_namespace("abcdef123456")
        self.assertEqual(namespace, "fundedqa_abcdef123456")
        self.assertRegex(namespace, r"^[a-z][a-z0-9_]{0,47}$")
        for invalid in ("abcdef12345", "ABCDEF123456", "abcdef-12345", "' OR 1=1;--", 123456789012):
            with self.subTest(invalid=invalid), self.assertRaises(ValueError):
                fixture_namespace(invalid)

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
    async def test_empty_startup_sample_keeps_original_and_qualifies_ready_and_presignal_command(self):
        def initial_empty(pid):
            return {**process_identity(pid), "cmdline_sha256": hashlib.sha256(b"").hexdigest(), "cmdline_bytes": 0}

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            campaign = Campaign({"schema": "funded-lanes-campaign-v1", "root": str(root)}, root / "unused.json")
            campaign.infra = {"pg_lib_dir": ""}
            spec = {"argv": [sys.executable, "-c", "import signal; signal.pause()"],
                    "compress_log": True, "stop_timeout_seconds": 2}
            try:
                with mock.patch("campaign.process_identity", side_effect=initial_empty):
                    record = await campaign.start_service("gateway", spec)
                self.assertEqual(record["cmdline_sha256"], hashlib.sha256(b"").hexdigest())
                self.assertEqual(record["cmdline_bytes"], 0)
                self.assertEqual(record["spawn_argv_sha256"], argv_fingerprint(spec["argv"]))
                self.assertEqual(record["ready_identity"]["cmdline_sha256"], record["spawn_argv_sha256"])
                self.assertGreater(record["ready_identity"]["cmdline_bytes"], 0)
                stopped, _ = await campaign.stop_service("gateway", kill=True)
                self.assertEqual(stopped["exit_code"], -9)
                self.assertEqual(stopped["pre_signal_identity"]["cmdline_sha256"], record["spawn_argv_sha256"])
                self.assertLessEqual(stopped["pre_signal_identity"]["observed_counter"], stopped["stop_requested_counter"])
                saved = read_json(root / "processes.json")[0]
                self.assertEqual(saved["cmdline_bytes"], 0)
                self.assertEqual(saved["ready_identity"], record["ready_identity"])
                self.assertEqual(saved["pre_signal_identity"], stopped["pre_signal_identity"])
            finally:
                if "gateway" in campaign.processes:
                    await campaign.stop_service("gateway")
            self.assertFalse(campaign.log_tasks)

    async def test_ready_command_mismatch_refuses_qualification_and_preserves_child_cleanup(self):
        def wrong_command(record):
            return {**verify_process(record), "cmdline_sha256": argv_fingerprint(["/different/command"])}

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            campaign = Campaign({"schema": "funded-lanes-campaign-v1", "root": str(root)}, root / "unused.json")
            campaign.infra = {"pg_lib_dir": ""}
            spec = {"argv": [sys.executable, "-c", "import signal; signal.pause()"],
                    "compress_log": True, "stop_timeout_seconds": 2}
            try:
                with mock.patch("campaign.verify_process", side_effect=wrong_command):
                    with self.assertRaisesRegex(ValueError, "original spawn arguments"):
                        await campaign.start_service("gateway", spec)
                self.assertIn("gateway", campaign.processes)
                self.assertNotIn("ready_identity", campaign.processes["gateway"][1])
            finally:
                if "gateway" in campaign.processes:
                    stopped, _ = await campaign.stop_service("gateway")
                    self.assertEqual(stopped["exit_code"], -15)
            self.assertFalse(campaign.log_tasks)

    async def test_slow_owned_executable_hash_does_not_pause_arrival_scheduler(self):
        entered, finished = threading.Event(), threading.Event()
        ticks = 0

        def slow_hash(path):
            entered.set()
            try:
                time.sleep(.2)
                return sha256(path)
            finally:
                finished.set()

        async def arrivals():
            nonlocal ticks
            while not finished.is_set():
                if entered.is_set():
                    ticks += 1
                await asyncio.sleep(.01)

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            campaign = Campaign({"schema": "funded-lanes-campaign-v1", "root": str(root)}, root / "unused.json")
            campaign.infra = {"pg_lib_dir": ""}
            campaign.source = {"binary_sha256": sha256(sys.executable)}
            spec = {"argv": [sys.executable, "-c", "import time; print('owned',flush=True); time.sleep(30)"],
                    "candidate": True, "compress_log": True, "stop_timeout_seconds": 2}
            heartbeat = asyncio.create_task(arrivals())
            try:
                with mock.patch("campaign.sha256", side_effect=slow_hash):
                    record = await campaign.start_service("gateway", spec)
                await heartbeat
                self.assertGreaterEqual(ticks, 10)
                self.assertEqual(record["binary_sha256"], campaign.source["binary_sha256"])
                self.assertEqual(record["start_ticks"], process_identity(record["pid"])["start_ticks"])
            finally:
                finished.set()
                await heartbeat
                if "gateway" in campaign.processes:
                    await campaign.stop_service("gateway")
            self.assertFalse(campaign.processes)
            self.assertFalse(campaign.log_tasks)

    async def test_cancelled_startup_hash_keeps_original_child_and_log_for_cleanup(self):
        entered, release = threading.Event(), threading.Event()

        def paused_hash(path):
            value = sha256(path)
            entered.set()
            release.wait(2)
            return value

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            campaign = Campaign({"schema": "funded-lanes-campaign-v1", "root": str(root)}, root / "unused.json")
            campaign.infra = {"pg_lib_dir": ""}
            spec = {"argv": [sys.executable, "-c", "import time; print('owned',flush=True); time.sleep(30)"],
                    "compress_log": True, "stop_timeout_seconds": 2}
            with mock.patch("campaign.sha256", side_effect=paused_hash):
                startup = asyncio.create_task(campaign.start_service("gateway", spec))
                try:
                    self.assertTrue(await asyncio.to_thread(entered.wait, 1))
                    child, identity, _ = campaign.processes["gateway"]
                    self.assertIn(child.pid, campaign.log_tasks)
                    self.assertEqual(identity["start_ticks"], process_identity(child.pid)["start_ticks"])
                    startup.cancel()
                    with self.assertRaises(asyncio.CancelledError):
                        await startup
                    self.assertIn("gateway", campaign.processes)
                    stopped, _ = await campaign.stop_service("gateway")
                    self.assertEqual(stopped["pid"], child.pid)
                    self.assertEqual(stopped["exit_code"], -15)
                finally:
                    release.set()
                    if not startup.done():
                        startup.cancel()
                        await asyncio.gather(startup, return_exceptions=True)
                    if "gateway" in campaign.processes:
                        await campaign.stop_service("gateway")
            self.assertFalse(campaign.processes)
            self.assertFalse(campaign.log_tasks)

    async def test_cancelled_stop_keeps_owned_child_available_for_cleanup(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            campaign = Campaign({"schema": "funded-lanes-campaign-v1", "root": str(root)}, root / "unused.json")
            child = await asyncio.create_subprocess_exec(sys.executable, "-c",
                "import signal,time; signal.signal(signal.SIGTERM,lambda *args:None); print('ready',flush=True); time.sleep(.3)",
                stdout=asyncio.subprocess.PIPE)
            await child.stdout.readline()
            record = {**process_identity(child.pid), "name": "gateway"}
            campaign.history.append(record)
            campaign.processes["gateway"] = (child, record, {"stop_timeout_seconds": 2})
            stopping = asyncio.create_task(campaign.stop_service("gateway"))
            await asyncio.sleep(.01)
            stopping.cancel()
            with self.assertRaises(asyncio.CancelledError):
                await stopping
            self.assertIn("gateway", campaign.processes)
            final, _ = await campaign.stop_service("gateway")
            self.assertEqual(final["exit_code"], 0)
            self.assertNotIn("gateway", campaign.processes)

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


class GracefulEvidenceTests(unittest.TestCase):
    def fixture(self, root):
        clock = {"started_counter": 100, "plateau_seconds": 6, "stream_seconds": 120,
                 "fixture_id": "abcdef123456", "mock_at_start": {"pid": 123}}
        plan = {"service": "gateway", "after_arrivals_seconds": 1, "deadline_seconds": 180}
        stopped = {"name": "gateway", "pid": 234, "startticks": "345", "binary_sha256": "a" * 64,
                   "stop_signal": "SIGTERM", "stop_requested_counter": 107.01,
                   "stopped_counter": 224.2, "exit_code": 0}
        receipt = {"schema": "funded-lanes-graceful-v1", "load_clock": clock, "plan": plan,
                   "observed_counter": 107, "stopped": stopped,
                   "mock_before_signal": {"pid": 123, "fixture_id": "abcdef123456", "content_streams": 1}}
        clients = [{"fixture_id": "hotmarker", "request_id": "hot1", "upstream_attempt_id": "attempt1",
                    "outcome": "success", "status": 200, "usage": USAGE,
                    "terminal": True, "attempt": 1, "started_counter": 101, "duration_ms": 123001}]
        mocks = [{"fixture_id": "hotmarker", "upstream_attempt_id": "attempt1", "terminal": True,
                  "stream": True, "usage": USAGE, "start_counter": 102, "first_ms": 2000, "duration_ms": 122000}]
        data = {"owners": [{"request_id": "hot1", "source": "lane_paid_v1", "state": "lane_settled_v1",
                            "next_retry_at": 0, "settlement_log_retry_at": 0}]}
        write_json(root / "campaign.private.json", {"graceful": plan})
        write_json(root / "provenance.json", {"binary_sha256": "a" * 64})
        write_json(root / "processes.json", [stopped])
        write_json(root / "graceful.json", receipt)
        return clock, clients, mocks, data, receipt

    def test_exact_original_stream_crosses_sigterm_and_finishes_within_deadline(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            clock, clients, mocks, data, _ = self.fixture(root)
            result = graceful_evidence(root, clock, clients, mocks, data)
            self.assertEqual(result["inflight_original_ids"], ["hot1"])
            self.assertAlmostEqual(result["shutdown_seconds"], 117.19)

    def test_shortened_stream_and_unresolved_original_owner_fail_shutdown_gate(self):
        for mutation in ("shortened", "unresolved", "early_exit", "sigkill", "no_inflight"):
            with self.subTest(mutation=mutation), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                clock, clients, mocks, data, receipt = self.fixture(root)
                if mutation == "shortened":
                    mocks[0]["duration_ms"] = 100000
                elif mutation == "unresolved":
                    data["owners"][0]["state"] = "lane_dispatched_v1"
                elif mutation == "early_exit":
                    receipt["stopped"]["stopped_counter"] = 108
                elif mutation == "sigkill":
                    receipt["stopped"]["stop_signal"] = "SIGKILL"
                    receipt["stopped"]["exit_code"] = -9
                else:
                    mocks[0]["start_counter"] = 108
                write_json(root / "graceful.json", receipt)
                write_json(root / "processes.json", [receipt["stopped"]])
                with self.assertRaises(ValueError):
                    graceful_evidence(root, clock, clients, mocks, data)


class FormalProfileTests(unittest.TestCase):
    def fixture(self):
        clock = {"rpm": 3000, "control_rpm": 60, "plateau_seconds": 1800,
                 "stream_seconds": 120, "long_every": 10, "headers_delay_seconds": 2}
        commands, grants = [], []
        for number in range(64):
            identity = {"lane_id": "lane" + str(number), "user_id": 1, "token_id": 11,
                        "token_fingerprint": "a" * 64, "token_revision": 1,
                        "user_auth_version": 1, "user_revision": 1}
            commands.append({"grant": {**identity, "epoch": 1, "generation": 1}})
            grants.append({**identity, "funding_epoch": 1, "holder_generation": 1})
        return clock, {"grant_count": 64}, commands, grants

    def test_actual_headers_and_all_original_grant_identities_are_bound(self):
        values = self.fixture()
        self.assertEqual(formal_profile_evidence("steady", *values)["grants"], 64)

    def test_faster_upstream_fewer_grants_or_changed_identity_cannot_qualify(self):
        for mutation in ("headers", "fewer_grants", "foreign_identity"):
            with self.subTest(mutation=mutation):
                clock, bootstrap, commands, grants = self.fixture()
                if mutation == "headers":
                    clock["headers_delay_seconds"] = 0
                elif mutation == "fewer_grants":
                    bootstrap["grant_count"] = 63
                    commands.pop()
                    grants.pop()
                else:
                    grants[0]["token_id"] = 22
                with self.assertRaises(ValueError):
                    formal_profile_evidence("steady", clock, bootstrap, commands, grants)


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
