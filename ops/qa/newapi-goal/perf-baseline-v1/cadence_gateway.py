"""One native Chat pilot inside an owned isolated fixture. See GATEWAY-CADENCE.md."""

import __main__
import asyncio
import hashlib
import json
import os
import re
import secrets
import subprocess
import time
from pathlib import Path

import aiohttp
from aiohttp import web

import cadence as qa

HOST = "127.0.0.1"
CHAT = "/v1/chat/completions"
BASE = "http://127.0.0.1:56563"
MODEL = "gpt-4o-mini"
P = 128_000
ABSENT_EOF_PAUSE = P // 8
MODES = ("clean", "tail", "error", "absent")
PORTS = {"postgres": 56561, "redis": 56562, "gateway": 56563}
CODE = Path(__file__).resolve()
need = qa.require


def now():
    return time.monotonic_ns() // 1000


def encoded(obj):
    return json.dumps(obj, sort_keys=True, ensure_ascii=False, separators=(",", ":")).encode()


def checksum(path):
    with Path(path).open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def seal(path, data):
    with path.open("xb") as f:
        f.write(data)
        f.flush()
        os.fchmod(f.fileno(), 0o400)
        os.fsync(f.fileno())
    return qa.digest(data)


def isolated(plan, children, *, offering=False):
    """Only the supervisor's direct, pinned live children in its private netns."""
    ns = Path("/proc/self/ns/net").stat().st_ino
    need(ns == plan["inner_ns"] and plan["outer_ns"] > 0 and plan["outer_ns"] != ns)
    need(os.geteuid() != 0)
    fields = dict(line.split(":", 1) for line in Path("/proc/self/status").read_text().splitlines())
    need(int(fields["NoNewPrivs"]) == 1 and all(int(fields["Cap" + name], 16) == 0
         for name in ("Inh", "Prm", "Eff", "Bnd", "Amb")))
    net = Path("/proc/self/net")
    need([line.split(":")[0].strip() for line in (net / "dev").read_text().splitlines()[2:]] == ["lo"])
    need(not (net / "route").read_text().splitlines()[1:])
    need(all(line.split()[-1] == "lo" for line in (net / "ipv6_route").read_text().splitlines()))
    need(set(children) == set(PORTS))
    listeners = [r.split() for table in ("tcp", "tcp6")
                 for r in (net / table).read_text().splitlines()[1:] if r.split()[3] == "0A"]
    need(len(listeners) == len(PORTS) + int(offering))
    if offering:
        need(any(r[1] == f"0100007F:{56564:04X}" for r in listeners))
    for role, port in PORTS.items():
        child = children[role]
        need(isinstance(child, subprocess.Popen) and child.poll() is None
             and plan["pids"][role] == child.pid)
        proc = Path("/proc") / str(child.pid)
        need(int((proc / "stat").read_text().rsplit(")", 1)[1].split()[1]) == os.getpid())
        need((proc / "ns/net").stat().st_ino == ns)
        if not offering:  # Pin all bytes before and after, not on the timing path.
            need(checksum(proc / "exe") == plan["pins"][role])
        matches = [r[9] for r in listeners if r[1] == f"0100007F:{port:04X}"]
        need(len(matches) == 1)
        for fd in (proc / "fd").iterdir():
            try:
                if os.readlink(fd) == f"socket:[{matches[0]}]":
                    break
            except FileNotFoundError:  # unrelated transient descriptors can close
                continue
        else:
            raise qa.Failure("wrong-listener-owner")
        need(child.poll() is None)


def profile(plan):
    need(set(plan) == {"schema", "revision", "fixture_id", "mode", "offer_us",
                       "outer_ns", "inner_ns", "pins", "pids"})
    need(plan["schema"] == "coreqa-chat-hop-v1" and plan["mode"] in MODES
         and re.fullmatch("[0-9a-f]{40}", plan["revision"])
         and re.fullmatch("coreqa:[0-9a-f]{12}:hot:long:0", plan["fixture_id"]))
    need(all(qa.natural(plan[k]) for k in ("offer_us", "inner_ns", "outer_ns")))
    need(Path(qa.__file__).resolve() == CODE.with_name("cadence.py"))
    need(plan["outer_ns"] > 0 and plan["inner_ns"] > 0 and plan["outer_ns"] != plan["inner_ns"])
    need(set(plan["pids"]) == PORTS.keys() and len(set(plan["pids"].values())) == len(PORTS))
    need(all(qa.natural(v) and v > 1 for v in plan["pids"].values()))
    pins = plan["pins"]
    need(set(pins) == PORTS.keys() | {"producer", "receiver", "recorder", "cadence", "python",
                                      "supervisor", "seed", "fixture", "admission"})
    need(all(re.fullmatch("[a-f0-9]{64}", h) for h in pins.values()))
    need(pins["producer"] == pins["receiver"] == pins["recorder"] == checksum(CODE))
    need(pins["cadence"] == checksum(qa.__file__))


