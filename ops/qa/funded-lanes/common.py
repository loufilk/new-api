"""Bounded evidence and identity helpers for the disposable funded-lane fixture."""
import gzip
import hashlib
import json
import math
import os
from pathlib import Path
import re
import shutil
import socket
import time
from urllib.parse import urlsplit

SCHEMA = "funded-lanes-fixture-v1"
FORBIDDEN_PORTS = {55470, *range(56561, 56571)}
MARKER = re.compile(r"fundedqa:([0-9a-f]{12}):([0-9a-f]{12}):(hot|control):(long|short):([0-9]+)")
ATTEMPT = re.compile(r"chatcmpl-fundedlane-[0-9a-f]{32}")
REQUEST = re.compile(r"[A-Za-z0-9_-]{1,64}")


def require(condition, message):
    if not condition:
        raise ValueError(message)


def strict_json(raw):
    def unique(pairs):
        value = {}
        for key, item in pairs:
            require(key not in value, "duplicate JSON member: " + key)
            value[key] = item
        return value
    def bad_constant(value):
        raise ValueError("non-finite JSON number: " + value)
    return json.loads(raw, object_pairs_hook=unique, parse_constant=bad_constant)


def read_json(path):
    return strict_json(Path(path).read_text())


def write_json(path, value):
    path = Path(path)
    temporary = path.with_name(path.name + ".tmp")
    with temporary.open("w") as output:
        os.chmod(temporary, 0o600)
        json.dump(value, output, sort_keys=True, indent=2, allow_nan=False)
        output.write("\n")
    temporary.replace(path)


def sha256(path):
    result = hashlib.sha256()
    with Path(path).open("rb") as source:
        for chunk in iter(lambda: source.read(1024 * 1024), b""):
            result.update(chunk)
    return result.hexdigest()


def open_rows(path, mode="rt"):
    path = Path(path)
    return gzip.open(path, mode, encoding="utf-8", compresslevel=1) if path.suffix == ".gz" else path.open(mode, encoding="utf-8")


def read_rows(path, maximum=600_000):
    with open_rows(path) as source:
        for number, line in enumerate(source, 1):
            require(number <= maximum, "evidence exceeds declared row budget")
            require(len(line) <= 131072, "oversized evidence row")
            if line.strip():
                row = strict_json(line)
                require(isinstance(row, dict), "evidence row must be an object")
                yield row


def evidence_minimum_mib():
    value = int(os.environ.get("FUNDED_QA_MIN_FREE_MIB", "1024"))
    require(value >= 512, "evidence reserve must retain at least 512 MiB")
    return value


class EvidenceWriter:
    def __init__(self, path, min_free_bytes=None, max_rows=600_000):
        self.path = Path(path)
        require(not self.path.exists(), "refusing to overwrite evidence: " + str(path))
        self.file = open_rows(self.path, "wt")
        os.chmod(self.path, 0o600)
        self.count, self.minimum, self.maximum = 0, (
            evidence_minimum_mib() * 1024 ** 2 if min_free_bytes is None else min_free_bytes), max_rows

    def emit(self, row):
        require(self.count < self.maximum, "evidence row budget exhausted")
        if self.count % 256 == 0:
            require(shutil.disk_usage(self.path.parent).free >= self.minimum,
                    "evidence stopped at reserved free-disk threshold")
            self.file.flush()
        self.file.write(json.dumps(row, separators=(",", ":"), allow_nan=False) + "\n")
        self.count += 1

    def close(self):
        self.file.close()


def distribution(values):
    values = sorted(values)
    return {"samples": len(values), **{name: values[math.ceil(len(values) * q) - 1] if values else None
            for name, q in (("p50", .5), ("p95", .95), ("p99", .99), ("max", 1.0))}}


def valid_number(value, minimum=0):
    return type(value) in (int, float) and math.isfinite(value) and value >= minimum


