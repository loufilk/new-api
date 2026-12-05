#!/usr/bin/env python3
"""Offline same-condition comparison; never interprets HTTP success as settlement."""
import argparse
import json
import pathlib

from gates import evidence_findings
from preflight import verify_build, verify_version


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
            status = json.loads((root / name).read_text())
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


def compare(baseline, candidate):
    def read(root, name):
        return json.loads((root / name).read_text())
    a, b = read(baseline, "preflight.json"), read(candidate, "preflight.json")
    left, right = read(baseline, "result.json"), read(candidate, "result.json")
    mismatches = []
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
    for key in ("rpm", "control_rpm", "plateau_seconds", "stream_seconds", "long_every", "planned", "max_inflight", "max_schedule_lag_ms"):
        if left["arrivals"][key] != right["arrivals"][key]:
            mismatches.append("load." + key)
    legs = {}
    for label, root, provenance, record in (("baseline", baseline, a, left), ("candidate", candidate, b, right)):
        arrivals, ledger = record["arrivals"], record["reconciliation"]
        reasons = provenance_findings(root, provenance, record) + evidence_findings(root, record)
        if ledger["mismatch_count"] or ledger["unresolved_count"]:
            reasons.append("ledger discrepancy or unresolved state")
        legs[label] = {"binary_source_commit": record["binary_source_commit"],
                       "blocking_findings": reasons, "arrivals": arrivals,
                       "groups": record["groups"], "reconciliation": ledger,
                       "resources": record["resources"]}
    return {"same_recorded_conditions": not mismatches, "condition_mismatches": mismatches,
            "legs": legs,
            "limitations": "Sequential same-host runs are not causal proof. Compare storage/CPU curves and repeated order. This is not a production approval or a 10k concurrency result."}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("baseline", type=pathlib.Path)
    parser.add_argument("candidate", type=pathlib.Path)
    args = parser.parse_args()
    try:
        result = compare(args.baseline, args.candidate)
        print(json.dumps(result, indent=2))
        return 0 if result["same_recorded_conditions"] and all(not leg["blocking_findings"] for leg in result["legs"].values()) else 1
    except (OSError, KeyError, TypeError, ValueError) as exc:
        print(json.dumps({"accepted": False, "error": str(exc)}))
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
