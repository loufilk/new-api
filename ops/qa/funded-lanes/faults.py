"""Observe an original failed export cohort across owned CH and exporter deaths."""
import asyncio
from pathlib import Path
import re
import time
from urllib.parse import urlsplit

from common import (argv_fingerprint, read_json, require, sha256, strict_json,
                    valid_number, validate_service_identity, write_json)
from reconcile import digest, indexed, integer

EXPORTER_OUTAGE_SECONDS = 3
MAX_FAILED_COHORT = 4096
FAILED_SNAPSHOT_SQL = """BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout='5s'; SET LOCAL lock_timeout='500ms';
SELECT json_build_object(
 'observed_at',floor(extract(epoch FROM clock_timestamp()))::bigint,
 'pg_identity',json_build_object('system_identifier',(SELECT system_identifier::text FROM pg_control_system()),
   'database_oid',(SELECT oid::text FROM pg_database WHERE datname=current_database())),
 'rows',(SELECT coalesce(json_agg(t),'[]'::json) FROM (
   SELECT d.*,e.source,e.user_id,e.token_id,e.actual_quota,e.settled_at,e.version,e.payload_hash AS event_payload_hash
   FROM billing_projection_deliveries d JOIN billing_projection_events e USING(request_id)
   WHERE d.sink_id='fundedqa' AND d.delivered_at=0 AND d.failure_code='insert_unconfirmed'
     AND d.failure_count>0 AND d.generation>0
   ORDER BY d.request_id LIMIT 4097)t));
COMMIT;"""


def validate_clickhouse_exporter_plan(plan, clock):
    require(isinstance(plan, dict) and set(plan) == {"service", "at_seconds", "duration_seconds"}
            and plan["service"] == "clickhouse_exporter", "invalid combined fault plan")
    require(type(plan["at_seconds"]) is int and type(plan["duration_seconds"]) is int
            and 1 <= plan["duration_seconds"] <= 60
            and 0 < plan["at_seconds"] < clock["plateau_seconds"] - plan["duration_seconds"] - EXPORTER_OUTAGE_SECONDS,
            "combined fault must leave time for both original processes to restart during arrivals")


def validate_failed_snapshot(snapshot, context, pg_identity):
    require(snapshot["pg_identity"] == pg_identity and context["pg_identity"] == pg_identity,
            "failed export snapshot changed its original PostgreSQL identity")
    observed = integer(snapshot["observed_at"], 1)
    require(isinstance(snapshot["rows"], list) and 0 < len(snapshot["rows"]) <= MAX_FAILED_COHORT,
            "failed export cohort is empty or exceeds the complete row budget")
    rows = indexed(snapshot["rows"])
    lane = 0
    for key, row in rows.items():
        require(row["sink_id"] == context["sink_id"] == "fundedqa" and row["source"] in ("wallet", "lane_paid_v1")
                and type(row["request_id"]) is str and re.fullmatch(r"[A-Za-z0-9_-]{1,64}", row["request_id"]),
                "failed export cohort contains a foreign sink, source or original ID")
        require(type(row["delivered_at"]) is int and row["delivered_at"] == 0 and row["failure_code"] == "insert_unconfirmed"
                and integer(row["failure_count"], 1) > 0 and integer(row["generation"], 1) > 0
                and observed < integer(row["lease_until"], 1) <= observed + 120
                and row["lease_until"] <= integer(row["retry_after"], 1) <= max(row["lease_until"], observed + 60),
                "failed export row has no original live unacknowledged lease")
        require(integer(row["user_id"], 1) > 0 and integer(row["token_id"], 1) > 0
                and integer(row["actual_quota"], 1, 2 ** 31 - 1) > 0
                and integer(row["settled_at"], 1) <= observed and type(row["version"]) is int and row["version"] == 1,
                "failed export row lost its original committed event")
        require(row["payload_hash"] == row["event_payload_hash"] == digest([
            row["version"], key[0], row["user_id"], row["token_id"], row["source"], row["actual_quota"], row["settled_at"]]),
            "failed export claim hash differs from its complete original event")
        lane += row["source"] == "lane_paid_v1"
    require(lane > 0, "failed export cohort does not include an original funded lane event")
    return rows


