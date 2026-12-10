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
ACCOUNTING_MODES = ("strict", "speed_first")
SPEED_KEYS = {"stream": "newapi:speed:settle:pending", "group": "settle-workers",
              "dlq": "newapi:speed:settle:pending:dead"}
SPEED_COUNTS = ("settlement_stream_length", "consumer_group_pending", "dead_letter_stream_length")
SPEED_RUN_ID = re.compile(r"[0-9a-f]{40}")
SPEED_RECEIPT_FIELDS = {"event_id", "request_id", "user_id", "token_id", "channel_id", "funding_source", "quota",
                        "model_name", "use_group", "prompt_tokens", "completion_tokens", "cache_read_tokens",
                        "cache_creation_tokens", "adjustment"}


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


def captured_accounting_mode(root):
    """Return None only for evidence from the historical strict-only harness."""
    declaration = root / "accounting-mode.json"
    runtime = root / "runtime-config.txt"
    settings = runtime.read_text().split() if runtime.exists() else []
    modes = [item.partition("=")[2] for item in settings
             if item.partition("=")[0] == "accounting_mode"]
    if not declaration.exists():
        if modes or any((root / name).exists() for name in (
                "accounting-export.jsonl", "speed-receipts.jsonl", "speed-redis-ready.json",
                "speed-drain-final.json")):
            raise ValueError("missing harness accounting declaration")
        return None
    manifest = strict_json(declaration.read_text())
    if (type(manifest) is not dict or set(manifest) != {"schema", "mode"}
            or not integer(manifest["schema"], 1, 1) or manifest["mode"] not in ACCOUNTING_MODES
            or modes != [manifest["mode"]]):
        raise ValueError("runtime accounting mode does not match launch declaration")
    if manifest["mode"] == "speed_first":
        for key, expected in (("reservation_mode", "off"), ("core_profile", "off"), ("account_cap", "0")):
            observed = [item.partition("=")[2] for item in settings if item.partition("=")[0] == key]
            if observed != [expected]:
                raise ValueError("speed diagnostic requires combined reservation-off runtime")
    return manifest["mode"]


def speed_witness(raw, pid, run_id, phase):
    """Normalize only the fixed live script reply, connected to the owned Redis."""
    if (not integer(pid, 1, QUOTA_MAX) or not valid_id(run_id, SPEED_RUN_ID)
            or phase not in ("before_load", "pre_shutdown", "post_shutdown")
            or type(raw) is not list or len(raw) != 5 or raw[:2] != [str(pid), run_id]
            or not all(integer(n, 0, WALLET_MAX) for n in raw[2:])
            or (phase == "post_shutdown" and any(raw[2:]))):
        raise ValueError("invalid owned speed settlement queue observation")
    return {"source": "online_redis", "phase": phase, "redis_pid": pid, "redis_run_id": run_id,
            "keys": SPEED_KEYS, "counts": dict(zip(SPEED_COUNTS, raw[2:]))}


def check_speed_drain(root):
    before = strict_json((root / "speed-redis-ready.json").read_text())
    final = strict_json((root / "speed-drain-final.json").read_text())
    if type(before) is not dict:
        raise ValueError("missing owned speed settlement identity")
    pid, run_id = before.get("redis_pid"), before.get("redis_run_id")

    def check(observed, phase):
        counts = observed.get("counts") if type(observed) is dict else None
        if type(counts) is not dict or set(counts) != set(SPEED_COUNTS):
            raise ValueError("missing speed settlement counts")
        expected = speed_witness([str(pid), run_id, *(counts[name] for name in SPEED_COUNTS)], pid, run_id, phase)
        if (not integer(observed.get("redis_pid"), pid, pid) or observed != expected):
            raise ValueError("speed settlement witness or Redis identity changed")
        return not any(counts.values())

    check(before, "before_load")
    samples = [check(row.get("speed_settlement"), "pre_shutdown") for row in read_rows(root, "drain.jsonl")]
    if len(samples) < 2 or not all(samples[-2:]) or not check(final, "post_shutdown"):
        raise ValueError("speed settlement stream, PEL and DLQ did not prove empty")


