#!/usr/bin/env python3
"""Native Responses and Messages fake provider and one-attempt wire client."""

import argparse
import asyncio
from collections import Counter
import json
from pathlib import Path
import re
import time
import uuid

from aiohttp import ClientSession, ClientTimeout, web

FIXED_TEXT = "synthetic completion"
PROFILES = {
    "responses": {"port": 56565, "path": "/v1/responses", "model": "gpt-4o-mini",
                  "channel_type": 1, "id_prefix": "resp_coreqa_", "limit": "max_output_tokens"},
    "messages": {"port": 56566, "path": "/v1/messages", "model": "claude-sonnet-4-6",
                 "channel_type": 14, "id_prefix": "msg_coreqa_", "limit": "max_tokens"},
}
MARKER = re.compile(r"coreqa:[0-9a-f]{12}:(hot|control):(short|long):[0-9]+")


def need(condition, label):
    if not condition:
        raise ValueError(label)


def as_object(raw):
    def unique(pairs):
        d = {}
        for key, value in pairs:
            need(key not in d, "duplicate JSON field")
            d[key] = value
        return d
    d = json.loads(raw, object_pairs_hook=unique)
    need(isinstance(d, dict), "expected object")
    return d


def message_request(marker, stream, model):
    return {"model": model, "messages": [{"role": "user", "content": marker}],
            "max_tokens": 16, "stream": stream}


def responses_request(marker, stream, model):
    return {"model": model, "input": [{"role": "user", "content": [{"type": "input_text", "text": marker}]}],
            "max_output_tokens": 16, "stream": stream, "store": False}


def upstream_marker(body, protocol):
    if protocol == "responses" and isinstance(body.get("input"), str):
        return body["input"]
    [item] = body["input" if protocol == "responses" else "messages"]
    need(item["role"] == "user", "synthetic role mismatch")
    content = item["content"]
    if isinstance(content, str):
        return content
    [block] = content
    need(block.get("type") == ("input_text" if protocol == "responses" else "text"), "unexpected block")
    return block["text"]


def response_payload(model, rid, complete=True):
    output = [{"id": f"msg_{rid}", "type": "message", "role": "assistant", "status": "completed",
               "content": [{"type": "output_text", "text": FIXED_TEXT, "annotations": []}]}]
    return {"id": rid, "object": "response", "created_at": 1, "model": model,
            "status": "completed" if complete else "in_progress", "output": output if complete else [],
            "error": None, "incomplete_details": None,
            "usage": {"input_tokens": 128, "output_tokens": 16, "total_tokens": 144} if complete else None}


def message_payload(model, rid, complete=True):
    return {"id": rid, "type": "message", "role": "assistant", "model": model,
            "content": [{"type": "text", "text": FIXED_TEXT}] if complete else [],
            "stop_reason": "end_turn" if complete else None, "stop_sequence": None,
            "usage": {"input_tokens": 128, "output_tokens": 16 if complete else 0}}


