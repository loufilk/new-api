"""Recompute arrival, transport and steady-state gates from the raw first attempts."""
from collections import Counter, defaultdict
import math

from common import ATTEMPT, MARKER, REQUEST, distribution, require, valid_number
from workload import USAGE, schedule_count

COHORTS = ("hot_short", "hot_sse", "control")


def cohort(row):
    return "control" if row["account"] == "control" else "hot_sse" if row["stream"] else "hot_short"


def slope(points):
    if len(points) < 2:
        return None
    xmean = sum(x for x, _ in points) / len(points)
    ymean = sum(y for _, y in points) / len(points)
    denominator = sum((x - xmean) ** 2 for x, _ in points)
    return sum((x - xmean) * (y - ymean) for x, y in points) / denominator * 60 if denominator else None


def verify_transport(clock, clients, mocks):
    require(clock.get("schema") == "funded-lanes-load-clock-v1", "missing original arrival clock")
    require(clock.get("counter") == "perf_counter", "unexpected scheduling clock")
    planned = {who: schedule_count(clock["rpm" if who == "hot" else "control_rpm"], clock["plateau_seconds"])
               for who in ("hot", "control")}
    require(planned == clock["planned"], "declared arrival count disagrees with exact schedule")
    by_marker, by_request, by_upstream = {}, {}, {}
    for row in clients:
        marker = row.get("fixture_id", "")
        match = MARKER.fullmatch(marker)
        require(match and match[1] == clock["fixture_id"] and match[2] == clock["run"], "foreign load marker")
        who, number = match[3], int(match[5])
        require(marker not in by_marker and number < planned[who] and row.get("attempt") == 1,
                "duplicate, replayed or unscheduled client attempt")
        long = who == "hot" and number % clock["long_every"] == 0
        require(row["account"] == who and row["stream"] is long and match[4] == ("long" if long else "short"),
                "client cohort differs from schedule")
        due = number * 60000 / clock["rpm" if who == "hot" else "control_rpm"]
        require(valid_number(row["scheduled_ms"]) and abs(row["scheduled_ms"] - due) < .1,
                "client scheduled time differs from fixed arrivals")
        by_marker[marker] = row
        if row.get("request_id") is not None:
            rid = row["request_id"]
            require(REQUEST.fullmatch(rid) and rid not in by_request, "missing or duplicated original gateway ID")
            by_request[rid] = row
        if row.get("outcome") != "generator_unsent":
            require(all(valid_number(row.get(key)) for key in ("started_ms", "duration_ms", "schedule_lag_ms")),
                    "request lacks actual timing")
            require(abs(row["started_ms"] - row["scheduled_ms"] - row["schedule_lag_ms"]) < .1,
                    "actual arrival lag disagrees with schedule")
        if row.get("outcome") == "success":
            require(row.get("status") == 200 and row.get("terminal") is True and row.get("usage") == USAGE
                    and row.get("request_id") in by_request and valid_number(row.get("first_ms"))
                    and row["first_ms"] <= row["duration_ms"], "success lacks complete original Chat terminal")
            attempt = row.get("upstream_attempt_id", "")
            require(ATTEMPT.fullmatch(attempt) and attempt not in by_upstream, "missing or duplicate upstream attempt")
            by_upstream[attempt] = row
    require(len(by_marker) == sum(planned.values()), "arrival evidence omits scheduled requests")
    upstream, attempts_by_marker = {}, Counter()
    for row in mocks:
        marker, attempt = row.get("fixture_id"), row.get("upstream_attempt_id", "")
        require(marker in by_marker and ATTEMPT.fullmatch(attempt) and attempt not in upstream,
                "orphan or duplicate actual upstream attempt")
        require(row.get("usage") == USAGE and all(valid_number(row.get(key)) for key in ("first_ms", "duration_ms")),
                "mock has invalid token or duration evidence")
        require(row["first_ms"] <= row["duration_ms"], "mock first content occurs after completion")
        if row.get("stream") and row.get("terminal"):
            require(row["duration_ms"] >= clock["stream_seconds"] * 1000 - 10,
                    "long upstream stream was shortened")
        upstream[attempt] = row
        attempts_by_marker[marker] += 1
    require(all(count == 1 for count in attempts_by_marker.values()), "gateway retried an original fixture arrival")
    for attempt, row in by_upstream.items():
        mock = upstream.get(attempt)
        require(mock and mock["fixture_id"] == row["fixture_id"] and mock.get("terminal") is True,
                "successful client is not paired with its exact actual upstream terminal")
        require(row["duration_ms"] + 5 >= mock["duration_ms"], "client duration cannot contain its paired upstream")
    return by_marker, upstream


