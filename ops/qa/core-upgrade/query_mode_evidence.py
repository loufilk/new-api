#!/usr/bin/env python3
"""Bind opt-in native query transport to the actual owned application process."""
import argparse
import hashlib
import json
import os
import pathlib
import re
import time

ENVIRONMENT_KEY = "BILLING_ACCOUNT_ADMISSION_QUERY_MODE"
QA_ENVIRONMENT_KEY = "QA_ACCOUNT_ADMISSION_QUERY_MODE"
CACHE_MODE = "pgx-cache-v1"
MARKER = re.compile(r"(?:^|\s)billing_account_admission_query_mode=(\S+)\s*$")


def configured_mode(environment=None):
    raw = (os.environ if environment is None else environment).get(QA_ENVIRONMENT_KEY, "")
    if raw not in ("", CACHE_MODE):
        raise ValueError("unknown native account-admission query mode")
    return raw or "simple"


def startup_confirmations(text):
    return [line for line in text.splitlines() if MARKER.search(line)]


def verify_mode(proof, expected_mode, expected_binary_sha256, startup_log=None, expected_role=None,
                expected_pid=None, startup_log_is_fragment=False):
    if expected_mode not in ("simple", CACHE_MODE):
        raise ValueError("unknown independently expected query mode")
    if (type(proof) is not dict or type(expected_binary_sha256) is not str
            or not re.fullmatch(r"[0-9a-f]{64}", expected_binary_sha256)
            or proof.get("schema") != "coreqa-native-query-mode-v1"
            or proof.get("mode") != expected_mode
            or proof.get("process_environment_value") != ("" if expected_mode == "simple" else expected_mode)
            or proof.get("binary_sha256") != expected_binary_sha256
            or type(proof.get("pid")) is not int or proof["pid"] <= 0):
        raise ValueError("actual native query mode or executable differs from the selected candidate")
    if expected_role is not None and proof.get("role") != expected_role:
        raise ValueError("native query witness belongs to a different process role")
    if expected_pid is not None and (type(expected_pid) is not int or expected_pid <= 0 or proof["pid"] != expected_pid):
        raise ValueError("native query witness belongs to a different application process")
    start, end = proof.get("log_start_offset"), proof.get("log_end_offset")
    if (type(start) is not int or type(end) is not int or start < 0 or end < start
            or type(proof.get("startup_segment_sha256")) is not str
            or not re.fullmatch(r"[0-9a-f]{64}", proof["startup_segment_sha256"])
            or type(startup_log) is not bytes):
        raise ValueError("missing raw startup byte range or digest")
    if startup_log_is_fragment:
        if len(startup_log) != end - start:
            raise ValueError("startup fragment differs from its captured byte range")
        segment = startup_log
    else:
        if end > len(startup_log):
            raise ValueError("startup byte range is outside the raw application log")
        segment = startup_log[start:end]
    if hashlib.sha256(segment).hexdigest() != proof["startup_segment_sha256"]:
        raise ValueError("startup byte range differs from its captured digest")
    confirmations = proof.get("startup_confirmations")
    if type(confirmations) is not list or any(type(line) is not str for line in confirmations):
        raise ValueError("missing native query startup confirmation evidence")
    modes = [MARKER.search(line).group(1) if MARKER.search(line) else None for line in confirmations]
    if any(mode != expected_mode for mode in modes) or (expected_mode == CACHE_MODE and not modes):
        raise ValueError("native query mode lacks successful application initialization")
    actual = startup_confirmations(segment.decode("utf-8"))
    if confirmations != actual:
        raise ValueError("native query startup witness differs from this process's raw startup segment")
    return proof


def capture_mode(pid, expected_mode, log_path, role, log_start_offset=0):
    if type(pid) is not int or pid <= 0:
        raise ValueError("owned application PID required")
    if role not in ("gateway", "admin", "worker"):
        raise ValueError("known core process role required")
    values, roles = [], []
    for item in pathlib.Path(f"/proc/{pid}/environ").read_bytes().split(b"\0"):
        key, _, value = item.partition(b"=")
        if key == ENVIRONMENT_KEY.encode():
            values.append(value.decode())
        elif key == b"NEWAPI_PROCESS_ROLE":
            roles.append(value.decode())
    if len(values) > 1:
        raise ValueError("duplicate query-mode process setting")
    if roles != [role]:
        raise ValueError("actual process role differs from the query-mode witness")
    with pathlib.Path(f"/proc/{pid}/exe").open("rb") as source:
        binary_sha256 = hashlib.file_digest(source, "sha256").hexdigest()
    log = pathlib.Path(log_path).read_bytes()
    if type(log_start_offset) is not int or log_start_offset < 0 or log_start_offset > len(log):
        raise ValueError("invalid application launch log offset")
    segment = log[log_start_offset:]
    proof = {"schema": "coreqa-native-query-mode-v1", "mode": expected_mode,
             "pid": pid, "role": role, "wall_seconds": time.time(), "binary_sha256": binary_sha256,
             "process_environment_value": values[0] if values else "",
             "log_start_offset": log_start_offset, "log_end_offset": len(log),
             "startup_segment_sha256": hashlib.sha256(segment).hexdigest(),
             "startup_confirmations": startup_confirmations(segment.decode("utf-8"))}
    return verify_mode(proof, expected_mode, binary_sha256, log, role)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--pid", required=True, type=int)
    parser.add_argument("--mode", required=True, choices=("simple", CACHE_MODE))
    parser.add_argument("--role", required=True, choices=("gateway", "admin", "worker"))
    parser.add_argument("--log", required=True)
    parser.add_argument("--log-start-offset", type=int, default=0)
    parser.add_argument("--output", required=True)
    args = parser.parse_args()
    proof = capture_mode(args.pid, args.mode, args.log, args.role, args.log_start_offset)
    with pathlib.Path(args.output).open("a") as output:
        output.write(json.dumps(proof) + "\n")
