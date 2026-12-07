"""Invented evidence only. Authored regressions, not a migration/runtime exercise."""
import copy
import unittest

from capsule_receipts import InvalidEvidence
from lifecycle import FORMAT, FIELDS, HARNESS, STAGES, verify_records


def invented_fixture():
    images = {}
    for pos, role in enumerate(("baseline", "candidate", "rollback"), 1):
        sha = str(pos) * 40
        images[role] = {"revision": sha, "image": "example.invalid/test@sha256:" + str(pos)*64,
                        "content_id": "sha256:" + str(pos+3)*64, "binary_sha256": str(pos+6)*64,
                        "version": "v-test+g" + sha[:12]}
    env = {"pg_system_id": "123456789", "database_oid": 1234, "redis_run_id": "a"*40,
           "postgres_version": "18.6", "redis_version": "8.8.0", "fsync": "on",
           "full_page_writes": "on", "synchronous_commit": "on"}
    accounts = [{"user_id": uid, "token_id": uid+100, "quota": 10000, "paid": 10000, "bonus": 0, "reward": 0,
                 "user_used_quota": 0, "remain_quota": 10000, "used_quota": 0} for uid in (5301, 5302, 5303)]
    requests = [{"request_id": stage+"-ok", "stage": stage, "user_id": 5301,
                 "token_id": 5401, "kind": "settled", "held": 20, "actual": 15, "body_sha256": "c"*64, "body_bytes": 100} for stage in STAGES]
    requests += [{"request_id": "baseline-unknown", "stage": "baseline", "user_id": 5302,
                  "token_id": 5402, "kind": "unknown", "held": 20, "actual": 0, "body_sha256": "c"*64, "body_bytes": 100},
                 {"request_id": "baseline-reject", "stage": "baseline", "user_id": 5303,
                  "token_id": 5403, "kind": "rejected", "held": 0, "actual": 0, "body_sha256": "c"*64, "body_bytes": 100}]
    long_rows = [{"row_id": i+1, "stage": stage,
                  "values": {field: stage+"-"+field+"-"+"模"*80 for field in FIELDS}}
                 for i, stage in enumerate(STAGES)]
    pins = {"format": FORMAT, "images": images, "environment": env,
            "harness": {name: "a"*64 for name in HARNESS}, "accounts": accounts,
            "requests": requests, "long_rows": long_rows, "max_lock_wait_ms": 500, "max_lock_sample_gap_ms": 1000}
    evidence = {"format": FORMAT, "stages": []}
    all_clients, all_calls, all_receipts, all_ledger, all_usage = [], [], [], [], []
    charged = dict.fromkeys((5301, 5302, 5303), 0)
    used = dict(charged)
    for pos, name in enumerate(STAGES):
        image = images["candidate" if name in ("upgrade", "reupgrade") else name]
        begin = 10000*pos+100
        serving = {"container_id": f"{pos+100:064x}", "image": image,
                   "version_stdout": image["version"], "status_version": image["version"],
                   "started_ms": begin+100, "stopped_ms": begin+900}
        migration = None if name == "rollback" else {
            "container_id": f"{pos+200:064x}", "image": image,
            "started_ms": begin, "stopped_ms": begin+50, "exit_code": 0}
        for request in [r for r in requests if r["stage"] == name]:
            rid, kind, uid, tid = (request[k] for k in ("request_id", "kind", "user_id", "token_id"))
            attempt = None if kind == "rejected" else "native-"+rid
            all_clients.append({"request_id": rid, "attempt": 1, "upstream_attempt_id": attempt,
                                "status": 429 if kind == "rejected" else 200, "terminal": kind == "settled",
                                "started_ms": begin+200, "finished_ms": begin+250,
                                "outcome": {"settled": "success", "unknown": "stream_failure", "rejected": "gateway_reject"}[kind]})
            if kind == "rejected":
                continue
            all_calls.append({"request_id": rid, "upstream_attempt_id": attempt,
                              "body_sha256": "c"*64, "body_bytes": 100,
                              "complete_request_body": True, "terminal": kind == "settled"})
            all_receipts.append({"request_id": rid, "user_id": uid, "token_id": tid, "source": "wallet",
                                 "state": "settled" if kind == "settled" else "delivery_unknown_v2",
                                 "actual_quota": request["actual"], "pre_consumed": 20, "source_held": 20,
                                 "token_held": 20, "paid": 20, "bonus": 0, "reward": 0,
                                 "next_retry_at": 0, "settlement_log_retry_at": 0})
            operation = len(all_ledger)+1
            all_ledger.append({"request_id": rid, "user_id": uid, "account": "paid", "ledger_id": operation,
                               "operation_id": operation, "delta": -20, "operation": "debit",
                               "reference_type": "relay", "reference_id": rid, "reason": "billing_pre_consume",
                               "idempotency_key": "billing:preconsume:"+rid})
            if kind == "settled":
                operation += 1
                all_ledger.append({"request_id": rid, "user_id": uid, "account": "paid", "ledger_id": operation,
                                   "operation_id": operation, "delta": 5, "operation": "credit",
                                   "reference_type": "relay", "reference_id": rid, "reason": "billing_settle",
                                   "idempotency_key": "billing:settle_refund:"+rid+":5"})
                all_usage.append({"request_id": rid, "user_id": uid, "token_id": tid,
                                  "log_id": len(all_usage)+1, "upstream_request_id": attempt, "type": 2, "quota": 15})
                charged[uid] += 15
                used[uid] += 15
            else:
                charged[uid] += 20
        stage = {"name": name, "environment": env, "serving": serving, "migration": migration,
                 "snapshot_ms": begin+800, "field_types": dict.fromkeys(FIELDS, "text"),
                 "lock_samples": [{"at_ms": at, "waiting_pid": 0, "blocker_pids": [], "wait_ms": 0}
                                  for at in (begin, begin+800)],
                 "long_rows": [{"row_id": r["row_id"], "values": r["values"]} for r in long_rows[:pos+1]],
                 "clients": all_clients, "upstream": all_calls, "receipts": all_receipts,
                 "ledger": all_ledger, "usage": all_usage,
                 "balances": [dict(a, quota=a["quota"]-charged[a["user_id"]], paid=a["paid"]-charged[a["user_id"]],
                                   remain_quota=a["remain_quota"]-charged[a["user_id"]],
                                   user_used_quota=used[a["user_id"]], used_quota=charged[a["user_id"]]) for a in accounts],
                 "writer_events": [{"at_ms": begin+300+i, "container_id": serving["container_id"],
                                    "generation": pos+1, "kind": kind, "request_id": name+"-ok"}
                                   for i, kind in enumerate(("claim", "complete"))]}
        stage["poststop"] = {field: copy.deepcopy(stage[field]) for field in
                             ("environment", "field_types", "long_rows", "clients", "upstream", "receipts", "ledger", "usage", "balances")}
        stage["poststop"]["at_ms"] = begin+950
        evidence["stages"].append(copy.deepcopy(stage))
    return pins, evidence


