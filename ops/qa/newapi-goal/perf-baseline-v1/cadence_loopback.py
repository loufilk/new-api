"""Direct TCP loopback controls only. See LOOPBACK.md; never contacts a gateway."""

import argparse
import hashlib
import json
import os
import re
import secrets
import socket
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

P = 128_000  # microseconds, not an SLO
MODES = ["clean", "tail", "error", "absent", "truncated"]
USAGE = {"prompt_tokens": 128, "completion_tokens": 16, "total_tokens": 144}
HEADER = b"HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nConnection: close\r\n\r\n"


def now():
    return time.monotonic_ns() // 1000


def wait_until(at):
    while (left := at - now()) > 0:
        time.sleep(left / 1_000_000)


def compact(obj):
    return json.dumps(obj, ensure_ascii=False, separators=(",", ":"))


def sha(data):
    return hashlib.sha256(data).hexdigest()


def seal(path, value):
    data = (compact(value) + "\n").encode()
    with path.open("xb") as f:
        f.write(data)
        f.flush()
        os.fchmod(f.fileno(), 0o400)
        os.fsync(f.fileno())
    return sha(data)


def checked(path, pin):
    raw = path.read_bytes()
    if sha(raw) != pin:
        raise ValueError("pin mismatch")
    return json.loads(raw)


def binaries():
    here = Path(__file__)
    return {"adapter": sha(here.read_bytes()),
            "observer": sha(here.with_name("cadence.py").read_bytes())}


def prepare(root, revision, modes, lead):
    if not re.fullmatch("[0-9a-f]{40}", revision) or not 1 <= lead <= 120:
        raise ValueError("expected a full revision and a 1..120 second lead")
    root.mkdir(mode=0o700)
    bundle = root / "bundle"
    bundle.mkdir(mode=0o700)
    start = now() + lead * 1_000_000
    cases = [{"attempt": "chatcmpl-coreqa-" + secrets.token_hex(16),
              "offer_us": start + i * 12 * P, "lanes": [[0, None], [1, 0]]}
             for i in range(len(modes))]
    plan = {"schema": "chat-cadence-v2", "revision": revision, "period_us": P, "cases": cases}
    pre = {**binaries(), "plan": seal(bundle / "plan.json", plan), "modes": modes}
    print(compact({**pre, "pre": seal(root / "pre.json", pre)}), flush=True)


def request(attempt):
    return f"GET /{attempt} HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: close\r\n\r\n".encode()


def choices(attempt, i):
    text = f"{attempt[-32:]}:0:None:广州:{i}"
    arg = ('{"parts":[' if i == 0 else ",") + compact(f"{attempt[-32:]}:1:0:广州:{i}")
    call = {"index": 0, "function": {"arguments": arg + ("]}" if i == 6 else "")}}
    if i == 0:
        call.update(id="call-1-0", type="function")
        call["function"]["name"] = "sample"
    return [{"index": 0, "delta": {"content": text}},
            {"index": 1, "delta": {"tool_calls": [call]}}]


def send(sock, row, wire, offer, mode):
    req = request(row["attempt"])
    with sock.makefile("rb") as stream:
        if stream.read(len(req)) != req:
            raise ValueError("request mismatch")
    sock.sendall(HEADER)
    row["status"] = 200
    pending = bytearray()

    def emit(body, hold=False):
        payload = body if isinstance(body, str) else compact({"id": row["attempt"], **body})
        frame = b"data: " + payload.encode() + b"\n\n"
        row["events"].append([now(), "", payload])  # generation, before any hold
        pending.extend(frame)
        if not hold:
            sock.sendall(pending)
            wire.update(pending)
            pending.clear()

    for i in range(7):
        wait_until(offer + (i + 1) * P)
        emit({"choices": choices(row["attempt"], i)}, hold=mode == "tail" and i > 0)
    wait_until(offer + 8 * P)
    if mode == "error":
        emit({"error": {"type": "synthetic"}, "choices": [], "usage": USAGE})
    else:
        emit({"choices": [{"index": 0, "delta": {}, "finish_reason": "stop"},
                          {"index": 1, "delta": {}, "finish_reason": "tool_calls"}],
              "usage": USAGE})
        if mode == "truncated":
            tail = b"data: [DO"
            sock.sendall(tail)
            wire.update(tail)
            return len(tail)
        if mode != "absent":
            emit("[DONE]")
    return 0


def receive(sock, row, wire):
    # Strict subset emitted above: close-delimited HTTP, LF SSE, bounded lines.
    sock.sendall(request(row["attempt"]))
    with sock.makefile("rb") as stream:
        if stream.read(len(HEADER)) != HEADER:
            raise ValueError("unexpected response")
        row["status"] = 200
        data, event, pending = [], "", 0
        while True:
            line = stream.readline(65537)
            at = now()
            if not line:
                row["eof_us"] = at
                return pending
            wire.update(line)
            pending += len(line)
            if pending > 65536:
                raise ValueError("oversized event")
            if not line.endswith(b"\n"):
                continue  # partial last line: keep pending through EOF
            if line == b"\n":
                if data or event == "error":
                    row["events"].append([at, event, "\n".join(data)])
                data, event, pending = [], "", 0
            elif line.startswith(b"data: "):
                data.append(line[6:-1].decode("utf-8"))
            elif line.startswith(b"event: "):
                event = line[7:-1].decode("utf-8")
            elif not line.startswith(b":"):
                raise ValueError("unexpected field")


