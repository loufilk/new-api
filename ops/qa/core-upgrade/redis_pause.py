#!/usr/bin/env python3
"""Pause only the runner's own Redis, resume it, and retain observed evidence."""
import argparse
import json
import math
import os
import pathlib
import signal
import socket
import time


def plan_times(raw, duration):
    values = [int(item) for item in raw.split(",")]
    if not values or values != sorted(set(values)) or any(value < 1 or value + 15 >= duration for value in values):
        raise ValueError("fault times must be unique, increasing and leave recovery time before arrivals end")
    return values


def owned_redis(pid, binary, parent):
    root = pathlib.Path("/proc") / str(pid)
    status = dict(line.split(":", 1) for line in (root / "status").read_text().splitlines() if ":" in line)
    if int(status["PPid"]) != parent or root.joinpath("exe").resolve() != pathlib.Path(binary).resolve():
        raise ValueError("fault target is not this runner's exact Redis executable and child")
    if "127.0.0.1:56562" not in root.joinpath("cmdline").read_bytes().replace(b"\0", b" ").decode():
        raise ValueError("fault target does not advertise the isolated loopback endpoint")


def validate_report(plan, result, events):
    if plan.get("mode") == "off":
        return [] if result == {"mode": "off", "completed": True} and events == [] else ["unexpected fault evidence in disabled mode"]
    if plan.get("mode") != "owned-redis-pause-v1" or result.get("completed") is not True:
        return ["Redis fault campaign did not complete"]
    schedules = plan.get("at_seconds")
    if (type(schedules) is not list or not schedules or result.get("completed_pauses") != len(schedules)
            or len(events) != 3 * len(schedules)):
        return ["Redis fault evidence count differs from its plan"]
    for index, scheduled in enumerate(schedules):
        stopped, resumed, recovered = events[index * 3:index * 3 + 3]
        if ([row.get("event") for row in (stopped, resumed, recovered)] != ["stopped", "resumed", "recovered"]
                or any(row.get("scheduled_seconds") != scheduled for row in (stopped, resumed, recovered))
                or any(type(row.get("elapsed_seconds")) not in (int, float) for row in (stopped, resumed, recovered))
                or any(not math.isfinite(row["elapsed_seconds"]) for row in (stopped, resumed, recovered))
                or stopped["elapsed_seconds"] < scheduled
                or resumed["elapsed_seconds"] - stopped["elapsed_seconds"] < 2.9
                or recovered["elapsed_seconds"] < resumed["elapsed_seconds"]
                or recovered.get("ping") != "PONG"):
            return ["Redis pause or recovery lacks its observed process and connection witness"]
    return []


def run(args):
    schedules = plan_times(args.at_seconds, args.duration)
    owned_redis(args.pid, args.binary, os.getppid())
    # pidfd pins the original child; a recycled numeric PID can never be signaled.
    descriptor = os.pidfd_open(args.pid)
    output = pathlib.Path(args.output)
    plan = {"mode": "owned-redis-pause-v1", "at_seconds": schedules, "pause_seconds": 3,
            "pid": args.pid, "binary": str(pathlib.Path(args.binary).resolve()), "duration": args.duration}
    output.joinpath("faults-plan.json").write_text(json.dumps(plan, indent=2))
    started = time.monotonic()
    events = []

    def record(event, scheduled, **extra):
        row = {"event": event, "scheduled_seconds": scheduled, "elapsed_seconds": time.monotonic() - started,
               "wall_seconds": time.time(), **extra}
        events.append(row)
        with output.joinpath("faults.jsonl").open("a") as stream:
            stream.write(json.dumps(row) + "\n")
            stream.flush()

    def interrupted(signum, frame):
        raise InterruptedError("fault campaign interrupted")

    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    try:
        for scheduled in schedules:
            while time.monotonic() - started < scheduled:
                time.sleep(max(0, min(.1, scheduled - (time.monotonic() - started))))
            signal.pidfd_send_signal(descriptor, signal.SIGSTOP)
            deadline = time.monotonic() + 1
            while True:
                state = pathlib.Path(f"/proc/{args.pid}/stat").read_text().rsplit(")", 1)[1].split()[0]
                if state in ("T", "t"):
                    break
                if time.monotonic() >= deadline:
                    raise RuntimeError("Redis did not enter its observed stopped state")
                time.sleep(.01)
            record("stopped", scheduled)
            time.sleep(3)
            signal.pidfd_send_signal(descriptor, signal.SIGCONT)
            record("resumed", scheduled)
            deadline = time.monotonic() + 10
            while True:
                try:
                    with socket.create_connection(("127.0.0.1", 56562), timeout=1) as connection:
                        connection.sendall(b"*1\r\n$4\r\nPING\r\n")
                        if connection.recv(32) != b"+PONG\r\n":
                            raise RuntimeError("unexpected Redis ping response")
                    record("recovered", scheduled, ping="PONG")
                    break
                except (OSError, RuntimeError):
                    if time.monotonic() >= deadline:
                        raise RuntimeError("Redis did not recover before its bounded deadline")
                    time.sleep(.1)
        result = {"mode": plan["mode"], "completed": True, "completed_pauses": len(schedules)}
        findings = validate_report(plan, result, events)
        if findings:
            raise RuntimeError("; ".join(findings))
        output.joinpath("faults-result.json").write_text(json.dumps(result, indent=2))
    finally:
        # Also executed on cancellation or evidence failures, before runner cleanup.
        try:
            signal.pidfd_send_signal(descriptor, signal.SIGCONT)
        except ProcessLookupError:
            pass
        os.close(descriptor)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--pid", type=int, required=True)
    parser.add_argument("--binary", required=True)
    parser.add_argument("--output", required=True)
    parser.add_argument("--duration", type=int, required=True)
    parser.add_argument("--at-seconds", required=True)
    run(parser.parse_args())
