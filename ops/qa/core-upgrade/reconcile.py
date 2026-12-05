#!/usr/bin/env python3
"""Reconcile the pinned paid-only, first-attempt fixture from offline evidence."""
import collections
import json
import math
import pathlib
import re
import sys

from price_oracle import load_contract, expected_quota

SCHEMA = 2
ACCOUNTS = {"hot": (5301, 5401), "control": (5302, 5402)}
CHANNEL = 5501
QUOTA_MAX = 2**31 - 1
WALLET_MAX = 2**53 - 1
ATTEMPT = re.compile(r"chatcmpl-coreqa-[0-9a-f]{32}")
REQUEST = re.compile(r"[A-Za-z0-9_-]{1,64}")
FIXTURE = re.compile(r"coreqa:[0-9a-f]{12}:(hot|control):(short|long):(0|[1-9][0-9]*)")
OUTCOMES = {"success", "gateway_reject", "stream_failure", "client_error", "generator_unsent"}


def strict_json(data):
    def object_pairs(pairs):
        result = {}
        for key, value in pairs:
            if key in result:
                raise ValueError("duplicate JSON key")
            result[key] = value
        return result

    def bad_constant(_):
        raise ValueError("nonfinite JSON constant")

    return json.loads(data, object_pairs_hook=object_pairs, parse_constant=bad_constant)


def read_rows(root, name):
    rows = [strict_json(line) for line in (root / name).read_text().splitlines() if line]
    if any(type(row) is not dict for row in rows):
        raise ValueError("non-object evidence record")
    return rows


def valid_id(value, pattern):
    return type(value) is str and pattern.fullmatch(value) is not None


def integer(value, lo=0, hi=QUOTA_MAX):
    return type(value) is int and lo <= value <= hi


def time_ms(value):
    return type(value) in (int, float) and math.isfinite(value) and value >= 0


def unique_rows(rows, key, valid):
    out = {}
    for row in rows:
        value = row.get(key)
        if not valid(value) or value in out:
            raise ValueError("missing, invalid or duplicate " + key)
        out[value] = row
    return out


def check_owner(row, uid, tid):
    return integer(row.get("user_id"), uid, uid) and integer(row.get("token_id"), tid, tid) and row.get("source") == "wallet" and all(
        integer(row.get(field)) for field in ("actual_quota", "pre_consumed", "source_held", "token_held", "paid", "bonus", "reward")
    ) and row["pre_consumed"] == row["source_held"] == row["token_held"] == row["paid"] and row["bonus"] == row["reward"] == 0 and all(
        integer(row.get(field), 0, 0) for field in ("next_retry_at", "settlement_log_retry_at")
    )


def wallet_operations(rows, rid, uid, held, actual, refunded):
    """Check chronology and exactly one terminal delta, not only signed net."""
    principal = 0
    terminal = False
    for pos, row in enumerate(rows):
        delta = row.get("delta")
        key = row.get("idempotency_key")
        reason = row.get("reason")
        if (terminal or row.get("user_id") != uid or row.get("account") != "paid"
                or row.get("reference_type") != "relay" or row.get("reference_id") != rid
                or not integer(delta, -QUOTA_MAX, QUOTA_MAX) or delta == 0
                or row.get("operation") != ("debit" if delta < 0 else "credit")):
            return False
        if reason == "billing_pre_consume":
            if pos != 0 or delta >= 0 or key != f"billing:preconsume:{rid}":
                return False
            principal -= delta
        elif reason == "billing_reserve":
            if delta >= 0 or key != f"billing:reserve:{rid}:{principal-delta}":
                return False
            principal -= delta
        else:
            adjustment = held if refunded else held - actual
            if adjustment == 0 or delta != adjustment:
                return False
            if refunded:
                if reason != "billing_refund" or key != f"billing:refund:{rid}":
                    return False
            else:
                kind = "settle" if delta < 0 else "settle_refund"
                if reason != "billing_settle" or key != f"billing:{kind}:{rid}:{abs(delta)}":
                    return False
            terminal = True
    return principal == held and terminal == (held != (0 if refunded else actual))


def read_balances(root, name):
    out = {}
    for line in (root / name).read_text().splitlines():
        fields = line.split("|")
        if len(fields) != 6 or not all(re.fullmatch(r"0|[1-9][0-9]*", field) for field in fields):
            raise ValueError("malformed balance snapshot")
        uid, *values = map(int, fields)
        if uid in out or not all(integer(v, 0, WALLET_MAX) for v in values) or values[0] != sum(values[1:4]):
            raise ValueError("duplicate or inconsistent balance snapshot")
        out[uid] = values
    return out


