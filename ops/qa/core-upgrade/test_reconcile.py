"""Offline regression definitions, using only invented identity and money."""
import copy
import json
import pathlib
import tempfile
import unittest

from price_oracle import CONTRACT, OPTIONS
from reconcile import ACCOUNTS, CHANNEL, reconcile, speed_witness, write_reconciliation

RUN = "123456abcdef"


def client_row(number=0, account="hot", **changes):
    value = {
        "fixture_id": f"coreqa:{RUN}:{account}:short:{number}", "request_id": f"{account}-{number}",
        "account": account, "attempt": 1, "stream": False, "outcome": "success",
        "terminal": True, "status": 200, "first_ms": 30,
        "upstream_attempt_id": f"chatcmpl-coreqa-{(0 if account == 'hot' else 10000) + number + 1:032x}",
    }
    value.update(changes)
    return value


def money_row(rid, uid, row_id, delta, reason, key):
    return {
        "request_id": rid, "user_id": uid, "account": "paid", "ledger_id": row_id,
        "operation_id": row_id, "delta": delta, "operation": "debit" if delta < 0 else "credit",
        "reference_type": "relay", "reference_id": rid, "reason": reason, "idempotency_key": key,
    }


def owner_row(rid, uid, tid, held=10, actual=14, state="settled"):
    return {"request_id": rid, "user_id": uid, "token_id": tid, "source": "wallet",
            "state": state, "actual_quota": actual, "pre_consumed": held, "token_held": held,
            "source_held": held, "paid": held, "bonus": 0, "reward": 0,
            "next_retry_at": 0, "settlement_log_retry_at": 0}


def export_fixture(clients):
    evidence = {
        "client.jsonl": copy.deepcopy(clients), "upstream.jsonl": [], "receipts.jsonl": [],
        "ledger.jsonl": [], "usage.jsonl": [], "tokens-before.jsonl": [], "tokens-after.jsonl": [],
        "pricing-options-before.jsonl": [{"key": k, "value": json.dumps(v)} for k, v in OPTIONS.items()],
        "pricing-options-after.jsonl": [{"key": k, "value": json.dumps(v)} for k, v in OPTIONS.items()],
        "fixture-contract.json": copy.deepcopy(CONTRACT),
    }
    charged = {uid: 0 for uid, _ in ACCOUNTS.values()}
    quote = json.dumps({"model_ratio": .075, "completion_ratio": 4, "group_ratio": 1,
                        "model_price": -1, "user_group_ratio": -1, "group_ratio_source": "group", "cache_tokens": 0})
    for i, c in enumerate(clients, start=1):
        if c["outcome"] != "success":
            continue
        fid, rid, echo = c["fixture_id"], c["request_id"], c["upstream_attempt_id"]
        uid, tid = ACCOUNTS[c["account"]]
        evidence["upstream.jsonl"].append({"fixture_id": fid, "upstream_attempt_id": echo, "terminal": True,
                                           "first_ms": 20, "duration_ms": 25,
                                           "input": 128, "output": 16, "model": "gpt-4o-mini"})
        evidence["receipts.jsonl"].append(owner_row(rid, uid, tid))
        evidence["ledger.jsonl"] += [
            money_row(rid, uid, 2*i-1, -10, "billing_pre_consume", f"billing:preconsume:{rid}"),
            money_row(rid, uid, 2*i, -4, "billing_settle", f"billing:settle:{rid}:4"),
        ]
        evidence["usage.jsonl"].append({"request_id": rid, "user_id": uid, "token_id": tid, "channel_id": CHANNEL,
                                        "upstream_request_id": echo, "log_id": i, "type": 2, "quota": 14,
                                        "prompt_tokens": 128, "completion_tokens": 16, "model_name": "gpt-4o-mini",
                                        "group": "default", "other": quote})
        charged[uid] += 14
    initial = 1_000_000
    evidence["balances-before.csv"] = "".join(f"{uid}|{initial}|{initial}|0|0|0\n" for uid in charged)
    evidence["balances-after.csv"] = "".join(
        f"{uid}|{initial-charge}|{initial-charge}|0|0|{charge}\n" for uid, charge in charged.items())
    for uid, tid in ACCOUNTS.values():
        evidence["tokens-before.jsonl"].append({"id": tid, "user_id": uid, "remain_quota": initial, "used_quota": 0})
        evidence["tokens-after.jsonl"].append({"id": tid, "user_id": uid, "remain_quota": initial-charged[uid], "used_quota": charged[uid]})
    return evidence


