#!/usr/bin/env python3
"""Pause only the runner's own Redis, resume it, and retain observed evidence."""
import argparse
import json
import os
import pathlib
import signal
import socket
import time

from load_clock import read_load_clock, validate_load_clock
from reconcile import ATTEMPT, time_ms, valid_id


FAULT_START_LAG_SECONDS = 1
FAULT_CLOCK_TOLERANCE_SECONDS = .02
FAULT_WALL_TOLERANCE_SECONDS = 1
TRAFFIC_WINDOW_SECONDS = 5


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
    if type(plan) is not dict or type(result) is not dict or type(events) is not list:
        return ["invalid Redis fault report"]
    if plan.get("mode") == "off":
        return [] if result == {"mode": "off", "completed": True} and events == [] else ["unexpected fault evidence in disabled mode"]
    if plan.get("mode") != "owned-redis-pause-v1" or result.get("mode") != plan["mode"] or result.get("completed") is not True:
        return ["Redis fault campaign did not complete"]
    try:
        clock = validate_load_clock(plan.get("load_clock"))
    except ValueError as error:
        return [str(error)]
    schedules = plan.get("at_seconds")
    duration = plan.get("duration")
    if (type(duration) is not int or duration != clock["plateau_seconds"] or plan.get("pause_seconds") != 3
            or type(plan.get("pid")) is not int or plan["pid"] <= 0
            or type(schedules) is not list or not schedules
            or any(type(value) is not int or value < 1 or value + 15 >= duration for value in schedules)
            or schedules != sorted(set(schedules))
            or type(result.get("completed_pauses")) is not int or result["completed_pauses"] != len(schedules)
            or result.get("load_run") != clock["run"]
            or len(events) != 3 * len(schedules)):
        return ["Redis fault evidence count differs from its plan"]
    last_recovered = -1
    for index, scheduled in enumerate(schedules):
        stopped, resumed, recovered = events[index * 3:index * 3 + 3]
        if (any(type(row) is not dict for row in (stopped, resumed, recovered))
                or [row.get("event") for row in (stopped, resumed, recovered)] != ["stopped", "resumed", "recovered"]
                or any(row.get("scheduled_seconds") != scheduled for row in (stopped, resumed, recovered))
                or any(type(row.get("pid")) is not int or row["pid"] != plan["pid"] for row in (stopped, resumed, recovered))
                or any(not time_ms(row.get(key)) for row in (stopped, resumed, recovered)
                       for key in ("elapsed_seconds", "counter_seconds", "wall_seconds"))
                or any(abs(row["counter_seconds"] - clock["started_counter"] - row["elapsed_seconds"]) > FAULT_CLOCK_TOLERANCE_SECONDS
                       or abs(row["wall_seconds"] - clock["started_wall"] - row["elapsed_seconds"]) > FAULT_WALL_TOLERANCE_SECONDS
                       for row in (stopped, resumed, recovered))
                or not scheduled <= stopped["elapsed_seconds"] <= scheduled + FAULT_START_LAG_SECONDS
                or stopped["elapsed_seconds"] <= last_recovered
                or not 2.9 <= resumed["elapsed_seconds"] - stopped["elapsed_seconds"] <= 4
                or not 0 <= recovered["elapsed_seconds"] - resumed["elapsed_seconds"] <= 11
                or recovered["elapsed_seconds"] >= duration
                or stopped.get("process_state") not in ("T", "t")
                or recovered.get("ping") != "PONG"):
            return ["Redis pause or recovery lacks its observed process and connection witness"]
        last_recovered = recovered["elapsed_seconds"]
    return []


