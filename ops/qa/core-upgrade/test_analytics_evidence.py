"""Negative raw-evidence cases. Synthetic rows never qualify a real load run."""
import copy
import pathlib
import tempfile
import unittest

from analytics_evidence import analytics_findings, digest, verify_completion, verify_metadata, verify_rows


def rows_fixture():
    context = {"endpoint": "https://127.0.0.1:56568", "database": "newapi_analytics", "table": "billing_events", "namespace": "coreupgrade", "sink_id": "coreupgrade"}
    data = {"receipts": [], "frozen": [], "events": [], "applied": [], "buckets": [], "sinks": [
        {"sink_id": "coreupgrade", "destination_hash": digest([context[key] for key in ("endpoint", "database", "table", "namespace")])}],
        "deliveries": [], "raw": [], "canonical": [], "conflicts": [], "failed": [], "context": context}
    for number, quota in enumerate((14, 19), 1):
        key = "original-" + str(number)
        owner = {"request_id": key, "user_id": 5300 + number, "token_id": 5400 + number, "source": "wallet", "state": "settled", "actual_quota": quota}
        data["receipts"].append(owner)
        event = {**owner, "version": 1, "settled_at": 100, "created_at": 100, "delivered_at": 110}
        del event["state"]
        event["payload_hash"] = digest([1, key, owner["user_id"], owner["token_id"], "wallet", quota, 100])
        data["events"].append(event)
        data["applied"].append({"request_id": key, "payload_hash": event["payload_hash"]})
        data["buckets"].append({"bucket_start": 0, "user_id": owner["user_id"], "token_id": owner["token_id"], "source": "wallet", "request_count": 1, "total_quota": quota})
        ack = {"sink_id": "coreupgrade", "request_id": key, "payload_hash": event["payload_hash"], "generation": 2,
               "lease_until": 400, "delivered_at": 300, "failure_code": "", "failure_count": 1, "retry_after": 0}
        data["deliveries"].append(ack)
        data["failed"].append({**ack, "generation": 1, "lease_until": 220, "delivered_at": 0, "failure_code": "insert_unconfirmed", "retry_after": 220})
        wire = {field: event[field] for field in ("request_id", "user_id", "source", "actual_quota", "settled_at", "version")}
        wire["namespace"] = "coreupgrade"
        wire["payload_hash"] = digest(["coreupgrade", key, owner["user_id"], "wallet", quota, 100, 1])
        data["raw"].append(wire)
        data["canonical"].append(copy.deepcopy(wire))
    data["frozen"] = copy.deepcopy(data["receipts"])
    data["raw"].append(copy.deepcopy(data["raw"][0]))  # A genuine identical replay is legal.
    return data


