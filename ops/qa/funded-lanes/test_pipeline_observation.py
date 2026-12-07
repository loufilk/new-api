import copy
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from urllib.parse import urlsplit

from common import process_identity, read_json
from pipeline_observation import QUEUES, host_observation, queue_sql, resource_sql, verify_pipeline


def pipeline_fixture():
    clock = {"started_counter": 1000.0, "plateau_seconds": 300, "rpm": 10000,
             "control_rpm": 60, "stream_seconds": 120, "headers_delay_seconds": 2}
    limits = {"warmup_seconds": 140, "pipeline": {"sample_interval_seconds": 5,
        "max_sample_gap_seconds": 15, "window_seconds": 20, "min_steady_windows": 3,
        "max_oldest_age_seconds": 30, "depth_seconds": 30, "min_depth": 64,
        "max_growth_per_second": .1, "fault_lease_seconds": 120, "fault_catchup_seconds": 60}}
    rows = [{"schema": "funded-lanes-pg-sample-v1", "sample_counter": 1000.0 + second,
             "sample_query_ms": 12.5,
             "queues": {name: {"count": 10, "oldest_age_seconds": 1,
                               **({"parked_count": 0} if name == "lane_logs" else {})} for name in QUEUES}}
            for second in range(0, 301, 5)]
    return clock, rows, limits, {}


class PipelineObservationTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)

    def test_actual_steady_depth_age_and_probe_cost_are_reported(self):
        clock, rows, limits, config = pipeline_fixture()
        report = verify_pipeline(self.root, clock, rows, limits, config)
        self.assertTrue(report["accepted"])
        self.assertEqual(report["max_depth"], 5030)
        self.assertEqual(report["qualified_intervals"], 1)
        self.assertEqual(len(report["intervals"][0]["windows"]), 8)
        self.assertEqual(report["sample_query_ms"]["p95"], 12.5)
        self.assertEqual(read_json(self.root / "pipeline-observation.json"), report)

    def test_post_arrival_drain_does_not_hide_a_growing_queue(self):
        clock, rows, limits, config = pipeline_fixture()
        for row in rows:
            row["queues"]["lane_statistics"]["count"] = int(row["sample_counter"] - 1000)
            row["queues"]["lane_statistics"]["oldest_age_seconds"] = int(row["queues"]["lane_statistics"]["count"] > 0)
        drained = copy.deepcopy(rows[-1])
        drained["sample_counter"] = 1310
        drained["queues"]["lane_statistics"] = {"count": 0, "oldest_age_seconds": 0}
        rows.append(drained)
        with self.assertRaisesRegex(ValueError, "growing_steady_backlog"):
            verify_pipeline(self.root, clock, rows, limits, config)
        report = read_json(self.root / "pipeline-observation.json")
        self.assertEqual(report["queues"]["lane_statistics"]["growth_per_second"][0]["rows_per_second"], 1)
        self.assertEqual(report["arrival_samples"], 61)

    def test_stale_work_or_excessive_depth_fails_without_growth(self):
        for field, value, failure in (("oldest_age_seconds", 31, "steady_oldest_age"),
                                       ("count", 5031, "steady_depth")):
            with self.subTest(field=field):
                clock, rows, limits, config = pipeline_fixture()
                for row in rows:
                    row["queues"]["ch_delivery"][field] = value
                with self.assertRaisesRegex(ValueError, failure):
                    verify_pipeline(self.root, clock, rows, limits, config)

    def test_declared_outage_lease_and_catchup_preserve_all_raw_peaks(self):
        clock, rows, limits, config = pipeline_fixture()
        config["fault"] = {"service": "worker", "at_seconds": 30, "duration_seconds": 10}
        for row in rows:
            if 30 <= row["sample_counter"] - 1000 <= 220:
                row["queues"]["lane_statistics"] = {"count": 10000, "oldest_age_seconds": 190}
        report = verify_pipeline(self.root, clock, rows, limits, config)
        self.assertEqual(report["fault_exclusion"]["end_seconds"], 220)
        self.assertEqual(report["excluded_arrival_samples"], 39)
        self.assertEqual(report["queues"]["lane_statistics"]["arrival_peak_depth"], 10000)
        self.assertEqual(report["queues"]["lane_statistics"]["steady_peak_depth"], 10)
        self.assertEqual(report["intervals"][0]["start_seconds"], 220)
        self.assertEqual(len(report["intervals"][0]["windows"]), 4)

    def test_growth_or_age_after_the_fixed_recovery_window_still_fails(self):
        for stale in (False, True):
            with self.subTest(stale=stale):
                clock, rows, limits, config = pipeline_fixture()
                config["fault"] = {"service": "clickhouse", "at_seconds": 30, "duration_seconds": 10}
                for row in rows:
                    t = row["sample_counter"] - 1000
                    if t > 220:
                        row["queues"]["ch_delivery"] = {"count": 2 * int(t - 220),
                                                        "oldest_age_seconds": 31 if stale else 1}
                with self.assertRaisesRegex(ValueError, "steady_oldest_age" if stale else "growing_steady_backlog"):
                    verify_pipeline(self.root, clock, rows, limits, config)

    def test_parked_original_jobs_cannot_be_hidden_in_the_fault_window(self):
        clock, rows, limits, config = pipeline_fixture()
        config["fault"] = {"service": "worker", "at_seconds": 30, "duration_seconds": 10}
        rows[10]["queues"]["lane_logs"]["parked_count"] = 1
        with self.assertRaisesRegex(ValueError, "parked_original_jobs"):
            verify_pipeline(self.root, clock, rows, limits, config)

    def test_late_fault_cannot_remove_all_required_steady_evidence(self):
        clock, rows, limits, config = pipeline_fixture()
        config["fault"] = {"service": "worker", "at_seconds": 150, "duration_seconds": 10}
        with self.assertRaisesRegex(ValueError, "insufficient_unexcluded_steady_observation"):
            verify_pipeline(self.root, clock, rows, limits, config)

    def test_short_diagnostic_retains_observations_without_qualifying_as_steady(self):
        clock, rows, limits, config = pipeline_fixture()
        clock["plateau_seconds"] = 6
        with self.assertRaisesRegex(ValueError, "insufficient_unexcluded_steady_observation"):
            verify_pipeline(self.root, clock, rows[:2], limits, config)
        report = read_json(self.root / "pipeline-observation.json")
        self.assertEqual(report["arrival_samples"], 2)
        self.assertEqual(report["queues"]["lane_logs"]["arrival_peak_depth"], 10)
        self.assertEqual(report["qualified_intervals"], 0)

    def test_sample_gap_or_missing_queue_or_query_cost_fails(self):
        for kind in ("gap", "queue", "query", "duplicate"):
            with self.subTest(kind=kind):
                clock, rows, limits, config = pipeline_fixture()
                if kind == "gap":
                    rows = [row for row in rows if not 1190 <= row["sample_counter"] <= 1230]
                elif kind == "queue":
                    del rows[35]["queues"]["ch_delivery"]
                elif kind == "query":
                    del rows[35]["sample_query_ms"]
                else:
                    rows[35]["sample_counter"] = rows[34]["sample_counter"]
                with self.assertRaises((ValueError, KeyError)):
                    verify_pipeline(self.root, clock, rows, limits, config)
                self.assertFalse(read_json(self.root / "pipeline-observation.json")["accepted"])

    def test_fault_does_not_join_opposite_slopes_across_the_exclusion(self):
        clock, rows, limits, config = pipeline_fixture()
        clock["plateau_seconds"] = 600
        rows = [copy.deepcopy(rows[0]) for _ in range(121)]
        for number, row in enumerate(rows):
            t = number * 5
            row["sample_counter"] = 1000 + t
            row["queues"]["pg_projection"]["count"] = max(0, 500 - t) if t < 250 else max(0, t - 440)
            row["queues"]["pg_projection"]["oldest_age_seconds"] = int(row["queues"]["pg_projection"]["count"] > 0)
        config["fault"] = {"service": "projector", "at_seconds": 250, "duration_seconds": 10}
        with self.assertRaisesRegex(ValueError, "growing_steady_backlog:440"):
            verify_pipeline(self.root, clock, rows, limits, config)
        report = read_json(self.root / "pipeline-observation.json")
        slopes = report["queues"]["pg_projection"]["growth_per_second"]
        self.assertEqual([row["rows_per_second"] for row in slopes], [-1, 1])

    def test_combined_fault_uses_the_declared_600_to_790_window_only_for_delivery(self):
        clock, rows, limits, config = pipeline_fixture()
        clock["plateau_seconds"] = 1800
        rows = [copy.deepcopy(rows[0]) for _ in range(361)]
        for number, row in enumerate(rows):
            t = number * 5
            row["sample_counter"] = 1000 + t
            if 600 <= t <= 790:
                row["queues"]["ch_delivery"] = {"count": 9000, "oldest_age_seconds": 190}
        config["fault"] = {"service": "clickhouse_exporter", "at_seconds": 600, "duration_seconds": 10}
        report = verify_pipeline(self.root, clock, rows, limits, config)
        self.assertEqual(report["fault_exclusion"]["start_seconds"], 600)
        self.assertEqual(report["fault_exclusion"]["end_seconds"], 790)
        self.assertEqual(report["fault_exclusion"]["queues"], ["ch_delivery"])
        self.assertEqual(report["queues"]["lane_statistics"]["excluded_arrival_samples"], 0)
        self.assertEqual(report["qualified_intervals_by_queue"],
                         {"lane_statistics": 1, "lane_logs": 1, "pg_projection": 1, "ch_delivery": 2})
        rows[130]["queues"]["lane_statistics"]["count"] = 9000
        with self.assertRaisesRegex(ValueError, "lane_statistics:steady_depth"):
            verify_pipeline(self.root, clock, rows, limits, config)

    @unittest.skipUnless(os.environ.get("TEST_PIPELINE_POSTGRES_DSN") and os.environ.get("TEST_PIPELINE_PSQL"),
                         "isolated PostgreSQL sampling fixture is not configured")
    def test_postgres_pending_timestamps_unclaimed_exports_and_empty_queues(self):
        dsn = os.environ["TEST_PIPELINE_POSTGRES_DSN"]
        self.assertEqual(urlsplit(dsn).hostname, "127.0.0.1")
        self.assertTrue(os.environ.get("REVIEW_PG_RUN"))
        sql = """BEGIN;
        CREATE TABLE public.billing_lane_projection_pending_v1(request_id text PRIMARY KEY,enqueued_at timestamptz);
        CREATE INDEX stats_pending ON public.billing_lane_projection_pending_v1(enqueued_at,request_id);
        CREATE TABLE public.billing_lane_log_pending_v1(request_id text PRIMARY KEY,created_at bigint,next_retry_at bigint);
        CREATE TABLE public.billing_projection_events(request_id text PRIMARY KEY,created_at bigint,delivered_at bigint);
        CREATE INDEX pg_pending ON public.billing_projection_events(delivered_at,created_at,request_id);
        CREATE TABLE public.billing_projection_deliveries(sink_id text,request_id text,delivered_at bigint,PRIMARY KEY(sink_id,request_id));
        INSERT INTO public.billing_lane_projection_pending_v1 VALUES('stats',clock_timestamp()-interval '20 seconds');
        INSERT INTO public.billing_lane_log_pending_v1 VALUES('parked',floor(extract(epoch FROM clock_timestamp()))::bigint-7,0);
        INSERT INTO public.billing_projection_events VALUES
          ('unclaimed',floor(extract(epoch FROM clock_timestamp()))::bigint-9,1),
          ('retry',floor(extract(epoch FROM clock_timestamp()))::bigint-6,1),
          ('acked',floor(extract(epoch FROM clock_timestamp()))::bigint-90,1),
          ('pg-pending',floor(extract(epoch FROM clock_timestamp()))::bigint-4,0);
        INSERT INTO public.billing_projection_deliveries VALUES
          ('fundedqa','retry',0),('fundedqa','acked',1),('foreign','unclaimed',1);
        """ + "SELECT " + queue_sql() + ";" + """
        TRUNCATE public.billing_lane_projection_pending_v1,public.billing_lane_log_pending_v1,
          public.billing_projection_events,public.billing_projection_deliveries;
        """ + "SELECT " + queue_sql() + ";ROLLBACK;"
        result = subprocess.run([os.environ["TEST_PIPELINE_PSQL"], dsn, "-XqAt", "-v", "ON_ERROR_STOP=1", "-c", sql],
                                check=True, text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=15)
        observed, empty = [json.loads(line) for line in result.stdout.splitlines() if line.startswith("{")]
        self.assertEqual({name: row["count"] for name, row in observed.items()},
                         {"lane_statistics": 1, "lane_logs": 1, "pg_projection": 1, "ch_delivery": 3})
        self.assertEqual(observed["lane_logs"]["parked_count"], 1)
        for name, minimum in (("lane_statistics", 20), ("lane_logs", 7), ("pg_projection", 4), ("ch_delivery", 9)):
            self.assertGreaterEqual(observed[name]["oldest_age_seconds"], minimum)
            self.assertLess(observed[name]["oldest_age_seconds"], minimum + 3)
        self.assertTrue(all(row["count"] == 0 and row["oldest_age_seconds"] == 0 for row in empty.values()))
        self.assertEqual(empty["lane_logs"]["parked_count"], 0)

    @unittest.skipUnless(os.environ.get("TEST_PIPELINE_POSTGRES_DSN") and os.environ.get("TEST_PIPELINE_PSQL"),
                         "isolated PostgreSQL sampling fixture is not configured")
    def test_postgres_resource_counters_use_actual_server_views(self):
        dsn = os.environ["TEST_PIPELINE_POSTGRES_DSN"]
        self.assertEqual(urlsplit(dsn).hostname, "127.0.0.1")
        self.assertTrue(os.environ.get("REVIEW_PG_RUN"))
        result = subprocess.run([os.environ["TEST_PIPELINE_PSQL"], dsn, "-XqAt", "-v", "ON_ERROR_STOP=1",
            "-c", "BEGIN READ ONLY; SELECT " + resource_sql() + "; ROLLBACK;"],
            check=False, text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=15)
        self.assertEqual(result.returncode, 0, result.stderr)
        observed = json.loads(result.stdout)
        self.assertEqual(observed["schema"], "funded-lanes-pg-resources-v1")
        for key in ("wal_records", "wal_fpi", "wal_bytes", "wal_buffers_full"):
            self.assertGreaterEqual(observed["wal"][key], 0)
        for key in ("num_requested", "num_timed", "num_done", "write_time", "sync_time", "buffers_written"):
            self.assertGreaterEqual(observed["checkpointer"][key], 0)
        self.assertGreater(len(observed["io"]), 0)
        self.assertTrue(any(row["backend_type"] == "checkpointer" for row in observed["io"]))
        self.assertGreaterEqual(observed["database"]["xact_commit"], 0)
        self.assertIsInstance(observed["wait_groups"], list)