def accounting_receipts(root, expected_mode, counts):
    # Old callers retain strict-only replay. New evidence must bind the explicit
    # launch mode to captured runtime and raw PG receipts, never table availability.
    captured = captured_accounting_mode(root)
    declared = captured is not None
    mode = captured or "strict"
    if declared:
        counts["accounting_mode"] = mode
    if expected_mode is not None and captured != expected_mode:
        raise ValueError("accounting mode does not match launch declaration")
    legacy = read_rows(root, "receipts.jsonl")
    speed_path = root / "speed-receipts.jsonl"
    drain_path = root / "speed-drain-final.json"
    attest_path = root / "accounting-export.jsonl"
    speed = []
    if mode == "speed_first":
        if legacy:
            raise ValueError("strict owner rows in a speed-only run")
        speed = read_rows(root, speed_path.name)
        if not speed or any(set(row) != SPEED_RECEIPT_FIELDS for row in speed):
            raise ValueError("empty or malformed speed receipt export")
        unique_rows(speed, "event_id", lambda value: type(value) is str and 1 <= len(value) <= 128)
        check_speed_drain(root)
    elif speed_path.exists() or drain_path.exists() or (root / "speed-redis-ready.json").exists():
        raise ValueError("unexpected speed artifacts in a strict run")
    if declared or attest_path.exists():
        exported = read_rows(root, attest_path.name)
        if len(exported) != 1:
            raise ValueError("missing or duplicate accounting export attestation")
        snapshot = exported[0]
        if (set(snapshot) != {"schema", "mode", "legacy_count", "speed_count"}
                or not integer(snapshot["schema"], 1, 1) or snapshot["mode"] != mode
                or not integer(snapshot["legacy_count"], len(legacy), len(legacy))
                or not integer(snapshot["speed_count"], len(speed), len(speed))):
            raise ValueError("accounting export is mixed, truncated or misbound")
    if mode == "speed_first":
        # Project only fields shared by the checks below. "settled" here means
        # a durable speed receipt, not a synthesized strict hold or owner row.
        return mode, [dict(row, state="settled", actual_quota=row["quota"]) for row in speed]
    return mode, legacy


def check_speed_owner(row, rid, uid, tid):
    return (integer(row.get("user_id"), uid, uid) and integer(row.get("token_id"), tid, tid)
            and row.get("funding_source") == "wallet" and row.get("event_id") == f"speed:settle:{rid}"
            and row.get("adjustment") is False and integer(row.get("quota"), 1)
            and integer(row.get("channel_id"), CHANNEL, CHANNEL)
            and integer(row.get("cache_read_tokens"), 0, 0) and integer(row.get("cache_creation_tokens"), 0, 0))


def speed_wallet_operation(rows, rid, uid, actual, event_id):
    if len(rows) != 1:
        return False
    row = rows[0]
    return (integer(row.get("user_id"), uid, uid) and row.get("account") == "paid"
            and row.get("reference_type") == "speed_relay" and row.get("reference_id") == rid
            and row.get("operation") == "debit" and row.get("reason") == "billing_settle"
            and integer(row.get("delta"), -actual, -actual)
            and row.get("idempotency_key") == "speed:" + event_id)


def check_usage_accounting(mode, receipt, log, quote):
    admin = quote.get("admin_info", {})
    if type(admin) is not dict:
        return False
    fields = {"accounting_mode", "accounting_event", "accounting_state"}
    if mode == "strict":
        # Current usage logs mark strict explicitly; archives can omit it.
        # Speed-only fields, including explicit nulls, are not strict metadata.
        return (not fields.intersection(quote)
                and not (fields - {"accounting_mode"}).intersection(admin)
                and admin.get("accounting_mode", "strict") == "strict")
    return (not fields.intersection(quote) and admin.get("accounting_mode") == "speed_first"
            and admin.get("accounting_event") == receipt["event_id"] and admin.get("accounting_state") == "accepted"
            and quote.get("billing_source") == "wallet"
            and receipt["model_name"] == log["model_name"] and receipt["use_group"] == log["group"]
            and all(integer(receipt[key]) and receipt[key] == log[key]
                    for key in ("prompt_tokens", "completion_tokens")))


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


