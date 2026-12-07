#!/usr/bin/env python3
"""Keep performance, financial identity, instrumentation and provenance gates separate."""
import argparse
from pathlib import Path

from common import fixture_contract, read_json, read_rows, require, sha256, write_json
import performance
from reconcile import verify_batches, verify_finances, verify_projection, verify_traces

FINANCIAL = ("owners", "grants", "funding-transfers", "returns", "used-returns", "settlements", "cancellations",
    "usage-evidence", "ledger", "usage", "wallets-before", "wallets-after", "tokens-before", "tokens-after",
    "outbox", "pg-applied", "pg-buckets", "deliveries", "sinks", "lane-applied", "lane-pending", "lane-totals", "lane-log-pending")


def row_file(root, name):
    options = [root / (name + suffix) for suffix in (".jsonl.gz", ".jsonl")]
    found = [path for path in options if path.exists()]
    require(len(found) == 1, "require exactly one raw evidence file: " + name)
    return found[0]


def pool_evidence(rows, expected):
    by_name = {}
    for row in rows:
        require(row.get("schema") == "funded-lanes-pool-v1", "unexpected pool sample schema")
        by_name.setdefault(row["pool_name"], []).append(row)
    require(set(expected) <= by_name.keys(), "missing required distinct process SQL pools")
    identities, report = {}, {}
    for name in expected:
        samples = sorted(by_name[name], key=lambda row: row["sample_wall_ns"])
        require(len(samples) >= 2, "SQL pool needs before/after actual wait counters")
        identity = {row["pool_identity"] for row in samples}
        require(len(identity) == 1, "pool identity changed without separate process generation")
        actual = next(iter(identity))
        require(actual not in identities, "declared isolated SQL pools share the same actual identity")
        identities[actual] = name
        for prior, current in zip(samples, samples[1:]):
            require(current["wait_count"] >= prior["wait_count"] and current["wait_duration_ns"] >= prior["wait_duration_ns"],
                    "pool wait counters reset or changed process generation")
        report[name] = {"pool_identity": actual, "samples": len(samples),
            "wait_count": samples[-1]["wait_count"] - samples[0]["wait_count"],
            "wait_duration_ms": (samples[-1]["wait_duration_ns"] - samples[0]["wait_duration_ns"]) / 1e6,
            "peak_in_use": max(row["in_use"] for row in samples), "configured_max_open": sorted({row["max_open"] for row in samples})}
    return report


def postgres_evidence(rows):
    require(rows, "no actual PostgreSQL observations were captured")
    for row in rows:
        require(row.get("schema") == "funded-lanes-pg-sample-v1" and "sample_error" not in row,
                "PostgreSQL observation failed during the arrival campaign")
        require(all(type(row[name]) is int and row[name] >= 0 for name in
                    ("backends", "lock_waiters", "io_waiters", "deadlocks", "database_bytes", "wal_bytes", "disk_free_bytes")),
                "invalid PostgreSQL observation counters")
        require(row["deadlocks"] == 0, "fresh fixture observed a PostgreSQL deadlock")
    return {"samples": len(rows), "peak_backends": max(row["backends"] for row in rows),
        "peak_lock_waiters": max(row["lock_waiters"] for row in rows),
        "peak_io_waiters": max(row["io_waiters"] for row in rows),
        "peak_database_bytes": max(row["database_bytes"] for row in rows),
        "peak_wal_bytes": max(row["wal_bytes"] for row in rows),
        "minimum_disk_free_bytes": min(row["disk_free_bytes"] for row in rows), "deadlocks": 0,
        "wait_semantics": "sampled simultaneous PG waiters; per-ID phase durations and sql.DB waits are reported separately"}


def fault_evidence(root, clock, data):
    fault = read_json(root / "fault.json")
    require(fault["schema"] == "funded-lanes-owned-fault-v1" and fault["load_clock"] == clock,
            "fault is not bound to the actual arrival clock")
    old, new, plan = fault["killed"], fault["restarted"], fault["plan"]
    require(old["exit_code"] == -9 and old["pid"] != new["pid"] and old["binary_sha256"] == new["binary_sha256"],
            "fault did not kill and restart the same actual owned binary")
    require(0 <= old["stopped_counter"] - clock["started_counter"] - plan["at_seconds"] <= 3
            and new["started_counter"] - old["stopped_counter"] >= plan["duration_seconds"]
            and new["started_counter"] < clock["started_counter"] + clock["plateau_seconds"],
            "actual fault timing differs from the in-arrival declared outage")
    report = {"service": fault["service"], "outage_seconds": new["started_counter"] - old["stopped_counter"]}
    if fault["service"] == "clickhouse":
        from reconcile import indexed
        require(fault["connection_refused"] is True and fault["before_rows"] > 0 and
                fault["after_restart_rows"] >= fault["before_rows"], "ClickHouse process/listener/storage outage was not observed")
        failed = indexed(list(read_rows(row_file(root, "fault-deliveries"))))
        final = indexed(data["deliveries"])
        require(failed and len(failed) == fault["failed_original_ids"] and failed.keys() <= final.keys(),
                "missing original failed delivery cohort")
        for key, prior in failed.items():
            ack = final[key]
            require(prior["delivered_at"] == 0 and prior["failure_code"] == "insert_unconfirmed"
                    and prior["failure_count"] > 0 and ack["payload_hash"] == prior["payload_hash"]
                    and ack["generation"] > prior["generation"] and ack["delivered_at"] >= prior["lease_until"]
                    and ack["delivered_at"] >= prior["retry_after"] and ack["failure_count"] >= prior["failure_count"]
                    and ack["failure_code"] == "" and ack["retry_after"] == 0,
                    "original failed delivery did not recover through its natural lease and immutable payload")
        report["original_ids_recovered"] = len(failed)
    return report


