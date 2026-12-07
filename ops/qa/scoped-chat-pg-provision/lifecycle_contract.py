"""Unrun contract helpers for one owned PG18.6 capsule, never a launcher.

No adapter is shipped: validated data describes approved bytes and ordering,
not proof of process custody, SQL ACLs, isolation or successful accounting.
"""

from dataclasses import dataclass, field
from enum import Enum
import hashlib
import json
import os
from pathlib import Path
import re
import stat


FORMAT = "newapi-scoped-chat-lifecycle-v1"
INVENTORY = "artifacts/lifecycle-runtime.json"
SOURCE = "source/ops/qa/scoped-chat-pg-provision/lifecycle_contract.py"
DEPENDENCIES = "artifacts/lifecycle-dependency-review.json"
TEST = "runtime/tests/scoped-chat-original-pg.test"
TOOLS = tuple("runtime/pg18.6/bin/" + name for name in
              ("initdb", "postgres", "pg_ctl", "psql", "pg_isready", "pg_controldata"))
TEST_ARGS = ("-test.run=^TestScopedChatOriginalPGFreshHold$", "-test.count=1",
             "-test.parallel=1", "-test.timeout=60s")
DATABASE = "newapi_scoped_original_qa"
LOGIN = "newapi_scoped_original_runtime"
PG_VERSION = 180006
HEX64 = re.compile(r"[0-9a-f]{64}\Z")
HEX40 = re.compile(r"[0-9a-f]{40}\Z")
RUNTIME_ADAPTER_IMPLEMENTED = False


class Refused(ValueError):
    """Fixed non-secret reason only; never include caller input in errors."""


def require(condition, reason):
    if not condition:
        raise Refused(reason)


def exact_fields(value, fields):
    require(type(value) is dict and set(value) == set(fields), "unexpected-fields")


def unique_object(pairs):
    value = {}
    for key, item in pairs:
        require(key not in value, "duplicate-field")
        value[key] = item
    return value


def digest(value):
    return type(value) is str and HEX64.fullmatch(value) is not None


def validate_inventory(raw, outer):
    """Outer bytes must ALREADY have passed the approved launcher contract.

    The immutable image covers the interpreter/OS/loader. Its reviewed closure
    also covers all ELF dependencies and PostgreSQL share/extension files.
    Hashes and version labels do not establish dependency completeness alone.
    """
    require(type(raw) is bytes and 0 < len(raw) <= 2 << 20, "inventory-size")
    require(type(outer) is dict and type(outer.get("files")) is dict, "outer-contract-required")
    files = outer["files"]
    require(INVENTORY in files and SOURCE in files, "lifecycle-files-unpinned")
    require(hashlib.sha256(raw).hexdigest() == files[INVENTORY].get("sha256"), "inventory-unpinned")
    try:
        cfg = json.loads(raw, object_pairs_hook=unique_object)
    except (UnicodeDecodeError, json.JSONDecodeError, RecursionError):
        raise Refused("inventory-json") from None
    exact_fields(cfg, ("format", "image", "source_sha", "source_tree", "postgres_version_num",
                       "runtime_files", "dependency_review_sha256", "test_build"))
    require(cfg["format"] == FORMAT, "inventory-format")
    require(type(cfg["image"]) is str and
            re.fullmatch(r"[a-z0-9][a-z0-9./_-]*@sha256:[0-9a-f]{64}", cfg["image"]) is not None and
            cfg["image"] == outer.get("image"), "image-identity")
    for key in ("source_sha", "source_tree"):
        require(type(cfg[key]) is str and HEX40.fullmatch(cfg[key]) is not None and
                cfg[key] == outer.get(key), "source-identity")
    require(type(cfg["postgres_version_num"]) is int and cfg["postgres_version_num"] == PG_VERSION,
            "postgres-version")
    require(digest(cfg["dependency_review_sha256"]) and DEPENDENCIES in files and
            files[DEPENDENCIES].get("sha256") == cfg["dependency_review_sha256"], "dependency-review-required")
    runtime = cfg["runtime_files"]
    require(type(runtime) is list and 7 <= len(runtime) <= 20000 and
            all(type(path) is str for path in runtime), "runtime-inventory-shape")
    require(runtime == sorted(set(runtime)), "runtime-inventory-order")
    require(set(runtime) == {path for path in files if path.startswith("runtime/")}, "runtime-inventory-incomplete")
    require(set(TOOLS) | {TEST} <= set(runtime), "runtime-tool-missing")
    require(any(path.startswith("runtime/pg18.6/lib/") for path in runtime) and
            any(path.startswith("runtime/pg18.6/share/") for path in runtime), "runtime-closure-missing")
    for path in runtime:
        require(path == TEST or path in TOOLS or path.startswith(("runtime/pg18.6/lib/", "runtime/pg18.6/share/")),
                "runtime-path-unapproved")
        require(re.fullmatch(r"[A-Za-z0-9_@.+/-]+", path) is not None and
                all(part not in ("", ".", "..") for part in path.split("/")), "runtime-path-invalid")
        exact_fields(files[path], ("sha256", "mode"))
        require(digest(files[path]["sha256"]), "runtime-digest-invalid")
        expected = ("0555",) if path in TOOLS or path == TEST else ("0444", "0555")
        require(files[path]["mode"] in expected, "runtime-mode-invalid")
    build = cfg["test_build"]
    exact_fields(build, ("package", "tag", "go_version", "source_sha", "source_tree", "path", "sha256", "args"))
    require(build == {"package": "./e2e/billingrecovery", "tag": "scoped_chat_original_pg_qa",
                      "go_version": "go1.27.4", "source_sha": cfg["source_sha"], "source_tree": cfg["source_tree"],
                      "path": TEST, "sha256": files[TEST]["sha256"], "args": list(TEST_ARGS)}, "test-build-identity")
    return cfg


