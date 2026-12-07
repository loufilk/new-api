"""Mutation cases for original owner, escrow, Key, outbox and exact CH tuple checks."""
import copy
import hashlib
import json
import unittest

from reconcile import digest, verify_batches, verify_finances, verify_projection, verify_traces


def financial_fixture():
    fixture = {"keys": {"hot": {"user_id": 1, "token_id": 11, "billing_path": "funded_lane",
                               "token_revision": 1, "user_auth_version": 1, "user_revision": 1, "max_tokens": 16},
                        "control": {"user_id": 2, "token_id": 22, "billing_path": "wallet", "max_tokens": 64}},
               "pricing": {"prompt_tokens": 128, "completion_tokens": 16, "actual_quota": 14}, "channel_id": 3}
    binding = {"lane_id": "lane1", "funding_epoch": 1, "holder_generation": 1,
               "user_id": 1, "token_id": 11, "token_fingerprint": "a" * 64,
               "token_revision": 1, "user_auth_version": 1, "user_revision": 1}
    owner = {"request_id": "hot1", "user_id": 1, "token_id": 11, "token_fingerprint": "a" * 64,
        "source": "lane_paid_v1", "state": "lane_settled_v1", "actual_quota": 14,
        "pre_consumed": 20, "source_held": 20, "token_held": 20, "paid": 20, "bonus": 0, "reward": 0,
        "lane_id_v1": "lane1", "lane_epoch_v1": 1, "lane_generation_v1": 1,
        "lane_token_revision_v1": 1, "lane_user_auth_version_v1": 1, "lane_user_revision_v1": 1,
        "next_retry_at": 0, "settlement_log_retry_at": 0}
    control = {**owner, "request_id": "control1", "user_id": 2, "token_id": 22, "source": "wallet", "state": "settled"}
    grant = {**binding, "paid_budget": 100, "key_budget": 100, "paid_available": 0, "key_available": 0,
        "held": 0, "spent": 14, "paid_returned": 86, "key_returned": 86, "open_requests": 0,
        "phase": "drained", "funding_transfer_id": "fund1"}
    funding = {**binding, "transfer_id": "fund1", "amount": 100, "paid_before": 1000, "paid_after": 900,
        "key_remaining_before": 1000, "key_remaining_after": 900, "ledger_operation_id": 1}
    returned = {**binding, "return_id": "return1", "funding_transfer_id": "fund1", "amount": 86,
        "paid_before": 900, "paid_after": 986, "key_remaining_before": 900, "key_remaining_after": 986, "ledger_operation_id": 2}
    event = {**binding, "request_id": "hot1", "channel_id": 3, "actual_quota": 14, "reserved_quota": 20,
        "prompt_tokens": 128, "completion_tokens": 16, "total_tokens": 144, "quote_digest": "b" * 64,
        "paid_available_before": 80, "paid_available_after": 86, "key_available_before": 80, "key_available_after": 86,
        "held_before": 20, "held_after": 0, "spent_before": 0, "spent_after": 14, "open_before": 1, "open_after": 0}
    data = {"owners": [owner, control], "grants": [grant], "funding-transfers": [funding], "used-returns": [returned], "returns": [],
        "settlements": [event], "cancellations": [], "usage-evidence": [{"request_id": "hot1", "review_reason": "",
            "rounded_quota_decimal": "14", "quote_digest": "b" * 64, "reserved_quota": 20}],
        "ledger": [], "usage": [], "wallets-before": [], "wallets-after": [], "tokens-before": [], "tokens-after": [],
        "outbox": [], "pg-applied": [], "pg-buckets": [], "deliveries": [], "sinks": [], "ch-current": [], "ch-raw": [], "ch-conflicts": []}
    data["lane-applied"] = [{field: event[field] for field in ("request_id", "lane_id", "funding_epoch", "holder_generation", "user_id", "token_id", "channel_id", "actual_quota", "prompt_tokens", "completion_tokens", "total_tokens")}]
    data["lane-pending"] = []
    data["lane-log-pending"] = []
    data["lane-totals"] = [{**binding, "channel_id": 3, "request_count": 1, "total_quota": 14,
                           "prompt_tokens": 128, "completion_tokens": 16, "total_tokens": 144}]
    for op, uid, rid, delta, before, after in ((1, 1, "", -100, 1000, 900), (2, 1, "", 86, 900, 986),
                                             (3, 2, "control1", -20, 1000, 980), (4, 2, "control1", 6, 980, 986)):
        data["ledger"].append({"ledger_id": op, "operation_id": op, "user_id": uid, "request_id": rid,
            "delta": delta, "balance_before": before, "balance_after": after, "account": "paid",
            "reference_type": "relay" if rid else "lane_allocation", "reference_id": rid or "fund1"})
    clients, mocks = [], []
    context = {"endpoint": "https://127.0.0.1:57999", "database": "newapi_analytics", "table": "billing_events",
               "namespace": "fundedqa", "sink_id": "fundedqa"}
    data["sinks"] = [{"sink_id": context["sink_id"], "destination_hash": digest([
        context["endpoint"], context["database"], context["table"], context["namespace"]])}]
    traces = []
    for who, rid, uid, tid, source in (("hot", "hot1", 1, 11, "lane_paid_v1"), ("control", "control1", 2, 22, "wallet")):
        limit = fixture["keys"][who]["max_tokens"]
        body = json.dumps({"model": "gpt-4o-mini", "max_tokens": limit, "messages": [{"content": who + "marker"}]}).encode()
        body_digest = hashlib.sha256(body).digest()
        clients.append({"request_id": rid, "account": who, "fixture_id": who + "marker", "outcome": "success",
                        "requested_max_tokens": limit, "upstream_attempt_id": who + "attempt"})
        mocks.append({"fixture_id": who + "marker", "upstream_attempt_id": who + "attempt", "terminal": True,
                      "requested_max_tokens": limit, "request_body_sha256": body_digest.hex()})
        if who == "hot":
            owner["lane_quote_v1"] = json.dumps({"version": 2, "output_limit": limit, "outbound_digest": list(body_digest)})
        data["usage"].append({"request_id": rid, "user_id": uid, "token_id": tid, "channel_id": 3,
            "type": 2, "quota": 14, "prompt_tokens": 128, "completion_tokens": 16, "upstream_request_id": who + "attempt"})
        data["wallets-before"].append({"id": uid, "quota": 1000, "quota_paid": 1000, "quota_bonus": 0, "quota_reward": 0, "used_quota": 0})
        data["wallets-after"].append({"id": uid, "quota": 986, "quota_paid": 986, "quota_bonus": 0, "quota_reward": 0, "used_quota": 14})
        data["tokens-before"].append({"id": tid, "user_id": uid, "remain_quota": 1000, "used_quota": 0})
        data["tokens-after"].append({"id": tid, "user_id": uid, "remain_quota": 986, "used_quota": 14})
        payload_hash = digest([1, rid, uid, tid, source, 14, 1000])
        data["outbox"].append({"request_id": rid, "user_id": uid, "token_id": tid, "source": source,
            "actual_quota": 14, "settled_at": 1000, "version": 1, "payload_hash": payload_hash, "delivered_at": 1001, "created_at": 1000})
        data["pg-applied"].append({"request_id": rid, "payload_hash": payload_hash})
        data["pg-buckets"].append({"bucket_start": 900, "user_id": uid, "token_id": tid, "source": source, "request_count": 1, "total_quota": 14})
        data["deliveries"].append({"request_id": rid, "sink_id": "fundedqa", "payload_hash": payload_hash,
            "generation": 1, "delivered_at": 1002, "lease_until": 1100, "failure_code": "", "retry_after": 0})
        wire = {"namespace": "fundedqa", "request_id": rid, "user_id": uid, "source": source,
                "actual_quota": 14, "settled_at": 1000, "version": 1,
                "payload_hash": digest(["fundedqa", rid, uid, source, 14, 1000, 1])}
        data["ch-current"].append(copy.deepcopy(wire))
        data["ch-raw"].append(copy.deepcopy(wire))
        traces.append({"schema": "funded-lanes-trace-v1", "request_id": rid, "phase": "terminal", "source": source,
            "user_id": uid, "token_id": tid, "root_wallet_lock_count": 0 if who == "hot" else 3,
            "root_token_lock_count": 0 if who == "hot" else 2, "lane_id": "lane1", "funding_epoch": 1, "holder_generation": 1,
            "reserve_ms": 1, "dispatch_ms": 1, "observe_ms": 1, "settle_ms": 1, "settlement_queue_ms": 1,
            "batch_size": 1, "batch_id": rid})
    limits = {"max_lane_root_wallet_locks": 0, "max_lane_root_token_locks": 0, "max_settlement_queue_p95_ms": 50}
    return fixture, clients, mocks, data, context, traces, limits


