#!/usr/bin/env python3
"""Bind the independent real-CH lost-response regression to one clean candidate.

This two-event component deliberately advances fixture leases. Natural expiry
and sustained full-app traffic are established separately by pg-ch-v1.
"""
import argparse
import collections
import fcntl
import ipaddress
import json
import os
import pathlib
import re
import subprocess

from analytics_evidence import digest, indexed, number
from preflight import build_settings, require, sha256, verify_build
from reconcile import strict_json

TEST = "TestProjectionExportRealPGClickHouseOutageAndLostResponseReplay"
PACKAGE = "github.com/QuantumNous/new-api/cmd/billing-projection-exporter"


def verify_ack_loss_raw(data):
    require(data["schema"] == "projection-ack-loss-v1" and data["controlled_fixture_leases"] is True,
            "component must explicitly disclose its controlled two-event leases")
    settings = strict_json(data["postgres_settings"])
    require(settings["server_version_num"] == "180006" and all(settings[key] == "on" for key in ("fsync", "synchronous_commit", "full_page_writes"))
            and ipaddress.ip_interface(settings["address"]) == ipaddress.ip_interface("127.0.0.1/32")
            and data["clickhouse_version"] == "26.11.12.3", "component did not use actual durable PG18.6 and ClickHouse26.11.12.3")
    phases = data["phases"]
    require(len(phases) == 3 and [phase["phase"] for phase in phases] == [0, 1, 2], "missing original outage/lost-response/replay phases")
    sources = [indexed([strict_json(row) for row in phase["pg_source"]], "component immutable source") for phase in phases]
    require(sources[0] == sources[1] == sources[2] and set(sources[0]) == {"recovery-a", "recovery-b"}, "component original source or local PG cursor was rewritten")
    expected = {}
    for key, event in sources[0].items():
        require(event["payload_hash"] == digest([event[field] for field in ("version", "request_id", "user_id", "token_id", "source", "actual_quota", "settled_at")])
                and event["delivered_at"] == 0 and event["actual_quota"] == 14 and event["version"] == 1
                and event["user_id"] == 7 and event["token_id"] == 9 and event["source"] == "wallet"
                and event["created_at"] == event["settled_at"] == 1764547501, "component private source hash/fixture differs")
        row = {field: event[field] for field in ("request_id", "user_id", "source", "actual_quota", "settled_at", "version")}
        row["namespace"] = "fixture"
        row["payload_hash"] = digest([row[field] for field in ("namespace", "request_id", "user_id", "source", "actual_quota", "settled_at", "version")])
        expected[key] = row
    for index, phase in enumerate(phases):
        parse = lambda field: [strict_json(line) for line in phase[field].splitlines() if line.strip()]
        raw, canonical = parse("billing_events"), parse("billing_events_current")
        require(not parse("billing_event_conflicts"), "component canonical conflicts were hidden")
        counts = collections.Counter()
        for row in raw:
            require(row["request_id"] in expected and row == expected[row["request_id"]], "component raw tuple/hash differs from the original source")
            counts[row["request_id"]] += 1
        wanted_counts = {} if index == 0 else {key: index for key in expected}
        require(dict(counts) == wanted_counts and indexed(canonical, "component canonical rows") == ({} if index == 0 else expected),
                "component did not preserve the exact zero/one/two raw copies and one canonical copy per original ID")
        deliveries = indexed([strict_json(row) for row in phase["pg_deliveries"]], "component delivery states")
        require(deliveries.keys() == expected.keys(), "component lost an original delivery")
        for key, row in deliveries.items():
            require(row["sink_id"] == "fixture" and row["payload_hash"] == sources[0][key]["payload_hash"]
                    and row["generation"] == index + 1 and row["failure_count"] == min(index + 1, 2), "component generation/source/failure history differs")
            if index < 2:
                require(row["delivered_at"] == 0 and row["failure_code"] == "insert_unconfirmed" and row["retry_after"] >= row["lease_until"] > 0,
                        "unconfirmed component INSERT was acknowledged")
            else:
                require(0 < number(row["delivered_at"], "component ACK") < number(row["lease_until"], "component ACK lease")
                        and row["failure_code"] == "" and row["retry_after"] == 0, "component replay lacks a valid final ACK")
    confirmations = data["confirmed_inserts"]
    require(len(confirmations) == 4, "missing full real ClickHouse confirmation cohort")
    seen, query_ids = collections.Counter(), set()
    for item in confirmations:
        query_id = item["requested_query_id"]
        require(type(query_id) is str and bool(query_id) and query_id not in query_ids and query_id == item["confirmed_query_id"]
                and item["status"] == 200 and item["phase"] in (1, 2) and item["reply_dropped"] is (item["phase"] == 1),
                "lost reply did not follow a unique actual successful ClickHouse query confirmation")
        query_ids.add(query_id)
        payload = strict_json(item["payload_jsonl"].strip())
        require(payload["request_id"] in expected and payload == expected[payload["request_id"]], "confirmed INSERT did not carry the original wire tuple")
        seen[(item["phase"], payload["request_id"])] += 1
    require(dict(seen) == {(phase, key): 1 for phase in (1, 2) for key in expected}, "confirmed lost-reply/replay cohorts differ")
    return {"original_ids": 2, "confirmed_inserts_with_dropped_response": 2, "identical_raw_replays": 2, "canonical_rows": 2,
            "controlled_fixture_leases": True}