def admit(raw, external_pin, fixture_bytes, admission_bytes, children, seed):
    need(qa.digest(raw) == external_pin)
    plan = qa.decode(raw)
    profile(plan)
    pins = plan["pins"]
    need(pins["python"] == checksum("/proc/self/exe") and pins["seed"] == checksum(seed)
         and pins["supervisor"] == checksum(__main__.__file__))
    need(pins["fixture"] == qa.digest(fixture_bytes)
         and pins["admission"] == qa.digest(admission_bytes))
    # Additional external preflight evidence must already have been reviewed.
    receipt = qa.decode(admission_bytes)
    contract = {"revision": plan["revision"], "pids": plan["pids"],
                "fixture": pins["fixture"], "seed": pins["seed"],
                "gateway": plan["pins"]["gateway"], "combined": "speed_first",
                "go": "go1.27.5 linux/amd64", "tags": ["api_only", "core_upgrade_qa"],
                "postgres": [180006, "on", "on", "on"], "redis": ["8.8.0", "yes", "everysec"],
                "queue": [0, 0, 0], "channels": [[5501, 1, "http://127.0.0.1:56564", MODEL]],
                "abilities": [[5501, "default", MODEL]], "prior_receipts": 0, "synthetic_only": True}
    need(encoded(contract) == encoded(receipt))
    fixture = qa.decode(fixture_bytes)
    hot = fixture["keys"]["hot"]
    need(fixture["synthetic_only"] is True and fixture["base_url"] == BASE
         and fixture["reservation_mode"] == "off" and hot["user_id"] == 5301
         and hot["token_id"] == 5401 and re.fullmatch("sk-[0-9a-f]{64}", hot["key"]))
    isolated(plan, children)
    need(0 < plan["offer_us"] - now() <= 120_000_000, "expired-or-distant")
    return plan, hot["key"]


def body(marker):
    return {"model": MODEL, "messages": [{"role": "user", "content": marker}],
            "max_tokens": 16, "stream": True, "stream_options": {"include_usage": True}}


async def wait_until(at):
    while (left := at - now()) > 0:
        await asyncio.sleep(left / 1_000_000)


def marks(nonce):
    return [nonce, "广", "州", "1", "2", "3", "4"]


async def produce(req, plan, src):
    need(req.method == "POST" and req.raw_path == CHAT and req.remote == HOST)
    need(req.headers.getall("Authorization", []) == ["Bearer synthetic-mock-no-provider"])
    need(req.content_type == "application/json" and "Content-Encoding" not in req.headers)
    raw = await req.read()
    request = qa.decode(raw)
    need(encoded(request) == encoded(body(plan["fixture_id"])))
    src.update(arrival_us=now(), marker=request["messages"][0]["content"],
               body_sha=qa.digest(raw),
               id="chatcmpl-coreqa-" + secrets.token_hex(16), nonce=secrets.token_hex(6))
    response = web.StreamResponse(headers={"Content-Type": "text/event-stream",
                                           "X-Oneapi-Request-Id": src["id"]})
    response.force_close()
    await response.prepare(req)
    src.update(status=response.status, origin_us=now())
    pending = bytearray()
    mode = plan["mode"]

    async def emit(data, hold=False):
        payload = data if isinstance(data, str) else encoded({
            "id": src["id"], "model": MODEL, "object": "chat.completion.chunk",
            "created": 1, **data}).decode()
        frame = b"data: " + payload.encode() + b"\n\n"
        src["events"].append([now(), "", payload])
        pending.extend(frame)
        if not hold:
            await response.write(bytes(pending))
            src["writes"].append([now(), len(src["events"])])
            pending.clear()

    for i, text in enumerate(marks(src["nonce"]), 1):
        await wait_until(src["origin_us"] + i * P)
        await emit({"choices": [{"index": 0, "delta": {"content": text}, "finish_reason": None}]},
                   hold=mode == "tail" and i > 1)
    await wait_until(src["origin_us"] + 8 * P)
    if mode == "error":
        await emit({"error": {"type": "api_error", "message": "synthetic"},
                    "choices": [], "usage": qa.USAGE})
    else:
        await emit({"choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
                    "usage": qa.USAGE})
        if mode == "absent":
            # Leave stop/usage on the wire without a terminal for a visible interval.
            await wait_until(src["writes"][-1][0] + ABSENT_EOF_PAUSE)
        else:
            await emit("[DONE]")
    src["write_eof_start_us"] = now()
    await response.write_eof()
    src["write_eof_us"] = now()
    return response


