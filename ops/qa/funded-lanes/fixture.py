#!/usr/bin/env python3
"""Start/stop fresh loopback PostgreSQL and Redis; never reuse another run's state."""
import argparse
import datetime
import os
from pathlib import Path
import secrets
import shutil
import signal
import socket
import subprocess
import time

from common import (SCHEMA, process_identity, read_json, require, reserve_port,
                    strict_json, verify_process, wait_until, write_json)


def command(argv, env, timeout=30):
    result = subprocess.run([str(x) for x in argv], env=env, text=True,
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=timeout)
    require(result.returncode == 0, "fixture command failed: " + result.stderr[-2000:])
    return result.stdout.strip()


def redis_ping(port, password):
    def resp(*args):
        return ("*" + str(len(args)) + "\r\n" + "".join(
            "$" + str(len(item)) + "\r\n" + item + "\r\n" for item in args)).encode()
    with socket.create_connection(("127.0.0.1", port), timeout=1) as connection:
        connection.sendall(resp("AUTH", password) + resp("PING"))
        result = b""
        while result.count(b"\r\n") < 2:
            result += connection.recv(128)
        return result == b"+OK\r\n+PONG\r\n"


def start(args):
    root = args.root.resolve()
    require(not root.exists(), "fixture root must be new; choose a fresh run directory")
    require(args.min_free_mib >= 3072, "1 GiB WAL fixtures require at least 3 GiB free before startup")
    start_free_bytes = shutil.disk_usage(root.parent).free
    require(start_free_bytes >= args.min_free_mib * 1024 ** 2,
            "insufficient free disk for an isolated fixture")
    for path in (args.pg_bin_dir / "initdb", args.pg_bin_dir / "postgres", args.redis_bin):
        require(path.is_absolute() and path.is_file(), "absolute executable path required")
    env = {**os.environ, "LD_LIBRARY_PATH": str(args.pg_lib_dir), "PGCONNECT_TIMEOUT": "3"}
    pg_version = command([args.pg_bin_dir / "postgres", "--version"], env)
    redis_version = command([args.redis_bin, "--version"], env)
    require("PostgreSQL) 18.6" in pg_version, "fixture requires PostgreSQL 18.6")
    require("v=8.8.0 " in redis_version + " ", "fixture requires Redis 8.8.0")
    root.mkdir(mode=0o700)
    (root / "sockets").mkdir(mode=0o700)
    (root / "redis").mkdir(mode=0o700)
    pg_password, redis_password = secrets.token_hex(24), secrets.token_hex(24)
    pwfile = root / "initdb-password.private"
    pwfile.write_text(pg_password + "\n")
    pwfile.chmod(0o600)
    ports = {name: reserve_port(getattr(args, name + "_port")) for name in ("pg", "redis")}
    services = {}
    manifest = {"schema": SCHEMA, "fixture_id": secrets.token_hex(6), "synthetic_only": True,
                "root": str(root), "created_at": datetime.datetime.now(datetime.timezone.utc).isoformat(),
                "disk_budget": {"minimum_start_free_mib": args.min_free_mib,
                                "observed_start_free_bytes": start_free_bytes, "postgres_max_wal_mib": 1024},
                "services": services, "versions": {"postgres": pg_version, "redis": redis_version},
                "pg_bin_dir": str(args.pg_bin_dir), "pg_lib_dir": str(args.pg_lib_dir),
                "pg_dsn": f"postgres://qa:{pg_password}@127.0.0.1:{ports['pg'][1]}/funded_lanes?sslmode=disable",
                "redis_url": f"redis://:{redis_password}@127.0.0.1:{ports['redis'][1]}/0"}
    try:
        command([args.pg_bin_dir / "initdb", "-D", root / "pg", "-L", args.pg_share_dir,
                 "-U", "qa", "--auth-local=trust", "--auth-host=scram-sha-256", "--pwfile", pwfile,
                 "--encoding=UTF8", "--locale=C"], env)
        pwfile.unlink()
        pg_config = "\n".join(("listen_addresses = '127.0.0.1'", f"port = {ports['pg'][1]}",
            "unix_socket_directories = ''", "timezone = 'UTC'", "log_timezone = 'UTC'",
            "shared_buffers = '128MB'", "max_connections = 192", "fsync = on", "full_page_writes = on",
            "synchronous_commit = on", "max_wal_size = '1GB'", "min_wal_size = '32MB'",
            "log_min_messages = warning", "log_min_error_statement = error", "log_statement = 'none'",
            "track_io_timing = on", "track_wal_io_timing = on", "log_checkpoints = on",
            "log_lock_waits = on", "deadlock_timeout = '200ms'", ""))
        with (root / "pg" / "postgresql.conf").open("a") as output:
            output.write(pg_config)
        ports["pg"][0].close()
        command([args.pg_bin_dir / "pg_ctl", "-D", root / "pg", "-l", root / "postgres.log",
                 "-w", "-t", "20", "start"], env)
        pid = int((root / "pg" / "postmaster.pid").read_text().splitlines()[0])
        services["postgres"] = {**process_identity(pid), "port": ports["pg"][1]}
        sql_env = {**env, "PGPASSWORD": pg_password}
        connect = ["-h", "127.0.0.1", "-p", str(ports["pg"][1]), "-U", "qa"]
        command([args.pg_bin_dir / "createdb", *connect, "funded_lanes"], sql_env)
        identity = command([args.pg_bin_dir / "psql", *connect, "-d", "funded_lanes", "-XqAt",
                            "-v", "ON_ERROR_STOP=1", "-c",
                            "SELECT system_identifier||':'||(SELECT oid FROM pg_database WHERE datname=current_database()) FROM pg_control_system()"], sql_env)
        manifest["pg_identity"] = dict(zip(("system_identifier", "database_oid"), identity.split(":")))
        settings = command([args.pg_bin_dir / "psql", *connect, "-d", "funded_lanes", "-XqAt", "-v", "ON_ERROR_STOP=1", "-c",
            "SELECT json_object_agg(name,setting) FROM pg_settings WHERE name IN "
            "('server_version','fsync','full_page_writes','synchronous_commit','max_wal_size','min_wal_size',"
            "'shared_buffers','max_connections','track_io_timing','track_wal_io_timing','checkpoint_timeout',"
            "'checkpoint_completion_target','wal_compression','wal_buffers','log_checkpoints','TimeZone')"], sql_env)
        manifest["postgres_settings"] = strict_json(settings)
        require(all(manifest["postgres_settings"][name] == "on" for name in ("fsync", "full_page_writes", "synchronous_commit")),
                "actual PostgreSQL durability settings differ from the declared fixture")
        require(manifest["postgres_settings"]["max_wal_size"] == "1024"
                and manifest["postgres_settings"]["shared_buffers"] == "16384"
                and manifest["postgres_settings"]["max_connections"] == "192",
                "actual PostgreSQL WAL/buffer/connection budgets differ from the declared fixture")
        setting_units = command([args.pg_bin_dir / "psql", *connect, "-d", "funded_lanes", "-XqAt", "-v", "ON_ERROR_STOP=1", "-c",
            "SELECT json_object_agg(name,unit) FROM pg_settings WHERE name IN "
            "('max_wal_size','min_wal_size','shared_buffers','checkpoint_timeout','wal_buffers')"], sql_env)
        manifest["postgres_setting_units"] = strict_json(setting_units)
        redis_config = root / "redis.conf"
        redis_config.write_text("\n".join(("bind 127.0.0.1", "protected-mode yes", f"port {ports['redis'][1]}",
            "daemonize no", "save \"\"", "appendonly yes", "appendfsync everysec", "maxmemory 128mb",
            "maxmemory-policy noeviction", f"requirepass {redis_password}", f'dir "{root / "redis"}"',
            f'logfile "{root / "redis.log"}"', "loglevel warning", "")))
        redis_config.chmod(0o600)
        ports["redis"][0].close()
        with (root / "redis.stderr.log").open("ab") as output:
            child = subprocess.Popen([str(args.redis_bin), str(redis_config)], cwd=root, env=env,
                                     stdin=subprocess.DEVNULL, stdout=output, stderr=subprocess.STDOUT,
                                     start_new_session=True)
        services["redis"] = {**process_identity(child.pid), "port": ports["redis"][1]}
        wait_until(lambda: child.poll() is None and redis_ping(ports["redis"][1], redis_password))
        write_json(root / "fixture-infra.private.json", manifest)
        return manifest
    except BaseException:
        write_json(root / "fixture-infra.private.json", manifest)
        stop_manifest(manifest)
        raise
    finally:
        for listener, _ in ports.values():
            listener.close()
        if pwfile.exists():
            pwfile.unlink()