def ack_loss_findings(directory, revision, tree=None):
    try:
        root = pathlib.Path(directory)
        proof = strict_json((root / "provenance.json").read_text())
        require(proof["source_before"] == proof["source_after"] and proof["source_before"]["revision"] == revision
                and proof["source_before"]["clean"] is True and re.fullmatch(r"[0-9a-f]{40}", proof["source_before"]["tree"]),
                "ACK-loss component source/tree changed or differs from the candidate")
        if tree is not None:
            require(proof["source_before"]["tree"] == tree, "ACK-loss component tree differs from the actual integrated candidate")
        for name in ("raw.json", "go-test.jsonl", "test-build.txt", "component.test"):
            require(sha256(root / name) == proof["artifacts_sha256"][name], "ACK-loss component artifact digest changed")
        build = (root / "test-build.txt").read_text()
        settings = build_settings(build)
        if "vcs.revision" in settings:
            verify_build(build, revision)
        else:
            require(proof["build_command"][:4] == ["go", "test", "-c", "-buildvcs=true"], "missing actual clean-tree test build witness")
        events = [strict_json(line) for line in (root / "go-test.jsonl").read_text().splitlines() if line.strip()]
        require(not any(event.get("Action") in ("fail", "skip") for event in events)
                and sum(event.get("Action") == "pass" and event.get("Test") == TEST for event in events) == 1
                and any(event.get("Action") == "pass" and "Test" not in event for event in events), "real ACK-loss Go test failed, skipped or did not complete")
        data = strict_json((root / "raw.json").read_text())
        require(data["test_binary_sha256"] == proof["artifacts_sha256"]["component.test"], "ACK-loss evidence came from another actual executable")
        return [], verify_ack_loss_raw(data)
    except (OSError, ValueError, TypeError, KeyError, OverflowError, SystemExit) as error:
        return ["independent ClickHouse ACK-loss evidence: " + str(error)], None


def capture(root, output, build_lock):
    require(os.getenv("QA_RUN_AUTHORIZED") == "yes", "isolated component authorization required")
    require(root.is_absolute() and output.is_absolute() and build_lock.is_absolute(), "absolute source, new evidence and shared build-lock paths required")
    output.mkdir(mode=0o700)
    def command(*args):
        return subprocess.check_output(args, cwd=root, text=True, stderr=subprocess.STDOUT, timeout=60).strip()
    def identity():
        require(not command("git", "status", "--porcelain", "--untracked-files=all"), "component requires a clean committed source tree")
        return {"revision": command("git", "rev-parse", "HEAD"), "tree": command("git", "rev-parse", "HEAD^{tree}"), "clean": True}
    with build_lock.open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        before = identity()
        env = {**os.environ, "GOMAXPROCS": "2", "GOFLAGS": "-p=1", "TEST_PROJECTION_ACK_LOSS_EVIDENCE_JSON": str(output / "raw.json")}
        build = ["go", "test", "-c", "-buildvcs=true", "-o", str(output / "component.test"), "./cmd/billing-projection-exporter"]
        with (output / "build.log").open("wb") as log:
            subprocess.run(build, cwd=root, env=env, stdout=log, stderr=subprocess.STDOUT, check=True, timeout=600)
        (output / "test-build.txt").write_text(command("go", "version", "-m", str(output / "component.test")) + "\n")
        with (output / "go-test.jsonl").open("wb") as log:
            subprocess.run(["go", "tool", "test2json", "-t", "-p", PACKAGE, str(output / "component.test"), "-test.v", "-test.run=^" + TEST + "$", "-test.count=1"],
                           cwd=root / "cmd/billing-projection-exporter", env=env, stdout=log, stderr=subprocess.STDOUT, check=True, timeout=240)
        proof = {"schema": "projection-ack-loss-build-v1", "source_before": before, "source_after": identity(), "build_command": build,
                 "go_version": command("go", "version"), "artifacts_sha256": {name: sha256(output / name) for name in ("raw.json", "go-test.jsonl", "test-build.txt", "component.test")}}
        (output / "provenance.json").write_text(json.dumps(proof, indent=2) + "\n")
    findings, result = ack_loss_findings(output, before["revision"])
    (output / "verification.json").write_text(json.dumps({"findings": findings, "from_raw": result}, indent=2) + "\n")
    require(not findings, "; ".join(findings))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    start = sub.add_parser("capture")
    start.add_argument("--source", type=pathlib.Path, required=True)
    start.add_argument("--output", type=pathlib.Path, required=True)
    start.add_argument("--build-lock", type=pathlib.Path, required=True)
    verify = sub.add_parser("verify")
    verify.add_argument("evidence")
    verify.add_argument("--candidate-sha", required=True)
    args = parser.parse_args()
    if args.command == "capture":
        capture(args.source, args.output, args.build_lock)
        print(json.dumps({"evidence": str(args.output), "verified": True}))
    else:
        findings, result = ack_loss_findings(args.evidence, args.candidate_sha)
        print(json.dumps({"findings": findings, "from_raw": result}, indent=2))
        raise SystemExit(3 if findings else 0)
