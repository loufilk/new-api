#!/usr/bin/env python3
"""Owned loopback PG/ClickHouse consumers, real service outage and raw readback.

No delivery, retry, lease, request or financial row is rewritten by this runner.
The actual exporter retries its original claims after their natural lease expiry.
"""
import argparse
import hashlib
import http.client
import json
import os
import pathlib
import secrets
import signal
import socket
import ssl
import subprocess
import time
import urllib.parse
from xml.sax.saxutils import escape

from load_clock import read_load_clock
from preflight import sha256
from reconcile import strict_json

PG = "postgres://{}@127.0.0.1:56561/coreupgrade?sslmode=disable"
ENDPOINT = "https://127.0.0.1:56568"
MAX_BODY = 160 * 1024 * 1024
MAX_ROWS = 200000


def write_json(path, value):
    path = pathlib.Path(path)
    temporary = path.with_suffix(path.suffix + ".tmp")
    temporary.write_text(json.dumps(value, sort_keys=True, allow_nan=False) + "\n")
    temporary.replace(path)


def append_json(path, value):
    with pathlib.Path(path).open("a") as output:
        output.write(json.dumps(value, sort_keys=True, allow_nan=False) + "\n")


def listener_witness(pid):
    """Bind the real listening socket to this exact child, not a watchdog PID."""
    links = set()
    for descriptor in pathlib.Path(f"/proc/{pid}/fd").iterdir():
        try:
            links.add(os.readlink(descriptor))
        except FileNotFoundError:
            pass
    for row in pathlib.Path(f"/proc/{pid}/net/tcp").read_text().splitlines()[1:]:
        fields = row.split()
        if fields[1] == f"0100007F:{56568:04X}" and fields[3] == "0A" and "socket:[" + fields[9] + "]" in links:
            return {"pid": pid, "proc_fd_link": "socket:[" + fields[9] + "]", "proc_tcp_row": row.strip()}
    raise ValueError("owned ClickHouse PID does not hold the exact loopback TLS listener")


def core_witness(evidence, role, pid):
    if role not in ("gateway", "admin", "worker") or pid <= 0:
        raise ValueError("invalid owned role witness")
    values = {}
    for item in pathlib.Path(f"/proc/{pid}/environ").read_bytes().split(b"\0"):
        key, _, value = item.partition(b"=")
        if key in (b"BILLING_SHADOW_PROJECTION_ENABLED", b"NEWAPI_PROCESS_ROLE", b"NEWAPI_PROCESS_PROFILE"):
            values[key.decode()] = value.decode()
        elif key == b"SQL_DSN":
            values["sql_login"] = urllib.parse.urlsplit(value.decode()).username
    record = {"role": role, "pid": pid, "wall": time.time(), "sha256": sha256(f"/proc/{pid}/exe"), "settings": values}
    append_json(evidence / "analytics" / "core-processes.jsonl", record)
    if values != {"BILLING_SHADOW_PROJECTION_ENABLED": "true", "NEWAPI_PROCESS_ROLE": role,
                  "NEWAPI_PROCESS_PROFILE": "core-v1", "sql_login": "newapi_core_runtime"}:
        raise ValueError("actual core process did not enable the analytical outbox with its restricted login")


