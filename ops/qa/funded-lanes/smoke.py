#!/usr/bin/env python3
"""Exercise only disposable PG/Redis and real mock HTTP/SSE, not gateway acceptance."""
import argparse
import asyncio
import os
from pathlib import Path
import subprocess
import sys
import time
from types import SimpleNamespace

from aiohttp import ClientSession, ClientTimeout

from common import read_rows, require, reserve_port, write_json
import fixture
from workload import observe_frame, read_body, read_stream, strict_json


async def smoke(args):
    infra = fixture.start(SimpleNamespace(root=args.root, pg_bin_dir=args.pg_bin_dir, pg_lib_dir=args.pg_lib_dir,
        pg_share_dir=args.pg_share_dir, redis_bin=args.redis_bin, pg_port=0, redis_port=0, min_free_mib=1536))
    child = None
    try:
        listener, port = reserve_port()
        listener.close()
        log = (args.root / "mock.stderr.log").open("ab")
        child = await asyncio.create_subprocess_exec(sys.executable, str(Path(__file__).with_name("workload.py")), "mock",
            "--fixture-id", infra["fixture_id"], "--port", str(port), "--output", str(args.root / "mock.jsonl.gz"),
            "--stream-seconds", str(args.stream_seconds), stdout=log, stderr=log)
        async with ClientSession(timeout=ClientTimeout(total=args.stream_seconds + 10), trust_env=False) as client:
            for attempt in range(100):
                require(child.returncode is None, "owned mock exited before readiness")
                try:
                    async with client.get(f"http://127.0.0.1:{port}/state") as response:
                        if response.status == 200:
                            break
                except OSError:
                    pass
                await asyncio.sleep(.05)
            else:
                raise TimeoutError("owned mock readiness")
            evidence = []
            for stream in (False, True):
                marker = f"fundedqa:{infra['fixture_id']}:abcdef123456:hot:{'long' if stream else 'short'}:{0 if stream else 1}"
                payload = {"model": "gpt-4o-mini", "messages": [{"role": "user", "content": marker}], "max_tokens": 16, "stream": stream}
                row, started = {"stream": stream}, time.perf_counter()
                async with client.post(f"http://127.0.0.1:{port}/v1/chat/completions", json=payload) as response:
                    require(response.status == 200, "native fixture Chat failed")
                    if stream:
                        require(await read_stream(response, row, started), "real SSE terminal/usage failed")
                    else:
                        require(observe_frame(row, strict_json(await read_body(response)), started, "message"), "real Chat terminal failed")
                row["duration_ms"] = (time.perf_counter() - started) * 1000
                evidence.append(row)
        child.terminate()
        await asyncio.wait_for(child.wait(), 10)
        log.close()
        upstream = list(read_rows(args.root / "mock.jsonl.gz"))
        require(len(upstream) == 2 and all(row["terminal"] for row in upstream), "owned mock evidence is incomplete")
        write_json(args.root / "smoke.json", {"schema": "funded-lanes-infrastructure-smoke-v1",
            "infrastructure_passed": True, "gateway_qualified": False, "pg_identity": infra["pg_identity"],
            "versions": infra["versions"], "native_requests": evidence, "stream_seconds": args.stream_seconds})
        print(str(args.root / "smoke.json"))
    finally:
        if child is not None and child.returncode is None:
            child.terminate()
            await asyncio.wait_for(child.wait(), args.stream_seconds + 10)
        fixture.stop_manifest(infra)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("root", "pg-bin-dir", "pg-lib-dir", "pg-share-dir", "redis-bin"):
        parser.add_argument("--" + name, type=Path, required=True)
    parser.add_argument("--stream-seconds", type=int, default=2)
    args = parser.parse_args()
    require(1 <= args.stream_seconds <= 120, "smoke stream bound is 1..120 seconds")
    asyncio.run(smoke(args))


if __name__ == "__main__":
    main()
