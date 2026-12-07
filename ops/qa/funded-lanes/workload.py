#!/usr/bin/env python3
"""Owned Chat/SSE upstream and bounded open-loop arrivals, with no HTTP retries."""
import argparse
import asyncio
from collections import Counter
import hashlib
import json
import os
from pathlib import Path
import signal
import time
import uuid

from aiohttp import ClientSession, ClientTimeout, TCPConnector, web

from common import (ATTEMPT, MARKER, REQUEST, EvidenceWriter, distribution,
                    fixture_contract, loopback_url, process_identity, require,
                    strict_json, write_json)

USAGE = {"prompt_tokens": 128, "completion_tokens": 16, "total_tokens": 144}


def observe_frame(row, frame, start, field):
    require(isinstance(frame, dict) and frame.get("error") is None, "invalid Chat frame")
    attempt = frame.get("id")
    require(isinstance(attempt, str) and ATTEMPT.fullmatch(attempt), "original upstream attempt absent")
    require(row.setdefault("upstream_attempt_id", attempt) == attempt, "upstream attempt changed")
    choices = frame.get("choices")
    require(isinstance(choices, list), "invalid Chat choices")
    finished = False
    for choice in choices:
        require(isinstance(choice, dict), "invalid Chat choice")
        message = choice.get(field)
        content = message.get("content") if isinstance(message, dict) else None
        if isinstance(content, str) and content and row.get("first_ms") is None:
            row["first_ms"] = (time.perf_counter() - start) * 1000
        finished |= choice.get("finish_reason") == "stop"
    if frame.get("usage") is not None:
        require(frame["usage"] == USAGE, "synthetic Chat usage changed")
        row["usage"] = frame["usage"]
    return finished


async def read_body(response):
    body = bytearray()
    async for chunk in response.content.iter_chunked(4096):
        require(len(body) + len(chunk) <= 65536, "oversized synthetic response")
        body.extend(chunk)
    return body


async def read_stream(response, row, start):
    data, size, finished, done, explicit_error = [], 0, False, False, False
    async for wire in response.content:
        line = wire.rstrip(b"\r\n")
        if not line:
            require(not explicit_error, "explicit SSE error event")
            if data:
                payload = b"\n".join(data)
                require(not done, "data after SSE terminal")
                if payload == b"[DONE]":
                    done = True
                else:
                    finished |= observe_frame(row, strict_json(payload), start, "delta")
            data, size, explicit_error = [], 0, False
        elif line.startswith(b"data:"):
            part = line[5:].removeprefix(b" ")
            size += len(part) + 1
            require(size <= 65536, "oversized SSE event")
            data.append(part)
        elif line.startswith(b"event:"):
            explicit_error |= line[6:].strip() == b"error"
    return (done and finished and not data and not explicit_error and
            row.get("first_ms") is not None and row.get("usage") == USAGE)


