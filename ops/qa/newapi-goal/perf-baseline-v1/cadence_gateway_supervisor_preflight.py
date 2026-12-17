"""Read-only admission/evidence checks for one synthetic clean Chat hop. No launcher."""

import hashlib
import json
import os
import posixpath
import re
import stat
from dataclasses import dataclass
from itertools import islice
from pathlib import Path
from urllib.parse import unquote

BASE = "3c81639bb09d6ba2a3e1a5051cf58738539b2feb"
PROTOCOL = "/v1/chat/completions"
HOST = "127.0.0.1"
MODEL = "gpt-4o-mini"
PORTS = {"postgres": 56561, "redis": 56562, "gateway": 56563}
MODULES = ("go.mod", "go.sum", "relaykit/go.mod", "relaykit/go.sum",
           "tokenkit/go.mod", "tokenkit/go.sum")
FILES = {"gateway", "seed", "postgres", "initdb", "createdb", "psql", "redis",
         "redis-cli", "go", "python", "adapter", "cadence", "preflight", "supervisor"}
PROOFS = {"source", "modules", "build", "gateway-buildinfo", "seed-buildinfo",
          "python-runtime", "pg-runtime", "redis-runtime", "bootstrap"}
PINNED_RUNTIME = {
    "go": "309fc42328fbde1e2e57f9f464c0114f7c2a87cd9096c054ea7fb258894168c9",
    "postgres": "4944085dba4adcf0f65b8fb4e698c5ac353ecff890fdc89afe8007c2547b1469",
    "redis": "6dd87802217fb90c7a2ce3b285513bc5bcc2ccab3d97ca30bbcb23a04495e368",
    "redis-cli": "5f1b1eb22a592487237a42a602da2836d92c918caf71e2a90a43128ae7958713",
    "python": "ffa91f4fb142089dcfe1b2b874ce8641ef1a6f55c2505b8a81ca687ed7b8e796",
}
GATE = "clean-native-chat-admission-v1"
CLOCK_GATE = "clean-native-chat-admission-v2"
CLOCK_PROOFS = {"config-outer", "config-inner", "clock-outer", "clock-inner", "ipc-outer", "ipc-inner"}
MONOTONIC = {"name": "CLOCK_MONOTONIC", "id": 1, "via": "clock_gettime_ns", "divisor": 1000}
JSON_LIMIT = 65_536
PROOF_LIMIT = 2_097_152
STDOUT_LIMIT = 1_048_576
P = 128_000
MIN_FREE = 1_530_000_000
HARD_FREE = 1_450_000_000
FIXTURE_CAP = 200_000_000
READY_CAP = 180_000_000
LEAD = 120_000_000


class Refusal(ValueError):
    """Fixed reason, never includes staged bytes, environment or private paths."""


@dataclass(frozen=True)
class ReviewedStage:
    raw: bytes
    pin: str


@dataclass(frozen=True)
class ReviewedReady:
    raw: bytes
    pin: str
    stage_pin: str
    receipt: bytes
    clock_pin: str | None = None


@dataclass(frozen=True)
class ReviewedOffer:
    raw: bytes
    pin: str
    stage_pin: str
    ready_pin: str
    ack_raw: bytes
    ack_pin: str
    version: str = GATE
    clock_pin: str | None = None


def require(ok, reason="invalid-evidence"):
    if not ok:
        raise Refusal(reason)


def integer(v, minimum=0):
    return type(v) is int and v >= minimum


def match(v, regex):
    return type(v) is str and re.fullmatch(regex, v) is not None


def sha(v):
    return match(v, "[a-f0-9]{64}")


def gitid(v):
    return match(v, "[a-f0-9]{40}")


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


def canonical(value):
    try:
        return json.dumps(value, sort_keys=True, separators=(",", ":"), ensure_ascii=False,
                          allow_nan=False).encode()
    except (UnicodeError, ValueError, TypeError, RecursionError):
        raise Refusal("invalid-json") from None


def shape(obj, keys):
    require(type(obj) is dict and set(obj) == set(keys))
    return obj


def same(actual, expected):
    # Strict JSON comparison: True is not 1, and ordering of objects is not evidence.
    require(canonical(actual) == canonical(expected))


def pinned(raw, external_pin, limit):
    require(type(raw) is bytes and 0 < len(raw) <= limit and sha(external_pin))
    require(digest(raw) == external_pin, "pin-mismatch")
    return raw


def parse_object(raw):
    def unique(pairs):
        row = dict(pairs)
        require(len(row) == len(pairs), "duplicate-key")
        return row

    def invalid(_):
        raise Refusal("non-integer")

    try:
        value = json.loads(raw.decode("utf-8"), object_pairs_hook=unique,
                           parse_float=invalid, parse_constant=invalid)
        require(type(value) is dict)
    except Refusal:
        raise
    except (UnicodeError, ValueError, RecursionError):
        raise Refusal("invalid-json") from None
    return value


def document(raw, external_pin):
    value = parse_object(pinned(raw, external_pin, JSON_LIMIT))
    require(canonical(value) == raw, "not-canonical")
    return value


def sealed_member(directory_fd, leaf, external_pin, *, limit=JSON_LIMIT):
    """Read one owner-only proof relative to an already reviewed private directory FD."""
    require(match(leaf, r"[a-z][a-z0-9-]{0,47}\.json") and integer(limit, 1) and limit <= PROOF_LIMIT)
    directory = os.fstat(directory_fd)
    require(stat.S_ISDIR(directory.st_mode) and directory.st_uid == os.geteuid()
            and stat.S_IMODE(directory.st_mode) == 0o700, "unowned-directory")
    def regular(st):
        return (stat.S_ISREG(st.st_mode) and st.st_uid == os.geteuid()
                and stat.S_IMODE(st.st_mode) == 0o400 and st.st_nlink == 1
                and 0 < st.st_size <= limit)

    record = os.stat(leaf, dir_fd=directory_fd, follow_symlinks=False)
    require(regular(record), "not-sealed")
    flags = os.O_CLOEXEC | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_RDONLY
    with os.fdopen(os.open(leaf, flags, dir_fd=directory_fd), "rb") as stream:
        first = os.fstat(stream.fileno())
        require(regular(first) and (record.st_dev, record.st_ino) == (first.st_dev, first.st_ino), "not-sealed")
        raw = stream.read(limit + 1)
        last = os.fstat(stream.fileno())
        require((first.st_size, first.st_mtime_ns, first.st_ctime_ns) ==
                (last.st_size, last.st_mtime_ns, last.st_ctime_ns) and len(raw) == first.st_size,
                "changed-file")
    return pinned(raw, external_pin, limit)