class HostResourceObservationTests(unittest.TestCase):
    def test_owned_process_counters_require_the_original_start_ticks(self):
        original = process_identity(os.getpid())
        result = host_observation({"observer": original})
        process = result["processes"]["observer"]
        self.assertEqual(process["start_ticks"], original["start_ticks"])
        self.assertGreaterEqual(process["user_ticks"], 0)
        self.assertGreater(process["virtual_bytes"], 0)
        reused = host_observation({"observer": {**original, "start_ticks": original["start_ticks"] + 1}})
        process = reused["processes"]["observer"]
        self.assertEqual(process["missing_reason"], "owned PID identity changed")
        self.assertNotIn("user_ticks", process)
        self.assertNotIn("io", process)

    def test_exited_and_starting_pids_are_not_reported_as_zero_resource_use(self):
        with tempfile.TemporaryDirectory() as directory:
            result = host_observation({"exited": {"pid": 99, "start_ticks": 100},
                                       "starting": {"pid": 100}}, Path(directory), Path(directory))
        self.assertEqual(result["processes"]["exited"]["missing_reason"], "FileNotFoundError")
        self.assertEqual(result["processes"]["starting"]["missing_reason"], "original_identity_not_yet_recorded")
        self.assertIsNone(result["host"]["cpu_ticks"])
        self.assertTrue(result["errors"])
        self.assertNotIn("user_ticks", result["processes"]["exited"])

    def test_cgroup_quota_throttling_io_and_unavailable_fields_remain_explicit(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            proc, cgroup = root / "proc", root / "cgroup"
            (proc / "self").mkdir(parents=True)
            (cgroup / "owned").mkdir(parents=True)
            (proc / "self" / "cgroup").write_text("0::/owned\n")
            files = {"cpu.max": "40000 100000\n", "cpu.stat": "usage_usec 8100\nnr_throttled 2\nthrottled_usec 700\n",
                     "io.stat": "253:1 rbytes=4096 wbytes=8192 rios=1 wios=2\n",
                     "memory.current": "12345\n", "memory.max": "max\n", "memory.events": "oom 0\noom_kill 0\n"}
            for name, value in files.items():
                (cgroup / "owned" / name).write_text(value)
            result = host_observation({}, proc, cgroup)
        observed = result["cgroup"]
        self.assertEqual(observed["scope"], "observer_cgroup")
        self.assertEqual(observed["cpu.max"], {"quota_usec": 40000, "period_usec": 100000})
        self.assertEqual(observed["cpu.stat"]["throttled_usec"], 700)
        self.assertEqual(observed["io.stat"]["253:1"]["wbytes"], 8192)
        self.assertEqual(observed["memory.current"], 12345)
        self.assertIsNone(observed["memory.max"])
        self.assertIsNone(observed["io.pressure"])
        self.assertTrue(any(row["field"] == "io.pressure" for row in result["errors"]))


if __name__ == "__main__":
    unittest.main()