def _reconcile(root, errors, unresolved, counts, extra, expected_mode):
    def problem(reason, rid=None, fid=None):
        errors.append({"fixture_id": fid if valid_id(fid, FIXTURE) else None,
                       "request_id": rid if valid_id(rid, REQUEST) else None, "reason": reason})

    clients = read_rows(root, "client.jsonl")
    upstream = read_rows(root, "upstream.jsonl")
    mode, receipts = accounting_receipts(root, expected_mode, counts)
    if not clients:
        raise ValueError("empty client export")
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
        if r is not None:
            owner_ok = check_speed_owner(r, rid, uid, tid) if mode == "speed_first" else check_owner(r, uid, tid)
            if not owner_ok:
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
            money_ok = (speed_wallet_operation(rows, rid, uid, actual, r["event_id"]) if mode == "speed_first"
                        else wallet_operations(rows, rid, uid, r["source_held"], actual, False))
            if not money_ok:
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
                    if not check_usage_accounting(mode, r, log, quote):
                        problem("usage_accounting_mode_or_receipt_mismatch", rid, fid)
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
            if mode == "speed_first":
                financial_clear = r is None and not rows
            else:
                financial_clear = ((r is None and not rows) or (r is not None
                                   and r.get("state") == "refunded" and r["actual_quota"] == 0
                                   and wallet_operations(rows, rid, uid, r["source_held"], 0, True)))
            if logs or not financial_clear:
                problem("undispatched_reject_not_financially_clear", rid, fid)
            else:
                counts["undispatched_rejects_checked"] += 1
        elif outcome == "generator_unsent" and rid is None and mode == "strict":
            continue   # the legacy independent load gate rejects every missed start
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


def reconcile(directory, expected_mode=None):
    errors, unresolved, extra = [], [], []
    counts = {"evidence_schema": SCHEMA, "success_checked": 0, "clients": 0,
              "upstream_calls": 0, "receipt_states": {}, "paired_first_timings": 0,
              "undispatched_rejects_checked": 0}
    try:
        _reconcile(pathlib.Path(directory), errors, unresolved, counts, extra, expected_mode)
    except (OSError, KeyError, TypeError, ValueError, OverflowError) as exc:
        # No raw DSN, raw JSON or identifying record is emitted from exceptions.
        errors.append({"reason": "invalid_or_incomplete_reconciliation_evidence", "type": type(exc).__name__})
    extra.sort()
    return {**counts, "mismatch_count": len(errors), "unresolved_count": len(unresolved),
            "non_upstream_first_ms": {str(q): extra[max(0, math.ceil(q*len(extra))-1)] if extra else None
                                      for q in (.5, .95, .99)},
            "errors": errors, "unresolved": unresolved}


def write_reconciliation(directory, result):
    # Do not rewrite an earlier failed or successful run's audit result.
    encoded = json.dumps(result, indent=2, allow_nan=False)
    with pathlib.Path(directory, "reconciliation.json").open("x") as output:
        output.write(encoded + "\n")


if __name__ == "__main__":
    if len(sys.argv) not in (2, 3):
        sys.exit("usage: reconcile.py EVIDENCE_DIR [EXPECTED_ACCOUNTING_MODE]")
    result = reconcile(sys.argv[1], sys.argv[2] if len(sys.argv) == 3 else None)
    try:
        write_reconciliation(sys.argv[1], result)
    except FileExistsError:
        sys.exit("reconciliation already exists; original evidence left unchanged")
    print(json.dumps(result, allow_nan=False))
    sys.exit(1 if result["mismatch_count"] or result["unresolved_count"] else 0)
