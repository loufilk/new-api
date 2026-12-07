"""Observe committed pending work and reject arrival-time pipeline accumulation."""
import math
import os
from pathlib import Path
import time

from common import distribution, require, valid_number, write_json

QUEUES = ("lane_statistics", "lane_logs", "pg_projection", "ch_delivery")


def resource_sql():
    """Small PostgreSQL 18 counters; never read or change financial rows."""
    return """json_build_object(
      'schema','funded-lanes-pg-resources-v1',
      'wal',(SELECT to_jsonb(s) FROM pg_stat_wal s),
      'checkpointer',(SELECT to_jsonb(s) FROM pg_stat_checkpointer s),
      'io',(SELECT coalesce(json_agg(s),'[]') FROM (
        SELECT backend_type,object,context,reads,read_bytes,read_time,writes,
          write_bytes,write_time,writebacks,writeback_time,extends,extend_bytes,
          extend_time,hits,evictions,reuses,fsyncs,fsync_time,stats_reset
        FROM pg_stat_io ORDER BY backend_type,object,context
      )s),
      'database',(SELECT to_jsonb(s) FROM (
        SELECT xact_commit,xact_rollback,blks_read,blks_hit,temp_files,temp_bytes,
          blk_read_time,blk_write_time,active_time,idle_in_transaction_time,stats_reset
        FROM pg_stat_database WHERE datname=current_database()
      )s),
      'wait_groups',(SELECT coalesce(json_agg(s),'[]') FROM (
        SELECT application_name,backend_type,state,wait_event_type,wait_event,count(*) AS count
        FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid()
        GROUP BY application_name,backend_type,state,wait_event_type,wait_event
        ORDER BY application_name,backend_type,state,wait_event_type,wait_event
      )s)
    )"""


def _counters(text):
    return {parts[0].rstrip(":"): int(parts[1]) for line in text.splitlines()
            if len(parts := line.split()) == 2}


def _pressure(text):
    result = {}
    for line in text.splitlines():
        kind, *values = line.split()
        fields = {}
        for value in values:
            key, number = value.split("=", 1)
            fields[key] = int(number) if key == "total" else float(number)
        result[kind] = fields
    return result