def metadata_fixture():
    context = rows_fixture()["context"]
    revision, binary_hash, identity = "c" * 40, "a" * 64, {"system_identifier": "12345678", "database_oid": 10}
    build = {"vcs": "git", "vcs.revision": revision, "vcs.modified": "false"}
    binary = {"revision": revision, "sha256": binary_hash, "build_settings": build}
    provenance = {"binaries": {"QA_BINARY": binary}, "component_binaries": {key: binary for key in ("QA_PROJECTION_BINARY", "QA_EXPORTER_BINARY")},
                  "clickhouse": {"sha256": "b" * 64}, "source_asset_sha256": {"ops/upgrade/data/clickhouse-projection.sql": "d" * 64}}
    processes = {"clickhouse": {"version": "26.11.12.3", "sha256": "b" * 64, "pid": 11}}
    def listener(pid):
        return {"watchdog_disabled": True, "listener": {"pid": pid, "proc_fd_link": "socket:[123]", "proc_tcp_row": f"0: 0100007F:{56568:04X} 00000000:0000 0A 00000000:00000000 00:00000000 00000000 1000 0 123"}}
    processes["clickhouse"].update(listener(11))
    for pid, (name, login) in enumerate((("projector", "newapi_projection_worker"), ("exporter", "newapi_projection_exporter")), 13):
        processes[name] = {**binary, "login": login, "pid": pid}
    context.update(schema="coreqa-analytics-v1", profile="pg-ch-v1", pg_identity=identity, processes=processes,
                   ddl_sha256="d" * 64, leaf_sha256="e" * 64, ca_sha256="f" * 64)
    roles = ["newapi_projection_worker", "newapi_projection_exporter", "newapi_projection_reader"]
    fixtures = {phase: {"schema": "coreqa-projection-fixture-v1", "phase": phase, "candidate_sha256": binary_hash, **identity,
                        "financial_rows_created": 0, "roles": roles} for phase in ("projection-prepare", "projection-runtime")}
    witnesses = [{"role": role, "sha256": binary_hash, "settings": {"BILLING_SHADOW_PROJECTION_ENABLED": "true", "NEWAPI_PROCESS_ROLE": role,
                   "NEWAPI_PROCESS_PROFILE": "core-v1", "sql_login": "newapi_core_runtime"}} for role in ("gateway", "admin", "worker")]
    sessions = [{"application_name": "coreqa-pg-projector", "usename": roles[0]}, {"application_name": "coreqa-ch-exporter", "usename": roles[1]}]
    access = {"writer_select_status": 500, "writer_select_error": "ACCESS_DENIED", "reader_insert_status": 500, "reader_insert_error": "READONLY",
              "reader_identity": [{"login": "qa_projection_reader", "readonly": 1}], "row_policies": [{"count": 0}],
              "qa_projection_writer": [{"GRANTS": "GRANT INSERT ON newapi_analytics.billing_events TO qa_projection_writer"}],
              "qa_projection_reader": [{"GRANTS": "GRANT SELECT ON newapi_analytics." + table + " TO qa_projection_reader"}
                                       for table in ("billing_events", "billing_events_current", "billing_event_conflicts", "billing_daily")]}
    tables = [{"name": name, "engine": "MergeTree" if name == "billing_events" else "View",
               "create_table_query": "throwIf uniqExact(tuple(user_id,source,actual_quota,settled_at,version,payload_hash))"}
              for name in ("billing_events", "billing_events_current", "billing_event_conflicts", "billing_daily")]
    clock = {"schema": "coreqa-load-clock-v1", "run": "f" * 12, "pid": 12, "plateau_seconds": 1800,
             "counter": "perf_counter", "started_counter": 100, "started_wall": 1000}
    fault = {"schema": "owned-clickhouse-outage-v1", "load_clock": copy.deepcopy(clock), "at_seconds": 900, "duration_seconds": 10,
             "old_pid": 11, "exit": -9, "connection_refused": True, "before_rows": 50, "after_restart_rows": 50,
             "restarted": {"pid": 15, "sha256": "b" * 64, "version": "26.11.12.3", "counter": 1011.1, "wall": 1911.1}, "kill_counter": 1000.1, "restart_started_counter": 1010.1,
             "kill_wall": 1900.1, "restart_started_wall": 1910.1}
    fault["restarted"].update(listener(15))
    pg_access = [{"rolname": role, "rolcanlogin": True, **dict.fromkeys(("rolsuper", "rolcreatedb", "rolcreaterole", "rolbypassrls", "rolreplication",
                  "memberships", "schema_authority", "public_create", "financial_write", "owns_objects"), False)} for role in roles]
    return dict(context=context, provenance=provenance, manifest=identity, witnesses=witnesses, sessions=sessions, access=access, tables=tables,
                fault=fault, clock=clock, fixtures=fixtures, pg_access=pg_access, formal=True)


