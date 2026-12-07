#!/usr/bin/env python3
"""Recompute full app -> PG outbox/buckets -> ClickHouse delivery by original ID."""
import argparse
import collections
import hashlib
import json
import math
import pathlib
import re

from load_clock import validate_load_clock
from preflight import require, verify_build
from reconcile import read_rows, strict_json


ANALYTICS_FILES = {"ops/qa/core-upgrade/" + name for name in (
    "analytics_evidence.py", "analytics_runtime.py", "analytics_snapshot.sql", "projection_fixture.go")}
ANALYTICS_RUNTIME = {"shadow_sink": "pg-ch-v1", "analytics_profile": "pg-ch-v1", "projection_pool_open": "2",
                     "exporter_pool_open": "2", "clickhouse_max_threads": "2", "clickhouse_memory_bytes": "1073741824"}


def digest(values):
    return hashlib.sha256(json.dumps(values, ensure_ascii=False, separators=(",", ":")).encode()).hexdigest()


def indexed(rows, label):
    result = {}
    for row in rows:
        key = row["request_id"]
        require(type(key) is str and bool(key) and key not in result, label + " has a missing or duplicate original ID")
        result[key] = row
    return result


def number(value, label, minimum=0):
    require(type(value) is int and minimum <= value <= 2**63 - 1, label + " is not a bounded integer")
    return value


