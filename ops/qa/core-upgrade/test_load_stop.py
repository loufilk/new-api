import asyncio
import contextlib
import io
import json
import pathlib
import subprocess
import sys
import tempfile
import types
import unittest

from aiohttp import web

from harness import load


class LoadStopTest(unittest.IsolatedAsyncioTestCase):
    async def test_stop_drains_original_requests_and_returns_failure(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = pathlib.Path(temporary)
            stop = root / "STOP_REQUESTED"
            fixture = root / "fixture.json"
            fixture.write_text(json.dumps({"synthetic_only": True, "base_url": "http://127.0.0.1:56563",
                                           "keys": {key: {"key": "isolated-test"} for key in ("hot", "control")}}))
            started = asyncio.Event()
            release = asyncio.Event()
            completed = []

            async def response(request):
                payload = await request.json()
                marker = payload["messages"][0]["content"]
                started.set()
                stop.touch(exist_ok=True)
                await release.wait()
                completed.append(marker)
                identity = "chatcmpl-coreqa-" + f"{len(completed):032x}"
                headers = {"X-Oneapi-Request-Id": marker}
                if payload["stream"]:
                    frame = {"id": identity, "choices": [{"index": 0, "delta": {"content": "test"}, "finish_reason": None}]}
                    terminal = {"id": identity, "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}]}
                    body = "data: " + json.dumps(frame) + "\n\ndata: " + json.dumps(terminal) + "\n\ndata: [DONE]\n\n"
                    return web.Response(text=body, content_type="text/event-stream", headers=headers)
                return web.json_response({"id": identity,
                                          "choices": [{"index": 0, "message": {"content": "test"}, "finish_reason": "stop"}]},
                                         headers=headers)

            app = web.Application()
            app.router.add_post("/v1/chat/completions", response)
            runner = web.AppRunner(app)
            await runner.setup()
            await web.TCPSite(runner, "127.0.0.1", 56563).start()
            args = types.SimpleNamespace(fixture=str(fixture), output=str(root / "client.jsonl"),
                                         stop_file=str(stop), load_clock=str(root / "load-clock.json"),
                                         rpm=120, control_rpm=120, seconds=2, stream_seconds=0,
                                         long_every=10, max_inflight=10, max_schedule_lag_ms=500)
            task = None
            try:
                with contextlib.redirect_stdout(io.StringIO()):
                    task = asyncio.create_task(load(args))
                    await asyncio.wait_for(started.wait(), timeout=2)
                    self.assertFalse(task.done())
                    release.set()
                    self.assertEqual(await asyncio.wait_for(task, timeout=3), 3)
                summary = json.loads((root / "client.summary.json").read_text())
                rows = [json.loads(line) for line in (root / "client.jsonl").read_text().splitlines()]
                self.assertTrue(summary["interrupted"])
                self.assertGreater(summary["unissued_after_stop"], 0)
                self.assertEqual(summary["active_after_drain"], 0)
                self.assertCountEqual([row["fixture_id"] for row in rows], completed)
                self.assertTrue(rows)
                self.assertTrue(all(row["attempt"] == 1 and "duration_ms" in row for row in rows))
                self.assertTrue(all(row["outcome"] == "success" for row in rows))
                self.assertEqual(summary["retry_count"], 0)
            finally:
                release.set()
                if task is not None and not task.done():
                    task.cancel()
                    with contextlib.suppress(asyncio.CancelledError):
                        await task
                await runner.cleanup()

    async def test_cli_stop_keeps_summary_and_nonzero_exit(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = pathlib.Path(temporary)
            stop = root / "STOP_REQUESTED"
            stop.touch()
            fixture = root / "fixture.json"
            fixture.write_text(json.dumps({"synthetic_only": True, "base_url": "http://127.0.0.1:56563"}))
            result = await asyncio.to_thread(subprocess.run,
                [sys.executable, str(pathlib.Path(__file__).with_name("harness.py")), "load",
                 "--fixture", str(fixture), "--output", str(root / "client.jsonl"),
                 "--stop-file", str(stop), "--seconds", "60", "--rpm", "60", "--control-rpm", "60"],
                capture_output=True, text=True, timeout=5)
            self.assertEqual(result.returncode, 3, result.stderr)
            summary = json.loads((root / "client.summary.json").read_text())
            self.assertTrue(summary["interrupted"])
            self.assertEqual(summary["active_after_drain"], 0)
            self.assertEqual(summary["unissued_after_stop"], summary["planned"])
            self.assertEqual((root / "client.jsonl").read_bytes(), b"")
            self.assertEqual(json.loads(result.stdout), summary)


if __name__ == "__main__":
    unittest.main()