def declare_accounting(evidence, mode):
    evidence["accounting-mode.json"] = {"schema": 1, "mode": mode}
    evidence["runtime-config.txt"] = f"accounting_mode={mode}\nreservation_mode=off core_profile=off account_cap=0\n"
    evidence["accounting-export.jsonl"] = [{"schema": 1, "mode": mode,
                                           "legacy_count": len(evidence["receipts.jsonl"]),
                                           "speed_count": len(evidence.get("speed-receipts.jsonl", []))}]
    return evidence


def speed_fixture(clients):
    evidence = export_fixture(clients)
    evidence["receipts.jsonl"] = []
    evidence["ledger.jsonl"] = []
    evidence["speed-receipts.jsonl"] = []
    def witness(phase):
        return {"source": "online_redis", "phase": phase, "redis_pid": 1234, "redis_run_id": "a" * 40,
                "keys": {"stream": "newapi:speed:settle:pending", "group": "settle-workers",
                         "dlq": "newapi:speed:settle:pending:dead"},
                "counts": {"settlement_stream_length": 0, "consumer_group_pending": 0, "dead_letter_stream_length": 0}}
    evidence["speed-redis-ready.json"] = witness("before_load")
    evidence["drain.jsonl"] = [{"speed_settlement": witness("pre_shutdown")} for _ in range(2)]
    evidence["speed-drain-final.json"] = witness("post_shutdown")
    for log in evidence["usage.jsonl"]:
        rid, uid, tid = (log[field] for field in ("request_id", "user_id", "token_id"))
        event_id = f"speed:settle:{rid}"
        evidence["speed-receipts.jsonl"].append({
            "event_id": event_id, "request_id": rid, "user_id": uid, "token_id": tid, "channel_id": CHANNEL,
            "funding_source": "wallet", "quota": 14, "model_name": "gpt-4o-mini", "use_group": "default",
            "prompt_tokens": 128, "completion_tokens": 16, "cache_read_tokens": 0,
            "cache_creation_tokens": 0, "adjustment": False,
        })
        evidence["ledger.jsonl"].append(dict(money_row(rid, uid, log["log_id"], -14, "billing_settle",
                                                         f"speed:{event_id}"), reference_type="speed_relay"))
        quote = json.loads(log["other"])
        quote.update(billing_source="wallet", admin_info={"accounting_mode": "speed_first",
                     "accounting_event": event_id, "accounting_state": "accepted"})
        log["other"] = json.dumps(quote)
    return declare_accounting(evidence, "speed_first")


def write_export(root, evidence):
    for name, value in evidence.items():
        if type(value) is str:
            encoded = value
        elif name.endswith(".jsonl"):
            encoded = "".join(json.dumps(row) + "\n" for row in value)
        else:
            encoded = json.dumps(value)
        (root / name).write_text(encoded)