class LifecycleRecordsTest(unittest.TestCase):
    def rejected(self, mutation):
        pins, evidence = invented_fixture()
        mutation(pins, evidence)
        with self.assertRaises(InvalidEvidence):
            verify_records(pins, evidence)

    def test_consistent_is_not_runtime_or_release_pass(self):
        result = verify_records(*invented_fixture())
        self.assertEqual(result["result"], "recorded_evidence_consistent")
        self.assertFalse(result["runtime_verified"])
        self.assertFalse(result["compatible_rollback_qualified"])
        self.assertFalse(result["production_approved"])
        self.assertFalse(result["fault_coverage_verified"])
        self.assertEqual(result["stages"][-1]["requests"], 6)

    def test_pinned_images_environment_and_source_suffix(self):
        changes = (
            lambda p,e: p["images"].update(rollback=p["images"]["baseline"]),
            lambda p,e: e["stages"][2]["serving"]["image"].update(revision="a"*40),
            lambda p,e: e["stages"][1]["serving"].update(status_version="v-test+gincorrect"),
            lambda p,e: e["stages"][1]["environment"].update(database_oid=9876),
            lambda p,e: p["environment"].update(synchronous_commit="off"),
        )
        for change in changes:
            with self.subTest(change=change):
                self.rejected(change)

    def test_reject_migration_reuse_overlap_and_rollback_migration(self):
        changes = (
            lambda p,e: e["stages"][1]["migration"].update(image=p["images"]["baseline"]),
            lambda p,e: e["stages"][2].update(migration=e["stages"][0]["migration"]),
            lambda p,e: e["stages"][1]["migration"].update(stopped_ms=999999),
            lambda p,e: e["stages"][1]["serving"].update(container_id=e["stages"][0]["serving"]["container_id"]),
            lambda p,e: e["stages"][1]["serving"].update(started_ms=400),
        )
        for change in changes:
            self.rejected(change)

    def test_long_strings_types_and_new_rows_survive(self):
        self.rejected(lambda p,e: e["stages"][2]["long_rows"][1]["values"].update(model_name="x"*64))
        self.rejected(lambda p,e: e["stages"][3]["field_types"].update(username="varchar(64)"))
        self.rejected(lambda p,e: e["stages"][3]["long_rows"].pop())
        self.rejected(lambda p,e: e["stages"][2]["receipts"].pop())

    def test_per_id_duplicate_cross_account_and_missing_ledger(self):
        self.rejected(lambda p,e: e["stages"][3]["ledger"].append(e["stages"][3]["ledger"][0]))
        self.rejected(lambda p,e: e["stages"][1]["receipts"][0].update(token_id=5402))
        self.rejected(lambda p,e: e["stages"][3]["ledger"].pop())
        self.rejected(lambda p,e: e["stages"][2]["usage"].append(dict(e["stages"][2]["usage"][0], log_id=99)))
        self.rejected(lambda p,e: e["stages"][3]["balances"][0].update(paid=10000))
        self.rejected(lambda p,e: e["stages"][0]["ledger"][0].update(ledger_id="1"))
        self.rejected(lambda p,e: e["stages"][0]["usage"][0].update(log_id=True))

    def test_boolean_ledger_user_does_not_equal_account_one(self):
        pins, evidence = invented_fixture()
        pins["accounts"][0].update(user_id=1, token_id=101)
        for request in pins["requests"]:
            if request["user_id"] == 5301:
                request.update(user_id=1, token_id=101)
        for stage in evidence["stages"]:
            for snapshot in (stage, stage["poststop"]):
                for table in ("receipts", "ledger", "usage", "balances"):
                    for row in snapshot[table]:
                        if row["user_id"] == 5301:
                            row["user_id"] = 1
                            if "token_id" in row:
                                row["token_id"] = 101
        self.assertEqual(verify_records(pins, evidence)["result"], "recorded_evidence_consistent")
        for stage in evidence["stages"]:
            for snapshot in (stage, stage["poststop"]):
                for row in snapshot["ledger"]:
                    if row["user_id"] == 1:
                        row["user_id"] = True
        with self.assertRaises(InvalidEvidence):
            verify_records(pins, evidence)

    def test_unknown_keeps_original_hold_and_actual_receipts_not_do_count(self):
        self.rejected(lambda p,e: e["stages"][1]["receipts"][1].update(state="refunded"))
        self.rejected(lambda p,e: e["stages"][1]["upstream"].append(dict(e["stages"][1]["upstream"][1], upstream_attempt_id="replay")))
        self.rejected(lambda p,e: e["stages"][0]["upstream"][1].update(complete_request_body=False))
        self.rejected(lambda p,e: e["stages"][0]["clients"][0].update(attempt=2))
        self.rejected(lambda p,e: e["stages"][0]["upstream"][0].update(body_sha256="d"*64))
        self.rejected(lambda p,e: e["stages"][0]["balances"][1].update(used_quota=0))
        self.rejected(lambda p,e: e["stages"][0]["balances"][1].update(user_used_quota=20))
        self.rejected(lambda p,e: e["stages"][0]["balances"][0].update(bonus=5))

    def test_poststop_new_writes_and_client_stage_timing(self):
        self.rejected(lambda p,e: e["stages"][1]["poststop"]["ledger"].append(dict(e["stages"][1]["ledger"][0], ledger_id=999)))
        self.rejected(lambda p,e: e["stages"][2]["clients"][-1].update(started_ms=0))
        self.rejected(lambda p,e: e["stages"][0]["clients"][0].update(terminal=False))
        self.rejected(lambda p,e: e["stages"][0]["poststop"]["usage"][0].update(log_id=True))

    def test_unbound_or_silent_worker_and_lock_wait(self):
        self.rejected(lambda p,e: e["stages"][2].update(writer_events=[]))
        self.rejected(lambda p,e: e["stages"][2]["writer_events"][0].update(container_id="f"*64))
        self.rejected(lambda p,e: e["stages"][1]["lock_samples"].pop())
        self.rejected(lambda p,e: e["stages"][1]["lock_samples"][0].update(waiting_pid=42, blocker_pids=[43], wait_ms=501))
        self.rejected(lambda p,e: p.update(max_lock_sample_gap_ms=100))
        self.rejected(lambda p,e: e["stages"][2]["writer_events"][1].update(at_ms=20399))
        self.rejected(lambda p,e: e["stages"][2]["writer_events"][1].update(generation=4))


if __name__ == "__main__":
    unittest.main()
