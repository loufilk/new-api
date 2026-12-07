"""Counterexamples must fail raw admission evidence verification."""
import copy
import hashlib
import json
import pathlib
import tempfile
import unittest
from unittest.mock import patch

from account_cap_challenge import MOCK, verify_challenge
from price_oracle import CONTRACT, OPTIONS


def accepted_owner(request, token, state="settled", quota=14, held=42):
    return {"request_id": request, "user_id": 5301, "token_id": token, "source": "wallet", "state": state,
            "actual_quota": quota, "pre_consumed": held, "source_held": held, "token_held": held,
            "paid": held, "bonus": 0, "reward": 0, "next_retry_at": 0, "settlement_log_retry_at": 0}


def financial_operation(number, request, delta, previous, reason):
    key = f"billing:preconsume:{request}" if reason == "billing_pre_consume" else f"billing:settle_refund:{request}:{delta}"
    operation = {"id": number, "idempotency_key": key, "user_id": 5301, "operation": "debit" if delta < 0 else "credit", "total_before": previous, "total_after": previous + delta}
    ledger = {"ledger_id": number, "operation_id": number, "idempotency_key": key, "request_id": request,
              "user_id": 5301, "account": "paid", "delta": delta, "operation": operation["operation"],
              "reference_type": "relay", "reference_id": request, "reason": reason}
    return operation, ledger


def accepted_log(number, request, token, attempt, revision):
    other = {"model_ratio": .075, "completion_ratio": 4, "group_ratio": 1, "model_price": -1,
             "group_ratio_source": "group", "user_group_ratio": -1,
             "admin_info": {"account_admission": {"version": "ordinary-wallet-v1", "policy_revision": revision,
                "writer_generation": 7, "upstream_origin": MOCK, "response_received": True}}}
    return {"id": number, "request_id": request, "upstream_request_id": attempt, "user_id": 5301, "token_id": token,
            "quota": 14, "type": 2, "prompt_tokens": 128, "completion_tokens": 16, "model_name": "gpt-4o-mini", "group": "default", "other": json.dumps(other)}