class ReconciliationTest(unittest.TestCase):
    def run_fixture(self, mutate=lambda _: None, clients=None):
        if clients is None:
            clients = [client_row()]
        evidence = export_fixture(clients)
        mutate(evidence)
        with tempfile.TemporaryDirectory() as d:
            root = pathlib.Path(d)
            write_export(root, evidence)
            return reconcile(root)

    def test_complete_paid_only(self):
        result = self.run_fixture()
        self.assertEqual((result["mismatch_count"], result["unresolved_count"]), (0, 0))
        self.assertEqual(result["paired_first_timings"], 1)
        self.assertEqual(result["non_upstream_first_ms"]["0.99"], 10)

    def test_wrong_or_missing_witness_cannot_join_by_synthetic_marker_alone(self):
        for bad in (None, "chatcmpl-coreqa-" + "f"*32, True):
            result = self.run_fixture(lambda e: e["client.jsonl"][0].update(upstream_attempt_id=bad))
            self.assertGreater(result["mismatch_count"], 0)
        result = self.run_fixture(lambda e: e["usage.jsonl"][0].update(upstream_request_id=""))
        self.assertIn("usage_upstream_attempt_mismatch", [e["reason"] for e in result["errors"]])

    def test_swapped_well_formed_upstream_witnesses(self):
        def swap(e):
            one, two = e["client.jsonl"]
            one["upstream_attempt_id"], two["upstream_attempt_id"] = two["upstream_attempt_id"], one["upstream_attempt_id"]
        self.assertGreater(self.run_fixture(swap, [client_row(), client_row(1)])["mismatch_count"], 0)

    def test_duplicate_id_attempt_or_consume_and_bad_keys_are_rejected(self):
        mutations = (
            lambda e: e["upstream.jsonl"].append(dict(e["upstream.jsonl"][0], upstream_attempt_id="chatcmpl-coreqa-"+"f"*32)),
            lambda e: e["client.jsonl"].append(dict(e["client.jsonl"][0], fixture_id=f"coreqa:{RUN}:hot:short:2")),
            lambda e: e["client.jsonl"][0].update(attempt=True),
            lambda e: e["client.jsonl"][0].update(account="control"),
            lambda e: e["receipts.jsonl"][0].update(token_id=5402),
            lambda e: e["receipts.jsonl"][0].update(token_id=5401.0),
            lambda e: e["usage.jsonl"].append(dict(e["usage.jsonl"][0], log_id=3)),
            lambda e: e["usage.jsonl"][0].update(token_id=5402),
            lambda e: e["usage.jsonl"][0].update(channel_id=5502),
            lambda e: e["usage.jsonl"][0].update(user_id=5302),
            lambda e: e["ledger.jsonl"].append(copy.deepcopy(e["ledger.jsonl"][0])),
            lambda e: e["receipts.jsonl"].clear(),
            lambda e: e["tokens-after.jsonl"][0].update(remain_quota=1_000_000, used_quota=0),
            lambda e: e["tokens-after.jsonl"][0].update(user_id=5301.0),
        )
        for mutate in mutations:
            with self.subTest(mutate=mutate):
                self.assertGreater(self.run_fixture(mutate)["mismatch_count"], 0)

    def test_signed_positive_and_negative_settlement_delta(self):
        def lower_actual_after_more_hold(e):
            r = e["receipts.jsonl"][0]
            first, last = e["ledger.jsonl"]
            r.update(source_held=20, pre_consumed=20, token_held=20, paid=20)
            first.update(delta=-20)
            last.update(delta=6, operation="credit", idempotency_key="billing:settle_refund:hot-0:6")
        result = self.run_fixture(lower_actual_after_more_hold)
        self.assertEqual((result["mismatch_count"], result["unresolved_count"]), (0, 0))

    def test_undispatched_clean_reject_and_exact_reversed_hold(self):
        rejected = [client_row(outcome="gateway_reject", terminal=False, status=429, upstream_attempt_id=None)]

        def reversed_hold(e):
            e["receipts.jsonl"].append(owner_row("hot-0", 5301, 5401, 10, 0, "refunded"))
            e["ledger.jsonl"] += [
                money_row("hot-0", 5301, 1, -10, "billing_pre_consume", "billing:preconsume:hot-0"),
                money_row("hot-0", 5301, 2, +10, "billing_refund", "billing:refund:hot-0"),
            ]

        for mutate in (lambda _: None, reversed_hold):
            result = self.run_fixture(mutate, rejected)
            self.assertEqual((result["mismatch_count"], result["unresolved_count"]), (0, 0))
            self.assertEqual(result["undispatched_rejects_checked"], 1)

        for damage in (
            lambda e: e["ledger.jsonl"][1].update(reason="billing_settle"),
            lambda e: e["ledger.jsonl"][1].update(account="reward"),
            lambda e: e["ledger.jsonl"][1].update(idempotency_key="unrelated-credit"),
            lambda e: e["ledger.jsonl"][1].update(ledger_id=0),
            lambda e: e["receipts.jsonl"][0].update(state="settled"),
            lambda e: e["receipts.jsonl"][0].update(state="held_v2"),
            lambda e: e["receipts.jsonl"][0].update(settlement_log_retry_at=123),
            lambda e: e["receipts.jsonl"].clear(),
        ):
            def mutate(e):
                reversed_hold(e)
                damage(e)
            self.assertGreater(self.run_fixture(mutate, rejected)["mismatch_count"], 0)

    def test_dispatch_with_missing_client_echo_remains_unresolved(self):
        def mutate(e):
            c = e["client.jsonl"][0]
            c.update(outcome="stream_failure", terminal=False, upstream_attempt_id=None)
        self.assertGreater(self.run_fixture(mutate)["unresolved_count"], 0)

    def test_provider_error_trace_without_mock_row_is_not_an_undispatched_reject(self):
        rejected = [client_row(outcome="gateway_reject", terminal=False, status=503, upstream_attempt_id=None)]
        for trace in ("chatcmpl-coreqa-" + "f"*32, None):
            def mutate(e):
                row = {"request_id": "hot-0", "user_id": 5301, "log_id": 1, "type": 5, "quota": 0}
                if trace is not None:
                    row["upstream_request_id"] = trace
                e["usage.jsonl"].append(row)
            result = self.run_fixture(mutate, rejected)
            self.assertEqual(result["undispatched_rejects_checked"], 0)
            self.assertGreater(result["unresolved_count"], 0)
            self.assertIn("error_log_reveals_unmatched_upstream_attempt", [e["reason"] for e in result["errors"]])

    def test_wrong_price_not_believed_even_when_money_log_and_wallet_agree(self):
        def mutate(e):
            r, log = e["receipts.jsonl"][0], e["usage.jsonl"][0]
            r["actual_quota"], log["quota"] = 15, 15
            e["ledger.jsonl"][1].update(delta=-5, idempotency_key="billing:settle:hot-0:5")
            e["balances-after.csv"] = "5301|999985|999985|0|0|15\n5302|1000000|1000000|0|0|0\n"
            e["tokens-after.jsonl"][0].update(remain_quota=999985, used_quota=15)
        for marked in (False, True):
            with self.subTest(explicit_strict=marked):
                def change(evidence):
                    mutate(evidence)
                    if marked:
                        log = evidence["usage.jsonl"][0]
                        quote = json.loads(log["other"])
                        quote["admin_info"] = {"accounting_mode": "strict"}
                        log["other"] = json.dumps(quote)
                self.assertIn("charge_differs_from_independent_price_oracle",
                              [e["reason"] for e in self.run_fixture(change)["errors"]])

    def test_duplicate_json_key_and_forged_transport_id_fail_closed(self):
        result = self.run_fixture(lambda e: e.update({"client.jsonl": '{"request_id":"fake","request_id":"hot-0"}\n'}))
        self.assertGreater(result["mismatch_count"], 0)
        result = self.run_fixture(lambda e: e["client.jsonl"][0].pop("request_id"))
        self.assertGreater(result["mismatch_count"], 0)


