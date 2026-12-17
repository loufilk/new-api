"""Opt-in offline checker for synthetic Chat cadence traces. See CADENCE.md."""

import argparse
import hashlib
import json
import re
from bisect import bisect_right
from itertools import accumulate
from pathlib import Path

SCHEMA = "chat-cadence-v2"
N = 7
USAGE = {"prompt_tokens": 128, "completion_tokens": 16, "total_tokens": 144}


class Failure(ValueError):
    """Only fixed reason codes can enter the result."""


def require(ok, reason="invalid-evidence"):
    if not ok:
        raise Failure(reason)


def decode(raw):
    def unique(pairs):
        values = dict(pairs)
        require(len(values) == len(pairs))
        return values

    def reject(_):
        raise ValueError("non-integer")

    if isinstance(raw, bytes):
        raw = raw.decode("utf-8")
    return json.loads(raw, object_pairs_hook=unique, parse_float=reject, parse_constant=reject)


def natural(n):
    return type(n) is int and n >= 0


def usage_ok(value):
    return value == USAGE and all(natural(n) for n in value.values())


def pieces(attempt, choice, tool):
    """A distinct marker at each tick. Concatenated arguments are a JSON object."""
    stem = f"{attempt[-32:]}:{choice}:{tool}:广州:"
    marks = [stem + str(i) for i in range(N)]
    if tool is None:
        return marks
    return [('{"parts":[' if i == 0 else ',') + '"' + mark + '"'
            + (']}' if i == N - 1 else '') for i, mark in enumerate(marks)]


def planned(case):
    require(set(case) == {"attempt", "offer_us", "lanes"} and natural(case["offer_us"]))
    require(re.fullmatch(r"chatcmpl-coreqa-[0-9a-f]{32}", case["attempt"]))
    lanes = {}
    require(type(case["lanes"]) is list and case["lanes"])
    for c, t in case["lanes"]:
        require(natural(c) and (t is None or natural(t)) and (c, t) not in lanes)
        lanes[c, t] = pieces(case["attempt"], c, t)
    return lanes


class Stream:
    """One (choice, text or tool index) with cumulative UTF-8 byte boundaries."""

    def __init__(self, parts):
        fragments = [p.encode() for p in parts]
        self.expected = b"".join(fragments)
        self.ends = list(accumulate(map(len, fragments)))
        self.offset = 0
        self.first = None
        self.reached = []

    def add(self, value, at, generated):
        require(type(value) is str and value, "invalid-delta")
        data = value.encode()
        require(self.expected.startswith(data, self.offset), "content-mismatch")
        if self.first is None:
            self.first = at
        self.offset += len(data)
        # Even a partial prefix of the next marker must not arrive before release.
        last = bisect_right(self.ends, self.offset - 1)
        require(at >= generated[last], "early-data")
        while len(self.reached) < N and self.ends[len(self.reached)] <= self.offset:
            self.reached.append(at)


def observe(trace, streams, generated, offer, result, *, source=False):
    require(set(trace) == {"attempt", "status", "complete", "events", "eof_us"})
    require(trace["status"] == 200, "http-failure")
    events = trace["events"]
    require(type(events) is list and events, "incomplete")
    choices = {c for c, _ in streams}
    finished = set()
    usage = False
    previous = offer
    for i, (at, event, payload) in enumerate(events):
        require(natural(at) and at >= previous, "bad-clock")
        previous = at
        require(type(payload) is str and len(payload.encode()) <= 65536)
        require(event in ("", "message", "error"), "invalid-event")
        if event == "error" and not payload:
            raise Failure("protocol-error")
        if payload == "[DONE]":
            require(event != "error", "protocol-error")
            require(i == len(events) - 1 and finished == choices and usage, "bad-terminal")
            require(trace["complete"] is True, "incomplete")
            require(natural(trace["eof_us"]) and trace["eof_us"] >= at, "bad-eof")
            result["done_us"] = at - offer
            result["eof_us"] = trace["eof_us"] - offer
            return
        body = decode(payload)
        require(type(body) is dict)
        if (source and usage_ok(body.get("usage"))
                and body.get("id", trace["attempt"]) == trace["attempt"]):
            result["upstream_usage"] = body["usage"]
        require(event != "error" and body.get("error") is None, "protocol-error")
        if source:
            require(body.keys() <= {"id", "choices", "usage"}, "unexpected-event")
        require(body["id"] == trace["attempt"], "attempt-mismatch")
        require(type(body["choices"]) is list and not usage, "unexpected-event")
        for item in body["choices"]:
            if source:
                require(item.keys() <= {"index", "delta", "finish_reason"}, "bad-choice")
            c = item["index"]
            require(natural(c) and c in choices and c not in finished, "bad-choice")
            delta = item["delta"]
            require(type(delta) is dict and delta.keys() <= {"role", "content", "tool_calls"},
                    "unexpected-delta")
            require(delta.get("role") in (None, "assistant"), "bad-role")
            content = delta.get("content")
            if content not in (None, ""):
                require((c, None) in streams, "unexpected-text")
                streams[c, None].add(content, at, generated)
            calls = delta.get("tool_calls", [])
            require(type(calls) is list)
            for call in calls:
                t = call["index"]
                require(natural(t) and (c, t) in streams, "bad-tool")
                require(call.get("id", f"call-{c}-{t}") == f"call-{c}-{t}", "bad-tool-id")
                require(call.get("type", "function") == "function", "bad-tool-type")
                function = call.get("function", {})
                if source:
                    require(call.keys() <= {"index", "id", "type", "function"}
                            and function.keys() <= {"name", "arguments"}, "bad-tool")
                require(function.get("name", "sample") == "sample", "bad-tool-name")
                args = function.get("arguments")
                if args not in (None, ""):
                    streams[c, t].add(args, at, generated)
            if item.get("finish_reason") is not None:
                reason = "tool_calls" if any(x == c and t is not None for x, t in streams) else "stop"
                require(item["finish_reason"] == reason and at >= generated[N], "bad-finish")
                require(all(len(s.reached) == N for (x, _), s in streams.items() if x == c),
                        "incomplete")
                finished.add(c)
        if body.get("usage") is not None:
            require(finished == choices and usage_ok(body["usage"]), "bad-usage")
            usage = True
    raise Failure("missing-done")