def host_observation(owned_processes, proc_root=Path("/proc"), cgroup_root=Path("/sys/fs/cgroup")):
    """Read bounded kernel counters from the campaign's own namespace.

    These counters describe host/observer-cgroup pressure and individual owned
    PIDs. They do not attribute all host activity to the candidate. A process
    disappearing during an intentional fault is recorded as missing, never as
    zero CPU or zero IO. PID reuse is rejected using the original start ticks.
    """
    began = time.perf_counter()
    proc_root, cgroup_root = Path(proc_root), Path(cgroup_root)
    result = {"schema": "funded-lanes-host-resources-v1", "observed_counter": began,
              "observed_wall": time.time(), "clock_ticks_per_second": os.sysconf("SC_CLK_TCK"),
              "page_bytes": os.sysconf("SC_PAGE_SIZE"), "host": {}, "cgroup": {},
              "processes": {}, "errors": []}

    def metric(path, parse, target, key):
        try:
            target[key] = parse(path.read_text())
        except (OSError, ValueError, IndexError, StopIteration) as error:
            target[key] = None
            result["errors"].append({"field": key, "path": str(path), "error": type(error).__name__})

    def cpu(text):
        values = next(line.split()[1:] for line in text.splitlines() if line.startswith("cpu "))
        names = ("user", "nice", "system", "idle", "iowait", "irq", "softirq", "steal", "guest", "guest_nice")
        return dict(zip(names, map(int, values)))

    def memory(text):
        wanted = {"MemTotal", "MemAvailable", "Buffers", "Cached", "Dirty", "Writeback", "SwapTotal", "SwapFree"}
        return {parts[0].rstrip(":"): int(parts[1]) * 1024 for line in text.splitlines()
                if len(parts := line.split()) == 3 and parts[0].rstrip(":") in wanted and parts[2] == "kB"}

    metric(proc_root / "stat", cpu, result["host"], "cpu_ticks")
    metric(proc_root / "meminfo", memory, result["host"], "memory_bytes")
    for resource in ("cpu", "io", "memory"):
        metric(proc_root / "pressure" / resource, _pressure, result["host"], resource + "_pressure")
    try:
        unified = next(line.split(":", 2)[2] for line in (proc_root / "self" / "cgroup").read_text().splitlines()
                       if line.startswith("0::"))
        require(".." not in Path(unified).parts, "invalid observer cgroup path")
        candidate = cgroup_root / unified.lstrip("/")
        selected = candidate if candidate.is_dir() else cgroup_root
        result["cgroup"].update(scope="observer_cgroup", proc_path=unified, filesystem_path=str(selected))

        def cpu_limit(text):
            quota, period = text.split()
            return {"quota_usec": None if quota == "max" else int(quota), "period_usec": int(period)}

        def io(text):
            return {parts[0]: {key: int(value) for key, value in (item.split("=", 1) for item in parts[1:])}
                    for line in text.splitlines() if (parts := line.split())}

        for name, parse in (("cpu.max", cpu_limit), ("cpu.stat", _counters), ("io.stat", io),
                            ("memory.current", lambda value: int(value)),
                            ("memory.max", lambda value: None if value.strip() == "max" else int(value)),
                            ("memory.events", _counters)):
            metric(selected / name, parse, result["cgroup"], name)
        for resource in ("cpu", "io", "memory"):
            metric(selected / (resource + ".pressure"), _pressure, result["cgroup"], resource + ".pressure")
    except (OSError, ValueError, StopIteration) as error:
        result["cgroup"]["missing_reason"] = type(error).__name__

    for name, original in sorted(owned_processes.items()):
        process = {"pid": original.get("pid"), "expected_start_ticks": original.get("start_ticks")}
        result["processes"][name] = process
        if not all(type(process[key]) is int and process[key] > 0 for key in ("pid", "expected_start_ticks")):
            process["missing_reason"] = "original_identity_not_yet_recorded"
            continue
        try:
            base = proc_root / str(original["pid"])
            raw = (base / "stat").read_text()
            fields = raw[raw.rindex(")") + 2:].split()
            require(int(raw.split("(", 1)[0]) == original["pid"]
                    and int(fields[19]) == original["start_ticks"], "owned PID identity changed")
            process.update(state=fields[0], start_ticks=int(fields[19]),
                           user_ticks=int(fields[11]), system_ticks=int(fields[12]),
                           virtual_bytes=int(fields[20]), rss_pages=int(fields[21]))
            metric(base / "io", _counters, process, "io")
        except (OSError, ValueError, IndexError) as error:
            process["missing_reason"] = str(error) if isinstance(error, ValueError) else type(error).__name__
    result["sample_ms"] = (time.perf_counter() - began) * 1000
    return result