class AnalyticsEvidenceTest(unittest.TestCase):
    def test_completion_requires_three_actual_zero_exits_after_restart_readiness(self):
        metadata = metadata_fixture()
        result = {"completed": True, "exits": {"projector": 0, "exporter": 0, "clickhouse": 0},
                  "pids": {"projector": 13, "exporter": 14, "clickhouse": 15}, "counter": 2000.0}
        cleanup = {"errors": [], "counter": 2001.0,
                   "processes": {key: {"pid": pid, "returncode": 0, "not_started": False} for key, pid in result["pids"].items()}}
        verify_completion(result, metadata["context"], metadata["fault"], cleanup)
        mutations = (
            lambda r: r.pop("completed"), lambda r: r.update(completed=False), lambda r: r.update(completed=1),
            lambda r: r["exits"].pop("clickhouse"), lambda r: r["exits"].update(clickhouse=7),
            lambda r: r["exits"].update(clickhouse=-9), lambda r: r["exits"].update(clickhouse=None),
            lambda r: r["exits"].update(clickhouse=False), lambda r: r["exits"].update(projector=0.0),
            lambda r: r["exits"].update(exporter=1), lambda r: r["exits"].update(unknown=0),
            lambda r: r.pop("pids"), lambda r: r["pids"].pop("clickhouse"),
            lambda r: r["pids"].update(clickhouse=11), lambda r: r["pids"].update(projector=14),
            lambda r: r["pids"].update(exporter="14"), lambda r: r["pids"].update(clickhouse=True),
            lambda r: r["pids"].update(clickhouse=0), lambda r: r["pids"].update(clickhouse=15.0),
            lambda r: r.pop("counter"), lambda r: r.update(counter=1011.1),
            lambda r: r.update(counter=1000.0), lambda r: r.update(counter=True),
            lambda r: r.update(counter=float("inf")), lambda r: r.update(counter=float("nan")),
        )
        for index, mutate in enumerate(mutations):
            bad = copy.deepcopy(result)
            mutate(bad)
            with self.subTest(case=index), self.assertRaises(ValueError):
                verify_completion(bad, metadata["context"], metadata["fault"], cleanup)
        cleanup_mutations = (
            lambda c: c.pop("errors"), lambda c: c.update(errors=[{"message": "close failed"}]),
            lambda c: c["processes"].pop("clickhouse"), lambda c: c["processes"]["clickhouse"].update(returncode=-9),
            lambda c: c["processes"]["clickhouse"].update(returncode=False),
            lambda c: c["processes"]["projector"].update(pid=99),
            lambda c: c["processes"]["exporter"].update(not_started=True), lambda c: c.update(counter=1999.0),
        )
        for index, mutate in enumerate(cleanup_mutations):
            bad = copy.deepcopy(cleanup)
            mutate(bad)
            with self.subTest(cleanup_case=index), self.assertRaises(ValueError):
                verify_completion(result, metadata["context"], metadata["fault"], bad)

    def test_all_original_ids_and_identical_replay_are_verified(self):
        result = verify_rows(**rows_fixture())
        self.assertEqual(result, {"settled_original_ids": 2, "pg_buckets": 2, "clickhouse_raw_rows": 3,
                                  "clickhouse_identical_replays": 1, "outage_original_ids_recovered": 2, "actual_quota": 33})
        verify_metadata(**metadata_fixture())

    def test_missing_original_ids_cannot_hide_behind_balanced_aggregates(self):
        for field in ("events", "applied", "deliveries", "canonical", "raw", "buckets"):
            data = rows_fixture()
            data[field] = [row for row in data[field] if row.get("request_id") != "original-2"] if field != "buckets" else data[field][:1]
            with self.subTest(field=field), self.assertRaises(ValueError):
                verify_rows(**data)

    def test_extra_balancing_rows_and_changed_private_Key_fail(self):
        mutations = (lambda d: d["raw"].append({**d["raw"][0], "request_id": "orphan", "actual_quota": 0}),
                     lambda d: d["events"][0].update(token_id=999),
                     lambda d: d["applied"][0].update(payload_hash="a" * 64),
                     lambda d: d["deliveries"][0].update(sink_id="other"),
                     lambda d: d["deliveries"].append({**d["deliveries"][0], "request_id": "extra-zero"}),
                     lambda d: d["sinks"][0].update(destination_hash="e" * 64),
                     lambda d: d["frozen"][0].update(actual_quota=13))
        for mutate in mutations:
            data = rows_fixture()
            mutate(data)
            with self.subTest(mutation=mutate), self.assertRaises(ValueError):
                verify_rows(**data)

    def test_conflicting_raw_stale_hash_and_pg_private_hash_in_wire_fail(self):
        mutations = (lambda d: d["raw"][-1].update(actual_quota=15),
                     lambda d: d["canonical"][0].update(payload_hash=d["events"][0]["payload_hash"]),
                     lambda d: d["canonical"][0].update(version=True),
                     lambda d: d["conflicts"].append({"request_id": "original-1", "variants": 2}))
        for mutate in mutations:
            data = rows_fixture()
            mutate(data)
            with self.subTest(mutation=mutate), self.assertRaises(ValueError):
                verify_rows(**data)

    def test_missing_outage_history_generation_or_natural_lease_fails(self):
        mutations = (lambda d: d.update(failed=[]), lambda d: d["failed"][0].update(delivered_at=300),
                     lambda d: d["deliveries"][0].update(lease_until=1),
                     lambda d: d["deliveries"][0].update(generation=1), lambda d: d["deliveries"][0].update(delivered_at=219),
                     lambda d: d["deliveries"][0].update(failure_count=0), lambda d: d["deliveries"][0].update(retry_after=1))
        for mutate in mutations:
            data = rows_fixture()
            mutate(data)
            with self.subTest(mutation=mutate), self.assertRaises(ValueError):
                verify_rows(**data)

    def test_real_provenance_role_and_outage_metadata_are_required(self):
        mutations = (lambda d: d["witnesses"][0]["settings"].update(BILLING_SHADOW_PROJECTION_ENABLED="false"),
                     lambda d: d["context"]["pg_identity"].update(system_identifier="other"),
                     lambda d: d["context"]["processes"]["projector"].update(sha256="e" * 64),
                     lambda d: d["sessions"][0].update(usename="qa"),
                     lambda d: d["pg_access"][0].update(financial_write=True),
                     lambda d: d["pg_access"][0].update(owns_objects=True),
                     lambda d: d["access"].update(writer_select_error="NETWORK_ERROR"),
                     lambda d: d["access"]["qa_projection_writer"].append({"GRANTS": "GRANT ALTER ON newapi_analytics.billing_events TO qa_projection_writer"}),
                     lambda d: d["access"]["row_policies"][0].update(count=1),
                     lambda d: d["fault"].update(connection_refused=False),
                     lambda d: d["fault"]["restarted"].update(watchdog_disabled=False),
                     lambda d: d["fault"]["restarted"]["listener"].update(proc_fd_link="socket:[999]"),
                     lambda d: d["fault"].update(exit=0),
                     lambda d: d["fault"].update(restart_started_counter=1005),
                     lambda d: d["fault"]["restarted"].update(counter=1311.1, wall=2211.1),
                     lambda d: d["fault"]["restarted"].update(wall=2211.1),
                     lambda d: d["fault"]["restarted"].update(pid=11),
                     lambda d: d["tables"][0].update(engine="ReplacingMergeTree"))
        for mutate in mutations:
            data = copy.deepcopy(metadata_fixture())
            # Decouple identity objects that were shared by the test constructor.
            data["manifest"] = copy.deepcopy(data["manifest"])
            mutate(data)
            with self.subTest(mutation=mutate), self.assertRaises(ValueError):
                verify_metadata(**data)

    def test_missing_analytics_files_do_not_turn_an_empty_cursor_into_success(self):
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            (root / "pending-projection.jsonl").touch()
            findings, result = analytics_findings(root, {})
            self.assertTrue(findings)
            self.assertIsNone(result)


if __name__ == "__main__":
    unittest.main()
