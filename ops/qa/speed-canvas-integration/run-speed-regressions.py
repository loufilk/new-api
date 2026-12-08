#!/usr/bin/env python3
"""Focused 128k admission/accounting checks on owned PostgreSQL 18.6/Redis.

This runner uses separate ports and data directories from the UI supervisor.
Each invocation keeps source identity, commands, JSON test events and cleanup
evidence; an existing attempt is never overwritten.
"""

import argparse
import hashlib
import json
import os
import signal
import socket
import subprocess
import sys
import time
from pathlib import Path


QA = Path(__file__).resolve().parent
REPO = QA.parents[2]
TOOLCHAIN = REPO.parent / "runtime"
TASK_RUNTIME = Path("/workspace/scratch/7d6b6c3a08e2/runtime")
PG = TOOLCHAIN / "postgresql-18.6/bin"
REDIS = TOOLCHAIN / "sources/redis-8.8.0/src"
GO = TOOLCHAIN / "go/bin/go"
PG_PORT, REDIS_PORT = 56661, 56662
SUITES = (
    ("common-config", "./common", "^TestSpeedBillingConfigurationValidatesRecoveryInStrictMode$"),
    ("output-estimate", "./relay/helper", "^TestSpeedOutputEstimateDoesNotChangeProviderCap$"),
    ("service-session-task", "./service", "^TestSpeed(Session|Realtime|Task|Midjourney)"),
    ("model-accounting-admission-startup", "./model", "^TestSpeedBilling(Postgres|Redis|Usage|SchemaReadiness)"),
)


def save(path, value):
    temporary = path.with_suffix(path.suffix + ".tmp")
    temporary.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n")
    temporary.replace(path)