def evaluate(clock, clients, mocks, limits):
    by_marker, upstream = verify_transport(clock, clients, mocks)
    duration = clock["plateau_seconds"]
    window, warmup = limits["window_seconds"], limits["warmup_seconds"]
    require(type(window) is int and window >= 5 and type(warmup) is int and warmup >= clock["stream_seconds"],
            "steady windows must exclude the declared stream warmup")
    failures, groups, windows = [], {}, []
    for name in COHORTS:
        rows = [row for row in clients if cohort(row) == name]
        successes = [row for row in rows if row["outcome"] == "success"]
        first = [row["first_ms"] for row in successes]
        overhead = [row["duration_ms"] - upstream[row["upstream_attempt_id"]]["duration_ms"] for row in successes]
        late = [row for row in rows if row.get("schedule_lag_ms", 0) > clock["max_schedule_lag_ms"]]
        group = {"scheduled": len(rows), "first_success": len(successes), "outcomes": dict(Counter(row["outcome"] for row in rows)),
            "success_ratio": len(successes) / len(rows) if rows else 0, "first_ms": distribution(first),
            "terminal_overhead_ms": distribution(overhead), "schedule_lag_ms": distribution([row["schedule_lag_ms"] for row in rows]),
            "completed_during_arrivals": sum(row["started_ms"] + row["duration_ms"] <= duration * 1000 for row in successes),
            "completed_after_arrivals": sum(row["started_ms"] + row["duration_ms"] > duration * 1000 for row in successes)}
        if group["success_ratio"] < limits["min_first_success_ratio"]:
            failures.append(name + ":first_success_ratio")
        if late or any(row["outcome"] == "generator_unsent" for row in rows):
            failures.append(name + ":generator_could_not_keep_arrival_schedule")
        for field, maximum in (("first_ms", limits["max_first_p95_ms"][name]),
                               ("terminal_overhead_ms", limits["max_terminal_overhead_p95_ms"][name])):
            if group[field]["p95"] is None or group[field]["p95"] > maximum:
                failures.append(name + ":overall_" + field + "_p95")
        backlog_points = []
        steady = []
        for begin in range(0, duration, window):
            end = min(duration, begin + window)
            arrivals = [row for row in rows if begin * 1000 <= row["scheduled_ms"] < end * 1000]
            completions = [row for row in successes if begin * 1000 <= row["started_ms"] + row["duration_ms"] < end * 1000]
            started = [row for row in rows if row.get("started_ms", math.inf) < end * 1000]
            outstanding = sum(row["started_ms"] + row["duration_ms"] > end * 1000 for row in started)
            arrivals_good = [row for row in arrivals if row["outcome"] == "success"]
            item = {"cohort": name, "start_seconds": begin, "end_seconds": end, "scheduled": len(arrivals),
                "completed": len(completions), "completion_rpm": len(completions) * 60 / (end - begin),
                "outstanding_at_end": outstanding, "first_ms": distribution([row["first_ms"] for row in arrivals_good]),
                "terminal_overhead_ms": distribution([row["duration_ms"] - upstream[row["upstream_attempt_id"]]["duration_ms"] for row in arrivals_good])}
            windows.append(item)
            if begin >= warmup and end - begin == window:
                steady.append(item)
                backlog_points.append((end, outstanding))
                if not len(arrivals) or len(completions) / len(arrivals) < limits["min_steady_completion_ratio"]:
                    failures.append(name + ":steady_completion_deficit:" + str(begin))
                for field, maximum in (("first_ms", limits["max_first_p95_ms"][name]),
                                       ("terminal_overhead_ms", limits["max_terminal_overhead_p95_ms"][name])):
                    if item[field]["p95"] is None or item[field]["p95"] > maximum:
                        failures.append(name + ":steady_" + field + "_p95:" + str(begin))
        group["steady_windows"] = len(steady)
        group["steady_backlog_growth_per_minute"] = slope(backlog_points)
        if len(steady) < limits["min_steady_windows"]:
            failures.append(name + ":insufficient_steady_observation")
        growth = group["steady_backlog_growth_per_minute"]
        if growth is not None and growth > limits["max_backlog_growth_per_minute"][name]:
            failures.append(name + ":growing_steady_backlog")
        groups[name] = group
    return {"accepted": not failures, "failures": failures, "cohorts": groups, "windows": windows,
        "percentile_method": "nearest-rank; success durations plus independent all-arrival success/schedule gates",
        "first_ms_semantics": "SSE: first parsed content; Chat: complete parsed body",
        "terminal_overhead_semantics": "each client's duration minus its exact paired upstream duration"}
