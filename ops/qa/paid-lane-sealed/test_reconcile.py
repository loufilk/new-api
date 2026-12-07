"""Synthetic offline regression source. Not run while the owner's test hold is active.

These fixtures are deliberately authored examples, NOT recorded SQL/HTTP results.
No test opens PG/Redis, starts a service, invokes git or makes network requests.
"""
import copy
import importlib.util
import json
import unittest
from pathlib import Path
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("sealed_reconcile", Path(__file__).with_name("reconcile.py"))
reconcile = importlib.util.module_from_spec(spec)
spec.loader.exec_module(reconcile)


def synthetic_fixture():
    bind = {"lane_id": "synthetic_lane", "funding_epoch": 1, "holder_generation": 1,
            "user_id": 1, "token_id": 2, "token_fingerprint": "a" * 64,
            "token_revision": 1, "user_auth_version": 1, "user_revision": 1}
    unused = dict(bind, lane_id="synthetic_unused")
    zero = {"paid_available": 1000, "key_available": 1000, "held": 0, "spent": 0,
            "open_requests": 0, "paid_returned": 0, "key_returned": 0}
    q = "b" * 64
    names = ["settled", "unknown", "review", "refunded"]
    caps = [100, 50, 40, 20]
    owners = []
    for name, cap in zip(names, caps):
        usage = None
        actual = 0
        if name in ("settled", "review"):
            actual = 60 if name == "settled" else 70
            usage = {"proof_kind": "native_openai_chat_buffered_v1", "quote_digest": q,
                     "outbound_digest": "c" * 64, "terminal_response_digest": "d" * 64,
                     "prompt_tokens": 40, "completion_tokens": 20, "total_tokens": 60,
                     "reserved_quota": cap, "rounded_quota_decimal": str(actual),
                     "review_reason": "" if name == "settled" else "reserved_quota_exceeded"}
        owners.append({"request_id": name, "binding": dict(bind), "source": "lane_paid_v1",
                       "state": "lane_" + name + "_v1", "source_held": cap, "token_held": cap,
                       "pre_consumed": cap, "paid": cap, "bonus": 0, "reward": 0,
                       "actual_quota": actual, "quote_digest": q, "channel_id": 9, "usage": usage,
                       "subscription_id": 0, "subscription_period": 0, "task_id": 0, "task_public_id": "",
                       "settlement_recovery": "", "next_retry_at": 0, "settlement_log_retry_at": 0})
    funding, ledger = [], []
    for seq, b, tid, amount, before, after in (
            (1, bind, "allocation_one", 1000, 10000, 9000),
            (2, unused, "allocation_two", 200, 9000, 8800)):
        funding.append({"transfer_id": tid, "binding": dict(b), "sequence": seq, "amount": amount,
                        "paid_before": before, "paid_after": after, "key_remaining_before": before,
                        "key_remaining_after": after, "key_used": 7, "ledger_operation_id": seq})
        ledger.append({"operation_id": seq, "user_id": 1, "operation": "debit",
                       "idempotency_key": "lane:allocation:v1:" + tid, "account": "paid", "delta": -amount,
                       "balance_before": before, "balance_after": after, "reason": "lane_allocation_v1",
                       "reference_type": "lane_allocation", "reference_id": tid, "request_id": ""})
    returned = {"return_id": "return_two", "binding": dict(unused), "funding_transfer_id": "allocation_two",
                "sequence": 3, "amount": 200, "paid_before": 8800, "paid_after": 9000,
                "key_remaining_before": 8800, "key_remaining_after": 9000, "key_used": 7, "ledger_operation_id": 3}
    ledger.append({"operation_id": 3, "user_id": 1, "operation": "credit",
                   "idempotency_key": "lane:unused-return:v1:return_two", "account": "paid", "delta": 200,
                   "balance_before": 8800, "balance_after": 9000, "reason": "lane_unused_return_v1",
                   "reference_type": "lane_unused_return", "reference_id": "return_two", "request_id": ""})
    movements, now = [], dict(zero)
    for seq, owner in enumerate(owners, 4):
        after = dict(now)
        cap = owner["source_held"]
        after["paid_available"] -= cap
        after["key_available"] -= cap
        after["held"] += cap
        after["open_requests"] += 1
        movements.append({"request_id": owner["request_id"], "binding": dict(bind), "sequence": seq,
                          "action": "reserve", "before": dict(now), "after": after})
        now = after
    after = dict(now, paid_available=830, key_available=830, held=110, spent=60, open_requests=3)
    settlement = {"request_id": "settled", "binding": dict(bind), "sequence": 8,
                  "before": dict(now), "after": after, "reserved_quota": 100, "actual_quota": 60,
                  "quote_digest": q, "channel_id": 9, "prompt_tokens": 40, "completion_tokens": 20, "total_tokens": 60}
    now = after
    after = dict(now, paid_available=850, key_available=850, held=90, open_requests=2)
    movements.append({"request_id": "refunded", "binding": dict(bind), "sequence": 9,
                      "action": "refund", "before": dict(now), "after": after})
    final = after
    replay = {"grant": dict(final), "root_paid": 9000, "root_key_remaining": 9000, "root_key_used": 7,
              "owner_state": "lane_settled_v1", "actual_quota": 60}
    contract = {"schema": "paid-lane-reconcile-contract/v1", "purpose": "synthetic-isolated-only",
                "fixture": "synthetic_all_transitions", "commit": "1" * 40, "tree": "2" * 40,
                "capture_sha256": "3" * 64, "harness_sha256": "4" * 64,
                "expected_request_ids": names + ["rejected"]}
    capture = {"schema": "paid-lane-reconcile-capture/v1", "purpose": "synthetic-isolated-only",
               "fixture": contract["fixture"], "commit": contract["commit"], "tree": contract["tree"],
               "grants": [{"binding": dict(bind), "funding_transfer_id": "allocation_one", "paid_budget": 1000,
                           "key_budget": 1000, "phase": "stopped", "final": dict(final)},
                          {"binding": dict(unused), "funding_transfer_id": "allocation_two", "paid_budget": 200,
                           "key_budget": 200, "phase": "drained", "final": dict(zero, paid_available=0,
                            key_available=0, paid_returned=200, key_returned=200)}],
               "funding": funding, "ledger": ledger, "returns": [returned], "owners": owners,
               "movements": movements, "settlements": [settlement],
               "dispatches": [{"request_id": name, "attempts": 1} for name in names[:3]],
               "wallets": [{"user_id": 1, "paid_before": 10000, "paid_after": 9000}],
               "keys": [{"token_id": 2, "user_id": 1, "token_fingerprint": "a" * 64,
                         "remaining_before": 10000, "remaining_after": 9000, "used_before": 7, "used_after": 7}],
               "rejections": [{"request_id": "rejected", "upstream_attempts": 0, "charged_quota": 0, "reserved_quota": 0}],
               "receipt_replays": [],
               "replays": [{"request_id": "settled", "operation": "settle", "binding": dict(bind),
                            "before": copy.deepcopy(replay), "after": copy.deepcopy(replay),
                            "upstream_attempt_delta": 0, "new_ledger_rows": 0, "new_settlement_events": 0}]}
    unused_snapshot = {"grant": copy.deepcopy(capture["grants"][1]["final"]), "root_paid": 9000,
                       "root_key_remaining": 9000, "root_key_used": 7}
    capture["receipt_replays"].append({"kind": "return", "reference_id": "return_two", "binding": dict(unused),
                                      "before": copy.deepcopy(unused_snapshot), "after": copy.deepcopy(unused_snapshot),
                                      "receipt_before": copy.deepcopy(returned), "receipt_after": copy.deepcopy(returned),
                                      "upstream_attempt_delta": 0, "new_ledger_rows": 0, "new_settlement_events": 0})
    return contract, capture


