"""Deterministic synthetic instrument tests, not a benchmark."""
import json
import tempfile
import unittest
from pathlib import Path

import cadence as qa

A = "chatcmpl-coreqa-" + "a" * 32
B = "chatcmpl-coreqa-" + "b" * 32
PERIOD = 64_000
OFFER = 1_000_000


def fixture(attempt=A):
    lanes = [[0, None], [1, 0], [1, 1]]
    case = {"attempt": attempt, "offer_us": OFFER, "lanes": lanes}
    plan = {"schema": qa.SCHEMA, "revision": "d" * 40, "period_us": PERIOD, "cases": [case]}
    ticks = [OFFER + (i + 1) * PERIOD for i in range(8)]
    parts = [qa.pieces(attempt, c, t) for c, t in lanes]
    emitted = []
    for i, at in enumerate(ticks[:-1]):
        choices = [
            {"index": 0, "delta": {"content": parts[0][i]}},
            {"index": 1, "delta": {"tool_calls": [
                {"index": t, "id": f"call-1-{t}", "type": "function",
                 "function": {"name": "sample", "arguments": parts[t + 1][i]}} for t in (0, 1)]}},
        ]
        emitted.append([at, "", json.dumps({"id": attempt, "choices": choices})])
    terminal = {"id": attempt, "usage": qa.USAGE, "choices": [
        {"index": 0, "delta": {}, "finish_reason": "stop"},
        {"index": 1, "delta": {}, "finish_reason": "tool_calls"}]}
    emitted.append([ticks[-1], "", json.dumps(terminal)])
    emitted.append([ticks[-1] + 1, "", "[DONE]"])
    source = {"attempt": attempt, "status": 200, "complete": True,
              "events": emitted, "eof_us": ticks[-1] + 2}
    events = []

    def send(at, choices, **extra):
        body = {"id": attempt, "choices": choices, **extra}
        events.append([at, "message", json.dumps(body)])

    send(OFFER, [{"index": 0, "delta": {"role": "assistant", "content": ""}},
                 {"index": 1, "delta": {"tool_calls": [
                     {"index": t, "id": f"call-1-{t}", "function": {"name": "sample", "arguments": ""}}
                     for t in (0, 1)]}}])
    for i, at in enumerate(ticks[:-1]):
        for delay, cut in ((1, slice(0, -3)), (2, slice(-3, None))):
            send(at + delay, [
                {"index": 1, "delta": {"tool_calls": [
                    {"index": t, "function": {"arguments": parts[t + 1][i][cut]}} for t in (1, 0)]}},
                {"index": 0, "delta": {"content": parts[0][i][cut]}}])
    send(ticks[-1], [{"index": 0, "delta": {}, "finish_reason": "stop"},
                     {"index": 1, "delta": {}, "finish_reason": "tool_calls"}])
    send(ticks[-1] + 1, [], usage=qa.USAGE)
    events.append([ticks[-1] + 2, "", "[DONE]"])
    client = {"attempt": attempt, "status": 200, "complete": True,
              "events": events, "eof_us": ticks[-1] + 3}
    return plan, [source], [client]


