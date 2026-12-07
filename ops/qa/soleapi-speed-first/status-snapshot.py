#!/usr/bin/env python3
"""Read speed metrics using the fixture's administrator billing:read PAT."""
import argparse
import json
from pathlib import Path
import sys
import time
import urllib.request

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--fixture", required=True, type=Path)
parser.add_argument("--output", required=True, type=Path)
parser.add_argument("--wait-drain", action="store_true")
args = parser.parse_args()
fixture = json.loads(args.fixture.read_text())
if fixture.get("synthetic_only") is not True or fixture.get("base_url") != "http://127.0.0.1:56563":
    raise SystemExit("Requires the exact disposable loopback fixture")
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
request = urllib.request.Request(fixture["base_url"] + "/api/billing/speed/status",
                                 headers={"Authorization": "Bearer " + fixture["dashboard"]["admin"]["token"]})
started = time.perf_counter()
deadline = started + 15
data = {"success": False}
drain_checks = {}
error_counters = {}
collection_error = None
drained = False
while True:
    if args.wait_drain and time.perf_counter() >= deadline:
        break
    try:
        remaining = max(.001, deadline - time.perf_counter()) if args.wait_drain else 5
        with opener.open(request, timeout=min(5, remaining)) as response:
            sample = json.load(response)
        if not isinstance(sample, dict) or sample.get("success") is not True:
            raise ValueError("Invalid authenticated speed status response")
        data = sample
        metrics = data["data"]
        accounting, logs = metrics["accounting"], metrics["display_logs"]
        drain_checks = {
            "enqueued_events_accounted": accounting["applied"] + accounting["duplicates"] >= accounting["enqueued"],
            "sampled_pending_zero": accounting["pending"] == 0,
            "sampled_stream_length_zero": accounting["stream_length"] == 0,
            "display_log_pending_zero": logs["pending"] == 0,
        }
        # Failed/lost work can leave an empty queue. Report health separately
        # from whether the remaining work has drained.
        error_counters = {
            **{"accounting." + key: accounting[key] for key in ("failures", "lost", "dead_letters", "hold_release_errors")},
            **{"display_logs." + key: logs[key] for key in ("dropped", "failed", "failed_batches")},
        }
        drained = all(drain_checks.values())
    except Exception as error:
        collection_error = type(error).__name__
        drained = False
        break
    if not args.wait_drain or drained or time.perf_counter() >= deadline:
        break
    time.sleep(min(.25, max(0, deadline - time.perf_counter())))
nonzero_errors = {key: count for key, count in error_counters.items() if count != 0}
timed_out = args.wait_drain and not drained and time.perf_counter() >= deadline
data["observed_drain_seconds"] = time.perf_counter() - started
data["observed_drained"] = drained
data["validation"] = {
    "collection_error": collection_error,
    "drain": {"requested": args.wait_drain, "checks": drain_checks, "timed_out": timed_out},
    "accounting_and_log_health": {"passed": collection_error is None and not nonzero_errors, "nonzero_error_counters": nonzero_errors},
}
args.output.parent.mkdir(parents=True, exist_ok=True)
args.output.write_text(json.dumps(data, indent=2) + "\n")
print(args.output.name)
if collection_error:
    print("Speed status collection failed; snapshot retained", file=sys.stderr)
    raise SystemExit(4)
if nonzero_errors:
    print("Accounting/log error counters are nonzero; drain outcome is recorded separately", file=sys.stderr)
    raise SystemExit(3)
if args.wait_drain and not drained:
    print("Speed queues did not satisfy the drain checks within 15 seconds; snapshot retained", file=sys.stderr)
    raise SystemExit(2)
