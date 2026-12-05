"""Shared offline gate for the declared first-attempt load window."""
import math
import collections
import json
import pathlib
import re


def schedule_counts(arrivals):
    """Match each independent open-loop schedule, not floor(sum of rates)."""
    seconds = arrivals.get("plateau_seconds")
    hot, control = arrivals.get("rpm"), arrivals.get("control_rpm")
    if type(seconds) is not int or seconds <= 0 or type(hot) is not int or hot <= 0 or type(control) is not int or control < 0:
        raise ValueError("invalid integer rate or scheduled duration")
    return {"hot": hot * seconds // 60, "control": control * seconds // 60}


def load_findings(arrivals):
    reasons = []
    if not isinstance(arrivals, dict):
        return ["missing offered-load evidence"]
    planned = arrivals.get("planned")
    outcomes = arrivals.get("outcomes")
    if type(planned) is not int or planned <= 0:
        return ["invalid planned request count"]
    if not isinstance(outcomes, dict) or any(type(n) is not int or n < 0 for n in outcomes.values()):
        return ["invalid outcome counters"]
    try:
        expected = sum(schedule_counts(arrivals).values())
        if planned != expected:
            reasons.append("planned count differs from independent schedules")
    except ValueError as exc:
        reasons.append(str(exc))
    if arrivals.get("interrupted") is not False:
        reasons.append("not a proven uninterrupted run")
    if sum(outcomes.values()) != planned or arrivals.get("unissued_after_stop", 0):
        reasons.append("incomplete offered-load evidence")
    if outcomes.get("generator_unsent", 0):
        reasons.append("load generator missed starts")
    if outcomes.get("success", 0) * 100 < planned * 99:
        reasons.append("fewer than 99 percent first-attempt successes")
    if type(arrivals.get("retry_count")) is not int or arrivals["retry_count"] != 0:
        reasons.append("retries or replays")
    durations = [arrivals.get(k) for k in ("arrival_seconds", "plateau_seconds")]
    if any(type(n) not in (int, float) or not math.isfinite(n) or n <= 0 for n in durations):
        reasons.append("missing or invalid arrival window")
    elif arrivals["arrival_seconds"] < arrivals["plateau_seconds"]:
        reasons.append("arrival window shorter than declared plateau")
    return reasons


def raw_findings(arrivals, clients, ledger):
    reasons = load_findings(arrivals)
    try:
        counts = schedule_counts(arrivals)
        expected = sum(counts.values())
        if not isinstance(clients, list) or not isinstance(ledger, dict):
            raise ValueError("missing raw clients or reconciliation")
        if len(clients) != expected:
            reasons.append("raw client count differs from configured schedules")
        if not re.fullmatch(r"[0-9a-f]{12}", arrivals.get("run", "")):
            raise ValueError("invalid run identity")
        long_every = arrivals.get("long_every")
        if type(long_every) is not int or long_every <= 0:
            raise ValueError("invalid stream distribution")
        seen, gateway_ids, observed = set(), set(), collections.Counter()
        allowed = {"success", "gateway_reject", "stream_failure", "client_error", "generator_unsent"}
        for row in clients:
            if not isinstance(row, dict):
                raise ValueError("invalid raw client record")
            who = row.get("account")
            parts = str(row.get("fixture_id", "")).split(":")
            if len(parts) != 5 or parts[0] != "coreqa" or parts[1] != arrivals["run"] or parts[2] != who or who not in counts:
                raise ValueError("raw fixture identity disagrees with run or account")
            if not re.fullmatch(r"0|[1-9][0-9]*", parts[4]):
                raise ValueError("invalid raw schedule index")
            index = int(parts[4])
            if index >= counts[who] or (who, index) in seen:
                raise ValueError("duplicate or out-of-range raw schedule index")
            seen.add((who, index))
            long = who == "hot" and index % long_every == 0
            if parts[3] != ("long" if long else "short") or type(row.get("stream")) is not bool or row["stream"] != long:
                raise ValueError("raw stream distribution disagrees with schedule")
            if type(row.get("attempt")) is not int or row["attempt"] != 1:
                raise ValueError("raw retry or replay detected")
            scheduled = row.get("scheduled_ms")
            rate = arrivals["rpm"] if who == "hot" else arrivals["control_rpm"]
            if type(scheduled) not in (float, int) or not math.isfinite(scheduled) or not math.isclose(scheduled, index * 60000 / rate, rel_tol=0, abs_tol=0.01):
                raise ValueError("raw scheduled time disagrees with open-loop configuration")
            outcome = row.get("outcome")
            if outcome not in allowed:
                raise ValueError("invalid raw outcome")
            observed[outcome] += 1
            rid = row.get("request_id")
            if rid is not None:
                if not isinstance(rid, str) or not rid or rid in gateway_ids:
                    raise ValueError("missing or duplicate gateway request identity")
                gateway_ids.add(rid)
            if outcome == "success" and (not rid or type(row.get("status")) is not int or row["status"] != 200 or row.get("terminal") is not True):
                raise ValueError("raw success lacks request identity or terminal HTTP success")
        if dict(observed) != arrivals.get("outcomes"):
            reasons.append("summary outcomes differ from raw first attempts")
        if len(seen) != expected:
            reasons.append("raw schedule coverage is incomplete")
        for key, number in (("clients", len(clients)), ("success_checked", observed["success"])):
            if type(ledger.get(key)) is not int or ledger[key] != number:
                reasons.append("reconciliation " + key + " differs from raw clients")
        for key in ("mismatch_count", "unresolved_count"):
            if type(ledger.get(key)) is not int or ledger[key] != 0:
                reasons.append("ledger discrepancy or unresolved state")
    except (ValueError, TypeError, KeyError) as exc:
        reasons.append("invalid raw offered-load evidence: " + str(exc))
    return reasons


def evidence_findings(root, record):
    try:
        root = pathlib.Path(root)
        summary = json.loads((root / "client.summary.json").read_text())
        clients = [json.loads(line) for line in (root / "client.jsonl").read_text().splitlines() if line]
        ledger = json.loads((root / "reconciliation.json").read_text())
        reasons = raw_findings(summary, clients, ledger)
        for key, actual in (("arrivals", summary), ("reconciliation", ledger)):
            if json.dumps(record[key], sort_keys=True, allow_nan=False) != json.dumps(actual, sort_keys=True, allow_nan=False):
                reasons.append("reported " + key + " differs from raw evidence summary")
        return reasons
    except (OSError, KeyError, TypeError, ValueError) as exc:
        return ["missing or invalid raw offered-load evidence: " + str(exc)]