def queue_sql():
    """One read-only snapshot, including exports that have never been claimed.

    The first three relations contain pending rows or have a pending index.
    Delivery has no separate unclaimed queue: its exact anti-join necessarily
    considers retained outbox history. Keep that cost visible in sample_query_ms
    instead of estimating row counts or silently omitting never-claimed events.
    The independently owned campaign uses the fixed analytical sink fundedqa.
    """
    return """(
      WITH observed AS MATERIALIZED (
        SELECT extract(epoch FROM clock_timestamp()) AS now
      ), statistics AS MATERIALIZED (
        SELECT count(*) AS n, extract(epoch FROM min(enqueued_at)) AS oldest
        FROM public.billing_lane_projection_pending_v1
      ), logs AS MATERIALIZED (
        SELECT count(*) AS n, min(created_at) AS oldest,
          count(*) FILTER (WHERE next_retry_at=0) AS parked
        FROM public.billing_lane_log_pending_v1
      ), projection AS MATERIALIZED (
        SELECT count(*) AS n, min(created_at) AS oldest
        FROM public.billing_projection_events WHERE delivered_at=0
      ), delivery AS MATERIALIZED (
        SELECT count(*) AS n, min(e.created_at) AS oldest
        FROM public.billing_projection_events e
        WHERE NOT EXISTS (
          SELECT 1 FROM public.billing_projection_deliveries d
          WHERE d.sink_id='fundedqa' AND d.request_id=e.request_id AND d.delivered_at>0
        )
      )
      SELECT json_build_object(
        'lane_statistics',json_build_object('count',s.n,
          'oldest_age_seconds',CASE WHEN s.n=0 THEN 0 ELSE o.now-s.oldest END),
        'lane_logs',json_build_object('count',l.n,'parked_count',l.parked,
          'oldest_age_seconds',CASE WHEN l.n=0 THEN 0 ELSE o.now-l.oldest END),
        'pg_projection',json_build_object('count',p.n,
          'oldest_age_seconds',CASE WHEN p.n=0 THEN 0 ELSE o.now-p.oldest END),
        'ch_delivery',json_build_object('count',d.n,
          'oldest_age_seconds',CASE WHEN d.n=0 THEN 0 ELSE o.now-d.oldest END)
      ) FROM observed o CROSS JOIN statistics s CROSS JOIN logs l
        CROSS JOIN projection p CROSS JOIN delivery d
    )"""


def steady_intervals(clock, settings, config, warmup):
    """Subtract only the fault recovery interval declared before arrivals."""
    end = clock["plateau_seconds"]
    intervals, excluded = [(warmup, end)], None
    fault = config.get("fault")
    if fault:
        affected = {"gateway": QUEUES, "worker": ("lane_statistics", "lane_logs"),
                    "projector": ("pg_projection",), "exporter": ("ch_delivery",),
                    "clickhouse": ("ch_delivery",), "clickhouse_exporter": ("ch_delivery",)}
        require(fault["service"] in affected, "unknown pipeline fault service")
        at, outage = fault["at_seconds"], fault["duration_seconds"]
        require(valid_number(at) and valid_number(outage) and at > 0 and outage > 0
                and at + outage < end, "pipeline fault must occur and restart during arrivals")
        finish = at + outage + settings["fault_lease_seconds"] + settings["fault_catchup_seconds"]
        excluded = {"service": fault["service"], "start_seconds": at, "end_seconds": finish,
                    "outage_seconds": outage, "lease_seconds": settings["fault_lease_seconds"],
                    "catchup_seconds": settings["fault_catchup_seconds"], "declaration": "before_arrivals",
                    "queues": list(affected[fault["service"]])}
        intervals = []
        if warmup < at:
            intervals.append((warmup, min(at, end)))
        if finish < end:
            intervals.append((max(warmup, finish), end))
    return [(begin, finish) for begin, finish in intervals if finish > begin], excluded


def growth_per_second(points):
    """OLS slope in rows/second; separate intervals are never joined."""
    require(len(points) >= 2, "pipeline growth needs multiple actual samples")
    xmean = math.fsum(x for x, _ in points) / len(points)
    ymean = math.fsum(y for _, y in points) / len(points)
    denominator = math.fsum((x - xmean) ** 2 for x, _ in points)
    require(denominator > 0, "pipeline samples have no elapsed observation time")
    return math.fsum((x - xmean) * (y - ymean) for x, y in points) / denominator