class OriginalIdentityTests(unittest.TestCase):
    def test_original_lane_and_ordinary_wallet_reconcile(self):
        fixture, clients, mocks, data, context, traces, limits = financial_fixture()
        owners, summary = verify_finances(fixture, clients, mocks, data)
        self.assertEqual(summary, {"owners": 2, "lane_settled": 1, "ordinary_settled": 1, "refunded": 0, "closed_grants": 1, "quota": 28})
        self.assertEqual(verify_projection(owners, data, context)["settled_original_ids"], 2)
        self.assertEqual(verify_traces(fixture, clients, owners, traces, limits)["lane_root_wallet_locks"], 0)

    def test_aggregate_equal_wrong_original_key_is_rejected(self):
        fixture, clients, mocks, data, *_ = financial_fixture()
        data["owners"][0]["token_id"] = 22
        with self.assertRaisesRegex(ValueError, "original account or Key"):
            verify_finances(fixture, clients, mocks, data)

    def test_recovery_without_client_response_id_keeps_unique_actual_attempt_mapping(self):
        fixture, clients, mocks, data, *_ = financial_fixture()
        clients[0].update(request_id=None, outcome="client_error")
        _, summary = verify_finances(fixture, clients, mocks, data)
        self.assertEqual(summary["lane_settled"], 1)

    def test_upstream_fallback_cannot_override_known_original_client_id(self):
        fixture, clients, mocks, data, *_ = financial_fixture()
        data["owners"][0]["request_id"] = "second_owner"
        data["usage"][0]["request_id"] = "second_owner"
        with self.assertRaisesRegex(ValueError, "known original client request ID"):
            verify_finances(fixture, clients, mocks, data)

    def test_one_real_attempt_cannot_acquire_two_financial_owners(self):
        fixture, clients, mocks, data, *_ = financial_fixture()
        clients[0].update(request_id=None, outcome="client_error")
        data["owners"].append({**data["owners"][0], "request_id": "second_owner"})
        data["usage"].append({**data["usage"][0], "request_id": "second_owner"})
        with self.assertRaisesRegex(ValueError, "arrival was assigned multiple financial owners"):
            verify_finances(fixture, clients, mocks, data)

    def test_lane_success_cannot_silently_fallback_to_wallet(self):
        fixture, clients, mocks, data, *_ = financial_fixture()
        data["owners"][0]["source"] = "wallet"
        with self.assertRaisesRegex(ValueError, "bypassed"):
            verify_finances(fixture, clients, mocks, data)

    def test_closed_grant_needs_original_return_receipt(self):
        fixture, clients, mocks, data, *_ = financial_fixture()
        data["used-returns"] = []
        with self.assertRaisesRegex(ValueError, "funding and one reconciled close"):
            verify_finances(fixture, clients, mocks, data)

    def test_original_key_used_must_include_settled_lane_spend(self):
        fixture, clients, mocks, data, *_ = financial_fixture()
        data["tokens-after"][0]["used_quota"] = 0
        with self.assertRaisesRegex(ValueError, "finite Key accounting"):
            verify_finances(fixture, clients, mocks, data)

    def test_actual_outbound_body_must_match_original_frozen_quote(self):
        fixture, clients, mocks, data, *_ = financial_fixture()
        mocks[0]["request_body_sha256"] = "f" * 64
        with self.assertRaisesRegex(ValueError, "actual upstream body"):
            verify_finances(fixture, clients, mocks, data)

    def test_actual_output_limit_cannot_change_with_equal_billed_usage(self):
        fixture, clients, mocks, data, *_ = financial_fixture()
        mocks[0]["requested_max_tokens"] = 15
        with self.assertRaisesRegex(ValueError, "actual upstream output limit"):
            verify_finances(fixture, clients, mocks, data)

    def test_frozen_output_limit_must_match_client_and_upstream(self):
        fixture, clients, mocks, data, *_ = financial_fixture()
        quote = json.loads(data["owners"][0]["lane_quote_v1"])
        quote["output_limit"] = 17
        data["owners"][0]["lane_quote_v1"] = json.dumps(quote)
        with self.assertRaisesRegex(ValueError, "frozen quote"):
            verify_finances(fixture, clients, mocks, data)

    def test_pending_lane_cannot_be_released_by_ttl(self):
        fixture, clients, mocks, data, *_ = financial_fixture()
        data["owners"][0]["state"] = "lane_unknown_v1"
        with self.assertRaisesRegex(ValueError, "unresolved"):
            verify_finances(fixture, clients, mocks, data)

    def test_never_dispatched_cancellation_cannot_have_an_actual_upstream_attempt(self):
        fixture, clients, mocks, data, *_ = financial_fixture()
        clients[0]["outcome"] = "client_error"
        data["owners"][0].update(state="lane_refunded_v1", actual_quota=0)
        data["usage"] = data["usage"][1:]
        with self.assertRaisesRegex(ValueError, "cancellation already reached the actual upstream"):
            verify_finances(fixture, clients, mocks, data)

    def test_pending_lane_display_job_prevents_final_snapshot_acceptance(self):
        fixture, clients, mocks, data, *_ = financial_fixture()
        data["lane-log-pending"].append({"request_id": "hot1", "next_retry_at": 0, "attempts": 32})
        with self.assertRaisesRegex(ValueError, "usage log corrections remain pending"):
            verify_finances(fixture, clients, mocks, data)

    def test_root_wallet_lock_must_be_measured_zero_for_lane(self):
        fixture, clients, mocks, data, _, traces, limits = financial_fixture()
        owners, _ = verify_finances(fixture, clients, mocks, data)
        traces[0]["root_wallet_lock_count"] = 1
        with self.assertRaisesRegex(ValueError, "root wallet/Key write lock"):
            verify_traces(fixture, clients, owners, traces, limits)

    def test_missing_trace_does_not_infer_no_root_locks(self):
        fixture, clients, mocks, data, _, traces, limits = financial_fixture()
        owners, _ = verify_finances(fixture, clients, mocks, data)
        with self.assertRaisesRegex(ValueError, "actual per-ID"):
            verify_traces(fixture, clients, owners, traces[1:], limits)

    def test_no_successful_lane_request_cannot_claim_zero_locks(self):
        fixture, clients, mocks, data, _, traces, limits = financial_fixture()
        owners, _ = verify_finances(fixture, clients, mocks, data)
        ordinary = [row for row in clients if row["account"] == "control"]
        with self.assertRaisesRegex(ValueError, "no successful funded lane request"):
            verify_traces(fixture, ordinary, owners, traces[1:], limits)