def verify_rows(receipts, frozen, events, applied, buckets, sinks, deliveries, raw, canonical, conflicts, failed, context):
    """Raw-only core; no reported counts, pass booleans or aggregate sums authorize it."""
    owners = indexed(receipts, "financial owners")
    require(owners == indexed(frozen, "frozen financial owners"), "financial receipt history changed during analytical drain")
    expected = {key: row for key, row in owners.items() if row["state"] == "settled"}
    require(bool(expected), "no genuine settled application owners were observed")
    source = indexed(events, "PG outbox")
    guards = indexed(applied, "PG applied guards")
    acks = indexed(deliveries, "PG consumer acknowledgements")
    current = indexed(canonical, "ClickHouse canonical rows")
    for label, rows in (("PG outbox", source), ("PG applied guards", guards), ("PG consumer acknowledgements", acks), ("ClickHouse canonical rows", current)):
        require(rows.keys() == expected.keys(), label + " original IDs differ from all settled owners")
    endpoint, database, table, namespace, sink = (context[key] for key in ("endpoint", "database", "table", "namespace", "sink_id"))
    require(sinks == [{"sink_id": sink, "destination_hash": digest([endpoint, database, table, namespace])}], "PG sink binding differs from the pinned analytical destination")
    want_buckets, wire = {}, {}
    for key, owner in expected.items():
        event = source[key]
        quota = number(event["actual_quota"], "event quota")
        require(quota <= 2147483647 and event["version"] == 1 and type(event["version"]) is int, "invalid bounded event version/quota")
        for field in ("request_id", "user_id", "token_id", "source", "actual_quota"):
            require(type(event[field]) is type(owner[field]) and event[field] == owner[field], "PG outbox tuple differs from its original financial owner")
        number(event["user_id"], "event user", 1)
        number(event["token_id"], "event Key", 1)
        number(event["settled_at"], "event time", 1)
        number(event["delivered_at"], "local projection acknowledgement", 1)
        require(event["source"] == "wallet" and event["created_at"] == event["settled_at"], "event is outside the ordinary wallet producer contract")
        pg_hash = digest([1, key, event["user_id"], event["token_id"], event["source"], quota, event["settled_at"]])
        require(event["payload_hash"] == pg_hash and guards[key] == {"request_id": key, "payload_hash": pg_hash}, "PG event/guard hash does not authenticate the full private tuple")
        ack = acks[key]
        require(ack["sink_id"] == sink and ack["payload_hash"] == pg_hash, "consumer ACK belongs to another source payload or sink")
        number(ack["generation"], "consumer generation", 1)
        number(ack["delivered_at"], "consumer ACK time", 1)
        require(event["settled_at"] <= ack["delivered_at"] < number(ack["lease_until"], "consumer ACK lease", 1)
                and event["delivered_at"] >= event["settled_at"], "projection acknowledgement lies outside its source/lease window")
        number(ack["failure_count"], "consumer failure count")
        require(ack["failure_code"] == "" and number(ack["retry_after"], "retry deadline") == 0, "consumer retains a pending failure/retry")
        bucket_key = (event["settled_at"] // 900 * 900, event["user_id"], event["token_id"], event["source"])
        count, total = want_buckets.get(bucket_key, (0, 0))
        want_buckets[bucket_key] = count + 1, total + quota
        row = {"namespace": namespace, "request_id": key, "user_id": event["user_id"], "source": event["source"], "actual_quota": quota,
               "settled_at": event["settled_at"], "version": 1}
        row["payload_hash"] = digest([namespace, key, row["user_id"], row["source"], quota, row["settled_at"], 1])
        wire[key] = row
        require(current[key] == row and all(type(current[key][field]) is type(value) for field, value in row.items()), "ClickHouse canonical tuple differs from its PG source (including wire hash)")
    got_buckets = {}
    for row in buckets:
        key = tuple(row[field] for field in ("bucket_start", "user_id", "token_id", "source"))
        require(key not in got_buckets, "duplicate PG aggregate bucket")
        got_buckets[key] = (number(row["request_count"], "bucket requests", 1), number(row["total_quota"], "bucket quota"))
    require(got_buckets == want_buckets, "PG buckets differ from complete original-ID recomputation")
    raw_counts = collections.Counter()
    for row in raw:
        key = row["request_id"]
        require(key in wire and row == wire[key] and all(type(row[field]) is type(value) for field, value in wire[key].items()), "ClickHouse raw contains an extra, conflicting or unauthenticated tuple")
        raw_counts[key] += 1
    require(raw_counts.keys() == expected.keys() and not conflicts, "ClickHouse raw is incomplete or conflict view is nonempty")
    retries = indexed(failed, "observed outage deliveries")
    require(bool(retries), "no original failed delivery cohort was observed during the real outage")
    require(retries.keys() == {key for key, row in acks.items() if row["failure_count"] > 0}, "final consumer failure history differs from the observed complete outage cohort")
    for key, row in retries.items():
        require(key in acks and row["sink_id"] == sink and row["payload_hash"] == source[key]["payload_hash"], "outage cohort is outside the immutable source")
        require(row["delivered_at"] == 0 and row["failure_code"] == "insert_unconfirmed" and number(row["failure_count"], "outage failure count", 1) > 0, "outage evidence is not an unconfirmed original delivery")
        require(acks[key]["generation"] > number(row["generation"], "outage generation", 1), "unconfirmed original delivery was not reclaimed in a new generation")
        require(acks[key]["delivered_at"] >= number(row["lease_until"], "original natural lease", 1)
                and acks[key]["delivered_at"] >= number(row["retry_after"], "original retry deadline", 1), "outage recovery bypassed the original natural lease/retry deadline")
        require(acks[key]["failure_count"] >= row["failure_count"], "outage failure history was erased")
    return {"settled_original_ids": len(expected), "pg_buckets": len(got_buckets), "clickhouse_raw_rows": len(raw),
            "clickhouse_identical_replays": len(raw) - len(expected), "outage_original_ids_recovered": len(retries),
            "actual_quota": sum(row["actual_quota"] for row in expected.values())}


def verify_metadata(context, provenance, manifest, witnesses, sessions, access, tables, fault, clock, fixtures, pg_access, *, formal=False):
    require(context["schema"] == "coreqa-analytics-v1" and context["profile"] == "pg-ch-v1", "missing actual analytical profile")
    require((context["endpoint"], context["database"], context["table"], context["namespace"], context["sink_id"]) ==
            ("https://127.0.0.1:56568", "newapi_analytics", "billing_events", "coreupgrade", "coreupgrade"), "analytical destination changed")
    candidate = provenance["binaries"]["QA_BINARY"]
    require(context["pg_identity"] == {key: manifest[key] for key in ("system_identifier", "database_oid")}, "analytical PG identity differs from the actual admission fixture")
    for phase in ("projection-prepare", "projection-runtime"):
        fixture = fixtures[phase]
        require(fixture["phase"] == phase and fixture["schema"] == "coreqa-projection-fixture-v1"
                and fixture["candidate_sha256"] == candidate["sha256"] and fixture["financial_rows_created"] == 0
                and all(fixture[key] == manifest[key] for key in ("system_identifier", "database_oid")), "analytical maintenance fixture differs from the candidate/cluster")
    require(set(fixtures["projection-runtime"]["roles"]) == {"newapi_projection_worker", "newapi_projection_exporter", "newapi_projection_reader"}, "missing independent analytical identities")
    require({row["role"] for row in witnesses} == {"gateway", "admin", "worker"}, "missing actual core role outbox witnesses")
    for row in witnesses:
        require(row["sha256"] == candidate["sha256"] and row["settings"] == {
            "BILLING_SHADOW_PROJECTION_ENABLED": "true", "NEWAPI_PROCESS_ROLE": row["role"],
            "NEWAPI_PROCESS_PROFILE": "core-v1", "sql_login": "newapi_core_runtime"}, "actual app executable or outbox setting differs")
    for key, variable, login in (("projector", "QA_PROJECTION_BINARY", "newapi_projection_worker"), ("exporter", "QA_EXPORTER_BINARY", "newapi_projection_exporter")):
        binary = provenance["component_binaries"][variable]
        build = "\n".join("\tbuild\t" + k + "=" + v for k, v in binary["build_settings"].items())
        verify_build(build, candidate["revision"])
        require(binary["revision"] == candidate["revision"] == context["processes"][key]["revision"]
                and binary["sha256"] == context["processes"][key]["sha256"] and context["processes"][key]["login"] == login, "analytical CLI is not the actual same-SHA restricted candidate")
    require({(row["application_name"], row["usename"]) for row in sessions} ==
            {("coreqa-pg-projector", "newapi_projection_worker"), ("coreqa-ch-exporter", "newapi_projection_exporter")}, "actual PG consumer sessions use unexpected identities")
    require(len(pg_access) == 3 and {row["rolname"] for row in pg_access} == set(fixtures["projection-runtime"]["roles"]), "missing complete analytical PG role authority capture")
    for role in pg_access:
        require(role["rolcanlogin"] is True and all(role[key] is False for key in ("rolsuper", "rolcreatedb", "rolcreaterole", "rolbypassrls", "rolreplication", "memberships", "schema_authority", "public_create", "financial_write", "owns_objects")), "analytical PG role can alter financial/schema authority")
    require(context["processes"]["clickhouse"]["version"] == "26.11.12.3"
            and context["processes"]["clickhouse"]["sha256"] == provenance["clickhouse"]["sha256"], "actual ClickHouse server differs from the pinned binary")
    for process in (context["processes"]["clickhouse"], fault["restarted"]):
        require(process["watchdog_disabled"] is True and process["listener"]["pid"] == process["pid"], "ClickHouse PID is a watchdog or not the owned listener")
        socket_row = process["listener"]["proc_tcp_row"].split()
        require(len(socket_row) >= 10 and socket_row[1] == f"0100007F:{56568:04X}" and socket_row[3] == "0A"
                and socket_row[9].isdecimal() and int(socket_row[9]) > 0 and process["listener"]["proc_fd_link"] == "socket:[" + socket_row[9] + "]", "ClickHouse listener socket inode was not owned by the actual child")
    require(access["writer_select_status"] in (403, 500) and access["reader_insert_status"] in (403, 500)
            and access["reader_identity"] == [{"login": "qa_projection_reader", "readonly": 1}], "actual ClickHouse authority canaries/reader identity failed")
    require("ACCESS_DENIED" in access["writer_select_error"] and any(code in access["reader_insert_error"] for code in ("ACCESS_DENIED", "READONLY")), "ClickHouse canary failed for an unrelated reason")
    require(access["row_policies"] == [{"count": 0}], "ClickHouse row policies can hide original evidence")
    for user, operation in (("qa_projection_writer", "INSERT"), ("qa_projection_reader", "SELECT")):
        grants = [value for row in access[user] for value in row.values()]
        expected_tables = ("billing_events",) if operation == "INSERT" else ("billing_events", "billing_events_current", "billing_event_conflicts", "billing_daily")
        wanted = {f"GRANT {operation} ON newapi_analytics.{table} TO {user}" for table in expected_tables}
        require(len(grants) == len(wanted) and set(grants) == wanted, "unexpected analytical direct grants or privilege inheritance")
    names = {row["name"]: row for row in tables}
    require(len(tables) == len(names) == 4 and set(names) == {"billing_events", "billing_events_current", "billing_event_conflicts", "billing_daily"}, "unexpected analytical schema")
    require(names["billing_events"]["engine"] == "MergeTree" and not re.search(r"\bTTL\b", names["billing_events"]["create_table_query"], re.I), "raw analytical table can discard replay/conflict evidence")
    for name in ("billing_events_current", "billing_event_conflicts", "billing_daily"):
        require(names[name]["engine"] == "View", "analytical canonical objects are not views")
    require("throwIf" in names["billing_events_current"]["create_table_query"] and "uniqExact(tuple(" in names["billing_events_current"]["create_table_query"], "canonical view does not reject conflicting complete tuples")
    require(context["ddl_sha256"] == provenance["source_asset_sha256"]["ops/upgrade/data/clickhouse-projection.sql"], "analytical schema source differs from pinned provenance")
    require(re.fullmatch(r"[0-9a-f]{64}", context["leaf_sha256"]) and re.fullmatch(r"[0-9a-f]{64}", context["ca_sha256"]), "missing independently generated TLS trust evidence")
    validate_load_clock(clock)
    require(fault["schema"] == "owned-clickhouse-outage-v1" and fault["load_clock"] == clock
            and fault["exit"] == -9 and fault["connection_refused"] is True and fault["before_rows"] > 0,
            "missing actual owned ClickHouse process death and connection refusal")
    require(fault["old_pid"] == context["processes"]["clickhouse"]["pid"] != fault["restarted"]["pid"]
            and fault["restarted"]["sha256"] == context["processes"]["clickhouse"]["sha256"]
            and fault["restarted"]["version"] == "26.11.12.3" and fault["after_restart_rows"] >= fault["before_rows"], "ClickHouse restart did not preserve the owned server and existing rows")
    at, length = fault["at_seconds"], fault["duration_seconds"]
    require(type(at) is int and type(length) is int and 1 <= at < clock["plateau_seconds"] - length and 1 <= length <= 30, "invalid ClickHouse outage schedule")
    for key in ("kill_counter", "restart_started_counter", "kill_wall", "restart_started_wall"):
        require(type(fault[key]) in (int, float) and math.isfinite(fault[key]) and fault[key] > 0, "invalid actual fault clock")
    ready = fault["restarted"]
    for key in ("counter", "wall"):
        require(type(ready[key]) in (int, float) and math.isfinite(ready[key]) and ready[key] > 0, "missing actual TLS-ready clock")
    require(0 <= fault["kill_counter"] - clock["started_counter"] - at <= 2
            and length <= fault["restart_started_counter"] - fault["kill_counter"] <= length + 3
            and 0 <= ready["counter"] - fault["restart_started_counter"] <= 30, "actual ClickHouse outage or TLS recovery missed its fixed timing")
    require(abs((fault["kill_wall"] - clock["started_wall"]) - (fault["kill_counter"] - clock["started_counter"])) <= 2, "ClickHouse fault wall clock disagrees with the load clock")
    require(abs((ready["wall"] - clock["started_wall"]) - (ready["counter"] - clock["started_counter"])) <= 2
            and abs((fault["restart_started_wall"] - clock["started_wall"]) - (fault["restart_started_counter"] - clock["started_counter"])) <= 2,
            "ClickHouse actual restart/readiness wall clocks disagree with the load clock")
    require(ready["counter"] < clock["started_counter"] + clock["plateau_seconds"], "ClickHouse did not recover during actual arrivals")
    if formal:
        require((at, length) == (900, 10), "formal analytics requires the observed 900s/10s ClickHouse outage")


def verify_completion(result, context, fault, cleanup):
    require(isinstance(result, dict) and result.get("completed") is True,
            "analytical lifecycle did not complete")
    expected = {key: context["processes"][key]["pid"] for key in ("projector", "exporter")}
    expected["clickhouse"] = fault["restarted"]["pid"]
    exits, pids = result.get("exits"), result.get("pids")
    require(isinstance(exits, dict) and set(exits) == set(expected)
            and all(type(code) is int and code == 0 for code in exits.values()),
            "all three analytical processes must have observed integer zero exits")
    require(isinstance(pids, dict) and set(pids) == set(expected), "missing analytical final process identities")
    for key, pid in expected.items():
        number(pid, key + " original process identity", 1)
        require(type(pids[key]) is int and pids[key] == pid, "analytical final process identity changed: " + key)
    require(len(set(pids.values())) == 3, "analytical process identities are not distinct")
    counter, ready = result.get("counter"), fault["restarted"]["counter"]
    require(type(counter) in (int, float) and math.isfinite(counter)
            and type(ready) in (int, float) and math.isfinite(ready) and 0 < ready < counter,
            "analytical completion did not follow actual restarted-server readiness")
    require(isinstance(cleanup, dict) and cleanup.get("errors") == [], "analytical cleanup recorded errors")
    observed = cleanup.get("processes")
    require(isinstance(observed, dict) and set(observed) == set(expected), "analytical cleanup lacks complete process evidence")
    for key, pid in expected.items():
        row = observed[key]
        require(isinstance(row, dict) and row.get("not_started") is False
                and type(row.get("pid")) is int and row["pid"] == pid
                and type(row.get("returncode")) is int and row["returncode"] == 0,
                "analytical cleanup process differs from final exit: " + key)
    cleanup_counter = cleanup.get("counter")
    require(type(cleanup_counter) in (int, float) and math.isfinite(cleanup_counter) and cleanup_counter >= counter,
            "analytical cleanup predates completion")


def analytics_findings(root, provenance=None, *, formal=False):
    root = pathlib.Path(root)
    path = root / "analytics"
    try:
        provenance = provenance or strict_json((root / "preflight.json").read_text())
        obj = lambda name: strict_json((path / name).read_text())
        context, fault = obj("context.json"), obj("fault.json")
        clock = strict_json((root / "load-clock.json").read_text())
        verify_metadata(context, provenance, strict_json((root / "admission-runtime.json").read_text()),
                        read_rows(path, "core-processes.jsonl"), obj("pg-sessions.json"), obj("ch-access.json"), obj("ch-tables.json"), fault, clock,
                        {phase: strict_json((root / (phase + ".json")).read_text()) for phase in ("projection-prepare", "projection-runtime")}, obj("pg-access.json"), formal=formal)
        verify_completion(obj("result.json"), context, fault, obj("cleanup.json"))
        result = verify_rows(read_rows(root, "receipts.jsonl"), read_rows(path, "pg-receipts.jsonl"),
                             *[read_rows(path, name) for name in ("pg-events.jsonl", "pg-applied.jsonl", "pg-buckets.jsonl", "pg-sinks.jsonl", "pg-deliveries.jsonl", "ch-raw.jsonl", "ch-current.jsonl", "ch-conflicts.jsonl", "fault-deliveries.jsonl")], context)
        require(fault["failed_ids"] == result["outage_original_ids_recovered"], "outage cohort summary differs from raw original IDs")
        clients = read_rows(root, "client.jsonl")
        for cohort in ("hot", "control"):
            for start, end in ((clock["started_counter"], fault["kill_counter"]), (fault["kill_counter"], fault["restarted"]["counter"]), (fault["restarted"]["counter"], clock["started_counter"] + clock["plateau_seconds"])):
                require(any(row.get("account") == cohort and row.get("outcome") == "success" and start <= row.get("started_counter", -1) < end for row in clients), "missing successful hot/control traffic before, during or after the ClickHouse outage")
        if formal:
            require(any(row.get("stream") is True and row.get("outcome") == "success" and row["started_counter"] < fault["kill_counter"]
                        and row["started_counter"] + row["duration_ms"] / 1000 > fault["restarted"]["counter"] for row in clients), "no original long stream spans the ClickHouse outage")
        return [], result
    except (OSError, ValueError, TypeError, KeyError, OverflowError, SystemExit) as error:
        return ["analytical full-chain evidence: " + str(error)], None


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("evidence")
    parser.add_argument("--formal", action="store_true")
    args = parser.parse_args()
    findings, result = analytics_findings(args.evidence, formal=args.formal)
    print(json.dumps({"passed": not findings, "findings": findings, "from_raw": result}, indent=2))
    raise SystemExit(3 if findings else 0)
