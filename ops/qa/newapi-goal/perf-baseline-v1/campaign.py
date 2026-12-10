#!/usr/bin/env python3
"""Small, loopback-only, speed_first Chat baseline. Not a capacity test."""

import argparse
import csv
import fcntl
import gzip
import hashlib
import json
import math
import os
from pathlib import Path
import re
import resource
import shutil
import signal
import socket
import stat
import subprocess
import sys
import time
import urllib.request

from native_fixture import PROFILES

REPO = Path(__file__).resolve().parents[4]
LEGACY = REPO / "ops/qa/soleapi-speed-first"
HARNESS = REPO / "ops/qa/core-upgrade/harness.py"
DSN = "postgres://qa@127.0.0.1:56561/coreupgrade?sslmode=disable"
STREAM, GROUP = "newapi:speed:settle:pending", "settle-workers"
PORTS = (56561, 56562, 56563, 56564)
GIB = 1024**3
ACCOUNTS = {"hot": (5301, 5401), "control": (5302, 5402)}
ATTEMPT = re.compile(r"chatcmpl-coreqa-[0-9a-f]{32}")
REQUEST = re.compile(r"[A-Za-z0-9_-]{1,64}")
RUN = re.compile(r"[0-9a-f]{12}")
PHASE = "chat-measurement-v1"


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def json_file(root, name):
    return json.loads((root / name).read_text())


def save(root, name, obj):
    (root / name).write_text(json.dumps(obj, indent=2, allow_nan=False) + "\n")


