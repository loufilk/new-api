"""Reject false combined-recovery evidence; no gateway capacity is measured here."""
import asyncio
from copy import deepcopy
import hashlib
from pathlib import Path
import tempfile
import unittest
from unittest.mock import AsyncMock, patch

from common import argv_fingerprint, read_json, sha256, write_json
from faults import run_clickhouse_exporter_fault, validate_clickhouse_exporter_plan, verify_clickhouse_exporter_fault
from reconcile import digest


def combined_fixture(root):
    (root / "analytics").mkdir()
    (root / "analytics" / "config.xml").write_text("owned fixed data directory and private TLS configuration\n")
    (root / "load").mkdir()
    clock = {"started_counter": 100, "plateau_seconds": 1800, "stream_seconds": 120, "fixture_id": "abcdef123456"}
    plan = {"service": "clickhouse_exporter", "at_seconds": 600, "duration_seconds": 10}
    identity = {"system_identifier": "123456789", "database_oid": "16400"}
    context = {"namespace": "fundedqa_abcdef123456", "sink_id": "fundedqa", "pg_identity": identity,
               "endpoint": "https://127.0.0.1:57301"}
    rows, events, acknowledgements = [], [], []
    for index, source in enumerate(("lane_paid_v1", "wallet"), 1):
        event = {"request_id": "original_" + str(index), "user_id": index, "token_id": 10 + index,
                 "source": source, "actual_quota": 14, "settled_at": 9990, "version": 1}
        event["payload_hash"] = digest([1, event["request_id"], index, 10 + index, source, 14, 9990])
        events.append(event)
        delivery = {"sink_id": "fundedqa", "request_id": event["request_id"], "payload_hash": event["payload_hash"],
                    "generation": 1, "lease_until": 10120, "delivered_at": 0, "failure_code": "insert_unconfirmed",
                    "failure_count": 1, "retry_after": 10120}
        rows.append({**delivery, **event, "event_payload_hash": event["payload_hash"]})
        acknowledgements.append({**delivery, "generation": 2, "lease_until": 10240, "delivered_at": 10121,
                                 "failure_code": "", "retry_after": 0})
    before = {"observed_at": 10001, "pg_identity": identity, "rows": rows}
    after = {**deepcopy(before), "observed_at": 10002}

    commands = {"clickhouse": ["/owned/clickhouse", "server", "--config-file", "{ROOT}/analytics/config.xml"],
                "exporter": ["/owned/exporter", "-mode", "worker", "-sink", "fundedqa"]}

    def process(name, pid, start, ticks, ready=None):
        argv = [value.replace("{ROOT}", str(root)) for value in commands[name]]
        command_hash = argv_fingerprint(argv)
        identity = {"pid": pid, "start_ticks": ticks, "exe": "/owned/" + name,
                    "cmdline_sha256": command_hash, "cmdline_bytes": sum(len(value.encode()) + 1 for value in argv)}
        ready = start + .001 if ready is None else ready
        return {**identity, "name": name, "started_counter": start, "ready_counter": ready,
                "spawn_argv_sha256": command_hash, "binary_sha256": ("a" if name == "clickhouse" else "b") * 64,
                "ready_identity": {**identity, "observed_counter": ready, "observed_wall": 10000 + ready}}

    ch_old = {**process("clickhouse", 201, 20, 2000), "stop_requested_counter": 700.01,
              "stopped_counter": 700.02, "stop_signal": "SIGKILL", "exit_code": -9}
    exporter_old = {**process("exporter", 202, 21, 2100), "stop_requested_counter": 700.5,
                    "stopped_counter": 700.51, "stop_signal": "SIGKILL", "exit_code": -9}
    ch_new = process("clickhouse", 301, 710.02, 71000, ready=710.7)
    exporter_new = process("exporter", 302, 710.8, 71080)
    for old in (ch_old, exporter_old):
        old["pre_signal_identity"] = {**old["ready_identity"], "observed_counter": old["stop_requested_counter"]}
    receipt = {"schema": "funded-lanes-ch-exporter-fault-v1", "service": plan["service"], "plan": plan,
        "load_clock": clock, "pg_identity": identity, "before_rows": 4, "after_restart_rows": 4,
        "clickhouse_config_sha256": sha256(root / "analytics" / "config.xml"), "connection_refused": True,
        "exporter_minimum_outage_seconds": 3, "failed_original_ids": 2,
        "snapshot_before_counter": 700.4, "snapshot_after_counter": 700.8,
        "clickhouse": {"killed": ch_old, "restarted": ch_new},
        "exporter": {"killed": exporter_old, "restarted": exporter_new}}
    history = [ch_old, exporter_old, ch_new, exporter_new]
    for path, value in (("load/load-clock.json", clock),
        ("campaign.private.json", {"fault": plan, "services": [{"name": name, "argv": argv} for name, argv in commands.items()]}),
        ("analytics-context.json", context), ("fixture-infra.private.json", {"pg_identity": identity}),
        ("provenance.json", {"component_binaries": {"exporter": {"sha256": "b" * 64}}}),
        ("processes.json", history), ("fault-deliveries-before-exporter.json", before),
        ("fault-deliveries-after-exporter.json", after), ("fault.json", receipt)):
        write_json(root / path, value)
    return clock, plan, {"outbox": events, "deliveries": acknowledgements}, receipt, before, after


