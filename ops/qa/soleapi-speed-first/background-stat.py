#!/usr/bin/env python3
"""Issue one authenticated ordinary-user dashboard stat read per second."""
import argparse
import asyncio
import collections
import json
import math
from pathlib import Path
import time

from aiohttp import ClientSession, ClientTimeout, TCPConnector


def percentile(values, q):
    values = sorted(values)
    return values[max(0, math.ceil(len(values) * q) - 1)] if values else None


async def run(args):
    fixture = json.loads(args.fixture.read_text())
    if fixture.get("synthetic_only") is not True or fixture.get("base_url") != "http://127.0.0.1:56563":
        raise ValueError("Requires the exact loopback QA fixture")
    credential = fixture["dashboard"][args.account]["token"]
    endpoint = "/api/log/self/stat" if args.account == "control" else "/api/log/stat"
    if args.load_clock:
        until = time.perf_counter() + 60
        while not args.load_clock.exists():
            if time.perf_counter() > until:
                raise TimeoutError("Load clock did not start")
            await asyncio.sleep(.02)
        clock = json.loads(args.load_clock.read_text())
        started, wall = clock["started_counter"], clock["started_wall"]
    else:
        started, wall = time.perf_counter(), time.time()
    rows, active = [], set()
    args.output.parent.mkdir(parents=True, exist_ok=True)
    with args.output.open("x", buffering=1) as output:
        async with ClientSession(timeout=ClientTimeout(total=15), connector=TCPConnector(limit=4), trust_env=False) as client:
            async def request(index, due):
                beginning = time.perf_counter()
                row = {"sequence": index, "account": args.account, "scheduled_seconds": index,
                       "schedule_lag_ms": (beginning - due) * 1000, "started_wall": time.time()}
                try:
                    # Moving the end bound is the ordinary dashboard refresh behavior;
                    # it also prevents measuring only an unchanged result-cache hit.
                    params = {"type": "2", "start_timestamp": str(int(wall) - 3600), "end_timestamp": str(int(time.time()))}
                    async with client.get(fixture["base_url"] + endpoint, params=params,
                                          headers={"Authorization": "Bearer " + credential}, allow_redirects=False) as response:
                        body = await response.content.read(65537)
                        row["status"] = response.status
                        if len(body) > 65536:
                            raise ValueError("Oversized response")
                        value = json.loads(body)
                        row["success"] = response.status == 200 and value.get("success") is True
                        if row["success"]:
                            row["data"] = value.get("data")
                        else:
                            row["error_code"] = value.get("code", "stat_rejected")
                except Exception as error:
                    row.update(success=False, error_code=type(error).__name__)
                row["duration_ms"] = (time.perf_counter() - beginning) * 1000
                rows.append(row)
                output.write(json.dumps(row, separators=(",", ":")) + "\n")

            for index in range(args.seconds):
                due = started + index
                await asyncio.sleep(max(0, due - time.perf_counter()))
                task = asyncio.create_task(request(index, due))
                active.add(task)
                task.add_done_callback(active.discard)
            while active:
                await asyncio.gather(*list(active))
    summary = {"planned": args.seconds, "completed": len(rows), "successful": sum(row["success"] for row in rows),
               "statuses": dict(collections.Counter(str(row.get("status")) for row in rows)),
               "latency_ms": {str(q): percentile([row["duration_ms"] for row in rows], q) for q in (.5, .95, .99)},
               "errors": dict(collections.Counter(row.get("error_code") for row in rows if not row["success"]))}
    args.output.with_suffix(".summary.json").write_text(json.dumps(summary, indent=2) + "\n")
    print(json.dumps(summary))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--fixture", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--load-clock", type=Path)
    parser.add_argument("--seconds", type=int, default=300)
    parser.add_argument("--account", choices=("control", "admin"), default="control")
    args = parser.parse_args()
    if not 0 < args.seconds <= 14400:
        parser.error("Invalid isolated test duration")
    asyncio.run(run(args))