def evaluate(case, source, client, period):
    lanes = planned(case)
    streams = {key: Stream(parts) for key, parts in lanes.items()}
    offer = case["offer_us"]
    scheduled = [offer + (i + 1) * period for i in range(N + 1)]
    row = {"attempt": case["attempt"], "verdict": "invalid-source", "upstream_usage": None}
    if source is None:
        row["verdict"] = "missing-source"
        return row
    # The synthetic sender records all generated events before any hold.
    # Do not infer its terminal outcome from the client or planned usage.
    upstream = {}
    try:
        events = source["events"]
        generated = [event[0] for event in events[:N + 1]]
        require(all(natural(a) for a in generated), "bad-clock")
        emitted = {key: Stream(parts) for key, parts in lanes.items()}
        observe(source, emitted, generated, offer, upstream, source=True)
        require(len(events) == N + 2 and all(s.reached == generated[:N] for s in emitted.values()),
                "bad-ticks")
    except (KeyError, IndexError, TypeError, AttributeError, ValueError, RecursionError) as exc:
        if isinstance(exc, Failure):
            row["verdict"] = "source-" + str(exc)
        return row
    finally:
        row["upstream_usage"] = upstream.get("upstream_usage")
    if (any(not 0 <= a - s <= period // 4 for s, a in zip(scheduled, generated))
            or upstream["eof_us"] > (N + 1) * period + period // 4):
        row["verdict"] = "source-jitter"
        return row
    if client is None:
        row["verdict"] = "missing-client"
        return row
    limits = [min(a + period * 5 // 8, s + period * 3 // 4)
              for a, s in zip(generated, scheduled)]
    try:
        observe(client, streams, generated, offer, row)
        require(row["done_us"] >= upstream["done_us"], "early-done")
    except (KeyError, TypeError, AttributeError, ValueError, RecursionError) as exc:
        row["verdict"] = str(exc) if isinstance(exc, Failure) else "invalid-client"
        return row
    row["lanes"] = [
        {"choice": c, "tool": t, "first_us": stream.first - offer,
         "reached_us": [a - offer for a in stream.reached],
         "late_ticks": [i for i, a in enumerate(stream.reached) if a > limits[i]]}
        for (c, t), stream in streams.items()
    ]
    if row["done_us"] + offer > limits[N] or row["eof_us"] > 9 * period:
        row["verdict"] = "deadline"
    elif any(lane["late_ticks"] for lane in row["lanes"]):
        row["verdict"] = "late-output"
    else:
        row["verdict"] = "ok"
    return row


def index(rows):
    require(type(rows) is list)
    result = {}
    for row in rows:
        require(type(row) is dict and type(row["attempt"]) is str and row["attempt"] not in result)
        result[row["attempt"]] = row
    return result


def check(plan, source, client):
    require(set(plan) == {"schema", "revision", "period_us", "cases"} and plan["schema"] == SCHEMA)
    require(re.fullmatch(r"[0-9a-f]{40}", plan["revision"]))
    period = plan["period_us"]
    require(natural(period) and period >= 8 and period % 8 == 0)
    cases, sources, clients = map(index, (plan["cases"], source, client))
    require(cases and sources.keys() <= cases.keys() and clients.keys() <= cases.keys())
    rows = [evaluate(case, sources.get(k), clients.get(k), period) for k, case in cases.items()]
    return {"revision": plan["revision"], "offered": len(rows), "attempts": rows,
            "cadence_ok": all(row["verdict"] == "ok" for row in rows),
            "local_settlement": "not-checked", "capacity_claim": False}


def digest(data):
    return hashlib.sha256(data).hexdigest()


def verify(directory, plan_sha, observer_sha, manifest_sha):
    # The pre-run pins must not be derived from the close-time bundle.
    require(digest(Path(__file__).read_bytes()) == observer_sha)
    plan = (directory / "plan.json").read_bytes()
    require(digest(plan) == plan_sha)
    manifest = (directory / "manifest.json").read_bytes()
    require(digest(manifest) == manifest_sha)
    hashes = decode(manifest)
    require(set(hashes) == {"plan.json", "cadence.py", "source.json", "client.json"})
    require(hashes["plan.json"] == plan_sha and hashes["cadence.py"] == observer_sha)
    captures = []
    for name in ("source.json", "client.json"):
        raw = (directory / name).read_bytes()
        require(digest(raw) == hashes[name])
        captures.append(raw)
    report = check(decode(plan), *map(decode, captures))
    report.update(plan_sha256=plan_sha, observer_sha256=observer_sha, manifest_sha256=manifest_sha)
    return report


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    parser.add_argument("--plan-sha256", required=True)
    parser.add_argument("--observer-sha256", required=True)
    parser.add_argument("--manifest-sha256", required=True)
    args = parser.parse_args()
    try:
        report = verify(args.directory, args.plan_sha256, args.observer_sha256, args.manifest_sha256)
    except (OSError, ValueError, KeyError, TypeError, RecursionError, AttributeError):
        parser.exit(2, "Invalid cadence evidence or digest mismatch\n")
    print(json.dumps(report, sort_keys=True))
    raise SystemExit(0 if report["cadence_ok"] else 1)