class ProjectionIntegrityTests(unittest.TestCase):
    def test_identical_ch_replay_preserves_one_canonical_charge(self):
        fixture, clients, mocks, data, context, *_ = financial_fixture()
        owners, _ = verify_finances(fixture, clients, mocks, data)
        data["ch-raw"].append(copy.deepcopy(data["ch-raw"][0]))
        self.assertEqual(verify_projection(owners, data, context)["identical_replays"], 1)

    def test_conflicting_raw_payload_with_copied_hash_fails(self):
        fixture, clients, mocks, data, context, *_ = financial_fixture()
        owners, _ = verify_finances(fixture, clients, mocks, data)
        data["ch-raw"][0]["actual_quota"] = 15
        with self.assertRaisesRegex(ValueError, "conflicting replay"):
            verify_projection(owners, data, context)

    def test_equal_total_with_swapped_ch_request_ids_fails(self):
        fixture, clients, mocks, data, context, *_ = financial_fixture()
        owners, _ = verify_finances(fixture, clients, mocks, data)
        data["ch-current"][0]["request_id"], data["ch-current"][1]["request_id"] = data["ch-current"][1]["request_id"], data["ch-current"][0]["request_id"]
        with self.assertRaisesRegex(ValueError, "canonical full tuple"):
            verify_projection(owners, data, context)

    def test_ordinary_only_outbox_does_not_cover_lane_success(self):
        fixture, clients, mocks, data, context, *_ = financial_fixture()
        owners, _ = verify_finances(fixture, clients, mocks, data)
        data["outbox"] = data["outbox"][1:]
        with self.assertRaisesRegex(ValueError, "IDs differ"):
            verify_projection(owners, data, context)