async def events(chunks, row):
    """Timestamp complete SSE boundaries after HTTP decoding, never first bytes."""
    buf, data, event = bytearray(), [], ""
    size, first, after_cr, pending = 0, True, False, False
    wire = hashlib.sha256()
    async for chunk in chunks:
        size += len(chunk)
        need(size <= 65536, "body-limit")
        wire.update(chunk)
        for b in chunk:
            if after_cr and b == 10:
                after_cr = False
                continue
            after_cr = b == 13
            if b not in (10, 13):
                buf.append(b)
                continue
            line = buf.decode("utf-8-sig" if first else "utf-8")
            first = False
            buf.clear()
            pending = bool(line)
            if not line:
                if data or event:
                    need(len(row["events"]) < 64, "event-limit")
                    row["events"].append([now(), event, "\n".join(data)])
                data, event = [], ""
                continue
            name, _, value = line.partition(":")
            value = value.removeprefix(" ")
            if name == "data":
                data.append(value)
            elif name == "event":
                need(not event, "ambiguous-event")
                event = value
            # Comments, SSE id/retry and other non-data fields are not Chat IDs.
    row.update(eof_us=now(), response_sha=wire.hexdigest(), remaining=len(buf))
    need(not buf and not pending and not data and not event, "incomplete-sse")
    row["complete"] = True


