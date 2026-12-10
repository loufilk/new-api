#!/usr/bin/env python3
"""Offline same-condition comparison; never interprets HTTP success as settlement."""
import argparse
import json
import pathlib
import re

from gates import (FORMAL_PROFILE, FORMAL_PROFILE_NAME, cohort_deltas, cohort_evidence,
                   evidence_findings, formal_profile_findings, formal_timing_findings)
from preflight import verify_build, verify_version
from reconcile import captured_accounting_mode, read_rows, strict_json
from metrics import latency_evidence


FORMAL_RUNTIME = {"gateway_gomaxprocs": "4", "sql_pool_open": "50", "sql_pool_idle": "20",
                  "pg_max_connections": "100", "redis_appendfsync": "everysec", "memory_cache": "true",
                  "global_api_rpm": "12000", "log_db": "shared", "mock_delay_ms": "20", "replicas": "1",
                  "shadow_sink": "disabled", "reservation_mode": "off"}
FORMAL_HARNESS_FILES = {"ops/qa/core-upgrade/" + name for name in (
    "compare.py", "gates.py", "harness.py", "load_clock.py", "redis_pause.py", "metrics.py", "preflight.py", "price_oracle.py", "reconcile.py", "run.sh", "sample.py", "seed.go", "summarize.py")}
FORMAL_BASELINE_REVISION = "a20c3cddc26056d37b5430a70f44a64901cab283"
LOAD_CONDITIONS = ("rpm", "control_rpm", "plateau_seconds", "stream_seconds", "long_every",
                   "planned", "max_inflight", "max_schedule_lag_ms")


def formal_leg_findings(root, provenance):
    """Validate formal raw evidence; the caller also checks A/B equivalence."""
    reasons = []
    try:
        raw = strict_json((root / "client.summary.json").read_text())
        profile_problems = formal_profile_findings(raw)
        reasons.extend(profile_problems)
        hashes = provenance.get("harness_sha256")
        if (type(provenance.get("harness_revision")) is not str
                or not re.fullmatch(r"[0-9a-f]{40}", provenance["harness_revision"])
                or type(hashes) is not dict or not FORMAL_HARNESS_FILES <= hashes.keys()
                or any(type(digest) is not str or not re.fullmatch(r"[0-9a-f]{64}", digest) for digest in hashes.values())):
            reasons.append("formal profile requires full harness SHA and executable-source hash manifest")
        runtime = {}
        for item in (root / "runtime-config.txt").read_text().split():
            key, value = item.split("=", 1)
            if not key or not value or key in runtime:
                raise ValueError("invalid captured runtime settings")
            runtime[key] = value
        if captured_accounting_mode(root) == "speed_first":
            reasons.append("speed_first accounting is diagnostic-only, not formal qualification")
        if any(runtime.get(key) != expected for key, expected in FORMAL_RUNTIME.items()):
            reasons.append("captured runtime settings differ from the fixed formal profile")
        pg = (root / "pg-settings.txt").read_text().splitlines()
        if (len(pg) != 5 or not re.fullmatch(r"18\.6(?:\s.*)?", pg[0].strip())
                or [value.strip() for value in pg[1:]] != ["on", "on", "on", "100"]
                or not re.search(r"\bv=8\.8\.0(?:\s|$)", provenance["redis"])):
            reasons.append("formal profile requires captured PG 18.6 durability and Redis 8.8.0")
        if not profile_problems:
            reasons.extend(formal_timing_findings(read_rows(root, "client.jsonl"), read_rows(root, "upstream.jsonl")))
    except (OSError, AttributeError, KeyError, TypeError, ValueError, OverflowError):
        reasons.append("missing or invalid raw formal profile evidence")
    return reasons


def provenance_findings(root, preflight, record):
    """Bind reported metrics to this leg, not just two mutually similar files."""
    errors = []
    try:
        harness = preflight["harness_revision"]
        binary = preflight["binaries"]["QA_BINARY"]
        if record["source_commit"] != harness or (root / "source-commit.txt").read_text().strip() != harness:
            errors.append("result harness revision differs from preflight")
        if record["binary_source_commit"] != binary["revision"] or (root / "binary-source-commit.txt").read_text().strip() != binary["revision"]:
            errors.append("result binary revision differs from preflight")
        for label, item in preflight["binaries"].items():
            build = "\n".join("\tbuild\t" + k + "=" + v for k, v in item["build_settings"].items())
            verify_build(build, item["revision"])
            if label != "QA_SEED":
                verify_version(item["version"], item["version"], item["revision"])
        if preflight["binaries"]["QA_SEED"]["revision"] != harness:
            errors.append("seed revision differs from common harness")
        for name, expected in (("status.json", binary), ("bootstrap-status.json", preflight["binaries"].get("QA_BOOTSTRAP", binary))):
            status = strict_json((root / name).read_text())
            if status.get("success") is not True:
                errors.append(name + " is not successful")
            verify_version(status["data"]["version"], expected["version"], expected["revision"])
        verify_version((root / "binary-version.txt").read_text(), binary["version"], binary["revision"])
        kind = "upgrade" if "QA_BOOTSTRAP" in preflight["binaries"] else "fresh-seeded"
        if record["run_kind"] != kind:
            errors.append("run kind disagrees with bootstrap provenance")
    except (OSError, KeyError, TypeError, ValueError) as exc:
        errors.append("incomplete or inconsistent provenance: " + str(exc))
    return errors


