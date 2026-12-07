#!/usr/bin/env python3
"""Real isolated PG/Redis three-role upgrade, worker crash and stream drain."""
import asyncio
import json
import os
import pathlib
import secrets
import signal
import socket
import subprocess
import sys
import time
import urllib.request
import uuid

from aiohttp import ClientSession, ClientTimeout
from harness import observe_chat_frame, read_chat_stream, strict_json
from preflight import source_preflight
from query_mode_evidence import capture_mode, configured_mode, ENVIRONMENT_KEY
from reconcile import reconcile

ROOT = pathlib.Path(__file__).resolve().parents[3]
HERE = pathlib.Path(__file__).resolve().parent
DSN = "postgres://qa@127.0.0.1:56561/coreupgrade?sslmode=disable"
PRICING = "SELECT row_to_json(t) FROM (SELECT key,value FROM options WHERE key IN ('ModelRatio','CompletionRatio','GroupRatio','GroupGroupRatio','ModelPrice','billing_setting.billing_mode') ORDER BY key)t"
BALANCES = "SELECT id,quota,quota_paid,quota_bonus,quota_reward,used_quota FROM users WHERE id IN (5301,5302) ORDER BY id"
TOKENS = "SELECT row_to_json(t) FROM (SELECT id,user_id,remain_quota,used_quota FROM tokens WHERE id IN (5401,5402) ORDER BY id)t"


ROLE_RECOVERY_FAULT_SQL = """CREATE TABLE qa_role_fault(active boolean NOT NULL); INSERT INTO qa_role_fault VALUES(true);
CREATE TABLE qa_role_settlement_audit(request_id text NOT NULL, backend_pid integer NOT NULL,
 application_name text NOT NULL, settled_at timestamptz NOT NULL);
CREATE FUNCTION qa_role_record_settled() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.state='settled' AND OLD.state IS DISTINCT FROM NEW.state THEN
  INSERT INTO qa_role_settlement_audit VALUES(NEW.request_id,pg_backend_pid(),current_setting('application_name'),clock_timestamp());
 END IF; RETURN NEW;
END $$;
CREATE TRIGGER qa_role_settlement_writer AFTER UPDATE ON billing_finalizations FOR EACH ROW EXECUTE FUNCTION qa_role_record_settled();
CREATE FUNCTION qa_role_fail_settlement() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.id=5401 AND NEW.used_quota<OLD.used_quota AND EXISTS(SELECT 1 FROM qa_role_fault WHERE active) THEN
  RAISE EXCEPTION 'isolated role recovery fault' USING ERRCODE='40001';
 END IF; RETURN NEW;
END $$;
CREATE TRIGGER qa_role_settlement_fault BEFORE UPDATE ON tokens FOR EACH ROW EXECUTE FUNCTION qa_role_fail_settlement();"""


def verify_recovery_writer(rows, request_id, application_name):
    """A committed original-ID transition must identify the replacement writer."""
    if (type(rows) is not list or len(rows) != 1 or type(rows[0]) is not dict
            or rows[0].get("request_id") != request_id
            or rows[0].get("application_name") != application_name
            or type(rows[0].get("backend_pid")) is not int or rows[0]["backend_pid"] <= 0):
        raise ValueError("original receipt was not settled exactly once by the replacement worker")
    return rows[0]