async def fake(args, spec):
    with args.output.open("x", buffering=1) as out:
        async def inference(req):
            start = time.perf_counter()
            try:
                body = await req.json()
                marker = upstream_marker(body, args.protocol)
                need(isinstance(marker, str) and MARKER.fullmatch(marker), "fixture marker")
                need(body.get("model") == spec["model"] and body.get(spec["limit"]) == 16
                     and type(body.get("stream")) is bool and not req.query, "fixture request mismatch")
                if args.protocol == "responses":
                    need(req.headers.get("Authorization") == "Bearer synthetic-mock-no-provider", "fixture provider key")
                else:
                    need(req.headers.get("x-api-key") == "synthetic-mock-no-provider"
                         and req.headers.get("anthropic-version") == "2023-06-01", "fixture provider key/version")
            except (ValueError, KeyError, TypeError):
                raise web.HTTPBadRequest(text="invalid synthetic fixture request") from None
            rid = spec["id_prefix"] + uuid.uuid4().hex
            row = {"fixture_id": marker, "upstream_attempt_id": rid, "start_counter": start,
                   "input": 128, "output": 16, "model": body["model"], "max_tokens": 16, "terminal": False}
            payload = response_payload if args.protocol == "responses" else message_payload
            try:
                await asyncio.sleep(0.020)
                if not body["stream"]:
                    row["first_ms"] = (time.perf_counter()-start)*1000
                    row["terminal"] = True
                    return web.json_response(payload(spec["model"], rid))
                response = web.StreamResponse(headers={"Content-Type": "text/event-stream", "Cache-Control": "no-cache"})
                await response.prepare(req)
                seq = 0

                async def event(kind, **fields):
                    nonlocal seq
                    if args.protocol == "responses":
                        fields["sequence_number"] = seq
                        seq += 1
                    raw = json.dumps({"type": kind, **fields}, separators=(",", ":"))
                    await response.write(f"event: {kind}\ndata: {raw}\n\n".encode())

                if args.protocol == "responses":
                    await event("response.created", response=payload(spec["model"], rid, False))
                    await event("response.output_item.added", output_index=0, item={
                        "id": f"msg_{rid}", "type": "message", "role": "assistant",
                        "status": "in_progress", "content": []})
                    await event("response.content_part.added", item_id=f"msg_{rid}", output_index=0,
                                content_index=0, part={"type": "output_text", "text": "", "annotations": []})
                else:
                    await event("message_start", message=payload(spec["model"], rid, False))
                    await event("content_block_start", index=0, content_block={"type": "text", "text": ""})

                for i, part in enumerate(("synthetic ", "completion")):
                    if i:
                        await asyncio.sleep(2)
                    if args.protocol == "responses":
                        await event("response.output_text.delta", item_id=f"msg_{rid}", output_index=0,
                                    content_index=0, delta=part)
                    else:
                        await event("content_block_delta", index=0, delta={"type": "text_delta", "text": part})
                    if not i:
                        row["first_ms"] = (time.perf_counter()-start)*1000

                if args.protocol == "responses":
                    final = payload(spec["model"], rid)
                    item = final["output"][0]
                    await event("response.output_text.done", item_id=item["id"], output_index=0,
                                content_index=0, text=FIXED_TEXT)
                    await event("response.content_part.done", item_id=item["id"], output_index=0,
                                content_index=0, part=item["content"][0])
                    await event("response.output_item.done", output_index=0, item=item)
                    await event("response.completed", response=final)
                else:
                    await event("content_block_stop", index=0)
                    await event("message_delta", delta={"stop_reason": "end_turn", "stop_sequence": None},
                                usage={"output_tokens": 16})
                    await event("message_stop")
                await response.write_eof()
                row["terminal"] = True
                return response
            finally:
                out.write(json.dumps(row, separators=(",", ":")) + "\n")

        async def state(_):
            return web.json_response({"kind": f"coreqa-native-{args.protocol}-v1"})
        app = web.Application(client_max_size=16384)
        app.router.add_post(spec["path"], inference)
        app.router.add_get("/state", state)
        runner = web.AppRunner(app, access_log=None)
        await runner.setup()
        try:
            await web.TCPSite(runner, "127.0.0.1", spec["port"]).start()
            await asyncio.Event().wait()
        finally:
            await runner.cleanup()


def usage(body, names, values):
    need(tuple(body.get("usage", {}).get(k) for k in names) == values, "fixed usage absent or mismatched")


def responses_end(body, spec):
    need(body.get("status") == "completed" and body.get("model") == spec["model"]
         and body.get("object") == "response" and body.get("error") is None, "not a completed Response")
    usage(body, ("input_tokens", "output_tokens", "total_tokens"), (128, 16, 144))
    [item] = body["output"]
    [part] = item["content"]
    need(item.get("role") == "assistant" and item.get("type") == "message"
         and part.get("type") == "output_text" and part.get("text") == FIXED_TEXT, "Responses text differs")


def messages_end(body, spec):
    need(body.get("type") == "message" and body.get("role") == "assistant" and body.get("model") == spec["model"]
         and body.get("stop_reason") == "end_turn", "not a completed Message")
    usage(body, ("input_tokens", "output_tokens"), (128, 16))
    [part] = body["content"]
    need(part.get("type") == "text" and part.get("text") == FIXED_TEXT, "Messages text differs")


