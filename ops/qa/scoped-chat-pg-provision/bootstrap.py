"""Fixed owned PostgreSQL 18.6 subprocess adapter; source only, not wired.

There is deliberately no CLI, external connection, SQL execution, or fixture
test here. Only the reviewed in-capsule provisioner can eventually call it.
The checked-in opt-in remains disabled until the full installer is reviewed.
"""

import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import selectors
import signal
import stat
import subprocess
import tempfile
import time


STAGE = Path("/fixture")
OUTPUT = Path("/output")
BIN = STAGE / "runtime/pg18.6/bin"
LIB = STAGE / "runtime/pg18.6/lib"
ADAPTER = "source/ops/qa/scoped-chat-pg-provision/bootstrap.py"
PROVISION_SOURCE = "source/ops/qa/scoped-chat-pg-provision/provision.py"
SEAL_SOURCE = "source/ops/qa/scoped-chat-pg-provision/seal.py"
RENDERER_MANIFEST = "source/ops/qa/scoped-chat-pg-base/source-manifest.json"
BASE_ARTIFACT = "artifacts/base-source.json"
PSQL_REL = "runtime/pg18.6/bin/psql"
POSTGRES_VERSION = "18.6"
# This is one fresh container network namespace, not a free host port search.
PORT = 56565
BOOTSTRAP = "newapi_scoped_original_bootstrap"
RUNTIME = "newapi_scoped_original_runtime"
DATABASE = "newapi_scoped_original_qa"
HBA = (f"host postgres {BOOTSTRAP} 127.0.0.1/32 scram-sha-256\n"
       f"host {DATABASE} {BOOTSTRAP} 127.0.0.1/32 scram-sha-256\n"
       f"host {DATABASE} {RUNTIME} 127.0.0.1/32 scram-sha-256\n").encode("ascii")
OWNED_CLUSTER_ADAPTER_ENABLED = False
PHASES = ("roles", "read_runtime_oid", "schema", "seal", "runtime_readback")
PSQL_LIMITS = ((20, 0), (10, 11), (45, 0), (12, 0), (10, 4096))
PSQL_STDERR_LIMIT = 16384


class Refused(ValueError):
    """Fixed non-secret categories only; never include child output or args."""


def require(ok, reason):
    if not ok:
        raise Refused(reason)


def read_small(path, bound, *, allow_empty=False):
    fd = os.open(path, os.O_RDONLY | os.O_NONBLOCK | os.O_NOFOLLOW | os.O_CLOEXEC)
    with os.fdopen(fd, "rb") as stream:
        info = os.fstat(stream.fileno())
        require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1
                and (0 if allow_empty else 1) <= info.st_size <= bound,
                "unexpected file extent")
        raw = stream.read(bound + 1)
        require(len(raw) == info.st_size, "incomplete file read")
    return raw


def _pinned_small(outer, relative, bound):
    spec = outer["files"][relative]
    require(re.fullmatch(r"[A-Za-z0-9_@.+/-]+", relative) and
            not any(part in ("", ".", "..") for part in relative.split("/")), "unsafe pinned file path")
    path = STAGE / relative
    info = path.lstat()
    require(format(stat.S_IMODE(info.st_mode), "04o") == spec["mode"] and not info.st_mode & 0o222,
            "pinned source file mode mismatch")
    raw = read_small(path, bound)
    require(hashlib.sha256(raw).hexdigest() == spec["sha256"], "pinned source file digest mismatch")
    return raw


def _pinned_psql(outer):
    spec = outer["files"][PSQL_REL]
    fd = os.open(STAGE / PSQL_REL, os.O_RDONLY | os.O_NONBLOCK | os.O_NOFOLLOW | os.O_CLOEXEC)
    try:
        entry = os.fstat(fd)
        require(stat.S_ISREG(entry.st_mode) and entry.st_nlink == 1 and 0 < entry.st_size <= 256 << 20
                and stat.S_IMODE(entry.st_mode) == 0o555 and spec["mode"] == "0555", "pinned psql identity")
        with os.fdopen(os.dup(fd), "rb") as stream:
            digest = hashlib.file_digest(stream, "sha256").hexdigest()
        require(digest == spec["sha256"], "pinned psql digest mismatch")
        os.lseek(fd, 0, os.SEEK_SET)
        return fd
    except BaseException:
        os.close(fd)
        raise


