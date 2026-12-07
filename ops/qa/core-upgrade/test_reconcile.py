"""Offline regression definitions, using only invented identity and money."""
import copy
import json
import pathlib
import tempfile
import unittest

from price_oracle import CONTRACT, OPTIONS
from reconcile import ACCOUNTS, CHANNEL, reconcile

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
        self.assertIn("charge_differs_from_independent_price_oracle", [e["reason"] for e in self.run_fixture(mutate)["errors"]])

    def test_duplicate_json_key_and_forged_transport_id_fail_closed(self):
        result = self.run_fixture(lambda e: e.update({"client.jsonl": '{"request_id":"fake","request_id":"hot-0"}\n'}))
        self.assertGreater(result["mismatch_count"], 0)
        result = self.run_fixture(lambda e: e["client.jsonl"][0].pop("request_id"))
        self.assertGreater(result["mismatch_count"], 0)


if __name__ == "__main__":
    unittest.main()
