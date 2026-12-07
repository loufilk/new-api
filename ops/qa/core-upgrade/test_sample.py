"""Source regressions for sampler scope; no subprocess or SQL execution."""
import json
import re
import subprocess
import unittest
from unittest.mock import patch

from sample import ISOLATED_DB, PG_QUERY, postgres_sample


class ResourceSamplerTest(unittest.TestCase):
    def test_lock_queries_are_limited_to_current_database_waiters(self):
        self.assertIn("WHERE datname = pg_catalog.current_database()", PG_QUERY)
        self.assertIn("WHERE datid = (SELECT datid FROM database_sample)", PG_QUERY)
        self.assertIn("AND pid <> pg_catalog.pg_backend_pid()", PG_QUERY)
        self.assertIn("lock_waiters AS MATERIALIZED", PG_QUERY)
        self.assertIn("SELECT pid FROM activity_sample WHERE wait_event_type = 'Lock'", PG_QUERY)
        self.assertRegex(PG_QUERY, r"FROM lock_waiters\s+WHERE pg_catalog.cardinality\(pg_catalog.pg_blocking_pids\(pid\)\)")
        self.assertEqual(PG_QUERY.count("pg_blocking_pids"), 1)

    def test_receipt_counts_explicitly_unsampled_no_heap_scan(self):
        self.assertIn("'receipts', NULL", PG_QUERY)
        self.assertIn("'receipt_counts_status', 'not_scanned_exact_export_separate'", PG_QUERY)
        self.assertIn("FROM pg_catalog.pg_stat_user_tables", PG_QUERY)
        self.assertEqual(PG_QUERY.count("billing_finalizations"), 1)
        self.assertIsNone(re.search(r"(?i)\b(from|join)\s+(?:public\.)?billing_finalizations\b", PG_QUERY))

    @patch("sample.subprocess.run")
    def test_sample_keeps_existing_consumer_fields_and_bound(self, run):
        witness = {"db": {"numbackends": 2}, "blocked": 1, "activity": [], "receipts": None,
                   "receipt_counts_status": "not_scanned_exact_export_separate",
                   "receipt_table_estimates": {"n_live_tup": 153}}
        run.return_value = subprocess.CompletedProcess([], 0, json.dumps(witness), "")
        self.assertEqual(postgres_sample(), witness)
        run.assert_called_once_with(
            ["psql", ISOLATED_DB, "-XAt", "-v", "ON_ERROR_STOP=1", "-c", PG_QUERY],
            capture_output=True, text=True, timeout=3,
        )

    @patch("sample.subprocess.run")
    def test_missing_data_or_query_failure_do_not_produce_zero_sample(self, run):
        for raw in ("{}", '{"db": null, "blocked": 0}', '{"db": {}, "blocked": true}'):
            run.return_value = subprocess.CompletedProcess([], 0, raw, "")
            self.assertEqual(postgres_sample(), {"query_error": "incomplete_sample"})
        run.return_value = subprocess.CompletedProcess([], 2, "", "SQL/credentials must not be echoed")
        self.assertEqual(postgres_sample(), {"query_error": 2})
        run.side_effect = subprocess.TimeoutExpired(["psql"], 3)
        self.assertEqual(postgres_sample(), {"query_error": "timeout_or_invalid_json"})


if __name__ == "__main__":
    unittest.main()
