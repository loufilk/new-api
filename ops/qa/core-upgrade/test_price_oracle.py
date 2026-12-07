import copy
import json
import pathlib
import tempfile
import unittest
from decimal import Decimal

from price_oracle import CONTRACT, OPTIONS, expected_quota, load_contract, round_positive_quota


class SyntheticPriceOracleTest(unittest.TestCase):
    def sample(self):
        upstream = {"model": "gpt-4o-mini", "input": 128, "output": 16}
        quote = {"model_ratio": 0.075, "completion_ratio": 4, "group_ratio": 1,
                 "model_price": -1, "group_ratio_source": "group", "user_group_ratio": -1, "cache_tokens": 0}
        log = {"model_name": "gpt-4o-mini", "group": "default", "prompt_tokens": 128,
               "completion_tokens": 16, "other": json.dumps(quote)}
        return upstream, quote, log

    def test_exact_decimal_amount_does_not_read_actual_quota(self):
        upstream, _, log = self.sample()
        log["quota"] = 999
        self.assertEqual(expected_quota(CONTRACT, upstream, log), 14)

    def test_positive_half_away_from_zero_matches_source_rounding_contract(self):
        self.assertEqual(round_positive_quota(Decimal("14.4")), 14)
        self.assertEqual(round_positive_quota(Decimal("14.5")), 15)
        self.assertEqual(round_positive_quota(Decimal("0.5")), 1)
        for invalid in (Decimal("NaN"), Decimal("Infinity"), Decimal("-1")):
            with self.subTest(invalid=invalid), self.assertRaises(ValueError):
                round_positive_quota(invalid)

    def test_unknown_quote_and_usage_cannot_fallback_to_constant(self):
        for changes in ({"model_ratio": 0.08}, {"group_ratio": 2}, {"billing_mode": "tiered_expr"},
                        {"model_price": 1}, {"user_group_ratio": 0.5}, {"cache_tokens": 1},
                        {"tool_surcharges": [{"name": "search", "count": 1}]}, {"model_ratio": "NaN"}):
            with self.subTest(changes=changes), self.assertRaises((ValueError, ArithmeticError)):
                upstream, quote, log = self.sample()
                quote.update(changes)
                log["other"] = json.dumps(quote)
                expected_quota(CONTRACT, upstream, log)
        upstream, _, log = self.sample()
        upstream["output"] = 17
        with self.assertRaises(ValueError):
            expected_quota(CONTRACT, upstream, log)

    def test_config_is_observed_before_and_after_not_just_a_declared_contract(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = pathlib.Path(temporary)
            (root / "fixture-contract.json").write_text(json.dumps(CONTRACT))
            def options(name, value):
                (root / name).write_text("".join(json.dumps({"key": k, "value": json.dumps(v)}) + "\n" for k, v in value.items()))
            options("pricing-options-before.jsonl", OPTIONS)
            options("pricing-options-after.jsonl", OPTIONS)
            self.assertEqual(load_contract(root), CONTRACT)
            changed = copy.deepcopy(OPTIONS)
            changed["ModelRatio"]["gpt-4o-mini"] = 0.08
            options("pricing-options-after.jsonl", changed)
            with self.assertRaises(ValueError):
                load_contract(root)
            changed = copy.deepcopy(OPTIONS)
            changed["GroupRatio"]["default"] = True
            options("pricing-options-after.jsonl", changed)
            with self.assertRaises(ValueError):
                load_contract(root)

    def test_actual_model_and_group_must_match_the_fixture(self):
        for changes in ({"model_name": "another-model"}, {"group": "vip"}):
            with self.subTest(changes=changes), self.assertRaises(ValueError):
                upstream, _, log = self.sample()
                log.update(changes)
                expected_quota(CONTRACT, upstream, log)