async def sse(response):
    label, fields, total, size = None, [], 0, 0
    async for raw in response.content:
        total += len(raw)
        need(total <= 65536, "oversized synthetic stream")
        line = raw.rstrip(b"\r\n")
        if not line:
            if fields:
                data = as_object(b"\n".join(fields))
                need(isinstance(data.get("type"), str) and (label is None or label == data["type"]),
                     "wire event/data type mismatch")
                yield data
            else:
                need(label is None, "event with missing data")
            label, fields, size = None, [], 0
        elif line.startswith(b"event:"):
            need(label is None, "duplicate SSE event field")
            label = line[6:].strip().decode("ascii")
        elif line.startswith(b"data:"):
            size += len(line)
            need(size <= 16384, "oversized event")
            fields.append(line[5:].removeprefix(b" "))
        elif not line.startswith(b":"):
            raise ValueError("unexpected SSE field")
    need(not fields and label is None, "truncated SSE event")


async def native_stream(response, row, start, protocol, spec):
    need(response.content_type == "text/event-stream", "expected native SSE")
    if protocol == "responses":
        expected = ("response.created", "response.output_item.added", "response.content_part.added",
                    "response.output_text.delta", "response.output_text.delta", "response.output_text.done",
                    "response.content_part.done", "response.output_item.done", "response.completed")
    else:
        expected = ("message_start", "content_block_start", "content_block_delta", "content_block_delta",
                    "content_block_stop", "message_delta", "message_stop")
    index, pieces = 0, []
    async for event in sse(response):
        kind = event["type"]
        need(index < len(expected) and kind == expected[index], "native event count, type or order differs")
        if protocol == "responses":
            need(event.get("sequence_number") == index, "Responses sequence changed")
            if kind == "response.created":
                body = event["response"]
                need(body.get("status") == "in_progress" and body.get("model") == spec["model"], "Responses start changed")
                row["upstream_attempt_id"] = body["id"]
            elif kind == "response.completed":
                body = event["response"]
                responses_end(body, spec)
                need(body["id"] == row["upstream_attempt_id"], "Responses ID switched")
            elif kind == "response.output_text.delta":
                need(event.get("item_id") == f'msg_{row["upstream_attempt_id"]}' and event.get("output_index") == 0
                     and event.get("content_index") == 0, "unexpected Responses text location")
                pieces.append(event["delta"])
        else:
            if kind == "message_start":
                body = event["message"]
                need(body.get("model") == spec["model"], "Messages model changed")
                usage(body, ("input_tokens",), (128,))
                row["upstream_attempt_id"] = body["id"]
            elif kind == "content_block_start":
                need(event.get("index") == 0 and event.get("content_block") == {"type": "text", "text": ""},
                     "unexpected Messages block start")
            elif kind == "content_block_delta":
                need(event.get("index") == 0 and event["delta"].get("type") == "text_delta", "unexpected Messages delta")
                pieces.append(event["delta"]["text"])
            elif kind == "message_delta":
                need(event["delta"].get("stop_reason") == "end_turn", "Messages terminal reason changed")
                usage(event, ("output_tokens",), (16,))
        if pieces and "first_ms" not in row:
            row["first_ms"] = (time.perf_counter()-start)*1000
        index += 1
    need(index == len(expected) and pieces == ["synthetic ", "completion"], "incomplete or changed native stream")