def verify_runtime_files(root, outer, raw):
    """Recheck actual regular-file bytes/modes before a future fixed exec.

    Caller must already hold the launcher's private read-only stage mount.
    This recheck cannot establish mount custody or an ELF dependency closure.
    """
    inventory = validate_inventory(raw, outer)
    require(isinstance(root, Path), "stage-path-required")
    require(root.is_absolute() and root.resolve(strict=True) == root, "stage-path-canonical")
    total_bytes = 0
    for rel in inventory["runtime_files"]:
        path = root / rel
        for parent in path.parents:
            if parent == root:
                break
            require(stat.S_ISDIR(parent.lstat().st_mode), "runtime-parent-linked")
        before = path.lstat()
        require(stat.S_ISREG(before.st_mode) and before.st_nlink == 1, "runtime-not-regular")
        total_bytes += before.st_size
        require(0 < before.st_size <= 256 << 20 and total_bytes <= 2 << 30, "runtime-size-budget")
        require(format(stat.S_IMODE(before.st_mode), "04o") == outer["files"][rel]["mode"], "runtime-mode-changed")
        fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC)
        with os.fdopen(fd, "rb") as stream:
            opened = os.fstat(stream.fileno())
            require((opened.st_dev, opened.st_ino, opened.st_size, opened.st_mtime_ns, opened.st_ctime_ns) ==
                    (before.st_dev, before.st_ino, before.st_size, before.st_mtime_ns, before.st_ctime_ns), "runtime-raced")
            actual = hashlib.file_digest(stream, "sha256").hexdigest()
            after = os.fstat(stream.fileno())
        require((after.st_size, after.st_mtime_ns, after.st_ctime_ns) ==
                (opened.st_size, opened.st_mtime_ns, opened.st_ctime_ns) and
                actual == outer["files"][rel]["sha256"], "runtime-bytes-changed")