def compare(baseline, candidate, *, formal=False, baseline_sha=None, candidate_sha=None):
    def read(root, name):
        return strict_json((root / name).read_text())
    a, b = read(baseline, "preflight.json"), read(candidate, "preflight.json")
    left, right = read(baseline, "result.json"), read(candidate, "result.json")
    mismatches = []
    if formal:
        # Two copies of the same capture do not qualify an upgrade. Pin the
        # intended binaries out of band instead of letting evidence choose them.
        raw_left = read(baseline, "client.summary.json")
        raw_right = read(candidate, "client.summary.json")
        if baseline.samefile(candidate) or raw_left.get("run") == raw_right.get("run"):
            mismatches.append("formal requires two independent evidence runs")
        # Compare wire-backed identities, not file names or JSON formatting.
        # Each leg separately proves its IDs against raw mock/ledger evidence.
        left_clients, right_clients = (read_rows(root, "client.jsonl") for root in (baseline, candidate))
        for key in ("request_id", "upstream_attempt_id"):
            left_ids = {row[key] for row in left_clients if type(row.get(key)) is str}
            if any(type(row.get(key)) is str and row[key] in left_ids for row in right_clients):
                mismatches.append("formal reuses raw capture identity: " + key)
        observed = [leg["binaries"]["QA_BINARY"] for leg in (a, b)]
        requested = (baseline_sha, candidate_sha)
        if (any(type(sha) is not str or not re.fullmatch(r"[0-9a-f]{40}", sha) for sha in requested)
                or requested[0] == requested[1]):
            mismatches.append("formal requires distinct explicitly pinned baseline and candidate source SHAs")
        elif any(binary["revision"] != sha for binary, sha in zip(observed, requested)):
            mismatches.append("formal binary revisions differ from explicitly pinned baseline and candidate SHAs")
        if baseline_sha != FORMAL_BASELINE_REVISION or observed[0]["revision"] != FORMAL_BASELINE_REVISION:
            mismatches.append("formal baseline is not the locked CORE production source revision")
        digests = [binary["sha256"] for binary in observed]
        if (any(type(sha) is not str or not re.fullmatch(r"[0-9a-f]{64}", sha) for sha in digests)
                or digests[0] == digests[1]):
            mismatches.append("formal requires two distinct captured executable digests")
    for key in ("harness_revision", "harness_sha256", "postgres", "redis", "go"):
        if a[key] != b[key]:
            mismatches.append(key)
    for key in ("revision", "sha256", "build_settings"):
        if a["binaries"]["QA_SEED"][key] != b["binaries"]["QA_SEED"][key]:
            mismatches.append("seed." + key)
    for key in ("GOOS", "GOARCH", "CGO_ENABLED"):
        if a["binaries"]["QA_BINARY"]["build_settings"].get(key) != b["binaries"]["QA_BINARY"]["build_settings"].get(key):
            mismatches.append("binary." + key)
    if ("QA_BOOTSTRAP" in a["binaries"]) != ("QA_BOOTSTRAP" in b["binaries"]):
        mismatches.append("bootstrap presence")
    elif "QA_BOOTSTRAP" in a["binaries"]:
        for key in ("revision", "sha256", "build_settings"):
            if a["binaries"]["QA_BOOTSTRAP"][key] != b["binaries"]["QA_BOOTSTRAP"][key]:
                mismatches.append("bootstrap." + key)
    for name in ("runtime-config.txt", "pg-settings.txt", "fixture-contract.json", "pricing-options-before.jsonl", "pricing-options-after.jsonl"):
        if (baseline / name).read_text() != (candidate / name).read_text():
            mismatches.append(name)
    for key in LOAD_CONDITIONS:
        if left["arrivals"][key] != right["arrivals"][key]:
            mismatches.append("load." + key)
    legs, cohort_conditions, accounting_modes = {}, {}, {}
    for label, root, provenance, record in (("baseline", baseline, a, left), ("candidate", candidate, b, right)):
        arrivals, ledger = record["arrivals"], record["reconciliation"]
        reasons = provenance_findings(root, provenance, record) + evidence_findings(root, record)
        try:
            # Pre-mode archives came from the strict-only QA harness. They
            # cannot be relabelled speed; new declarations are cross-checked.
            mode = captured_accounting_mode(root) or "strict"
            accounting_modes[label] = mode
            if mode == "speed_first" and "QA_BOOTSTRAP" in provenance["binaries"]:
                reasons.append("speed_first diagnostic requires a fresh binary without bootstrap")
        except (OSError, TypeError, ValueError):
            reasons.append("missing or invalid comparison accounting mode")
        if formal:
            reasons += formal_leg_findings(root, provenance)
            if record.get("run_kind") != "fresh-seeded":
                reasons.append("upgrade smoke is not a fresh-seeded formal capacity leg")
        if ledger["mismatch_count"] or ledger["unresolved_count"]:
            reasons.append("ledger discrepancy or unresolved state")
        cohorts, raw_metrics = None, None
        try:
            captured = read(root, "client.summary.json")
            cohorts = cohort_evidence(captured, read_rows(root, "client.jsonl"))
            cohort_conditions[label] = {key: captured.get(key) for key in LOAD_CONDITIONS}
        except (OSError, KeyError, TypeError, ValueError, OverflowError) as exc:
            reasons.append("invalid raw cohort evidence: " + str(exc))
        try:
            raw_metrics = latency_evidence(read(root, "client.summary.json"),
                                           read_rows(root, "client.jsonl"), read_rows(root, "upstream.jsonl"))
        except (OSError, KeyError, TypeError, ValueError, OverflowError) as exc:
            reasons.append("invalid raw latency evidence: " + str(exc))
        legs[label] = {"binary_source_commit": record["binary_source_commit"],
                       "blocking_findings": reasons, "arrivals": arrivals,
                       "accounting_mode": accounting_modes.get(label),
                       "groups": record["groups"], "cohorts_from_raw_first_attempts": cohorts,
                       "latency_from_raw_first_attempts": raw_metrics,
                       "legacy_groups_are_unverified_producer_summaries": True,
                       "reconciliation": ledger,
                       "resources": record["resources"]}
    if len(cohort_conditions) == 2:
        for key in LOAD_CONDITIONS:
            if cohort_conditions["baseline"][key] != cohort_conditions["candidate"][key] and "load." + key not in mismatches:
                mismatches.append("raw_load." + key)
    if len(accounting_modes) != 2 or accounting_modes["baseline"] != accounting_modes["candidate"]:
        mismatches.append("accounting_mode")
    comparison_passed = not mismatches and all(not leg["blocking_findings"] for leg in legs.values())
    # Never publish speed deltas for evidence whose per-ID proof failed.
    deltas = None if mismatches or ("speed_first" in accounting_modes.values() and not comparison_passed) else cohort_deltas(legs["baseline"]["cohorts_from_raw_first_attempts"],
                                                  legs["candidate"]["cohorts_from_raw_first_attempts"])
    return {"mode": "formal" if formal else "diagnostic", "formal_profile": FORMAL_PROFILE_NAME,
            "formal_profile_required": dict(FORMAL_PROFILE),
            "formal_pinned_sources": {"baseline": baseline_sha, "candidate": candidate_sha} if formal else None,
            "formal_qualification_passed": formal and comparison_passed,
            "qualification_status": ("formal_profile_passed" if comparison_passed else "formal_profile_failed")
                if formal else "diagnostic_only_not_qualification",
            "same_recorded_conditions": not mismatches, "condition_mismatches": mismatches,
            "legs": legs,
            "cohort_delta_candidate_minus_baseline": deltas,
            "cohort_interpretation": "Descriptive first-attempt counts and scheduled-denominator percentage-point changes. Deltas require both cohort tables and matching recorded conditions. No per-cohort SLO is asserted; aggregate acceptance does not prove an unaffected control account. Legacy groups are producer summaries, not this independently recomputed breakdown.",
            "limitations": "Sequential same-host runs are not causal proof. Compare storage/CPU curves and repeated order. This is not a production approval or a 10k concurrency result."}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("baseline", type=pathlib.Path)
    parser.add_argument("candidate", type=pathlib.Path)
    parser.add_argument("--formal", action="store_true", help="require the fixed 3000/60 RPM, 30-minute qualification profile")
    parser.add_argument("--baseline-sha", help="full exact baseline binary source SHA (required for formal)")
    parser.add_argument("--candidate-sha", help="full exact candidate binary source SHA (required for formal)")
    args = parser.parse_args()
    try:
        result = compare(args.baseline, args.candidate, formal=args.formal,
                         baseline_sha=args.baseline_sha, candidate_sha=args.candidate_sha)
        print(json.dumps(result, indent=2))
        if args.formal:
            return 0 if result["formal_qualification_passed"] else 1
        return 0 if result["same_recorded_conditions"] and all(not leg["blocking_findings"] for leg in result["legs"].values()) else 1
    except (OSError, AttributeError, KeyError, TypeError, ValueError):
        print(json.dumps({"mode": "formal" if args.formal else "diagnostic", "formal_qualification_passed": False,
                          "error": "missing or invalid comparison evidence"}))
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
