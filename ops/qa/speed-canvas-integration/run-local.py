#!/usr/bin/env python3
"""Own an isolated PostgreSQL/Redis/NewAPI preview and its migration evidence.

The database hosts/ports are fixed loopback fixtures. Only the upstream model
provider is synthetic; every management, login and billing API is the real app.
"""
import argparse
import base64
import datetime
import hashlib
import hmac
import html
import http.client
import http.cookiejar
from http.cookies import SimpleCookie
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import secrets
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.parse
import urllib.request

QA = Path(__file__).resolve().parent
REPO = QA.parents[2]
TOOLCHAIN = REPO.parent / "runtime"
PRIVATE_ROOT = Path("/workspace/scratch/7d6b6c3a08e2/runtime")
BASELINE_COMMIT = "3d7c62681986a48bf3823f5859778514686090c0"
BASELINE_HASH = "83a2339979f597078d920fc6a260dde8c3dd6058286c7a5939bf97295d0c45b6"
BASELINE = REPO.parent / "review-evidence/integration/final-build-3d7c6268/candidate-full"
OLD_SEED = REPO.parent / "review-evidence/integration/build-0ca4c235/seed"
SCHEMA_SQL = """
SELECT jsonb_build_object(
 'columns',(SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT table_name,column_name,ordinal_position,data_type,udt_name,is_nullable,column_default FROM information_schema.columns WHERE table_schema='public' ORDER BY table_name,ordinal_position) x),
 'indexes',(SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT tablename,indexname,indexdef FROM pg_indexes WHERE schemaname='public' ORDER BY tablename,indexname) x),
 'constraints',(SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT conrelid::regclass::text AS table_name,conname,pg_get_constraintdef(oid) AS definition FROM pg_constraint WHERE connamespace='public'::regnamespace ORDER BY conrelid::regclass::text,conname) x)
);
"""
PRESERVED_SQL = """
SELECT jsonb_build_object(
 'users',(SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT id,username,status,role,auth_version,quota,quota_paid,quota_bonus,quota_reward,used_quota,request_count FROM users WHERE id IN (5301,5302) ORDER BY id) x),
 'tokens',(SELECT jsonb_agg(to_jsonb(x)) FROM (SELECT id,user_id,md5(key) AS key_digest,status,remain_quota,used_quota,unlimited_quota,expired_time FROM tokens WHERE id IN (5401,5402) ORDER BY id) x),
 'options',(SELECT jsonb_object_agg(key,md5(value)) FROM options WHERE key IN ('quota_setting.trust_quota_usd','PasswordRegisterEnabled','quota_setting.output_reserve_mode','ModelRatio','CompletionRatio','GroupRatio','GroupGroupRatio','ModelPrice','billing_setting.billing_mode'))
);
"""


def write_json(path, value, private=False):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n")
    if private:
        path.chmod(0o600)


def digest(path):
    value = hashlib.sha256()
    with Path(path).open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            value.update(block)
    return value.hexdigest()