def _reconcile(root, errors, unresolved, counts, extra):
    def problem(reason, rid=None, fid=None):
        errors.append({"fixture_id": fid if valid_id(fid, FIXTURE) else None,
                       "request_id": rid if valid_id(rid, REQUEST) else None, "reason": reason})

    clients = read_rows(root, "client.jsonl")
    upstream = read_rows(root, "upstream.jsonl")
    receipts = read_rows(root, "receipts.jsonl")
    ledger = read_rows(root, "ledger.jsonl")
    usage = read_rows(root, "usage.jsonl")
    counts["clients"] = len(clients)
    counts["upstream_calls"] = len(upstream)
    states = {"settled", "refunded", "held_v2", "refund_pending", "refund_ready_v2", "refund_review_v2",
              "delivery_unknown_v2", "settlement_review_v2", "task_owned"}

    def state_of(row):
        if row is None:
            return "missing"
        state = row.get("state")
        return state if type(state) is str and state in states else "unrecognized"

    counts["receipt_states"] = dict(collections.Counter(state_of(r) for r in receipts))
    # The pricing oracle independently checks the expected values; reject
    # ambiguous serialized pricing evidence before its normal decoder.
    strict_json((root / "fixture-contract.json").read_text())
    for name in ("pricing-options-before.jsonl", "pricing-options-after.jsonl"):
        for row in read_rows(root, name):
            strict_json(row["value"])
    contract = load_contract(root)
    by_fixture = unique_rows(clients, "fixture_id", lambda value: valid_id(value, FIXTURE))
    by_rid = unique_rows([c for c in clients if c.get("request_id") is not None],
                         "request_id", lambda value: valid_id(value, REQUEST))
    unique_rows([c for c in clients if c.get("upstream_attempt_id") is not None],
                "upstream_attempt_id", lambda value: valid_id(value, ATTEMPT))
    by_mock = unique_rows(upstream, "upstream_attempt_id", lambda value: valid_id(value, ATTEMPT))
    owner = unique_rows(receipts, "request_id", lambda value: valid_id(value, REQUEST))
    unique_rows(ledger, "ledger_id", lambda value: integer(value, 1, WALLET_MAX))
    # A paid-only fixture must have exactly one money row per operation. A
    # second ledger leg belongs to a different contract, not zero net here.
    unique_rows(ledger, "operation_id", lambda value: integer(value, 1, WALLET_MAX))
    unique_rows(ledger, "idempotency_key", lambda value: type(value) is str and 0 < len(value) <= 150)
    unique_rows(usage, "log_id", lambda value: integer(value, 1, WALLET_MAX))
    rows_by_id = collections.defaultdict(list)
    logs_by_id = collections.defaultdict(list)
    error_trace_by_id = collections.defaultdict(list)
    mock_by_fixture = collections.defaultdict(list)
    for row in upstream:
        fid = row.get("fixture_id")
        if not valid_id(fid, FIXTURE) or fid not in by_fixture or type(row.get("terminal")) is not bool:
            problem("upstream_without_matching_client_record", fid=fid)
            continue
        mock_by_fixture[fid].append(row)
    for label, rows in (("receipt", receipts), ("ledger", ledger), ("usage", usage)):
        for row in rows:
            rid = row.get("request_id")
            if not valid_id(rid, REQUEST) or rid not in by_rid:
                problem(label + "_without_client_record", rid=rid)
                continue
            account = by_rid[rid].get("account")
            if type(account) is not str or account not in ACCOUNTS:
                raise ValueError("unknown raw account")
            if not integer(row.get("user_id"), 1) or row["user_id"] != ACCOUNTS[account][0]:
                problem("cross_account_evidence", rid=rid)
            if label == "ledger":
                rows_by_id[rid].append(row)
            elif label == "usage":
                if type(row.get("type")) is int and row["type"] == 2:
                    logs_by_id[rid].append(row)
                elif type(row.get("type")) is not int or row["type"] != 5 or not integer(row.get("quota"), 0, 0):
                    problem("unexpected_non_consume_log_in_synthetic_run", rid=rid)
                elif row.get("upstream_request_id") != "":
                    # A provider-side error can carry a transport trace even
                    # if the mock capture was lost. No trace means explicitly
                    # empty, never an absent field in a legacy export.
                    error_trace_by_id[rid].append(row.get("upstream_request_id"))

    for fid, c in by_fixture.items():
        account = c.get("account")
        fid_match = FIXTURE.fullmatch(fid)
        rid, echo = c.get("request_id"), c.get("upstream_attempt_id")
        outcome = c.get("outcome")
        if (account != fid_match.group(1) or type(c.get("attempt")) is not int or c["attempt"] != 1
                or type(c.get("stream")) is not bool or c["stream"] != (fid_match.group(2) == "long")
                or type(outcome) is not str or outcome not in OUTCOMES):
            problem("invalid_first_attempt_identity", rid, fid)
            continue
        uid, tid = ACCOUNTS[account]
        mock = mock_by_fixture[fid]
        r = owner.get(rid)
        rows = sorted(rows_by_id[rid], key=lambda row: row["ledger_id"])
        logs = logs_by_id[rid]
        if len(mock) > 1:
            problem("duplicate_upstream_dispatch", rid, fid)
        tied = echo is not None and by_mock.get(echo) is not None and by_mock[echo].get("fixture_id") == fid
        if (echo is not None and not tied) or (mock and not tied):
            # A failed request with no echo is also retained below as unresolved.
            problem("upstream_attempt_not_bound_to_actual_response", rid, fid)
        if error_trace_by_id[rid] and (not tied or any(
                not valid_id(trace, ATTEMPT) or trace != echo for trace in error_trace_by_id[rid])):
            problem("error_log_reveals_unmatched_upstream_attempt", rid, fid)
        if r is not None and not check_owner(r, uid, tid):
            problem("original_account_key_or_funding_mismatch", rid, fid)
            continue
        if outcome == "success":
            counts["success_checked"] += 1
            if rid is None or not integer(c.get("status"), 200, 200) or c.get("terminal") is not True:
                problem("missing_terminal_client_evidence", rid, fid)
            if len(mock) != 1 or not tied or mock[0].get("terminal") is not True:
                problem("missing_bound_upstream_terminal", rid, fid)
            if r is None or r.get("state") != "settled":
                problem("missing_settled_receipt", rid, fid)
                continue
            actual = r["actual_quota"]
            if not wallet_operations(rows, rid, uid, r["source_held"], actual, False):
                problem("settlement_signed_operations_mismatch", rid, fid)
            if len(logs) != 1:
                problem("usage_log_missing_duplicate_or_wrong_amount", rid, fid)
                continue
            log = logs[0]
            if (not integer(log.get("quota")) or log["quota"] != actual or not integer(log.get("token_id"), 1)
                    or log["token_id"] != tid or not integer(log.get("channel_id"), CHANNEL, CHANNEL)):
                problem("usage_original_key_channel_or_amount_mismatch", rid, fid)
            if not tied or log.get("upstream_request_id") != echo:
                problem("usage_upstream_attempt_mismatch", rid, fid)
            if len(mock) == 1 and tied:
                try:
                    quote = strict_json(log["other"])
                    stream = quote.get("admin_info", {}).get("stream_diagnostics", {})
                    if stream.get("upstream_request_id", echo) != echo:
                        problem("usage_upstream_attempt_mismatch", rid, fid)
                    if expected_quota(contract, mock[0], log) != actual:
                        problem("charge_differs_from_independent_price_oracle", rid, fid)
                except (AttributeError, KeyError, TypeError, ValueError, ArithmeticError):
                    problem("unverifiable_settled_price_snapshot", rid, fid)
                if not time_ms(c.get("first_ms")) or not time_ms(mock[0].get("first_ms")) or c["first_ms"] < mock[0]["first_ms"]:
                    problem("missing_or_invalid_paired_first_content_timing", rid, fid)
                else:
                    counts["paired_first_timings"] += 1
                    extra.append(c["first_ms"] - mock[0]["first_ms"])
        elif mock or echo is not None or error_trace_by_id[rid]:
            unresolved.append({"fixture_id": fid, "request_id": rid, "outcome": outcome,
                               "state": state_of(r)})
        elif outcome == "gateway_reject" and rid is not None and integer(c.get("status"), 400, 599):
            # Paid-only full reversal is allowed, but a made-up net-zero pair,
            # settled zero-usage row, wrong key/source or retained hold is not.
            if logs or (r is None and rows) or (r is not None and (
                r.get("state") != "refunded" or r["actual_quota"] != 0
                or not wallet_operations(rows, rid, uid, r["source_held"], 0, True)
            )):
                problem("undispatched_reject_not_financially_clear", rid, fid)
            else:
                counts["undispatched_rejects_checked"] += 1
        elif outcome == "generator_unsent" and rid is None:
            continue   # the independent load gate rejects every missed start
        else:
            unresolved.append({"fixture_id": fid, "request_id": rid, "outcome": outcome,
                               "state": state_of(r)})

    # Extra records must not manufacture funds or a false total agreement.
    before = read_balances(root, "balances-before.csv")
    after = read_balances(root, "balances-after.csv")
    expected_users = {pair[0] for pair in ACCOUNTS.values()}
    if set(before) != expected_users or set(after) != expected_users:
        problem("wallet_snapshot_identity_set_mismatch")
    settled = [r for r in receipts if r.get("state") == "settled"]
    for uid in before.keys() & after.keys():
        a, b = after[uid], before[uid]
        try:
            scoped = [x for x in ledger if x["user_id"] == uid]
            if any(not integer(x.get("delta"), -QUOTA_MAX, QUOTA_MAX) for x in scoped):
                raise ValueError("invalid signed ledger amount")
            if a[0]-b[0] != sum(x["delta"] for x in scoped):
                problem("wallet_conservation_failed")
            for i, acc in enumerate(("paid", "bonus", "reward"), 1):
                if a[i]-b[i] != sum(x["delta"] for x in scoped if x["account"] == acc):
                    problem("fund_source_conservation_failed")
            if a[4]-b[4] != sum(r["actual_quota"] for r in settled if r["user_id"] == uid):
                problem("user_used_quota_mismatch")
        except (KeyError, TypeError, ValueError):
            problem("invalid_wallet_snapshot_evidence")
    tb, ta = (unique_rows(read_rows(root, name), "id", lambda v: integer(v, 1))
              for name in ("tokens-before.jsonl", "tokens-after.jsonl"))
    expected_keys = {pair[1]: pair[0] for pair in ACCOUNTS.values()}
    if set(tb) != set(expected_keys) or set(ta) != set(expected_keys):
        problem("token_snapshot_identity_set_mismatch")
    for tid in tb.keys() & ta.keys():
        a, b = ta[tid], tb[tid]
        try:
            if any(tid not in expected_keys or not integer(x.get("user_id"), expected_keys[tid], expected_keys[tid])
                   or not all(integer(x.get(f), 0, WALLET_MAX)
                   for f in ("remain_quota", "used_quota")) for x in (a, b)):
                raise ValueError("invalid token owner or amount")
            cost = sum(r["actual_quota"] for r in settled if r["token_id"] == tid)
            if b["remain_quota"]-a["remain_quota"] != cost or a["used_quota"]-b["used_quota"] != cost:
                problem("token_quota_or_owner_mismatch")
        except (KeyError, TypeError, ValueError):
            problem("invalid_token_snapshot_evidence")
    for rid, r in owner.items():
        if r.get("state") not in ("settled", "refunded"):
            unresolved.append({"request_id": rid, "state": state_of(r)})


