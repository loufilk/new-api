#!/usr/bin/env python3
"""Write a concrete owned campaign configuration for an already built candidate."""
import argparse
from pathlib import Path
import subprocess
import sys

from common import require, sha256, write_json


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("source-root", "candidate", "seed", "go", "runtime-root", "root", "output"):
        parser.add_argument("--" + name, type=Path, required=True)
    parser.add_argument("--profile", choices=("diagnostic", "steady", "step5000", "step10000"), default="diagnostic")
    parser.add_argument("--seconds", type=int)
    parser.add_argument("--stream-seconds", type=int, default=120)
    parser.add_argument("--headers-delay-seconds", type=float, default=0)
    parser.add_argument("--rpm", type=int)
    parser.add_argument("--lanes", type=int, default=64)
    parser.add_argument("--request-connections", type=int, default=16)
    parser.add_argument("--min-free-mib", type=int, default=512)
    parser.add_argument("--min-start-free-mib", type=int, default=3072)
    parser.add_argument("--compress-logs", action="store_true")
    parser.add_argument("--limits", type=Path)
    parser.add_argument("--drain-timeout-seconds", type=int, default=300)
    parser.add_argument("--projector", type=Path)
    parser.add_argument("--exporter", type=Path)
    parser.add_argument("--clickhouse", type=Path)
    parser.add_argument("--fault-service", choices=("gateway", "worker", "exporter", "clickhouse", "clickhouse_exporter"))
    parser.add_argument("--fault-at-seconds", type=int, default=120)
    parser.add_argument("--fault-duration-seconds", type=int, default=10)
    parser.add_argument("--graceful-termination", action="store_true")
    parser.add_argument("--acceptance", action="store_true")
    args = parser.parse_args()
    require(not args.output.exists() and not args.root.exists(), "new config and run directory required")
    require(args.min_free_mib >= 512 and args.min_start_free_mib >= max(3072, args.min_free_mib + 256),
            "reserve at least 512 MiB while running and 3 GiB before the 1 GiB WAL fixture starts")
    require(0 <= args.headers_delay_seconds <= 30, "upstream headers delay must be bounded at 0..30 seconds")
    require(180 <= args.drain_timeout_seconds <= 1800, "financial drain budget must be 180..1800 seconds")
    require(2 <= args.request_connections <= 64, "funded request connections must be 2..64")
    source, runtime = args.source_root.resolve(), args.runtime_root.resolve()
    limits = (args.limits or source / "ops/qa/funded-lanes/limits.example.json").resolve()
    defaults = {"diagnostic": (3000, 30), "steady": (3000, 1800), "step5000": (5000, 300), "step10000": (10000, 300)}
    rpm, seconds = defaults[args.profile]
    compress_logs = args.compress_logs or args.profile != "diagnostic"
    gateway_log = "{ROOT}/gateway.log.gz" if compress_logs else "{ROOT}/gateway.log"
    base = "{SOURCE_ROOT}/ops/qa/funded-lanes/"
    common = ["--infra", "{ROOT}/fixture-infra.private.json", "--candidate", "{CANDIDATE}"]
    config = {"schema": "funded-lanes-campaign-v1", "root": str(args.root.resolve()), "source_root": str(source),
        "candidate_binary": str(args.candidate.resolve()), "go_binary": str(args.go.resolve()),
        "component_binaries": {"seed": str(args.seed.resolve())},
        "exact_revision": subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=source, text=True).strip(),
        "acceptance": args.acceptance, "min_free_mib": args.min_free_mib,
        "min_start_free_mib": args.min_start_free_mib,
        "acceptance_limits": {"path": str(limits), "sha256": sha256(limits)},
        "infra": {"pg_bin_dir": str(runtime / "pg18/usr/lib/postgresql/18/bin"),
                  "pg_lib_dir": str(runtime / "pg18/usr/lib/x86_64-linux-gnu"),
                  "pg_share_dir": str(runtime / "pg18/usr/share/postgresql/18"),
                  "redis_bin": str(runtime / "redis-8.8.0/src/redis-server")},
        "profile": {"rpm": args.rpm if args.rpm is not None else rpm, "control_rpm": 60,
            "seconds": args.seconds if args.seconds is not None else seconds, "stream_seconds": args.stream_seconds,
            "headers_delay_seconds": args.headers_delay_seconds,
            "long_every": 10, "max_inflight": 4096, "max_schedule_lag_ms": 500},
        "setup": [{"argv": [sys.executable, base + "bootstrap.py", "setup", *common, "--seed", str(args.seed.resolve()),
            "--source-root", "{SOURCE_ROOT}", "--mock-origin", "http://127.0.0.1:{MOCK_PORT}",
            "--gateway-origin", "http://127.0.0.1:{GATEWAY_PORT}", "--lanes", str(args.lanes),
            "--request-connections", str(args.request_connections)], "timeout_seconds": 240},
            {"argv": [sys.executable, base + "bootstrap.py", "fund", *common], "timeout_seconds": args.lanes * 60 + 60}],
        "services": [
            {"name": "gateway", "argv": ["{CANDIDATE}", "--port", "{GATEWAY_PORT}", "--log-dir", ""],
             "env_file": "{ROOT}/runtime-env.private.json", "env": {"PORT": "{GATEWAY_PORT}"}, "candidate": True, "compress_log": compress_logs,
             "ready_url": "http://127.0.0.1:{GATEWAY_PORT}/api/readyz", "stop_timeout_seconds": 185},
            {"name": "worker", "argv": ["{CANDIDATE}", "--port", "{WORKER_PORT}", "--log-dir", ""],
             "env_file": "{ROOT}/runtime-env.private.json", "env": {"PORT": "{WORKER_PORT}", "NEWAPI_PROCESS_ROLE": "worker", "NODE_NAME": "fundedqa-worker"},
             "candidate": True, "compress_log": compress_logs, "ready_url": "http://127.0.0.1:{WORKER_PORT}/api/readyz", "stop_timeout_seconds": 185}],
        "quiesce_before_export": ["gateway", "worker", "projector", "exporter"],
        "drain": [{"argv": [sys.executable, base + "drain.py", "--infra", "{ROOT}/fixture-infra.private.json",
            "--timeout-seconds", str(args.drain_timeout_seconds)], "timeout_seconds": args.drain_timeout_seconds + 10},
            {"argv": [sys.executable, base + "bootstrap.py", "close", *common], "timeout_seconds": args.lanes * 60 + 60}],
        "export": [{"argv": [sys.executable, base + "export.py", "--infra", "{ROOT}/fixture-infra.private.json", "--output", "{ROOT}/financial", "--phase", "after"], "timeout_seconds": 100},
            {"argv": [sys.executable, base + "extract_traces.py", "--root", "{ROOT}", "--log", gateway_log], "timeout_seconds": 60}]}
    analytics = (args.projector, args.exporter, args.clickhouse)
    require(not any(analytics) or all(analytics), "analytical profile needs all three actual binaries")
    if all(analytics):
        config["component_binaries"].update(projector=str(args.projector.resolve()), exporter=str(args.exporter.resolve()))
        config["setup"].append({"argv": [sys.executable, base + "analytics.py", "prepare", "--infra", "{ROOT}/fixture-infra.private.json",
            "--source-root", "{SOURCE_ROOT}", "--port", "{CLICKHOUSE_PORT}"], "timeout_seconds": 90})
        config["services"] = [
            {"name": "clickhouse", "argv": [str(args.clickhouse.resolve()), "server", "--config-file", "{ROOT}/analytics/config.xml"],
             "env": {"CLICKHOUSE_WATCHDOG_ENABLE": "0"},
             "ready_command": {"argv": [sys.executable, base + "analytics.py", "ready", "--root", "{ROOT}"], "timeout_seconds": 55},
             "after_start": [{"argv": [sys.executable, base + "analytics.py", "initialize", "--root", "{ROOT}", "--source-root", "{SOURCE_ROOT}"], "timeout_seconds": 60}]},
            {"name": "projector", "component": "projector", "argv": [str(args.projector.resolve()), "-mode", "worker", "-batch", "128", "-poll-interval", "100ms"],
             "env_file": "{ROOT}/analytics/projector-env.private.json"},
            {"name": "exporter", "component": "exporter", "argv": [str(args.exporter.resolve()), "-mode", "worker", "-batch", "128", "-sink", "fundedqa", "-ch-transport", "pinned-qualification"],
             "env_file": "{ROOT}/analytics/exporter-env.private.json"}, *config["services"]]
        config["drain"][0]["argv"].append("--analytics")
        config["export"].append({"argv": [sys.executable, base + "analytics.py", "export", "--root", "{ROOT}"], "timeout_seconds": 120})
    if args.fault_service:
        targets = {"clickhouse", "exporter"} if args.fault_service == "clickhouse_exporter" else {args.fault_service}
        require(targets <= {service["name"] for service in config["services"]}, "fault target is not an owned campaign service")
        config["fault"] = {"service": args.fault_service, "at_seconds": args.fault_at_seconds, "duration_seconds": args.fault_duration_seconds}
    if args.graceful_termination:
        require(args.profile == "diagnostic" and args.stream_seconds == 120 and not args.fault_service,
                "graceful shutdown requires a separate diagnostic with actual 120-second SSE streams")
        config["graceful"] = {"service": "gateway", "after_arrivals_seconds": 1, "deadline_seconds": 180}
        next(service for service in config["services"] if service["name"] == "gateway")["stop_timeout_seconds"] = 180
    write_json(args.output, config)
    print(str(args.output))


if __name__ == "__main__":
    main()
