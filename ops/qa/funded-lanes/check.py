#!/usr/bin/env python3
"""Keep performance, financial identity, instrumentation and provenance gates separate."""
import argparse
from pathlib import Path

from common import distribution, fixture_contract, read_json, read_rows, require, sha256, write_json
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
        "sample_query_ms": distribution([row["sample_query_ms"] for row in rows if "sample_query_ms" in row]),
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


def graceful_evidence(root, clock, clients, mocks, data):
    receipt = read_json(root / "graceful.json")
    plan = read_json(root / "campaign.private.json")["graceful"]
    require(receipt["schema"] == "funded-lanes-graceful-v1" and receipt["load_clock"] == clock
            and receipt["plan"] == plan and plan["service"] == "gateway"
            and plan["deadline_seconds"] == 180 and clock["stream_seconds"] == 120,
            "shutdown is not bound to the declared actual 120-second stream campaign")
    stopped = receipt["stopped"]
    signal_counter = stopped["stop_requested_counter"]
    actual_due = clock["started_counter"] + clock["plateau_seconds"] + plan["after_arrivals_seconds"]
    require(stopped in read_json(root / "processes.json") and stopped["name"] == "gateway"
            and stopped["binary_sha256"] == read_json(root / "provenance.json")["binary_sha256"],
            "shutdown did not use the actual owned candidate process")
    require(stopped["stop_signal"] == "SIGTERM" and stopped["exit_code"] == 0
            and not stopped.get("forced_after_drain_deadline")
            and 0 <= signal_counter - actual_due <= 3
            and 0 <= signal_counter - receipt["observed_counter"] <= 2
            and 0 < stopped["stopped_counter"] - signal_counter <= 180,
            "actual SIGTERM or graceful exit differs from the bounded in-flight shutdown plan")
    state = receipt["mock_before_signal"]
    require(state["pid"] == clock["mock_at_start"]["pid"] and state["fixture_id"] == clock["fixture_id"]
            and state["content_streams"] > 0, "shutdown has no live original SSE observation before SIGTERM")
    arrivals = {row["fixture_id"]: row for row in clients}
    owners = {row["request_id"]: row for row in data["owners"]}
    inflight = []
    for upstream in mocks:
        if not upstream.get("stream") or upstream.get("first_ms") is None:
            continue
        first = upstream["start_counter"] + upstream["first_ms"] / 1000
        finished = upstream["start_counter"] + upstream["duration_ms"] / 1000
        if not first <= signal_counter < finished:
            continue
        client = arrivals[upstream["fixture_id"]]
        require(upstream["terminal"] is True and upstream["duration_ms"] - upstream["first_ms"] >= 119990
                and client["outcome"] == "success" and client["status"] == 200
                and client["terminal"] is True and client["attempt"] == 1
                and client["usage"] == upstream["usage"] == {"prompt_tokens": 128, "completion_tokens": 16, "total_tokens": 144}
                and client["upstream_attempt_id"] == upstream["upstream_attempt_id"]
                and client["started_counter"] < signal_counter
                and client["started_counter"] + client["duration_ms"] / 1000 > signal_counter,
                "original in-flight SSE lost its full terminal usage during graceful shutdown")
        owner = owners[client["request_id"]]
        require(owner["source"] == "lane_paid_v1" and owner["state"] == "lane_settled_v1"
                and owner["next_retry_at"] == 0 and owner["settlement_log_retry_at"] == 0,
                "graceful shutdown left an original in-flight owner unresolved")
        require(stopped["stopped_counter"] + .25 >= finished,
                "gateway exited before its original in-flight upstream completed")
        inflight.append(client["request_id"])
    require(inflight, "shutdown has no exact-ID stream crossing the observed SIGTERM boundary")
    return {"inflight_original_ids": sorted(inflight), "inflight_streams": len(inflight),
            "signal_after_arrivals_seconds": signal_counter - clock["started_counter"] - clock["plateau_seconds"],
            "shutdown_seconds": stopped["stopped_counter"] - signal_counter,
            "deadline_seconds": 180, "exit_code": 0}


def formal_profile_evidence(profile, clock, bootstrap, commands, grants):
    expected = {"steady": (3000, 1800), "step5000": (5000, 300), "step10000": (10000, 300)}
    require(profile in expected, "short diagnostic cannot qualify a sustained acceptance profile")
    rpm, seconds = expected[profile]
    require(clock["rpm"] == rpm and clock["plateau_seconds"] >= seconds and clock["control_rpm"] == 60
            and clock["stream_seconds"] == 120 and clock["long_every"] == 10
            and clock["headers_delay_seconds"] == 2,
            "actual load clock does not meet the complete 2-second headers and 120-second SSE profile")
    from reconcile import indexed
    actual = indexed(grants, ("lane_id", "funding_epoch"))
    declared = indexed([row["grant"] for row in commands], ("lane_id", "epoch"))
    require(bootstrap["grant_count"] == len(actual) == len(declared) == 64 and actual.keys() == declared.keys(),
            "formal campaign needs the exact 64 original grants declared before funding")
    for key, grant in actual.items():
        ref = declared[key]
        for field, declared_field in (("holder_generation", "generation"), ("user_id", "user_id"),
                ("token_id", "token_id"), ("token_fingerprint", "token_fingerprint"),
                ("token_revision", "token_revision"), ("user_auth_version", "user_auth_version"),
                ("user_revision", "user_revision")):
            require(grant[field] == ref[declared_field], "actual grant identity differs from the original funding command")
    return {"headers_delay_seconds": 2, "grants": 64, "hot_rpm": rpm,
            "control_rpm": 60, "arrival_seconds": clock["plateau_seconds"], "stream_seconds": 120}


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
    from pipeline_observation import verify_pipeline
    stage("pipeline_stability", lambda: verify_pipeline(root, clock,
        list(read_rows(row_file(root, "pg-samples"))), limits, read_json(root / "campaign.private.json")))
    fault = read_json(root / "campaign.private.json").get("fault")
    if fault and data is not None:
        if fault["service"] == "clickhouse_exporter":
            from faults import verify_clickhouse_exporter_fault
            stage("owned_fault_recovery", lambda: verify_clickhouse_exporter_fault(root, clock, data))
        else:
            stage("owned_fault_recovery", lambda: fault_evidence(root, clock, data))
    if read_json(root / "campaign.private.json").get("graceful") and data is not None:
        stage("graceful_shutdown", lambda: graceful_evidence(root, clock, clients, mocks, data))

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
        profile = formal_profile_evidence(args.profile, clock, read_json(root / "bootstrap.json"),
            read_json(root / "grant-commands.json"), data["grants"] if data is not None else [])
        return {"source_revision": provenance["source_revision"], "binary_sha256": provenance["binary_sha256"],
                "profile": profile}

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