def _unlinked_passfile(directory, secret_line):
    require(type(secret_line) is bytes and 0 < len(secret_line) <= 256 and
            secret_line.count(b"\n") == 1 and secret_line.isascii() and secret_line.endswith(b"\n"),
            "fixed passfile entry refused")
    write_fd, name = tempfile.mkstemp(prefix="psql-pass-", dir=directory)
    read_fd = None
    try:
        first = os.fstat(write_fd)
        require(stat.S_ISREG(first.st_mode) and stat.S_IMODE(first.st_mode) == 0o600
                and first.st_nlink == 1 and first.st_uid == os.getuid(), "private passfile identity")
        require(os.write(write_fd, secret_line) == len(secret_line), "incomplete private passfile write")
        read_fd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK)
        before = os.fstat(read_fd)
        require((before.st_dev, before.st_ino) == (first.st_dev, first.st_ino)
                and before.st_size == len(secret_line), "private passfile inode mismatch")
        os.unlink(name)
        name = None
        require(os.fstat(read_fd).st_nlink == 0 and os.lseek(read_fd, 0, os.SEEK_SET) == 0,
                "private passfile not unlinked")
        result, read_fd = read_fd, None
        return result
    finally:
        if read_fd is not None:
            os.close(read_fd)
        os.close(write_fd)
        if name is not None:
            os.unlink(name)


def _psql_exit(pidfd):
    return os.waitid(os.P_PIDFD, pidfd, os.WNOWAIT | os.WEXITED | os.WNOHANG)


def _close_interrupted_client(proc, pidfd, reap_end):
    require(pidfd is not None, "private SQL client pidfd unavailable")
    if _psql_exit(pidfd) is None:
        try:
            signal.pidfd_send_signal(pidfd, signal.SIGKILL)
        except ProcessLookupError:
            pass
    remaining = reap_end - time.monotonic()
    require(remaining > 0, "private SQL client reap deadline exhausted")
    try:
        proc.wait(timeout=remaining)
    except subprocess.TimeoutExpired:
        raise Refused("private SQL client reap unconfirmed") from None


