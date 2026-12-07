"""The actual driver clock shared by the load, fault controller and offline gate."""
import json
import math
import os
import pathlib
import re
import tempfile
import time

from reconcile import strict_json


def validate_load_clock(clock):
    if (type(clock) is not dict or clock.get("schema") != "coreqa-load-clock-v1"
            or type(clock.get("run")) is not str or not re.fullmatch(r"[0-9a-f]{12}", clock["run"])
            or type(clock.get("pid")) is not int or clock["pid"] <= 0
            or type(clock.get("plateau_seconds")) is not int or not 0 < clock["plateau_seconds"] <= 14400
            or clock.get("counter") != "perf_counter"
            or any(type(clock.get(key)) not in (int, float) or not math.isfinite(clock[key]) or clock[key] <= 0
                   for key in ("started_counter", "started_wall"))):
        raise ValueError("missing or invalid actual load clock")
    return clock


def publish_load_clock(path, run, seconds):
    """Publish once, before scheduling any requests, without a partial JSON read."""
    path = pathlib.Path(path)
    clock = validate_load_clock({"schema": "coreqa-load-clock-v1", "run": run, "pid": os.getpid(),
                                 "counter": "perf_counter", "started_counter": time.perf_counter(),
                                 "started_wall": time.time(), "plateau_seconds": seconds})
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(mode="w", dir=path.parent, prefix=".load-clock-", delete=False) as output:
            temporary = pathlib.Path(output.name)
            json.dump(clock, output, allow_nan=False)
            output.flush()
            os.fsync(output.fileno())
        # link is atomic and refuses to overwrite a prior run's start witness.
        os.link(temporary, path)
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)
    return clock


def read_load_clock(path):
    return validate_load_clock(strict_json(pathlib.Path(path).read_text()))