class LocalPreview:
    def __init__(self, args):
        self.args = args
        PRIVATE_ROOT.mkdir(parents=True, exist_ok=True, mode=0o700)
        self.previous_summary = None
        if args.resume_latest:
            previous = json.loads((PRIVATE_ROOT / "local-latest.json").read_text())
            self.state = Path(previous["state_dir"]).resolve()
            if self.state.parent != PRIVATE_ROOT or (self.state / "owner").read_text().strip() != "speed-canvas-local-preview-v1":
                raise RuntimeError("The requested runtime is not an owned local fixture")
            self.previous_summary = json.loads(Path(previous["evidence"]).joinpath("summary.json").read_text())
        else:
            self.state = Path(tempfile.mkdtemp(prefix="local-", dir=PRIVATE_ROOT))
        self.run_id = datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%dT%H%M%SZ") + "-" + self.state.name[6:]
        self.evidence = QA / "results/local" / self.run_id
        self.evidence.mkdir(parents=True)
        self.go = TOOLCHAIN / "go/bin/go"
        self.pg = TOOLCHAIN / "postgresql-18.6/bin"
        self.redis = TOOLCHAIN / "sources/redis-8.8.0/src"
        self.dependencies = self.state / "dependencies"
        self.binaries = self.state / "bin"
        self.binaries.mkdir(exist_ok=args.resume_latest)
        self.logs = self.state / ("logs-resume-" + self.run_id if args.resume_latest else "logs")
        self.logs.mkdir()
        (self.state / "tmp").mkdir(exist_ok=args.resume_latest)
        self.fixture = self.state / "fixture.private.json"
        self.children = {}
        self.qa_job = None
        self.fixture_started = False
        self.httpd = None
        self.stopping = threading.Event()
        self.qa_login_lock = threading.Lock()
        self.qa_session_lock = threading.Lock()
        self.qa_mfa_counter = None
        self.port = args.port or int(os.environ.get("PORT", "3000"))
        self.host = args.host
        if self.host not in ("127.0.0.1", "localhost", "0.0.0.0") or not 1024 <= self.port <= 65535:
            raise ValueError("QA preview requires a local bind address and an unprivileged TCP port")
        self.public_url = os.environ.get("QA_PUBLIC_URL", f"http://localhost:{self.port}").rstrip("/")
        self.canvas_url = os.environ.get("QA_CANVAS_PUBLIC_URL", "http://localhost:4301").rstrip("/")
        base_public_url, base_canvas_url = self.public_url, self.canvas_url
        self.browser_origin = os.environ.get("QA_BROWSER_PUBLIC_URL", "").rstrip("/")
        for value in filter(None, (self.public_url, self.canvas_url, self.browser_origin)):
            parsed = urllib.parse.urlsplit(value)
            if parsed.path or parsed.query or parsed.fragment or parsed.username or parsed.password or not parsed.hostname:
                raise ValueError("QA public URLs must be origins without credentials, paths or query")
            if parsed.scheme != "https" and not (parsed.scheme == "http" and parsed.hostname in ("localhost", "127.0.0.1")):
                raise ValueError("QA public URLs must use HTTPS or HTTP loopback")
        if args.canvas_same_origin_preview:
            if not args.with_canvas or not self.browser_origin:
                raise ValueError("Same-origin Canvas QA requires --with-canvas and the exact Sites URL in QA_BROWSER_PUBLIC_URL")
            if args.canvas_flow:
                raise ValueError("The original dual-port Canvas protocol driver requires the default preview mode")
            self.public_url = self.browser_origin
            self.canvas_url = self.browser_origin
        self.environment = {key: os.environ[key] for key in
                            ("PATH", "LD_LIBRARY_PATH", "HOME", "XDG_CACHE_HOME", "GOCACHE", "GOMODCACHE")
                            if key in os.environ}
        self.environment.update({
            "PATH": str(self.go.parent) + os.pathsep + self.environment.get("PATH", "/usr/bin:/bin"),
            "LANG": "C.UTF-8", "TZ": "UTC", "GOMAXPROCS": "2", "GOGC": "30", "GOMEMLIMIT": "768MiB",
            "GOCACHE": str(PRIVATE_ROOT / "go-build-cache"), "GOTMPDIR": str(self.state / "tmp"), "TMPDIR": str(self.state / "tmp"),
            "PGCONNECT_TIMEOUT": "3", "PGPASSFILE": "/dev/null", "PGSERVICEFILE": "/dev/null",
        })
        self.private = json.loads((self.state / "private.json").read_text()) if args.resume_latest else {
            "SESSION_SECRET": secrets.token_hex(32), "CANVAS_LINK_SECRET": secrets.token_hex(32),
            "STUDIO_KEY_ENCRYPTION_KEY": base64.b64encode(secrets.token_bytes(32)).decode(),
            "QA_SEED_PASSWORD": secrets.token_urlsafe(32), "QA_POOL_ADMIN_KEY": secrets.token_hex(32),
            "QA_PUBLIC_URL": base_public_url, "QA_CANVAS_PUBLIC_URL": base_canvas_url,
        }
        write_json(self.state / "private.json", self.private, private=True)
        (self.state / "owner").write_text("speed-canvas-local-preview-v1\n")
        self.result = {"run_id": self.run_id, "source_commit": self.git("rev-parse", "HEAD"),
                       "source_tree": self.git("rev-parse", "HEAD^{tree}"),
                       "source_changes": self.git("status", "--short"), "checks": {}, "state": "preparing"}
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        self.update_status()

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=REPO, text=True).strip()

    def update_status(self):
        write_json(self.evidence / "summary.json", self.result)
        write_json(PRIVATE_ROOT / "local-latest.json", {
            "state_dir": str(self.state), "fixture": str(self.fixture),
            "private_config": str(self.state / "private.json"), "evidence": str(self.evidence),
            "local_url": f"http://localhost:{self.port}", "public_url": self.public_url,
            "canvas_public_url": self.canvas_url, "canvas_same_origin_preview": self.args.canvas_same_origin_preview,
            "backend_url": "http://127.0.0.1:4300", "state": self.result["state"],
        }, private=True)

    def run(self, name, command, *, env=None, cwd=None, timeout=240, evidence=False, input_text=None):
        log = (self.evidence if evidence else self.logs) / (name + ".log")
        with log.open("wb") as output:
            proc = subprocess.Popen([str(part) for part in command], cwd=cwd or self.state,
                                    env=env or self.environment, stdout=output, stderr=subprocess.STDOUT,
                                    stdin=subprocess.PIPE if input_text is not None else subprocess.DEVNULL,
                                    start_new_session=True)
            try:
                proc.communicate(input=None if input_text is None else input_text.encode(), timeout=timeout)
            except subprocess.TimeoutExpired:
                os.killpg(proc.pid, signal.SIGKILL)
                proc.wait()
                raise RuntimeError(f"{name} timed out; private log retained") from None
        if proc.returncode != 0:
            raise RuntimeError(f"{name} exited {proc.returncode}; log retained at {log}")

    def build(self):
        if self.previous_summary and not self.args.refresh_build:
            previous_build = self.previous_summary["build"]
            for name in ("new-api", "seed"):
                if digest(self.binaries / name) != previous_build["binaries"][name]["sha256"]:
                    raise RuntimeError("The prepared local executable changed: " + name)
            self.result["build"] = previous_build
            self.result["prepared_source_commit"] = self.previous_summary.get("prepared_source_commit", self.previous_summary["source_commit"])
            self.result["resumed_state"] = str(self.state)
            self.update_status()
            return
        version = (REPO / "VERSION").read_text().strip()
        if not (REPO / "web/dist/index.html").is_file():
            raise RuntimeError("Build the production web/dist before starting the local preview")
        for name, tags, package in (("new-api", None, "."), ("seed", "speed_canvas_qa", "./ops/qa/speed-canvas-integration/fixtures")):
            command = [self.go, "build", "-p", "1", "-buildvcs=true", "-ldflags",
                       "-X github.com/QuantumNous/new-api/common.Version=" + version]
            if tags:
                command += ["-tags", tags]
            command += ["-o", self.binaries / name, package]
            self.run("build-" + name, command, cwd=REPO, timeout=600, evidence=True)
        if digest(BASELINE) != BASELINE_HASH:
            raise RuntimeError("The pinned im.22 baseline binary hash does not match")
        self.result["build"] = {
            "version": version, "go_version": subprocess.check_output([str(self.go), "version"], text=True).strip(),
            "full_frontend_embedded": True, "web_index_sha256": digest(REPO / "web/dist/index.html"),
            "binaries": {name: {"sha256": digest(self.binaries / name), "bytes": (self.binaries / name).stat().st_size}
                         for name in ("new-api", "seed")},
            "baseline": {"commit": BASELINE_COMMIT, "sha256": BASELINE_HASH},
        }
        self.result["prepared_source_commit"] = self.result["source_commit"]
        for name in ("new-api", "seed"):
            info = subprocess.check_output([str(self.go), "version", "-m", str(self.binaries / name)], text=True)
            (self.evidence / (name + "-build-info.txt")).write_text(info)
        self.update_status()
        print("Built the full im.23 application and guarded local seeder", flush=True)

    def dsn(self, database):
        if database not in ("postgres", "coreupgrade", "speed_canvas_ui", "speed_canvas_studio", "speed_canvas_setup"):
            raise ValueError("Unowned database name")
        return f"postgres://qa@127.0.0.1:56561/{database}?sslmode=disable"

    def sql(self, database, query, *, parse=False):
        output = subprocess.run([str(self.pg / "psql"), self.dsn(database), "-XqAt", "-v", "ON_ERROR_STOP=1"],
                                input=query, text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                cwd=self.state, env=self.environment, timeout=60)
        if output.returncode != 0:
            (self.logs / "sql-error.private.log").write_text(output.stderr)
            raise RuntimeError("A local fixture SQL operation failed; private error retained")
        return json.loads(output.stdout) if parse else output.stdout.strip()

    def app_env(self, database, mode="serve", port=4300):
        secure = self.public_url.startswith("https://")
        result = self.environment | {
            "SQL_DSN": self.dsn(database), "LOG_SQL_DSN": self.dsn(database),
            "SESSION_SECRET": self.private["SESSION_SECRET"], "CRYPTO_SECRET": self.private["SESSION_SECRET"],
            "SESSION_COOKIE_SECURE": "true" if secure else "false",
            "SESSION_COOKIE_TRUSTED_URL": self.public_url if secure else "",
            "REDIS_CONN_STRING": "redis://127.0.0.1:56562/0", "NODE_TYPE": "master",
            "NODE_NAME": "canvas-isolated-qa", "HTTP_BIND_ADDRESS": "127.0.0.1", "PORT": str(port),
            "SQL_MAX_OPEN_CONNS": "32", "SQL_MAX_IDLE_CONNS": "8", "LOG_SQL_MAX_OPEN_CONNS": "8",
            "LOG_SQL_MAX_IDLE_CONNS": "4", "GIN_MODE": "release", "GLOBAL_API_RATE_LIMIT": "20000",
            "GLOBAL_API_RATE_LIMIT_DURATION": "60", "TRUSTED_PROXIES": "none", "MEMORY_CACHE_ENABLED": "true",
            "GLOBAL_WEB_RATE_LIMIT": "20000", "GLOBAL_WEB_RATE_LIMIT_DURATION": "60",
            "CRITICAL_RATE_LIMIT": "5000", "CRITICAL_RATE_LIMIT_DURATION": "60",
            "SEARCH_RATE_LIMIT": "5000", "SEARCH_RATE_LIMIT_DURATION": "60",
            "SHUTDOWN_TIMEOUT_SECONDS": "20", "BILLING_MODE": "speed_first",
            "SPEED_BILLING_OUTPUT_ESTIMATE_TOKENS": "131072", "CORE_IM21_MIGRATION_MODE": mode,
            "CANVAS_LINK_ENABLED": "true", "CANVAS_LINK_SITE_URL": self.canvas_url,
            "CANVAS_LINK_REDIRECT_URIS": self.canvas_url + "/api/auth/callback",
            "CANVAS_LINK_SECRET": self.private["CANVAS_LINK_SECRET"], "SPEED_CANVAS_QA_OWNED": "1",
        }
        return result

    def start_fixture(self):
        if self.args.resume_latest:
            if (self.dependencies / "fixture-owner").read_text().strip() != "soleapi-speed-first-loopback-v1":
                raise RuntimeError("Dependency fixture ownership marker changed")
            for port in (56561, 56562, 56564, 4300, self.port):
                with socket.socket() as probe:
                    probe.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
                    probe.bind(("127.0.0.1", port))
            self.run("postgres-resume", [self.pg / "pg_ctl", "-D", self.dependencies / "pgdata", "-l", self.dependencies / "pg.log",
                                         "-o", "-p 56561 -h 127.0.0.1 -c unix_socket_directories= -c max_connections=100 -c shared_buffers=128MB -c log_lock_waits=on -c fsync=on -c synchronous_commit=on -c full_page_writes=on", "-w", "-t", "30", "start"])
            self.fixture_started = True
            self.run("redis-resume", [self.redis / "redis-server", "--port", "56562", "--bind", "127.0.0.1", "--protected-mode", "yes",
                                      "--appendonly", "yes", "--appendfsync", "everysec", "--dir", self.dependencies / "redis",
                                      "--daemonize", "yes", "--pidfile", self.dependencies / "redis.pid", "--logfile", self.dependencies / "redis.log"])
            self.result["dependencies"] = self.previous_summary["dependencies"]
            return
        self.run("fixture-start", [REPO / "ops/qa/soleapi-speed-first/fixture.sh", "start", "--data-dir",
                                  self.dependencies, "--pg-bin", self.pg, "--redis-bin", self.redis])
        self.fixture_started = True
        for database in ("speed_canvas_ui", "speed_canvas_studio", "speed_canvas_setup"):
            self.run("create-" + database, [self.pg / "createdb", "-h", "127.0.0.1", "-p", "56561", "-U", "qa", database])
        versions = (self.dependencies / "versions.txt").read_text().splitlines()
        if versions[0] != "18.6" or not versions[-1].startswith("Redis server v=8.8.0 "):
            raise RuntimeError("The preview requires PostgreSQL 18.6 and Redis 8.8.0")
        self.result["dependencies"] = {"postgresql": versions[0], "fsync": versions[1],
                                       "synchronous_commit": versions[2], "full_page_writes": versions[3], "redis": versions[-1]}

    def migrate(self, database, name, binary=None):
        self.run(name, [binary or self.binaries / "new-api", "--log-dir", self.logs / (name + "-app")],
                 env=self.app_env(database, "migrate"))

    def schema(self, database):
        return self.sql(database, SCHEMA_SQL, parse=True)

    def prepare(self):
        self.start_fixture()
        if self.args.resume_latest:
            for name in ("im22_upgrade", "fresh_migration", "fixture"):
                self.result["checks"][name] = self.previous_summary["checks"][name]
            prior_flow = self.previous_summary["checks"].get("canvas_flow_driver") or self.previous_summary["checks"].get("prior_canvas_flow_driver")
            if prior_flow:
                self.result["checks"]["prior_canvas_flow_driver"] = prior_flow
            if not self.fixture.is_file():
                raise RuntimeError("The prepared private fixture is missing")
            self.result["checks"]["resumed_fixture"] = {"passed": True, "repeated_migration": False, "reseeded": False}
            self.sql("speed_canvas_ui", "UPDATE agent_simple_payment_orders SET payment_url='/__qa/provider/pay' WHERE public_id='QA-PUBLIC-PAYMENT' AND agent_user_id=88103 AND payment_url='http://127.0.0.1:56564/pay';")
            self.update_status()
            return
        # The pinned im.22 executable creates the representative prior schema.
        self.migrate("coreupgrade", "baseline-im22-migration", BASELINE)
        baseline_schema = self.schema("coreupgrade")
        canvas_before = self.sql("coreupgrade", "SELECT count(*) FROM information_schema.tables WHERE table_schema='public' AND table_name IN ('canvas_link_codes','canvas_link_bindings');")
        if canvas_before != "0":
            raise RuntimeError("The im.22 baseline unexpectedly already contains Canvas tables")
        self.run("baseline-synthetic-seed", [OLD_SEED, self.state / "upgrade-fixture.private.json"],
                 env=self.environment | {"SQL_DSN": self.dsn("coreupgrade"), "QA_RESERVATION_MODE": "off"})
        self.sql("coreupgrade", """
UPDATE users SET quota=999987655,quota_paid=999987655,used_quota=12345,request_count=7 WHERE id=5301;
UPDATE tokens SET remain_quota=999987655,used_quota=12345 WHERE id=5401;
UPDATE users SET quota=499999000,quota_paid=499999000,used_quota=1000,request_count=2 WHERE id=5302;
UPDATE tokens SET remain_quota=499999000,used_quota=1000 WHERE id=5402;
""")
        preserved_before = self.sql("coreupgrade", PRESERVED_SQL, parse=True)
        upgrade_schemas = []
        preservation = []
        for iteration in (1, 2):
            self.migrate("coreupgrade", f"upgrade-im23-{iteration}")
            upgrade_schemas.append(self.schema("coreupgrade"))
            current = self.sql("coreupgrade", PRESERVED_SQL, parse=True)
            preservation.append(current == preserved_before)
        if not all(preservation) or upgrade_schemas[0] != upgrade_schemas[1]:
            raise RuntimeError("Upgrade changed preserved data or the second migration changed schema")
        old_tables = {c["table_name"] for c in baseline_schema["columns"]}
        new_tables = {c["table_name"] for c in upgrade_schemas[0]["columns"]}
        self.result["checks"]["im22_upgrade"] = {
            "passed": True, "baseline_commit": BASELINE_COMMIT, "balances_keys_prices_preserved": preservation,
            "repeat_schema_identical": True, "new_tables": sorted(new_tables - old_tables),
            "schema_sha256": hashlib.sha256(json.dumps(upgrade_schemas[0], sort_keys=True).encode()).hexdigest(),
        }
        write_json(self.evidence / "upgrade-preserved-before.json", preserved_before)
        write_json(self.evidence / "upgrade-preserved-after.json", self.sql("coreupgrade", PRESERVED_SQL, parse=True))
        fresh_schemas = []
        for iteration in (1, 2):
            self.migrate("speed_canvas_ui", f"fresh-im23-{iteration}")
            fresh_schemas.append(self.schema("speed_canvas_ui"))
        canvas_after = self.sql("speed_canvas_ui", "SELECT count(*) FROM information_schema.tables WHERE table_schema='public' AND table_name IN ('canvas_link_codes','canvas_link_bindings');")
        if fresh_schemas[0] != fresh_schemas[1] or canvas_after != "2":
            raise RuntimeError("Fresh schema repeat or Canvas tables failed")
        self.result["checks"]["fresh_migration"] = {
            "passed": True, "repeat_schema_identical": True, "canvas_table_count": 2,
            "schema_sha256": hashlib.sha256(json.dumps(fresh_schemas[0], sort_keys=True).encode()).hexdigest(),
        }
        seed_env = self.app_env("speed_canvas_ui") | self.private
        seed_env["QA_SETUP_URL"] = os.environ.get("QA_SETUP_URL", "")
        self.run("ui-synthetic-seed", [self.binaries / "seed", self.fixture], env=seed_env)
        fixture = json.loads(self.fixture.read_text())
        self.result["checks"]["fixture"] = {"passed": len(fixture["users"]) == 6, "users": len(fixture["users"]),
                                            "roles": list(fixture["users"]), "records": len(fixture["records"])}
        self.update_status()
        print("Fresh migration, im.22 upgrade, repeat migration and six-user fixture prepared", flush=True)

    def start_child(self, name, command, env, cwd=None):
        output = (self.logs / (name + ".log")).open("wb")
        process = subprocess.Popen([str(part) for part in command], cwd=cwd or self.state, env=env,
                                   stdin=subprocess.DEVNULL, stdout=output, stderr=subprocess.STDOUT, start_new_session=True)
        self.children[name] = (process, output)

    def wait_ready(self, name, url, success_key=None):
        started = time.monotonic()
        while time.monotonic() - started < 45:
            if self.children[name][0].poll() is not None:
                raise RuntimeError(name + " exited before readiness; private log retained")
            try:
                with self.opener.open(url, timeout=1) as response:
                    body = json.load(response)
                    if response.status == 200 and (success_key is None or body.get(success_key) is True):
                        return {"status": 200, "ready_seconds": round(time.monotonic() - started, 3)}
            except (urllib.error.URLError, TimeoutError, ValueError):
                time.sleep(.1)
        raise RuntimeError(name + " readiness timed out")

    def start(self):
        self.start_child("provider", [sys.executable, QA / "fixtures/mock-upstream.py"],
                         self.environment | self.private | {"SPEED_CANVAS_QA_OWNED": "1"})
        self.result["checks"]["provider_ready"] = self.wait_ready("provider", "http://127.0.0.1:56564/health", "success")
        self.start_child("new-api", [self.binaries / "new-api", "--log-dir", self.logs / "new-api-app"], self.app_env("speed_canvas_ui"))
        self.result["checks"]["api_ready"] = self.wait_ready("new-api", "http://127.0.0.1:4300/api/readyz", "success")
        if self.args.canvas_same_origin_preview or (self.state / "canvas-public-profile.private.json").is_file():
            self.configure_canvas_public_profile()
        self.httpd = ThreadingHTTPServer((self.host, self.port), preview_handler(self))
        self.httpd.daemon_threads = True
        threading.Thread(target=self.httpd.serve_forever, name="qa-http", daemon=True).start()
        if self.args.with_canvas:
            self.start_canvas()
        if self.args.with_setup:
            self.start_setup()
        self.result["state"] = "ready"
        self.result["preview"] = {"local_url": f"http://localhost:{self.port}", "public_url": self.public_url,
                                  "backend_url": "http://127.0.0.1:4300", "qa_index": "/__qa/index",
                                  "canvas_public_url": self.canvas_url,
                                  "canvas_same_origin_preview": self.args.canvas_same_origin_preview,
                                  "browser_validation_mode": "same-origin integration" if self.args.canvas_same_origin_preview else "dual-port services",
                                  "management_apis": "real isolated NewAPI"}
        self.update_status()
        print(json.dumps({"state": "ready", "url": f"http://localhost:{self.port}", "index": "/__qa/index",
                          "fixture_path": str(self.fixture), "private_config_path": str(self.state / "private.json"),
                          "evidence": str(self.evidence)}, ensure_ascii=False), flush=True)

    def configure_canvas_public_profile(self):
        fixture = json.loads(self.fixture.read_text())
        root = fixture["users"]["root"]
        if fixture.get("synthetic_only") is not True or root["id"] != 88101 or root["username"] != "canvasqa_root":
            raise RuntimeError("Canvas QA configuration requires the owned synthetic administrator")
        headers = {"Content-Type": "application/json", "Origin": self.public_url}
        request = urllib.request.Request("http://127.0.0.1:4300/api/user/login",
                                         data=json.dumps({"username": root["username"], "password": root["password"]}).encode(), headers=headers)
        with self.opener.open(request, timeout=10) as response:
            login = json.load(response)
        bundle = login.get("data", {})
        if not login.get("success") or bundle.get("user", {}).get("id") != 88101 or not bundle.get("access_token"):
            raise RuntimeError("Real administrator login for the Canvas QA configuration failed")
        headers |= {"Authorization": "Bearer " + bundle["access_token"], "New-Api-User": "88101"}
        endpoint = "http://127.0.0.1:4300/api/option/canvas-link"
        with self.opener.open(urllib.request.Request(endpoint, headers=headers), timeout=10) as response:
            current = json.load(response)
        if not current.get("success"):
            raise RuntimeError("Real Canvas administration API did not return its configuration")
        current = current["data"]
        profile_path = self.state / "canvas-public-profile.private.json"
        if profile_path.is_file():
            profile = json.loads(profile_path.read_text())
        else:
            original = {key: current[key] for key in ("site_url", "redirect_uris")}
            if current.get("configuration_source") == "environment":
                original = {"site_url": self.private["QA_CANVAS_PUBLIC_URL"],
                            "redirect_uris": [self.private["QA_CANVAS_PUBLIC_URL"] + "/api/auth/callback"]}
            profile = {"owner": "speed-canvas-local-preview-v1", "original": original}
            write_json(profile_path, profile, private=True)
        if profile.get("owner") != "speed-canvas-local-preview-v1":
            raise RuntimeError("Canvas QA public profile ownership marker changed")
        target = profile["original"]
        mode = "dual-port"
        if self.args.canvas_same_origin_preview:
            old_callback = self.private["QA_CANVAS_PUBLIC_URL"] + "/api/auth/callback"
            redirects = sorted(set(profile["original"]["redirect_uris"] + [old_callback, self.canvas_url + "/api/auth/callback"]))
            target = {"site_url": self.canvas_url, "redirect_uris": redirects}
            mode = "same-origin"
        changed = any(current.get(key) != value for key, value in target.items())
        if changed:
            payload = {**target, "edit_revision": current["edit_revision"]}
            request = urllib.request.Request(endpoint + "/edit", method="PUT", data=json.dumps(payload).encode(), headers=headers)
            with self.opener.open(request, timeout=10) as response:
                saved = json.load(response)
            if not saved.get("success"):
                raise RuntimeError("Real Canvas administration API did not save the QA public profile")
            with self.opener.open(urllib.request.Request(endpoint, headers=headers), timeout=10) as response:
                readback = json.load(response)
            if not readback.get("success"):
                raise RuntimeError("Real Canvas administration API configuration readback failed")
            current = readback["data"]
        if current.get("site_url") != target["site_url"] or set(current.get("redirect_uris", [])) != set(target["redirect_uris"]):
            raise RuntimeError("Canvas QA public profile readback did not match")
        profile["active_mode"] = mode
        write_json(profile_path, profile, private=True)
        self.result["checks"]["canvas_public_configuration"] = {
            "passed": True, "mode": mode, "changed_through_real_admin_api": changed,
            "administrator_user_id": 88101, "site_url": current["site_url"], "redirect_uris": current["redirect_uris"],
            "configuration_source": current["configuration_source"], "secret_slots": current["secret_slots"],
            "secret_rotation_requested": False,
        }

    def start_canvas(self):
        source = Path(os.environ.get("QA_CANVAS_SOURCE", "/workspace/scratch/7d6b6c3a08e2/canvas-studio"))
        server = source / "apps/studio-server"
        if not (server / "dist/main.js").is_file() or not (source / "apps/studio/dist/index.html").is_file():
            raise RuntimeError("Build Canvas server and frontend before --with-canvas")
        stage = self.state / "canvas"
        stage.mkdir(exist_ok=True)
        for name, target in (("dist", server / "dist"), ("drizzle", server / "drizzle"),
                             ("public", source / "apps/studio/dist"), ("node_modules", server / "node_modules")):
            link = stage / name
            if not link.is_symlink():
                link.symlink_to(target, target_is_directory=True)
            elif link.resolve() != target.resolve():
                raise RuntimeError("Canvas stage symlink target changed: " + name)
        (stage / "package.json").write_text('{"type":"module","private":true}\n')
        env = self.environment | {
            "NODE_ENV": "production", "PORT": "4301", "NEWAPI_PUBLIC_URL": self.public_url,
            "NEWAPI_INTERNAL_URL": "http://127.0.0.1:4300", "STUDIO_PUBLIC_URL": self.canvas_url,
            "STUDIO_DATABASE_URL": self.dsn("speed_canvas_studio"),
            "CANVAS_LINK_SECRET": self.private["CANVAS_LINK_SECRET"],
            "STUDIO_KEY_ENCRYPTION_KEY": self.private["STUDIO_KEY_ENCRYPTION_KEY"], "STUDIO_ADMIN_USER_IDS": "88101",
        }
        node = shutil.which("node")
        if not node:
            raise RuntimeError("Node runtime is unavailable")
        self.run("canvas-migration", [node, stage / "dist/migrate.js"], env=env, cwd=stage)
        self.start_child("canvas", [node, stage / "dist/main.js"], env, cwd=stage)
        self.result["checks"]["canvas_ready"] = self.wait_ready("canvas", "http://127.0.0.1:4301/healthz", "success")

    def start_setup(self):
        self.migrate("speed_canvas_setup", "setup-instance-migration")
        env = self.app_env("speed_canvas_setup", port=4302) | {
            "REDIS_CONN_STRING": "redis://127.0.0.1:56562/2", "NODE_NAME": "canvas-isolated-qa-setup",
            "CANVAS_LINK_ENABLED": "false",
        }
        self.start_child("setup", [self.binaries / "new-api", "--log-dir", self.logs / "setup-app"], env)
        self.result["checks"]["setup_ready"] = self.wait_ready("setup", "http://127.0.0.1:4302/api/readyz", "success")
        with self.opener.open("http://127.0.0.1:4302/api/setup", timeout=5) as response:
            status = json.load(response)
        setup = status.get("data", {})
        self.result["checks"]["setup_ready"].update({"initialized": bool(setup.get("status")),
                                                    "root_init": bool(setup.get("root_init")),
                                                    "database_type": setup.get("database_type")})

    def smoke(self):
        base = f"http://localhost:{self.port}"
        form_headers = {"Content-Type": "application/x-www-form-urlencoded", "Origin": self.public_url,
                        "Host": urllib.parse.urlsplit(self.public_url).netloc}
        json_headers = {"Content-Type": "application/json", "Origin": self.public_url,
                        "Host": urllib.parse.urlsplit(self.public_url).netloc}
        records = {}
        for path in ("/api/readyz", "/api/status", "/sign-in", "/__qa/index", "/__qa/session", "/__qa/provider/fixture.png"):
            with self.opener.open(base + path, timeout=5) as response:
                body = response.read()
                records[path] = {"status": response.status, "bytes": len(body)}
                if response.status != 200:
                    raise RuntimeError("Local preview smoke failed for " + path)
        fixture = json.loads(self.fixture.read_text())
        root = fixture["users"]["root"]
        for origin, role, expected in (("https://outside.example.test", "root", 403), (self.public_url, "unowned-user", 400)):
            request = urllib.request.Request(base + "/__qa/session", data=urllib.parse.urlencode({"role": role}).encode(),
                                             headers=form_headers | {"Origin": origin})
            try:
                self.opener.open(request, timeout=10)
                raise RuntimeError("The isolated QA session guard unexpectedly accepted a rejected request")
            except urllib.error.HTTPError as error:
                if error.code != expected:
                    raise RuntimeError("The isolated QA session guard returned an unexpected status") from None
        jar = http.cookiejar.CookieJar()
        session_opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(jar))
        request = urllib.request.Request(base + "/__qa/session", data=b"role=root",
                                         headers=form_headers)
        with session_opener.open(request, timeout=10) as response:
            page = response.read()
            if response.status != 200 or root["password"].encode() in page:
                raise RuntimeError("The isolated QA bootstrap returned an invalid page")
        request = urllib.request.Request(base + "/api/user/auth/refresh", data=b"{}",
                                         headers=json_headers)
        with session_opener.open(request, timeout=10) as response:
            login = json.load(response)
        if not login.get("success") or not login.get("data", {}).get("access_token") or login["data"].get("user", {}).get("id") != root["id"]:
            (self.logs / "smoke-login.private.json").write_text(json.dumps(login))
            raise RuntimeError("Real root login and refresh failed; private response retained")
        token = login["data"]["access_token"]
        for path in ("/api/user/self", "/api/option/canvas-link"):
            request = urllib.request.Request(base + path, headers={"Authorization": "Bearer " + token, "New-Api-User": str(root["id"])})
            with self.opener.open(request, timeout=10) as response:
                data = json.load(response)
                records[path] = {"status": response.status, "success": data.get("success")}
                if not data.get("success"):
                    raise RuntimeError("Real authenticated smoke failed for " + path)
        self.result["checks"]["http_smoke"] = {"passed": True, "requests": records, "real_root_login": True,
                                                 "qa_cookie_bootstrap_and_real_refresh": True,
                                                 "bootstrap_cross_origin_and_unknown_role_rejected": True,
                                                 "password_ui_submission_exercised": False}
        roles = {"root": {"user_id": root["id"], "refresh_success": True}}
        for role in ("member", "agent", "mfa"):
            role_jar = http.cookiejar.CookieJar()
            role_opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(role_jar))
            request = urllib.request.Request(base + "/__qa/session", data=urllib.parse.urlencode({"role": role}).encode(),
                                             headers=form_headers)
            with role_opener.open(request, timeout=45) as response:
                response.read()
            request = urllib.request.Request(base + "/api/user/auth/refresh", data=b"{}",
                                             headers=json_headers)
            with role_opener.open(request, timeout=10) as response:
                role_login = json.load(response)
            if not role_login.get("success") or role_login.get("data", {}).get("user", {}).get("id") != fixture["users"][role]["id"]:
                raise RuntimeError("The real isolated role login or refresh failed: " + role)
            roles[role] = {"user_id": fixture["users"][role]["id"], "refresh_success": True}
        self.result["checks"]["qa_fixture_role_sessions"] = {"passed": True, "roles": roles,
                                                            "password_ui_submission_exercised": False}
        if self.args.with_canvas:
            canvas_jar = http.cookiejar.CookieJar()
            canvas_opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(canvas_jar))
            request = urllib.request.Request(base + "/__qa/flow", data=b"flow=canvas_anonymous", headers=form_headers)
            with canvas_opener.open(request, timeout=10) as response:
                body = response.read()
                if response.status != 200 or b"/assets/" not in body:
                    raise RuntimeError("Original Canvas anonymous SPA did not load through the selector")
            request = urllib.request.Request(base + "/__qa/flow", data=b"flow=canvas_invalid_callback", headers=form_headers)
            try:
                canvas_opener.open(request, timeout=10)
                raise RuntimeError("The original Canvas invalid callback was unexpectedly accepted")
            except urllib.error.HTTPError as error:
                if error.code != 400 or "关联请求无效".encode() not in error.read():
                    raise RuntimeError("The original Canvas invalid callback did not return its genuine error page") from None
            request = urllib.request.Request(base + "/__qa/flow", data=b"flow=main", headers=form_headers)
            with canvas_opener.open(request, timeout=10) as response:
                response.read()
            self.result["checks"]["qa_canvas_selector"] = {"passed": True, "anonymous_spa_http_status": 200,
                                                             "invalid_callback_http_status": 400, "returned_to_main": True,
                                                             "canvas_session_created_or_copied": False,
                                                             "browser_rendering_verified_by_smoke": False}
        self.update_status()

    def check_control(self):
        if self.qa_job is not None:
            process, log, output_dir, result_key = self.qa_job
            if process.poll() is not None:
                log.close()
                self.result["checks"][result_key] = {"exit_code": process.returncode, "evidence": str(output_dir)}
                self.qa_job = None
                self.update_status()
        command = self.state / "control.json"
        if not command.is_file() or self.qa_job is not None:
            return
        try:
            request = json.loads(command.read_text())
        except (ValueError, OSError):
            request = {}
        command.rename(self.state / ("control-processed-" + str(time.time_ns()) + ".json"))
        actions = {"canvas-flow": ("canvas-flow.py", "canvas_flow_driver", []),
                   "ui-billing-baseline": ("ui-billing-readback.py", "ui_billing_baseline", ["--phase", "baseline"]),
                   "ui-billing-after": ("ui-billing-readback.py", "ui_billing_after", ["--phase", "after"])}
        action = request.get("action") if isinstance(request, dict) else None
        if not isinstance(action, str) or action not in actions or set(request) != {"action"}:
            self.result["control_error"] = "Unsupported local QA action"
            self.update_status()
            return
        script_name, result_key, extra_args = actions[action]
        script = QA / script_name
        if action == "canvas-flow" and ("canvas" not in self.children or self.args.canvas_same_origin_preview):
            self.result["control_error"] = "The original Canvas flow requires running Canvas with dual-port public URLs"
            self.update_status()
            return
        if not script.is_file():
            self.result["control_error"] = "The requested fixed QA driver is not installed"
            self.update_status()
            return
        output_dir = self.evidence / (action + "-" + str(time.time_ns()))
        output_dir.mkdir()
        log = (self.logs / (output_dir.name + ".log")).open("wb")
        process = subprocess.Popen([sys.executable, str(script), "--state-dir", str(self.state), "--output-dir", str(output_dir), *extra_args],
                                   cwd=self.state, env=self.environment, stdin=subprocess.DEVNULL, stdout=log,
                                   stderr=subprocess.STDOUT, start_new_session=True)
        self.qa_job = (process, log, output_dir, result_key)
        self.result["checks"][result_key] = {"state": "running", "evidence": str(output_dir)}
        self.update_status()

    def close(self):
        if self.qa_job is not None:
            process, log, _, _ = self.qa_job
            if process.poll() is None:
                os.killpg(process.pid, signal.SIGTERM)
                try:
                    process.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    os.killpg(process.pid, signal.SIGKILL)
                    process.wait()
            log.close()
            self.qa_job = None
        if self.httpd:
            self.httpd.shutdown()
            self.httpd.server_close()
            self.httpd = None
        shutdown = {}
        for name, (process, output) in reversed(list(self.children.items())):
            if process.poll() is None:
                os.killpg(process.pid, signal.SIGTERM)
            try:
                code = process.wait(timeout=25)
            except subprocess.TimeoutExpired:
                os.killpg(process.pid, signal.SIGKILL)
                code = process.wait()
            output.close()
            shutdown[name] = code
        self.children.clear()
        if self.fixture_started:
            try:
                self.run("fixture-stop", [REPO / "ops/qa/soleapi-speed-first/fixture.sh", "stop", "--data-dir",
                                         self.dependencies, "--pg-bin", self.pg, "--redis-bin", self.redis], timeout=60)
            except Exception as error:
                self.result["cleanup_error"] = str(error)
            self.fixture_started = False
        self.result["shutdown"] = shutdown
        if self.result["state"] != "failed":
            self.result["state"] = "stopped"
        self.update_status()