def reconcile(directory):
    errors, unresolved, extra = [], [], []
    counts = {"evidence_schema": SCHEMA, "success_checked": 0, "clients": 0,
              "upstream_calls": 0, "receipt_states": {}, "paired_first_timings": 0,
              "undispatched_rejects_checked": 0}
    try:
        _reconcile(pathlib.Path(directory), errors, unresolved, counts, extra)
    except (OSError, KeyError, TypeError, ValueError, OverflowError) as exc:
        # No raw DSN, raw JSON or identifying record is emitted from exceptions.
        errors.append({"reason": "invalid_or_incomplete_reconciliation_evidence", "type": type(exc).__name__})
    extra.sort()
    return {**counts, "mismatch_count": len(errors), "unresolved_count": len(unresolved),
            "non_upstream_first_ms": {str(q): extra[max(0, math.ceil(q*len(extra))-1)] if extra else None
                                      for q in (.5, .95, .99)},
            "errors": errors, "unresolved": unresolved}


if __name__ == "__main__":
    result = reconcile(sys.argv[1])
    pathlib.Path(sys.argv[1], "reconciliation.json").write_text(json.dumps(result, indent=2, allow_nan=False))
    print(json.dumps(result, allow_nan=False))
    sys.exit(1 if result["mismatch_count"] or result["unresolved_count"] else 0)
