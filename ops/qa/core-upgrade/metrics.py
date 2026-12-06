"""Descriptive latency/throughput from raw, wire-paired first attempts only."""
import math

from gates import cohort_evidence
from reconcile import ATTEMPT, unique_rows, valid_id, time_ms


def distribution(values):
    ordered = sorted(values)
    return {"samples": len(ordered), **{
        label: ordered[math.ceil(fraction * len(ordered)) - 1] if ordered else None
        for label, fraction in (("p50", .5), ("p95", .95), ("p99", .99))}}


def latency_evidence(arrivals, clients, upstream):
    """Never use producer summary percentiles or subtract different quantiles.

    Success-only durations are descriptive, not an all-arrival latency SLO.
    Financial correctness is checked separately by the raw ledger reconciler.
    """
    cohorts = cohort_evidence(arrivals, clients)
    mocks = unique_rows(upstream, "upstream_attempt_id", lambda x: valid_id(x, ATTEMPT))
    samples = {name: {"first_ms": [], "terminal_ms": [], "non_upstream_first_ms": [],
                      "completed_during_arrivals": 0} for name in ("all", *cohorts)}
    window = arrivals["plateau_seconds"]
    for row in clients:
        if row["outcome"] != "success":
            continue
        first, terminal, started = (row.get(k) for k in ("first_ms", "duration_ms", "started_ms"))
        mock = mocks.get(row["upstream_attempt_id"])
        if (not all(time_ms(value) for value in (first, terminal, started)) or first > terminal
                or mock is None or mock.get("fixture_id") != row["fixture_id"]
                or mock.get("terminal") is not True or not time_ms(mock.get("first_ms"))
                or not time_ms(mock.get("duration_ms")) or mock["first_ms"] > mock["duration_ms"]):
            raise ValueError("successful attempt lacks valid wire-paired latency evidence")
        # Different process-local durations may yield a negative residual.
        # Retain it and disclose the count; clipping would bias percentiles.
        residual = first - mock["first_ms"]
        name = "control" if row["account"] == "control" else "hot_sse" if row["stream"] else "hot_short"
        for group in (samples["all"], samples[name]):
            group["first_ms"].append(first)
            group["terminal_ms"].append(terminal)
            group["non_upstream_first_ms"].append(residual)
            if started + terminal <= window * 1000:
                group["completed_during_arrivals"] += 1
    result = {}
    for name, sample in samples.items():
        inputs = list(cohorts.values()) if name == "all" else [cohorts[name]]
        scheduled = sum(x["scheduled"] for x in inputs)
        successes = sum(x["first_success"] for x in inputs)
        result[name] = {
            "scheduled": scheduled,
            "first_success": successes,
            "not_success_or_missing": scheduled - successes,
            "first_ms": distribution(sample["first_ms"]),
            "terminal_ms": distribution(sample["terminal_ms"]),
            "non_upstream_first_ms": distribution(sample["non_upstream_first_ms"]),
            "negative_non_upstream_samples": sum(x < 0 for x in sample["non_upstream_first_ms"]),
            "completed_during_arrivals": sample["completed_during_arrivals"],
            "completion_rpm_during_arrivals": sample["completed_during_arrivals"] * 60 / window,
            "completed_after_arrivals": successes - sample["completed_during_arrivals"],
        }
    return {"percentile_method": "nearest-rank",
            "denominator": "first-attempt terminal HTTP successes with exact paired mock IDs; not all arrivals or settled-only",
            "arrival_window_seconds": window, "cohorts": result,
            "first_ms_semantics": "SSE: first parsed content event; buffered response: after full body read and JSON parse, not wire TTFB. Mixed cohorts are not a pure TTFT measure.",
            "limitations": "Residual is each request's client content-observation duration minus that same mock attempt's first-content duration. Negative samples are not clamped; the independent existing reconciliation gate still rejects inconsistent negative timing evidence. It includes network and observer scheduling, not a direct measurement of gateway CPU. Long-stream completions after the arrival window are excluded from in-window throughput, not failures. These metrics do not establish a latency SLO or actual concurrent request capacity."}