def raw_fixture(directory):
    revision, digest = "a" * 40, "b" * 64
    manifest = {"version": "ordinary-wallet-v1", "candidate_sha256": digest, "generation": 7,
                "system_identifier": "123456789", "database_oid": 2000, "login_oid": 2001, "owner_oid": 2002,
                "retired_login_oids": [1001], "allowed_upstream_origins": [MOCK]}
    identity = {"database": "coreupgrade", "server_address": "127.0.0.1", "port": 56561, "version": "180006",
                "fsync": "on", "full_page_writes": "on", "synchronous_commit": "on", "system_identifier": "123456789", "database_oid": 2000}
    context = {"schema": 1, "source_sha": revision, "binary_sha256": digest, "gateway_exe_sha256": digest,
               "manifest": manifest, "runtime_identity": identity, "mock_pid": 22,
               "go_build_metadata": f"build\tvcs=git\nbuild\tvcs.revision={revision}\nbuild\tvcs.modified=false\n"}
    epoch = {key: manifest[key] for key in ("system_identifier", "database_oid", "login_oid", "owner_oid", "generation", "candidate_sha256", "retired_login_oids")}
    epoch["phase"] = "qualified"
    policy = {"user_id": 5301, "enabled": True, "max_pending": 768, "max_reserved_quota": 100000000, "revision": 4}
    run = "012345abcdef"
    attempts = ["chatcmpl-coreqa-" + n * 32 for n in ("1", "2")]
    http = [{"name": "first_stream", "token_id": 5401, "request_id": "first", "fixture_id": f"coreqa:{run}:hot:long:0", "status": 200, "terminal": True, "upstream_attempt_id": attempts[0]},
            {"name": "second_key_refused", "token_id": 5403, "request_id": "refused", "fixture_id": f"coreqa:{run}:hot:short:1", "status": 429, "body": {"error": {"code": "billing_account_admission_limit"}}},
            {"name": "second_key_after_release", "token_id": 5403, "request_id": "second", "fixture_id": f"coreqa:{run}:hot:short:2", "status": 200, "terminal": True, "upstream_attempt_id": attempts[1]}]
    mock = [{"stage": stage, "value": {"kind": "coreqa-mock-v1", "pid": 22, "received": count, "accepted": count, "active": active}}
            for stage, count, active in (("before", 0, 0), ("held_before_refusal", 1, 1), ("held_after_refusal", 1, 1), ("final", 2, 0))]
    old_op, old_line = financial_operation(1, "original-history", -7, 1007, "billing_pre_consume")
    before = {"user": {"id": 5301, "quota": 1000, "quota_paid": 1000, "quota_bonus": 0, "quota_reward": 0, "used_quota": 7},
              "tokens": [{"id": 5401, "user_id": 5301, "remain_quota": 1000, "used_quota": 7}, {"id": 5403, "user_id": 5301, "remain_quota": 1000, "used_quota": 0}],
              "owners": [accepted_owner("original-history", 5401, quota=7, held=7)], "ledger": [old_line], "operations": [old_op],
              "logs": [accepted_log(1, "original-history", 5401, "original-attempt", 1)]}
    held = copy.deepcopy(before)
    held["user"]["quota"] = held["user"]["quota_paid"] = 958
    held["tokens"][0].update(remain_quota=958, used_quota=49)
    held["owners"].append(accepted_owner("first", 5401, state="held_v2", quota=0))
    op, line = financial_operation(2, "first", -42, 1000, "billing_pre_consume")
    held["operations"].append(op)
    held["ledger"].append(line)
    released = copy.deepcopy(held)
    released["user"].update(quota=986, quota_paid=986, used_quota=21)
    released["tokens"][0].update(remain_quota=986, used_quota=21)
    released["owners"][-1] = accepted_owner("first", 5401)
    op, line = financial_operation(3, "first", 28, 958, "billing_settle")
    released["operations"].append(op)
    released["ledger"].append(line)
    released["logs"].append(accepted_log(2, "first", 5401, attempts[0], 5))
    final = copy.deepcopy(released)
    final["user"].update(quota=972, quota_paid=972, used_quota=35)
    final["tokens"][1].update(remain_quota=986, used_quota=14)
    final["owners"].append(accepted_owner("second", 5403))
    for number, delta, previous, reason in ((4, -42, 986, "billing_pre_consume"), (5, 28, 944, "billing_settle")):
        op, line = financial_operation(number, "second", delta, previous, reason)
        final["operations"].append(op)
        final["ledger"].append(line)
    final["logs"].append(accepted_log(3, "second", 5403, attempts[1], 5))
    snapshots = {"before": before, "held_before_refusal": held, "held_after_refusal": copy.deepcopy(held), "after_first_settle": released, "final": final}
    for name, value in {"context.json": context, "snapshots.json": snapshots, "epoch-before.json": epoch,
                        "epoch-after.json": epoch, "fixture-contract.json": CONTRACT}.items():
        (directory / name).write_text(json.dumps(value))
    rows = {"http.jsonl": http, "mock.jsonl": mock,
            "policies.jsonl": [{"stage": "original", "value": policy}, {"stage": "limited", "value": {**policy, "max_pending": 1, "revision": 5}}, {"stage": "restored", "value": {**policy, "revision": 6}}],
            "upstream.jsonl": [{"fixture_id": row["fixture_id"], "upstream_attempt_id": row["upstream_attempt_id"], "model": "gpt-4o-mini", "input": 128, "output": 16, "terminal": True} for row in (http[0], http[2])]}
    rows["pricing-options-before.jsonl"] = rows["pricing-options-after.jsonl"] = [{"key": key, "value": json.dumps(value)} for key, value in OPTIONS.items()]
    for name, values in rows.items():
        (directory / name).write_text("".join(json.dumps(row) + "\n" for row in values))


class AccountCapEvidenceTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = pathlib.Path(self.temp.name)
        raw_fixture(self.root)

    def test_valid_raw_evidence_ignores_summary(self):
        (self.root / "result.json").write_text('{"passed":false}')
        self.assertEqual([], verify_challenge(self.root, "a" * 40, "b" * 64))

    def test_corrupt_money_or_dispatch_evidence_fails(self):
        mutations = {
            "original history": lambda v: v["final"]["owners"][0].update(actual_quota=8),
            "extra opposite ledger": lambda v: v["final"]["ledger"].extend([{**v["final"]["ledger"][1], "ledger_id": 91, "operation_id": 91, "delta": -5}, {**v["final"]["ledger"][1], "ledger_id": 92, "operation_id": 92, "delta": 5}]),
            "second Key charged early": lambda v: v["after_first_settle"]["tokens"][1].update(used_quota=1, remain_quota=999),
            "first hold still active": lambda v: v["after_first_settle"]["owners"][1].update(state="held_v2"),
            "refused owner": lambda v: v["final"]["owners"].append(accepted_owner("refused", 5403, quota=0, held=0)),
            "missing original log": lambda v: v["final"]["logs"].pop(0),
        }
        for name, mutate in mutations.items():
            with self.subTest(name=name):
                raw_fixture(self.root)
                data = json.loads((self.root / "snapshots.json").read_text())
                mutate(data)
                (self.root / "snapshots.json").write_text(json.dumps(data))
                self.assertTrue(verify_challenge(self.root))

    def test_wrong_trace_epoch_and_cluster_fail(self):
        for field, value in (("policy_revision", 4), ("writer_generation", 6), ("upstream_origin", "http://127.0.0.1:1"), ("response_received", False)):
            with self.subTest(field=field):
                raw_fixture(self.root)
                data = json.loads((self.root / "snapshots.json").read_text())
                log = data["final"]["logs"][1]
                other = json.loads(log["other"])
                other["admin_info"]["account_admission"][field] = value
                log["other"] = json.dumps(other)
                (self.root / "snapshots.json").write_text(json.dumps(data))
                self.assertTrue(verify_challenge(self.root))
        raw_fixture(self.root)
        epoch = json.loads((self.root / "epoch-after.json").read_text())
        epoch["generation"] += 1
        (self.root / "epoch-after.json").write_text(json.dumps(epoch))
        self.assertTrue(verify_challenge(self.root))
        raw_fixture(self.root)
        context = json.loads((self.root / "context.json").read_text())
        context["runtime_identity"]["system_identifier"] = "123456780"
        (self.root / "context.json").write_text(json.dumps(context))
        self.assertTrue(verify_challenge(self.root))

    def test_build_verifier_exit_becomes_finding(self):
        with patch("account_cap_challenge.verify_build", side_effect=SystemExit("invalid build")):
            self.assertEqual(["invalid build"], verify_challenge(self.root))

    def cached_mode_witness(self):
        context = json.loads((self.root / "context.json").read_text())
        context["gateway_pid"] = 21
        line = "[SYS] test | billing_account_admission_query_mode=pgx-cache-v1"
        raw = ("startup metadata\n" + line + "\n").encode()
        # This case also verifies a copied fragment from a nonzero append
        # offset, whose length remains its original end minus start.
        context["native_query_mode"] = {
            "schema": "coreqa-native-query-mode-v1", "mode": "pgx-cache-v1", "pid": 21,
            "role": "gateway", "binary_sha256": context["binary_sha256"],
            "process_environment_value": "pgx-cache-v1", "startup_confirmations": [line],
            "log_start_offset": 37, "log_end_offset": 37 + len(raw),
            "startup_segment_sha256": hashlib.sha256(raw).hexdigest()}
        (self.root / "context.json").write_text(json.dumps(context))
        (self.root / "gateway-query-mode-startup.log").write_bytes(raw)
        return context, raw

    def test_cached_challenge_binds_actual_gateway_pid_and_original_startup_fragment(self):
        self.cached_mode_witness()
        self.assertEqual([], verify_challenge(self.root, "a" * 40, "b" * 64, "pgx-cache-v1"))
        mutations = {
            "foreign gateway": lambda context: context["native_query_mode"].update(pid=22),
            "missing original gateway": lambda context: context.update(gateway_pid=None),
            "boolean original gateway": lambda context: context.update(gateway_pid=True),
            "foreign role": lambda context: context["native_query_mode"].update(role="worker"),
            "changed original byte range": lambda context: context["native_query_mode"].update(log_start_offset=38),
            "missing actual marker": lambda context: context["native_query_mode"].update(startup_confirmations=[]),
        }
        for name, mutate in mutations.items():
            with self.subTest(name=name):
                raw_fixture(self.root)
                context, _ = self.cached_mode_witness()
                mutate(context)
                (self.root / "context.json").write_text(json.dumps(context))
                self.assertTrue(verify_challenge(self.root, "a" * 40, "b" * 64, "pgx-cache-v1"))
        for name in ("changed bytes", "added bytes", "missing raw file"):
            with self.subTest(name=name):
                raw_fixture(self.root)
                _, raw = self.cached_mode_witness()
                path = self.root / "gateway-query-mode-startup.log"
                if name == "changed bytes":
                    path.write_bytes(raw.replace(b"metadata", b"modified"))
                elif name == "added bytes":
                    path.write_bytes(raw + b"unwitnessed bytes")
                else:
                    path.unlink()
                self.assertTrue(verify_challenge(self.root, "a" * 40, "b" * 64, "pgx-cache-v1"))


if __name__ == "__main__":
    unittest.main()