class Analytics:
    def __init__(self, evidence, source):
        self.evidence, self.source = evidence, source
        self.root = evidence / "analytics"
        self.root.mkdir(mode=0o700)
        for name in ("data", "tmp", "access", "tls"):
            (self.root / name).mkdir(mode=0o700)
        self.env = {key: os.environ[key] for key in ("PATH", "LD_LIBRARY_PATH", "PGPASSFILE", "PGSERVICEFILE", "PGSYSCONFDIR") if key in os.environ}
        self.env.update(HOME=str(evidence / "home"), PGCONNECT_TIMEOUT="3", GOMAXPROCS="2")
        self.processes, self.logs = {}, []
        self.passwords = {name: secrets.token_hex(24) for name in ("default", "qa_projection_writer", "qa_projection_reader")}
        self.preflight = strict_json((evidence / "preflight.json").read_text())
        self.context = {"schema": "coreqa-analytics-v1", "profile": "pg-ch-v1", "endpoint": ENDPOINT,
                        "database": "newapi_analytics", "table": "billing_events", "namespace": "coreupgrade", "sink_id": "coreupgrade",
                        "processes": {}, "pg_identity": {}, "max_threads": 2, "server_memory_bytes": 1073741824}
        self.fault = None

    def psql(self, sql, role="newapi_projection_reader", timeout=55):
        environment = {**self.env, "PGOPTIONS": "-c statement_timeout=45000 -c lock_timeout=1000"}
        return subprocess.check_output(["psql", PG.format(role), "-XqAt", "-v", "ON_ERROR_STOP=1", "-c", sql],
                                       env=environment, text=True, stderr=subprocess.PIPE, timeout=timeout)

    def rows(self, sql, role="newapi_projection_reader"):
        return [strict_json(line) for line in self.psql(sql, role).splitlines() if line.strip()]

    def start(self, key, args, additions=None):
        log = (self.root / (key + ".log")).open("ab")
        self.logs.append(log)
        process = subprocess.Popen(args, cwd=self.root, env={**self.env, **(additions or {})}, stdout=log, stderr=subprocess.STDOUT)
        self.processes[key] = process
        return process

    def stop(self, key, timeout=35):
        process = self.processes.get(key)
        if process is None:
            return None
        if process.poll() is None:
            process.terminate()
            try:
                process.wait(timeout=timeout)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait(timeout=10)
                raise ValueError(key + " did not drain before shutdown")
        return process.returncode

    def tls(self):
        tls = self.root / "tls"
        ext = tls / "leaf.ext"
        ext.write_text("subjectAltName=IP:127.0.0.1\nbasicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\n")
        commands = [
            ["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", "-subj", "/CN=coreqa-isolated-ca", "-keyout", str(tls / "ca.key"), "-out", str(tls / "ca.pem")],
            ["openssl", "req", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=127.0.0.1", "-keyout", str(tls / "leaf.key"), "-out", str(tls / "leaf.csr")],
            ["openssl", "x509", "-req", "-days", "2", "-in", str(tls / "leaf.csr"), "-CA", str(tls / "ca.pem"), "-CAkey", str(tls / "ca.key"), "-CAcreateserial", "-extfile", str(ext), "-out", str(tls / "leaf.pem")],
        ]
        with (self.root / "tls-generation.log").open("wb") as output:
            for command in commands:
                subprocess.run(command, env=self.env, check=True, timeout=30, stdout=output, stderr=output)
        self.pin = hashlib.sha256(ssl.PEM_cert_to_DER_cert((tls / "leaf.pem").read_text())).hexdigest()
        self.ssl_context = ssl.create_default_context(cafile=tls / "ca.pem")
        self.context.update(leaf_sha256=self.pin, ca_sha256=sha256(tls / "ca.pem"))

    def query(self, sql, user="qa_projection_reader", allow_error=False):
        conn = http.client.HTTPSConnection("127.0.0.1", 56568, timeout=30, context=self.ssl_context)
        try:
            conn.connect()
            if hashlib.sha256(conn.sock.getpeercert(binary_form=True)).hexdigest() != self.pin:
                raise ValueError("ClickHouse TLS peer does not match the independently generated leaf pin")
            conn.request("POST", "/?wait_end_of_query=1&output_format_json_quote_64bit_integers=0",
                         body=sql.encode(), headers={"X-ClickHouse-User": user, "X-ClickHouse-Key": self.passwords[user]})
            response = conn.getresponse()
            body = response.read(MAX_BODY + 1)
            if len(body) > MAX_BODY:
                raise ValueError("ClickHouse full readback exceeds the bounded evidence budget")
            if not allow_error and response.status != 200:
                # SQL or credentials are not echoed in runner errors.
                raise ValueError("ClickHouse query failed with HTTP " + str(response.status))
            return response.status, body.decode()
        finally:
            conn.close()

    def ch_rows(self, sql, user="qa_projection_reader"):
        _, body = self.query(sql + " FORMAT JSONEachRow", user)
        rows = [strict_json(line) for line in body.splitlines() if line.strip()]
        if len(rows) > MAX_ROWS:
            raise ValueError("ClickHouse row budget exceeded; no truncated reconciliation is allowed")
        return rows

    def configure_ch(self):
        self.tls()
        p = lambda name: escape(str(self.root / name))
        password_hash = hashlib.sha256(self.passwords["default"].encode()).hexdigest()
        config = f"""<clickhouse>
 <logger><level>warning</level><log>{p('server.log')}</log><errorlog>{p('error.log')}</errorlog><console>false</console></logger>
 <https_port>56568</https_port><listen_host>127.0.0.1</listen_host>
 <path>{p('data')}/</path><tmp_path>{p('tmp')}/</tmp_path><access_control_path>{p('access')}/</access_control_path>
 <openSSL><server><certificateFile>{p('tls/leaf.pem')}</certificateFile><privateKeyFile>{p('tls/leaf.key')}</privateKeyFile><caConfig>{p('tls/ca.pem')}</caConfig><verificationMode>none</verificationMode><cacheSessions>true</cacheSessions></server></openSSL>
 <max_server_memory_usage>1073741824</max_server_memory_usage><max_thread_pool_size>128</max_thread_pool_size>
 <background_schedule_pool_size>4</background_schedule_pool_size><background_pool_size>16</background_pool_size>
 <background_fetches_pool_size>4</background_fetches_pool_size><background_move_pool_size>4</background_move_pool_size>
 <background_message_broker_schedule_pool_size>4</background_message_broker_schedule_pool_size><background_distributed_schedule_pool_size>4</background_distributed_schedule_pool_size>
 <profiles><default><max_memory_usage>268435456</max_memory_usage><max_threads>2</max_threads></default></profiles>
 <users><default><password_sha256_hex>{password_hash}</password_sha256_hex><networks><ip>127.0.0.1</ip></networks><profile>default</profile><quota>default</quota><access_management>1</access_management></default></users>
 <quotas><default><interval><duration>3600</duration><queries>0</queries><errors>0</errors><result_rows>0</result_rows><read_rows>0</read_rows><execution_time>0</execution_time></interval></default></quotas>
</clickhouse>"""
        (self.root / "config.xml").write_text(config)

    def start_ch(self):
        # ClickHouse otherwise forks a watchdog parent when stdout is redirected.
        # Kill and join the listener process itself, with an observed socket inode.
        process = self.start("clickhouse", [os.environ["QA_CLICKHOUSE_BINARY"], "server", "--config-file", str(self.root / "config.xml")], {"CLICKHOUSE_WATCHDOG_ENABLE": "0"})
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline:
            if process.poll() is not None:
                raise ValueError("owned ClickHouse exited during startup")
            try:
                _, version = self.query("SELECT version()", "default")
            except (OSError, http.client.HTTPException):
                time.sleep(.2)
                continue
            if version.strip() != "26.11.12.3":
                raise ValueError("actual ClickHouse version differs from 26.11.12.3")
            watchdog_disabled = b"CLICKHOUSE_WATCHDOG_ENABLE=0" in pathlib.Path(f"/proc/{process.pid}/environ").read_bytes().split(b"\0")
            if not watchdog_disabled:
                raise ValueError("ClickHouse watchdog is not disabled")
            # Socket ownership directly distinguishes the server from a watchdog.
            # /proc/task/.../children is not implemented by some isolated runtimes.
            listener = listener_witness(process.pid)
            return {"pid": process.pid, "sha256": sha256(f"/proc/{process.pid}/exe"), "version": version.strip(), "wall": time.time(), "counter": time.perf_counter(),
                    "watchdog_disabled": watchdog_disabled, "listener": listener}
        raise ValueError("ClickHouse TLS readiness timed out")

    def initialize_ch(self):
        self.configure_ch()
        self.context["processes"]["clickhouse"] = self.start_ch()
        ddl = (self.source / "ops/upgrade/data/clickhouse-projection.sql").read_text()
        # Strip whole-line comments before splitting: comments contain semicolons.
        # The reviewed file has no semicolons inside literals. Only this checked-in
        # fresh analytical DDL is used; no existing production view is replaced.
        ddl = "\n".join(line for line in ddl.splitlines() if not line.lstrip().startswith("--"))
        for statement in ddl.split(";"):
            statement = statement.strip()
            if statement:
                self.query(statement, "default")
        for user in ("qa_projection_writer", "qa_projection_reader"):
            self.query(f"CREATE USER {user} IDENTIFIED WITH sha256_password BY '{self.passwords[user]}' HOST IP '127.0.0.1'", "default")
        self.query("GRANT INSERT ON newapi_analytics.billing_events TO qa_projection_writer", "default")
        for table in ("billing_events", "billing_events_current", "billing_event_conflicts", "billing_daily"):
            self.query(f"GRANT SELECT ON newapi_analytics.{table} TO qa_projection_reader", "default")
        self.query("ALTER USER qa_projection_reader SETTINGS readonly=1", "default")
        checks = {}
        for user in ("qa_projection_writer", "qa_projection_reader"):
            checks[user] = self.ch_rows("SHOW GRANTS FOR " + user, "default")
        checks["writer_select_status"], checks["writer_select_error"] = self.query("SELECT count() FROM newapi_analytics.billing_events", "qa_projection_writer", True)
        checks["reader_insert_status"], checks["reader_insert_error"] = self.query("INSERT INTO newapi_analytics.billing_events SELECT * FROM newapi_analytics.billing_events WHERE 0", "qa_projection_reader", True)
        checks["reader_identity"] = self.ch_rows("SELECT currentUser() AS login,getSetting('readonly') AS readonly")
        checks["row_policies"] = self.ch_rows("SELECT count() AS count FROM system.row_policies", "default")
        if (checks["writer_select_status"] == 200 or checks["reader_insert_status"] == 200
                or "ACCESS_DENIED" not in checks["writer_select_error"]
                or not any(code in checks["reader_insert_error"] for code in ("ACCESS_DENIED", "READONLY"))):
            raise ValueError("analytical writer/reader authority separation failed")
        write_json(self.root / "ch-access.json", checks)

    def initialize(self):
        self.initialize_ch()
        pg_access = self.rows("""SELECT row_to_json(t) FROM (SELECT r.rolname,r.rolcanlogin,r.rolsuper,r.rolcreatedb,r.rolcreaterole,r.rolbypassrls,r.rolreplication,
 EXISTS(SELECT 1 FROM pg_auth_members WHERE member=r.oid OR roleid=r.oid) AS memberships,
 has_database_privilege(r.oid,current_database(),'CREATE,TEMP') AS schema_authority,
 has_schema_privilege(r.oid,'public','CREATE') AS public_create,
 EXISTS(SELECT 1 FROM unnest(ARRAY['users','tokens','billing_finalizations','balance_ledger','balance_ledger_operations']) f(name)
 WHERE has_table_privilege(r.oid,f.name,'INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
 OR has_any_column_privilege(r.oid,f.name,'INSERT,UPDATE,REFERENCES')) AS financial_write,
 EXISTS(SELECT 1 FROM pg_class WHERE relowner=r.oid) AS owns_objects
 FROM pg_roles r WHERE r.rolname IN ('newapi_projection_worker','newapi_projection_exporter','newapi_projection_reader') ORDER BY r.rolname)t""", "qa")
        write_json(self.root / "pg-access.json", pg_access)
        self.context["pg_identity"] = self.rows("SELECT json_build_object('system_identifier',system_identifier::text,'database_oid',(SELECT oid::bigint FROM pg_database WHERE datname=current_database())) FROM pg_control_system()", "qa")[0]
        for key, variable, login, args, additions in (
            ("projector", "QA_PROJECTION_BINARY", "newapi_projection_worker", ["-mode", "worker", "-batch", "128"], {"SQL_DSN": PG.format("newapi_projection_worker") + "&application_name=coreqa-pg-projector"}),
            ("exporter", "QA_EXPORTER_BINARY", "newapi_projection_exporter", ["-mode", "worker", "-batch", "128", "-sink", "coreupgrade", "-ch-transport", "pinned-qualification"], {
                "BILLING_EXPORT_APPROVED": "true", "BILLING_EXPORT_PG_DSN": PG.format("newapi_projection_exporter") + "&application_name=coreqa-ch-exporter",
                "BILLING_EXPORT_CH_ENDPOINT": ENDPOINT, "BILLING_EXPORT_CH_ALLOWED_HOST": "127.0.0.1", "BILLING_EXPORT_CH_DATABASE": "newapi_analytics",
                "BILLING_EXPORT_CH_TABLE": "billing_events", "BILLING_EXPORT_NAMESPACE": "coreupgrade", "BILLING_EXPORT_CH_USER": "qa_projection_writer",
                "BILLING_EXPORT_CH_PASSWORD": self.passwords["qa_projection_writer"], "BILLING_EXPORT_CH_QA_CA_FILE": str(self.root / "tls/ca.pem"), "BILLING_EXPORT_CH_QA_LEAF_SHA256": self.pin}),
        ):
            process = self.start(key, [os.environ[variable], *args], additions)
            digest = sha256(f"/proc/{process.pid}/exe")
            expected = self.preflight["component_binaries"][variable]
            if digest != expected["sha256"]:
                raise ValueError("actual analytical executable differs from the pinned candidate")
            self.context["processes"][key] = {"pid": process.pid, "sha256": digest, "login": login, "revision": expected["revision"]}
        deadline = time.monotonic() + 20
        while time.monotonic() < deadline:
            self.alive()
            sessions = self.rows("SELECT row_to_json(t) FROM (SELECT application_name,usename,pid FROM pg_stat_activity WHERE datname=current_database() AND application_name IN ('coreqa-pg-projector','coreqa-ch-exporter') ORDER BY application_name,pid)t", "qa")
            if {row["application_name"] for row in sessions} == {"coreqa-pg-projector", "coreqa-ch-exporter"}:
                write_json(self.root / "pg-sessions.json", sessions)
                break
            time.sleep(.2)
        else:
            raise ValueError("actual analytical PG sessions were not observed")
        self.context["ddl_sha256"] = sha256(self.source / "ops/upgrade/data/clickhouse-projection.sql")
        write_json(self.root / "context.json", self.context)
        write_json(self.root / "ready.json", {"pid": os.getpid(), "ready": True})

    def alive(self):
        for key, process in self.processes.items():
            if process.poll() is not None:
                raise ValueError(key + " exited unexpectedly: " + str(process.returncode))

    def sample(self):
        sample = {"wall": time.time(), "counter": time.perf_counter(), "processes": {}}
        for key, process in self.processes.items():
            status = {}
            for line in pathlib.Path(f"/proc/{process.pid}/status").read_text().splitlines():
                name, _, value = line.partition(":")
                if name in ("VmRSS", "Threads"):
                    status[name] = value.strip()
            stat = pathlib.Path(f"/proc/{process.pid}/stat").read_text().rsplit(")", 1)[1].split()
            status.update(pid=process.pid, user_ticks=int(stat[11]), system_ticks=int(stat[12]), clock_ticks=os.sysconf("SC_CLK_TCK"))
            sample["processes"][key] = status
        append_json(self.root / "resources.jsonl", sample)

    def outage(self, clock, at, duration):
        before = self.ch_rows("SELECT count() AS rows FROM newapi_analytics.billing_events")[0]["rows"]
        if before <= 0:
            raise ValueError("ClickHouse has no real application events before the planned outage")
        process = self.processes["clickhouse"]
        self.fault = {"schema": "owned-clickhouse-outage-v1", "load_clock": clock, "at_seconds": at, "duration_seconds": duration,
                      "before_rows": before, "old_pid": process.pid, "kill_counter": time.perf_counter(), "kill_wall": time.time()}
        process.kill()
        self.fault["exit"] = process.wait(timeout=15)
        try:
            with socket.create_connection(("127.0.0.1", 56568), timeout=1):
                self.fault["connection_refused"] = False
        except ConnectionRefusedError:
            self.fault["connection_refused"] = True
        write_json(self.root / "fault.json", self.fault)
        if not self.fault["connection_refused"]:
            raise ValueError("the owned listener remained reachable after process death")
        deadline = self.fault["kill_counter"] + duration
        while time.perf_counter() < deadline:
            for key in ("projector", "exporter"):
                if self.processes[key].poll() is not None:
                    raise ValueError(key + " exited while ClickHouse was down")
            time.sleep(min(.2, max(0, deadline - time.perf_counter())))
        self.fault["restart_started_counter"] = time.perf_counter()
        self.fault["restart_started_wall"] = time.time()
        self.fault["restarted"] = self.start_ch()
        self.fault["after_restart_rows"] = self.ch_rows("SELECT count() AS rows FROM newapi_analytics.billing_events")[0]["rows"]
        # Keep the observed restart even when a failed load left no deliveries
        # in flight, so its missing outage cohort cannot hide lifecycle proof.
        write_json(self.root / "fault.json", self.fault)
        # Include failures while the restarted server was still becoming ready.
        # No 120-second claim can have expired in this bounded <=60s window.
        failed = self.rows("SELECT row_to_json(t) FROM (SELECT * FROM billing_projection_deliveries WHERE sink_id='coreupgrade' AND delivered_at=0 AND failure_code='insert_unconfirmed' AND failure_count>0 ORDER BY request_id)t")
        if not failed:
            raise ValueError("the real ClickHouse outage did not produce an observed unconfirmed delivery cohort")
        with (self.root / "fault-deliveries.jsonl").open("w") as output:
            for row in failed:
                output.write(json.dumps(row, sort_keys=True) + "\n")
        self.fault["failed_ids"] = len(failed)
        write_json(self.root / "fault.json", self.fault)

    def run(self):
        self.initialize()
        at, duration = int(os.getenv("QA_CH_OUTAGE_AT_SECONDS", "900")), int(os.getenv("QA_CH_OUTAGE_SECONDS", "10"))
        if not 1 <= at <= 14000 or not 1 <= duration <= 30:
            raise ValueError("invalid bounded ClickHouse outage timing")
        clock = None
        sampled = 0
        while not (self.evidence / "analytics-drain.request").exists():
            self.alive()
            if clock is None and (self.evidence / "load-clock.json").exists():
                clock = read_load_clock(self.evidence / "load-clock.json")
                if at + duration >= clock["plateau_seconds"]:
                    raise ValueError("ClickHouse outage must occur within real scheduled arrivals")
            if clock and self.fault is None and time.perf_counter() >= clock["started_counter"] + at:
                self.outage(clock, at, duration)
            if time.monotonic() - sampled >= 5:
                self.sample()
                sampled = time.monotonic()
            time.sleep(.2)
        if self.fault is None:
            raise ValueError("run ended before its planned real ClickHouse outage")
        deadline = time.monotonic() + 240
        while time.monotonic() < deadline:
            self.alive()
            state = self.rows("SELECT json_build_object('events',count(*),'local_pending',count(*) FILTER(WHERE e.delivered_at=0),'sink_pending',count(*) FILTER(WHERE d.delivered_at IS NULL OR d.delivered_at=0)) FROM billing_projection_events e LEFT JOIN billing_projection_deliveries d ON d.request_id=e.request_id AND d.sink_id='coreupgrade'")[0]
            append_json(self.root / "drain.jsonl", {"wall": time.time(), **state})
            if state["events"] > 0 and state["local_pending"] == state["sink_pending"] == 0:
                break
            time.sleep(1)
        else:
            raise ValueError("analytical delivery did not drain through its original natural leases")
        exits = {key: self.stop(key) for key in ("projector", "exporter")}
        if any(type(code) is not int or code != 0 for code in exits.values()):
            raise ValueError("analytical consumers did not shut down cleanly")
        with (self.source / "ops/qa/core-upgrade/analytics_snapshot.sql").open("rb") as sql, (self.root / "pg-export.log").open("wb") as log:
            subprocess.run(["psql", PG.format("newapi_projection_reader"), "-XqAt", "-v", "ON_ERROR_STOP=1"], cwd=self.root,
                           env=self.env, stdin=sql, stdout=log, stderr=log, check=True, timeout=70)
        for name, table in (("ch-raw.jsonl", "billing_events"), ("ch-current.jsonl", "billing_events_current"), ("ch-conflicts.jsonl", "billing_event_conflicts")):
            rows = self.ch_rows("SELECT * FROM newapi_analytics." + table + " ORDER BY namespace,request_id LIMIT 200001")
            with (self.root / name).open("w") as output:
                for row in rows:
                    output.write(json.dumps(row, sort_keys=True) + "\n")
        metadata = self.ch_rows("SELECT name,engine,uuid,create_table_query FROM system.tables WHERE database='newapi_analytics' ORDER BY name", "default")
        write_json(self.root / "ch-tables.json", metadata)
        # Readback needs the live server. Completion needs its actual final exit,
        # including the restarted server rather than the earlier killed child.
        exits["clickhouse"] = self.stop("clickhouse")
        if type(exits["clickhouse"]) is not int or exits["clickhouse"] != 0:
            raise ValueError("clickhouse did not shut down cleanly")
        pids = {key: self.processes[key].pid for key in exits}
        if any(type(pid) is not int or pid <= 0 for pid in pids.values()):
            raise ValueError("analytical shutdown lacks actual child identities")
        write_json(self.root / "result.json", {"completed": True, "exits": exits, "pids": pids,
                                               "counter": time.perf_counter(), "wall": time.time()})

    def cleanup(self):
        observed, errors = {}, []
        for key in ("projector", "exporter", "clickhouse"):
            process = self.processes.get(key)
            record = {"pid": process.pid if process is not None else None,
                      "returncode": None, "not_started": process is None}
            try:
                record["returncode"] = self.stop(key)
                if process is not None and (type(record["returncode"]) is not int or record["returncode"] != 0):
                    errors.append({"process": key, "error_type": "UnexpectedExit", "returncode": record["returncode"]})
            except (OSError, ValueError, subprocess.TimeoutExpired) as error:
                errors.append({"process": key, "error_type": type(error).__name__, "message": str(error)})
                try:
                    record["returncode"] = process.poll() if process is not None else None
                except OSError as poll_error:
                    errors.append({"process": key, "error_type": type(poll_error).__name__, "message": str(poll_error)})
            observed[key] = record
        for index, log in enumerate(self.logs):
            try:
                log.close()
            except OSError as error:
                errors.append({"log_index": index, "error_type": type(error).__name__, "message": str(error)})
        # Failure evidence is written by run's caller and remains unchanged.
        write_json(self.root / "cleanup.json", {"processes": observed, "errors": errors,
                                                "counter": time.perf_counter(), "wall": time.time()})
        return errors


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("evidence", type=pathlib.Path)
    parser.add_argument("--source", type=pathlib.Path)
    parser.add_argument("--witness-role", choices=("gateway", "admin", "worker"))
    parser.add_argument("--pid", type=int)
    args = parser.parse_args()
    if args.witness_role:
        core_witness(args.evidence, args.witness_role, args.pid)
        return 0
    if os.getenv("QA_RUN_AUTHORIZED") != "yes" or os.getenv("QA_ANALYTICS_PROFILE") != "pg-ch-v1" or not args.source:
        raise ValueError("explicit isolated analytics profile and authorization required")
    runner = Analytics(args.evidence.resolve(), args.source.resolve())
    signal.signal(signal.SIGTERM, lambda *_: (_ for _ in ()).throw(KeyboardInterrupt()))
    status = 0
    try:
        runner.run()
    except (Exception, KeyboardInterrupt) as error:
        write_json(runner.root / "failure.json", {"error_type": type(error).__name__, "message": str(error), "wall": time.time()})
        if (runner.evidence / "load-clock.json").exists():
            (runner.evidence / "STOP_REQUESTED").touch(exist_ok=True)
        status = 3
    finally:
        if runner.cleanup():
            status = 3
    return status


if __name__ == "__main__":
    raise SystemExit(main())