def check_empty_paths(staging_tmp, run, checkout):
    """Trusted owner calls this only before initialization on pre-created empty roots."""
    require(match(run, "[a-f0-9]{12}"))
    root = Path("/tmp") / ("newapi-chat-supervisor-" + run)
    require(staging_tmp == root and root.resolve(strict=True) == root, "incorrect-private-root")
    require(checkout == Path(build_layout(run)["checkout"]) and checkout == checkout.resolve(strict=True)
            and checkout.is_dir() and not root.is_relative_to(checkout) and not checkout.is_relative_to(root),
            "incorrect-checkout-root")
    names = ("home", "tmp", "cache", "work", "pgdata", "redis", "logs", "evidence")
    paths = (root, *(root / n for n in names), root / "tmp/new-api-body-cache")
    device = root.lstat().st_dev
    inodes = set()
    for path in paths:
        st = path.lstat()
        require(path.resolve(strict=True) == path and stat.S_ISDIR(st.st_mode)
                and st.st_uid == os.geteuid() != 0 and stat.S_IMODE(st.st_mode) == 0o700
                and st.st_dev == device and st.st_ino not in inodes, "unowned-path")
        inodes.add(st.st_ino)
        if path == root:
            require({p.name for p in islice(root.iterdir(), len(names) + 1)} == set(names), "unexpected-layout")
        elif path == root / "tmp":
            require({p.name for p in islice(path.iterdir(), 2)} == {"new-api-body-cache"}, "unexpected-temp")
        else:
            require(next(path.iterdir(), None) is None, "not-fresh")
    return {"HOME": str(root / "home"), "TMPDIR": str(root / "tmp"),
            "XDG_CACHE_HOME": str(root / "cache"),
            "body_cache": str(root / "tmp/new-api-body-cache"), "cwd": str(root / "work")}


def exact_go_info(raw, revision, role, output):
    require(role in ("gateway", "seed"))
    try:
        lines = raw.decode("utf-8").splitlines()
    except UnicodeError:
        raise Refusal("bad-build-info") from None
    _, _, tag = build_role(role)
    main = "github.com/QuantumNous/new-api" + ("/ops/qa/core-upgrade" if role == "seed" else "")
    require(lines and lines[0] == output + ": go1.27.5"
            and [line for line in lines if line.startswith("\tpath\t")] == ["\tpath\t" + main],
            "bad-build-info")
    settings = {}
    for line in lines:
        if line.startswith("\tbuild\t"):
            k, sep, v = line[7:].partition("=")
            require(sep and k not in settings, "duplicate-build-setting")
            settings[k] = v
    expected = {"vcs": "git", "vcs.revision": revision, "vcs.modified": "false",
                "GOOS": "linux", "GOARCH": "amd64", "CGO_ENABLED": "0", "-tags": tag,
                "-trimpath": "true", "-compiler": "gc", "-buildmode": "exe"}
    unreviewed = {"-pgo", "-ldflags", "-gcflags", "-asmflags", "-race", "-msan", "-asan", "-cover"}
    require(all(settings.get(k) == v for k, v in expected.items()) and not unreviewed & settings.keys(),
            "build-settings")
    # Go omits -pgo when off. It may also omit it for auto with no selected profile.
    # The independently retained argv is a separate required receipt below.


def build_role(role):
    if role == "gateway":
        return "gateway", ".", "api_only"
    if role == "seed":
        return "seed", "./ops/qa/core-upgrade", "core_upgrade_qa"
    raise Refusal("build-role")


def build_layout(run):
    require(match(run, "[a-f0-9]{12}"))
    root = "/tmp/newapi-chat-build-" + run
    return {"checkout": root + "/checkout", "artifacts": root + "/artifacts",
            "go": root + "/toolchain/go/bin/go"}


def check_build_paths(run, expected_go_sha, outputs=None):
    """Read the owned physical build inputs/outputs, never execute them or claim a lease."""
    paths = build_layout(run)
    checkout = Path(paths["checkout"])
    artifacts = Path(paths["artifacts"])
    require(sha(expected_go_sha) and (outputs is None or type(outputs) is dict))
    for directory in (checkout.parent, checkout, artifacts):
        info = directory.lstat()
        require(directory.resolve(strict=True) == directory and stat.S_ISDIR(info.st_mode)
                and info.st_uid == os.geteuid() != 0 and not info.st_mode & 0o077, "build-root")
    require(not artifacts.is_relative_to(checkout), "output-in-checkout")
    inventory = {Path(paths["go"]): expected_go_sha}
    if outputs is None:
        require(next(artifacts.iterdir(), None) is None, "nonfresh-build-output")
    else:
        require({p.name for p in islice(artifacts.iterdir(), 3)} == {"gateway", "seed"}, "build-output")
        for binary, pin in shape(outputs, ("gateway", "seed")).items():
            require(sha(pin))
            inventory[artifacts / binary] = pin
    for path, pin in inventory.items():
        initial = path.lstat()
        require(path.resolve(strict=True) == path and stat.S_ISREG(initial.st_mode)
                and initial.st_uid == os.geteuid() and initial.st_nlink == 1 and initial.st_mode & stat.S_IXUSR
                and not initial.st_mode & 0o022 and 0 < initial.st_size <= 536_870_912, "build-exe")
        flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC
        with os.fdopen(os.open(path, flags), "rb") as stream:
            def stamp(st):
                return st.st_dev, st.st_ino, st.st_size, st.st_mtime_ns, st.st_ctime_ns

            require(stamp(os.fstat(stream.fileno())) == stamp(initial), "build-exe-replaced")
            remaining, witness = initial.st_size, hashlib.sha256()
            while remaining:
                chunk = stream.read(min(remaining, 1_048_576))
                require(bool(chunk), "build-exe-short")
                witness.update(chunk)
                remaining -= len(chunk)
            require(not stream.read(1) and stamp(os.fstat(stream.fileno())) == stamp(initial)
                    and witness.hexdigest() == pin, "build-exe-pin")