def loopback_url(value):
    url = urlsplit(value)
    require(url.scheme == "http" and url.hostname == "127.0.0.1" and url.port is not None,
            "owned fixture requires an explicit HTTP 127.0.0.1 port")
    require(url.username is None and url.password is None and url.path in ("", "/")
            and not url.query and not url.fragment, "invalid fixture base URL")
    require(url.port not in FORBIDDEN_PORTS, "port belongs to the previous isolated workspace")
    return url.port


def fixture_contract(path):
    fixture = read_json(path)
    require(fixture.get("schema") == SCHEMA and fixture.get("synthetic_only") is True,
            "funded-lane synthetic fixture contract required")
    require(re.fullmatch(r"[0-9a-f]{12}", fixture.get("fixture_id", "")) is not None,
            "invalid fixture ID")
    require(loopback_url(fixture["base_url"]) != loopback_url(fixture["mock_url"]),
            "gateway and upstream must be separate owned endpoints")
    for who in ("hot", "control"):
        key = fixture["keys"][who]
        require(type(key["user_id"]) is int and key["user_id"] > 0 and
                type(key["token_id"]) is int and key["token_id"] > 0 and
                isinstance(key["key"], str) and key["key"].startswith("sk-"),
                "invalid synthetic original account/Key identity")
    require(fixture["keys"]["hot"]["user_id"] != fixture["keys"]["control"]["user_id"],
            "control account must be independent")
    return fixture


def reserve_port(port=0):
    require(type(port) is int and 0 <= port <= 65535 and port not in FORBIDDEN_PORTS,
            "invalid or previously owned port")
    listener = socket.socket()
    listener.bind(("127.0.0.1", port))
    actual = listener.getsockname()[1]
    if actual in FORBIDDEN_PORTS:
        listener.close()
        return reserve_port()
    return listener, actual


def argv_fingerprint(argv):
    require(isinstance(argv, (list, tuple)) and argv and isinstance(argv[0], str) and argv[0]
            and all(isinstance(value, str) and "\0" not in value for value in argv),
            "invalid original process arguments")
    return hashlib.sha256(b"\0".join(os.fsencode(value) for value in argv) + b"\0").hexdigest()


def process_identity(pid):
    require(type(pid) is int and pid > 1, "invalid owned process PID")
    proc = Path("/proc") / str(pid)
    stat = (proc / "stat").read_text().rsplit(")", 1)[1].split()
    command = (proc / "cmdline").read_bytes()
    return {"pid": pid, "start_ticks": int(stat[19]),
            "exe": os.path.realpath(proc / "exe"),
            "cmdline_sha256": hashlib.sha256(command).hexdigest(), "cmdline_bytes": len(command)}


def verify_process(record):
    actual = process_identity(record["pid"])
    # Redis changes its process title after startup. PID/start ticks/executable
    # remain the ownership fence; the command line hash is retained as evidence.
    require(all(actual[key] == record[key] for key in ("pid", "start_ticks", "exe")),
            "owned process identity changed; refusing signal")
    return actual


def validate_service_identity(record, actual):
    """Qualify a campaign service's command without changing generic child ownership."""
    require(isinstance(actual, dict), "owned service command observation is missing")
    require(all(actual.get(key) == record.get(key) for key in ("pid", "start_ticks", "exe")),
            "owned service identity changed")
    require(type(actual.get("cmdline_bytes")) is int and actual["cmdline_bytes"] > 0,
            "owned service command line is empty")
    expected = record.get("spawn_argv_sha256")
    require(isinstance(expected, str) and re.fullmatch("[0-9a-f]{64}", expected)
            and actual.get("cmdline_sha256") == expected,
            "owned service command differs from its original spawn arguments")


def wait_until(predicate, seconds=15):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        try:
            if predicate():
                return
        except (OSError, ValueError, ConnectionError):
            pass
        time.sleep(.1)
    raise TimeoutError("owned fixture did not become ready before deadline")