async def read_failed_export_snapshot(campaign):
    """Use the owned fixture's explicit connection for one read-only snapshot."""
    process = await asyncio.create_subprocess_exec(
        str(Path(campaign.infra["pg_bin_dir"]) / "psql"), campaign.infra["pg_dsn"],
        "-XqAt", "-v", "ON_ERROR_STOP=1", "-c", FAILED_SNAPSHOT_SQL,
        env={**campaign.environment({}), "PGCONNECT_TIMEOUT": "3"},
        stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.PIPE)
    try:
        stdout, _ = await asyncio.wait_for(process.communicate(), timeout=10)
    except BaseException:
        if process.returncode is None:
            process.kill()
        await process.wait()
        raise
    require(process.returncode == 0 and len(stdout) <= 8 * 1024 ** 2,
            "original failed export cohort read did not complete within its bounds")
    return strict_json(stdout)


async def run_clickhouse_exporter_fault(campaign, plan):
    from analytics import query

    clock_path = campaign.root / "load" / "load-clock.json"
    while not clock_path.exists():
        await asyncio.sleep(.05)
    clock = read_json(clock_path)
    validate_clickhouse_exporter_plan(plan, clock)
    require("clickhouse" in campaign.processes and "exporter" in campaign.processes,
            "combined fault requires both independently owned analytical processes")
    context = read_json(campaign.root / "analytics-context.json")
    require(context["sink_id"] == "fundedqa" and re.fullmatch(r"[a-z][a-z0-9_]{0,47}", context["namespace"]),
            "combined fault has no original approved analytical destination")
    await asyncio.sleep(max(0, clock["started_counter"] + plan["at_seconds"] - time.perf_counter()))
    count_sql = "SELECT count() FROM newapi_analytics.billing_events WHERE namespace='" + context["namespace"] + "'"
    _, body = await asyncio.to_thread(query, campaign.root, count_sql)
    before_rows = int(body.strip())
    require(before_rows > 0, "combined fault has no original ClickHouse events before outage")
    config_hash = sha256(campaign.root / "analytics" / "config.xml")
    killed_ch, ch_spec = await campaign.stop_service("clickhouse", kill=True)
    receipt = {"schema": "funded-lanes-ch-exporter-fault-v1", "service": "clickhouse_exporter",
        "load_clock": clock, "plan": plan, "pg_identity": campaign.infra["pg_identity"],
        "before_rows": before_rows, "clickhouse_config_sha256": config_hash,
        "exporter_minimum_outage_seconds": EXPORTER_OUTAGE_SECONDS, "clickhouse": {"killed": killed_ch}}
    try:
        _, writer = await asyncio.wait_for(asyncio.open_connection("127.0.0.1", urlsplit(context["endpoint"]).port), timeout=2)
        writer.close()
        await writer.wait_closed()
        receipt["connection_refused"] = False
    except ConnectionRefusedError:
        receipt["connection_refused"] = True
    write_json(campaign.root / "fault.json", receipt)
    require(receipt["connection_refused"], "owned ClickHouse listener survived its recorded process death")

    # Keep CH unavailable until a genuine failed lane cohort exists. No row,
    # generation, deadline or financial state is changed by this controller.
    snapshot_deadline = killed_ch["stopped_counter"] + plan["duration_seconds"]
    while True:
        before = await read_failed_export_snapshot(campaign)
        if any(row["source"] == "lane_paid_v1" for row in before["rows"]):
            original = validate_failed_snapshot(before, context, campaign.infra["pg_identity"])
            break
        require(time.perf_counter() < snapshot_deadline, "ClickHouse outage did not produce an original failed lane export")
        await asyncio.sleep(.1)
    write_json(campaign.root / "fault-deliveries-before-exporter.json", before)
    receipt["snapshot_before_counter"] = time.perf_counter()
    receipt["failed_original_ids"] = len(original)
    write_json(campaign.root / "fault.json", receipt)
    killed_exporter, exporter_spec = await campaign.stop_service("exporter", kill=True)
    receipt["exporter"] = {"killed": killed_exporter}
    after = await read_failed_export_snapshot(campaign)
    retained = validate_failed_snapshot(after, context, campaign.infra["pg_identity"])
    require(original.keys() <= retained.keys() and all(retained[key] == row for key, row in original.items()),
            "original failed claim changed or was acknowledged across exporter death")
    write_json(campaign.root / "fault-deliveries-after-exporter.json", after)
    receipt["snapshot_after_counter"] = time.perf_counter()
    write_json(campaign.root / "fault.json", receipt)

    await asyncio.sleep(max(0, killed_ch["stopped_counter"] + plan["duration_seconds"] - time.perf_counter()))
    require(sha256(campaign.root / "analytics" / "config.xml") == config_hash,
            "ClickHouse configuration/data path changed during outage")
    receipt["clickhouse"]["restarted"] = await campaign.start_service("clickhouse", ch_spec)
    _, body = await asyncio.to_thread(query, campaign.root, count_sql)
    receipt["after_restart_rows"] = int(body.strip())
    require(receipt["after_restart_rows"] >= before_rows, "ClickHouse restart lost original stored rows")
    await asyncio.sleep(max(0, killed_exporter["stopped_counter"] + EXPORTER_OUTAGE_SECONDS - time.perf_counter()))
    receipt["exporter"]["restarted"] = await campaign.start_service("exporter", exporter_spec)
    require(receipt["exporter"]["restarted"]["started_counter"] < clock["started_counter"] + clock["plateau_seconds"],
            "combined analytical recovery started after arrivals ended")
    write_json(campaign.root / "fault.json", receipt)