def build_argv(role, run):
    name, target, tag = build_role(role)
    paths = build_layout(run)
    return [paths["go"], "build", "-pgo=off", "-buildvcs=true", "-trimpath", "-mod=readonly",
            "-p=2", "-tags", tag, "-o", paths["artifacts"] + "/" + name, target]


def schema_version(value, phase):
    for version in (GATE, CLOCK_GATE):
        if value == version + ":" + phase:
            return version
    raise Refusal("unknown-gate-schema")


def config_time_ns(raw):
    """Consume only bounded decoded bytes of the running kernel's procfs config."""
    require(type(raw) is bytes and 0 < len(raw) <= 524_288 and raw.endswith(b"\n")
            and b"\r" not in raw and b"\0" not in raw, "bad-kernel-config")
    try:
        lines = raw.decode("utf-8").split("\n")
    except UnicodeError:
        raise Refusal("bad-kernel-config") from None
    entries = [line for line in lines if re.match(r"^[ \t]*(?:#[ \t]*)?CONFIG_TIME_NS\b", line)]
    if entries == ["CONFIG_TIME_NS=y"]:
        return True
    if entries == ["# CONFIG_TIME_NS is not set"]:
        return False
    raise Refusal("unknown-or-contradictory-time-config")


def namespace_probes(subject, inode):
    probes = []
    for suffix in ("time", "time_for_children"):
        entry = {"path": f"/proc/{subject}/ns/{suffix}"}
        entry.update({"inode": inode} if inode is not None else {"errno": 2})
        probes.append(entry)
    return probes


def observed_inode(row, enabled):
    probes = row["ns_reads"]
    require(type(probes) is list and len(probes) == 2 and all(type(x) is dict for x in probes),
            "time-ns-unobserved")
    if not enabled:
        same(probes, namespace_probes("self", None))
        return None
    inode = probes[0].get("inode")
    require(integer(inode, 1), "time-ns-unobserved")
    same(probes, namespace_probes("self", inode))
    return inode


def stage_clock(row, proofs, authority):
    """Derive v2 domain from separately authorized proofs, not a mode or guessed inode."""
    require(type(authority) is dict, "clock-authority-required")
    shape(authority, ("pins", "challenge"))
    trusted = shape(authority["pins"], CLOCK_PROOFS)
    require(match(authority["challenge"], "[a-f0-9]{32}"), "clock-challenge")
    same({k: row["proofs"][k] for k in CLOCK_PROOFS}, trusted)
    outer_cfg, inner_cfg = (pinned(proofs["config-" + side], trusted["config-" + side], 524_288)
                            for side in ("outer", "inner"))
    require(outer_cfg == inner_cfg, "different-running-config")
    enabled = config_time_ns(outer_cfg)
    cfg_sha = digest(outer_cfg)
    seen = {}
    for side in ("outer", "inner"):
        key = "clock-" + side
        value = shape(document(proofs[key], trusted[key]), ("schema", "side", "run", "boot", "kernel",
                      "config_sha", "config_source", "boot_source", "net", "user", "clock",
                      "at_us", "ns_reads"))
        identity = row[side]
        same({k: value[k] for k in ("schema", "side", "run", "boot", "net", "user", "config_sha",
                                    "config_source", "boot_source", "clock")},
             {"schema": "clock-probe-v1", "side": side, "run": row["run"], "boot": identity["boot"],
              "net": identity["net"], "user": identity["user"], "config_sha": cfg_sha,
              "config_source": "/proc/config.gz", "boot_source": "/proc/sys/kernel/random/boot_id",
              "clock": MONOTONIC})
        require(match(value["kernel"], "[A-Za-z0-9_.+~-]{1,96}") and integer(value["at_us"], 1))
        seen[side] = (value, observed_inode(value, enabled))
    (out, out_inode), (inn, in_inode) = seen["outer"], seen["inner"]
    require(out["boot"] == inn["boot"] and out["kernel"] == inn["kernel"] and out_inode == in_inode,
            "unshared-clock")
    ipc = {}
    for side in ("outer", "inner"):
        key = "ipc-" + side
        transcript_keys = ("schema", "side", "run", "clock", "local_probe", "peer_probe", "transport",
                       "exchanges", "challenge", "echo", "reply_nonce", "send_us", "receive_us")
        value = shape(document(proofs[key], trusted[key]), transcript_keys)
        peer = "inner" if side == "outer" else "outer"
        nonce = value["reply_nonce"]
        require(match(nonce, "[a-f0-9]{32}") and nonce != authority["challenge"], "clock-reply-nonce")
        same({k: value[k] for k in value if k not in ("send_us", "receive_us", "reply_nonce")},
             {"schema": "clock-ipc-v1", "side": side, "run": row["run"], "clock": MONOTONIC,
              "local_probe": trusted["clock-" + side], "peer_probe": trusted["clock-" + peer],
              "transport": "owned-anonymous-pipes", "exchanges": 1, "challenge": authority["challenge"],
              "echo": authority["challenge"]})
        require(integer(value["send_us"], 1) and integer(value["receive_us"], 1), "clock-ipc-order")
        ipc[side] = value
    left, right = ipc["outer"], ipc["inner"]
    require(left["reply_nonce"] == right["reply_nonce"], "clock-reply-nonce")
    sent, received = left["send_us"], left["receive_us"]
    require(out["at_us"] <= sent <= right["receive_us"] <= right["send_us"] <= received
            and inn["at_us"] <= right["receive_us"] and 0 < received - sent <= 250_000
            and received - min(out["at_us"], inn["at_us"]) <= 2_000_000, "clock-ipc-order")
    domain = {"schema": "native-chat-clock-domain-v1", "kind": "time-ns-inode" if enabled else
              "kernel-global-monotonic", "boot": out["boot"], "kernel": out["kernel"],
              "config_sha": cfg_sha, "evidence_sha": digest(canonical(trusted)), "clock": MONOTONIC,
              "established_us": received}
    if enabled:
        domain["inode"] = out_inode
    same(row["outer"]["clock"], domain)
    same(row["inner"]["clock"], domain)


def live_clock(row, staged, raw, external_pin):
    """Match scoped current PID+birth observations; this is not a proc reader."""
    domain = staged["outer"]["clock"]
    sample = shape(document(raw, external_pin), ("schema", "stage", "clock", "at_us", "reads"))
    measured = row["measured_at_us"]
    require(integer(measured, domain["established_us"]), "ready-before-shared-clock")
    same({k: sample[k] for k in ("schema", "stage", "clock", "at_us")},
         {"schema": "clock-live-v1", "stage": row["stage"], "clock": domain, "at_us": measured})
    roles = {"supervisor": row["namespace"], **row["roles"]}
    same(sample["reads"], {role: {"pid": proc["pid"], "birth": proc["start_ticks"], "boot": proc["boot"],
                                  "ns_reads": namespace_probes(proc["pid"], domain.get("inode"))}
                           for role, proc in roles.items()})


