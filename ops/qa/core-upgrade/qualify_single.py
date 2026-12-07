#!/usr/bin/env python3
"""Qualify one fixed 30-minute hot/control run without implying an A/B speedup."""
import argparse
from collections import Counter
import json
import pathlib
import re

from compare import FORMAL_HARNESS_FILES, FORMAL_RUNTIME, provenance_findings
from admission_evidence import admission_findings
from analytics_evidence import ANALYTICS_FILES, ANALYTICS_RUNTIME, analytics_findings
from ack_loss_evidence import ack_loss_findings
from account_cap_challenge import verify_challenge
from gates import (cohort_evidence, evidence_findings, formal_cohort_findings,
                   formal_profile_findings, formal_timing_findings)
from metrics import latency_evidence
from preflight import verify_version
from query_mode_evidence import CACHE_MODE, verify_mode
from reconcile import read_rows, strict_json
from summarize import summarize_pg_samples


def integrated_runtime_findings(root, provenance, query_mode="simple"):
    """Check the actual server and all captured role settings, not version claims."""
    findings = []
    runtime = {}
    for item in (root / "runtime-config.txt").read_text().split():
        key, value = item.split("=", 1)
        if not key or not value or key in runtime:
            raise ValueError("invalid captured runtime settings")
        runtime[key] = value
    expected = {**FORMAL_RUNTIME, **ANALYTICS_RUNTIME, "reservation_mode": "enforce", "core_profile": "core-v1",
                "account_cap": "1", "worker_pool_open": "10", "admin_pool_open": "10", "wallet_lock_sample_per_mille": "0",
                "account_admission_query_mode": query_mode}
    if query_mode not in ("simple", CACHE_MODE):
        raise ValueError("unknown independently pinned native query mode")
    if any(runtime.get(key) != value for key, value in expected.items()):
        findings.append("captured runtime settings differ from the integrated formal profile")
    if provenance.get("account_admission_query_mode", "simple") != query_mode:
        findings.append("preflight query mode differs from the independently pinned mode")
    if query_mode == CACHE_MODE:
        native_processes = []
        for role in ("gateway", "admin", "worker"):
            try:
                witnesses = read_rows(root, role + "-query-mode.jsonl")
                if not witnesses:
                    raise ValueError("missing actual process witness")
                log = (root / (role + ".log")).read_bytes()
                for witness in witnesses:
                    verify_mode(witness, query_mode, provenance["binaries"]["QA_BINARY"]["sha256"], log, role)
                native_processes.extend((w["role"], w["pid"], w["binary_sha256"]) for w in witnesses)
            except (OSError, ValueError, TypeError, KeyError) as error:
                findings.append(role + " native query mode: " + str(error))
        try:
            outbox = read_rows(root / "analytics", "core-processes.jsonl")
            if any(type(w.get("pid")) is not int or w["pid"] <= 0 for w in outbox):
                raise ValueError("invalid actual outbox process identity")
            if Counter(native_processes) != Counter((w["role"], w["pid"], w["sha256"]) for w in outbox):
                raise ValueError("native query witnesses differ from the actual outbox process multiset")
        except (OSError, ValueError, TypeError, KeyError) as error:
            findings.append("native query/outbox process binding: " + str(error))
    pg = (root / "pg-settings.txt").read_text().splitlines()
    if (len(pg) != 5 or not re.fullmatch(r"18\.6(?:\s.*)?", pg[0].strip())
            or [value.strip() for value in pg[1:]] != ["on", "on", "on", "100"]):
        findings.append("actual PostgreSQL server is not the fixed 18.6 durable profile")
    required = FORMAL_HARNESS_FILES | ANALYTICS_FILES | {"ops/qa/core-upgrade/" + name for name in
                                      ("load_clock.py", "redis_pause.py", "qualify_single.py", "roles_rehearsal.py", "admission_fixture.go", "admission_evidence.py", "admission_snapshot.sql", "account_cap_challenge.py", "ack_loss_evidence.py", "query_mode_evidence.py")}
    hashes = provenance.get("harness_sha256")
    if (type(hashes) is not dict or not required <= hashes.keys()
            or any(type(digest) is not str or not re.fullmatch(r"[0-9a-f]{64}", digest) for digest in hashes.values())):
        findings.append("integrated profile requires the complete harness source hash manifest")
    return findings