def verify_pipeline(root, clock, rows, limits, config):
    """Persist the independent pipeline report, then fail its acceptance stage.

    All raw samples remain in pg-samples. Age/depth bounds apply to every steady
    sample outside that queue's declared fault interval. Unaffected queues keep
    the entire steady interval. Growth is checked independently
    on each interval containing at least three complete observation windows;
    short fragments cannot be combined to manufacture a steady observation.
    """
    report = {"schema": "funded-lanes-pipeline-observation-v1", "accepted": False,
              "failures": [], "queues": {}, "intervals": [],
              "count_semantics": "exact committed pending rows; CH includes never-claimed original outbox IDs",
              "age_semantics": "elapsed since original queue insertion or terminal outbox creation, never request arrival",
              "sample_query_ms_semantics": "psql creation, connection, query execution and result transfer"}
    try:
        settings = limits["pipeline"]
        for field in ("sample_interval_seconds", "max_sample_gap_seconds", "window_seconds", "min_steady_windows",
                      "min_depth", "fault_lease_seconds", "fault_catchup_seconds"):
            require(type(settings[field]) is int and settings[field] > 0, "invalid declared pipeline integer: " + field)
        for field in ("max_oldest_age_seconds", "depth_seconds", "max_growth_per_second"):
            require(valid_number(settings[field]), "invalid declared pipeline limit: " + field)
        require(settings["min_steady_windows"] >= 3
                and settings["window_seconds"] >= 3 * settings["sample_interval_seconds"]
                and settings["sample_interval_seconds"] <= settings["max_sample_gap_seconds"] <= settings["window_seconds"]
                and settings["fault_lease_seconds"] == 120,
                "pipeline observation budget does not cover independent steady windows and the natural lease")
        warmup = limits["warmup_seconds"]
        require(type(warmup) is int and warmup >= clock["stream_seconds"] + clock.get("headers_delay_seconds", 0),
                "pipeline steady observation must exclude the full native warmup")
        require(valid_number(clock["started_counter"]) and type(clock["plateau_seconds"]) is int
                and clock["plateau_seconds"] > 0
                and type(clock["rpm"]) is int and clock["rpm"] > 0
                and type(clock["control_rpm"]) is int and clock["control_rpm"] > 0,
                "invalid original pipeline arrival clock")
        require(rows, "missing actual pipeline observations")
        samples, prior = [], None
        for row in rows:
            require(row.get("schema") == "funded-lanes-pg-sample-v1" and "sample_error" not in row,
                    "pipeline sampler failed during the campaign")
            require(valid_number(row["sample_counter"]) and valid_number(row["sample_query_ms"]),
                    "pipeline sampler has no actual monotonic time or measured query cost")
            require(prior is None or row["sample_counter"] > prior, "pipeline observation clock reset or duplicated")
            prior = row["sample_counter"]
            for name in QUEUES:
                queue = row["queues"][name]
                require(type(queue["count"]) is int and queue["count"] >= 0
                        and valid_number(queue["oldest_age_seconds"]), "invalid actual pipeline observation: " + name)
                require(queue["count"] != 0 or queue["oldest_age_seconds"] == 0,
                        "empty pipeline queue has a nonzero oldest age: " + name)
            parked = row["queues"]["lane_logs"]["parked_count"]
            require(type(parked) is int and 0 <= parked <= row["queues"]["lane_logs"]["count"],
                    "invalid parked original log count")
            if parked:
                report["failures"].append("lane_logs:parked_original_jobs")
            samples.append((row["sample_counter"] - clock["started_counter"], row))
        arrivals = [(t, row) for t, row in samples if 0 <= t <= clock["plateau_seconds"]]
        require(arrivals, "pipeline samples do not overlap the original arrivals")
        intervals, excluded = steady_intervals(clock, settings, config, warmup)
        depth = max(settings["min_depth"], math.ceil((clock["rpm"] + clock["control_rpm"]) / 60 * settings["depth_seconds"]))
        report.update(declared_limits=dict(settings), warmup_seconds=warmup, max_depth=depth,
                      samples=len(samples), arrival_samples=len(arrivals), fault_exclusion=excluded,
                      sample_query_ms=distribution([row["sample_query_ms"] for _, row in arrivals]))
        report["excluded_arrival_samples"] = sum(excluded is not None and
            excluded["start_seconds"] <= t <= excluded["end_seconds"] for t, _ in arrivals)
        for name in QUEUES:
            report["queues"][name] = {"arrival_peak_depth": max(row["queues"][name]["count"] for _, row in arrivals),
                "arrival_max_oldest_age_seconds": max(row["queues"][name]["oldest_age_seconds"] for _, row in arrivals),
                "steady_peak_depth": 0, "steady_max_oldest_age_seconds": 0, "growth_per_second": [],
                "excluded_arrival_samples": report["excluded_arrival_samples"] if excluded and name in excluded["queues"] else 0}
        affected = excluded["queues"] if excluded else QUEUES
        observation_intervals = [(begin, finish, affected, excluded is not None) for begin, finish in intervals]
        unaffected = [name for name in QUEUES if name not in affected]
        if unaffected:
            observation_intervals.append((warmup, clock["plateau_seconds"], unaffected, False))
        qualified, qualified_by_queue = 0, {name: 0 for name in QUEUES}
        for begin, finish, names, omit_fault in observation_intervals:
            observed = [(t, row) for t, row in arrivals if begin <= t <= finish and not
                        (omit_fault and excluded["start_seconds"] <= t <= excluded["end_seconds"])]
            interval = {"start_seconds": begin, "end_seconds": finish, "samples": len(observed),
                        "queues": list(names), "windows": []}
            report["intervals"].append(interval)
            if not observed:
                report["failures"].append("missing_steady_samples:" + str(begin))
                continue
            gaps = [observed[0][0] - begin, finish - observed[-1][0]]
            gaps.extend(current[0] - previous[0] for previous, current in zip(observed, observed[1:]))
            interval["max_sample_gap_seconds"] = max(gaps)
            if max(gaps) > settings["max_sample_gap_seconds"]:
                report["failures"].append("steady_sample_gap:" + str(begin))
            for _, row in observed:
                for name in names:
                    queue, summary = row["queues"][name], report["queues"][name]
                    summary["steady_peak_depth"] = max(summary["steady_peak_depth"], queue["count"])
                    summary["steady_max_oldest_age_seconds"] = max(summary["steady_max_oldest_age_seconds"], queue["oldest_age_seconds"])
                    if queue["count"] > depth:
                        report["failures"].append(name + ":steady_depth")
                    if queue["oldest_age_seconds"] > settings["max_oldest_age_seconds"]:
                        report["failures"].append(name + ":steady_oldest_age")
            width = settings["window_seconds"]
            first_window = math.ceil(begin / width) * width
            required_samples = max(3, width // settings["sample_interval_seconds"] - 1)
            for start in range(first_window, math.floor(finish / width) * width, width):
                window_rows = [(t, row) for t, row in observed if start <= t < start + width]
                interval["windows"].append({"start_seconds": start, "end_seconds": start + width,
                                            "samples": len(window_rows)})
                if len(window_rows) < required_samples:
                    report["failures"].append("incomplete_steady_window:" + str(start))
            interval["growth_qualified"] = len(interval["windows"]) >= settings["min_steady_windows"]
            if not interval["growth_qualified"]:
                continue
            qualified += 1
            for name in names:
                qualified_by_queue[name] += 1
                growth = growth_per_second([(t, row["queues"][name]["count"]) for t, row in observed])
                report["queues"][name]["growth_per_second"].append({"start_seconds": begin, "end_seconds": finish,
                                                                    "rows_per_second": growth})
                if growth > settings["max_growth_per_second"]:
                    report["failures"].append(name + ":growing_steady_backlog:" + str(begin))
        report["qualified_intervals"] = qualified
        report["qualified_intervals_by_queue"] = qualified_by_queue
        for name, count in qualified_by_queue.items():
            if not count:
                report["failures"].append("insufficient_unexcluded_steady_observation:" + name)
        report["failures"] = sorted(set(report["failures"]))
        report["accepted"] = not report["failures"]
    except (ValueError, KeyError, TypeError) as error:
        report["failures"].append("invalid_observation:" + str(error))
        write_json(root / "pipeline-observation.json", report)
        raise
    write_json(root / "pipeline-observation.json", report)
    require(report["accepted"], "pipeline stability failed: " + ", ".join(report["failures"]))
    return report
