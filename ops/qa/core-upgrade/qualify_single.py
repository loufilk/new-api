#!/usr/bin/env python3
"""Qualify one fixed 30-minute hot/control run without implying an A/B speedup."""
import argparse
import json
import pathlib
import re

from gates import evidence_findings, formal_profile_findings, formal_timing_findings
from preflight import verify_version
from reconcile import read_rows, strict_json


def qualify(root, revision):
    root = pathlib.Path(root)
    if not re.fullmatch(r"[0-9a-f]{40}", revision):
        raise ValueError("independently pinned full candidate SHA required")
    result = strict_json((root / "result.json").read_text())
    findings = evidence_findings(root, result)
    findings += formal_profile_findings(result["arrivals"])
    findings += formal_timing_findings(read_rows(root, "client.jsonl"), read_rows(root, "upstream.jsonl"))
    provenance = strict_json((root / "preflight.json").read_text())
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
    runtime = (root / "runtime-config.txt").read_text().split()
    if "reservation_mode=enforce" not in runtime:
        findings.append("integrated acceptance requires enforce input/output reservation")
    for row in read_rows(root, "usage.jsonl"):
        if row.get("type") != 2:
            continue
        metadata = strict_json(row["other"])
        reservation = metadata.get("admin_info", {}).get("output_reservation", {})
        if reservation.get("mode") != "enforce" or reservation.get("status") != "reserved":
            findings.append("a consume log lacks enforced final-wire reservation evidence")
            break
    return {"mode": "single-candidate-hot-control-30m", "source_sha": revision,
            "passed": not findings, "findings": findings, "arrivals": result["arrivals"],
            "reconciliation": result["reconciliation"], "groups": result["groups"],
            "resources": result["resources"], "faults": strict_json((root / "faults-result.json").read_text()), "roles": roles}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("evidence")
    parser.add_argument("--candidate-sha", required=True)
    args = parser.parse_args()
    try:
        report = qualify(args.evidence, args.candidate_sha)
    except (OSError, ValueError, TypeError, KeyError, OverflowError) as error:
        report = {"mode": "single-candidate-hot-control-30m", "passed": False, "findings": [str(error)]}
    print(json.dumps(report, indent=2, allow_nan=False))
    raise SystemExit(0 if report["passed"] else 3)
