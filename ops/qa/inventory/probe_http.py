"""Measure the two catalog endpoints on the disposable core-upgrade fixture."""
import argparse
import hashlib
import http.cookiejar
import json
import math
from pathlib import Path
import statistics
import time
from urllib import error, parse, request


def measure(read):
    reference = read()
    samples = []
    for index in range(35):
        start = time.perf_counter_ns()
        actual = read()
        elapsed = (time.perf_counter_ns() - start) / 1e6
        if actual != reference:
            raise ValueError("catalog response changed during sequential reads")
        if index >= 5:
            samples.append(elapsed)
    encoded = json.dumps(reference, ensure_ascii=False, separators=(",", ":"), sort_keys=True)
    return {
        "samples_ms": samples,
        "median_ms": statistics.median(samples),
        "p95_ms": sorted(samples)[math.ceil(.95 * len(samples)) - 1],
        "response_sha256": hashlib.sha256(encoded.encode()).hexdigest(),
    }


class LocalOnly(request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        raise ValueError("unexpected redirect from isolated fixture")


def probe(fixture):
    base = fixture["base_url"]
    addr = parse.urlsplit(base)
    if (fixture.get("synthetic_only") is not True or addr.hostname != "127.0.0.1"
            or addr.scheme != "http" or addr.port is None or addr.username is not None
            or addr.password is not None or addr.path or addr.query or addr.fragment):
        raise ValueError("expected a synthetic core-upgrade loopback fixture")
    client = request.build_opener(LocalOnly(), request.ProxyHandler({}),
                                  request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

    def call(path, headers, data=None):
        with client.open(request.Request(base + path, data=data, headers=headers), timeout=60) as resp:
            return json.load(resp)

    # These are the generated local test account's credentials from core-upgrade/seed.go.
    login = call("/api/user/login", {"Content-Type": "application/json"},
                 json.dumps({"username": "coreqa_hot", "password": "NotForProduction-OnlyLocal!!"}).encode())
    session = {"Authorization": "Bearer " + login["data"]["access_token"], "New-Api-User": "5301"}
    key = {"Authorization": "Bearer " + fixture["keys"]["hot"]["key"]}

    def groups():
        result = call("/api/token/auto-groups", session)
        if result.get("success") is not True:
            raise ValueError("group discovery failed")
        data = result["data"]
        expected = dict(default=True, g1=True, g2=True, g3=True, g4=True, empty=False)
        if {g["name"]: g["available"] for g in data["group_details"]} != expected:
            raise ValueError("group availability differs from the fixture")
        return {k: v for k, v in data.items() if k not in {"window_start", "window_end"}}

    def detail():
        result = call("/v1/models/gpt-4o-mini", key)
        if result.get("id") != "gpt-4o-mini":
            raise ValueError("incorrect model detail")
        return result

    auto_groups = measure(groups)
    for name in ("gpt-4O-mini", "unknown-model"):
        try:
            call("/v1/models/" + name, key)
        except error.HTTPError as exc:
            with exc:
                if exc.code != 404 or json.load(exc)["error"]["code"] != "model_not_found":
                    raise ValueError("unexpected lookup failure") from exc
        else:
            raise ValueError("model should be absent")
    return {"auto_groups": auto_groups, "detail": measure(detail)}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("fixture", type=Path)
    args = parser.parse_args()
    print(json.dumps(probe(json.loads(args.fixture.read_text(encoding="utf-8"))), indent=2))
