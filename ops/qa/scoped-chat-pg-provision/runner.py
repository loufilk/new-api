"""Dormant same-capsule fixed PG fixture orchestration; source only.

No CLI, arbitrary execution entry or external targets. The launcher, guest
entrypoint and owned-bootstrap APIs are composed as source but unqualified;
all checked-in execution gates stay disabled.
"""

import ctypes
from dataclasses import dataclass
import hashlib
import json
import os
from pathlib import Path
import re
import selectors
import signal
import stat
import subprocess
import time


RUNNER_ENABLED = False
FORMAT = "newapi-scoped-chat-provision-receipt-v1"
STAGE = Path("/fixture")
OUTPUT = Path("/output")
RUNNER_PATH = "source/ops/qa/scoped-chat-pg-provision/runner.py"
RECEIPT_PATH = "source/ops/qa/scoped-chat-pg-provision/receipt.py"
TEST_PATH = "runtime/tests/scoped-chat-original-pg.test"
POSTGRES_PATH = "runtime/pg18.6/bin/postgres"
SCHEMA_ARTIFACT = "artifacts/base-source.json"
TEST_ARGS = ("-test.run=^TestScopedChatOriginalPGFreshHold$", "-test.count=1",
             "-test.parallel=1", "-test.timeout=60s")
MARKER = b"scoped_chat_external_e2e_wrapper_verified_v1"
PHASES = ("roles", "read_runtime_oid", "schema", "seal", "runtime_readback")
PORT = 56565
VERSION = 180006
TEST_CAPTURE = 64 << 10
TEST_REAP_RESERVE = 5
PG_DRAIN_RESERVE = 17
RECEIPT_MARGIN = 3
RUN_BUDGET = 165


class Refused(ValueError):
    """Fixed categorical metadata only; never carry child outputs or secrets."""


def require(ok, reason):
    if not ok:
        raise Refused(reason)


@dataclass(frozen=True)
class Budgets:
    work_end: float
    test_reap_end: float
    pg_drain_end: float
    hard_end: float

    @staticmethod
    def until(outer_end):
        now = time.monotonic()
        require(type(outer_end) in (int, float) and now < outer_end <= now + 180,
                "missing bounded outer deadline")
        hard = min(outer_end, now + RUN_BUDGET)
        pg_drain = hard - RECEIPT_MARGIN
        test_reap = pg_drain - PG_DRAIN_RESERVE
        work = test_reap - TEST_REAP_RESERVE
        require(work > now, "cleanup reserve unavailable")
        return Budgets(work, test_reap, pg_drain, hard)


def _read_pinned(rel, outer, max_size):
    path = STAGE / rel
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK)
    try:
        entry = os.fstat(fd)
        spec = outer["files"][rel]
        require(stat.S_ISREG(entry.st_mode) and entry.st_nlink == 1 and 0 < entry.st_size <= max_size
                and format(stat.S_IMODE(entry.st_mode), "04o") == spec["mode"]
                and not entry.st_mode & 0o222, "pinned file identity")
        with os.fdopen(os.dup(fd), "rb") as stream:
            digest = hashlib.file_digest(stream, "sha256").hexdigest()
        require(digest == spec["sha256"], "pinned file digest mismatch")
        os.lseek(fd, 0, os.SEEK_SET)
        return fd
    except BaseException:
        os.close(fd)
        raise


def _owned_session_members(leader):
    """Observe IDs in exactly one session; never use observations to kill PIDs."""
    result = set()
    for process in Path("/proc").iterdir():
        if not process.name.isdecimal():
            continue
        try:
            raw = (process / "stat").read_text(encoding="utf-8", errors="surrogateescape")
        except (FileNotFoundError, ProcessLookupError):
            continue
        # Split after the final ')'; comm can itself contain whitespace/parens.
        left, separator, right = raw.rpartition(")")
        fields = right.split()
        require(separator and len(fields) >= 4 and left.split(" ", 1)[0] == process.name,
                "process observation incomplete")
        if int(fields[3]) == leader:
            result.add(int(process.name))
    return result


def _direct_child_ids():
    task = Path("/proc/self/task") / str(os.getpid()) / "children"
    return {int(item) for item in task.read_text(encoding="ascii").split()}