class CadenceTest(unittest.TestCase):
    def setUp(self):
        self.plan, self.source, self.client = fixture()
        self.events = self.client[0]["events"]

    def report(self):
        return qa.check(self.plan, self.source, self.client)

    def row(self):
        return self.report()["attempts"][0]

    def test_fragmented_interleaved_tools(self):
        row = self.row()
        self.assertEqual(row["verdict"], "ok")
        self.assertEqual(len(row["lanes"]), 3)
        for lane in row["lanes"]:
            self.assertEqual(lane["first_us"], PERIOD + 1)
            self.assertEqual(lane["reached_us"], [i * PERIOD + 2 for i in range(1, 8)])
        for tool in (0, 1):
            parts = qa.pieces(A, 1, tool)
            self.assertEqual(len(json.loads("".join(parts))["parts"]), 7)

    def test_coalesced_text_span(self):
        # Two ticks coalesced in text only; the two tools remain paced.
        bodies = [json.loads(event[2]) for event in self.events[1:5]]
        text = "".join(body["choices"][1]["delta"].pop("content") for body in bodies)
        bodies[-1]["choices"][1]["delta"]["content"] = text
        for event, body in zip(self.events[1:5], bodies):
            event[2] = json.dumps(body)
        row = self.row()
        self.assertEqual(row["verdict"], "late-output")
        self.assertEqual([lane["late_ticks"] for lane in row["lanes"]], [[0], [], []])

    def test_tail_hold_even_if_first_and_done_match(self):
        normal = self.row()
        for event in self.events[3:-3]:
            event[0] = self.events[-3][0]
        held = self.row()
        self.assertEqual(normal["done_us"], held["done_us"])
        for a, b in zip(normal["lanes"], held["lanes"]):
            self.assertEqual(a["first_us"], b["first_us"])
            self.assertEqual(b["late_ticks"], list(range(1, 7)))

    def test_both_bounds_inclusive(self):
        for i in range(7):
            for skew in (0, PERIOD // 8, PERIOD // 4):
                for d in (-1, 0, 1):
                    with self.subTest(i=i, skew=skew, delta=d):
                        plan, src, cli = fixture()
                        tick = src[0]["events"][i][0]
                        src[0]["events"][i][0] += skew
                        at = tick + min(PERIOD * 3 // 4, skew + PERIOD * 5 // 8) + d
                        for event in cli[0]["events"][1 + 2*i:3 + 2*i]:
                            event[0] = at
                        self.assertEqual(qa.check(plan, src, cli)["cadence_ok"], d <= 0)

    def test_early_partial_then_source_miss(self):
        self.source[0]["events"][1][0] += 2
        self.assertEqual(self.row()["verdict"], "early-data")
        self.source[0]["events"][1][0] += PERIOD // 4
        self.assertEqual(self.row()["verdict"], "source-jitter")

    def test_source_failure_despite_clean_client(self):
        failure = {"error": {"type": "api_error"}, "choices": [], "usage": qa.USAGE}
        for n in (0, 7):
            with self.subTest(prior_ticks=n):
                plan, src, cli = fixture()
                emitted = src[0]["events"]
                emitted[n:] = [[emitted[n][0], "message", json.dumps(failure)]]
                report = qa.check(plan, src, cli)
                self.assertFalse(report["cadence_ok"])
                self.assertEqual(report["attempts"][0]["verdict"], "source-protocol-error")
                self.assertEqual(report["attempts"][0]["upstream_usage"], qa.USAGE)
                self.assertEqual(report["local_settlement"], "not-checked")

    def test_no_inferred_source_success(self):
        for change in (
            lambda s: s.pop("status"), lambda s: s.update(status=503),
            lambda s: s.update(complete=False), lambda s: s.pop("eof_us"),
            lambda s: s["events"].pop(), lambda s: s["events"].pop(-2),
            lambda s: s["events"].append(s["events"][-1]),
            lambda s: s["events"][0].clear(),
            lambda s: s["events"][-2].__setitem__(1, "error"),
            lambda s: s["events"][-2].__setitem__(2, '{"choices":[]}'),
            lambda s: s.update(error="discarded upstream error"),
        ):
            plan, src, cli = fixture()
            change(src[0])
            self.assertFalse(qa.check(plan, src, cli)["cadence_ok"])
        self.source[0]["events"][-1][0] += 2
        self.source[0]["eof_us"] += 2
        self.assertEqual(self.row()["verdict"], "early-done")

    def test_no_source_still_counts_every_offer(self):
        plan, _, cli = fixture(B)
        self.plan["cases"].extend(plan["cases"])
        self.client.extend(cli)
        report = self.report()
        self.assertEqual(report["offered"], 2)
        self.assertEqual([a["verdict"] for a in report["attempts"]], ["ok", "missing-source"])
        self.assertFalse(report["cadence_ok"])

    def test_200_terminal_failure_is_not_success_or_a_local_charge(self):
        error = {"error": {"type": "api_error"}, "choices": [], "usage": qa.USAGE}
        self.events[-3:] = [[self.events[-3][0], "message", json.dumps(error)]]
        self.assertEqual(self.row()["verdict"], "protocol-error")
        self.assertEqual(self.row()["upstream_usage"], qa.USAGE)
        self.assertEqual(self.report()["local_settlement"], "not-checked")

    def test_attempts_must_match_one_to_one(self):
        plan, src, cli = fixture(B)
        self.plan["cases"].extend(plan["cases"])
        self.source.extend(src)
        self.assertEqual(self.report()["offered"], 2)
        self.assertEqual(self.report()["attempts"][1]["verdict"], "missing-client")
        self.assertFalse(self.report()["cadence_ok"])
        self.client.extend(cli)
        self.client.reverse()
        self.assertTrue(self.report()["cadence_ok"])
        self.client[0]["events"][3][2] = self.events[3][2]
        self.assertEqual(self.report()["attempts"][1]["verdict"], "attempt-mismatch")
        self.client.append(self.client[0])
        with self.assertRaises(ValueError):
            self.report()

    def test_bad_terminal_or_content(self):
        for change in (
            lambda e: e.pop(), lambda e: e.append(e[-1]), lambda e: e.pop(3),
            lambda e: e.pop(-2), lambda e: e[4].__setitem__(1, "error"),
            lambda e: e[-3].__setitem__(2, e[-3][2].replace("tool_calls", "stop")),
            lambda e: e[0].__setitem__(2, e[0][2].replace("call-1-0", "call-1-1")),
            lambda e: e[3].__setitem__(2, '{"id":"a","id":"b"}'),
        ):
            plan, src, cli = fixture()
            change(cli[0]["events"])
            self.assertFalse(qa.check(plan, src, cli)["cadence_ok"])
        self.client[0]["eof_us"] = OFFER + 9 * PERIOD + 1
        self.assertEqual(self.row()["verdict"], "deadline")

    def test_external_pins_and_each_artifact(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            hashes = {"cadence.py": qa.digest(Path(qa.__file__).read_bytes())}
            for name, data in zip(("plan.json", "source.json", "client.json"), fixture()):
                raw = json.dumps(data).encode()
                (root / name).write_bytes(raw)
                hashes[name] = qa.digest(raw)
            manifest = json.dumps(hashes).encode()
            (root / "manifest.json").write_bytes(manifest)
            pins = (hashes["plan.json"], hashes["cadence.py"], qa.digest(manifest))
            self.assertTrue(qa.verify(root, *pins)["cadence_ok"])
            for i in range(len(pins)):
                wrong = list(pins)
                wrong[i] = "0" * 64
                with self.assertRaises(qa.Failure):
                    qa.verify(root, *wrong)
            for path in root.iterdir():
                original = path.read_bytes()
                path.write_bytes(original + b" ")
                with self.assertRaises(ValueError):
                    qa.verify(root, *pins)
                path.write_bytes(original)

    def test_pre_run_pins_checked_before_opening_captures(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            plan = json.dumps(self.plan).encode()
            (root / "plan.json").write_bytes(plan)
            observer = qa.digest(Path(qa.__file__).read_bytes())
            hashes = {"plan.json": qa.digest(plan), "cadence.py": observer,
                      "source.json": "1" * 64, "client.json": "2" * 64}
            # Neither capture exists. Reading one would raise FileNotFoundError.
            for key in ("plan.json", "cadence.py"):
                manifest = json.dumps({**hashes, key: "0" * 64}).encode()
                (root / "manifest.json").write_bytes(manifest)
                with self.assertRaises(qa.Failure):
                    qa.verify(root, qa.digest(plan), observer, qa.digest(manifest))


if __name__ == "__main__":
    unittest.main()
