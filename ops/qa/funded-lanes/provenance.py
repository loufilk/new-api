"""Bind source, build, configuration and observed process binaries for a campaign."""
import hashlib
import os
from pathlib import Path
import re
import subprocess

from common import require, sha256


def output(argv, root=None):
    return subprocess.check_output([str(x) for x in argv], cwd=root, text=True,
                                   stderr=subprocess.STDOUT, timeout=30).strip()


def build_settings(text):
    result = {}
    for line in text.splitlines():
        if line.strip().startswith("build\t"):
            key, separator, value = line.strip()[6:].partition("=")
            if separator:
                require(key not in result, "duplicate Go build setting")
                result[key] = value
    return result


def capture(config, config_path):
    root, binary = Path(config["source_root"]).resolve(), Path(config["candidate_binary"]).resolve()
    revision = output(["git", "rev-parse", "HEAD"], root)
    require(re.fullmatch(r"[0-9a-f]{40}", config["exact_revision"]), "full candidate SHA required")
    require(revision == config["exact_revision"], "source HEAD differs from the requested candidate")
    status = output(["git", "status", "--porcelain", "--untracked-files=all"], root)
    build = build_settings(output([config["go_binary"], "version", "-m", binary]))
    qualification = config.get("acceptance") is True
    if qualification:
        require(not status, "formal campaign needs a clean committed tree")
        require(build.get("vcs") == "git" and build.get("vcs.revision") == revision
                and build.get("vcs.modified") == "false", "formal candidate lacks exact clean Go build provenance")
    tracked = output(["git", "ls-files", "ops/qa/funded-lanes"], root).splitlines()
    components = {}
    for name, path in config.get("component_binaries", {}).items():
        settings = build_settings(output([config["go_binary"], "version", "-m", path]))
        if qualification:
            require(settings.get("vcs.revision") == revision and settings.get("vcs.modified") == "false",
                    "analytical component differs from exact clean candidate source")
        components[name] = {"path": path, "sha256": sha256(path), "build_settings": settings}
    return {"schema": "funded-lanes-provenance-v1", "qualification_candidate": qualification,
            "source_revision": revision, "source_tree": output(["git", "rev-parse", "HEAD^{tree}"], root),
            "source_clean": not bool(status), "source_status_sha256": hashlib.sha256(status.encode()).hexdigest(),
            "binary": str(binary), "binary_sha256": sha256(binary), "build_settings": build,
            "configuration_sha256": sha256(config_path), "go": output([config["go_binary"], "version"]),
            "harness_sha256": {name: sha256(root / name) for name in tracked},
            "component_binaries": components, "actual_runner_pid": os.getpid()}