def _preflight(outer, lifecycle):
    require(OWNED_CLUSTER_ADAPTER_ENABLED, "owned cluster execution not enabled in this source")
    require(os.environ.get("QA_SCOPED_PROVISION_AUTHORIZED") == "yes"
            and os.getuid() == os.geteuid() != 0, "nonroot capsule authorization required")
    status = dict(line.split(":", 1) for line in Path("/proc/self/status").read_text().splitlines() if ":" in line)
    require(status["NoNewPrivs"].strip() == "1" and status["Seccomp"].strip() == "2"
            and not any(int(status[key].strip(), 16) for key in
                        ("CapInh", "CapPrm", "CapEff", "CapBnd", "CapAmb")), "capsule privilege boundary")
    require(set(os.listdir("/sys/class/net")) == {"lo"}, "none-network capsule required")
    for path, column, skip in (("/proc/net/route", 0, 1), ("/proc/net/ipv6_route", -1, 0)):
        require(all(row.split()[column] == "lo" for row in Path(path).read_text().splitlines()[skip:]
                    if row.strip()), "non-loopback route refused")
    expected = {str(STAGE): "ro", str(OUTPUT): "rw", "/tmp": "rw"}
    for row in Path("/proc/self/mountinfo").read_text().splitlines():
        left, right = row.split(" - ", 1)
        fields, backing = left.split(), right.split()
        target = fields[4]
        if target.startswith((str(STAGE) + "/", str(OUTPUT) + "/", "/tmp/")):
            raise Refused("nested capsule mount refused")
        if target not in (str(STAGE), str(OUTPUT), "/tmp"):
            continue
        mode = expected.pop(target, None)
        flags = set(fields[5].split(","))
        require(mode is not None and flags & {"ro", "rw"} == {mode}
                and not any(flag.startswith(("shared:", "master:", "propagate_from:"))
                            for flag in fields[6:]), "capsule mount flags")
        if target == str(STAGE):
            require(fields[3] == "/" and backing[0] in {"squashfs", "erofs"}
                    and "ro" in backing[2].split(","), "immutable stage backing")
        if target == "/tmp":
            require(backing[0] == "tmpfs" and {"nosuid", "nodev", "noexec"} <= flags,
                    "temporary cluster data must remain private and volatile")
    require(not expected and OUTPUT.stat().st_uid == os.getuid()
            and stat.S_IMODE(OUTPUT.stat().st_mode) == 0o700, "private capsule output missing")
    receipt = json.loads(read_small(OUTPUT / "capsule-guest.json", 32768))
    require(receipt.get("network") == "none" and receipt.get("checked_provision_source") is True
            and receipt.get("contract_sha256") == os.environ.get("QA_APPROVED_CONTRACT_SHA256")
            and all(receipt.get(key) == outer.get(key) for key in ("image", "source_sha", "source_tree")),
            "launcher guest receipt mismatch")
    require(os.statvfs(STAGE).f_flag & os.ST_RDONLY and
            receipt.get("immutable_snapshot_fs") in ("squashfs", "erofs"), "immutable stage required")
    require(ADAPTER in outer["files"] and hashlib.sha256(read_small(STAGE / ADAPTER, 1 << 20)).hexdigest()
            == outer["files"][ADAPTER]["sha256"], "adapter source pin mismatch")
    lifecycle.verify_runtime_files(STAGE, outer, read_small(STAGE / lifecycle.INVENTORY, 2 << 20))
    # No adoption: if there is an existing listener on the reserved port,
    # refuse before spawning, never try it or look up a PID to kill it.
    for target in (Path("/proc/net/tcp"), Path("/proc/net/tcp6")):
        require(all(row.split()[1].rsplit(":", 1)[1] != f"{PORT:04X}" or row.split()[3] != "0A"
                    for row in target.read_text().splitlines()[1:] if row.strip()), "port already owned")
    require(hasattr(os, "pidfd_open") and hasattr(os, "P_PIDFD")
            and hasattr(signal, "pidfd_send_signal"), "pidfd support required")


def _inet_listener_rows(path):
    rows = (line.split() for line in path.read_text().splitlines()[1:] if line.strip())
    return {(row[1], row[9]) for row in rows if row[3] == "0A"}


def _boundary_receipt(name, facts):
    # Callers provide only fixed labels and bounded process observations, no
    # actual DB output, SQL, source artifacts, password material or PGDATA.
    with (OUTPUT / name).open("x", encoding="ascii") as sink:
        json.dump({"format": "newapi-scoped-chat-owned-pg-process-v1",
                   "pgdata_storage": "private-tmpfs", "persistent_crash_acceptance": False,
                   "database_acceptance": "not-established", **facts}, sink, sort_keys=True)
        sink.write("\n")


