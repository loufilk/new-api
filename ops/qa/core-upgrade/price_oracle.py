"""Independent exact oracle for the one pinned synthetic legacy text fixture.

This never authorizes a charge and never guesses a price from a receipt. Unknown
contracts, changed prices, non-text use or absent quote evidence fail closed.
"""
import json
from decimal import Decimal, ROUND_HALF_UP


CONTRACT = {"schema": 1, "model": "gpt-4o-mini", "group": "default", "mode": "ratio",
            "prompt_tokens": 128, "completion_tokens": 16,
            "model_ratio": "0.075", "completion_ratio": "4", "group_ratio": "1",
            "rounding": "positive-half-away-from-zero", "funding": "paid-only"}
OPTIONS = {"ModelRatio": {"gpt-4o-mini": 0.075}, "CompletionRatio": {"gpt-4o-mini": 4},
           "GroupRatio": {"default": 1}, "GroupGroupRatio": {}, "ModelPrice": {},
           "billing_setting.billing_mode": {"gpt-4o-mini": "ratio"}}


def exact_contract(value, expected):
    # Python treats True == 1. A typed serialized contract must not do that.
    return json.dumps(value, sort_keys=True, allow_nan=False) == json.dumps(expected, sort_keys=True, allow_nan=False)


def round_positive_quota(value):
    if not value.is_finite() or value < 0:
        raise ValueError("invalid positive quota")
    return int(value.quantize(Decimal("1"), rounding=ROUND_HALF_UP))


def load_contract(directory):
    contract = json.loads((directory / "fixture-contract.json").read_text())
    if not exact_contract(contract, CONTRACT):
        raise ValueError("unknown synthetic pricing contract")
    for name in ("pricing-options-before.jsonl", "pricing-options-after.jsonl"):
        rows = [json.loads(line) for line in (directory / name).read_text().splitlines() if line]
        if len(rows) != len(OPTIONS) or len({row["key"] for row in rows}) != len(rows):
            raise ValueError("missing or duplicate isolated pricing options")
        actual = {row["key"]: json.loads(row["value"]) for row in rows}
        if not exact_contract(actual, OPTIONS):
            raise ValueError("isolated pricing options differ from contract")
    return contract


def expected_quota(contract, upstream, usage_log):
    if not exact_contract(contract, CONTRACT) or upstream.get("model") != contract["model"]:
        raise ValueError("unknown model or pricing contract")
    for field, expected in (("input", 128), ("output", 16)):
        if type(upstream.get(field)) is not int or upstream[field] != expected:
            raise ValueError("upstream usage differs from synthetic fixture")
    if usage_log.get("model_name") != contract["model"] or usage_log.get("group") != contract["group"]:
        raise ValueError("settled model or group differs from fixture")
    quote = json.loads(usage_log["other"])
    if not isinstance(quote, dict):
        raise ValueError("missing structured settled price snapshot")
    for key in ("model_ratio", "completion_ratio", "group_ratio"):
        if isinstance(quote[key], bool) or Decimal(str(quote[key])) != Decimal(contract[key]):
            raise ValueError("settled price snapshot differs from contract: " + key)
    if quote.get("billing_mode", "ratio") != "ratio" or quote.get("model_price") != -1:
        raise ValueError("not the pinned legacy token-price snapshot")
    if quote.get("group_ratio_source") != "group" or quote.get("user_group_ratio") != -1:
        raise ValueError("personal or inherited rate outside this fixture")
    for key in ("cache_tokens", "cache_creation_tokens", "cache_creation_tokens_5m", "cache_creation_tokens_1h",
                "cache_creation_tokens_12h", "cache_write_tokens", "image_output", "audio_input_token_count"):
        if quote.get(key, 0) != 0:
            raise ValueError("non-ordinary text usage outside this oracle")
    for key in ("tool_surcharges", "request_rules", "fixed_price", "image", "audio_input_seperate_price",
                "is_model_mapped", "user_group_price_override", "billing_tokens"):
        if quote.get(key):
            raise ValueError("additional pricing behavior outside this oracle")
    for field in ("prompt_tokens", "completion_tokens"):
        if type(usage_log.get(field)) is not int or usage_log[field] != contract[field]:
            raise ValueError("logged usage differs from upstream")
    # Independent Decimal arithmetic, not an invocation of gateway pricing code.
    value = (Decimal(upstream["input"]) + Decimal(upstream["output"]) * Decimal(contract["completion_ratio"]))
    value *= Decimal(contract["model_ratio"]) * Decimal(contract["group_ratio"])
    return round_positive_quota(value)