def digest(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def indexed(rows, key, valid=lambda x: x is not None):
    result = {}
    for row in rows:
        value = row.get(key)
        require(valid(value) and value not in result, f"missing or duplicate {key}")
        result[value] = row
    return result


def id_ok(value, pattern):
    return isinstance(value, str) and pattern.fullmatch(value) is not None


def sample_dist(values):
    values = sorted(values)
    return {"n": len(values), **{
        f"p{q}": values[math.ceil(len(values) * q / 100) - 1] if values else None
        for q in (50, 95, 99)
    }}


def rows(root, name):
    with (root / name).open() as f:
        return [json.loads(line) for line in f if line.strip()]


def receipts(root, label):
    with gzip.open(root / f"{label}.receipts.csv.gz", "rt", newline="") as f:
        return list(csv.DictReader(f))


def check_evidence(root, rpm, seconds, protocol="chat"):
    profile = PROFILES.get(protocol)
    model = profile["model"] if profile else "gpt-4o-mini"
    attempt_pattern = re.compile(re.escape(profile["id_prefix"]) + r"[0-9a-f]{32}") if profile else ATTEMPT
    summary = json_file(root, "client.summary.json")
    expected = {"hot": rpm * seconds // 60, "control": seconds}
    planned = sum(expected.values())
    require(summary.get("planned") == planned and summary.get("outcomes") == {"success": planned}
            and not summary["retry_count"] and not summary["unissued_after_stop"]
            and summary["interrupted"] is False and not summary["active_after_drain"],
            "planned requests did not all complete on first attempt; inspect client.summary.json")
    run_id = summary.get("run")
    require(id_ok(run_id, RUN), "invalid fixture run tag")
    clients = rows(root, "client.jsonl")
    by_marker = indexed(clients, "fixture_id")
    expected_markers = {
        f"coreqa:{run_id}:{acct}:{'long' if acct == 'hot' and i % 10 == 0 else 'short'}:{i}"
        for acct, n in expected.items() for i in range(n)
    }
    require(by_marker.keys() == expected_markers, "client arrival identities do not match all planned requests")
    by_request = indexed(clients, "request_id", lambda s: id_ok(s, REQUEST))
    upstream = indexed(rows(root, "mock.jsonl"), "upstream_attempt_id", lambda s: id_ok(s, attempt_pattern))
    by_attempt = indexed(clients, "upstream_attempt_id", lambda s: id_ok(s, attempt_pattern))
    require(by_attempt.keys() == upstream.keys(), "mock attempts do not bijectively match all client successes")
    require(not receipts(root, "before"), "fixture unexpectedly contained existing accounting receipts")
    end_receipts = receipts(root, "after")
    indexed(end_receipts, "event_id", lambda s: isinstance(s, str) and bool(s))
    by_receipt = indexed(end_receipts, "request_id", lambda s: id_ok(s, REQUEST))
    require(by_request.keys() == by_receipt.keys(), "missing or extra per-request receipts")
    native_receipts = {}
    if profile:
        native_receipts = indexed(json_file(root, "native-receipts.json"), "request_id")
        require(by_receipt.keys() == native_receipts.keys(), "native receipt evidence IDs differ")
    for client in clients:
        mock = upstream[client["upstream_attempt_id"]]
        receipt = by_receipt[client["request_id"]]
        account = client["account"]
        uid, tid = ACCOUNTS[account]
        kind = client["fixture_id"].split(":")[3]
        require(client["attempt"] == 1 and client["outcome"] == "success"
                and client["status"] == 200 and client["terminal"] is True
                and client["stream"] == (kind == "long")
                and client["fixture_id"].startswith(f"coreqa:{run_id}:{account}:"),
                "invalid first-attempt client response")
        require(mock["fixture_id"] == client["fixture_id"] and mock["terminal"] is True
                and (mock["input"], mock["output"], mock["model"], mock["max_tokens"])
                == (128, 16, model, 16), "upstream marker or fixed usage mismatch")
        require((int(receipt["user_id"]), int(receipt["token_id"]), int(receipt["quota"]), receipt["funding_source"])
                == (uid, tid, 14, "wallet"), "receipt identity or charge differs from fixed oracle")
        if profile:
            evidence = native_receipts[client["request_id"]]
            require(evidence["event_id"] == receipt["event_id"]
                    and (evidence["channel_id"], evidence["model_name"], evidence["prompt_tokens"],
                         evidence["completion_tokens"], evidence["cache_read_tokens"],
                         evidence["cache_creation_tokens"], evidence["adjustment"])
                    == (5501, model, 128, 16, 0, 0, False),
                    "native receipt channel, model or metered usage differs")
    before, after = json_file(root, "before.json"), json_file(root, "after.json")
    for label, start, end, id_key in (
        ("users", before["users"], after["users"], 0), ("tokens", before["tokens"], after["tokens"], 1)
    ):
        a, b = indexed(start, "id"), indexed(end, "id")
        require(a.keys() == b.keys() == {v[id_key] for v in ACCOUNTS.values()}, "unexpected balance scope")
        for name, pair in ACCOUNTS.items():
            owner, count = pair[id_key], expected[name]
            charge = 14 * count
            deltas = ({"quota": -charge, "quota_paid": -charge, "quota_bonus": 0, "quota_reward": 0,
                       "used_quota": charge, "request_count": count}
                      if label == "users" else {"remain_quota": -charge, "used_quota": charge})
            for field, delta in deltas.items():
                require(b[owner][field] - a[owner][field] == delta, f"{name} {field} balance mismatch")
    final_status = json_file(root, "status-after.json")["data"]
    require(final_status["queue"]["available"] is True and final_status["accounting"]["direct_fallbacks"] == 0,
            "normal run did not exercise a healthy Redis-backed accounting path")
    require(all(final_status["queue"][k] == 0 for k in ("stream_length", "pending", "dead_letters")),
            "real Redis queue is not drained")
    cohorts = {}
    for name in expected:
        for label, streaming in (("stream", True), ("nonstream", False)):
            good = [r for r in clients if r["account"] == name and r["stream"] is streaming]
            pairs = [(r, upstream[r["upstream_attempt_id"]]) for r in good]
            cohorts[f"{name}/{label}"] = {
                "schedule_lag_ms": sample_dist(r["schedule_lag_ms"] for r in good),
                "scheduled_to_headers_ms": sample_dist(r["schedule_lag_ms"] + r["headers_ms"] for r in good),
                "scheduled_to_first_content_ms": sample_dist(r["schedule_lag_ms"] + r["first_ms"] for r in good),
                "scheduled_to_done_ms": sample_dist(r["schedule_lag_ms"] + r["duration_ms"] for r in good),
                "pre_mock_ms": sample_dist(1000 * (m["start_counter"] - r["started_counter"]) for r, m in pairs),
                "mock_first_content_ms": sample_dist(m["first_ms"] for r, m in pairs),
                "post_mock_first_content_ms": sample_dist(
                    r["first_ms"] - m["first_ms"] - 1000 * (m["start_counter"] - r["started_counter"])
                    for r, m in pairs
                ),
            }
    return {"passed": True, "profile": PHASE if not profile else protocol + "-measurement-v1", "planned": planned, "matched_receipts": len(by_receipt),
            "charge_per_receipt": 14, "capacity_claim": False, "cohorts": cohorts}


def isolate_ports(extra=()):
    locks = []
    try:
        for port in PORTS + extra:
            sock = socket.socket()
            locks.append(sock)
            sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            sock.bind(("127.0.0.1", port))
            sock.listen()
    finally:
        for sock in locks:
            sock.close()


def repository_provenance(a):
    def git(*cmd):
        return subprocess.check_output(["git", "-C", str(REPO), *cmd], text=True).strip()
    require(git("rev-parse", "HEAD") == a.sha and not git("status", "--porcelain"),
            "run from the clean, already-pushed/read-back product tree named by --sha")
    output = {}
    go_version = subprocess.check_output([a.go, "version"], text=True).strip()
    require(go_version == "go version go1.27.5 linux/amd64", "expected Go 1.27.5 Linux amd64")
    for name, binary in (("gateway", a.gateway), ("seed", a.seed)):
        metadata = subprocess.check_output([a.go, "version", "-m", binary], text=True)
        settings = {s.strip().removeprefix("build\t") for s in metadata.splitlines()}
        require({"vcs.revision=" + a.sha, "vcs.modified=false"} <= settings,
                f"{name} binary does not match the clean checkout SHA")
        expected_tag = "api_only" if name == "gateway" else "core_upgrade_qa"
        require({"-tags=" + expected_tag, "GOOS=linux", "GOARCH=amd64"} <= settings,
                f"incorrect platform or build tag for {name}")
        output[name] = {"sha256": digest(binary), "go_build": metadata}
    return output


def serve(a):
    binaries = repository_provenance(a)
    require(os.geteuid() != 0, "run as the isolated unprivileged QA user")
    require(shutil.disk_usage(a.output.parent).free >= 3 * GIB // 2, "need at least 1.5 GiB free for one short leg")
    require(resource.getrlimit(resource.RLIMIT_NOFILE)[0] >= 1024, "need at least 1024 open files per process")
    # Fixed ports are also embedded in the existing loopback-only seed and harness.
    lock_fd = os.open(f"/tmp/newapi-perf-baseline-v1-{os.getuid()}.lock",
                      os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600)
    with os.fdopen(lock_fd, "r+") as lock:
        lock_info = os.fstat(lock.fileno())
        require(stat.S_ISREG(lock_info.st_mode) and lock_info.st_uid == os.getuid(), "unowned campaign lock")
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        profile = PROFILES.get(a.protocol)
        isolate_ports((profile["port"],) if profile else ())
        a.output.mkdir(mode=0o700)
        run(a, binaries)


def run(a, binaries):
    root = a.output
    profile = PROFILES.get(a.protocol)
    phase = PHASE if not profile else a.protocol + "-measurement-v1"
    native = Path(__file__).resolve().with_name("native_fixture.py")
    (root / "home").mkdir(mode=0o700)
    (root / "redis").mkdir(mode=0o700)
    pgdata = root / "pgdata"
    logs = root / "logs"
    logs.mkdir(mode=0o700)
    env = {
        "PATH": f"{Path(sys.executable).parent}:{a.pg_bin}:{a.redis_bin}:/usr/bin:/bin",
        "HOME": str(root / "home"), "LC_ALL": "C", "PYTHONDONTWRITEBYTECODE": "1",
        "PGCONNECT_TIMEOUT": "2", "PGPASSFILE": "/dev/null", "PGSERVICEFILE": "/dev/null",
        "SPEED_BILLING_OUTPUT_ESTIMATE_TOKENS": "131072",
    }
    if a.pg_lib:
        env["LD_LIBRARY_PATH"] = str(a.pg_lib)
    children = []
    # Fail closed instead of fetching a redirect, even for readiness.
    class NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self, *args, **kwargs):
            return None
    readiness = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())

    def command(*args, **kw):
        return subprocess.run(args, env=env, cwd=root, check=True, text=True, timeout=90, **kw)

    def capture(*args):
        return command(*args, stdout=subprocess.PIPE, stderr=subprocess.PIPE).stdout.strip()

    def psql(sql, dsn=DSN):
        return capture(a.pg_bin / "psql", dsn, "-XqAt", "-v", "ON_ERROR_STOP=1", "-c", sql)

    def redis(*args):
        return json.loads(capture(a.redis_bin / "redis-cli", "-h", "127.0.0.1", "-p", "56562", "--json", *args))

    def start(name, *args):
        with (logs / f"{name}.log").open("xb") as out:
            p = subprocess.Popen(args, env=env, cwd=root, stdout=out, stderr=subprocess.STDOUT)
        children.append((name, p))
        return p

    def until(process, probe, label):
        deadline = time.monotonic() + 30
        while time.monotonic() < deadline and process.poll() is None:
            try:
                if probe():
                    return
            except (OSError, ValueError, subprocess.SubprocessError):
                pass
            time.sleep(0.2)
        raise ValueError(f"{label} did not become ready; inspect log")

    def endpoint(port, path):
        with readiness.open(f"http://127.0.0.1:{port}/{path}", timeout=1) as resp:
            require(resp.status == 200, "unexpected readiness HTTP status")
            return json.loads(resp.read(65536))

    def script(name, *args):
        return command(sys.executable, LEGACY / name, *args)

    def queue_sample():
        return {"length": redis("XLEN", STREAM), "pending": redis("XPENDING", STREAM, GROUP)[0],
                "dead": redis("XLEN", STREAM + ":dead")}

    def stop(name, process):
        if process.poll() is not None:
            return {"exit": process.returncode, "already_exited": True, "killed": False}
        process.terminate()
        try:
            return {"exit": process.wait(timeout=30), "killed": False}
        except subprocess.TimeoutExpired:
            process.kill()
            return {"exit": process.wait(timeout=5), "killed": True}

    snapshot = root / "fixture.private.json"
    manifest = {"profile": phase, "source_sha": a.sha, "binaries": binaries, "rpm": a.rpm, "control_rpm": 60,
                "arrival_seconds": a.seconds, "stream_seconds": 2, "stream_every": 10, "mock_wait_ms": 20,
                "harness_sha256": {str(p.relative_to(REPO)): digest(p) for p in (
                    Path(__file__).resolve(), HARNESS, HARNESS.with_name("load_clock.py"), LEGACY / "run.sh",
                    LEGACY / "accounting-snapshot.py", LEGACY / "status-snapshot.py"
                )}}
    if profile:
        manifest["harness_sha256"][str(native.relative_to(REPO))] = digest(native)
    save(root, "manifest.json", manifest)
    error = None
    report = None
    try:
        pg_version = capture(a.pg_bin / "postgres", "--version")
        redis_version = capture(a.redis_bin / "redis-server", "--version")
        require(re.fullmatch(r"postgres \(PostgreSQL\) 18\.6(?: \([^\r\n]+\))?", pg_version),
                "PostgreSQL 18.6 required (an optional vendor suffix is accepted)")
        require(re.match(r"^Redis server v=8\.8\.0(?:\s|$)", redis_version), "Redis 8.8.0 required")
        # The prepared packages use TCP in this executor. No existing PG data is opened.
        with (logs / "initdb.log").open("xb") as out:
            command(a.pg_bin / "initdb", "-D", pgdata, "-U", "qa", "-A", "trust",
                    "--no-locale", "--encoding=UTF8", stdout=out, stderr=subprocess.STDOUT)
        postgres = start("postgres", a.pg_bin / "postgres", "-D", pgdata, "-h", "127.0.0.1", "-p", "56561",
                         "-c", "unix_socket_directories=", "-c", "max_connections=100",
                         "-c", "shared_buffers=128MB", "-c", "fsync=on", "-c", "synchronous_commit=on",
                         "-c", "full_page_writes=on", "-c", "log_lock_waits=on")
        dsn = DSN.replace("/coreupgrade?", "/postgres?")
        until(postgres, lambda: psql("SHOW data_directory", dsn) == str(pgdata), "owned PostgreSQL")
        sql_settings = psql("SHOW server_version_num; SHOW data_directory; SHOW fsync; "
                            "SHOW synchronous_commit; SHOW full_page_writes; SHOW max_connections;", dsn).splitlines()
        require(sql_settings == ["180006", str(pgdata), "on", "on", "on", "100"], "PG identity or durability mismatch")
        command(a.pg_bin / "createdb", "-h", "127.0.0.1", "-p", "56561", "-U", "qa", "coreupgrade")
        redis_process = start("redis", a.redis_bin / "redis-server", "--bind", "127.0.0.1", "--port", "56562",
                              "--protected-mode", "yes", "--appendonly", "yes", "--appendfsync", "everysec",
                              "--dir", root / "redis")
        until(redis_process, lambda: redis("PING") == "PONG", "owned Redis")
        # Redis CLI INFO remains a verbatim string even in --json mode.
        server = capture(a.redis_bin / "redis-cli", "-h", "127.0.0.1", "-p", "56562",
                         "--raw", "INFO", "server").splitlines()
        require(f"process_id:{redis_process.pid}" in server and "redis_version:8.8.0" in server,
                "Redis process or runtime version mismatch")
        config = redis("CONFIG", "GET", "appendonly", "appendfsync")
        if isinstance(config, list):
            config = dict(zip(config[::2], config[1::2]))
        require(config == {"appendonly": "yes", "appendfsync": "everysec"},
                "Redis persistence settings differ")
        manifest.update(postgres_cli=pg_version, postgres_settings=sql_settings, redis_cli=redis_version,
                        redis_runtime="8.8.0", redis_appendfsync="everysec")
        save(root, "manifest.json", manifest)

        command("bash", LEGACY / "run.sh", "init", a.gateway, a.seed, a.pg_bin, root,
                stdout=subprocess.DEVNULL)
        require(psql("SELECT count(*)=1 AND bool_and(id=5501 AND type=1 AND base_url='http://127.0.0.1:56564' "
                     "AND key='synthetic-mock-no-provider') FROM channels;") == "t",
                "unexpected channel exists or the sole upstream is not the synthetic loopback channel")
        if profile:
            model, ctype, port = profile["model"], profile["channel_type"], profile["port"]
            psql(
                "BEGIN; "
                f"UPDATE channels SET type={ctype}, base_url='http://127.0.0.1:{port}', models='{model}' WHERE id=5501; "
                f"UPDATE abilities SET model='{model}' WHERE channel_id=5501 AND model='gpt-4o-mini'; "
                "UPDATE options SET value=jsonb_build_object("
                f"'{model}', CASE key WHEN 'ModelRatio' THEN '0.075'::jsonb "
                "WHEN 'CompletionRatio' THEN '4'::jsonb ELSE to_jsonb('ratio'::text) END"
                ")::text WHERE key IN ('ModelRatio','CompletionRatio','billing_setting.billing_mode'); "
                "COMMIT;"
            )
            require(psql(f"SELECT count(*)=1 AND bool_and(id=5501 AND type={ctype} AND models='{model}' "
                         f"AND base_url='http://127.0.0.1:{port}' AND key='synthetic-mock-no-provider') FROM channels;")
                    == "t" and psql(f"SELECT count(*)=1 AND bool_and(model='{model}' AND enabled) "
                                   "FROM abilities WHERE channel_id=5501;") == "t",
                    "native channel or ability does not match the loopback fixture")
        gateway = start("gateway-process", "bash", LEGACY / "run.sh", "serve", a.gateway, a.seed, a.pg_bin, root)
        until(gateway, lambda: endpoint(56563, "api/readyz").get("success") is True, "owned gateway")
        if profile:
            mock = start("mock", sys.executable, native, "mock", "--protocol", a.protocol,
                         "--output", root / "mock.jsonl")
            until(mock, lambda: endpoint(profile["port"], "state").get("kind") ==
                  f"coreqa-native-{a.protocol}-v1", "owned native mock")
        else:
            mock = start("mock", sys.executable, HARNESS, "mock", "--output", root / "mock.jsonl",
                         "--delay-ms", "20", "--stream-seconds", "2")
            until(mock, lambda: endpoint(56564, "state").get("kind") == "coreqa-mock-v1", "owned mock")
        require(all(v == 0 for v in queue_sample().values()), "queue not empty before arrivals")
        script("status-snapshot.py", "--fixture", snapshot, "--output", root / "status-before.json")
        script("accounting-snapshot.py", "--pg-bin", a.pg_bin, "--output", root / "before.json")
        if profile:
            client = start("client", sys.executable, native, "load", "--protocol", a.protocol, "--fixture", snapshot,
                           "--output", root / "client.jsonl", "--rpm", str(a.rpm), "--seconds", str(a.seconds))
        else:
            client = start("client", sys.executable, HARNESS, "load", "--fixture", snapshot,
                           "--output", root / "client.jsonl", "--rpm", str(a.rpm), "--control-rpm", "60",
                           "--seconds", str(a.seconds), "--stream-seconds", "2", "--long-every", "10",
                           "--max-inflight", "256", "--max-schedule-lag-ms", "500", "--max-output-tokens", "16")
        end, next_sample = time.monotonic() + a.seconds + 90, time.monotonic() + 5
        samples = root / "pool-queue-samples.jsonl"
        while client.poll() is None:
            now = time.monotonic()
            require(now < end, "client exceeded arrival plus drain timeout")
            require(shutil.disk_usage(root).free >= GIB, "free disk fell below reserved 1 GiB")
            require(all(p.poll() is None for p in (postgres, redis_process, gateway, mock)), "campaign process exited early")
            if now >= next_sample:
                path = root / "sample-status.json"
                script("status-snapshot.py", "--fixture", snapshot, "--output", path)
                status = json_file(root, path.name)["data"]
                waits = psql("SELECT COALESCE(jsonb_agg(to_jsonb(q)), '[]'::jsonb) FROM "
                             "(SELECT state,wait_event_type,wait_event,count(*) FROM pg_stat_activity "
                             "WHERE datname='coreupgrade' AND pid<>pg_backend_pid() "
                             "GROUP BY state,wait_event_type,wait_event) q;")
                record = {k: status[k] for k in ("accounting", "display_logs", "main_pool", "log_pool", "queue")}
                record.update(ts_wall=time.time(), pg_waits=json.loads(waits))
                with samples.open("a") as f:
                    f.write(json.dumps(record, allow_nan=False) + "\n")
                next_sample += 5
            time.sleep(0.5)
        require(client.returncode == 0, "arrival driver failed")
        script("status-snapshot.py", "--fixture", snapshot, "--output", root / "status-after.json", "--wait-drain")
        script("accounting-snapshot.py", "--pg-bin", a.pg_bin, "--output", root / "after.json")
        final_queue = queue_sample()
        save(root, "redis-final.json", final_queue)
        require(all(v == 0 for v in final_queue.values()), "durable queue is nonempty after drain")
        if profile:
            save(root, "native-receipts.json", json.loads(psql(
                "SELECT COALESCE(jsonb_agg(to_jsonb(r) ORDER BY event_id), '[]'::jsonb) FROM "
                "(SELECT request_id,event_id,channel_id,model_name,prompt_tokens,completion_tokens,"
                "cache_read_tokens,cache_creation_tokens,adjustment FROM speed_billing_receipts "
                "WHERE user_id IN (5301,5302)) r;"
            )))
        report = check_evidence(root, a.rpm, a.seconds, a.protocol)
        for name in ("client.jsonl", "mock.jsonl"):
            original = root / name
            compressed = original.with_suffix(".jsonl.gz")
            with original.open("rb") as source, compressed.open("xb") as raw:
                with gzip.GzipFile(fileobj=raw, mode="wb", mtime=0) as archive:
                    shutil.copyfileobj(source, archive)
        share_names = ("client.jsonl.gz", "mock.jsonl.gz", "client.summary.json", "manifest.json",
                       "before.json", "after.json", "status-before.json", "status-after.json",
                       "before.receipts.csv.gz", "after.receipts.csv.gz", "redis-final.json", "pool-queue-samples.jsonl")
        if profile:
            share_names += ("native-receipts.json",)
        report["evidence_sha256"] = {name: digest(root / name) for name in share_names}
    except (ValueError, OSError, KeyError, IndexError, TypeError, subprocess.SubprocessError, KeyboardInterrupt) as ex:
        error = type(ex).__name__ + (": " + str(ex) if isinstance(ex, ValueError) else "")
    finally:
        shutdown = {name: stop(name, process) for name, process in reversed(children)}
        save(root, "shutdown.json", shutdown)
    if error is None and any(item["killed"] for item in shutdown.values()):
        error = "one or more campaign processes required forced termination"
    if error is None and shutdown.get("gateway-process", {}).get("exit") != 0:
        error = "gateway did not stop cleanly"
    if error is not None:
        save(root, "result.json", {"passed": False, "profile": phase, "error": error})
        raise ValueError(error)
    save(root, "result.json", report)
    print(f'{report["matched_receipts"]}/{report["planned"]} matched {a.protocol} requests; {root / "result.json"}')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("gateway", "seed", "go", "pg-bin", "redis-bin", "output"):
        parser.add_argument(f"--{name}", required=True, type=Path)
    parser.add_argument("--pg-lib", type=Path)
    parser.add_argument("--sha", required=True)
    parser.add_argument("--protocol", choices=("chat", *PROFILES), default="chat")
    parser.add_argument("--rpm", type=int, default=600)
    parser.add_argument("--seconds", type=int, default=60)
    a = parser.parse_args()
    for name in ("gateway", "seed", "go", "pg_bin", "redis_bin", "output", "pg_lib"):
        path = getattr(a, name)
        if path:
            if not path.is_absolute():
                parser.error(f"{name} must be an absolute path")
            setattr(a, name, path.resolve())
    if not (a.output.parent.is_dir() and not a.output.exists()
            and id_ok(a.sha, re.compile(r"[0-9a-f]{40}"))
            and 120 <= a.rpm <= 1200 and a.rpm % 60 == 0 and 30 <= a.seconds <= 120
            and not a.output.is_relative_to(REPO)):
        parser.error("use a new output path outside the repo, a full SHA, RPM 120–1200 (multiple of 60), 30–120s")
    os.umask(0o077)
    def interrupted(*_):
        raise KeyboardInterrupt
    signal.signal(signal.SIGTERM, interrupted)
    try:
        serve(a)
    except (OSError, ValueError, subprocess.SubprocessError) as ex:
        parser.exit(1, f"{type(ex).__name__}: {ex}\n")


if __name__ == "__main__":
    main()