class OwnedPostgres:
    """Own exactly a newly created PG directory and the directly spawned child.

    No target, role name, runtime path, subprocess command or DSN is a caller
    parameter. A future fixed schema/ACL installer may add its own SQL channel,
    but no ownership proof or SQL grant is synthesized in this adapter.
    """

    def __init__(self, outer, lifecycle):
        self._outer = outer
        self._lifecycle = lifecycle
        self._pg = None
        self._pidfd = None
        self._entered = False
        self.system_id = None
        self._secret = None
        self.port = PORT
        self._work_end = None
        self._pg_drain_end = None
        self._installation_started = False
        self._sealed_runtime = False
        self._drain_observation = None

    @classmethod
    def scoped_install_context(cls, outer, lifecycle, *, work_end, pg_drain_end):
        require(OWNED_CLUSTER_ADAPTER_ENABLED, "owned cluster execution not enabled in this source")
        now = time.monotonic()
        require(type(work_end) in (int, float) and type(pg_drain_end) in (int, float)
                and now < work_end and work_end + 22 <= pg_drain_end <= now + 180,
                "owned absolute work and drain budget required")
        owner = cls(outer, lifecycle)
        owner._work_end = work_end
        owner._pg_drain_end = pg_drain_end
        return owner

    def _remaining_work(self, maximum):
        remaining = min(maximum, self._work_end - time.monotonic())
        require(remaining > 0, "owned process work budget exhausted")
        return remaining

    def _remaining_pg_drain(self, maximum):
        remaining = min(maximum, self._pg_drain_end - time.monotonic())
        require(remaining > 0, "owned postmaster drain budget exhausted")
        return remaining

    def _live_custody(self):
        require(self._pg is not None and self._pidfd is not None and self._pg.poll() is None,
                "live owned postmaster unavailable")
        require(self._ready_pidfile().strip() == "ready", "owned postmaster readiness changed")
        self._verify_process_and_listener()
        require(read_small(self._data / "pg_hba.conf", 4096) == HBA, "closed HBA changed during custody check")
        require(self._pg.poll() is None and type(self.system_id) is str,
                "owned postmaster exited during custody check")
        return self._pg.pid, self.system_id

    def verify_runtime_custody(self):
        require(self._sealed_runtime and self._secret is None, "restricted runtime has not been sealed")
        return self._live_custody()

    def sealed_drain_observation(self):
        require(self._sealed_runtime and self._drain_observation is not None
                and self._pg is not None and self._pg.returncode == 0 and self._pidfd is None,
                "sealed owned drain observation unavailable")
        return dict(self._drain_observation)

    def _verify_seal_inputs(self, supplied, provision, seal):
        # `seal` and `provision` must be checked-byte modules from the future
        # approved loader; the supplied artifact dict is never DDL authority.
        for module, relative in ((provision, PROVISION_SOURCE), (seal, SEAL_SOURCE)):
            require(getattr(module, "__file__", None) == str(STAGE / relative), "fixed phase module required")
            _pinned_small(self._outer, relative, 1 << 20)
        manifest = _pinned_small(self._outer, RENDERER_MANIFEST, 2 << 20)
        pins = provision.strict_json(manifest)["sha256"]
        require(type(pins) is dict and len(pins) == 24, "fixed schema source inventory")
        sources = {path: _pinned_small(self._outer, "source/" + path, 2 << 20) for path in pins}
        raw = _pinned_small(self._outer, BASE_ARTIFACT, 512 << 10)
        checked = provision.validate_artifact(raw, manifest, self._outer["files"][BASE_ARTIFACT]["sha256"], sources)
        require(checked == supplied, "validated schema handoff mismatch")
        return checked

    def _pump_psql(self, invocation, script, psql_fd, pass_fd, deadline):
        proc = subprocess.Popen(invocation.args, executable=f"/proc/self/fd/{psql_fd}",
            cwd=self._root, env=invocation.env, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
            stderr=subprocess.PIPE, close_fds=True, pass_fds=(psql_fd, pass_fd), start_new_session=True)
        pidfd = None
        reaped = False
        try:
            pidfd = os.pidfd_open(proc.pid)
            capture = bytearray()
            stderr_bytes = 0
            sent = 0
            with selectors.DefaultSelector() as selector:
                for stream, key in ((proc.stdin, "stdin"), (proc.stdout, "stdout"), (proc.stderr, "stderr")):
                    os.set_blocking(stream.fileno(), False)
                    selector.register(stream, selectors.EVENT_WRITE if key == "stdin" else selectors.EVENT_READ, key)
                while selector.get_map() or _psql_exit(pidfd) is None:
                    remaining = deadline - time.monotonic()
                    require(remaining > 0, "fixed SQL phase deadline expired")
                    for event, _ in selector.select(min(0.05, remaining)):
                        if event.data == "stdin":
                            try:
                                sent += os.write(event.fd, script[sent:sent + 8192])
                            except BlockingIOError:
                                continue
                            except BrokenPipeError:
                                raise Refused("fixed SQL phase did not consume complete script") from None
                            if sent == len(script):
                                selector.unregister(event.fileobj)
                                event.fileobj.close()
                            continue
                        try:
                            chunk = os.read(event.fd, 8192)
                        except BlockingIOError:
                            continue
                        if not chunk:
                            selector.unregister(event.fileobj)
                        elif event.data == "stdout":
                            require(len(capture) + len(chunk) <= invocation.stdout_limit, "fixed SQL output overflow")
                            capture.extend(chunk)
                        else:
                            stderr_bytes += len(chunk)
                            require(stderr_bytes <= PSQL_STDERR_LIMIT, "fixed SQL diagnostic overflow")
            remaining = deadline - time.monotonic()
            require(remaining > 0, "fixed SQL terminal observation expired")
            result = proc.wait(timeout=remaining)
            reaped = True
            require(result == 0 and sent == len(script) and time.monotonic() < deadline,
                    "fixed SQL phase failed, incomplete or late")
            return bytes(capture)
        except BaseException as error:
            if not reaped:
                try:
                    _close_interrupted_client(proc, pidfd, min(time.monotonic() + 5,
                                              self._work_end + 5, self._pg_drain_end - 17))
                except BaseException:
                    error.add_note("private SQL child cleanup unconfirmed; retain exact outer capsule custody")
            raise
        finally:
            for stream in (proc.stdin, proc.stdout, proc.stderr):
                stream.close()
            if pidfd is not None:
                os.close(pidfd)

    def _fixed_phase(self, seal, phase, plan, password, custody):
        index = PHASES.index(phase)
        cap, limit = PSQL_LIMITS[index]
        require(self._live_custody() == custody, "owned identity changed before SQL phase")
        fd = _pinned_psql(self._outer)
        try:
            pass_fd = _unlinked_passfile(self._root, seal.passfile_source(phase, password))
            try:
                invoke = seal.psql_invocation(phase, pass_fd)
                login = RUNTIME if phase == "runtime_readback" else BOOTSTRAP
                database = "postgres" if phase == "roles" else DATABASE
                args = (str(STAGE / PSQL_REL), "-X", "--no-password", "--quiet", "--no-align", "--tuples-only",
                        "--set=ON_ERROR_STOP=1", "--set=VERBOSITY=terse", "--set=SHOW_CONTEXT=never",
                        "--set=ECHO=none", "--set=ECHO_HIDDEN=off", "--file=-", "--host=127.0.0.1",
                        f"--port={PORT}", f"--dbname={database}", f"--username={login}")
                env = {**self._env, "PGHOSTADDR": "127.0.0.1", "PGSSLMODE": "disable", "PGGSSENCMODE": "disable",
                       "PGCONNECT_TIMEOUT": "3", "PGPASSFILE": f"/proc/self/fd/{pass_fd}",
                       "PGAPPNAME": f"newapi_scoped_seal_{phase}"}
                require(invoke.args == args and invoke.env == env and invoke.cwd == str(self._root)
                        and invoke.pass_fds == (pass_fd,) and (invoke.timeout_seconds, invoke.stdout_limit) == (cap, limit),
                        "fixed psql invocation mismatch")
                script = seal._bounded_psql(plan)
                require(type(script) is bytes and 0 < len(script) <= 2 << 20, "fixed SQL stdin bound")
                deadline = time.monotonic() + self._remaining_work(cap)
                result = self._pump_psql(invoke, script, fd, pass_fd, deadline)
            finally:
                os.close(pass_fd)
        finally:
            os.close(fd)
        require(self._live_custody() == custody and time.monotonic() < deadline,
                "phase postmaster custody or deadline changed")
        return result

    def install_sealed_runtime(self, validated_artifact, provision, seal, *, work_end):
        require(OWNED_CLUSTER_ADAPTER_ENABLED and self._entered and work_end == self._work_end
                and not self._installation_started and self._secret is not None,
                "fixed installation requires fresh enabled owned context")
        self._installation_started = True
        try:
            artifact = self._verify_seal_inputs(validated_artifact, provision, seal)
            custody = self._live_custody()
            _, system_id = custody
            nonce, runtime_password = secrets.token_hex(32), secrets.token_hex(32)
            require(nonce != runtime_password and runtime_password != self._secret,
                    "fresh runtime identity refused")
            self._fixed_phase(seal, "roles", seal.provision_roles(system_id), self._secret, custody)
            login_oid = seal.parse_runtime_oid(self._fixed_phase(seal, "read_runtime_oid",
                seal.read_runtime_oid(system_id), self._secret, custody))
            self._fixed_phase(seal, "schema", seal.schema_transaction(system_id, login_oid, nonce,
                runtime_password, artifact, provision.ACL, provision.runtime_grant_source()), self._secret, custody)
            self._fixed_phase(seal, "seal", seal.seal_transaction(system_id, login_oid, provision.ACL),
                              self._secret, custody)
            # Seal and short-lived privileged client exit must both be observed
            # before any restricted client or fixture uses the runtime role.
            self._secret = None
            raw = self._fixed_phase(seal, "runtime_readback", seal.runtime_readback(system_id, login_oid, nonce),
                                   runtime_password, custody)
            live = seal.parse_runtime_receipt(raw, system_id, login_oid)
            identity = self._lifecycle.SealedIdentity(system_id=system_id, database_oid=live["database_oid"],
                login_oid=login_oid, control_owner_oid=live["control_owner_oid"], generation=live["generation"],
                fence_nonce=nonce, password=runtime_password, port=PORT)
            self._sealed_runtime = True
            return identity, live, PHASES
        finally:
            self._secret = None  # drop the bootstrap reference; no retry or fallback

    def _exec(self, tool, args, timeout, output=None):
        # Private logs are intentionally not retained; initdb or libpq may emit
        # context containing transient config. Only fixed parsed facts persist.
        with tempfile.TemporaryFile(dir=self._root) as spool:
            result = subprocess.run([str(BIN / tool), *args], stdin=subprocess.DEVNULL,
                stdout=spool if output is not None else subprocess.DEVNULL,
                stderr=subprocess.DEVNULL, env=self._env, cwd=self._root,
                timeout=self._remaining_work(timeout), check=False, close_fds=True)
            require(result.returncode == 0 and time.monotonic() < self._work_end,
                    "owned utility refused or deadline exceeded")
            if output is not None:
                spool.seek(0)
                raw = spool.read(output + 1)
                require(0 < len(raw) <= output, "utility evidence extent")
                return raw.decode("ascii", "strict")

    def _ready_pidfile(self):
        pidfile = self._data / "postmaster.pid"
        # A fresh file can appear before its complete startup record.
        if not pidfile.exists():
            return ""
        try:
            lines = read_small(pidfile, 8192, allow_empty=True).decode("ascii", "strict").splitlines()
        except FileNotFoundError:
            raise Refused("owned postmaster pidfile disappeared") from None
        if len(lines) >= 8 and lines[7].strip() == "ready":
            require(lines[0] == str(self._pg.pid) and lines[1] == str(self._data)
                    and lines[3] == str(PORT) and lines[4] == ""
                    and lines[5] == "127.0.0.1", "postmaster identity mismatch")
            return lines[7]
        return ""

    def _ready(self):
        now = time.monotonic()
        deadline = min(now + 20, self._work_end)
        while time.monotonic() < deadline:
            require(self._pg.poll() is None, "owned postgres exited during startup")
            if self._ready_pidfile():
                self._live_custody()
                require(time.monotonic() < deadline, "owned postmaster startup exceeded deadline")
                return
            time.sleep(0.1)
        raise Refused("owned postgres startup deadline")

    def _verify_process_and_listener(self):
        proc = Path("/proc") / str(self._pg.pid)
        executable = (proc / "exe").stat()
        pinned = (BIN / "postgres").stat()
        require((executable.st_dev, executable.st_ino) == (pinned.st_dev, pinned.st_ino)
                and (proc / "ns/net").stat().st_ino == Path("/proc/self/ns/net").stat().st_ino,
                "postmaster executable or namespace mismatch")
        data = self._data.lstat()
        require(stat.S_ISDIR(data.st_mode) and data.st_uid == os.getuid()
                and (data.st_dev, data.st_ino) == self._data_id, "owned data identity changed")
        owned_sockets = set()
        for handle in (proc / "fd").iterdir():
            try:
                target = os.readlink(handle)
            except FileNotFoundError:
                continue  # transient child fd, not permission to accept missing socket
            if match := re.fullmatch(r"socket:\[([0-9]+)\]", target):
                owned_sockets.add(match[1])
        ipv4 = _inet_listener_rows(Path("/proc/net/tcp"))
        ipv6 = _inet_listener_rows(Path("/proc/net/tcp6"))
        suffix = f":{PORT:04X}"
        fixed_port_v4 = {pair for pair in ipv4 if pair[0].endswith(suffix)}
        owned_v4 = {pair for pair in ipv4 if pair[1] in owned_sockets}
        require(len(fixed_port_v4) == 1 and owned_v4 == fixed_port_v4
                and next(iter(fixed_port_v4))[0] == "0100007F" + suffix,
                "postmaster must own exactly the fixed IPv4 TCP listener")
        require(not any(inode in owned_sockets or address.endswith(suffix) for address, inode in ipv6),
                "IPv6 PostgreSQL listener refused")
        for row in Path("/proc/net/unix").read_text().splitlines()[1:]:
            if not row.strip():
                continue
            fields = row.split()
            require(fields[6] not in owned_sockets or not int(fields[3], 16) & 0x10000,
                    "Unix-domain postmaster listener refused")

    def __enter__(self):
        require(not self._entered, "owned cluster reuse refused")
        self._entered = True
        _preflight(self._outer, self._lifecycle)
        require(self._work_end is not None and self._pg_drain_end is not None,
                "owned absolute deadline required before startup")
        os.umask(0o077)
        self._root = Path("/tmp/scoped-chat-pg-owned")
        self._root.mkdir(mode=0o700)  # exclusive, never adopt any existing state
        self._data = self._root / "data"
        self._env = {"PATH": "/usr/bin:/bin", "HOME": str(self._root), "LANG": "C",
                     "LC_ALL": "C", "TZ": "UTC", "LD_LIBRARY_PATH": str(LIB)}
        self._secret = secrets.token_hex(32)
        password = self._root / "initdb-password"
        try:
            with password.open("x", encoding="ascii") as stream:
                stream.write(self._secret + "\n")
            for tool in ("initdb", "postgres", "pg_controldata", "psql"):
                text = self._exec(tool, ["--version"], 5, 256)
                require(text.strip() == f"{tool} (PostgreSQL) {POSTGRES_VERSION}", "PostgreSQL executable version")
            self._exec("initdb", ["--pgdata=" + str(self._data), "--username=" + BOOTSTRAP,
                "--encoding=UTF8", "--locale=C", "--auth-local=scram-sha-256", "--auth-host=scram-sha-256",
                "--data-checksums", "--pwfile=" + str(password), "--no-instructions"], 30)
        finally:
            password.unlink(missing_ok=True)
        control = self._exec("pg_controldata", [str(self._data)], 5, 8192)
        identities = re.findall(r"(?m)^Database system identifier:[ \t]*([1-9][0-9]{0,19})[ \t]*$", control)
        require(len(identities) == 1 and int(identities[0]) < 2**64, "new cluster control identity missing")
        self.system_id = identities[0]
        entry = self._data.lstat()
        require(stat.S_ISDIR(entry.st_mode) and entry.st_uid == os.getuid()
                and stat.S_IMODE(entry.st_mode) == 0o700, "new cluster data directory")
        self._data_id = (entry.st_dev, entry.st_ino)
        # Replace initdb's default HBA before postgres is first started. The
        # exact closed capsule has a single TCP path with separate credentials
        # for installation and runtime; no sockets or anonymous trust.
        hba = self._data / "pg_hba.conf"
        info = hba.lstat()
        require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and info.st_uid == os.getuid()
                and stat.S_IMODE(info.st_mode) == 0o600, "owned HBA path refused")
        hba.write_bytes(HBA)
        require(read_small(hba, 4096) == HBA, "fixed HBA bytes changed")
        try:
            self._remaining_work(20)
            self._pg = subprocess.Popen([str(BIN / "postgres"), "-D", str(self._data),
                "-c", "listen_addresses=127.0.0.1", "-p", str(PORT),
                "-c", "unix_socket_directories=", "-c", "hba_file=" + str(hba),
                "-c", "password_encryption=scram-sha-256", "-c", "ssl=off", "-c", "fsync=on",
                "-c", "full_page_writes=on", "-c", "synchronous_commit=on", "-c", "max_prepared_transactions=0",
                "-c", "shared_buffers=32MB", "-c", "max_connections=16", "-c", "logging_collector=off"],
                cwd=self._root, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL, env=self._env, close_fds=True, start_new_session=True)
            self._pidfd = os.pidfd_open(self._pg.pid)
            self._ready()
            _boundary_receipt("bootstrap-ready.json", {"state": "owned-listener-ready", "version": POSTGRES_VERSION,
                "listen_address": "127.0.0.1", "port": PORT, "system_identifier": self.system_id,
                "observed_owned_ipv4_tcp_listener_count": 1, "observed_owned_ipv6_tcp_listener_count": 0,
                "observed_owned_unix_listener_count": 0, "hba_sha256": hashlib.sha256(HBA).hexdigest()})
            return self
        except BaseException as error:
            self._close_preserving(error)
            raise

    def _wait_for_drain(self, timeout):
        return self._pg.wait(timeout=self._remaining_pg_drain(timeout))

    def _close(self):
        self._secret = None
        if self._pg is None:
            return
        try:
            previous = self._pg.poll()  # also reaps a previously exited child
            if previous is not None:
                require(previous == 0, "owned postgres crashed before drain")
                raise Refused("owned postgres exited before drain")
            # Only the live child process we started. If pidfd acquisition
            # failed, reaping needs outer capsule custody, not a PID guess.
            require(self._pidfd is not None, "postmaster pidfd custody unavailable")
            try:
                signal.pidfd_send_signal(self._pidfd, signal.SIGINT)  # PG fast shutdown
            except ProcessLookupError:
                try:
                    previous = self._wait_for_drain(5)
                except subprocess.TimeoutExpired:
                    raise Refused("postmaster gone but reap unconfirmed") from None
                require(previous == 0, "owned postgres crashed before drain")
                raise Refused("owned postgres exited before drain") from None
            try:
                result = self._wait_for_drain(12)
            except subprocess.TimeoutExpired:
                try:
                    signal.pidfd_send_signal(self._pidfd, signal.SIGKILL)
                except ProcessLookupError:
                    # May have exited between timeout and signal. The deadline
                    # failure still refuses even if the reaped status is zero.
                    pass
                try:
                    result = self._wait_for_drain(5)
                except subprocess.TimeoutExpired:
                    raise Refused("forced postmaster reap unconfirmed") from None
                if result == -signal.SIGKILL:
                    raise Refused("owned postgres forced stop and reap") from None
                if result != 0:
                    raise Refused("owned postgres failed after shutdown deadline") from None
                raise Refused("owned postgres exited after shutdown deadline") from None
            require(result == 0 and time.monotonic() < self._pg_drain_end,
                    "owned postgres shutdown failed or response was late")
            self._drain_observation = {"state": "owned-reaped-after-sigint-request", "exit_code": 0,
                                       "force_used": False, "identity": (self._pg.pid, self.system_id)}
        finally:
            if self._pidfd is not None:
                os.close(self._pidfd)
                self._pidfd = None

    def _close_preserving(self, primary):
        try:
            self._close()
            if primary is not None:
                self._drain_observation = None
            if self._pg is not None:
                _boundary_receipt("bootstrap-drain.json", {"state": "owned-reaped-after-sigint-request",
                    "exit_code": 0, "signal_causation_established": False,
                    "preceding_failure": primary is not None})
        except BaseException as cleanup_error:
            self._drain_observation = None
            if primary is None:
                raise
            # Keep the original startup/body/cancellation failure primary. No
            # arbitrary stderr, args, path, password or DSN enters the note.
            if type(cleanup_error) is Refused:
                detail = str(cleanup_error)
            else:
                detail = "cleanup interrupted or could not be verified"
            primary.add_note("Owned PostgreSQL cleanup also refused: " + detail)

    def __exit__(self, _kind, error, _trace):
        self._close_preserving(error)