def qualify(root, revision, bootstrap_revision=None, account_cap_evidence=None, ack_loss_evidence=None, query_mode="simple"):
    root = pathlib.Path(root)
    if not re.fullmatch(r"[0-9a-f]{40}", revision):
        raise ValueError("independently pinned full candidate SHA required")
    result = strict_json((root / "result.json").read_text())
    findings = evidence_findings(root, result)
    findings += formal_profile_findings(result["arrivals"])
    clients, upstream = read_rows(root, "client.jsonl"), read_rows(root, "upstream.jsonl")
    findings += formal_timing_findings(clients, upstream)
    findings += formal_cohort_findings(result["arrivals"], clients)
    cohorts = latency = None
    try:
        cohorts = cohort_evidence(result["arrivals"], clients)
        latency = latency_evidence(result["arrivals"], clients, upstream)
    except (KeyError, TypeError, ValueError) as error:
        findings.append("invalid raw cohort or latency evidence: " + str(error))
    provenance = strict_json((root / "preflight.json").read_text())
    findings += provenance_findings(root, provenance, result)
    findings += integrated_runtime_findings(root, provenance, query_mode)
    if (type(bootstrap_revision) is not str or not re.fullmatch(r"[0-9a-f]{40}", bootstrap_revision)
            or provenance.get("binaries", {}).get("QA_BOOTSTRAP", {}).get("revision") != bootstrap_revision
            or (root / "bootstrap-source-commit.txt").read_text().strip() != bootstrap_revision):
        findings.append("upgrade evidence differs from the independently pinned deployed source")
    for name in ("source-commit.txt", "binary-source-commit.txt", "seed-source-commit.txt"):
        if (root / name).read_text().strip() != revision:
            findings.append(name + " differs from the independently pinned candidate")
    if provenance.get("harness_revision") != revision:
        findings.append("harness provenance differs from candidate")
    if not re.search(r"PostgreSQL\) 18\.6(?:\s|$)", provenance.get("postgres", "")):
        findings.append("PostgreSQL is not exactly 18.6")
    if not re.search(r"\bv=8\.8\.0(?:\s|$)", provenance.get("redis", "")):
        findings.append("Redis is not exactly 8.8.0")
    for name in ("QA_BINARY", "QA_SEED"):
        binary = provenance["binaries"][name]
        settings = binary["build_settings"]
        if binary["revision"] != revision or settings.get("vcs.revision") != revision or settings.get("vcs.modified") != "false":
            findings.append(name + " was not built from the clean pinned candidate")
        if name == "QA_BINARY":
            verify_version((root / "binary-version.txt").read_text(), binary["version"], revision)
    fault_plan = strict_json((root / "faults-plan.json").read_text())
    if fault_plan.get("mode") != "owned-redis-pause-v1" or fault_plan.get("at_seconds") != [600, 1200]:
        findings.append("fixed acceptance requires observed Redis interruptions at 600 and 1200 seconds")
    roles = strict_json((root / "roles-status.json").read_text())
    if roles.get("profile") != "core-v1" or type(roles.get("account_cap")) is not int or roles["account_cap"] != 1:
        findings.append("integrated acceptance requires separate core roles and live account admission")
    findings += admission_findings(root, provenance)
    analytical_findings, analytical_result = analytics_findings(root, provenance, formal=True)
    findings += analytical_findings
    ack_loss = None
    if ack_loss_evidence is None:
        findings.append("integrated analytics requires an independent same-candidate confirmed-INSERT lost-response component")
    else:
        component_findings, ack_loss = ack_loss_findings(ack_loss_evidence, revision, provenance["harness_tree"])
        findings += component_findings
    challenge = None
    if account_cap_evidence is None:
        findings.append("the integrated gate requires an independent same-candidate two-Key account-cap challenge")
    else:
        challenge_root = pathlib.Path(account_cap_evidence)
        challenge_findings = verify_challenge(challenge_root, revision, provenance["binaries"]["QA_BINARY"]["sha256"], query_mode)
        if not challenge_findings:
            context = strict_json((challenge_root / "context.json").read_text())
            config = strict_json((root / "admission-runtime.json").read_text())
            script_hash = provenance["harness_sha256"]["ops/qa/core-upgrade/account_cap_challenge.py"]
            if context.get("challenge_script_sha256") != script_hash:
                challenge_findings.append("challenge script differs from the integrated source manifest")
            if context.get("manifest", {}).get("system_identifier") == config.get("system_identifier"):
                challenge_findings.append("two-Key challenge must preserve its history in a separate owned PostgreSQL cluster")
        findings += ["account-cap challenge: " + item for item in challenge_findings]
        challenge = {"evidence": str(challenge_root), "passed": not challenge_findings,
                     "findings": challenge_findings}
    resources = read_rows(root, "resources.jsonl")
    return {"mode": "single-candidate-hot-control-30m", "source_sha": revision, "run_kind": result["run_kind"], "account_admission_query_mode": query_mode,
            "passed": not findings, "findings": findings, "arrivals": result["arrivals"],
            "reconciliation": result["reconciliation"], "cohorts_from_raw_first_attempts": cohorts,
            "latency_from_raw_first_attempts": latency,
            "resources": {"samples": len(resources), **summarize_pg_samples(resources)},
            "faults": strict_json((root / "faults-result.json").read_text()), "roles": roles,
            "account_cap_challenge": challenge, "analytics_from_raw": analytical_result, "ack_loss_component_from_raw": ack_loss}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("evidence")
    parser.add_argument("--candidate-sha", required=True)
    parser.add_argument("--bootstrap-sha", required=True)
    parser.add_argument("--account-cap-evidence", required=True)
    parser.add_argument("--ack-loss-evidence", required=True)
    parser.add_argument("--account-admission-query-mode", choices=("simple", CACHE_MODE), default="simple")
    args = parser.parse_args()
    try:
        report = qualify(args.evidence, args.candidate_sha, args.bootstrap_sha, args.account_cap_evidence, args.ack_loss_evidence, args.account_admission_query_mode)
    except (OSError, ValueError, TypeError, KeyError, OverflowError) as error:
        report = {"mode": "single-candidate-hot-control-30m", "passed": False, "findings": [str(error)]}
    print(json.dumps(report, indent=2, allow_nan=False))
    raise SystemExit(0 if report["passed"] else 3)