def validate_load_fault_evidence(plan, result, events, clock, arrivals, clients, upstream):
    """Tie every pause to the driver's actual clock and original wire attempts."""
    findings = validate_report(plan, result, events)
    if findings or plan["mode"] == "off":
        return findings
    try:
        validate_load_clock(clock)
        if (clock != plan["load_clock"] or type(arrivals) is not dict or arrivals.get("load_clock") != clock
                or arrivals.get("run") != clock["run"] or arrivals.get("plateau_seconds") != clock["plateau_seconds"]):
            raise ValueError("Redis fault clock is not the observed load clock")
        attempts = {}
        for row in upstream:
            identity = row.get("upstream_attempt_id")
            if not valid_id(identity, ATTEMPT) or identity in attempts:
                raise ValueError("fault traffic has invalid or repeated upstream attempts")
            attempts[identity] = row
            if (not all(time_ms(row.get(key)) for key in ("start_counter", "start_wall", "duration_ms"))
                    or abs(row["start_wall"] - clock["started_wall"] - (row["start_counter"] - clock["started_counter"])) > FAULT_WALL_TOLERANCE_SECONDS):
                raise ValueError("upstream traffic lacks the shared clock witness")
        issued, completed = [], []
        for row in clients:
            if not str(row.get("fixture_id", "")).startswith("coreqa:" + clock["run"] + ":"):
                raise ValueError("fault traffic belongs to another load run")
            if row.get("outcome") == "generator_unsent":
                continue
            if (row.get("account") not in ("hot", "control")
                    or not all(time_ms(row.get(key)) for key in ("started_counter", "started_wall", "started_ms", "duration_ms"))
                    or abs(row["started_counter"] - clock["started_counter"] - row["started_ms"] / 1000) > FAULT_CLOCK_TOLERANCE_SECONDS
                    or abs(row["started_wall"] - clock["started_wall"] - row["started_ms"] / 1000) > FAULT_WALL_TOLERANCE_SECONDS):
                raise ValueError("client traffic lacks the actual shared launch clock")
            issued.append(row)
            if row.get("outcome") != "success":
                continue
            mock = attempts.get(row.get("upstream_attempt_id"))
            if (row.get("terminal") is not True or mock is None or mock.get("terminal") is not True
                    or mock.get("fixture_id") != row["fixture_id"]
                    or mock["start_counter"] < row["started_counter"]):
                raise ValueError("fault recovery lacks the original successful wire attempt")
            completed.append((row, mock))
        for index in range(len(plan["at_seconds"])):
            stopped, resumed, recovered = events[index * 3:index * 3 + 3]
            stop, resume, recovery = (row["counter_seconds"] for row in (stopped, resumed, recovered))
            for account in ("hot", "control"):
                if not any(row["account"] == account and stop <= row["started_counter"] < resume for row in issued):
                    raise ValueError("Redis pause did not overlap issued " + account + " traffic")
                for left, right, label in ((stop - TRAFFIC_WINDOW_SECONDS, stop, "before pause"),
                                           (recovery, recovery + TRAFFIC_WINDOW_SECONDS, "after recovery")):
                    if not any(row["account"] == account and row.get("stream") is False
                               and left <= row["started_counter"] <= mock["start_counter"] < right
                               and row["started_counter"] + row["duration_ms"] / 1000 < right
                               and mock["start_counter"] + mock["duration_ms"] / 1000 < right
                               for row, mock in completed):
                        raise ValueError("missing bound " + account + " terminal traffic " + label)
            if not any(row["account"] == "hot" and row.get("stream") is True
                       and row["started_counter"] <= mock["start_counter"] < stop
                       and mock["start_counter"] + mock["duration_ms"] / 1000 > resume
                       and row["started_counter"] + row["duration_ms"] / 1000 > resume
                       for row, mock in completed):
                raise ValueError("Redis pause lacks an original long stream spanning the interruption")
    except (ValueError, KeyError, TypeError, AttributeError) as error:
        return [str(error)]
    return []


def run(args):
    schedules = plan_times(args.at_seconds, args.duration)
    owned_redis(args.pid, args.binary, os.getppid())
    # pidfd pins the original child; a recycled numeric PID can never be signaled.
    descriptor = os.pidfd_open(args.pid)
    output = pathlib.Path(args.output)
    events = []

    def record(event, scheduled, **extra):
        counter = time.perf_counter()
        row = {"event": event, "scheduled_seconds": scheduled, "elapsed_seconds": counter - started,
               "counter_seconds": counter, "wall_seconds": time.time(), "pid": args.pid, **extra}
        events.append(row)
        with output.joinpath("faults.jsonl").open("a") as stream:
            stream.write(json.dumps(row) + "\n")
            stream.flush()

    def interrupted(signum, frame):
        raise InterruptedError("fault campaign interrupted")

    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    try:
        deadline = time.perf_counter() + 30
        while True:
            try:
                clock = read_load_clock(args.load_clock)
                break
            except FileNotFoundError:
                if time.perf_counter() >= deadline:
                    raise RuntimeError("actual load start was not published before the bounded deadline")
                time.sleep(.02)
        if clock["plateau_seconds"] != args.duration:
            raise ValueError("fault duration differs from the actual load clock")
        started = clock["started_counter"]
        plan = {"mode": "owned-redis-pause-v1", "at_seconds": schedules, "pause_seconds": 3,
                "pid": args.pid, "binary": str(pathlib.Path(args.binary).resolve()), "duration": args.duration,
                "load_clock": clock}
        output.joinpath("faults-plan.json").write_text(json.dumps(plan, indent=2))
        for scheduled in schedules:
            while time.perf_counter() - started < scheduled:
                time.sleep(max(0, min(.1, scheduled - (time.perf_counter() - started))))
            if time.perf_counter() - started > scheduled + FAULT_START_LAG_SECONDS:
                raise RuntimeError("Redis pause missed its actual load window")
            signal.pidfd_send_signal(descriptor, signal.SIGSTOP)
            deadline = time.monotonic() + 1
            while True:
                state = pathlib.Path(f"/proc/{args.pid}/stat").read_text().rsplit(")", 1)[1].split()[0]
                if state in ("T", "t"):
                    break
                if time.monotonic() >= deadline:
                    raise RuntimeError("Redis did not enter its observed stopped state")
                time.sleep(.01)
            record("stopped", scheduled, process_state=state)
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
        result = {"mode": plan["mode"], "completed": True, "completed_pauses": len(schedules), "load_run": clock["run"]}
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
    parser.add_argument("--load-clock", required=True)
    parser.add_argument("--duration", type=int, required=True)
    parser.add_argument("--at-seconds", required=True)
    run(parser.parse_args())
