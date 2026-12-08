#!/usr/bin/env python3
"""Run the two selected protocol changes without a whole-repository suite."""
import collections
import datetime
import hashlib
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import time

OUT = Path(__file__).resolve().parent
REPO = OUT.parents[4]
GO = REPO.parent / "runtime/go/bin/go"
ENV = os.environ | {"GOMAXPROCS": "2", "GOGC": "30", "GOMEMLIMIT": "768MiB", "GOWORK": "off"}
ENV["PATH"] = str(GO.parent) + os.pathsep + ENV["PATH"]


def git(*args):
    return subprocess.check_output(["git", *args], cwd=REPO, text=True).strip()


def source_hashes():
    paths = sorted(set(
        list((REPO / "relaykit").rglob("*.go"))
        + list((REPO / "relay/channel/gemini").glob("*.go"))
        + [REPO / "go.mod", REPO / "go.sum", REPO / "relaykit/go.mod", REPO / "relaykit/go.sum"]
    ))
    return {str(p.relative_to(REPO)): hashlib.sha256(p.read_bytes()).hexdigest() for p in paths}


def run(name, cwd, args, timeout=300):
    command = [str(GO), *args]
    record = {"name": name, "cwd": str(cwd), "argv": command,
              "started_at": datetime.datetime.now(datetime.timezone.utc).isoformat()}
    started = time.monotonic()
    stdout_path = OUT / (name + (".jsonl" if "test" in args else ".log"))
    stderr_path = OUT / (name + ".stderr.log")
    with stdout_path.open("w") as stdout, stderr_path.open("w") as stderr:
        proc = subprocess.Popen(command, cwd=cwd, env=ENV, stdout=stdout, stderr=stderr, start_new_session=True)
        try:
            record["exit_code"] = proc.wait(timeout=timeout)
            record["timed_out"] = False
        except subprocess.TimeoutExpired:
            record["timed_out"] = True
            os.killpg(proc.pid, signal.SIGKILL)
            proc.wait()
            record["exit_code"] = proc.returncode
    record["duration_seconds"] = round(time.monotonic() - started, 3)
    record["stdout"] = stdout_path.name
    record["stderr"] = stderr_path.name
    if "test" in args:
        records = [json.loads(line) for line in stdout_path.read_text().splitlines() if line.startswith("{")]
        completed = [r for r in records if r.get("Test") and r["Action"] in ("pass", "fail", "skip")]
        record["tests_including_subtests"] = dict(collections.Counter(r["Action"] for r in completed))
        record["top_level_tests"] = dict(collections.Counter(r["Action"] for r in completed if "/" not in r["Test"]))
        passed_names = {(r["Package"], r["Test"]) for r in completed if r["Action"] == "pass"}
        record["leaf_tests_passed"] = sum(
            not any(pkg == other_pkg and other_name.startswith(name + "/")
                    for other_pkg, other_name in passed_names)
            for pkg, name in passed_names
        )
        record["failed_tests"] = [{"package": r["Package"], "test": r["Test"]} for r in completed if r["Action"] == "fail"]
        record["package_results"] = [{"package": r["Package"], "result": r["Action"]} for r in records if not r.get("Test") and r["Action"] in ("pass", "fail", "skip")]
        record["passed"] = record["exit_code"] == 0 and bool(completed) and not record["failed_tests"]
    else:
        record["passed"] = record["exit_code"] == 0
    print(json.dumps(record), flush=True)
    return record


initial_hashes = source_hashes()
metadata = {
    "source_commit": git("rev-parse", "HEAD"),
    "source_tree": git("rev-parse", "HEAD^{tree}"),
    "source_changes": git("status", "--short"),
    "go_version": subprocess.check_output([str(GO), "version"], text=True).strip(),
    "environment": {key: ENV[key] for key in ("GOMAXPROCS", "GOGC", "GOMEMLIMIT", "GOWORK")},
    "scope": "Claude schema/tool conversion; Gemini inline output, usage fallback, terminal and stream failures; relaykit independent build",
    "source_hashes": initial_hashes,
}
(OUT / "source.json").write_text(json.dumps(metadata, indent=2) + "\n")
checks = []
checks.append(run("claude-schema-toolconv", REPO / "relaykit", [
    "test", "-p", "1", "-count=1", "-json", "-timeout=120s",
    "./relayconvert/internal/shared/claude", "./relayconvert/internal/toolconv",
]))
checks.append(run("claude-converter-entries", REPO / "relaykit", [
    "test", "-p", "1", "-count=1", "-json", "-timeout=120s",
    "-run", "^(TestOpenAIChatRequestToClaudeMessages.*|TestConvertRequestResponsesToClaudeKeepsCustomToolHistory|TestConvertRequestRecordsResponsesCustomToolsForEachTarget)$",
    "./relayconvert/internal/oai_chat", "./relayconvert",
]))
gemini_test_files = [
    "relay_gemini_inline_usage_test.go", "relay_gemini_terminal_test.go",
    "relay_gemini_failure_test.go", "relay_gemini_delivery_failure_test.go",
    "relay_gemini_usage_test.go",
]
gemini_tests = []
for filename in gemini_test_files:
    for name in re.findall(r"^func (Test\w+)\(", (REPO / "relay/channel/gemini" / filename).read_text(), re.M):
        if "Grounding" not in name and "Embedding" not in name:
            gemini_tests.append(name)
checks.append(run("gemini-inline-usage-terminal-failure", REPO, [
    "test", "-p", "1", "-tags", "api_only", "-count=1", "-json", "-timeout=120s",
    "-run", "^(" + "|".join(gemini_tests) + ")$", "./relay/channel/gemini",
]))
checks.append(run("relaykit-independent-build", REPO / "relaykit", ["build", "-p", "1", "./..."]))
summary = {
    "source_commit": metadata["source_commit"],
    "source_tree": metadata["source_tree"],
    "checks": checks,
    "scoped_sources_unchanged_during_run": initial_hashes == source_hashes(),
    "finished_at": datetime.datetime.now(datetime.timezone.utc).isoformat(),
}
summary["totals"] = {
    "top_level_passed": sum(c.get("top_level_tests", {}).get("pass", 0) for c in checks),
    "passed_including_parents_and_subtests": sum(c.get("tests_including_subtests", {}).get("pass", 0) for c in checks),
    "unique_leaf_passed": sum(c.get("leaf_tests_passed", 0) for c in checks),
    "failed": sum(c.get("tests_including_subtests", {}).get("fail", 0) for c in checks),
    "skipped": sum(c.get("tests_including_subtests", {}).get("skip", 0) for c in checks),
}
summary["passed"] = all(check["passed"] for check in checks) and summary["scoped_sources_unchanged_during_run"]
(OUT / "summary.json").write_text(json.dumps(summary, indent=2) + "\n")
raise SystemExit(0 if summary["passed"] else 1)