@dataclass(frozen=True, repr=False)
class SealedIdentity:
    """Data from live installer observations; not permission/authority itself."""

    system_id: str
    database_oid: int
    login_oid: int
    control_owner_oid: int
    generation: int
    fence_nonce: str = field(repr=False)
    password: str = field(repr=False)
    port: int

    def restricted_test_environment(self):
        require(type(self.system_id) is str and re.fullmatch(r"[1-9][0-9]{0,19}", self.system_id) is not None
                and int(self.system_id) < 2**64, "system-identity-invalid")
        oids = (self.database_oid, self.login_oid, self.control_owner_oid)
        require(all(type(oid) is int and 0 < oid < 2**32 for oid in oids) and
                self.login_oid != self.control_owner_oid, "role-identity-invalid")
        require(type(self.generation) is int and self.generation == 1, "generation-invalid")
        require(digest(self.fence_nonce) and self.fence_nonce != "0" * 64, "fence-invalid")
        require(type(self.password) is str and re.fullmatch(r"[0-9a-f]{64}", self.password) is not None
                and self.password != "0" * 64, "password-invalid")
        require(type(self.port) is int and 1024 <= self.port <= 65535, "port-invalid")
        # Only fresh random hex passwords; no user DSN, inherited PG*/SQL_DSN,
        # LD_*, PYTHON*, HOME, PATH, locale file or caller argv gets forwarded.
        return {
            "LANG": "C", "LC_ALL": "C", "TZ": "UTC", "GOTRACEBACK": "none",
            "TEST_SCOPED_CHAT_ORIGINAL_PG": "owned-disposable-original-owner-no-egress",
            "TEST_SCOPED_CHAT_EXTERNAL_E2E": "same-request-original-wallet-isolated-pg18.6",
            "TEST_SCOPED_CHAT_RUNTIME_DSN": f"postgresql://{LOGIN}:{self.password}@127.0.0.1:{self.port}/{DATABASE}?sslmode=disable",
            "TEST_SCOPED_CHAT_PG_SYSTEM_ID": self.system_id,
            "TEST_SCOPED_CHAT_PG_DATABASE_OID": str(self.database_oid),
            "TEST_SCOPED_CHAT_PG_LOGIN_OID": str(self.login_oid),
            "TEST_SCOPED_CHAT_PG_CONTROL_OWNER_OID": str(self.control_owner_oid),
            "TEST_SCOPED_CHAT_PG_GENERATION": "1",
            "TEST_SCOPED_CHAT_PG_FENCE_NONCE": self.fence_nonce,
        }


class Stage(str, Enum):
    UNVERIFIED = "unverified"
    INVENTORY = "inventory-verified"
    CLUSTER = "fresh-owned-cluster"
    SCHEMA = "schema-acl-installed"
    SEALED = "live-identity-sealed"
    READY = "installer-disconnected"
    TEST = "test-started-once"
    TERMINAL = "test-terminal"
    DRAIN = "draining"
    REAPED = "owned-process-reaped"
    CLOSED = "closed"


NEXT = {
    Stage.UNVERIFIED: Stage.INVENTORY, Stage.INVENTORY: Stage.CLUSTER,
    Stage.CLUSTER: Stage.SCHEMA, Stage.SCHEMA: Stage.SEALED,
    Stage.SEALED: Stage.READY, Stage.READY: Stage.TEST,
    Stage.TEST: Stage.TERMINAL, Stage.TERMINAL: Stage.DRAIN,
    Stage.DRAIN: Stage.REAPED, Stage.REAPED: Stage.CLOSED,
}
FAILURES = frozenset(("inventory", "isolation", "initdb", "postmaster", "schema", "acl", "identity",
                      "installer-session", "test", "test-timeout", "cancelled", "drain", "reap", "adapter-unavailable"))


@dataclass
class CapsuleSequence:
    """Pure order checker, not an execution adapter or a runtime attestation."""

    stage: Stage = Stage.UNVERIFIED
    test_starts: int = 0
    failure: str | None = None

    def advance(self, target):
        require(isinstance(target, Stage) and NEXT.get(self.stage) == target, "invalid-stage-transition")
        require(self.failure is None or target in (Stage.REAPED, Stage.CLOSED), "failed-sequence-reentry")
        if target == Stage.TEST:
            require(self.test_starts == 0, "test-replay-refused")
            self.test_starts = 1
        self.stage = target

    def fail(self, reason):
        require(type(reason) is str and reason in FAILURES, "failure-category-invalid")
        require(self.stage not in (Stage.REAPED, Stage.CLOSED), "sequence-already-closed")
        if self.failure is None:
            self.failure = reason
        self.stage = Stage.DRAIN

    def contract_receipt(self):
        # Never serialize the sealed identity or child stdout/stderr. A pure
        # contract fixture must never be mistaken for an executed PASS receipt.
        return {"format": FORMAT, "kind": "source-contract-only", "runtime_verified": False,
                "stage": self.stage.value, "test_start_transitions": self.test_starts,
                "failure_category": self.failure, "acceptance": "not-run"}


def require_runtime_adapter():
    # Intentionally unconditional until a separately reviewed fixed adapter,
    # approved OCI image/runtime files, SQL binding and source checkpoint exist.
    raise Refused("adapter-unavailable")