async def mock(args):
    require(len(args.fixture_id) == 12 and all(x in "0123456789abcdef" for x in args.fixture_id),
            "mock requires the fixture's random ID")
    loopback_url(f"http://127.0.0.1:{args.port}")
    output = EvidenceWriter(args.output, args.min_free_mib * 1024 ** 2)
    active, peak, received = 0, 0, 0
    content_streams = set()
    stop = asyncio.Event()
    loop = asyncio.get_running_loop()
    for signum in (signal.SIGTERM, signal.SIGINT):
        loop.add_signal_handler(signum, stop.set)

    async def call(request):
        nonlocal active, peak, received
        raw_body = await request.read()
        data = strict_json(raw_body)
        require(isinstance(data, dict), "synthetic Chat body must be an object")
        messages = data.get("messages")
        require(isinstance(messages, list) and len(messages) == 1, "synthetic messages required")
        marker = messages[0].get("content", "")
        match = MARKER.fullmatch(marker)
        if not match or match[1] != args.fixture_id:
            raise web.HTTPForbidden(text="unknown disposable fixture")
        streaming = match[4] == "long"
        if data.get("stream", False) is not streaming or data.get("model") != args.model:
            raise web.HTTPBadRequest(text="fixture transport or model mismatch")
        received += 1
        active += 1
        peak = max(peak, active)
        started = time.perf_counter()
        attempt = "chatcmpl-fundedlane-" + uuid.uuid4().hex
        row = {"fixture_id": marker, "upstream_attempt_id": attempt, "start_counter": started,
               "start_wall": time.time(), "active": active, "peak": peak, "usage": USAGE,
               "model": args.model, "stream": streaming, "requested_max_tokens": data.get("max_tokens"),
               "request_body_sha256": hashlib.sha256(raw_body).hexdigest(),
               "request_body_bytes": len(raw_body),
               "headers_delay_seconds": args.headers_delay_seconds}
        try:
            await asyncio.sleep(args.headers_delay_seconds + args.delay_ms / 1000)
            if not streaming:
                response = web.json_response({"id": attempt, "object": "chat.completion", "created": 1,
                    "model": args.model, "choices": [{"index": 0, "message": {"role": "assistant",
                    "content": "synthetic completion"}, "finish_reason": "stop"}], "usage": USAGE},
                    headers={"X-Oneapi-Request-Id": attempt})
                await response.prepare(request)
                row["headers_ms"] = (time.perf_counter() - started) * 1000
                await response.write_eof()
                row.update(first_ms=(time.perf_counter() - started) * 1000, terminal=True)
                return response
            response = web.StreamResponse(headers={"Content-Type": "text/event-stream",
                "Cache-Control": "no-cache", "X-Oneapi-Request-Id": attempt})
            await response.prepare(request)
            row["headers_ms"] = (time.perf_counter() - started) * 1000
            common = {"id": attempt, "object": "chat.completion.chunk", "created": 1, "model": args.model}

            async def chunk(delta, finish=None):
                frame = {**common, "choices": [{"index": 0, "delta": delta, "finish_reason": finish}]}
                await response.write(("data: " + json.dumps(frame, separators=(",", ":")) + "\n\n").encode())

            await chunk({"content": "synthetic "})
            row["first_ms"] = (time.perf_counter() - started) * 1000
            content_streams.add(attempt)
            deadline = time.perf_counter() + args.stream_seconds
            while time.perf_counter() < deadline:
                await asyncio.sleep(min(1, max(0, deadline - time.perf_counter())))
                await chunk({"content": "."})
            await chunk({}, "stop")
            usage_frame = {**common, "choices": [], "usage": USAGE}
            await response.write(("data: " + json.dumps(usage_frame, separators=(",", ":")) + "\n\n").encode())
            await response.write(b"data: [DONE]\n\n")
            await response.write_eof()
            row["terminal"] = True
            return response
        except (ConnectionResetError, asyncio.CancelledError):
            row.update(terminal=False, error="disconnected")
            raise
        finally:
            active -= 1
            content_streams.discard(attempt)
            row["duration_ms"] = (time.perf_counter() - started) * 1000
            output.emit(row)

    async def state(request):
        return web.json_response({"schema": "funded-lanes-mock-v1", "fixture_id": args.fixture_id,
            "pid": os.getpid(), "active": active, "peak": peak, "received": received,
            "content_streams": len(content_streams),
            "stream_seconds": args.stream_seconds, "delay_ms": args.delay_ms,
            "headers_delay_seconds": args.headers_delay_seconds, "model": args.model})

    app = web.Application(client_max_size=65536)
    app.router.add_post("/v1/chat/completions", call)
    app.router.add_get("/state", state)
    runner = web.AppRunner(app, access_log=None, shutdown_timeout=args.stream_seconds + 30)
    try:
        await runner.setup()
        await web.TCPSite(runner, "127.0.0.1", args.port).start()
        await stop.wait()
    finally:
        await runner.cleanup()
        output.close()


def schedule_count(rpm, seconds):
    # ceil(rpm * seconds / 60), using exact integers, with arrivals at t=0.
    return (rpm * seconds + 59) // 60