class SyntheticReconciliationTests(unittest.TestCase):
    def setUp(self):
        self.contract, self.capture = synthetic_fixture()

    def check(self):
        with patch.object(reconcile, "git", side_effect=["1" * 40, "2" * 40, ""]):
            return reconcile.validate(self.contract, self.capture, "3" * 64, "4" * 64, Path("not_opened"))

    def test_synthetic_consistency_is_not_runtime_or_money_safety_acceptance(self):
        result = self.check()
        self.assertEqual((5, 1, 2, 1), (result["request_count"], result["settled_count"],
                                      result["retained_count"], result["rejected_count"]))
        for field in ("physical_exactly_once_verified", "durability_verified", "price_recomputed",
                      "activation_allowed", "production_qualified"):
            self.assertIs(result[field], False)

    def test_mutations_rejected(self):
        mutations = {
            "missing_expected_id": lambda c: c["owners"].pop(),
            "duplicate_owner": lambda c: c["owners"].append(copy.deepcopy(c["owners"][0])),
            "wrong_generation": lambda c: c["owners"][0]["binding"].update(holder_generation=2),
            "wrong_funding_key": lambda c: c["funding"][0]["binding"].update(token_id=3),
            "wrong_wallet_origin": lambda c: c["ledger"][0].update(account="reward"),
            "missing_paid_receipt": lambda c: c["ledger"].pop(0),
            "wrong_key_debit": lambda c: c["funding"][0].update(key_remaining_after=9001),
            "boolean_quota": lambda c: c["owners"][0].update(source_held=True),
            "float_quota": lambda c: c["owners"][0].update(source_held=100.0),
            "unexpected_secret_field": lambda c: c["owners"][0].update(api_key="synthetic-forbidden-field"),
            "unknown_credited": lambda c: c["grants"][0]["final"].update(held=40, paid_available=900),
            "review_settled": lambda c: c["owners"][2].update(state="lane_settled_v1"),
            "unknown_amount": lambda c: c["owners"][1].update(actual_quota=1),
            "event_missing": lambda c: c["settlements"].clear(),
            "event_duplicate": lambda c: c["settlements"].append(copy.deepcopy(c["settlements"][0])),
            "event_wrong_grant": lambda c: c["settlements"][0]["binding"].update(lane_id="synthetic_unused"),
            "event_wrong_amount": lambda c: c["settlements"][0].update(actual_quota=61),
            "event_wrong_usage": lambda c: c["settlements"][0].update(completion_tokens=21),
            "event_wrong_quote": lambda c: c["settlements"][0].update(quote_digest="e" * 64),
            "event_wrong_channel": lambda c: c["settlements"][0].update(channel_id=10),
            "event_stale_prestate": lambda c: c["settlements"][0]["before"].update(spent=1),
            "wrong_settle_poststate": lambda c: c["settlements"][0]["after"].update(spent=61),
            "reserve_duplicate": lambda c: c["movements"].append(dict(c["movements"][0], sequence=10)),
            "reserve_after_settle": lambda c: c["movements"][0].update(sequence=10),
            "refund_after_dispatch": lambda c: c["dispatches"].append({"request_id": "refunded", "attempts": 1}),
            "return_wrong_origin": lambda c: c["returns"][0]["binding"].update(token_revision=2),
            "return_without_drained": lambda c: c["grants"][1].update(phase="stopped"),
            "return_missing": lambda c: c["returns"].clear(),
            "root_double_charge": lambda c: c["wallets"][0].update(paid_after=8940),
            "root_key_used_changed": lambda c: c["keys"][0].update(used_after=67),
            "replay_charges": lambda c: c["replays"][0]["after"].update(root_paid=8940),
            "replay_resends": lambda c: c["replays"][0].update(upstream_attempt_delta=1),
            "replay_event": lambda c: c["replays"][0].update(new_settlement_events=1),
            "return_replay_rebound": lambda c: c["receipt_replays"][0]["receipt_after"]["binding"].update(token_id=3),
            "return_replay_coerced_identity": lambda c: c["receipt_replays"][0]["receipt_after"]["binding"].update(user_id=True),
            "request_replay_coerced_identity": lambda c: c["replays"][0]["binding"].update(user_id=True),
            "return_replay_credit": lambda c: c["receipt_replays"][0]["after"].update(root_paid=9200),
            "return_replay_new_ledger": lambda c: c["receipt_replays"][0].update(new_ledger_rows=1),
            "ordinary_worker_retry": lambda c: c["owners"][0].update(next_retry_at=1),
            "subscription_owner": lambda c: c["owners"][0].update(subscription_id=1),
            "rejected_charged": lambda c: c["rejections"][0].update(charged_quota=1),
            "duplicate_dispatch": lambda c: c["dispatches"][0].update(attempts=2),
            "unexpected_capture_field": lambda c: c.update(dsn="synthetic-forbidden-field"),
        }
        for name, mutate in mutations.items():
            with self.subTest(name=name):
                self.contract, self.capture = synthetic_fixture()
                mutate(self.capture)
                with self.assertRaises(reconcile.Rejected):
                    self.check()

    def test_equal_but_unrelated_replay_snapshots_are_rejected(self):
        for stage in ("before", "after"):
            self.capture["replays"][0][stage]["root_paid"] = 8888
        with self.assertRaisesRegex(reconcile.Rejected, "replay_not_bound_to_final_capture"):
            self.check()

    def test_overflow_review_retains_original_hold(self):
        self.capture["owners"][2]["usage"].update(rounded_quota_decimal="2147483648", review_reason="quota_domain_overflow")
        self.capture["owners"][2]["actual_quota"] = 0
        self.assertEqual(2, self.check()["retained_count"])

    def test_contract_pins_capture_and_harness_separately(self):
        for field in ("capture_sha256", "harness_sha256"):
            with self.subTest(field=field):
                self.contract, self.capture = synthetic_fixture()
                self.contract[field] = "f" * 64
                with self.assertRaisesRegex(reconcile.Rejected, "unapproved_bytes"):
                    self.check()

    def test_duplicate_json_keys_fail_instead_of_last_value_wins(self):
        with self.assertRaisesRegex(reconcile.Rejected, "duplicate_json_key"):
            json.loads('{"amount":10,"amount":0}', object_pairs_hook=reconcile.no_duplicate_keys)

    def test_source_mismatch_and_dirty_source_rejected(self):
        for values in (["f" * 40], ["1" * 40, "f" * 40], ["1" * 40, "2" * 40, "?? local.py"]):
            with self.subTest(values=values), patch.object(reconcile, "git", side_effect=values):
                with self.assertRaises(reconcile.Rejected):
                    reconcile.validate(self.contract, self.capture, "3" * 64, "4" * 64, Path("not_opened"))


if __name__ == "__main__":
    unittest.main()
