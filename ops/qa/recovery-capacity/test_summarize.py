import io
import json
import unittest

from summarize import MAX_LINE, MARKER, summarize, upper_quantile


def line(**fields):
    row = {"operation": "settlement", "commit_acknowledged": True,
           "tx_return_us": 1000, "pool_and_begin_us": 100}
    row.update(fields)
    return MARKER + json.dumps(row).encode() + b"\n"


class AggregateTests(unittest.TestCase):
    def test_separates_original_and_recovery_and_acknowledgement(self):
        report = summarize(io.BytesIO(line() + line(operation="recovery_settlement", commit_acknowledged=False)))
        self.assertEqual(report["counts"]["accepted_records"], 2)
        self.assertEqual(report["groups"]["settlement"]["acknowledged"]["records"], 1)
        self.assertEqual(report["groups"]["recovery_settlement"]["unacknowledged"]["records"], 1)
        self.assertEqual(report["groups"]["reservation"]["acknowledged"]["records"], 0)

    def test_does_not_echo_private_prefix_or_unknown_field(self):
        secret = "PRIVATE-DO-NOT-ECHO"
        raw = secret.encode() + b" " + line() + line(request_id=secret)
        report = summarize(io.BytesIO(raw))
        self.assertEqual(report["counts"]["accepted_records"], 1)
        self.assertEqual(report["counts"]["invalid_records"], 1)
        self.assertNotIn(secret, json.dumps(report))
        self.assertNotIn("request_id", json.dumps(report))

    def test_rejects_duplicate_boolean_and_negative_duration(self):
        duplicate = MARKER + b'{"operation":"settlement","operation":"reservation","commit_acknowledged":true,"tx_return_us":1}\n'
        report = summarize(io.BytesIO(duplicate + line(tx_return_us=True) + line(pool_and_begin_us=-1)))
        self.assertEqual(report["counts"]["invalid_records"], 3)
        self.assertEqual(report["counts"]["accepted_records"], 0)

    def test_oversized_line_is_bounded_and_next_record_survives(self):
        report = summarize(io.BytesIO(b"x" * (MAX_LINE * 3) + b"\n" + line()))
        self.assertEqual(report["counts"]["oversized_lines"], 1)
        self.assertEqual(report["counts"]["accepted_records"], 1)
        self.assertEqual(report["counts"]["input_lines"], 2)

    def test_missing_stage_is_not_zero(self):
        report = summarize(io.BytesIO(line()))
        metric = report["groups"]["settlement"]["acknowledged"]["metrics"]["wallet_lock_query_us"]
        self.assertEqual(metric["samples"], 0)
        self.assertIsNone(metric["p99_upper_bound_us"])

    def test_fixed_bucket_percentile_is_upper_bound_not_exact(self):
        report = summarize(io.BytesIO(line(tx_return_us=101)))
        metric = report["groups"]["settlement"]["acknowledged"]["metrics"]["tx_return_us"]
        self.assertEqual(metric["max_us"], 101)
        self.assertEqual(metric["p95_upper_bound_us"], 250)
        self.assertEqual(sum(metric["bins"]), 1)
        # Rank must remain exact even when a count exceeds floating-point precision.
        histogram = {"samples": 2**53+1, "bins": [2**52, 2**52+1]}
        self.assertEqual(upper_quantile(histogram, 50), 100)

    def test_invalid_top_level_unknown_operation_and_deep_json(self):
        deep = MARKER + b"[" * 2000 + b"0" + b"]" * 2000 + b"\n"
        report = summarize(io.BytesIO(MARKER + b"[]\n" + line(operation="user-123") + deep))
        self.assertEqual(report["counts"]["invalid_records"], 3)


if __name__ == "__main__":
    unittest.main()