def bound_namespace(row, *, starting, outer, clock_key="time"):
    shape(row, ("boot", "net", "user", clock_key, "uid", "gid", "caps", "seccomp", "nnpriv",
                "interfaces", "off_loopback_routes", "inherited_sockets", "tmpfs",
                "nested_mounts", "limits", "listeners", "pid", "start_ticks"))
    require(row["boot"] == outer["boot"] and row["net"] != outer["net"]
            and row["user"] != outer["user"], "namespace-alias")
    same(row[clock_key], outer[clock_key])
    require(all(integer(row[k], 1) for k in ("net", "user", "uid", "gid", "start_ticks"))
            and integer(row["pid"], 2))
    if clock_key == "time":
        require(integer(row["time"], 1))
    same({k: row[k] for k in ("caps", "seccomp", "nnpriv", "off_loopback_routes",
                              "inherited_sockets", "tmpfs", "nested_mounts")},
         {"caps": [0] * 5, "seccomp": 2, "nnpriv": True, "off_loopback_routes": 0,
          "inherited_sockets": 0, "tmpfs": True, "nested_mounts": 0})
    v4 = [[HOST, "lo", True]]
    require(canonical(row["interfaces"]) in (canonical(v4), canonical(v4 + [["::1", "lo", True]])),
            "non-loopback-interface")
    limits = shape(row["limits"], ("free_bytes", "nofile"))
    require(integer(limits["free_bytes"], MIN_FREE + FIXTURE_CAP if starting else MIN_FREE)
            and integer(limits["nofile"], 1024), "resource-floor")
    if starting:
        same(row["listeners"], [])


def evidence_bytes(proofs, pins):
    shape(proofs, pins)
    require(all(sha(x) for x in pins.values()))
    for key, external in pins.items():
        pinned(proofs[key], external, PROOF_LIMIT)


def stage(raw, external_pin, proofs, *, revision, tree, clock_authority=None):
    """Checks externally approved staging evidence. It cannot authorize or start a process."""
    row = shape(document(raw, external_pin), ("schema", "run", "base", "revision", "tree", "outer",
                "inner", "files", "proofs", "layout", "synthetic_only"))
    require(gitid(revision) and gitid(tree) and revision != BASE)
    version = schema_version(row["schema"], "stage")
    clock_key = "clock" if version == CLOCK_GATE else "time"
    same({k: row[k] for k in ("base", "revision", "tree", "synthetic_only")},
         {"base": BASE, "revision": revision, "tree": tree, "synthetic_only": True})
    require(match(row["run"], "[a-f0-9]{12}"))
    outer = shape(row["outer"], ("boot", "net", "user", clock_key))
    require(match(outer["boot"], r"[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}")
            and all(integer(outer[k], 1) for k in ("net", "user")))
    bound_namespace(row["inner"], starting=True, outer=outer, clock_key=clock_key)
    require(all(sha(x) for x in shape(row["files"], FILES).values()))
    same({k: row["files"][k] for k in PINNED_RUNTIME}, PINNED_RUNTIME)
    pins = shape(row["proofs"], PROOFS | CLOCK_PROOFS if version == CLOCK_GATE else PROOFS)
    evidence_bytes(proofs, pins)
    if version == CLOCK_GATE:
        stage_clock(row, proofs, clock_authority)
    else:
        require(integer(outer["time"], 1) and clock_authority is None, "legacy-clock")
    source = document(proofs["source"], pins["source"])
    same(source, {"native": [revision, tree], "connector": [revision, tree], "dirty": False,
                  "anchor_ancestor": True, "clean_after_gateway": True, "clean_after_seed": True})
    modules = shape(document(proofs["modules"], pins["modules"]), ("sums", "graph"))
    require(all(sha(x) for x in shape(modules["sums"], MODULES).values()) and sha(modules["graph"]))
    build = shape(document(proofs["build"], pins["build"]), ("env", "records", "paths"))
    paths = build_layout(row["run"])
    same(build["paths"], paths)
    same(build["env"], {"CGO_ENABLED": "0", "GOTOOLCHAIN": "local", "GOFLAGS": "", "GOWORK": "off",
                        "GOPROXY": "off", "GOOS": "linux", "GOARCH": "amd64", "GOENV": "off"})
    for role, record in shape(build["records"], ("gateway", "seed")).items():
        shape(record, ("argv", "cwd", "output", "go_sha", "sha", "go_build_id"))
        output = paths["artifacts"] + "/" + role
        same({k: record[k] for k in ("argv", "cwd", "output", "go_sha", "sha")},
             {"argv": build_argv(role, row["run"]), "cwd": paths["checkout"], "output": output,
              "go_sha": row["files"]["go"], "sha": row["files"][role]})
        require(match(record["go_build_id"], "[A-Za-z0-9_/-]{20,160}"))
        exact_go_info(proofs[role + "-buildinfo"], revision, role, output)

    for name, version, roles in (
        ("python-runtime", "3.12.16", ("python",)),
        ("pg-runtime", "18.6", ("postgres", "initdb", "psql", "createdb")),
        ("redis-runtime", "8.8.0", ("redis", "redis-cli")),
    ):
        receipt = shape(document(proofs[name], pins[name]), ("version", "exes", "inventory_sha"))
        require(sha(receipt["inventory_sha"]))
        same(receipt["version"], version)
        same(receipt["exes"], {name: row["files"][name] for name in roles})
    boot = document(proofs["bootstrap"], pins["bootstrap"])
    identity = ("boot", "net", "user", clock_key, "uid", "gid", "pid", "start_ticks")
    same(boot, {"outer": outer, "inner": {k: row["inner"][k] for k in identity},
                "fresh": True, "enforced_seccomp": True, "mounts_reviewed": True,
                "lock": f"/tmp/newapi-perf-baseline-v1-{row['inner']['uid']}.lock",
                "same_uid_flock_exclusive": True, "inherited_socket_count": 0, "proxies": False})
    stem = "/tmp/newapi-chat-supervisor-" + row["run"]
    same(row["layout"], {"checkout_layout": "repository-relative", "checkout": paths["checkout"],
                         "filesystem": "tmpfs",
                         "fresh": True, "root": stem, "cwd": stem + "/work",
                         "HOME": stem + "/home", "TMPDIR": stem + "/tmp", "XDG_CACHE_HOME": stem + "/cache",
                         "body_cache": stem + "/tmp/new-api-body-cache", "body_cache_override": ""})
    return ReviewedStage(raw, external_pin)