class CombinedFaultEvidenceTests(unittest.TestCase):
    def test_empty_initial_observation_needs_exact_ready_and_presignal_commands(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            clock, _, data, receipt, _, _ = combined_fixture(root)
            old = receipt["clickhouse"]["killed"]
            old.update(cmdline_sha256=hashlib.sha256(b"").hexdigest(), cmdline_bytes=0)
            history = read_json(root / "processes.json")
            history[0] = deepcopy(old)
            write_json(root / "processes.json", history)
            write_json(root / "fault.json", receipt)
            self.assertEqual(verify_clickhouse_exporter_fault(root, clock, data)["original_ids_recovered"], 2)
            self.assertEqual(read_json(root / "fault.json")["clickhouse"]["killed"]["cmdline_bytes"], 0)

    def test_changed_declared_ready_or_presignal_command_cannot_qualify_same_binary(self):
        for mutation in ("declaration", "spawn", "ready_empty", "ready_changed", "ready_owner", "presignal_changed", "presignal_missing"):
            with self.subTest(mutation=mutation), tempfile.TemporaryDirectory() as temporary:
                root = Path(temporary)
                clock, _, data, receipt, _, _ = combined_fixture(root)
                old = receipt["clickhouse"]["killed"]
                if mutation == "declaration":
                    config = read_json(root / "campaign.private.json")
                    config["services"][0]["argv"].append("--different-mode")
                    write_json(root / "campaign.private.json", config)
                elif mutation == "spawn":
                    old["spawn_argv_sha256"] = "f" * 64
                elif mutation == "ready_empty":
                    old["ready_identity"].update(cmdline_bytes=0, cmdline_sha256=hashlib.sha256(b"").hexdigest())
                elif mutation == "ready_changed":
                    old["ready_identity"]["cmdline_sha256"] = "f" * 64
                elif mutation == "ready_owner":
                    old["ready_identity"]["start_ticks"] += 1
                elif mutation == "presignal_changed":
                    old["pre_signal_identity"]["cmdline_sha256"] = "f" * 64
                else:
                    old.pop("pre_signal_identity")
                history = read_json(root / "processes.json")
                history[0] = deepcopy(old)
                write_json(root / "processes.json", history)
                write_json(root / "fault.json", receipt)
                with self.assertRaises(ValueError):
                    verify_clickhouse_exporter_fault(root, clock, data)

    def test_original_lane_and_wallet_claims_survive_death_and_ack_after_natural_lease(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            clock, _, data, _, _, _ = combined_fixture(root)
            result = verify_clickhouse_exporter_fault(root, clock, data)
            self.assertEqual(result["original_ids_recovered"], 2)
            self.assertEqual(result["original_lane_ids_recovered"], 1)
            self.assertEqual(result["earliest_original_retry_at"], 10120)
            self.assertFalse(result["deadline_fields_changed_by_controller"])

    def test_empty_changed_or_already_acknowledged_cohorts_cannot_qualify_restart(self):
        for mutation in ("empty", "ordinary_only", "missing_after", "generation_changed_at_death", "lease_changed_at_death",
                         "hash_changed_at_death", "already_acknowledged", "wrong_database", "duplicate_id", "missing_final"):
            with self.subTest(mutation=mutation), tempfile.TemporaryDirectory() as temporary:
                root = Path(temporary)
                clock, _, data, _, before, after = combined_fixture(root)
                if mutation == "empty":
                    before["rows"] = []
                elif mutation == "ordinary_only":
                    before["rows"] = before["rows"][1:]
                elif mutation == "missing_after":
                    after["rows"] = after["rows"][1:]
                elif mutation == "generation_changed_at_death":
                    after["rows"][0]["generation"] += 1
                elif mutation == "lease_changed_at_death":
                    after["rows"][0]["lease_until"] -= 1
                elif mutation == "hash_changed_at_death":
                    after["rows"][0]["payload_hash"] = "f" * 64
                elif mutation == "already_acknowledged":
                    before["rows"][0]["delivered_at"] = 10001
                elif mutation == "wrong_database":
                    before["pg_identity"] = {"system_identifier": "other", "database_oid": "16400"}
                elif mutation == "duplicate_id":
                    before["rows"].append(deepcopy(before["rows"][0]))
                else:
                    data["deliveries"] = data["deliveries"][1:]
                write_json(root / "fault-deliveries-before-exporter.json", before)
                write_json(root / "fault-deliveries-after-exporter.json", after)
                with self.assertRaises(ValueError):
                    verify_clickhouse_exporter_fault(root, clock, data)

    def test_recovery_cannot_shortcut_original_generation_deadline_or_tuple(self):
        for mutation in ("same_generation", "early_ack", "source_changed", "changed_hash", "failed_pending", "retry_pending", "expired_ack"):
            with self.subTest(mutation=mutation), tempfile.TemporaryDirectory() as temporary:
                root = Path(temporary)
                clock, _, data, _, _, _ = combined_fixture(root)
                ack = data["deliveries"][0]
                if mutation == "same_generation":
                    ack["generation"] = 1
                elif mutation == "early_ack":
                    ack["delivered_at"] = 10119
                elif mutation == "source_changed":
                    data["outbox"][0]["actual_quota"] += 1
                elif mutation == "changed_hash":
                    ack["payload_hash"] = "e" * 64
                elif mutation == "failed_pending":
                    ack["failure_code"] = "insert_unconfirmed"
                elif mutation == "retry_pending":
                    ack["retry_after"] = 10120
                else:
                    ack["delivered_at"] = ack["lease_until"]
                with self.assertRaises(ValueError):
                    verify_clickhouse_exporter_fault(root, clock, data)

    def test_copied_or_out_of_order_process_evidence_is_rejected(self):
        for mutation in ("no_sigkill", "same_pid", "different_binary", "missing_process", "short_outage",
                         "restart_before_ch_ready", "snapshot_after_restart", "ch_data_loss", "different_ch_config"):
            with self.subTest(mutation=mutation), tempfile.TemporaryDirectory() as temporary:
                root = Path(temporary)
                clock, _, data, receipt, _, _ = combined_fixture(root)
                if mutation == "no_sigkill":
                    receipt["exporter"]["killed"]["stop_signal"] = "SIGTERM"
                elif mutation == "same_pid":
                    receipt["exporter"]["restarted"]["pid"] = receipt["exporter"]["killed"]["pid"]
                elif mutation == "different_binary":
                    receipt["exporter"]["restarted"]["binary_sha256"] = "e" * 64
                elif mutation == "missing_process":
                    write_json(root / "processes.json", read_json(root / "processes.json")[:-1])
                elif mutation == "short_outage":
                    receipt["clickhouse"]["restarted"]["started_counter"] = 705
                elif mutation == "restart_before_ch_ready":
                    receipt["clickhouse"]["restarted"]["ready_counter"] = 711
                elif mutation == "snapshot_after_restart":
                    receipt["snapshot_after_counter"] = 712
                elif mutation == "ch_data_loss":
                    receipt["after_restart_rows"] = 3
                else:
                    (root / "analytics" / "config.xml").write_text("replacement data path\n")
                write_json(root / "fault.json", receipt)
                with self.assertRaises(ValueError):
                    verify_clickhouse_exporter_fault(root, clock, data)

    def test_combined_plan_requires_both_restarts_inside_arrivals(self):
        for plan in ({"service": "exporter", "at_seconds": 10, "duration_seconds": 10},
                     {"service": "clickhouse_exporter", "at_seconds": 290, "duration_seconds": 10},
                     {"service": "clickhouse_exporter", "at_seconds": True, "duration_seconds": 10},
                     {"service": "clickhouse_exporter", "at_seconds": 10, "duration_seconds": 61}):
            with self.subTest(plan=plan), self.assertRaises(ValueError):
                validate_clickhouse_exporter_plan(plan, {"plateau_seconds": 300})


class CombinedFaultControllerTests(unittest.IsolatedAsyncioTestCase):
    async def test_controller_freezes_failed_claims_before_killing_exporter_and_restarts_ch_first(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            clock, plan, data, fixture_receipt, before, after = combined_fixture(root)
            now, actions, history = [100.0], [], []

            class OwnedCampaign:
                def __init__(self):
                    self.root = root
                    self.infra = {"pg_identity": before["pg_identity"]}
                    self.processes = {"clickhouse": object(), "exporter": object()}

                async def stop_service(self, name, kill=False):
                    self.assert_kill = kill
                    actions.append("kill_" + name)
                    record = deepcopy(fixture_receipt[name]["killed"])
                    record["stop_requested_counter"] = now[0]
                    record["pre_signal_identity"]["observed_counter"] = now[0]
                    now[0] += .01
                    record["stopped_counter"] = now[0]
                    history.append(record)
                    self.processes.pop(name)
                    return record, {"name": name}

                async def start_service(self, name, spec):
                    actions.append("start_" + name)
                    record = deepcopy(fixture_receipt[name]["restarted"])
                    record["started_counter"] = now[0]
                    if name == "clickhouse":
                        now[0] += .2
                    record["ready_counter"] = now[0]
                    record["ready_identity"]["observed_counter"] = now[0]
                    history.append(record)
                    self.processes[name] = object()
                    return record

            async def sleep(seconds):
                now[0] += seconds

            async def read_snapshot(_):
                actions.append("snapshot")
                now[0] += .1
                return deepcopy(before if actions.count("snapshot") == 1 else after)

            def ch_query(*_):
                actions.append("query_ch")
                return 200, "4\n"

            campaign = OwnedCampaign()
            with patch("faults.time.perf_counter", side_effect=lambda: now[0]), patch("faults.asyncio.sleep", side_effect=sleep), \
                 patch("faults.asyncio.open_connection", new=AsyncMock(side_effect=ConnectionRefusedError)), \
                 patch("faults.read_failed_export_snapshot", side_effect=read_snapshot), patch("analytics.query", side_effect=ch_query):
                await run_clickhouse_exporter_fault(campaign, plan)
            self.assertTrue(campaign.assert_kill)
            self.assertEqual(actions, ["query_ch", "kill_clickhouse", "snapshot", "kill_exporter", "snapshot",
                                       "start_clickhouse", "query_ch", "start_exporter"])
            write_json(root / "processes.json", history)
            result = verify_clickhouse_exporter_fault(root, clock, data)
            self.assertGreaterEqual(result["clickhouse_outage_seconds"], 10)
            self.assertGreaterEqual(result["exporter_outage_seconds"], 3)
            self.assertEqual(result["original_ids_recovered"], 2)


if __name__ == "__main__":
    unittest.main()