def endpoint(sock, row, diag, operation, *args):
    wire = hashlib.sha256()
    try:
        with sock:
            sock.settimeout(3)
            sock.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
            diag["remaining"] = operation(sock, row, wire, *args)
            if operation is send:
                sock.shutdown(socket.SHUT_WR)
        if operation is send:
            row["eof_us"] = now()  # after successful sendall, shutdown AND close
        row["complete"] = diag["remaining"] == 0
    except Exception as error:
        diag["error"] = type(error).__name__
    finally:
        diag["body_sha256"] = wire.hexdigest()


def pair(case, mode, source, client, diag):
    with socket.socket() as listener, socket.socket() as rx:
        listener.settimeout(3)
        listener.bind(("127.0.0.1", 0))
        listener.listen(1)
        rx.settimeout(3)
        rx.connect(listener.getsockname())
        tx, peer = listener.accept()
        with tx, ThreadPoolExecutor(max_workers=1) as pool:
            listener.close()
            if peer != rx.getsockname() or tx.getsockname() != rx.getpeername():
                raise ValueError("wrong loopback peer")
            worker = pool.submit(endpoint, tx, source, diag["sender"], send, case["offer_us"], mode)
            endpoint(rx, client, diag["receiver"], receive)
            worker.result()


def record(root, pin):
    pre = checked(root / "pre.json", pin)
    bundle = root / "bundle"
    plan = checked(bundle / "plan.json", pre["plan"])
    modes, cases = pre["modes"], plan["cases"]
    if (pre != {**binaries(), "plan": pre["plan"], "modes": modes}
            or modes not in (MODES, ["clean"]) or plan["period_us"] != P
            or plan["schema"] != "chat-cadence-v2" or not re.fullmatch("[0-9a-f]{40}", plan["revision"])
            or len(cases) != len(modes) or len({c["attempt"] for c in cases}) != len(cases)
            or not all(re.fullmatch("chatcmpl-coreqa-[a-f0-9]{32}", c["attempt"]) for c in cases)):
        raise ValueError("wrong adapter, observer, or profile")
    if (cases[0]["offer_us"] > now() + 120_000_000
            or any(type(c["offer_us"]) is not int
                   or c["offer_us"] != cases[0]["offer_us"] + i * 12 * P
                   or c["lanes"] != [[0, None], [1, 0]] for i, c in enumerate(cases))):
        raise ValueError("unexpected clock or lanes")
    # Admission is exclusive. Once admitted, retain every offer, even if
    # writing the start receipt or a previous attempt delays dispatch.
    marker = root / "started.json"
    if marker.exists():
        raise SystemExit("preflight refused: run already started")
    admitted = now()
    if admitted >= cases[0]["offer_us"]:
        raise SystemExit("preflight refused: first offer expired")
    started = seal(marker, {"pre": pin, "at": admitted})
    sources, clients, diagnostics = [], [], []
    for case, mode in zip(cases, modes, strict=True):
        for rows in sources, clients:
            rows.append({"attempt": case["attempt"], "status": 0, "events": [],
                         "complete": False, "eof_us": None})
        diag = {"attempt": case["attempt"], "mode": mode, "sender": {}, "receiver": {}}
        diagnostics.append(diag)
        try:
            wait_until(case["offer_us"])
            diag["start_us"] = now()
            pair(case, mode, sources[-1], clients[-1], diag)
        except Exception as error:
            diag["error"] = type(error).__name__

    manifest = {"plan.json": pre["plan"], "cadence.py": pre["observer"],
                "source.json": seal(bundle / "source.json", sources),
                "client.json": seal(bundle / "client.json", clients)}
    close = {"pre": pin, "started": started,
             "diagnostics": seal(root / "diagnostics.json", diagnostics),
             "manifest": seal(bundle / "manifest.json", manifest)}
    print(compact({**close, "close": seal(root / "close.json", close)}), flush=True)
    if any("error" in d or "error" in d["sender"] or "error" in d["receiver"]
           or d["sender"].get("body_sha256") != d["receiver"].get("body_sha256")
           for d in diagnostics):
        raise SystemExit(1)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    cmds = parser.add_subparsers(dest="cmd", required=True)
    init = cmds.add_parser("prepare")
    init.add_argument("root", type=Path)
    init.add_argument("revision")
    init.add_argument("--lead", type=int, default=15)
    init.add_argument("--controls", action="store_true")
    capture = cmds.add_parser("record")
    capture.add_argument("root", type=Path)
    capture.add_argument("pre_sha256")
    args = parser.parse_args()
    if args.cmd == "prepare":
        prepare(args.root, args.revision, MODES if args.controls else ["clean"], args.lead)
    else:
        record(args.root, args.pre_sha256)