class Campaign:
    def __init__(self):
        self.output = pathlib.Path(os.environ["QA_EVIDENCE"])
        if not self.output.is_absolute() or self.output.exists():
            raise ValueError("new absolute isolated evidence directory required")
        self.output.mkdir(parents=True)
        (self.output / "home").mkdir()
        self.runtime = pathlib.Path(os.environ["QA_RUNTIME"])
        self.pg = self.runtime / "pg18/usr/lib/postgresql/18/bin"
        self.redis = self.runtime / "redis-oci/usr/local/bin/redis-server"
        self.candidate = os.environ["QA_BINARY"]
        self.processes, self.logs = {}, []
        self.process_query_modes = {}
        self.query_mode = configured_mode()
        self.pg_started = False
        self.events = []
        self.common_env = {
            "PATH": os.environ["PATH"], "LD_LIBRARY_PATH": os.environ.get("LD_LIBRARY_PATH", ""),
            "HOME": str(self.output / "home"), "SQL_DSN": DSN, "LOG_SQL_DSN": "",
            "REDIS_CONN_STRING": "redis://127.0.0.1:56562/0", "SESSION_SECRET": secrets.token_hex(32),
            "NODE_TYPE": "master", "HTTP_BIND_ADDRESS": "127.0.0.1", "GIN_MODE": "release",
            "GOMAXPROCS": "4", "SQL_MAX_OPEN_CONNS": "20", "SQL_MAX_IDLE_CONNS": "5",
            "GLOBAL_API_RATE_LIMIT": "12000", "GLOBAL_API_RATE_LIMIT_DURATION": "60",
            "TRUSTED_PROXIES": "none", "MEMORY_CACHE_ENABLED": "true", "SHUTDOWN_TIMEOUT_SECONDS": "180",
        }
        self.release = uuid.uuid4().hex
        self.http = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def record(self, event, **values):
        row = {"event": event, "wall_seconds": time.time(), **values}
        self.events.append(row)
        with (self.output / "role-events.jsonl").open("a") as output:
            output.write(json.dumps(row) + "\n")

    def command(self, args, **kwargs):
        return subprocess.run([str(value) for value in args], env=self.common_env,
                              cwd=self.output, text=True, check=True, timeout=120, **kwargs)

    def sql(self, statement):
        return self.command([self.pg / "psql", DSN, "-XqAt", "-v", "ON_ERROR_STOP=1", "-c", statement],
                            capture_output=True).stdout.strip()

    def launch(self, name, args, additions=None):
        log = (self.output / (name + ".log")).open("w")
        self.logs.append(log)
        proc = subprocess.Popen([str(value) for value in args], cwd=self.output,
                                env={**self.common_env, **(additions or {})}, stdout=log, stderr=subprocess.STDOUT)
        self.processes[name] = proc
        self.record("started", name=name, pid=proc.pid)
        return proc

    def start_app(self, name, port, role=None, binary=None):
        # Keep the caller's actual old/new login during the offline handoff.
        # The writer audit name identifies that connection without substituting
        # the fixture operator's privileged qa login.
        base_dsn = self.common_env["SQL_DSN"]
        named_dsn = base_dsn + ("&" if "?" in base_dsn else "?") + "application_name=coreqa-" + name
        additions = {"PORT": str(port), "NODE_NAME": name, "SQL_DSN": named_dsn}
        if role:
            additions.update(NEWAPI_PROCESS_PROFILE="core-v1", NEWAPI_PROCESS_ROLE=role,
                             CORE_IM21_MIGRATION_MODE="serve", CORE_IM21_ROLLOUT_MODE="active",
                             CORE_IM21_RELEASE_ID=self.release)
            mode = self.query_mode if self.common_env.get("BILLING_ACCOUNT_ADMISSION_CONFIG_JSON") else "simple"
            additions[ENVIRONMENT_KEY] = "" if mode == "simple" else mode
            self.process_query_modes[name] = (role, mode)
        return self.launch(name, [binary or self.candidate, "--port", port, "--log-dir", self.output / (name + "-logs")], additions)

    async def ready(self, name, port, path="/api/readyz"):
        deadline = time.monotonic() + 120
        while time.monotonic() < deadline:
            if self.processes[name].poll() is not None:
                raise RuntimeError(name + " exited before readiness")
            try:
                with self.http.open(f"http://127.0.0.1:{port}{path}", timeout=1) as response:
                    if response.status == 200:
                        if name == "mock":
                            state = json.load(response)
                            if state.get("kind") != "coreqa-mock-v1" or state.get("pid") != self.processes[name].pid or any(type(state.get(key)) is not int or state[key] < 0 for key in ("active", "peak", "accepted", "received")):
                                raise RuntimeError("mock readiness is not bound to the owned process")
                        self.record("ready", name=name, port=port)
                        if name in self.process_query_modes:
                            role, mode = self.process_query_modes[name]
                            witness = capture_mode(self.processes[name].pid, mode, self.output / (name + ".log"), role)
                            with (self.output / (name + "-query-mode.jsonl")).open("a") as output:
                                output.write(json.dumps(witness) + "\n")
                        return
            except OSError:
                pass
            await asyncio.sleep(.2)
        raise RuntimeError(name + " readiness timed out")

    async def stop(self, name, timeout=195):
        proc = self.processes[name]
        if proc.poll() is None:
            proc.terminate()
        code = await asyncio.to_thread(proc.wait, timeout=timeout)
        self.record("stopped", name=name, exit_code=code)
        if code != 0:
            raise RuntimeError(name + " did not drain successfully")

    async def crash_worker(self):
        worker = self.processes["worker"]
        if worker.poll() is not None:
            raise RuntimeError("old worker exited before the intended abrupt failure")
        worker.kill()
        code = await asyncio.to_thread(worker.wait, timeout=10)
        if code != -signal.SIGKILL:
            raise RuntimeError("old worker did not terminate from the injected SIGKILL")
        self.record("worker_crashed", pid=worker.pid, exit_code=code)

    async def wait_receipt(self, request, predicate, timeout=30):
        if not request.replace("_", "").replace("-", "").isalnum():
            raise ValueError("invalid gateway request identifier")
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            raw = self.sql("SELECT row_to_json(t) FROM (SELECT request_id,state,actual_quota,attempts,next_retry_at,settlement_log_retry_at FROM billing_finalizations WHERE request_id='" + request + "')t")
            if raw:
                row = json.loads(raw)
                if predicate(row):
                    return row
            await asyncio.sleep(.2)
        raise RuntimeError("receipt did not reach its independently required state")

    async def request(self, client, fixture, run, who, number, stream=False, headers=None):
        fid = f"coreqa:{run}:{who}:{'long' if stream else 'short'}:{number}"
        row = {"fixture_id": fid, "account": who, "attempt": 1, "stream": stream}
        payload = {"model": "gpt-4o-mini", "messages": [{"role": "user", "content": fid}], "max_tokens": 16, "stream": stream}
        if stream:
            payload["stream_options"] = {"include_usage": True}
        began = time.perf_counter()
        async with client.post("http://127.0.0.1:56563/v1/chat/completions", json=payload,
                               headers={"Authorization": "Bearer " + fixture["keys"][who]["key"]}, allow_redirects=False) as response:
            row.update(status=response.status, request_id=response.headers.get("X-Oneapi-Request-Id"))
            if response.status != 200:
                raise RuntimeError("isolated role relay failed: " + (await response.text())[:600])
            if headers:
                headers.set()
            row["terminal"] = (await read_chat_stream(response, row, began) if stream else
                               observe_chat_frame(row, strict_json(await response.read()), began, "message"))
        row.update(duration_ms=(time.perf_counter() - began) * 1000,
                   outcome="success" if row["terminal"] else "stream_failure")
        with (self.output / "client.jsonl").open("a") as output:
            output.write(json.dumps(row) + "\n")
        if not row["terminal"]:
            raise RuntimeError("role relay did not finish its original response")
        return row

    async def run(self):
        provenance = source_preflight(ROOT, self.output)
        (self.output / "preflight.json").write_text(json.dumps(provenance, indent=2))
        for port in (56561, 56562, 56563, 56564, 56565, 56566, 56567):
            with socket.socket() as candidate:
                candidate.bind(("127.0.0.1", port))
        self.command([self.pg / "initdb", "-D", self.output / "pgdata", "-L", self.runtime / "pg18/usr/share/postgresql/18", "-U", "qa", "-A", "trust", "--no-locale", "--encoding=UTF8"], capture_output=True)
        self.command([self.pg / "pg_ctl", "-D", self.output / "pgdata", "-l", self.output / "pg.log", "-o",
                      "-p 56561 -h 127.0.0.1 -c unix_socket_directories= -c max_connections=100", "-w", "start"], capture_output=True)
        self.pg_started = True
        database_owner = []
        if self.query_mode != "simple":
            self.command([self.pg / "psql", "postgres://qa@127.0.0.1:56561/postgres?sslmode=disable", "-XqAt", "-v", "ON_ERROR_STOP=1", "-c",
                          "CREATE ROLE newapi_legacy_runtime LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION"], capture_output=True)
            database_owner = ["-O", "newapi_legacy_runtime"]
            self.common_env["SQL_DSN"] = "postgres://newapi_legacy_runtime@127.0.0.1:56561/coreupgrade?sslmode=disable"
        self.command([self.pg / "createdb", "-h", "127.0.0.1", "-p", "56561", "-U", "qa", *database_owner, "coreupgrade"], capture_output=True)
        self.launch("redis", [self.redis, "--port", "56562", "--bind", "127.0.0.1", "--protected-mode", "yes", "--appendonly", "yes", "--appendfsync", "everysec", "--dir", self.output, "--daemonize", "no"])
        self.start_app("baseline", 56563, binary=os.environ["QA_BOOTSTRAP_BINARY"])
        await self.ready("baseline", 56563, "/api/status")
        await self.stop("baseline")
        seed_env = {**self.common_env, "SQL_DSN": DSN, "QA_RESERVATION_MODE": "enforce"}
        subprocess.run([os.environ["QA_SEED_BINARY"], str(self.output / "fixture.private.json")], env=seed_env, check=True,
                       cwd=self.output, timeout=60, capture_output=True)
        for name, statement in (("balances-before.csv", BALANCES), ("tokens-before.jsonl", TOKENS), ("pricing-options-before.jsonl", PRICING)):
            (self.output / name).write_text(self.sql(statement) + "\n")
        before = self.sql(BALANCES), self.sql(TOKENS)
        for iteration in (1, 2):
            proc = self.launch(f"migrator-{iteration}", [self.candidate, "--log-dir", self.output / "migration-logs"],
                               {"CORE_IM21_MIGRATION_MODE": "migrate", "CORE_IM21_ROLLOUT_MODE": "active", "CORE_IM21_RELEASE_ID": self.release})
            if await asyncio.to_thread(proc.wait, timeout=120) != 0:
                raise RuntimeError("managed migration failed")
            if before != (self.sql(BALANCES), self.sql(TOKENS)):
                raise RuntimeError("managed migration changed original fixture balances")
            self.record("migration_preserved_balances", iteration=iteration)
        if self.query_mode != "simple":
            admission_env = {**seed_env, "QA_SEED_ACTION": "admission", "QA_SOURCE_ROOT": str(ROOT), "QA_BINARY": self.candidate}
            with (self.output / "admission-fixture.log").open("w") as output:
                subprocess.run([os.environ["QA_SEED_BINARY"], str(self.output / "admission-runtime.json")],
                               env=admission_env, check=True, cwd=self.output, timeout=65, stdout=output, stderr=subprocess.STDOUT)
            if before != (self.sql(BALANCES), self.sql(TOKENS)):
                raise RuntimeError("query-mode admission fixture changed original balances")
            self.common_env.update(SQL_DSN="postgres://newapi_core_runtime@127.0.0.1:56561/coreupgrade?sslmode=disable",
                                   BILLING_ACCOUNT_ADMISSION_CONFIG_JSON=(self.output / "admission-runtime.json").read_text())
        self.launch("mock", [sys.executable, HERE / "harness.py", "mock", "--output", self.output / "upstream.jsonl", "--stream-seconds", "120"])
        await self.ready("mock", 56564, "/state")
        for name, port in (("worker", 56566), ("admin", 56565), ("gateway", 56563)):
            self.start_app(name, port, role=name)
            await self.ready(name, port)
        async with ClientSession(timeout=ClientTimeout(total=180), trust_env=False) as client:
            for port, method, path, status in ((56563, "POST", "/api/user/login", 404),
                                              (56565, "POST", "/v1/chat/completions", 404),
                                              (56566, "GET", "/api/status", 404),
                                              (56565, "POST", "/api/user/key-diagnostics/runs", 503),
                                              (56565, "POST", "/api/user/playground/chat", 503),
                                              (56565, "GET", "/api/channel/test/1", 503)):
                async with client.request(method, f"http://127.0.0.1:{port}{path}", json={}, allow_redirects=False) as response:
                    body = await response.text()
                    if response.status != status or (status == 503 and "standalone_dispatch_unavailable" not in body):
                        raise RuntimeError("role route boundary did not reject " + path)
                    self.record("route_boundary", port=port, method=method, path=path, status=status)
            async with client.get("http://127.0.0.1:56564/state") as response:
                state = await response.json()
                if state["accepted"] != 0 or state["received"] != 0:
                    raise RuntimeError("role rejection dispatched upstream work")
            second = self.start_app("worker-contender", 56567, role="worker")
            code = await asyncio.to_thread(second.wait, timeout=25)
            contender_log = (self.output / "worker-contender.log").read_text()
            if code == 0 or "core worker owner unavailable; another worker may still own this schema" not in contender_log:
                raise RuntimeError("second worker lacks the expected exclusive-owner refusal")
            await self.ready("worker", 56566)
            if self.sql("SELECT count(*) FROM pg_locks WHERE locktype='advisory' AND classid=832653146 AND granted") != "1":
                raise RuntimeError("original worker did not retain its unique database owner")
            self.record("second_worker_refused", exit_code=code)
            self.sql(ROLE_RECOVERY_FAULT_SQL)
            if self.query_mode != "simple":
                self.sql("GRANT SELECT ON qa_role_fault TO newapi_core_runtime; GRANT INSERT ON qa_role_settlement_audit TO newapi_core_runtime")
            fixture = json.loads((self.output / "fixture.private.json").read_text())
            run = uuid.uuid4().hex[:12]
            first = await self.request(client, fixture, run, "hot", 1)
            pending = await self.wait_receipt(first["request_id"], lambda row: row["state"] == "settlement_review_v2" and row["attempts"] > 0)
            self.record("durable_recovery_pending", receipt=pending)
            # Join the original request process before removing the injected
            # SQL failure. Its bounded inline tail cannot impersonate takeover.
            await self.stop("gateway")
            pending = await self.wait_receipt(first["request_id"], lambda row: row["state"] == "settlement_review_v2")
            self.record("original_gateway_joined_with_pending_receipt", receipt=pending)
            await self.crash_worker()
            self.sql("UPDATE qa_role_fault SET active=false")
            self.start_app("worker-replacement", 56566, role="worker")
            await self.ready("worker-replacement", 56566)
            recovered = await self.wait_receipt(first["request_id"], lambda row: row["state"] == "settled" and row["next_retry_at"] == 0 and row["settlement_log_retry_at"] == 0, timeout=60)
            # The SQL audit row commits with the financial transition. An admin
            # accidentally starting a recovery loop cannot impersonate takeover.
            raw_audit = self.sql("SELECT row_to_json(t) FROM (SELECT request_id,backend_pid,application_name,settled_at FROM qa_role_settlement_audit WHERE request_id='" + first["request_id"] + "')t")
            audit = verify_recovery_writer([strict_json(line) for line in raw_audit.splitlines()], first["request_id"], "coreqa-worker-replacement")
            (self.output / "recovery-writer.jsonl").write_text(raw_audit + "\n")
            self.record("replacement_recovered", receipt=recovered, writer=audit)
            self.start_app("gateway-restarted", 56563, role="gateway")
            await self.ready("gateway-restarted", 56563)
            await self.request(client, fixture, run, "control", 0)
            headers = asyncio.Event()
            stream = asyncio.create_task(self.request(client, fixture, run, "hot", 0, stream=True, headers=headers))
            await asyncio.wait_for(headers.wait(), timeout=20)
            async with client.get("http://127.0.0.1:56564/state") as response:
                active = (await response.json())["active"]
                if active != 1:
                    raise RuntimeError("long stream not active before SIGTERM")
            self.record("gateway_drain_started", active_upstream=active)
            draining = asyncio.create_task(self.stop("gateway-restarted"))
            terminal = await stream
            await draining
            if terminal["duration_ms"] < 120000:
                raise RuntimeError("stream did not span the required 120 seconds")
            self.record("gateway_stream_drained", duration_ms=terminal["duration_ms"])
            await self.wait_receipt(terminal["request_id"], lambda row: row["state"] == "settled" and row["next_retry_at"] == 0 and row["settlement_log_retry_at"] == 0)
        await self.stop("admin")
        await self.stop("worker-replacement")
        with (HERE / "export.sql").open() as export:
            self.command([self.pg / "psql", DSN, "-XqAt", "-v", "ON_ERROR_STOP=1"], stdin=export, capture_output=True)
        result = reconcile(self.output)
        (self.output / "reconciliation.json").write_text(json.dumps(result, indent=2))
        if result["mismatch_count"] or result["unresolved_count"] or result["success_checked"] != 3:
            raise RuntimeError("three-role original-ID reconciliation failed")
        if (self.output / "unresolved-owners.jsonl").read_text() or (self.output / "pending-projection.jsonl").read_text():
            raise RuntimeError("three-role campaign left unresolved owners")
        report = {"passed": True, "source_sha": os.environ["QA_BINARY_REVISION"], "baseline_sha": os.environ["QA_BOOTSTRAP_REVISION"],
                  "account_admission_query_mode": self.query_mode,
                  "migration_runs": 2, "roles": ["gateway", "admin", "worker"], "worker_restarts": 1,
                  "stream_seconds": terminal["duration_ms"] / 1000, "reconciliation": result}
        (self.output / "roles-result.json").write_text(json.dumps(report, indent=2))
        print(json.dumps(report, indent=2), flush=True)

    def cleanup(self):
        for name, proc in reversed(self.processes.items()):
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(timeout=15)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait(timeout=5)
                    self.record("cleanup_forced_stop", name=name)
        if self.pg_started:
            self.command([self.pg / "pg_ctl", "-D", self.output / "pgdata", "-m", "fast", "-w", "stop"], capture_output=True)
        for log in self.logs:
            log.close()


if __name__ == "__main__":
    campaign = Campaign()
    try:
        asyncio.run(campaign.run())
    finally:
        campaign.cleanup()