def preview_handler(app):
    class Handler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def log_message(self, *_args):
            pass

        def send_bytes(self, raw, content_type, status=200):
            self.send_response(status)
            self.send_header("Content-Type", content_type)
            self.send_header("Content-Length", str(len(raw)))
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            if self.command != "HEAD":
                self.wfile.write(raw)

        def do_GET(self):
            path = urllib.parse.urlsplit(self.path).path
            if path == "/__qa/index":
                return self.index()
            if path == "/__qa/session":
                return self.session_page()
            if path.startswith("/__qa/provider/"):
                return self.proxy(56564, self.path.removeprefix("/__qa/provider"))
            if path.startswith("/__qa/"):
                return self.send_bytes(b"Unknown QA helper", "text/plain", 404)
            if app.args.canvas_same_origin_preview:
                if path in ("/canvas-link", "/console", "/console/"):
                    return self.proxy(4300, self.path, selector="main")
                if path in ("/api/auth/login", "/api/auth/callback"):
                    return self.proxy(4301, self.path, selector="canvas")
            return self.proxy(self.application_port(), self.path)

        def do_HEAD(self):
            return self.do_GET()

        def do_POST(self):
            path = urllib.parse.urlsplit(self.path).path
            if path in ("/__qa/provider/pay", "/__qa/provider/submit.php"):
                return self.proxy(56564, self.path.removeprefix("/__qa/provider"))
            if path == "/__qa/session":
                if self.command != "POST":
                    return self.send_bytes(b"POST is required", "text/plain", 405)
                return self.session_bootstrap()
            if path == "/__qa/flow":
                if self.command != "POST":
                    return self.send_bytes(b"POST is required", "text/plain", 405)
                return self.private_flow()
            if path.startswith("/__qa/"):
                return self.send_bytes(b"Unknown QA helper", "text/plain", 404)
            return self.proxy(self.application_port(), self.path)

        do_PUT = do_POST
        do_PATCH = do_POST
        do_DELETE = do_POST
        do_OPTIONS = do_POST

        def application_port(self):
            cookie = SimpleCookie()
            try:
                cookie.load(self.headers.get("Cookie", ""))
                if cookie.get("qa_fixture_backend") and cookie["qa_fixture_backend"].value == "setup" and "setup" in app.children:
                    return 4302
                if cookie.get("qa_fixture_backend") and cookie["qa_fixture_backend"].value == "canvas" and "canvas" in app.children:
                    return 4301
            except Exception:
                pass
            return 4300

        def private_flow(self):
            if not self.session_origin_allowed():
                return self.send_bytes(b"Same-origin QA form submission required", "text/plain", 403)
            try:
                size = int(self.headers.get("Content-Length", "0"))
                if not 0 < size <= 128 or self.headers.get_content_type() != "application/x-www-form-urlencoded":
                    return self.send_bytes(b"Invalid QA flow request", "text/plain", 400)
                values = urllib.parse.parse_qs(self.rfile.read(size).decode("ascii"), strict_parsing=True)
                flows = values.get("flow", [])
                if set(values) != {"flow"} or len(flows) != 1 or flows[0] not in ("reset", "reset_alias", "payment", "setup", "main", "canvas_anonymous", "canvas_invalid_callback", "canvas_login"):
                    return self.send_bytes(b"Unknown private QA flow", "text/plain", 400)
                flow = flows[0]
                fixture = json.loads(app.fixture.read_text())
                if fixture.get("synthetic_only") is not True:
                    raise ValueError("Fixture identity guard failed")
                selector = "main"
                if flow == "setup":
                    if "setup" not in app.children:
                        return self.send_bytes(b"The isolated setup instance is not running", "text/plain", 503)
                    target = "/setup"
                    selector = "setup"
                elif flow == "main":
                    target = "/__qa/index"
                elif flow.startswith("canvas_"):
                    if "canvas" not in app.children:
                        return self.send_bytes(b"The original Canvas application is not running", "text/plain", 503)
                    if flow == "canvas_login" and not app.args.canvas_same_origin_preview:
                        return self.send_bytes(b"Browser Canvas login requires the explicit same-origin QA mode", "text/plain", 409)
                    selector = "canvas"
                    target = {"canvas_anonymous": "/logged-out", "canvas_invalid_callback": "/api/auth/callback",
                              "canvas_login": "/api/auth/login?return_to=%2F"}[flow]
                else:
                    value = fixture["records"]["payment_url"] if flow == "payment" else fixture["records"]["reset_urls"][flow]
                    parsed = urllib.parse.urlsplit(value)
                    expected_path = "/agent-pay/" if flow == "payment" else "/user/reset" if flow == "reset_alias" else "/reset"
                    if parsed.hostname not in ("127.0.0.1", "localhost") or not parsed.path.startswith(expected_path):
                        raise ValueError("Unexpected private fixture target")
                    target = urllib.parse.urlunsplit(("", "", parsed.path, parsed.query, parsed.fragment))
                self.send_response(303)
                self.send_selector(selector)
                self.send_header("Location", target)
                self.send_header("Content-Length", "0")
                self.send_header("Cache-Control", "no-store")
                self.send_header("Referrer-Policy", "no-referrer")
                self.end_headers()
                with app.qa_session_lock:
                    with (app.evidence / "qa-private-flow.jsonl").open("a") as output:
                        output.write(json.dumps({"at_utc": datetime.datetime.now(datetime.timezone.utc).isoformat(), "flow": flow,
                                                 "destination_tokens_logged": False, "backend_port": {"main": 4300, "canvas": 4301, "setup": 4302}[selector],
                                                 "canvas_same_origin_preview": app.args.canvas_same_origin_preview}) + "\n")
            except (OSError, ValueError, KeyError, TypeError):
                self.send_bytes(b"The private fixture flow is unavailable", "text/plain", 502)

        def session_page(self):
            roles = (("root", "管理员", 88101), ("member", "普通用户", 88102), ("agent", "代理", 88103), ("mfa", "双因素用户", 88104))
            buttons = "".join(f'<form method="post" action="/__qa/session"><button type="submit" name="role" value="{role}">{label} · {role} · 测试用户 {user_id}</button></form>'
                              for role, label, user_id in roles)
            markup = f'''<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>QA 测试会话</title>
<style>body{{font:16px system-ui;max-width:760px;margin:48px auto;padding:0 24px;color:#18222c}}p{{line-height:1.7}}button{{font:inherit;padding:14px 22px;margin:8px 0;min-width:350px;text-align:left;cursor:pointer}}a{{color:#1658ad}}</style></head>
<body><h1>隔离测试账户会话</h1><p>选择角色后，测试服务通过主站真实登录 API 验证预设账户，再将主站签发的会话 Cookie 交给浏览器。双因素账户同时通过真实验证 API 完成 TOTP 验证，随后进入应用概览。</p>
{buttons}<p>这里完成的是测试账户 API 登录与会话恢复；密码表单的实际输入与提交另行记录。所有账户仅属于当前隔离测试数据库。</p><p><a href="/__qa/index">页面检查索引</a> · <a href="/sign-in">应用登录页</a></p></body></html>'''
            self.send_response(200)
            raw = markup.encode()
            self.send_header("Content-Type", "text/html; charset=utf-8")
            self.send_header("Content-Length", str(len(raw)))
            self.send_header("Cache-Control", "no-store")
            self.send_header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
            self.send_header("Referrer-Policy", "same-origin")
            self.end_headers()
            if self.command != "HEAD":
                self.wfile.write(raw)

        def session_origin_allowed(self):
            origins = self.headers.get_all("Origin", [])
            if len(origins) != 1 or self.headers.get("Sec-Fetch-Site", "same-origin") != "same-origin":
                return False
            origin = origins[0]
            parsed = urllib.parse.urlsplit(origin)
            if parsed.path or parsed.query or parsed.fragment or parsed.username or parsed.password:
                return False
            host = self.headers.get("Host", "")
            loopback_same_origin = parsed.scheme == "http" and parsed.hostname in ("127.0.0.1", "localhost") and origin == "http://" + host
            return loopback_same_origin or origin in {value for value in (app.public_url, app.browser_origin) if value}

        def session_bootstrap(self):
            if not self.session_origin_allowed():
                return self.send_bytes(b"Same-origin QA form submission required", "text/plain", 403)
            try:
                size = int(self.headers.get("Content-Length", "0"))
                if not 0 < size <= 128 or self.headers.get_content_type() != "application/x-www-form-urlencoded":
                    return self.send_bytes(b"Invalid QA role request", "text/plain", 400)
                values = urllib.parse.parse_qs(self.rfile.read(size).decode("ascii"), strict_parsing=True)
                role = values.get("role", [None])
                expected_ids = {"root": 88101, "member": 88102, "agent": 88103, "mfa": 88104}
                if set(values) != {"role"} or len(role) != 1 or role[0] not in expected_ids:
                    return self.send_bytes(b"Unknown synthetic QA role", "text/plain", 400)
                role = role[0]
                fixture = json.loads(app.fixture.read_text())
                user = fixture["users"][role]
                if fixture.get("synthetic_only") is not True or user["id"] != expected_ids[role] or user["username"] != "canvasqa_" + role:
                    raise ValueError("Fixture identity guard failed")
                with app.qa_login_lock:
                    status, data, cookies = self.fixture_login_call("/api/user/login", {"username": user["username"], "password": user["password"]})
                    challenge = data.get("data", {})
                    mfa_verified = False
                    if data.get("success") and challenge.get("require_verification"):
                        if role != "mfa" or not any(item.get("method") == "2fa" and item.get("available") for item in challenge.get("methods", [])):
                            raise ValueError("Unexpected fixture verification policy")
                        for attempt in range(2):
                            counter = int(time.time()) // 30
                            if counter == app.qa_mfa_counter:
                                time.sleep(30 - time.time() % 30 + .1)
                                counter = int(time.time()) // 30
                            key = base64.b32decode(user["totp_secret"].upper() + "=" * (-len(user["totp_secret"]) % 8))
                            mac = hmac.new(key, counter.to_bytes(8, "big"), hashlib.sha1).digest()
                            offset = mac[-1] & 15
                            code = str((int.from_bytes(mac[offset:offset + 4], "big") & 0x7fffffff) % 1000000).zfill(6)
                            status, data, cookies = self.fixture_login_call("/api/user/login/verify", {"flow_token": challenge["flow_token"], "method": "2fa", "code": code})
                            if data.get("success"):
                                app.qa_mfa_counter = counter
                                mfa_verified = True
                                break
                            if attempt == 0:
                                time.sleep(30 - time.time() % 30 + .1)
                    bundle = data.get("data", {})
                    if status != 200 or not data.get("success") or bundle.get("user", {}).get("id") != expected_ids[role] or not bundle.get("access_token") or not cookies:
                        raise ValueError("Real fixture authentication did not complete")
                record = {"at_utc": datetime.datetime.now(datetime.timezone.utc).isoformat(), "role": role,
                          "user_id": user["id"], "real_password_api_login": True, "real_totp_api_verification": mfa_verified,
                          "genuine_cookie_forwarded": True, "password_ui_submission_exercised": False}
                with app.qa_session_lock:
                    with (app.evidence / "qa-session-bootstrap.jsonl").open("a") as output:
                        output.write(json.dumps(record) + "\n")
                self.send_response(303)
                self.send_selector("main")
                for value in cookies:
                    self.send_header("Set-Cookie", value)
                self.send_header("Location", "/dashboard/overview")
                self.send_header("Content-Length", "0")
                self.send_header("Cache-Control", "no-store")
                self.end_headers()
            except (OSError, ValueError, KeyError, TypeError, http.client.HTTPException):
                self.send_bytes(b"The real isolated fixture login did not complete", "text/plain", 502)

        def fixture_login_call(self, path, payload):
            upstream = http.client.HTTPConnection("127.0.0.1", 4300, timeout=10)
            try:
                upstream.request("POST", path, body=json.dumps(payload).encode(),
                                 headers={"Content-Type": "application/json", "Origin": app.public_url,
                                          "User-Agent": self.headers.get("User-Agent", "isolated-qa-session-bootstrap")})
                response = upstream.getresponse()
                raw = response.read(1024 * 1024)
                cookies = [value for key, value in response.getheaders()
                           if key.lower() == "set-cookie" and value.split("=", 1)[0] in ("new_api_refresh", "new_api_has_session")]
                return response.status, json.loads(raw), cookies
            finally:
                upstream.close()

        def send_selector(self, selector):
            if selector not in ("main", "setup", "canvas"):
                raise ValueError("Unsupported QA backend selector")
            value = "; Max-Age=0" if selector == "main" else selector + "; Max-Age=1800"
            self.send_header("Set-Cookie", "qa_fixture_backend=" + value + "; Path=/; HttpOnly; SameSite=Strict")

        def proxy(self, port, path, selector=None):
            try:
                size = int(self.headers.get("Content-Length", "0"))
                if size < 0 or size > 64 * 1024 * 1024:
                    return self.send_bytes(b"QA request body limit", "text/plain", 413)
                data = self.rfile.read(size) if size else None
                excluded = {"connection", "proxy-connection", "keep-alive", "transfer-encoding", "upgrade", "te", "trailers"}
                headers = {key: value for key, value in self.headers.items() if key.lower() not in excluded}
                upstream = http.client.HTTPConnection("127.0.0.1", port, timeout=120)
                upstream.request(self.command, path, body=data, headers=headers)
                response = upstream.getresponse()
                self.send_response(response.status)
                for key, value in response.getheaders():
                    if key.lower() not in excluded and key.lower() not in ("server", "date"):
                        self.send_header(key, value)
                if selector:
                    self.send_selector(selector)
                self.send_header("Connection", "close")
                self.end_headers()
                self.close_connection = True
                if self.command != "HEAD":
                    while block := response.read1(64 * 1024):
                        self.wfile.write(block)
                        self.wfile.flush()
                upstream.close()
            except (BrokenPipeError, ConnectionResetError):
                self.close_connection = True
            except (OSError, ValueError, http.client.HTTPException):
                self.close_connection = True
                if not getattr(self, "_headers_buffer", None):
                    return
                self.send_bytes(b"Local QA backend unavailable", "text/plain", 502)

        def index(self):
            inventory = json.loads((QA / "ui-inventory.json").read_text())
            fixture = json.loads(app.fixture.read_text())
            records = fixture["records"]
            groups = {role: [] for role in ("guest", "member", "root", "agent")}
            for page in inventory["pages"]:
                path = page["path"]
                note = "需要登录后打开" if page["primary_role"] != "guest" else "公开入口"
                url = path
                flow = None
                if path in ("/reset", "/user/reset", "/agent-pay/$publicID"):
                    flow = {"/reset": "reset", "/user/reset": "reset_alias", "/agent-pay/$publicID": "payment"}[path]
                    url, note = None, "同源 POST 进入私有 fixture；令牌不写入此索引或公开结果"
                elif path == "/setup":
                    flow = "setup" if "setup" in app.children else None
                    url, note = None, "独立数据库与 Redis DB 2；完成后可用角色会话返回主站"
                elif path == "/otp":
                    note = "先使用 MFA 测试账户真实登录，再完成验证"
                elif page["category"] == "protocol":
                    url, note = None, "需要相应 OAuth / 插件回调会话"
                elif "$modelId" in path:
                    url = path.replace("$modelId", urllib.parse.quote(str(records["model_id"]), safe=""))
                elif path == "/canvas-link":
                    url = path + "?" + urllib.parse.urlencode({"redirect_uri": app.canvas_url + "/api/auth/callback", "state": "qa-ui-index-12345678901234567890"})
                    note = "需要登录；关联需要 Canvas 服务已启动"
                elif "$" in path:
                    url, note = None, "需要有效业务记录参数"
                link = f'<a href="{html.escape(url, quote=True)}">{html.escape(path)}</a>' if url else f'<span>{html.escape(path)}</span>'
                if flow:
                    link = f'<form method="post" action="/__qa/flow"><button type="submit" name="flow" value="{flow}">{html.escape(path)}</button></form>'
                groups[page["primary_role"]].append(
                    f'<tr><td>{link}</td><td>{html.escape(page["entry"])}</td><td>{html.escape(page["actions"])}</td><td>{html.escape(note)}</td></tr>')
            sections = "".join(
                f'<section><h2>{role} — {len(rows)} 个入口</h2><table><thead><tr><th>页面</th><th>入口</th><th>操作</th><th>前置状态</th></tr></thead><tbody>{"".join(rows)}</tbody></table></section>'
                for role, rows in groups.items())
            canvas_section = ""
            if "canvas" in app.children:
                canvas_login = ('<form method="post" action="/__qa/flow"><button name="flow" value="canvas_login">进入 Canvas 真实授权流程</button></form>'
                                if app.args.canvas_same_origin_preview else '<p>完整浏览器授权入口需要启用同源 QA 模式。</p>')
                canvas_section = f'''<section><h2>Canvas 原版页面</h2><p>此处通过固定服务选择器打开原始 Canvas 页面。每次只保留一个活动页面；通过“返回主站实例”切回主站。</p>
<form method="post" action="/__qa/flow"><button name="flow" value="canvas_anonymous">打开真实 /logged-out 匿名页</button></form>
<form method="post" action="/__qa/flow"><button name="flow" value="canvas_invalid_callback">打开真实无效 callback 页</button></form>{canvas_login}
<p>当前浏览器模式：{"同源集成测试；真实授权、独立应用 Cookie、原样请求与响应" if app.args.canvas_same_origin_preview else "双端口服务；此处只提供匿名页面入口"}。原双端口协议与账务验证单独保存。</p></section>'''
            markup = f'''<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>本地 QA 页面索引</title>
<style>body{{font:15px system-ui;max-width:1500px;margin:30px auto;padding:0 20px;color:#18222c}}table{{border-collapse:collapse;width:100%}}td,th{{padding:10px;border-bottom:1px solid #ddd;text-align:left;vertical-align:top}}a{{color:#1658ad}}h2{{margin-top:35px}}td:first-child{{min-width:260px}}span{{color:#666}}nav a{{margin-right:24px}}</style></head>
<body><h1>真实应用页面检查索引</h1><p>{len(inventory["pages"])} 个页面实例；所有登录、管理、账务 API 都由隔离主站处理。此页按角色列出入口与必要状态，点击后检查真实页面。</p>
<nav><a href="/">首页</a><a href="/sign-in">登录</a><a href="/__qa/session">测试角色会话</a><a href="/dashboard/overview">概览</a><a href="/system-settings/auth/canvas">画布分站设置</a><form method="post" action="/__qa/flow"><button name="flow" value="main">返回主站实例</button></form></nav>{canvas_section}{sections}</body></html>'''
            self.send_bytes(markup.encode(), "text/html; charset=utf-8")
    return Handler


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--build-only", action="store_true")
    mode.add_argument("--prepare-only", action="store_true")
    mode.add_argument("--smoke", action="store_true")
    parser.add_argument("--with-canvas", action="store_true")
    parser.add_argument("--canvas-same-origin-preview", action="store_true", default=os.environ.get("QA_CANVAS_SAME_ORIGIN_PREVIEW") == "1",
                        help="Use the exact QA_BROWSER_PUBLIC_URL for both real apps and fixed navigation routing; keep one active browser page")
    parser.add_argument("--with-setup", action="store_true", help="Serve an isolated uninitialized application on the same QA origin")
    parser.add_argument("--resume-latest", action="store_true", help="Restart the last owned prepared fixture without repeating build, migration or seed")
    parser.add_argument("--refresh-build", action="store_true", default=os.environ.get("QA_REFRESH_BUILD") == "1",
                        help="Rebuild the application and fixture executable while keeping the owned database")
    parser.add_argument("--canvas-flow", action="store_true", help="Run the local protocol driver after services start")
    parser.add_argument("--host", default="0.0.0.0")
    parser.add_argument("--port", type=int)
    parser.add_argument("--strictPort", action="store_true", help="Compatibility with Sites preview; this supervisor always uses the exact port")
    args = parser.parse_args()
    app = LocalPreview(args)
    for signum in (signal.SIGTERM, signal.SIGINT):
        signal.signal(signum, lambda *_: app.stopping.set())
    exit_code = 0
    try:
        app.build()
        if not args.build_only:
            app.prepare()
            if not args.prepare_only:
                app.start()
                app.smoke()
                if args.canvas_flow:
                    write_json(app.state / "control.json", {"action": "canvas-flow"}, private=True)
                if not args.smoke:
                    while not app.stopping.wait(1):
                        app.check_control()
                        if any(process.poll() is not None for process, _ in app.children.values()):
                            raise RuntimeError("A local QA child exited unexpectedly")
    except Exception as error:
        app.result["state"] = "failed"
        app.result["error"] = str(error)
        print(str(error), file=sys.stderr, flush=True)
        exit_code = 1
    finally:
        app.close()
    print(json.dumps({"state": app.result["state"], "evidence": str(app.evidence)}, ensure_ascii=False), flush=True)
    return exit_code


if __name__ == "__main__":
    raise SystemExit(main())