def test_counts(path):
    passed, failed, skipped = [], [], []
    elapsed = None
    for line in path.read_text().splitlines():
        if not line.startswith("{"):
            continue
        event = json.loads(line)
        test = event.get("Test")
        action = event.get("Action")
        if test and action == "pass":
            passed.append(test)
        elif test and action == "fail":
            failed.append(test)
        elif test and action == "skip":
            skipped.append(test)
        elif not test and action in ("pass", "fail"):
            elapsed = event.get("Elapsed")
    return {"top_level_passed": sum("/" not in name for name in passed),
            "leaf_passed": sum(not any(other.startswith(name + "/") for other in passed) for name in passed),
            "pass_markers": len(passed), "failed": failed, "skipped": skipped,
            "package_seconds": elapsed, "passed_tests": passed}


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--attempt", type=int, default=1)
    args = parser.parse_args()
    if args.attempt < 1:
        raise SystemExit("A positive fresh attempt is required")
    output = QA / "results/speed" / ("attempt-" + str(args.attempt))
    state = TASK_RUNTIME / ("speed-regression-20261208-" + str(args.attempt))
    if output.exists() or state.exists():
        raise SystemExit("Choose a new attempt; prior evidence is preserved")
    for port in (PG_PORT, REDIS_PORT):
        with socket.socket() as listener:
            listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            listener.bind(("127.0.0.1", port))
    output.mkdir(parents=True)
    state.mkdir(mode=0o700)
    (state / "owner").write_text("speed-canvas-regression-v1\n")
    for name in ("redis", "tmp"):
        (state / name).mkdir()
    environment = {key: value for key, value in os.environ.items() if not key.startswith("PG")}
    environment.update({
        "GOMAXPROCS": "1", "GOGC": "30", "GOMEMLIMIT": "512MiB",
        "GOCACHE": str(TASK_RUNTIME / "go-build-cache"), "GOTMPDIR": str(state / "tmp"),
        "TMPDIR": str(state / "tmp"), "PGCONNECT_TIMEOUT": "3",
        "PGPASSFILE": "/dev/null", "PGSERVICEFILE": "/dev/null",
        "TEST_MODEL_POSTGRES_DSN": f"postgres://qa@127.0.0.1:{PG_PORT}/speed_model?sslmode=disable",
        "TEST_SERVICE_POSTGRES_DSN": f"postgres://qa@127.0.0.1:{PG_PORT}/speed_service?sslmode=disable",
        "TEST_POSTGRES_DSN": f"postgres://qa@127.0.0.1:{PG_PORT}/speed_service?sslmode=disable",
        "TEST_REDIS_DSN": f"redis://127.0.0.1:{REDIS_PORT}/1",
        "TEST_AUTH_REDIS_DSN": f"redis://127.0.0.1:{REDIS_PORT}/2",
        "TEST_SECURITY_DIALECT": "postgres", "TEST_TASK_DB_DIALECT": "postgres",
    })
    summary = {"status": "running", "started_unix": int(time.time()), "suites": [],
               "postgres_port": PG_PORT, "redis_port": REDIS_PORT, "fixture_dir": str(state),
               "ui_fixture_shared": False, "production_load_test": False,
               "gomaxprocs": 1, "go_parallel_packages": 1, "gomemlimit": "512MiB",
               "runner_sha256": hashlib.sha256(Path(__file__).read_bytes()).hexdigest()}
    for field, command in (("source_commit", ["git", "rev-parse", "HEAD"]),
                           ("source_tree", ["git", "rev-parse", "HEAD^{tree}"]),
                           ("source_changes", ["git", "status", "--short"])):
        summary[field] = subprocess.check_output(command, cwd=REPO, text=True).strip()
    (output / "source.patch").write_bytes(subprocess.check_output(["git", "diff", "--", "common", "model", "service", "relay/helper"], cwd=REPO))
    source_files = sorted({*REPO.glob("common/speed_billing*.go"), *REPO.glob("model/speed*.go"),
                           *REPO.glob("service/speed*.go"), *REPO.glob("relay/helper/speed*.go"), REPO / "relay/helper/price.go"})
    save(output / "tested-source-sha256.json", [{"path": str(path.relative_to(REPO)), "sha256": hashlib.sha256(path.read_bytes()).hexdigest()} for path in source_files])
    save(output / "summary.json", summary)

    def run(label, command, timeout=60):
        with (output / (label + ".log")).open("wb") as log:
            result = subprocess.run([str(part) for part in command], cwd=state, env=environment,
                                    stdout=log, stderr=subprocess.STDOUT, timeout=timeout)
        if result.returncode:
            raise RuntimeError(label + " failed; see its retained log")

    pg_started = redis_started = False
    try:
        version = subprocess.check_output([str(PG / "postgres"), "--version"], text=True, timeout=30).strip()
        if version != "postgres (PostgreSQL) 18.6":
            raise RuntimeError("The required PostgreSQL 18.6 binary was not found")
        summary["go_version"] = subprocess.check_output([str(GO), "version"], text=True, timeout=30).strip()
        summary["postgres_version"] = version
        summary["redis_version"] = subprocess.check_output([str(REDIS / "redis-server"), "--version"], text=True, timeout=30).strip()
        run("initdb", [PG / "initdb", "-D", state / "pgdata", "-U", "qa", "-A", "trust", "--no-locale", "--encoding=UTF8"])
        run("postgres-start", [PG / "pg_ctl", "-D", state / "pgdata", "-l", state / "postgres.log", "-o",
                               f"-p {PG_PORT} -h 127.0.0.1 -c unix_socket_directories= -c max_connections=100 -c shared_buffers=128MB -c fsync=on -c synchronous_commit=on -c full_page_writes=on",
                               "-w", "-t", "30", "start"])
        pg_started = True
        run("redis-start", [REDIS / "redis-server", "--port", REDIS_PORT, "--bind", "127.0.0.1", "--protected-mode", "yes",
                            "--appendonly", "yes", "--appendfsync", "everysec", "--dir", state / "redis", "--daemonize", "yes",
                            "--pidfile", state / "redis.pid", "--logfile", state / "redis.log"])
        redis_started = True
        for database in ("speed_model", "speed_service"):
            run("create-" + database, [PG / "createdb", "-h", "127.0.0.1", "-p", PG_PORT, "-U", "qa", database])
        run("dependency-settings", [PG / "psql", f"postgres://qa@127.0.0.1:{PG_PORT}/postgres?sslmode=disable", "-XqAt", "-v", "ON_ERROR_STOP=1",
                                    "-c", "SHOW server_version; SHOW fsync; SHOW synchronous_commit; SHOW full_page_writes;"])
        for label, package, pattern in SUITES:
            command = [str(GO), "test", "-p", "1", "-tags", "api_only", "-count=1", "-json", "-timeout=180s", "-run", pattern, package]
            with (output / "commands.txt").open("a") as log:
                log.write("GOMAXPROCS=1 GOMEMLIMIT=512MiB go test -p 1 -tags api_only -count=1 -json -timeout=180s -run '" + pattern + "' " + package + "\n")
            print("Running " + label, flush=True)
            with (output / (label + ".jsonl")).open("wb") as events, (output / (label + "-build.log")).open("wb") as errors:
                process = subprocess.run(command, cwd=REPO, env=environment, stdout=events, stderr=errors, timeout=600)
            result = {"name": label, "package": package, "pattern": pattern, "exit_code": process.returncode,
                      **test_counts(output / (label + ".jsonl"))}
            summary["suites"].append(result)
            save(output / "summary.json", summary)
            print(json.dumps({key: result[key] for key in ("name", "exit_code", "top_level_passed", "leaf_passed", "failed", "skipped")}), flush=True)
            if process.returncode or result["failed"] or result["skipped"] or not result["top_level_passed"]:
                raise RuntimeError(label + " did not pass every selected test")
        summary["status"] = "passed"
    except KeyboardInterrupt:
        summary["status"] = "interrupted"
        summary["interruption"] = "Operator requested resource coordination; incomplete suites are not a product verdict"
    except Exception as error:
        summary["status"] = "failed"
        summary["failure"] = str(error)
    finally:
        summary["cleanup"] = {}
        if redis_started:
            try:
                info = subprocess.check_output([str(REDIS / "redis-cli"), "-h", "127.0.0.1", "-p", str(REDIS_PORT), "--raw", "info", "server"], text=True, timeout=5)
                pid = (state / "redis.pid").read_text().strip()
                if "process_id:" + pid not in info.splitlines():
                    raise RuntimeError("Redis PID is not owned by this attempt")
                run("redis-stop", [REDIS / "redis-cli", "-h", "127.0.0.1", "-p", REDIS_PORT, "shutdown", "save"])
                summary["cleanup"]["redis"] = "stopped"
            except Exception as error:
                summary["cleanup"]["redis"] = str(error)
                summary["status"] = "failed"
        if pg_started:
            try:
                run("postgres-stop", [PG / "pg_ctl", "-D", state / "pgdata", "-m", "fast", "-w", "-t", "30", "stop"])
                summary["cleanup"]["postgres"] = "stopped"
            except Exception as error:
                summary["cleanup"]["postgres"] = str(error)
                summary["status"] = "failed"
        summary["duration_seconds"] = round(time.time() - summary["started_unix"], 3)
        for name in ("top_level_passed", "leaf_passed", "pass_markers"):
            summary[name] = sum(result[name] for result in summary["suites"])
        save(output / "summary.json", summary)
    print(json.dumps({key: summary.get(key) for key in ("status", "failure", "top_level_passed", "leaf_passed", "pass_markers", "duration_seconds", "cleanup")}), flush=True)
    return 0 if summary["status"] == "passed" else 1


def stop_requested(_signum, _frame):
    raise KeyboardInterrupt


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, stop_requested)
    sys.exit(main())