class BatchObservationTests(unittest.TestCase):
    def trace(self):
        return {"request_ids": ["control1"], "batch_size": 1, "ticket_count": 1, "settlement_calls": 1,
                "oldest_queue_wait_ms": 10, "settle_ms": 3, "root_wallet_lock_acquisitions": 1,
                "root_token_lock_acquisitions": 1, "sql_statements": 20,
                "requests": [{"request_id": "control1", "root_wallet_lock_share": 1,
                              "root_token_lock_share": 1, "sql_statement_share": 20}]}

    def test_actual_batch_lock_allocation_matches_original_owner(self):
        fixture, clients, mocks, data, *_ = financial_fixture()
        owners, _ = verify_finances(fixture, clients, mocks, data)
        result = verify_batches(fixture, clients, owners, [self.trace()])
        self.assertEqual(result["actual_wallet_locks"], 1)
        self.assertEqual(result["actual_settlement_sql_statements"], 20)

    def test_shared_lock_work_cannot_be_reported_as_zero(self):
        fixture, clients, mocks, data, *_ = financial_fixture()
        owners, _ = verify_finances(fixture, clients, mocks, data)
        row = self.trace()
        row["requests"][0]["root_wallet_lock_share"] = 0
        with self.assertRaisesRegex(ValueError, "allocated work"):
            verify_batches(fixture, clients, owners, [row])

    def test_success_alone_does_not_prove_microbatch_was_called(self):
        fixture, clients, mocks, data, *_ = financial_fixture()
        owners, _ = verify_finances(fixture, clients, mocks, data)
        with self.assertRaisesRegex(ValueError, "actual terminal batch"):
            verify_batches(fixture, clients, owners, [])


if __name__ == "__main__":
    unittest.main()