class AccountingModeTest(unittest.TestCase):
    def setUp(self):
        self.clients = [client_row(), client_row(account="control")]

    def reconcile_fixture(self, evidence, expected_mode=None):
        with tempfile.TemporaryDirectory() as d:
            root = pathlib.Path(d)
            write_export(root, evidence)
            return reconcile(root, expected_mode)

    def test_strict_legacy_and_explicit_speed_modes(self):
        for mode, fixture in (("strict", declare_accounting(export_fixture(self.clients), "strict")),
                              ("speed_first", speed_fixture(self.clients))):
            with self.subTest(mode=mode):
                result = self.reconcile_fixture(fixture, mode)
                self.assertEqual((result["mismatch_count"], result["unresolved_count"]), (0, 0))
                self.assertEqual(result["accounting_mode"], mode)
                self.assertEqual(result["receipt_states"], {"settled": 2})
                self.assertEqual(result["paired_first_timings"], 2)
        self.assertEqual(self.reconcile_fixture(export_fixture(self.clients))["mismatch_count"], 0)

    def test_strict_usage_accepts_current_nested_marker_without_replacing_id_proof(self):
        evidence = declare_accounting(export_fixture(self.clients), "strict")
        for row in evidence["usage.jsonl"]:
            quote = json.loads(row["other"])
            quote.update(billing_source="wallet", admin_info={"accounting_mode": "strict"})
            row["other"] = json.dumps(quote)
        result = self.reconcile_fixture(evidence, "strict")
        self.assertEqual((result["mismatch_count"], result["unresolved_count"]), (0, 0))
        self.assertEqual(result["success_checked"], 2)

        log = evidence["usage.jsonl"][0]
        log["upstream_request_id"] = evidence["usage.jsonl"][1]["upstream_request_id"]
        result = self.reconcile_fixture(evidence, "strict")
        self.assertIn("usage_upstream_attempt_mismatch", [error["reason"] for error in result["errors"]])

    def test_strict_usage_rejects_conflicting_aliased_or_malformed_metadata(self):
        strict = {"accounting_mode": "strict"}
        event = "speed:settle:control-0"
        cases = [
            ({"accounting_mode": marker}, {})
            for marker in ("speed_first", "speed-first", "speed", "STRICT", "unknown", "", None, True)
        ] + [
            (None, {}), ([], {}), ("strict", {}),
            ({"accounting_event": event}, {}), ({"accounting_state": "accepted"}, {}),
            ({**strict, "accounting_event": event}, {}), ({**strict, "accounting_event": None}, {}),
            ({**strict, "accounting_state": "accepted"}, {}), ({**strict, "accounting_state": None}, {}),
            (strict, {"accounting_mode": "strict"}), (strict, {"accounting_event": None}),
            (strict, {"accounting_state": "accepted"}),
        ]
        for admin, public in cases:
            with self.subTest(admin=admin, public=public):
                evidence = declare_accounting(export_fixture(self.clients), "strict")
                for row, metadata, misplaced in zip(evidence["usage.jsonl"], (strict, admin), ({}, public)):
                    quote = json.loads(row["other"])
                    quote["admin_info"] = metadata
                    quote.update(misplaced)
                    row["other"] = json.dumps(quote)
                result = self.reconcile_fixture(evidence, "strict")
                mismatches = [e["request_id"] for e in result["errors"]
                              if e["reason"] == "usage_accounting_mode_or_receipt_mismatch"]
                self.assertEqual(mismatches, ["control-0"])

    def test_mode_cannot_be_selected_by_missing_or_other_tables(self):
        with self.subTest(mode="malformed"):
            evidence = speed_fixture(self.clients)
            evidence["accounting-mode.json"]["mode"] = "unexpected"
            self.assertGreater(self.reconcile_fixture(evidence)["mismatch_count"], 0)
        with self.subTest(mode="missing"):
            evidence = speed_fixture(self.clients)
            del evidence["accounting-mode.json"]
            self.assertGreater(self.reconcile_fixture(evidence)["mismatch_count"], 0)
        for mode, evidence in (("strict", speed_fixture(self.clients)),
                               ("speed_first", declare_accounting(export_fixture(self.clients), "strict"))):
            with self.subTest(mode=mode):
                self.assertGreater(self.reconcile_fixture(evidence, mode)["mismatch_count"], 0)
        for runtime in ("accounting_mode=strict", "accounting_mode=speed_first accounting_mode=speed_first",
                        "accounting_mode=speed_first reservation_mode=enforce core_profile=off account_cap=0",
                        "accounting_mode=speed_first reservation_mode=off core_profile=core-v1 account_cap=1"):
            evidence = speed_fixture(self.clients)
            evidence["runtime-config.txt"] = runtime
            self.assertGreater(self.reconcile_fixture(evidence)["mismatch_count"], 0)
        strict = declare_accounting(export_fixture(self.clients), "strict")
        strict["accounting-export.jsonl"][0]["speed_count"] = 1
        self.assertGreater(self.reconcile_fixture(strict, "strict")["mismatch_count"], 0)

    def test_speed_mode_rejects_missing_extra_mixed_or_wrong_evidence(self):
        def add_receipt(evidence, **updated):
            evidence["speed-receipts.jsonl"].append(dict(evidence["speed-receipts.jsonl"][0], **updated))
            evidence["accounting-export.jsonl"][0]["speed_count"] += 1

        def change_log_state(evidence):
            log = evidence["usage.jsonl"][0]
            quote = json.loads(log["other"])
            quote["admin_info"]["accounting_state"] = "failed"
            log["other"] = json.dumps(quote)

        def wrong_price_with_matching_books(evidence):
            evidence["speed-receipts.jsonl"][0]["quota"] = 15
            evidence["ledger.jsonl"][0]["delta"] = -15
            evidence["usage.jsonl"][0]["quota"] = 15
            evidence["balances-after.csv"] = "5301|999985|999985|0|0|15\n5302|999986|999986|0|0|14\n"
            evidence["tokens-after.jsonl"][0].update(remain_quota=999985, used_quota=15)

        for name, damage in (
            ("missing", lambda e: e["speed-receipts.jsonl"].pop()),
            ("empty", lambda e: e["speed-receipts.jsonl"].clear()),
            ("missing independent snapshot", lambda e: e.pop("accounting-export.jsonl")),
            ("foreign request", lambda e: add_receipt(e, request_id="extra", event_id="speed:settle:extra")),
            ("second durable copy of retry", add_receipt),
            ("new event for existing request", lambda e: add_receipt(e, event_id="speed:adjust:hot-0")),
            ("adjustment", lambda e: e["speed-receipts.jsonl"][0].update(adjustment=True)),
            ("wrong user", lambda e: e["speed-receipts.jsonl"][0].update(user_id=5302)),
            ("wrong key", lambda e: e["speed-receipts.jsonl"][0].update(token_id=5402)),
            ("wrong source", lambda e: e["speed-receipts.jsonl"][0].update(funding_source="subscription")),
            ("wrong amount", lambda e: e["speed-receipts.jsonl"][0].update(quota=15)),
            ("legacy row mixed in", lambda e: e["receipts.jsonl"].append(owner_row("hot-0", 5301, 5401))),
            ("display rejected enqueue", change_log_state),
            ("ledger retry duplicated", lambda e: e["ledger.jsonl"].append(dict(e["ledger.jsonl"][0], ledger_id=3))),
            ("nonzero final PEL", lambda e: e["speed-drain-final.json"]["counts"].update(consumer_group_pending=1)),
            ("wrong final PID", lambda e: e["speed-drain-final.json"].update(redis_pid=1235)),
            ("same PID different run", lambda e: e["speed-drain-final.json"].update(redis_run_id="b" * 40)),
            ("wrong group", lambda e: e["speed-drain-final.json"]["keys"].update(group="other")),
            ("missing before load", lambda e: e.pop("speed-redis-ready.json")),
            ("one zero at pre-shutdown", lambda e: e["drain.jsonl"].pop()),
            ("malformed earlier sample", lambda e: e["drain.jsonl"].insert(0, {"speed_settlement": None})),
            ("offline queue not observed", lambda e: e["speed-drain-final.json"].update(source="offline")),
        ):
            with self.subTest(case=name):
                evidence = speed_fixture(self.clients)
                damage(evidence)
                result = self.reconcile_fixture(evidence, "speed_first")
                self.assertGreater(result["mismatch_count"] + result["unresolved_count"], 0)
        evidence = speed_fixture(self.clients)
        wrong_price_with_matching_books(evidence)
        self.assertIn("charge_differs_from_independent_price_oracle",
                      [error["reason"] for error in self.reconcile_fixture(evidence, "speed_first")["errors"]])

    def test_live_redis_reply_requires_identity_named_counts_and_zero_post_shutdown(self):
        pid, run_id = 1234, "a" * 40
        raw = [str(pid), run_id, 3, 1, 2]
        self.assertEqual(speed_witness(raw, pid, run_id, "before_load")["counts"],
                         {"settlement_stream_length": 3, "consumer_group_pending": 1, "dead_letter_stream_length": 2})
        for reply, phase in ((raw, "post_shutdown"), (None, "pre_shutdown"),
                             (["1235", run_id, 0, 0, 0], "pre_shutdown"),
                             ([str(pid), "b" * 40, 0, 0, 0], "pre_shutdown"),
                             ([str(pid), run_id, 0, False, 0], "pre_shutdown"),
                             ([str(pid), run_id, 0, -1, 0], "pre_shutdown")):
            with self.subTest(reply=reply, phase=phase), self.assertRaises(ValueError):
                speed_witness(reply, pid, run_id, phase)

    def test_speed_unsent_client_is_not_a_partial_success(self):
        evidence = speed_fixture(self.clients + [client_row(1, outcome="generator_unsent",
                                                             request_id=None, upstream_attempt_id=None)])
        result = self.reconcile_fixture(evidence, "speed_first")
        self.assertEqual(result["unresolved_count"], 1)

    def test_original_failed_report_cannot_be_overwritten(self):
        with tempfile.TemporaryDirectory() as d:
            root = pathlib.Path(d)
            original = b'{"mismatch_count":91800}\n'
            (root / "reconciliation.json").write_bytes(original)
            with self.assertRaises(FileExistsError):
                write_reconciliation(root, {"mismatch_count": 0})
            self.assertEqual((root / "reconciliation.json").read_bytes(), original)


if __name__ == "__main__":
    unittest.main()
