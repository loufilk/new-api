"""Shared offline gate for the declared first-attempt load window."""
import math
import collections
import json
import pathlib
import re

from reconcile import ATTEMPT, REQUEST, SCHEMA, read_rows, reconcile, strict_json, time_ms, valid_id
from redis_pause import validate_load_fault_evidence


FORMAL_PROFILE = {"rpm": 3000, "control_rpm": 60, "plateau_seconds": 1800,
                  "stream_seconds": 120, "long_every": 10, "planned": 91800,
                  "max_inflight": 2500, "max_schedule_lag_ms": 500}
FORMAL_PROFILE_NAME = "core-3000-hot-60-control-30m-v1"
STANDARD_LOAD_PROFILE = "standard-v1"
CONTROL_ONLY_LOAD_PROFILE = "control-only-diagnostic-v1"
CHAT_ENDPOINT = "/v1/chat/completions"
RETRY_COUNT_SCOPE = "explicit_driver_retry_loop_only"


def formal_profile_findings(arrivals):
    """Formal values are fixed, not supplied by the tested leg or operator."""
    if type(arrivals) is not dict:
        return ["missing formal arrival profile"]
    found = [f"formal profile requires {key}={value}" for key, value in FORMAL_PROFILE.items()
             if type(arrivals.get(key)) is not int or arrivals[key] != value]
    if arrivals.get("load_profile", STANDARD_LOAD_PROFILE) != STANDARD_LOAD_PROFILE:
        found.append("formal qualification requires the standard load profile")
    if arrivals.get("endpoint", CHAT_ENDPOINT) != CHAT_ENDPOINT:
        found.append("formal qualification covers Chat Completions only")
    duration = arrivals.get("arrival_seconds")
    window = FORMAL_PROFILE["plateau_seconds"]
    lag_seconds = FORMAL_PROFILE["max_schedule_lag_ms"] / 1000
    if not time_ms(duration) or not window <= duration <= window + lag_seconds:
        found.append("observed arrival window does not cover the fixed 30-minute schedule within its lag budget")
    return found


def formal_timing_findings(clients, upstream):
    """Cross-check actual starts and wire-bound SSE lifetime, not CLI flags."""
    mock_attempts = {(u.get("fixture_id"), u.get("upstream_attempt_id")): u for u in upstream}
    long_successes = 0
    invalid_starts = 0
    invalid_streams = 0
    lag_budget = FORMAL_PROFILE["max_schedule_lag_ms"]
    arrival_end = FORMAL_PROFILE["plateau_seconds"] * 1000 + lag_budget
    min_stream_ms = FORMAL_PROFILE["stream_seconds"] * 1000
    for c in clients:
        scheduled, started, lag = (c.get(key) for key in ("scheduled_ms", "started_ms", "schedule_lag_ms"))
        if (not all(time_ms(v) for v in (scheduled, started, lag)) or lag > lag_budget
                or started < scheduled - .01 or started > min(arrival_end, scheduled + lag_budget + .01)
                or started - scheduled + .01 < lag):
            invalid_starts += 1
        if c.get("stream") is not True or c.get("outcome") != "success":
            continue
        long_successes += 1
        u = mock_attempts.get((c.get("fixture_id"), c.get("upstream_attempt_id")), {})
        durations = (c.get("duration_ms"), u.get("duration_ms"))
        if (u.get("terminal") is not True or not valid_id(c.get("upstream_attempt_id"), ATTEMPT)
                or any(not time_ms(value) or value < min_stream_ms for value in durations)):
            invalid_streams += 1
    found = []
    if invalid_starts:
        found.append("raw launches do not fit the formal open-loop clock and lag budget")
    if long_successes == 0 or invalid_streams:
        found.append("successful assigned SSE requests lack bound client and mock 120-second completion evidence")
    return found