def verify_clickhouse_exporter_fault(root, clock, data):
    receipt = read_json(root / "fault.json")
    configuration = read_json(root / "campaign.private.json")
    plan = configuration["fault"]
    validate_clickhouse_exporter_plan(plan, clock)
    context = read_json(root / "analytics-context.json")
    pg_identity = read_json(root / "fixture-infra.private.json")["pg_identity"]
    require(receipt["schema"] == "funded-lanes-ch-exporter-fault-v1" and receipt["service"] == plan["service"]
            and receipt["plan"] == plan and receipt["load_clock"] == clock and receipt["pg_identity"] == pg_identity,
            "combined fault changed its original plan, arrival clock or PostgreSQL identity")
    require(receipt["connection_refused"] is True and integer(receipt["before_rows"], 1) > 0
            and integer(receipt["after_restart_rows"], 1) >= receipt["before_rows"]
            and receipt["clickhouse_config_sha256"] == sha256(root / "analytics" / "config.xml")
            and receipt["exporter_minimum_outage_seconds"] == EXPORTER_OUTAGE_SECONDS,
            "combined fault did not preserve the owned ClickHouse listener/storage contract")
    histories = read_json(root / "processes.json")
    provenance = read_json(root / "provenance.json")
    elapsed = {}
    for name, minimum in (("clickhouse", plan["duration_seconds"]), ("exporter", EXPORTER_OUTAGE_SECONDS)):
        old, new = receipt[name]["killed"], receipt[name]["restarted"]
        declared = [service for service in configuration.get("services", []) if service["name"] == name]
        require(len(declared) == 1, "combined fault has no unique declared service command")
        command_hash = argv_fingerprint([value.replace("{ROOT}", str(root)) for value in declared[0]["argv"]])
        require(old["name"] == new["name"] == name and old["stop_signal"] == "SIGKILL" and old["exit_code"] == -9
                and not old.get("forced_after_drain_deadline") and old["pid"] != new["pid"]
                and old["start_ticks"] < new["start_ticks"] and old["exe"] == new["exe"]
                and old["binary_sha256"] == new["binary_sha256"]
                and old.get("spawn_argv_sha256") == new.get("spawn_argv_sha256") == command_hash,
                "combined fault did not kill and restart the same actual owned " + name)
        observed = [row for row in histories if row["name"] == name]
        require(len(observed) == 2, "combined fault observed an unexpected additional consumer generation")
        for process in (old, new):
            ready = process.get("ready_identity")
            validate_service_identity(process, ready)
            require(valid_number(ready.get("observed_counter"))
                    and process["started_counter"] <= ready["observed_counter"] == process.get("ready_counter"),
                    "combined fault lacks its post-readiness command observation")
            require(any(all(row.get(field) == process.get(field) for field in (
                "name", "pid", "start_ticks", "exe", "binary_sha256", "cmdline_sha256", "cmdline_bytes",
                "spawn_argv_sha256", "ready_identity", "ready_counter", "started_counter")) for row in observed),
                "combined fault process is absent from original process observations")
        presignal = old.get("pre_signal_identity")
        validate_service_identity(old, presignal)
        require(valid_number(presignal.get("observed_counter"))
                and old["ready_counter"] <= presignal["observed_counter"] <= old["stop_requested_counter"]
                and any(row.get("pre_signal_identity") == presignal for row in observed if row["pid"] == old["pid"]),
                "combined fault lacks its original identity observation before SIGKILL")
        for field in ("stop_requested_counter", "stopped_counter"):
            require(valid_number(old[field]), "combined fault has an invalid process stop time")
        require(valid_number(new["started_counter"]) and old["stop_requested_counter"] <= old["stopped_counter"]
                and new["started_counter"] >= old["stopped_counter"] + minimum
                and new["started_counter"] < clock["started_counter"] + clock["plateau_seconds"],
                "combined fault did not preserve its in-arrival process outage")
        elapsed[name] = new["started_counter"] - old["stopped_counter"]
    ch, exporter = receipt["clickhouse"], receipt["exporter"]
    require(exporter["killed"]["binary_sha256"] == provenance["component_binaries"]["exporter"]["sha256"],
            "restarted exporter differs from the pinned candidate component")
    require(0 <= ch["killed"]["stop_requested_counter"] - clock["started_counter"] - plan["at_seconds"] <= 3
            and ch["killed"]["stopped_counter"] <= receipt["snapshot_before_counter"] <= exporter["killed"]["stop_requested_counter"]
            and exporter["killed"]["stopped_counter"] <= receipt["snapshot_after_counter"] <= ch["restarted"]["started_counter"]
            and ch["restarted"]["ready_counter"] <= exporter["restarted"]["started_counter"],
            "combined fault did not retain a failed cohort before exporter death and restart CH first")
    before = read_json(root / "fault-deliveries-before-exporter.json")
    after = read_json(root / "fault-deliveries-after-exporter.json")
    original = validate_failed_snapshot(before, context, pg_identity)
    retained = validate_failed_snapshot(after, context, pg_identity)
    require(after["observed_at"] >= before["observed_at"] and len(original) == receipt["failed_original_ids"]
            and original.keys() <= retained.keys() and all(retained[key] == row for key, row in original.items()),
            "failed original IDs, payloads or lease state changed across exporter death")
    deliveries, events = indexed(data["deliveries"]), indexed(data["outbox"])
    require(original.keys() <= deliveries.keys() and original.keys() <= events.keys(),
            "restarted exporter lost original claimed delivery identities")
    for key, prior in original.items():
        ack, event = deliveries[key], events[key]
        require(all(type(event[field]) is type(prior[field]) and event[field] == prior[field] for field in (
            "request_id", "user_id", "token_id", "source", "actual_quota", "settled_at", "version", "payload_hash")),
            "recovered export changed its original immutable source tuple")
        require(ack["sink_id"] == prior["sink_id"] and ack["payload_hash"] == prior["payload_hash"]
                and integer(ack["generation"], 1) > prior["generation"]
                and integer(ack["delivered_at"], 1) >= max(prior["lease_until"], prior["retry_after"])
                and ack["delivered_at"] < integer(ack["lease_until"], 1)
                and integer(ack["failure_count"], 1) >= prior["failure_count"]
                and ack["failure_code"] == "" and type(ack["retry_after"]) is int and ack["retry_after"] == 0,
                "restarted exporter bypassed the original natural lease, generation or exact payload ACK")
    return {"service": "clickhouse_exporter", "clickhouse_outage_seconds": elapsed["clickhouse"],
        "exporter_outage_seconds": elapsed["exporter"], "original_ids_recovered": len(original),
        "original_lane_ids_recovered": sum(row["source"] == "lane_paid_v1" for row in original.values()),
        "earliest_original_retry_at": min(max(row["lease_until"], row["retry_after"]) for row in original.values()),
        "deadline_fields_changed_by_controller": False}