def stop_manifest(manifest):
    require(manifest.get("schema") == SCHEMA and manifest.get("synthetic_only") is True,
            "owned disposable fixture manifest required")
    root = Path(manifest["root"]).resolve()
    for name in ("redis", "postgres"):
        record = manifest.get("services", {}).get(name)
        if not record or record.get("stopped_at"):
            continue
        try:
            verify_process(record)
        except FileNotFoundError:
            record["stopped_at"] = time.time()
            continue
        if name == "postgres":
            env = {**os.environ, "LD_LIBRARY_PATH": manifest["pg_lib_dir"]}
            require(str(root / "pg") in Path(f"/proc/{record['pid']}/cmdline").read_bytes().decode(),
                    "PostgreSQL data directory does not match owned fixture")
            command([Path(manifest["pg_bin_dir"]) / "pg_ctl", "-D", root / "pg", "-m", "fast",
                     "-w", "-t", "20", "stop"], env)
        else:
            os.kill(record["pid"], signal.SIGTERM)
            def stopped():
                proc = Path(f"/proc/{record['pid']}/stat")
                return not proc.exists() or proc.read_text().rsplit(")", 1)[1].split()[0] == "Z"
            wait_until(stopped, 20)
        record["stopped_at"] = time.time()
    write_json(root / "fixture-infra.private.json", manifest)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    create = sub.add_parser("start")
    create.add_argument("--root", type=Path, required=True)
    for name in ("pg-bin-dir", "pg-lib-dir", "pg-share-dir", "redis-bin"):
        create.add_argument("--" + name, type=Path, required=True)
    for name in ("pg", "redis"):
        create.add_argument("--" + name + "-port", type=int, default=0)
    create.add_argument("--min-free-mib", type=int, default=3072)
    end = sub.add_parser("stop")
    end.add_argument("--manifest", type=Path, required=True)
    args = parser.parse_args()
    if args.command == "start":
        manifest = start(args)
        print(str(Path(manifest["root"]) / "fixture-infra.private.json"))
    else:
        stop_manifest(read_json(args.manifest))


if __name__ == "__main__":
    main()