async def _receive(plan, key, client, children):
    request = encoded(body(plan["fixture_id"]))
    headers = {"Content-Type": "application/json", "Accept": "text/event-stream",
               "Accept-Encoding": "identity", "Authorization": "Bearer " + key}
    async with aiohttp.ClientSession(trust_env=False, auto_decompress=False,
                                     cookie_jar=aiohttp.DummyCookieJar(),
                                     timeout=aiohttp.ClientTimeout(total=5)) as session:
        await wait_until(plan["offer_us"])
        isolated(plan, children, offering=True)
        need(now() - plan["offer_us"] <= P // 4, "issuer-jitter")
        client.update(start_us=now(), marker=plan["fixture_id"], body_sha=qa.digest(request))
        async with session.post(BASE + CHAT, data=request, headers=headers,
                                allow_redirects=False) as res:
            client.update(status=res.status, headers_us=now())
            ids = res.headers.getall("X-Oneapi-Request-Id", [])
            need(len(ids) == 1 and re.fullmatch("[0-9]{23}[0-9a-f]{8}[A-Za-z0-9]{8}", ids[0]))
            client["request_id"] = ids[0]
            need(res.status == 200 and res.content_type == "text/event-stream")
            need("Content-Encoding" not in res.headers and "Content-Length" not in res.headers)
            need([v.lower() for v in res.headers.getall("Transfer-Encoding", [])] == ["chunked"])
            await events(res.content.iter_any(), client)
            need(res.content.at_eof())


def _close_evidence(directory, plan, start_pin, issues, src, client, cancelled_at):
    close = {"plan": plan, "started": start_pin, "issues": issues.copy()}
    records = [("source", src), ("client", client)]
    if cancelled_at is not None:
        records.insert(0, ("cancelled", {"plan": plan, "started": start_pin, "at": cancelled_at}))
    for name, row in records:
        try:
            close[name] = seal(directory / (name + ".json"), encoded(row))
        except Exception:
            if cancelled_at is None:
                raise
            close["issues"].append("seal-" + name)
    return seal(directory / "close.json", encoded(close))


async def capture(raw, external_pin, fixture_bytes, admission_bytes, children, seed, directory):
    """Called exactly once by the isolated fixture owner. Never starts an application."""
    plan, key = admit(raw, external_pin, fixture_bytes, admission_bytes, children, seed)
    need(directory.is_absolute() and directory == directory.resolve()
         and not directory.is_relative_to(CODE.parents[4]), "unsafe-evidence-path")
    parent = directory.parent.stat()
    need(parent.st_uid == os.geteuid() and not parent.st_mode & 0o077, "private-parent-required")
    directory.mkdir(mode=0o700)
    seal(directory / "plan.json", raw)
    admitted = now()
    need(admitted < plan["offer_us"], "expired")
    start_pin = seal(directory / "started.json", encoded({"plan": external_pin, "at": admitted}))
    src, client = {"events": [], "writes": [], "requests": 0}, {"events": [], "complete": False}
    issues = []

    async def handle(req):
        src["requests"] += 1
        if src["requests"] > 1:
            return web.Response(status=409)
        try:
            async with asyncio.timeout(3):
                return await produce(req, plan, src)
        except Exception as err:
            issues.append("source-" + type(err).__name__)
            return web.Response(status=500)

    cancelled_at = None
    try:
        app = web.Application(client_max_size=8192)
        app.router.add_route("*", "/{path:.*}", handle)
        runner = web.AppRunner(app, access_log=None, auto_decompress=False, shutdown_timeout=1)
        try:
            await runner.setup()
            need(now() < plan["offer_us"], "expired")
            await web.TCPSite(runner, HOST, 56564, reuse_address=False).start()
            await _receive(plan, key, client, children)
        except asyncio.CancelledError:
            cancelled_at = now()
            raise
        finally:
            try:
                await runner.cleanup()
            except Exception as err:
                # Retain a cleanup failure without replacing an in-flight cancellation.
                issues.append("cleanup-" + type(err).__name__)
        isolated(plan, children)
    except asyncio.CancelledError:
        if cancelled_at is None:
            cancelled_at = now()
        issues.append("record-cancelled")
        raise
    except Exception as err:
        issues.append("record-" + type(err).__name__)
    finally:
        try:
            close_pin = _close_evidence(directory, external_pin, start_pin, issues,
                                        src, client, cancelled_at)
        except Exception:
            # No returned pin on cancellation, even if the partial close was written.
            if cancelled_at is None:
                raise
    return close_pin


def check(directory, external_pin, close_pin):
    """Verify separately sealed records; a recognized negative is NEVER a successful stream."""
    def load(name, pin):
        data = (directory / (name + ".json")).read_bytes()
        need(qa.digest(data) == pin)
        return qa.decode(data)

    plan = load("plan", external_pin)
    profile(plan)
    close = load("close", close_pin)
    need(close["plan"] == external_pin and not close["issues"] and "cancelled" not in close,
         "incomplete-run")
    started = load("started", close["started"])
    src, client = load("source", close["source"]), load("client", close["client"])
    offer, mode = plan["offer_us"], plan["mode"]
    need(started["plan"] == external_pin and started["at"] < offer and mode in MODES)
    need(src["requests"] == 1 and src["marker"] == client["marker"] == plan["fixture_id"])
    need(src["status"] == client["status"] == 200 and client["complete"] is True)
    need(client["remaining"] == 0 and re.fullmatch("[0-9a-f]{64}", client["response_sha"]))
    need(re.fullmatch(r"chatcmpl-coreqa-[0-9a-f]{32}", src["id"]))
    need(re.fullmatch("[0-9a-f]{12}", src["nonce"]) and client["request_id"] != src["id"])
    need(re.fullmatch("[0-9]{23}[0-9a-f]{8}[A-Za-z0-9]{8}", client["request_id"]))
    need(client["body_sha"] == qa.digest(encoded(body(plan["fixture_id"]))))
    need(re.fullmatch("[0-9a-f]{64}", src["body_sha"]))
    base = src["origin_us"]
    need(offer <= client["start_us"] <= src["arrival_us"] <= base)
    need(client["start_us"] <= client["headers_us"] and client["start_us"] - offer <= P // 4,
         "issuer-jitter")
    gen = [e[0] for e in src["events"]]
    has_done = mode in ("clean", "tail")
    need(len(gen) == 8 + int(has_done) and gen == sorted(gen))
    need(all(0 <= gen[i] - base - (i + 1) * P <= P // 4 for i in range(8)), "source-jitter")
    pause = ABSENT_EOF_PAUSE if mode == "absent" else 0
    eof_start, eof_end = src["write_eof_start_us"], src["write_eof_us"]
    need(gen[-1] <= eof_start <= eof_end <= base + 8 * P + P // 4 + pause, "source-close")
    frames = [1, 8, 9] if mode == "tail" else list(range(1, len(gen) + 1))
    need([n for _, n in src["writes"]] == frames)
    need(all(gen[n - 1] <= stamp <= min(eof_start, base + min(n, 8) * P + P // 4)
             for stamp, n in src["writes"]), "source-write-late")
    need(src["writes"] == sorted(src["writes"]))
    need(src["writes"][-1][0] + pause <= eof_start, "source-eof-too-soon")
    expected = marks(src["nonce"])

    def classify(row, source):
        wire_id, stop, usage, terminal = None, False, False, None
        text = qa.Stream(expected)
        released = [gen[0]] + [gen[7]] * 6 if mode == "tail" and not source else gen
        previous = base if source else client["headers_us"]
        for at, event, payload in row["events"]:
            need(not terminal and event in ("", "message", "error") and at >= previous)
            previous = at
            if payload == "[DONE]":
                need(event != "error" and stop and usage)
                terminal = "done"
                continue
            frame = qa.decode(payload)
            if event == "error" or frame.get("error") is not None:
                need(type(frame.get("error")) is dict and bool(frame["error"]) and at >= gen[7])
                if source:
                    need(frame["id"] == src["id"] and frame["choices"] == []
                         and qa.usage_ok(frame["usage"]) and not stop)
                else:
                    need(set(frame) == {"error"}, "mixed-error")
                    suffix = " (request id: " + client["request_id"] + ")"
                    need(frame["error"].get("message", "").endswith(suffix), "wrong-error-id")
                    need((stop and usage) if mode == "absent" else not stop and not usage,
                         "unexpected-pre-error-state")
                terminal = "error"
                continue
            need(not usage and frame["model"] == MODEL and frame["object"] == "chat.completion.chunk")
            if wire_id is None:
                wire_id = frame["id"]
                need(re.fullmatch(r"[A-Za-z0-9_-]{1,128}", wire_id))
            need(wire_id == frame["id"], "changed-wire-id")
            choices = frame["choices"]
            need(type(choices) is list and len(choices) <= 1)
            if choices:
                choice = choices[0]
                delta = choice["delta"]
                need(not stop and qa.natural(choice["index"]) and choice["index"] == 0
                     and delta.keys() <= {"role", "content"} and delta.get("role") in (None, "assistant"))
                content = delta.get("content")
                if content not in (None, ""):
                    text.add(content, at, released)
                if choice.get("finish_reason") is not None:
                    need(choice["finish_reason"] == "stop" and at >= gen[7] and len(text.reached) == 7)
                    stop = True
            if frame.get("usage") is not None:
                need(stop and qa.usage_ok(frame["usage"]))
                usage = True
        need(len(text.reached) == 7 and previous <= (src["write_eof_us"] if source else client["eof_us"]))
        if source:
            need(wire_id == src["id"] and text.reached == gen[:7])
            if mode == "absent":
                need(stop and usage and not terminal)
                terminal = "missing-done"
        return wire_id, terminal, text, previous

    upstream, end, _, _ = classify(src, True)
    downstream, observed, stream, last = classify(client, False)
    need(end == {"error": "error", "absent": "missing-done"}.get(mode, "done"))
    need(observed == ("done" if has_done else "error"), "unexpected-client-end")
    if has_done:
        need(last >= gen[8], "early-done")
    if mode == "absent":
        # A peer may receive HTTP EOF before write_eof returns to the sender.
        need(last >= eof_start, "error-before-source-eof")
    late = [i for i, at in enumerate(stream.reached)
            if at > min(gen[i] + 5 * P // 8, base + (i + 1) * P + 3 * P // 4)]
    if mode == "tail":
        need(all(at >= gen[7] for at in stream.reached[1:]), "before-release")
    expected_late = list(range(1, 7)) if mode == "tail" else []
    terminal_limit = min(gen[7] + 5 * P // 8, base + 8 * P + 3 * P // 4)
    on_time = last <= terminal_limit and client["eof_us"] <= base + 9 * P
    return {"mode": mode, "gateway_id": client["request_id"], "source_id": upstream,
            "client_id": downstream, "id_preserved": upstream == downstream,
            "native_identity": "exact" if upstream == downstream else "unverified",
            "source_end": end, "client_end": observed, "late_ticks": late,
            "source_arrival_us": src["arrival_us"] - offer, "source_ready_us": base - offer,
            "source_write_eof_start_us": eof_start - offer, "source_write_eof_us": eof_end - offer,
            "first_us": stream.first - offer,
            "milestones_us": [at - offer for at in stream.reached], "last_us": last - offer,
            "eof_us": client["eof_us"] - offer, "expected_control": late == expected_late and on_time,
            "clean_cadence": mode == "clean" and not late and on_time,
            "capacity_claim": False, "local_settlement": "not-checked"}


if __name__ == "__main__":
    raise SystemExit("Requires the isolated fixture owner. See GATEWAY-CADENCE.md.")