async def load(args):
    fixture = fixture_contract(args.fixture)
    counts = {"hot": schedule_count(args.rpm, args.seconds),
              "control": schedule_count(args.control_rpm, args.seconds)}
    require(sum(counts.values()) <= 600_000, "split campaigns into bounded evidence runs")
    output_path = Path(args.output)
    output = EvidenceWriter(output_path, args.min_free_mib * 1024 ** 2)
    clock_path = output_path.parent / "load-clock.json"
    require(not clock_path.exists(), "each arrival run requires its own evidence directory")
    run = uuid.uuid4().hex[:12]
    active, peak = 0, 0
    tasks, first, outcome = set(), [], Counter()
    finished_rows, interrupted = 0, False
    stop_file = Path(args.stop_file) if args.stop_file else None
    timeout = ClientTimeout(total=args.headers_delay_seconds + args.stream_seconds + args.drain_timeout_seconds)
    async with ClientSession(timeout=timeout, connector=TCPConnector(limit=0, limit_per_host=0),
                             trust_env=False) as client:
        async with client.get(fixture["mock_url"] + "/state", allow_redirects=False) as response:
            require(response.status == 200, "owned mock not ready")
            mock_state = strict_json(await read_body(response))
        require(mock_state.get("schema") == "funded-lanes-mock-v1" and
                mock_state.get("fixture_id") == fixture["fixture_id"] and
                mock_state.get("stream_seconds") == args.stream_seconds and
                mock_state.get("headers_delay_seconds") == args.headers_delay_seconds and
                mock_state.get("model") == fixture.get("model", "gpt-4o-mini"),
                "actual upstream differs from declared fixture")
        started = time.perf_counter() + .25
        clock = {"schema": "funded-lanes-load-clock-v1", "fixture_id": fixture["fixture_id"],
                 "run": run, "pid": os.getpid(), "counter": "perf_counter", "started_counter": started,
                 "started_wall": time.time() + .25, "plateau_seconds": args.seconds,
                 "rpm": args.rpm, "control_rpm": args.control_rpm, "stream_seconds": args.stream_seconds,
                 "headers_delay_seconds": args.headers_delay_seconds,
                 "long_every": args.long_every, "max_inflight": args.max_inflight,
                 "max_schedule_lag_ms": args.max_schedule_lag_ms, "planned": counts,
                 "mock_at_start": {**mock_state, "process": process_identity(mock_state["pid"])}}
        write_json(clock_path, clock)

        async def request(number, who, due):
            nonlocal active, peak, finished_rows
            now = time.perf_counter()
            long = who == "hot" and number % args.long_every == 0
            marker = f"fundedqa:{fixture['fixture_id']}:{run}:{who}:{'long' if long else 'short'}:{number}"
            row = {"fixture_id": marker, "account": who, "attempt": 1, "stream": long,
                   "scheduled_ms": (due - started) * 1000, "schedule_lag_ms": (now - due) * 1000}
            if (stop_file and stop_file.exists()) or row["schedule_lag_ms"] > args.max_schedule_lag_ms or active >= args.max_inflight:
                row.update(outcome="generator_unsent", active=active)
                output.emit(row)
                outcome[row["outcome"]] += 1
                finished_rows += 1
                return
            active += 1
            peak = max(peak, active)
            row.update(started_ms=(now - started) * 1000, started_counter=now, started_wall=time.time())
            payload = {"model": fixture.get("model", "gpt-4o-mini"), "messages": [{"role": "user", "content": marker}],
                       "max_tokens": fixture["keys"][who].get("max_tokens", 16), "stream": long}
            row["requested_max_tokens"] = payload["max_tokens"]
            if long:
                payload["stream_options"] = {"include_usage": True}
            try:
                async with client.post(fixture["base_url"] + "/v1/chat/completions", json=payload,
                    headers={"Authorization": "Bearer " + fixture["keys"][who]["key"]}, allow_redirects=False) as response:
                    ids = response.headers.getall("X-Oneapi-Request-Id", [])
                    row.update(status=response.status, request_id=ids[0] if len(ids) == 1 else None,
                               headers_ms=(time.perf_counter() - now) * 1000)
                    if response.status != 200:
                        row.update(outcome="gateway_reject", terminal=False)
                        try:
                            error = strict_json(await read_body(response)).get("error", {})
                            row["error_code"] = str(error.get("code", "unknown"))[:100]
                            row["error_type"] = str(error.get("type", "unknown"))[:100]
                        except (ValueError, AttributeError):
                            row["error_code"] = "unparsed"
                    else:
                        if long:
                            terminal = await read_stream(response, row, now)
                        else:
                            terminal = observe_frame(row, strict_json(await read_body(response)), now, "message")
                            terminal &= row.get("first_ms") is not None and row.get("usage") == USAGE
                        row["terminal"] = bool(terminal)
                        require(isinstance(row["request_id"], str) and REQUEST.fullmatch(row["request_id"]),
                                "missing or duplicate gateway identity")
                        row["outcome"] = "success" if terminal else "stream_failure"
            except asyncio.CancelledError:
                row.update(outcome="client_cancelled", terminal=False)
                raise
            except Exception as error:
                row.update(outcome="client_error", terminal=False, error_code=type(error).__name__)
            finally:
                row["duration_ms"] = (time.perf_counter() - now) * 1000
                active -= 1
                outcome[row["outcome"]] += 1
                finished_rows += 1
                if row["outcome"] == "success":
                    first.append(row["first_ms"])
                output.emit(row)

        async def schedule(who, rpm):
            nonlocal interrupted
            for number in range(counts[who]):
                due = started + number * 60 / rpm
                await asyncio.sleep(max(0, due - time.perf_counter()))
                if stop_file and stop_file.exists():
                    interrupted = True
                    break
                task = asyncio.create_task(request(number, who, due))
                tasks.add(task)
                task.add_done_callback(tasks.discard)

        try:
            await asyncio.gather(schedule("hot", args.rpm), schedule("control", args.control_rpm))
            if not interrupted:
                await asyncio.sleep(max(0, started + args.seconds - time.perf_counter()))
            arrival_end = time.perf_counter()
            at_end = active
            while tasks:
                await asyncio.gather(*list(tasks))
            drained = time.perf_counter()
            async with client.get(fixture["mock_url"] + "/state", allow_redirects=False) as response:
                require(response.status == 200, "owned mock final observation failed")
                mock_after = strict_json(await read_body(response))
            require(mock_after.get("fixture_id") == fixture["fixture_id"] and mock_after.get("pid") == mock_state["pid"],
                    "owned mock process changed during the original arrival run")
            summary = {**clock, "schema": "funded-lanes-load-summary-v1", "outcomes": dict(outcome),
                "mock_after_drain": mock_after,
                "retry_count": 0, "peak_client_active": peak, "active_at_plateau_end": at_end,
                "active_after_drain": active, "arrival_seconds": arrival_end - started,
                "drain_seconds": drained - arrival_end, "first_ms": distribution(first),
                "unissued_after_stop": sum(counts.values()) - finished_rows, "interrupted": interrupted}
            write_json(output_path.parent / "load-summary.json", summary)
            print(json.dumps(summary, separators=(",", ":")))
        finally:
            pending = list(tasks)
            for task in pending:
                task.cancel()
            if pending:
                await asyncio.gather(*pending, return_exceptions=True)
            output.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("mock", "load"))
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--fixture", type=Path)
    parser.add_argument("--fixture-id")
    parser.add_argument("--port", type=int)
    parser.add_argument("--model", default="gpt-4o-mini")
    parser.add_argument("--stop-file")
    parser.add_argument("--headers-delay-seconds", type=float, default=0)
    for name, default in (("rpm", 3000), ("control-rpm", 60), ("seconds", 1800), ("stream-seconds", 120),
                          ("long-every", 10), ("delay-ms", 20), ("max-inflight", 4096),
                          ("max-schedule-lag-ms", 500), ("min-free-mib", 1024), ("drain-timeout-seconds", 60)):
        parser.add_argument("--" + name, type=int, default=default)
    args = parser.parse_args()
    require(0 < args.seconds <= 7200 and 1 <= args.rpm <= 20000 and 1 <= args.control_rpm <= 1000 and
            1 <= args.stream_seconds <= 3600 and 1 <= args.long_every <= 100 and
            1 <= args.max_inflight <= 20000 and 1 <= args.max_schedule_lag_ms <= 5000 and
            0 <= args.delay_ms <= 10000 and 0 <= args.headers_delay_seconds <= 30
            and args.min_free_mib >= 0 and args.drain_timeout_seconds >= 10,
            "invalid isolated load bounds")
    if args.mode == "load":
        require(args.fixture is not None, "load requires --fixture")
    else:
        require(args.port is not None and args.fixture_id is not None, "mock requires --port and --fixture-id")
    asyncio.run(mock(args) if args.mode == "mock" else load(args))


if __name__ == "__main__":
    main()
