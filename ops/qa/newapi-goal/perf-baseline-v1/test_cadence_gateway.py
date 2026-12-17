"""Offline framing and correlation controls. No listeners, accounts or gateway."""

import asyncio
import copy
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import AsyncMock, Mock, patch

import cadence_gateway as hop


class Framing(unittest.IsolatedAsyncioTestCase):
    async def parse(self, payload):
        async def raw():
            for byte in payload:
                yield bytes([byte])

        row = {"events": []}
        await hop.events(raw(), row)
        return [(event, value) for _, event, value in row["events"]]

    async def test_byte_splits_multiline_named_events(self):
        raw = ("\ufeff: PING\r\n\r\nid: notice\r\nevent: message\r\ndata: 广\r\ndata: 州\r\n\r\n"
               "event:error\rdata: failure\r\rdata:[DONE]\n\n").encode()
        self.assertEqual(await self.parse(raw),
                         [("message", "广\n州"), ("error", "failure"), ("", "[DONE]")])

    async def test_incomplete_and_invalid_utf8(self):
        for raw in (b"data: [DONE]\n", b"data: [DO", b"event: error\n", b"data:\xff\n\n"):
            with self.assertRaises(ValueError):
                await self.parse(raw)

    async def test_pre_pin_rejected_without_fixture_or_io(self):
        with self.assertRaises(ValueError):
            await hop.capture(b"{}", "0" * 64, None, None, None, None, None)


class Cancellation(unittest.IsolatedAsyncioTestCase):
    async def test_cancelled_capture_retains_evidence_without_returning_a_pin(self):
        for failed_write in (None, "source.json", "close.json"):
            with self.subTest(failed_write=failed_write), tempfile.TemporaryDirectory() as d:
                entered = asyncio.Event()
                raw = b"{}"
                pin = hop.qa.digest(raw)
                directory = Path(d).resolve() / "run"
                runner = Mock(setup=AsyncMock(), cleanup=AsyncMock(
                    side_effect=OSError if failed_write else None))
                site = Mock(start=AsyncMock())
                real_seal = hop.seal

                def seal(path, data):
                    if path.name == failed_write:
                        raise OSError("synthetic storage failure")
                    return real_seal(path, data)

                async def parked(plan, key, client, children):
                    client["events"].append([hop.now(), "", "partial client frame"])
                    entered.set()
                    await asyncio.Future()

                with (
                    patch.object(hop, "admit", return_value=({"offer_us": hop.now() + 10_000_000}, "")),
                    patch.object(hop.web, "Application"),
                    patch.object(hop.web, "AppRunner", return_value=runner),
                    patch.object(hop.web, "TCPSite", return_value=site),
                    patch.object(hop, "_receive", side_effect=parked),
                    patch.object(hop, "seal", side_effect=seal),
                ):
                    task = asyncio.create_task(hop.capture(raw, pin, None, None, None, None, directory))
                    await asyncio.wait_for(entered.wait(), timeout=1)
                    task.cancel()
                    with self.assertRaises(asyncio.CancelledError):
                        await task
                self.assertTrue(task.cancelled())
                site.start.assert_awaited_once()
                runner.cleanup.assert_awaited_once()
                started = (directory / "started.json").read_bytes()
                cancelled = (directory / "cancelled.json").read_bytes()
                marker = hop.qa.decode(cancelled)
                self.assertEqual((marker["plan"], marker["started"]), (pin, hop.qa.digest(started)))
                self.assertGreaterEqual(marker["at"], hop.qa.decode(started)["at"])
                self.assertEqual(hop.qa.decode((directory / "client.json").read_bytes())["events"][0][2],
                                 "partial client frame")
                close_path = directory / "close.json"
                if failed_write == "close.json":
                    self.assertFalse(close_path.exists())
                    continue
                close = hop.qa.decode(close_path.read_bytes())
                self.assertIn("record-cancelled", close["issues"])
                self.assertEqual(close["cancelled"], hop.qa.digest(cancelled))
                if failed_write == "source.json":
                    self.assertNotIn("source", close)
                    self.assertIn("seal-source", close["issues"])
                    self.assertIn("cleanup-OSError", close["issues"])
                else:
                    self.assertEqual(hop.qa.decode((directory / "source.json").read_bytes())["requests"], 0)


