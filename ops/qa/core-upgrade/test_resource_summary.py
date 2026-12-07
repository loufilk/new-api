"""Synthetic cases for PG resource summary; no sampler or SQL execution."""
import unittest

from summarize import summarize_pg_samples


class PostgresResourceSummaryTest(unittest.TestCase):
    def test_missing_and_query_failure_are_not_zero(self):
        for rows in ([], [{}, {"pg": {"query_error": 2}}, {"pg": None}]):
            self.assertEqual(summarize_pg_samples(rows), {
                "max_pg_blocked_sample": None, "max_pg_connections": None,
                "pg_valid_samples": 0, "pg_failed_samples": len(rows),
            })

    def test_real_zero_is_kept_even_when_another_sample_fails(self):
        self.assertEqual(summarize_pg_samples([
            {"pg": {"blocked": 0, "db": {"numbackends": 0}}},
            {"pg": {"query_error": "timeout_or_invalid_json"}},
        ]), {"max_pg_blocked_sample": 0, "max_pg_connections": 0,
             "pg_valid_samples": 1, "pg_failed_samples": 1})

    def test_maxima_use_only_complete_strictly_typed_observations(self):
        rows = [{"pg": {"blocked": 8, "db": {"numbackends": 14}}},
                {"pg": {"blocked": 2, "db": {"numbackends": 30}}},
                {"pg": {"blocked": 1000}},
                {"pg": {"blocked": True, "db": {"numbackends": 1200}}},
                {"pg": {"blocked": -1, "db": {"numbackends": 1300}}},
                {"pg": {"query_error": "incomplete_sample", "blocked": 999, "db": {"numbackends": 1300}}}]
        self.assertEqual(summarize_pg_samples(rows), {
            "max_pg_blocked_sample": 8, "max_pg_connections": 30,
            "pg_valid_samples": 2, "pg_failed_samples": 4,
        })


if __name__ == "__main__":
    unittest.main()