class _Subreaper:
    """Observe reparented descendants even if they escaped the test session.

    The surrounding CLI must be single-threaded. We never adopt another
    service, scan-to-kill individual processes, or assert closure after an
    unexpected reparenting. Outer capsule custody handles unknown remnants.
    """

    def __enter__(self):
        require(len(list(Path("/proc/self/task").iterdir())) == 1,
                "single-threaded descendant custody required")
        self._libc = ctypes.CDLL(None, use_errno=True)
        old = ctypes.c_int()
        require(self._libc.prctl(37, ctypes.byref(old), 0, 0, 0) == 0 and old.value in (0, 1),
                "cannot observe child subreaper state")
        self._old = old.value
        require(self._libc.prctl(36, 1, 0, 0, 0) == 0, "child subreaper unavailable")
        return self

    def __exit__(self, _kind, cause, _tb):
        if self._libc.prctl(36, self._old, 0, 0, 0) != 0:
            if cause is None:
                raise Refused("child subreaper restore failed")
            cause.add_note("child subreaper restore unconfirmed")


def _observe_exit(pidfd):
    return os.waitid(os.P_PIDFD, pidfd, os.WEXITED | os.WNOHANG | os.WNOWAIT)


def _stop_test_group(process, pidfd, deadline):
    # `process` has NOT been reaped. The direct child ID remains reserved.
    # The startup-created group/session must still match it before killpg.
    # Nothing is signaled by a process name, listener or adopted ID.
    require(os.getpgid(process.pid) == process.pid == os.getsid(process.pid),
            "fixture group custody lost")
    if _observe_exit(pidfd) is None or _owned_session_members(process.pid) - {process.pid}:
        try:
            os.killpg(process.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass  # Verify observed exit and session below; never try another ID.
    while time.monotonic() < deadline:
        if _observe_exit(pidfd) is not None:
            # A nested child orphan may now be adopted by this subreaper.
            # Do not reap arbitrary children or declare descendants gone.
            process.wait(timeout=max(0.001, deadline - time.monotonic()))
            return
        time.sleep(0.01)
    raise Refused("fixture group cleanup unconfirmed")


def _run_fixed_test(outer, lifecycle, identity, owned_pg_pid, budgets, receipt_verifier):
    require(RUNNER_ENABLED, "same-capsule runner disabled")
    require(type(identity) is lifecycle.SealedIdentity and identity.port == PORT,
            "fixed sealed test identity required")
    require(type(owned_pg_pid) is int and owned_pg_pid > 1 and os.getuid() != 0
            and hasattr(os, "P_PIDFD") and hasattr(os, "pidfd_open"), "fixture pidfd custody required")
    fd = _read_pinned(TEST_PATH, outer, 256 << 20)
    try:
        require(stat.S_IMODE(os.fstat(fd).st_mode) == 0o555, "fixture not fixed executable")
        exact_env = identity.restricted_test_environment()
        stdout = bytearray()
        stderr_bytes = 0
        with _Subreaper():
            before = _direct_child_ids()
            require(before == {owned_pg_pid}, "unexpected process before fixed fixture")
            require(time.monotonic() + 60 <= budgets.work_end, "fixed fixture time budget unavailable")
            process = subprocess.Popen([str(STAGE / TEST_PATH), *TEST_ARGS],
                executable=f"/proc/self/fd/{fd}", pass_fds=(fd,), close_fds=True,
                cwd=STAGE, env=exact_env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                stderr=subprocess.PIPE, start_new_session=True)
            pidfd = None
            reaped = False
            try:
                pidfd = os.pidfd_open(process.pid)
                deadline = min(budgets.work_end, time.monotonic() + 60)
                require(os.getpgid(process.pid) == process.pid == os.getsid(process.pid),
                        "fixed fixture group identity mismatch")
                with selectors.DefaultSelector() as io:
                    for stream, kind in ((process.stdout, "stdout"), (process.stderr, "stderr")):
                        os.set_blocking(stream.fileno(), False)
                        io.register(stream, selectors.EVENT_READ, kind)
                    while io.get_map() or _observe_exit(pidfd) is None:
                        require(time.monotonic() < deadline, "fixed fixture deadline exceeded")
                        for key, _ in io.select(min(0.05, max(0.0, deadline - time.monotonic()))):
                            try:
                                chunk = os.read(key.fd, 8192)
                            except BlockingIOError:
                                continue
                            if not chunk:
                                io.unregister(key.fileobj)
                                continue
                            if key.data == "stdout":
                                require(len(stdout) + len(chunk) <= TEST_CAPTURE, "fixture stdout overflow")
                                stdout.extend(chunk)
                            else:
                                stderr_bytes += len(chunk)
                                require(stderr_bytes <= TEST_CAPTURE, "fixture stderr overflow")
                require(_owned_session_members(process.pid) == {process.pid}
                        and _direct_child_ids() == before | {process.pid}, "fixture descendants unconfirmed")
                remaining = deadline - time.monotonic()
                require(remaining > 0, "fixed fixture terminal observation expired")
                exit_code = process.wait(timeout=remaining)
                reaped = True
                require(_direct_child_ids() == before, "fixture reparented descendants unconfirmed")
                require(time.monotonic() < deadline, "fixed fixture reap observation expired")
                require(exit_code == 0, "fixed fixture did not exit successfully")
                marker_facts = receipt_verifier.observe_test_marker(bytes(stdout), overflow=False)
                require(time.monotonic() < deadline, "fixed fixture proof observation expired")
            except BaseException as error:
                if not reaped:
                    try:
                        require(pidfd is not None, "fixture child pidfd unavailable")
                        _stop_test_group(process, pidfd, budgets.test_reap_end)
                    except BaseException:
                        error.add_note("fixture group cleanup unconfirmed; retain outer capsule custody")
                raise
            finally:
                process.stdout.close()
                process.stderr.close()
                if pidfd is not None:
                    os.close(pidfd)
        return {"test_starts": 1, "test_exit_code": 0, **marker_facts, "test_descendants_gone": True,
                "test_timed_out": False, "test_cancelled": False}
    finally:
        os.close(fd)


def _hex64(value):
    return type(value) is str and re.fullmatch(r"[0-9a-f]{64}", value) is not None


def _guest_binding(outer, run_id, provision):
    require(_hex64(run_id) and os.environ.get("QA_SCOPED_PROVISION_AUTHORIZED") == "yes"
            and _hex64(os.environ.get("QA_APPROVED_CONTRACT_SHA256")), "approved run identity unavailable")
    require(os.getuid() == os.geteuid() != 0 and os.statvfs(STAGE).f_flag & os.ST_RDONLY,
            "runner requires approved immutable nonroot capsule")
    output = OUTPUT.lstat()
    require(stat.S_ISDIR(output.st_mode) and output.st_uid == os.getuid()
            and stat.S_IMODE(output.st_mode) == 0o700, "runner evidence directory not private")
    fd = os.open(OUTPUT / "capsule-guest.json", os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as stream:
        entry = os.fstat(stream.fileno())
        require(stat.S_ISREG(entry.st_mode) and entry.st_uid == os.getuid() and entry.st_nlink == 1
                and stat.S_IMODE(entry.st_mode) == 0o600 and 0 < entry.st_size <= 32768,
                "guest receipt identity")
        raw = stream.read(32769)
        require(len(raw) == entry.st_size, "guest receipt changed")
    guest = provision.strict_json(raw, 32768)
    require(guest.get("run_id") == run_id and guest.get("network") == "none"
            and guest.get("checked_provision_source") is True
            and guest.get("contract_sha256") == os.environ["QA_APPROVED_CONTRACT_SHA256"]
            and all(guest.get(key) == outer.get(key) for key in ("source_sha", "source_tree", "image")),
            "guest receipt not bound to exact run")
    return hashlib.sha256(raw).hexdigest()


def _write_receipt(name, value):
    fd = os.open(OUTPUT / name, os.O_EXCL | os.O_CREAT | os.O_WRONLY | os.O_NOFOLLOW | os.O_CLOEXEC, 0o600)
    with os.fdopen(fd, "w", encoding="ascii") as sink:
        json.dump(value, sink, sort_keys=True)
        sink.write("\n")


def run_same_capsule(outer, validated_artifact, bootstrap, lifecycle, provision, seal, *,
                     receipt_verifier, run_id, outer_end):
    """One dispatch, after an exact checked-byte loader supplies trusted modules.

    The source includes the exact run/deadline binding and fixed OwnedPostgres
    context; the execution gates remain off pending real qualification. No
    caller secret, SQL, subprocess, callback, role, argv or target enters this
    flow. The entrypoint loads the fixed verifier module by approved bytes.
    """
    require(RUNNER_ENABLED, "same-capsule runner disabled")
    require(bootstrap.OWNED_CLUSTER_ADAPTER_ENABLED
            and callable(getattr(bootstrap.OwnedPostgres, "scoped_install_context", None)),
            "approved owned installation capability unavailable")
    budgets = Budgets.until(outer_end)
    guest_sha = _guest_binding(outer, run_id, provision)
    os.close(_read_pinned(RUNNER_PATH, outer, 1 << 20))
    os.close(_read_pinned(RECEIPT_PATH, outer, 1 << 20))
    require(receipt_verifier.__file__ == str(STAGE / RECEIPT_PATH)
            and receipt_verifier.MARKER == MARKER.decode("ascii")
            and receipt_verifier.CAPTURE_LIMIT == TEST_CAPTURE
            and callable(receipt_verifier.observe_test_marker), "fixed marker verifier contract mismatch")
    require(lifecycle.TEST == TEST_PATH and tuple(lifecycle.TEST_ARGS) == TEST_ARGS,
            "fixed fixture contract mismatch")
    stage = "owned-init"
    try:
        # Required future sole custodian: the context owns startup,
        # every exact psql phase/passfile and a shared absolute deadline. It
        # does not provide arbitrary execution to this coordinator.
        owner = bootstrap.OwnedPostgres.scoped_install_context(outer, lifecycle,
            work_end=budgets.work_end, pg_drain_end=budgets.pg_drain_end)
        with owner as owned:
            stage = "install-and-seal"
            identity, live_receipt, phases = owned.install_sealed_runtime(validated_artifact,
                provision, seal, work_end=budgets.work_end)
            require(phases == PHASES and type(identity) is lifecycle.SealedIdentity
                    and identity.port == PORT and identity.system_id == owned.system_id,
                    "owned installation order or runtime identity refused")
            verified = seal.verify_runtime_receipt(live_receipt, owned.system_id, identity.login_oid)
            require(verified["database_oid"] == identity.database_oid
                    and verified["control_owner_oid"] == identity.control_owner_oid
                    and verified["generation"] == identity.generation,
                    "sealed runtime live readback mismatch")
            stage = "exact-fixture"
            custody = owned.verify_runtime_custody()
            require(type(custody) is tuple and len(custody) == 2 and custody[1] == identity.system_id,
                    "owned postmaster custody refused")
            facts = _run_fixed_test(outer, lifecycle, identity, custody[0], budgets, receipt_verifier)
            require(owned.verify_runtime_custody() == custody, "postmaster changed during fixture")
            stage = "owned-drain"
        drain = owner.sealed_drain_observation()
        require(drain == {"state": "owned-reaped-after-sigint-request", "exit_code": 0,
                          "force_used": False, "identity": custody}, "owned postmaster drain not established")
        require(time.monotonic() < budgets.hard_end, "runner receipt deadline exceeded")
        stage = "receipt"
        receipt = {"format": FORMAT, "acceptance": "passed", "run_id": run_id,
            "guest_receipt_sha256": guest_sha, "contract_sha256": os.environ["QA_APPROVED_CONTRACT_SHA256"],
            "source_sha": outer["source_sha"], "source_tree": outer["source_tree"], "image": outer["image"],
            "test_binary_sha256": outer["files"][TEST_PATH]["sha256"], "postgresql_version_num": VERSION,
            "lifecycle_inventory_sha256": outer["files"][lifecycle.INVENTORY]["sha256"],
            "schema_artifact_sha256": outer["files"][SCHEMA_ARTIFACT]["sha256"],
            "postgres_binary_sha256": outer["files"][POSTGRES_PATH]["sha256"],
            "system_identifier": identity.system_id, "phases": list(PHASES),
            "bootstrap_disconnected": True, "owned_pg_reaped": True, "pg_stop_forced": False,
            "pgdata_storage": "private-tmpfs", "persistent_crash_acceptance": False, **facts}
        _write_receipt("provision-receipt.json", receipt)
    except BaseException as error:
        # No exception text, credentials or raw outputs in durable evidence.
        # Negative receipts make no claim of session/descendant/DB cleanup.
        try:
            _write_receipt("runner-failure.json", {"format": FORMAT, "run_id": run_id,
                "acceptance": "refused", "stage": stage, "cleanup": "not-certified"})
        except BaseException:
            error.add_note("sanitized runner failure receipt unavailable")
        raise