def resource_margin(start_free, current_free, *, ready):
    """No monitor here. A future launcher must sample independently or stay stopped."""
    need_free, budget = (MIN_FREE, READY_CAP) if ready else (HARD_FREE, FIXTURE_CAP)
    require(integer(start_free, MIN_FREE + FIXTURE_CAP) and integer(current_free, need_free)
            and max(0, start_free - current_free) <= budget, "fixture-disk-reserve")


def check_roles(stage_row, ready):
    """Externally collected leader and listener evidence. Does not discover or signal processes."""
    outer, before = stage_row["outer"], stage_row["inner"]
    clock_key = "clock" if stage_row["schema"] == CLOCK_GATE + ":stage" else "time"
    after = ready["namespace"]
    bound_namespace(after, starting=False, outer=outer, clock_key=clock_key)
    identity = ("net", "user", clock_key, "boot", "uid", "gid", "pid", "start_ticks")
    same({k: after[k] for k in identity}, {k: before[k] for k in identity})
    resource_margin(before["limits"]["free_bytes"], after["limits"]["free_bytes"], ready=True)
    live = shape(ready["roles"], PORTS)
    pid_set, inode_set = {before["pid"]}, set()
    listener_rows = []
    for role, port in PORTS.items():
        scope = ("boot", "net", "user", clock_key, "uid", "gid", "caps", "nnpriv", "seccomp")
        extra = ("stdout_pipe",) if role == "gateway" else ()
        child = shape(live[role], (*scope, *extra, "pid", "parent", "start_ticks", "exe",
                                   "socket_inode", "family", "bind", "port"))
        if role == "gateway":
            stdout = shape(child["stdout_pipe"], ("inode", "kind", "fd"))
            require(integer(stdout["inode"], 1))
            same(stdout, {"inode": stdout["inode"], "kind": "pipe", "fd": 1})
        same({k: child[k] for k in scope}, {k: before[k] for k in scope})
        same({k: child[k] for k in ("parent", "exe", "family", "bind", "port")},
             {"parent": before["pid"], "exe": stage_row["files"][role],
              "family": "tcp4", "bind": HOST, "port": port})
        pid, inode = child["pid"], child["socket_inode"]
        require(integer(pid, 2) and pid not in pid_set and integer(inode, 1) and inode not in inode_set
                and integer(child["start_ticks"], before["start_ticks"]), "wrong-owner")
        pid_set.add(pid)
        inode_set.add(inode)
        listener_rows.append(["tcp4", HOST, port, inode])
    same(after["listeners"], listener_rows)


def adapter_receipt(reviewed, raw, ready_pin, measured_proofs, *, independent_clock_pin=None):
    """Derive adapter-ready bytes from independently pinned, typed ready observations."""
    require(type(reviewed) is ReviewedStage)
    staged = document(reviewed.raw, reviewed.pin)
    row = shape(document(raw, ready_pin), ("schema", "stage", "measured_at_us", "namespace", "roles",
                "postgres", "redis", "gateway", "fixture", "channels", "abilities", "proofs"))
    version = schema_version(staged["schema"], "stage")
    same(row["schema"], version + ":ready")
    require(row["stage"] == reviewed.pin and integer(row["measured_at_us"], 1))
    require(sha(row["fixture"]))
    proof_keys = ("listeners", "pg", "redis", "gateway", "fixture")
    proofs = shape(row["proofs"], (*proof_keys, "clock-live") if version == CLOCK_GATE else proof_keys)
    evidence_bytes(measured_proofs, proofs)
    check_roles(staged, row)
    if version == CLOCK_GATE:
        require(independent_clock_pin == proofs["clock-live"], "clock-live-authority")
        live_clock(row, staged, measured_proofs["clock-live"], independent_clock_pin)
    else:
        require(independent_clock_pin is None, "legacy-clock")

    pg = dict(shape(row["postgres"], ("build", "pid", "database", "user", "is_recovery", "data",
               "system_id", "address", "port", "version_num", "fsync", "synchronous_commit",
               "full_page_writes", "max_connections")))
    require(match(pg.pop("system_id"), "[1-9][0-9]{15,23}"))
    same(pg, {"build": "18.6", "pid": row["roles"]["postgres"]["pid"], "database": "coreupgrade",
              "user": "qa", "data": staged["layout"]["root"] + "/pgdata", "is_recovery": False,
              "address": HOST, "port": PORTS["postgres"], "version_num": 180006, "fsync": "on",
              "synchronous_commit": "on", "full_page_writes": "on", "max_connections": 100})
    redis = dict(shape(row["redis"], ("pid", "run_id", "address", "port", "data", "version",
                  "appendonly", "appendfsync", "group_exists", "queue")))
    require(gitid(redis.pop("run_id")))
    same(redis, {"pid": row["roles"]["redis"]["pid"], "address": HOST, "port": PORTS["redis"],
                 "data": staged["layout"]["root"] + "/redis", "version": "8.8.0", "appendonly": "yes",
                 "appendfsync": "everysec", "group_exists": True, "queue": [0, 0, 0]})
    same(row["gateway"], {"pid": row["roles"]["gateway"]["pid"], "mode": "speed_first",
                          "node": "master", "migration": "serve", "fresh_data": True,
                          "db": "coreupgrade", "log_db": "coreupgrade", "pg_port": PORTS["postgres"],
                          "redis_port": PORTS["redis"], "sqlite_files": 0, "prior_receipts": 0,
                          "channel_key_is_fixture": True, "options_default": True,
                          "plugins_disabled": True, "chat_to_responses_disabled": True,
                          "body_cache_override": "", "hot_user": 5301, "hot_token": 5401,
                          "reservation_mode": "off", "readyz": True})
    same(row["channels"], [[5501, 1, "http://127.0.0.1:56564", MODEL]])
    same(row["abilities"], [[5501, "default", MODEL]])
    observed = {
        "listeners": {"namespace": row["namespace"], "roles": row["roles"]},
        "pg": row["postgres"], "redis": row["redis"], "gateway": row["gateway"],
        "fixture": {"fixture_sha": row["fixture"], "synthetic_only": True,
                    "users": [5301, 5302], "tokens": [5401, 5402],
                    "channels": row["channels"], "abilities": row["abilities"]},
    }
    for key, anticipated in observed.items():
        same(document(measured_proofs[key], proofs[key]), anticipated)
    receipt = canonical({"revision": staged["revision"], "pids": {k: v["pid"] for k, v in row["roles"].items()},
                      "fixture": row["fixture"], "seed": staged["files"]["seed"],
                      "gateway": staged["files"]["gateway"], "combined": "speed_first",
                      "go": "go1.27.5 linux/amd64", "tags": ["api_only", "core_upgrade_qa"],
                      "postgres": [180006, "on", "on", "on"], "redis": ["8.8.0", "yes", "everysec"],
                      "queue": [0, 0, 0], "channels": row["channels"], "abilities": row["abilities"],
                      "prior_receipts": 0, "synthetic_only": True})
    return ReviewedReady(raw, ready_pin, reviewed.pin, receipt, independent_clock_pin)