async def drive(args, spec):
    fixture = json.loads(args.fixture.read_text())
    need(fixture.get("synthetic_only") is True and fixture.get("base_url") == "http://127.0.0.1:56563",
         "expected disposable fixture")
    need({key: (value.get("user_id"), value.get("token_id")) for key, value in fixture["keys"].items()}
         == {"hot": (5301, 5401), "control": (5302, 5402)}, "fixture keys outside approved identities")
    make = responses_request if args.protocol == "responses" else message_request
    end = responses_end if args.protocol == "responses" else messages_end
    tag, active, outcomes = uuid.uuid4().hex[:12], 0, Counter()
    rates = {"hot": args.rpm, "control": 60}
    planned = sum(rates.values())*args.seconds//60
    with args.output.open("x", buffering=1) as out:
        async with ClientSession(timeout=ClientTimeout(total=20), trust_env=False) as client:
            tasks = set()
            origin = time.perf_counter()

            async def issue(account, n, due):
                nonlocal active
                start = time.perf_counter()
                stream = account == "hot" and n % 10 == 0
                marker = f"coreqa:{tag}:{account}:{'long' if stream else 'short'}:{n}"
                row = {"fixture_id": marker, "account": account, "attempt": 1, "stream": stream,
                       "schedule_lag_ms": (start-due)*1000, "started_counter": start}
                if row["schedule_lag_ms"] > 500 or active >= 256:
                    row["outcome"] = "generator_unsent"
                else:
                    active += 1
                    try:
                        key = fixture["keys"][account]["key"]
                        headers = ({"Authorization": f"Bearer {key}"} if args.protocol == "responses"
                                   else {"x-api-key": key, "anthropic-version": "2023-06-01"})
                        async with client.post(fixture["base_url"] + spec["path"], allow_redirects=False,
                                               headers=headers, json=make(marker, stream, spec["model"])) as res:
                            ids = res.headers.getall("X-Oneapi-Request-Id", [])
                            row.update(status=res.status, headers_ms=(time.perf_counter()-start)*1000,
                                       request_id=ids[0] if len(ids) == 1 else None, terminal=False)
                            if res.status != 200:
                                row["outcome"] = "gateway_reject"
                            elif stream:
                                await native_stream(res, row, start, args.protocol, spec)
                                row.update(outcome="success", terminal=True)
                            else:
                                body = bytearray()
                                async for chunk in res.content.iter_chunked(4096):
                                    body.extend(chunk)
                                    need(len(body) <= 16384, "oversized native response")
                                parsed = as_object(body)
                                end(parsed, spec)
                                row.update(outcome="success", terminal=True, upstream_attempt_id=parsed["id"],
                                           first_ms=(time.perf_counter()-start)*1000)
                            need(row["outcome"] != "success" or row["request_id"], "gateway identity missing")
                    except Exception as exc:
                        row.update(outcome="client_or_contract_error", terminal=False, error_code=type(exc).__name__)
                    finally:
                        active -= 1
                        row["duration_ms"] = (time.perf_counter()-start)*1000
                outcomes[row["outcome"]] += 1
                out.write(json.dumps(row, separators=(",", ":")) + "\n")

            async def schedule(account, rate):
                for n in range(rate*args.seconds//60):
                    due = origin + n*60/rate
                    await asyncio.sleep(max(0, due-time.perf_counter()))
                    task = asyncio.create_task(issue(account, n, due))
                    tasks.add(task)
                    task.add_done_callback(tasks.discard)
            await asyncio.gather(*(schedule(name, rate) for name, rate in rates.items()))
            await asyncio.sleep(max(0, origin+args.seconds-time.perf_counter()))
            while tasks:
                await asyncio.gather(*list(tasks))
    summary = dict(run=tag, planned=planned, outcomes=dict(outcomes), retry_count=0, interrupted=False,
                   unissued_after_stop=planned-sum(outcomes.values()), active_after_drain=active)
    args.output.with_suffix(".summary.json").write_text(json.dumps(summary, indent=2)+"\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=["mock", "load"])
    parser.add_argument("--protocol", choices=PROFILES, required=True)
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--fixture", type=Path)
    parser.add_argument("--rpm", type=int, default=600)
    parser.add_argument("--seconds", type=int, default=60)
    args = parser.parse_args()
    if (not args.output.is_absolute() or args.output.exists() or not 120 <= args.rpm <= 1200
            or args.rpm % 60 or not 30 <= args.seconds <= 120
            or (args.mode == "load" and not args.fixture)):
        parser.error("disposable short campaign with an absolute fresh output path required")
    impl = fake if args.mode == "mock" else drive
    asyncio.run(impl(args, PROFILES[args.protocol]))


if __name__ == "__main__":
    main()