def schedule_counts(arrivals):
    """Match each independent open-loop schedule, not floor(sum of rates)."""
    if type(arrivals) is not dict:
        raise ValueError("invalid schedule object")
    seconds = arrivals.get("plateau_seconds")
    hot, control = arrivals.get("rpm"), arrivals.get("control_rpm")
    if type(seconds) is not int or seconds <= 0 or type(hot) is not int or type(control) is not int or control < 0:
        raise ValueError("invalid integer rate or scheduled duration")
    profile = arrivals.get("load_profile", STANDARD_LOAD_PROFILE)
    counts = {"hot": hot * seconds // 60, "control": control * seconds // 60}
    if profile == CONTROL_ONLY_LOAD_PROFILE:
        if hot != 0 or counts["control"] <= 0:
            raise ValueError("control-only requires zero hot RPM and a nonempty control schedule")
    elif profile != STANDARD_LOAD_PROFILE or hot <= 0:
        raise ValueError("invalid load profile or hot RPM")
    return counts


COHORT_NAMES = ("control", "hot_short", "hot_sse")
COHORT_OUTCOMES = ("success", "gateway_reject", "stream_failure", "client_error", "generator_unsent")


def check_first_attempt_transport(row, gateway_ids, upstream_ids):
    """Accept only well-formed, unique transport witnesses within a run."""
    rid = row.get("request_id")
    if rid is not None:
        if not valid_id(rid, REQUEST) or rid in gateway_ids:
            raise ValueError("invalid or duplicate gateway request identity")
        gateway_ids.add(rid)
    upstream_id = row.get("upstream_attempt_id")
    if upstream_id is not None:
        if not valid_id(upstream_id, ATTEMPT) or upstream_id in upstream_ids:
            raise ValueError("invalid or duplicate echoed upstream attempt identity")
        upstream_ids.add(upstream_id)
    if row["outcome"] == "generator_unsent" and (rid is not None or upstream_id is not None):
        raise ValueError("unissued request carries transport evidence")
    if (row["outcome"] == "success" and
            (rid is None or upstream_id is None or type(row.get("status")) is not int or row["status"] != 200
             or row.get("terminal") is not True)):
        raise ValueError("raw success lacks request identity or terminal HTTP success")


def cohort_evidence(arrivals, clients):
    """Recount disjoint scheduled cohorts from raw first attempts, not summaries.

    This is disclosure, not an additional success/latency threshold. Missing
    scheduled rows remain missing; they are never filled in as successful or
    silently removed from the denominator. Invalid/duplicate identities raise
    rather than manufacturing a meaningful-looking cohort breakdown.
    """
    counts = schedule_counts(arrivals)
    every, run = arrivals.get("long_every"), arrivals.get("run")
    if type(every) is not int or every <= 0 or type(run) is not str or not re.fullmatch(r"[0-9a-f]{12}", run):
        raise ValueError("invalid cohort schedule or run")
    if type(clients) is not list:
        raise ValueError("missing raw cohort clients")
    long_count = (counts["hot"] + every - 1) // every
    planned = {"control": counts["control"], "hot_short": counts["hot"] - long_count, "hot_sse": long_count}
    groups = {name: {"scheduled": planned[name], "observed": 0, "started": 0,
                     "first_success": 0, "first_reject": 0, "first_failure": 0,
                     "generator_unsent": 0, "missing": planned[name],
                     "outcomes": dict.fromkeys(COHORT_OUTCOMES, 0)} for name in COHORT_NAMES}
    seen, gateway_ids, upstream_ids = set(), set(), set()
    for row in clients:
        if type(row) is not dict:
            raise ValueError("invalid raw cohort row")
        parts, who = str(row.get("fixture_id", "")).split(":"), row.get("account")
        if (len(parts) != 5 or parts[:2] != ["coreqa", run] or who not in counts or parts[2] != who
                or not re.fullmatch(r"0|[1-9][0-9]*", parts[4])):
            raise ValueError("invalid raw cohort identity")
        index = int(parts[4])
        if index >= counts[who] or (who, index) in seen:
            raise ValueError("duplicate or out-of-range cohort schedule index")
        seen.add((who, index))
        long = who == "hot" and index % every == 0
        if (parts[3] != ("long" if long else "short") or type(row.get("stream")) is not bool or row["stream"] != long
                or type(row.get("attempt")) is not int or row["attempt"] != 1):
            raise ValueError("invalid cohort assignment or repeated attempt")
        scheduled = row.get("scheduled_ms")
        rate = arrivals["rpm"] if who == "hot" else arrivals["control_rpm"]
        if not time_ms(scheduled) or not math.isclose(scheduled, index * 60000 / rate, rel_tol=0, abs_tol=.01):
            raise ValueError("invalid cohort launch schedule")
        outcome = row.get("outcome")
        if type(outcome) is not str or outcome not in COHORT_OUTCOMES:
            raise ValueError("invalid cohort first outcome")
        check_first_attempt_transport(row, gateway_ids, upstream_ids)
        started = row.get("started_ms")
        if outcome == "generator_unsent":
            if started is not None:
                raise ValueError("unsent cohort row carries a launch witness")
        elif not time_ms(started) or started < scheduled - .01:
            raise ValueError("cohort launch lacks its first-attempt clock")
        name = "control" if who == "control" else "hot_sse" if long else "hot_short"
        group = groups[name]
        group["observed"] += 1
        group["missing"] -= 1
        group["outcomes"][outcome] += 1
        if outcome == "generator_unsent":
            group["generator_unsent"] += 1
        else:
            group["started"] += 1
            key = "first_success" if outcome == "success" else "first_reject" if outcome == "gateway_reject" else "first_failure"
            group[key] += 1
    for group in groups.values():
        group["first_success_percent_of_scheduled"] = (group["first_success"] * 100 / group["scheduled"]
                                                         if group["scheduled"] else None)
    return groups


def cohort_deltas(baseline, candidate):
    """Candidate minus baseline: absolute counts and percentage points, not gain."""
    if baseline is None or candidate is None:
        return None
    metrics = ("scheduled", "observed", "started", "first_success", "first_reject", "first_failure", "generator_unsent", "missing")
    result = {}
    for name in COHORT_NAMES:
        left, right = baseline[name], candidate[name]
        result[name] = {key: right[key] - left[key] for key in metrics}
        result[name]["outcomes"] = {key: right["outcomes"][key] - left["outcomes"][key] for key in COHORT_OUTCOMES}
        a, b = (group["first_success_percent_of_scheduled"] for group in (left, right))
        result[name]["first_success_percentage_points"] = b - a if a is not None and b is not None else None
    return result


def formal_cohort_findings(arrivals, clients):
    """A large hot cohort must not conceal starvation of control or SSE traffic."""
    try:
        cohorts = cohort_evidence(arrivals, clients)
    except (KeyError, TypeError, ValueError) as error:
        return ["invalid raw cohort evidence: " + str(error)]
    return [name + " has fewer than 99 percent first-attempt successes"
            for name, group in cohorts.items()
            if group["scheduled"] <= 0 or group["first_success"] * 100 < group["scheduled"] * 99]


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
        counts = schedule_counts(arrivals)
        if planned != sum(counts.values()):
            reasons.append("planned count differs from independent schedules")
        declared = arrivals.get("planned_by_account")
        explicit = "load_profile" in arrivals
        if explicit or "planned_by_account" in arrivals:
            if (type(declared) is not dict or declared.keys() != counts.keys()
                    or any(type(declared[k]) is not int or declared[k] != v for k, v in counts.items())):
                reasons.append("planned account counts differ from independent schedules")
        if (explicit or "endpoint" in arrivals) and arrivals.get("endpoint") != CHAT_ENDPOINT:
            reasons.append("load receipt does not identify Chat Completions")
        if ((explicit or "retry_count_scope" in arrivals)
                and arrivals.get("retry_count_scope") != RETRY_COUNT_SCOPE):
            reasons.append("load receipt does not identify the explicit-driver retry scope")
        for metric in ("transport_retries", "settlement_replays"):
            if (explicit and metric not in arrivals) or arrivals.get(metric) is not None:
                reasons.append("load receipt must mark " + metric + " unmeasured")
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
        reasons.append("explicit driver retry evidence is missing or nonzero")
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
        seen, gateway_ids, upstream_ids, observed = set(), set(), set(), collections.Counter()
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
            if type(outcome) is not str or outcome not in COHORT_OUTCOMES:
                raise ValueError("invalid raw outcome")
            observed[outcome] += 1
            check_first_attempt_transport(row, gateway_ids, upstream_ids)
        if dict(observed) != arrivals.get("outcomes"):
            reasons.append("summary outcomes differ from raw first attempts")
        if len(seen) != expected:
            reasons.append("raw schedule coverage is incomplete")
        for key, number in (("evidence_schema", SCHEMA), ("clients", len(clients)),
                            ("paired_first_timings", observed["success"]), ("success_checked", observed["success"]),
                            ("undispatched_rejects_checked", observed["gateway_reject"])):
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
        summary = strict_json((root / "client.summary.json").read_text())
        clients = read_rows(root, "client.jsonl")
        ledger = strict_json((root / "reconciliation.json").read_text())
        recomputed = reconcile(root)
        reasons = raw_findings(summary, clients, ledger)
        if any((root / name).exists() for name in ("faults-plan.json", "faults-result.json", "faults.jsonl")):
            plan = strict_json((root / "faults-plan.json").read_text())
            clock = strict_json((root / "load-clock.json").read_text()) if plan.get("mode") != "off" else None
            reasons += validate_load_fault_evidence(plan, strict_json((root / "faults-result.json").read_text()),
                                                    read_rows(root, "faults.jsonl"), clock, summary, clients,
                                                    read_rows(root, "upstream.jsonl"))
        if (root / "roles-status.json").exists():
            roles = strict_json((root / "roles-status.json").read_text())
            if any(type(roles.get(key)) is not int or roles[key] != 0 for key in ("gateway_exit", "worker_exit", "admin_exit")):
                reasons.append("one or more process roles failed to drain")
        reasons += [reason for reason in raw_findings(summary, clients, recomputed) if reason not in reasons]
        if (root / "drain-status.txt").read_text().splitlines() != [
                "pre_shutdown=quiet_before_shutdown", "load_exit=0", "gateway_exit=0", "export_exit=0", "gate=drained"]:
            reasons.append("drain and export were not confirmed")
        for file in ("unresolved-owners.jsonl", "pending-projection.jsonl"):
            if (root / file).read_text() != "":
                reasons.append("drain retains financial owners or pending projections")
        mock = strict_json((root / "mock-final.json").read_text())
        calls = recomputed["upstream_calls"]
        if (type(summary.get("active_after_drain")) is not int or summary["active_after_drain"] != 0
                or type(mock) is not dict or mock.get("kind") != "coreqa-mock-v1"
                or type(mock.get("pid")) is not int or mock["pid"] <= 0
                or any(type(mock.get(k)) is not int or mock[k] != v
                       for k, v in (("active", 0), ("received", calls), ("accepted", calls)))):
            reasons.append("client and mock drain counters disagree with raw dispatch evidence")
        if json.dumps(ledger, sort_keys=True, allow_nan=False) != json.dumps(recomputed, sort_keys=True, allow_nan=False):
            reasons.append("saved reconciliation differs from independently recomputed raw joins")
        for key, actual in (("arrivals", summary), ("reconciliation", ledger)):
            if json.dumps(record[key], sort_keys=True, allow_nan=False) != json.dumps(actual, sort_keys=True, allow_nan=False):
                reasons.append("reported " + key + " differs from raw evidence summary")
        return reasons
    except (OSError, KeyError, TypeError, ValueError, OverflowError):
        return ["missing or invalid raw offered-load evidence"]