def check_one_offer(staged, ready_sample, plan_raw, independent_plan_pin, ack_raw, independent_ack_pin,
                    now_us):
    """Check the owner's pre-offer pin; does not generate a plan, key or request."""
    require(type(staged) is ReviewedStage and type(ready_sample) is ReviewedReady
            and staged.pin == ready_sample.stage_pin)
    stage_row = document(staged.raw, staged.pin)
    plan = shape(document(plan_raw, independent_plan_pin), ("schema", "revision", "fixture_id", "mode",
                                                           "offer_us", "outer_ns", "inner_ns", "pins", "pids"))
    ready = document(ready_sample.raw, ready_sample.pin)
    version = schema_version(stage_row["schema"], "stage")
    same(ready["schema"], version + ":ready")
    if version == CLOCK_GATE:
        binding = {"clock": stage_row["outer"]["clock"], "clock_live": ready_sample.clock_pin}
        require(sha(ready_sample.clock_pin) and ready["proofs"]["clock-live"] == ready_sample.clock_pin)
        same(ready["namespace"]["clock"], binding["clock"])
    else:
        binding = {"clock": {"boot": stage_row["outer"]["boot"], "time": stage_row["outer"]["time"]}}
    ack = shape(document(ack_raw, independent_ack_pin), ("schema", "stage", "ready", "plan",
                                                        "acknowledged_us", *binding))
    same({k: v for k, v in ack.items() if k != "acknowledged_us"},
         {"schema": version + ":ack", "stage": staged.pin, "ready": ready_sample.pin,
          "plan": independent_plan_pin, **binding})
    receipt = ready_sample.receipt
    require(match(plan["fixture_id"], r"coreqa:[a-f0-9]{12}:hot:long:0"))
    require(integer(plan["offer_us"], 1) and integer(now_us, 1)
            and integer(ack["acknowledged_us"], ready["measured_at_us"])
            and ack["acknowledged_us"] <= now_us < plan["offer_us"]
            and plan["offer_us"] - ready["measured_at_us"] <= LEAD, "offer-expired-or-distant")
    files = stage_row["files"]
    exact_pins = {k: files[k] for k in (*PORTS, "supervisor", "seed", "python", "cadence")}
    exact_pins.update({"producer": files["adapter"], "receiver": files["adapter"],
                       "recorder": files["adapter"], "fixture": ready["fixture"],
                       "admission": digest(receipt)})
    same({k: v for k, v in plan.items() if k not in ("fixture_id", "offer_us")},
         {"schema": "coreqa-chat-hop-v1", "revision": stage_row["revision"], "mode": "clean",
          "outer_ns": stage_row["outer"]["net"], "inner_ns": stage_row["inner"]["net"],
          "pids": {role: ready["roles"][role]["pid"] for role in PORTS}, "pins": exact_pins})
    return ReviewedOffer(plan_raw, independent_plan_pin, staged.pin, ready_sample.pin,
                         ack_raw, independent_ack_pin, version, ready_sample.clock_pin)


def text_bytes(value):
    require(type(value) is str, "bad-text")
    try:
        return value.encode("utf-8")
    except UnicodeError:
        raise Refusal("bad-text") from None


def ticks(events, lower, upper, count):
    require(type(events) is list and 1 <= len(events) <= count, "event-count")
    stamps = []
    for event in events:
        require(type(event) is list and len(event) == 3 and integer(event[0], lower)
                and event[0] <= upper and event[1] in ("", "message")
                and 0 < len(text_bytes(event[2])) <= JSON_LIMIT, "event-shape")
        lower = event[0]
        stamps.append(lower)
    return stamps