class Correlation(unittest.TestCase):
    def bundle(self, mode, *, rewrite=True, terminal_lag=0):
        p, start = 128_000, 1000000
        marker = "coreqa:abcdef012345:hot:long:0"
        pins = {k: "1" * 64 for k in ("postgres", "gateway", "redis", "supervisor", "python",
                                      "fixture", "admission", "seed")}
        pins.update(producer=hop.checksum(hop.CODE), receiver=hop.checksum(hop.CODE),
                    recorder=hop.checksum(hop.CODE), cadence=hop.checksum(hop.qa.__file__))
        plan = {"fixture_id": marker, "mode": mode, "offer_us": start - 5000,
                "schema": "coreqa-chat-hop-v1", "revision": "3" * 40, "pins": pins,
                "outer_ns": 123, "inner_ns": 456,
                "pids": {"postgres": 3, "redis": 4, "gateway": 5}}
        src = {"requests": 1, "marker": marker, "id": "chatcmpl-coreqa-" + "1" * 32,
               "nonce": "0123456789ab", "origin_us": start, "arrival_us": start - 1000,
               "status": 200, "events": [], "writes": []}
        end = start + 8 * p + terminal_lag
        for i, part in enumerate(["0123456789ab", "广", "州", "1", "2", "3", "4", None], 1):
            item = {"id": src["id"], "model": "gpt-4o-mini", "object": "chat.completion.chunk",
                    "choices": [{"index": 0, "delta": {"content": part} if part else {},
                                 "finish_reason": None if part else "stop"}]}
            if part is None:
                item["usage"] = {"prompt_tokens": 128, "completion_tokens": 16, "total_tokens": 144}
                if mode == "error":
                    item.update(choices=[], error={"type": "api_error"})
            src["events"].append([end if part is None else start + i * p, "", json.dumps(item)])
        if mode in ("clean", "tail"):
            src["events"].append([end + 1, "", "[DONE]"])
        src["writes"] = [[at + 1, i] for i, (at, _, _) in enumerate(src["events"], 1)
                         if not (mode == "tail" and 1 < i < 8)]
        src["write_eof_start_us"] = src["writes"][-1][0] + (
            hop.ABSENT_EOF_PAUSE if mode == "absent" else 1)
        src["write_eof_us"] = src["write_eof_start_us"] + 3
        cli = {"marker": marker, "start_us": start - 4500, "headers_us": start + 1,
               "complete": True, "status": 200, "eof_us": src["write_eof_us"] + 50,
               "request_id": "2" * 39, "events": copy.deepcopy(src["events"]),
               "remaining": 0, "response_sha": "5" * 64}
        src["body_sha"] = "4" * 64
        cli["body_sha"] = hop.qa.digest(hop.encoded(hop.body(marker)))
        for i, event in enumerate(cli["events"]):
            event[0] = (end if mode == "tail" and 1 <= i < 7 else event[0]) + 10
            if rewrite:
                event[2] = event[2].replace(src["id"], "rewritten-identity")
        if mode == "error":
            cli["events"].pop()
        if mode in ("error", "absent"):
            error = {"type": "server_error", "message": "failed (request id: " + cli["request_id"] + ")"}
            error_at = src["write_eof_start_us"] + 1 if mode == "absent" else end + 11
            cli["events"].append([error_at, "", json.dumps({"error": error})])
        return plan, src, cli

    def verify(self, plan, src, cli):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)

            def save(name, data):
                return hop.seal(root / (name + ".json"), hop.encoded(data))

            pin = save("plan", plan)
            close = {"plan": pin, "started": save("started", {"at": 1, "plan": pin}),
                     "source": save("source", src), "client": save("client", cli), "issues": []}
            return hop.check(root, pin, save("close", close))

    def test_distinct_wire_ids_and_expected_negative_controls(self):
        for mode in ("clean", "tail", "error", "absent"):
            result = self.verify(*self.bundle(mode))
            self.assertFalse(result["id_preserved"])
            self.assertEqual(result["client_id"], "rewritten-identity")
            self.assertTrue(result["expected_control"])
            self.assertEqual(result["clean_cadence"], mode == "clean")
            self.assertEqual(result["local_settlement"], "not-checked")

    def test_stable_native_wire_id_is_exact(self):
        result = self.verify(*self.bundle("clean", rewrite=False))
        self.assertTrue(result["clean_cadence"])
        self.assertTrue(result["id_preserved"])
        self.assertEqual(result["native_identity"], "exact")
        self.assertEqual(result["client_id"], result["source_id"])
        self.assertNotEqual(result["gateway_id"], result["source_id"])

    def test_terminal_limit_absolute_and_generation_relative_edges(self):
        for lag, limit in ((24_000, 96_000), (0, 80_000)):
            for late_by in (0, 1):
                with self.subTest(lag=lag, limit=limit, late_by=late_by):
                    plan, src, cli = self.bundle("clean", terminal_lag=lag)
                    tick8 = src["origin_us"] + 8 * hop.P
                    cli["events"][-1][0] = tick8 + limit + late_by
                    cli["eof_us"] = tick8 + hop.P
                    result = self.verify(plan, src, cli)
                    self.assertEqual(result["expected_control"], late_by == 0)
                    self.assertEqual(result["clean_cadence"], late_by == 0)

    def test_client_eof_limit_independent_of_terminal(self):
        plan, src, cli = self.bundle("clean")
        cli["eof_us"] = src["origin_us"] + 9 * hop.P
        self.assertTrue(self.verify(plan, src, cli)["clean_cadence"])
        cli["eof_us"] += 1
        self.assertFalse(self.verify(plan, src, cli)["clean_cadence"])

    def test_missing_done_waits_for_eof_invocation_not_return(self):
        plan, src, cli = self.bundle("absent")
        for offset in (0, 1):
            cli["events"][-1][0] = src["write_eof_start_us"] + offset
            self.assertLess(cli["events"][-1][0], src["write_eof_us"])
            result = self.verify(plan, src, cli)
            self.assertTrue(result["expected_control"])
            self.assertFalse(result["clean_cadence"])
        cli["events"][-1][0] = src["write_eof_start_us"] - 1
        with self.assertRaisesRegex(ValueError, "error-before-source-eof"):
            self.verify(plan, src, cli)

    def test_missing_done_source_cannot_close_inside_pause(self):
        plan, src, cli = self.bundle("absent")
        src["write_eof_start_us"] -= 1
        with self.assertRaisesRegex(ValueError, "source-eof-too-soon"):
            self.verify(plan, src, cli)

    def test_missing_source_done_not_repaired_by_client(self):
        plan, src, _ = self.bundle("absent")
        with self.assertRaises(ValueError):
            self.verify(plan, src, self.bundle("clean")[2])

    def test_wrong_gateway_error_id(self):
        plan, src, cli = self.bundle("error")
        cli["request_id"] = "3" * 39
        with self.assertRaises(ValueError):
            self.verify(plan, src, cli)

    def test_negative_witness_rejects_swapped_stop_or_terminal(self):
        for mode, other in (("error", "absent"), ("absent", "error")):
            plan, src, _ = self.bundle(mode)
            with self.assertRaises(ValueError):
                self.verify(plan, src, self.bundle(other)[2])

    def test_stale_marker_retries_id_swap_and_content_mismatch(self):
        for mutate in (
            lambda s, c: s.update(marker="other"),
            lambda s, c: s.update(requests=2),
            lambda s, c: s["writes"][0].__setitem__(0, s["events"][1][0]),
            lambda s, c: c.update(remaining=1),
            lambda s, c: c["events"][0].__setitem__(2, s["events"][0][2]),
            lambda s, c: s.update(nonce="0" * 12),
            lambda s, c: c["events"].pop(),
            lambda s, c: c["events"].append(c["events"][-1]),
            lambda s, c: c["events"][0].__setitem__(0, s["events"][0][0] - 1),
        ):
            plan, src, cli = self.bundle("clean")
            mutate(src, cli)
            with self.assertRaises(ValueError):
                self.verify(plan, src, cli)
