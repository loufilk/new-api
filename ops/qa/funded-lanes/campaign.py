#!/usr/bin/env python3
"""Keep fixture, gateway, load, faults and exports in one owned process tree."""
import argparse
import asyncio
import gzip
import hashlib
import os
from pathlib import Path
import signal
import shutil
import sys
import time
from types import SimpleNamespace

from aiohttp import ClientSession, ClientTimeout

from common import (EvidenceWriter, argv_fingerprint, process_identity, read_json, require, reserve_port,
                    sha256, strict_json, validate_service_identity, verify_process, write_json)
import fixture
import provenance
import workload

HERE = Path(__file__).resolve().parent


async def capture_stdout(reader, path):
    """Retain every received byte, including separate gzip members after restart."""
    digest, count = hashlib.sha256(), 0
    with gzip.open(path, "ab", compresslevel=1) as output:
        os.chmod(path, 0o600)
        while True:
            block = await reader.read(65536)
            if not block:
                break
            output.write(block)
            digest.update(block)
            count += len(block)
    return {"stdout_bytes": count, "stdout_sha256": digest.hexdigest()}


class Campaign:
    def __init__(self, config, config_path):
        require(config.get("schema") == "funded-lanes-campaign-v1", "unknown campaign contract")
        self.config, self.config_path = config, config_path
        self.root = Path(config["root"]).resolve()
        self.processes, self.logs, self.history, self.replacements = {}, [], [], {}
        self.log_tasks = {}
        self.infra = None
        self.background = []

    def expand(self, text):
        require(isinstance(text, str), "command and environment values must be strings")
        for key, value in self.replacements.items():
            text = text.replace("{" + key + "}", value)
        return text

    def environment(self, spec):
        env = {**os.environ, "GOMAXPROCS": "2", "LD_LIBRARY_PATH": self.infra["pg_lib_dir"],
               "FUNDED_QA_MIN_FREE_MIB": str(self.config.get("min_free_mib", 1024))}
        if spec.get("env_file"):
            saved = read_json(self.expand(spec["env_file"]))
            require(isinstance(saved, dict) and all(isinstance(value, str) for value in saved.values()),
                    "runtime environment file must contain string values")
            env.update(saved)
        env.update({key: self.expand(value) for key, value in spec.get("env", {}).items()})
        return env

    async def step(self, spec, name):
        argv = [self.expand(value) for value in spec["argv"]]
        require(argv and Path(argv[0]).is_absolute(), "fixture steps require absolute executables; no shell")
        with (self.root / (name + ".log")).open("ab") as output:
            child = await asyncio.create_subprocess_exec(*argv, cwd=self.root,
                env=self.environment(spec), stdin=asyncio.subprocess.DEVNULL,
                stdout=output, stderr=asyncio.subprocess.STDOUT)
            try:
                code = await asyncio.wait_for(child.wait(), timeout=spec.get("timeout_seconds", 60))
            except asyncio.TimeoutError:
                child.terminate()
                await child.wait()
                raise
        require(code == 0, name + " failed; see its owned log")

    async def start_service(self, name, spec):
        require(name.isidentifier() and name not in self.processes, "duplicate or invalid service name")
        argv = [self.expand(value) for value in spec["argv"]]
        require(argv and Path(argv[0]).is_absolute(), "service executable must be absolute")
        spawn_argv_sha256 = argv_fingerprint(argv)
        compressed = spec.get("compress_log") is True
        log_path = self.root / (name + (".log.gz" if compressed else ".log"))
        log = asyncio.subprocess.PIPE if compressed else log_path.open("ab")
        if not compressed:
            self.logs.append(log)
        child = await asyncio.create_subprocess_exec(*argv, cwd=self.root, env=self.environment(spec),
            stdin=asyncio.subprocess.DEVNULL, stdout=log, stderr=asyncio.subprocess.STDOUT)
        if compressed:
            self.log_tasks[child.pid] = asyncio.create_task(capture_stdout(child.stdout, log_path))
        record = {"pid": child.pid, "name": name, "started_counter": time.perf_counter(),
                  "started_wall": time.time(), "spawn_argv_sha256": spawn_argv_sha256,
                  "stdout_path": str(log_path), "stdout_encoding": "gzip" if compressed else "plain"}
        self.processes[name] = (child, record, spec)
        self.history.append(record)
        identity = asyncio.create_task(asyncio.to_thread(process_identity, child.pid))
        try:
            record.update(await asyncio.shield(identity))
        except asyncio.CancelledError:
            # Cleanup must retain the original ownership fence even when startup
            # is cancelled while /proc is being read in the worker thread.
            record.update(await identity)
            raise
        record["binary_sha256"] = await asyncio.to_thread(sha256, f"/proc/{child.pid}/exe")
        await asyncio.to_thread(verify_process, record)
        write_json(self.root / "processes.json", self.history)
        if spec.get("candidate") is True:
            require(record["binary_sha256"] == self.source["binary_sha256"], "running candidate binary differs from provenance")
        if spec.get("component"):
            require(record["binary_sha256"] == self.source["component_binaries"][spec["component"]]["sha256"],
                    "running analytical component differs from its pinned build")
        if spec.get("ready_command"):
            await self.step(spec["ready_command"], name + "-readiness")
            require(child.returncode is None, name + " exited before readiness")
        elif "ready_url" in spec:
            url = self.expand(spec["ready_url"])
            require(url.startswith("http://127.0.0.1:"), "readiness probe must target owned loopback")
            deadline = time.monotonic() + spec.get("ready_timeout_seconds", 30)
            async with ClientSession(timeout=ClientTimeout(total=2), trust_env=False) as client:
                while time.monotonic() < deadline:
                    require(child.returncode is None, name + " exited before readiness")
                    try:
                        async with client.get(url, allow_redirects=False) as response:
                            if response.status == 200:
                                break
                    except (OSError, asyncio.TimeoutError):
                        pass
                    await asyncio.sleep(.1)
                else:
                    raise TimeoutError(name + " readiness deadline exceeded")
        # /proc may expose an empty command during startup. Retain that first
        # sample, then qualify a fresh nonempty observation after readiness.
        command_deadline = time.monotonic() + 1
        while True:
            require(child.returncode is None, name + " exited before command qualification")
            actual = await asyncio.to_thread(verify_process, record)
            if actual["cmdline_bytes"] > 0:
                validate_service_identity(record, actual)
                break
            require(time.monotonic() < command_deadline, name + " command line remained empty after readiness")
            await asyncio.sleep(.01)
        record["ready_counter"] = time.perf_counter()
        record["ready_identity"] = {**actual, "observed_counter": record["ready_counter"], "observed_wall": time.time()}
        write_json(self.root / "processes.json", self.history)
        return record

    async def stop_service(self, name, kill=False):
        child, record, spec = self.processes[name]
        if child.returncode is None:
            actual = await asyncio.to_thread(verify_process, record)
            record.setdefault("pre_signal_identity", {**actual, "observed_counter": time.perf_counter(),
                                                       "observed_wall": time.time()})
            record.setdefault("stop_requested_counter", time.perf_counter())
            record.setdefault("stop_requested_wall", time.time())
            record.setdefault("stop_signal", "SIGKILL" if kill else "SIGTERM")
            child.send_signal(signal.SIGKILL if kill else signal.SIGTERM)
            write_json(self.root / "processes.json", self.history)
            try:
                await asyncio.wait_for(child.wait(), timeout=spec.get("stop_timeout_seconds", 155))
            except asyncio.TimeoutError:
                actual = await asyncio.to_thread(verify_process, record)
                record["pre_force_kill_identity"] = {**actual, "observed_counter": time.perf_counter(),
                                                      "observed_wall": time.time()}
                child.kill()
                await child.wait()
                record["forced_after_drain_deadline"] = True
        record.update(exit_code=child.returncode, stopped_counter=time.perf_counter(), stopped_wall=time.time())
        if child.pid in self.log_tasks:
            record.update(await asyncio.wait_for(asyncio.shield(self.log_tasks[child.pid]), timeout=15))
            self.log_tasks.pop(child.pid)
        self.processes.pop(name)
        write_json(self.root / "processes.json", self.history)
        return record, spec

    async def monitor(self):
        from pipeline_observation import host_observation, queue_sql, resource_sql
        writer = EvidenceWriter(self.root / "pg-samples.jsonl.gz", self.config.get("min_free_mib", 1024) * 1024 ** 2)
        try:
            while True:
                for name, (process, record, _) in self.processes.items():
                    require(process.returncode is None or "stop_requested_counter" in record,
                            name + " exited unexpectedly during the arrival campaign")
                for task in self.log_tasks.values():
                    if task.done():
                        await task
                sql = """SELECT json_build_object('sample_wall_ns',(extract(epoch from clock_timestamp())*1000000000)::bigint,
                'backends',(SELECT count(*) FROM pg_stat_activity WHERE datname=current_database()),
                'lock_waiters',(SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock'),
                'io_waiters',(SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='IO'),
                'deadlocks',(SELECT deadlocks FROM pg_stat_database WHERE datname=current_database()),
                'database_bytes',pg_database_size(current_database()),
                'wal_bytes',(SELECT coalesce(sum(size),0) FROM pg_ls_waldir()),
                'states',(SELECT coalesce(json_object_agg(state,n),'{}') FROM
                    (SELECT state,count(*) n FROM billing_finalizations GROUP BY state)s),
                'queues',""" + queue_sql() + ",'resources'," + resource_sql() + ")"
                env = {**self.environment({}), "PGOPTIONS": "-c statement_timeout=2000 -c lock_timeout=500"}
                query_started = time.perf_counter()
                child = await asyncio.create_subprocess_exec(str(Path(self.infra["pg_bin_dir"]) / "psql"),
                    self.infra["pg_dsn"], "-XqAt", "-v", "ON_ERROR_STOP=1", "-c", sql,
                    env=env, stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.PIPE)
                stdout, stderr = await child.communicate()
                query_finished = time.perf_counter()
                row = strict_json(stdout) if child.returncode == 0 else {"sample_error": stderr.decode()[-200:]}
                row.update(schema="funded-lanes-pg-sample-v1", sample_counter=query_finished,
                           sample_query_ms=(query_finished - query_started) * 1000,
                           disk_free_bytes=shutil.disk_usage(self.root).free)
                owned = {name: dict(record) for name, record in self.infra.get("services", {}).items()}
                owned.update({name: dict(record) for name, (_, record, _) in self.processes.items()})
                row["host_resources"] = await asyncio.to_thread(host_observation, owned)
                writer.emit(row)
                await asyncio.sleep(self.config.get("sample_seconds", 5))
        finally:
            writer.close()

    async def fault(self, plan):
        name = plan["service"]
        require(name not in ("mock", "postgres", "redis"), "fault target must be a declared owned application service")
        clock_path = self.root / "load" / "load-clock.json"
        while not clock_path.exists():
            await asyncio.sleep(.05)
        clock = read_json(clock_path)
        require(0 < plan["at_seconds"] < clock["plateau_seconds"] - plan["duration_seconds"],
                "fault must start and recover within arrivals")
        await asyncio.sleep(max(0, clock["started_counter"] + plan["at_seconds"] - time.perf_counter()))
        before_rows = None
        if name == "clickhouse":
            from analytics import query
            _, body = await asyncio.to_thread(query, self.root, "SELECT count() FROM newapi_analytics.billing_events")
            before_rows = int(body.strip())
            require(before_rows > 0, "ClickHouse fault has no original application events before outage")
        killed, spec = await self.stop_service(name, kill=True)
        receipt = {"schema": "funded-lanes-owned-fault-v1", "service": name, "load_clock": clock,
                   "plan": plan, "killed": killed}
        if name == "clickhouse":
            from urllib.parse import urlsplit
            context = read_json(self.root / "analytics-context.json")
            receipt["before_rows"] = before_rows
            try:
                reader, writer = await asyncio.open_connection("127.0.0.1", urlsplit(context["endpoint"]).port)
                writer.close()
                await writer.wait_closed()
                receipt["connection_refused"] = False
            except ConnectionRefusedError:
                receipt["connection_refused"] = True
            require(receipt["connection_refused"], "owned ClickHouse listener remained alive after recorded process death")
        write_json(self.root / "fault.json", receipt)
        await asyncio.sleep(plan["duration_seconds"])
        if name == "clickhouse":
            sql = "SELECT row_to_json(t) FROM (SELECT * FROM billing_projection_deliveries WHERE delivered_at=0 AND failure_code='insert_unconfirmed' AND failure_count>0 ORDER BY request_id)t"
            child = await asyncio.create_subprocess_exec(str(Path(self.infra["pg_bin_dir"]) / "psql"), self.infra["pg_dsn"],
                "-XqAt", "-v", "ON_ERROR_STOP=1", "-c", sql, env=self.environment({}),
                stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.PIPE)
            stdout, _ = await child.communicate()
            require(child.returncode == 0, "failed delivery cohort snapshot failed")
            rows = [strict_json(line) for line in stdout.splitlines() if line.strip()]
            require(rows, "actual ClickHouse outage did not leave an original unconfirmed delivery cohort")
            output = EvidenceWriter(self.root / "fault-deliveries.jsonl.gz", self.config.get("min_free_mib", 1024) * 1024 ** 2)
            try:
                for row in rows:
                    output.emit(row)
            finally:
                output.close()
            receipt["failed_original_ids"] = len(rows)
        receipt["restarted"] = await self.start_service(name, spec)
        if name == "clickhouse":
            _, body = await asyncio.to_thread(query, self.root, "SELECT count() FROM newapi_analytics.billing_events")
            receipt["after_restart_rows"] = int(body.strip())
            require(receipt["after_restart_rows"] >= before_rows, "owned ClickHouse restart lost original stored rows")
        write_json(self.root / "fault.json", receipt)

    async def graceful(self, plan):
        require(plan["service"] == "gateway" and 0 < plan["after_arrivals_seconds"] <= 10
                and plan["deadline_seconds"] == 180, "invalid owned long-stream shutdown plan")
        clock_path = self.root / "load" / "load-clock.json"
        while not clock_path.exists():
            await asyncio.sleep(.05)
        clock = read_json(clock_path)
        require(clock["stream_seconds"] == 120, "shutdown evidence requires actual 120-second SSE streams")
        due = clock["started_counter"] + clock["plateau_seconds"] + plan["after_arrivals_seconds"]
        await asyncio.sleep(max(0, due - time.perf_counter()))
        fixture_contract = workload.fixture_contract(self.root / "fixture.private.json")
        async with ClientSession(timeout=ClientTimeout(total=2), trust_env=False) as client:
            async with client.get(fixture_contract["mock_url"] + "/state", allow_redirects=False) as response:
                require(response.status == 200, "shutdown cannot observe its actual upstream streams")
                state = strict_json(await workload.read_body(response))
        require(state["pid"] == clock["mock_at_start"]["pid"] and state["fixture_id"] == clock["fixture_id"]
                and state["content_streams"] > 0, "no original in-flight SSE content before SIGTERM")
        receipt = {"schema": "funded-lanes-graceful-v1", "plan": plan, "load_clock": clock,
                   "mock_before_signal": state, "observed_counter": time.perf_counter()}
        write_json(self.root / "graceful.json", receipt)
        require(self.processes["gateway"][2]["stop_timeout_seconds"] == plan["deadline_seconds"],
                "gateway stop deadline differs from its declared shutdown plan")
        stopped, _ = await self.stop_service("gateway")
        receipt["stopped"] = stopped
        receipt["shutdown_seconds"] = stopped["stopped_counter"] - stopped["stop_requested_counter"]
        write_json(self.root / "graceful.json", receipt)
        require(stopped["exit_code"] == 0 and not stopped.get("forced_after_drain_deadline")
                and receipt["shutdown_seconds"] <= plan["deadline_seconds"],
                "owned gateway did not finish its real in-flight SSE shutdown within 180 seconds")

    async def run(self):
        self.source = provenance.capture(self.config, self.config_path)
        limits = self.config["acceptance_limits"]
        require(sha256(limits["path"]) == limits["sha256"], "acceptance limits changed after campaign configuration")
        infra_args = {key.replace("-", "_"): value for key, value in self.config["infra"].items()}
        for name in ("pg_bin_dir", "pg_lib_dir", "pg_share_dir", "redis_bin"):
            infra_args[name] = Path(infra_args[name]).resolve()
        self.infra = fixture.start(SimpleNamespace(root=self.root, pg_port=0, redis_port=0,
                min_free_mib=self.config.get("min_start_free_mib", 3072), **infra_args))
        try:
            write_json(self.root / "provenance.json", self.source)
            (self.root / "acceptance-limits.json").write_bytes(Path(limits["path"]).read_bytes())
            (self.root / "campaign.private.json").write_bytes(self.config_path.read_bytes())
            (self.root / "campaign.private.json").chmod(0o600)
            (self.root / "load").mkdir(mode=0o700)
            ports = {name: reserve_port() for name in ("GATEWAY", "MOCK", "WORKER", "CLICKHOUSE")}
            self.replacements = {"ROOT": str(self.root), "SOURCE_ROOT": self.config["source_root"],
                "CANDIDATE": self.config["candidate_binary"], "PG_DSN": self.infra["pg_dsn"],
                "REDIS_URL": self.infra["redis_url"], "FIXTURE_ID": self.infra["fixture_id"],
                "FIXTURE": str(self.root / "fixture.private.json"),
                **{name + "_PORT": str(value[1]) for name, value in ports.items()}}
            for listener, _ in ports.values():
                listener.close()
            profile = self.config["profile"]
            mock_spec = {"argv": [sys.executable, str(HERE / "workload.py"), "mock", "--fixture-id", "{FIXTURE_ID}",
                "--port", "{MOCK_PORT}", "--output", "{ROOT}/mock.jsonl.gz", "--stream-seconds",
                str(profile.get("stream_seconds", 120)), "--delay-ms", str(profile.get("delay_ms", 20)),
                "--headers-delay-seconds", str(profile.get("headers_delay_seconds", 0)),
                "--min-free-mib", str(self.config.get("min_free_mib", 1024))],
                "ready_url": "http://127.0.0.1:{MOCK_PORT}/state", "stop_timeout_seconds": profile.get("stream_seconds", 120) + 35}
            await self.start_service("mock", mock_spec)
            for index, spec in enumerate(self.config.get("setup", [])):
                await self.step(spec, "setup-" + str(index))
            fixture_contract = workload.fixture_contract(self.root / "fixture.private.json")
            require(fixture_contract["fixture_id"] == self.infra["fixture_id"], "seed fixture identity changed")
            for spec in self.config["services"]:
                await self.start_service(spec["name"], spec)
                for index, after in enumerate(spec.get("after_start", [])):
                    await self.step(after, spec["name"] + "-after-start-" + str(index))
            self.background.append(asyncio.create_task(self.monitor()))
            controllers = []
            if self.config.get("fault"):
                if self.config["fault"]["service"] == "clickhouse_exporter":
                    from faults import run_clickhouse_exporter_fault
                    controllers.append(asyncio.create_task(run_clickhouse_exporter_fault(self, self.config["fault"])))
                else:
                    controllers.append(asyncio.create_task(self.fault(self.config["fault"])))
            if self.config.get("graceful"):
                require(not self.config.get("fault"), "run graceful shutdown and abrupt faults as separate campaigns")
                controllers.append(asyncio.create_task(self.graceful(self.config["graceful"])))
            self.background.extend(controllers)
            arguments = {"fixture": self.root / "fixture.private.json", "output": self.root / "load" / "clients.jsonl.gz",
                "rpm": 3000, "control_rpm": 60, "seconds": 1800, "stream_seconds": 120, "long_every": 10,
                "headers_delay_seconds": 0,
                "max_inflight": 4096, "max_schedule_lag_ms": 500, "min_free_mib": self.config.get("min_free_mib", 1024),
                "drain_timeout_seconds": 60, "stop_file": str(self.root / "STOP"), **profile}
            load_task = asyncio.create_task(workload.load(SimpleNamespace(**arguments)))
            watched = {load_task, *self.background}
            try:
                while load_task in watched:
                    done, _ = await asyncio.wait(watched, return_when=asyncio.FIRST_COMPLETED)
                    for completed in done:
                        await completed
                        watched.remove(completed)
            finally:
                if not load_task.done():
                    load_task.cancel()
                    await asyncio.gather(load_task, return_exceptions=True)
            for controller in controllers:
                await controller
            for index, spec in enumerate(self.config.get("drain", [])):
                await self.step(spec, "drain-" + str(index))
            for name in self.config.get("quiesce_before_export", []):
                if name in self.processes:
                    await self.stop_service(name)
            for index, spec in enumerate(self.config.get("export", [])):
                await self.step(spec, "export-" + str(index))
            failures = [task.exception() for task in self.background if task.done() and not task.cancelled() and task.exception()]
            require(not failures, "monitor or fault controller failed: " + repr(failures))
            write_json(self.root / "campaign-result.json", {"schema": "funded-lanes-campaign-result-v1",
                "execution_completed": True, "acceptance_evaluated": False,
                "source_revision": self.source["source_revision"], "binary_sha256": self.source["binary_sha256"]})
        finally:
            original_failure = sys.exc_info()[0] is not None
            cleanup_failures = []
            for task in self.background:
                task.cancel()
            if self.background:
                await asyncio.gather(*self.background, return_exceptions=True)
            for name in reversed(list(self.processes)):
                try:
                    await self.stop_service(name)
                except Exception as error:
                    cleanup_failures.append({"service": name, "error": type(error).__name__, "detail": str(error)})
            for log in self.logs:
                log.close()
            if self.infra:
                try:
                    fixture.stop_manifest(self.infra)
                except Exception as error:
                    cleanup_failures.append({"service": "owned-infrastructure", "error": type(error).__name__, "detail": str(error)})
            write_json(self.root / "cleanup.json", {"all_owned_processes_stopped": not cleanup_failures, "failures": cleanup_failures})
            if cleanup_failures and not original_failure:
                raise ValueError("owned process cleanup failed; inspect cleanup.json")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("config", type=Path)
    args = parser.parse_args()
    asyncio.run(Campaign(read_json(args.config), args.config.resolve()).run())


if __name__ == "__main__":
    main()