def verify_stream(plan, source, client):
    """Re-derive the exact clean adapter verdict from its two original, decoded SSE arrays."""
    shape(source, ("events", "writes", "requests", "arrival_us", "marker", "body_sha", "id", "nonce",
                   "status", "origin_us", "write_eof_start_us", "write_eof_us"))
    shape(client, ("events", "complete", "start_us", "marker", "body_sha", "status", "headers_us",
                   "request_id", "eof_us", "response_sha", "remaining"))
    same({k: source[k] for k in ("requests", "marker", "status")},
         {"requests": 1, "marker": plan["fixture_id"], "status": 200})
    same({k: client[k] for k in ("marker", "status", "complete", "remaining")},
         {"marker": plan["fixture_id"], "status": 200, "complete": True, "remaining": 0})
    request = {"model": MODEL, "messages": [{"role": "user", "content": plan["fixture_id"]}],
               "max_tokens": 16, "stream": True, "stream_options": {"include_usage": True}}
    require(client["body_sha"] == digest(canonical(request)) and sha(client["response_sha"])
            and sha(source["body_sha"]), "bad-body-evidence")
    request_id, source_id, nonce = client["request_id"], source["id"], source["nonce"]
    require(match(request_id, "[0-9]{23}[a-f0-9]{8}[A-Za-z0-9]{8}") and request_id != source_id
            and match(source_id, "chatcmpl-coreqa-[a-f0-9]{32}") and match(nonce, "[a-f0-9]{12}"),
            "capture-identity")
    offer = plan["offer_us"]
    begin, headers, eof = (client[k] for k in ("start_us", "headers_us", "eof_us"))
    arrival, origin, eof_start, eof_end = (source[k] for k in
        ("arrival_us", "origin_us", "write_eof_start_us", "write_eof_us"))
    require(all(integer(t, offer) for t in (begin, headers, arrival, origin, eof_start, eof_end, eof))
            and begin <= arrival <= origin and begin <= headers <= eof and begin - offer <= P // 4
            and origin <= eof_start <= eof_end <= origin + 8*P + P//4
            and eof <= origin + 9*P, "capture-clock")
    gen = ticks(source["events"], origin, eof_start, 9)
    require(len(gen) == 9 and all(0 <= t - (origin + (i+1)*P) <= P//4 for i, t in enumerate(gen[:8])),
            "source-clock")
    writes = source["writes"]
    require(type(writes) is list and len(writes) == 9, "source-write-count")
    last_write = origin
    for i, pair in enumerate(writes, 1):
        require(type(pair) is list and len(pair) == 2, "source-write")
        at, n = pair
        require(integer(n, 1) and n == i and integer(at, max(last_write, gen[i-1]))
                and at <= min(eof_start, origin + min(i,8)*P + P//4), "source-write-clock")
        last_write = at

    parts = [nonce, "广", "州", "1", "2", "3", "4"]
    identity = {"id": source_id, "model": MODEL, "object": "chat.completion.chunk", "created": 1}
    usage = {"prompt_tokens": 128, "completion_tokens": 16, "total_tokens": 144}
    frames = [identity | {"choices": [{"index": 0, "delta": {"content": p}, "finish_reason": None}]}
              for p in parts]
    frames.append(identity | {"choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
                              "usage": usage})
    expected_src = [canonical(f).decode() for f in frames] + ["[DONE]"]
    require([event[2] for event in source["events"]] == expected_src
            and all(e[1] == "" for e in source["events"]), "source-events")

    ticks(client["events"], headers, eof, 64)
    lengths, expected = [len(text_bytes(p)) for p in parts], text_bytes("".join(parts))
    boundaries = [sum(lengths[:i+1]) for i in range(len(parts))]
    milestones, position, first = [], 0, None
    stop = usage_seen = done = False
    last = None
    for index, (at, _, payload) in enumerate(client["events"]):
        if payload == "[DONE]":
            require(usage_seen and at >= gen[8] and index == len(client["events"])-1,
                    "bad-terminal")
            done, last = True, at
            break
        frame = parse_object(text_bytes(payload))
        require(not usage_seen and frame.get("error") is None and frame.get("id") == source_id
                and frame.get("model") == MODEL and frame.get("object") == identity["object"],
                "client-frame-identity")
        choices = frame.get("choices")
        require(type(choices) is list and len(choices) <= 1, "client-choice")
        if choices:
            choice = choices[0]
            require(type(choice) is dict and integer(choice.get("index")) and choice["index"] == 0
                    and not stop, "client-choice")
            delta = choice.get("delta")
            require(type(delta) is dict and delta.keys() <= {"role","content"}
                    and delta.get("role") in (None,"assistant"), "client-delta")
            content = delta.get("content")
            if content not in (None, ""):
                new = text_bytes(content)
                require(expected.startswith(new, position), "client-marker")
                first = at if first is None else first
                position += len(new)
                latest = next(i for i, end in enumerate(boundaries) if position <= end)
                require(at >= gen[latest], "client-before-generation")
                while len(milestones) < len(parts) and boundaries[len(milestones)] <= position:
                    milestones.append(at)
            if choice.get("finish_reason") is not None:
                require(choice["finish_reason"] == "stop" and len(milestones) == len(parts)
                        and at >= gen[7], "client-finish")
                stop = True
        if frame.get("usage") is not None:
            require(stop, "usage-before-finish")
            same(frame["usage"], usage)
            usage_seen = True
    require(done and stop and usage_seen and first is not None and last is not None, "incomplete-stream")
    late = [i for i, t in enumerate(milestones)
            if t > min(gen[i] + 5*P//8, origin + (i+1)*P + 3*P//4)]
    require(not late and last <= min(gen[7] + 5*P//8, origin + 8*P + 3*P//4), "late-stream")
    return {"mode": "clean", "gateway_id": request_id, "source_id": source_id, "client_id": source_id,
            "id_preserved": True, "native_identity": "exact", "source_end": "done", "client_end": "done",
            "late_ticks": [], "source_arrival_us": arrival - offer, "source_ready_us": origin - offer,
            "source_write_eof_start_us": eof_start - offer, "source_write_eof_us": eof_end - offer,
            "first_us": first - offer, "milestones_us": [t - offer for t in milestones],
            "last_us": last - offer, "eof_us": eof - offer, "expected_control": True,
            "clean_cadence": True, "capacity_claim": False, "local_settlement": "not-checked"}


def access_row(stdout_raw, request_id):
    """Project only normal Gin lines. Count all candidate POSTs before validating identity."""
    require(stdout_raw.endswith(b"\n") and b"\r" not in stdout_raw and b"\0" not in stdout_raw,
            "stdout-not-complete")
    try:
        lines = stdout_raw.decode("utf-8").split("\n")
    except UnicodeError:
        raise Refusal("stdout-encoding") from None
    found = []
    for line in lines:
        if not line.startswith("[GIN]"):
            continue
        fields = [item.strip() for item in line.split("|", 6)]
        require(len(fields) == 7 and match(fields[0], r"\[GIN\] [0-9/]+ - [0-9:]+"), "stdout-access-shape")
        tail = fields[6].split(None, 1)
        require(len(tail) == 2, "stdout-method-path")
        method, path = tail
        try:
            route = posixpath.normpath("/" + unquote(path.split("?",1)[0], errors="strict").lstrip("/"))
        except UnicodeError:
            raise Refusal("stdout-route-encoding") from None
        if method == "POST" and route == PROTOCOL:
            found.append((path, fields[2], fields[3], fields[5]))
    same(found, [(PROTOCOL, request_id, "200", HOST)])


def verify_close(close_raw, independent_close_pin, offered, ready_sample, *,
                 capture_close_bytes, capture_pin, capture_parts, result_raw, result_pin,
                 capture_observed_raw, capture_observed_pin, stdout_raw, stdout_extent_raw,
                 stdout_extent_pin, stop_raw, stop_pin):
    """Verify one matching stream, separately collected gateway extent, and chronological close."""
    require(type(offered) is ReviewedOffer and type(ready_sample) is ReviewedReady
            and offered.stage_pin == ready_sample.stage_pin and offered.ready_pin == ready_sample.pin)
    plan = document(offered.raw, offered.pin)
    ready = document(ready_sample.raw, ready_sample.pin)
    owner = document(offered.ack_raw, offered.ack_pin)
    version = schema_version(ready["schema"], "ready")
    require(offered.version == version and owner["schema"] == version + ":ack"
            and owner["plan"] == offered.pin and owner["ready"] == offered.ready_pin
            and owner["stage"] == offered.stage_pin and integer(owner["acknowledged_us"], ready["measured_at_us"]))
    domain = {}
    if version == CLOCK_GATE:
        domain = {"clock": ready["namespace"]["clock"], "clock_live": ready_sample.clock_pin}
        require(sha(ready_sample.clock_pin) and offered.clock_pin == ready_sample.clock_pin
                and ready["proofs"]["clock-live"] == ready_sample.clock_pin, "clock-live-authority")
        same({k: owner[k] for k in domain}, domain)
    capture = shape(document(capture_close_bytes, capture_pin), ("plan", "started", "issues", "source", "client"))
    require(capture["plan"] == offered.pin and all(sha(capture[k]) for k in ("started", "source", "client"))
            and capture["issues"] == [], "incomplete-capture")
    evidence_bytes(capture_parts, {key: capture[key] for key in ("started", "source", "client")})
    began = shape(document(capture_parts["started"], capture["started"]), ("plan", "at"))
    require(began["plan"] == offered.pin and integer(began["at"], owner["acknowledged_us"])
            and began["at"] < plan["offer_us"], "started-before-approval")
    source = document(capture_parts["source"], capture["source"])
    client = document(capture_parts["client"], capture["client"])
    derived = verify_stream(plan, source, client)
    result_clock = {"schema": version + ":adapter-result", **domain} if domain else {}
    envelope = shape(document(result_raw, result_pin), ("plan", "capture_close", "result", *result_clock))
    require(envelope["plan"] == offered.pin and envelope["capture_close"] == capture_pin, "wrong-result-source")
    same({k: envelope[k] for k in result_clock}, result_clock)
    same(envelope["result"], derived)

    observed = shape(document(capture_observed_raw, capture_observed_pin),
                     ("schema", "ack", "plan", "capture_close", "clock", "observed_us"))
    same({k: v for k, v in observed.items() if k != "observed_us"},
         {"schema": version + ":capture-observed", "ack": offered.ack_pin, "plan": offered.pin,
          "capture_close": capture_pin, "clock": owner["clock"]})
    require(integer(observed["observed_us"], max(client["eof_us"], source["write_eof_us"])),
            "capture-observed-before-eof")

    stop_version = {"schema": version + ":stop"} if domain else {}
    stopped = shape(document(stop_raw, stop_pin),
                    ("at_us", "actions", "listeners", "forced", "ns", "clock", *stop_version))
    same({k: stopped[k] for k in ("listeners", "forced", "ns", "clock", *stop_version)},
         {"listeners": [], "forced": False, "ns": ready["namespace"]["net"],
          "clock": owner["clock"], **stop_version})
    require(type(stopped["actions"]) is list and len(stopped["actions"]) == 3)
    prev = observed["observed_us"]
    for action, role in zip(stopped["actions"], ("gateway", "redis", "postgres")):
        shape(action, ("role", "pid", "start_ticks", "exit", "signal_us", "exit_observed_us"))
        identity = ready["roles"][role]
        same({k: action[k] for k in ("role", "pid", "start_ticks", "exit")},
             {"role": role, "pid": identity["pid"], "start_ticks": identity["start_ticks"], "exit": 0})
        require(integer(action["signal_us"], prev) and integer(action["exit_observed_us"], action["signal_us"]),
                "stop-before-verified-close")
        prev = action["exit_observed_us"]
    require(integer(stopped["at_us"], prev), "stop-observed-before-exit")

    extent = shape(document(stdout_extent_raw, stdout_extent_pin),
                   ("schema", "plan", "ready", "clock", "gateway", "sha", "range", "opened_us",
                    "eof_us", "sealed_us", "gaps", "sole_writer", "from_spawn_to_eof", "merged_stderr"))
    identity = ready["roles"]["gateway"]
    same({k: extent[k] for k in ("schema", "plan", "ready", "clock", "gateway", "range", "gaps",
                                  "sole_writer", "from_spawn_to_eof", "merged_stderr")},
         {"schema": version + ":stdout", "plan": offered.pin, "ready": offered.ready_pin,
          "clock": owner["clock"], "gateway": {k: identity[k] for k in ("pid", "start_ticks", "exe", "stdout_pipe")},
          "range": [0, len(stdout_raw)], "gaps": 0, "sole_writer": True, "from_spawn_to_eof": True,
          "merged_stderr": False})
    pinned(stdout_raw, extent["sha"], STDOUT_LIMIT)
    gateway_stop = stopped["actions"][0]
    require(integer(extent["opened_us"], 1) and extent["opened_us"] <= ready["measured_at_us"]
            and integer(extent["eof_us"], gateway_stop["signal_us"])
            and integer(extent["sealed_us"], max(extent["eof_us"], gateway_stop["exit_observed_us"])),
            "stdout-chronology")
    access_row(stdout_raw, derived["gateway_id"])

    close = shape(document(close_raw, independent_close_pin), ("schema", "stage", "ready", "ack", "plan",
                     "capture_close", "capture_observed", "adapter_result", "stdout_extent", "lifecycle", "at_us", *domain))
    same({k: v for k, v in close.items() if k != "at_us"},
         {"schema": version + ":close", "stage": offered.stage_pin, "ready": offered.ready_pin, "ack": offered.ack_pin,
          "plan": offered.pin, "capture_close": capture_pin, "capture_observed": capture_observed_pin,
          "adapter_result": result_pin, "stdout_extent": stdout_extent_pin, "lifecycle": stop_pin, **domain})
    require(integer(close["at_us"], max(stopped["at_us"], extent["sealed_us"]))
            and close["at_us"] <= plan["offer_us"] + 45_000_000, "unbounded-close")


if __name__ == "__main__":
    raise SystemExit("Verifier library only. No launcher or live credentials. See SUPERVISOR-PREFLIGHT.md.")