def check(args):
    root, raw = args.root.resolve(), args.root.resolve() / "financial"
    result = {"schema": "funded-lanes-acceptance-v1", "profile": args.profile, "accepted": False, "checks": {}}
    failures = []

    def stage(name, callback):
        try:
            value = callback()
            result["checks"][name] = {"accepted": True, "evidence": value}
            return value
        except (ValueError, KeyError, TypeError, FileNotFoundError) as error:
            failures.append(name)
            result["checks"][name] = {"accepted": False, "reason": str(error)}
            return None

    fixture = fixture_contract(root / "fixture.private.json")
    limits = read_json(root / "acceptance-limits.json")
    clock = read_json(root / "load" / "load-clock.json")
    clients = list(read_rows(row_file(root / "load", "clients")))
    mocks = list(read_rows(row_file(root, "mock")))
    perf = stage("performance", lambda: performance.evaluate(clock, clients, mocks, limits))
    if perf is not None and not perf["accepted"]:
        result["checks"]["performance"]["accepted"] = False
        failures.append("performance")
    data = stage("raw_exports", lambda: {name: list(read_rows(row_file(raw, name))) for name in FINANCIAL})
    if data is not None:
        result["checks"]["raw_exports"]["evidence"] = {name: len(rows) for name, rows in data.items()}
        finances = stage("financial", lambda: verify_finances(fixture, clients, mocks, data))
        if finances is not None:
            owners, summary = finances
            result["checks"]["financial"]["evidence"] = summary
            stage("pg_clickhouse", lambda: verify_projection(owners, {**data,
                **{name: list(read_rows(row_file(raw, name))) for name in ("ch-current", "ch-raw", "ch-conflicts")}},
                read_json(root / "analytics-context.json")))
            stage("runtime_traces", lambda: verify_traces(fixture, clients, owners,
                list(read_rows(row_file(root, "trace"))), limits))
            stage("ordinary_batches", lambda: verify_batches(fixture, clients, owners,
                list(read_rows(row_file(root, "batch-traces")))))
    stage("pool_isolation", lambda: pool_evidence(list(read_rows(row_file(root, "pool-samples"))), limits["required_pools"]))
    stage("postgres_observation", lambda: postgres_evidence(list(read_rows(row_file(root, "pg-samples")))))
    if read_json(root / "campaign.private.json").get("fault") and data is not None:
        stage("owned_fault_recovery", lambda: fault_evidence(root, clock, data))

    def provenance_check():
        provenance = read_json(root / "provenance.json")
        campaign = read_json(root / "campaign-result.json")
        config = read_json(root / "campaign.private.json")
        require(sha256(args.limits) == sha256(root / "acceptance-limits.json") == config["acceptance_limits"]["sha256"],
                "acceptance limits differ from the declaration preserved before load")
        require(campaign["execution_completed"] is True, "campaign did not finish its declared export/drain")
        require(provenance["qualification_candidate"] is True and provenance["source_clean"] is True,
                "development/dirty-source rehearsal cannot qualify a final candidate")
        build = provenance["build_settings"]
        require(build["vcs.revision"] == provenance["source_revision"] == campaign["source_revision"]
                and build["vcs.modified"] == "false" and provenance["binary_sha256"] == campaign["binary_sha256"],
                "source/build/observed candidate mismatch")
        require(sha256(root / "campaign.private.json") == provenance["configuration_sha256"],
                "campaign configuration was changed after preflight")
        require(all(sha256(Path(config["source_root"]) / name) == digest
                    for name, digest in provenance["harness_sha256"].items()),
                "harness source changed during or after the declared candidate campaign")
        require(read_json(root / "bootstrap.json")["seed_sha256"] == provenance["component_binaries"]["seed"]["sha256"],
                "actual seed binary differs from the same-source pinned harness")
        processes = read_json(root / "processes.json")
        require(any(row["binary_sha256"] == provenance["binary_sha256"] for row in processes),
                "declared binary was not observed as an actual owned process")
        require(all(not row.get("forced_after_drain_deadline") for row in processes), "owned service exceeded its drain deadline")
        expected = {"steady": (3000, 1800), "step5000": (5000, 300), "step10000": (10000, 300)}
        if args.profile in expected:
            rpm, seconds = expected[args.profile]
            require(clock["rpm"] == rpm and clock["plateau_seconds"] >= seconds and clock["control_rpm"] == 60
                    and clock["stream_seconds"] == 120 and clock["long_every"] == 10,
                    "actual load clock does not meet the requested complete acceptance profile")
        require(args.profile != "diagnostic", "short diagnostic cannot qualify a sustained acceptance profile")
        return {"source_revision": provenance["source_revision"], "binary_sha256": provenance["binary_sha256"]}

    stage("provenance_and_profile", provenance_check)
    result["failures"] = sorted(set(failures))
    result["accepted"] = not failures
    write_json(root / "acceptance.json", result)
    print(str(root / "acceptance.json"))
    return 0 if result["accepted"] else 1


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", type=Path, required=True)
    parser.add_argument("--limits", type=Path, required=True)
    parser.add_argument("--profile", choices=("diagnostic", "steady", "step5000", "step10000"), required=True)
    args = parser.parse_args()
    raise SystemExit(check(args))


if __name__ == "__main__":
    main()
