#!/usr/bin/python3
"""Source-only, fail-closed launcher for the scoped Chat PG fixture.

No image, artifact manifest or execution approval ships with this source.
The external approval is the SHA-256 of the complete reviewed contract, not
an image tag, a DSN, or a caller-provided claim that a database is isolated.
"""

import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import signal
import stat
import subprocess
import sys
import tempfile
import time


PROFILE = "newapi-scoped-chat-pg-provision-v1"
LAUNCH = "source/ops/qa/scoped-chat-pg-provision/launch.py"
PROVISION = "source/ops/qa/scoped-chat-pg-provision/provision.py"
RECEIPT = "source/ops/qa/scoped-chat-pg-provision/receipt.py"
RUNTIME_INVENTORY = "artifacts/lifecycle-runtime.json"
OUTER_ACCEPTANCE_ENABLED = False
CAPSULE_BUDGET_NS = 180_000_000_000
HEX64 = re.compile(r"[0-9a-f]{64}\Z")
HEX40 = re.compile(r"[0-9a-f]{40}\Z")
DOCKER = "/usr/bin/docker"
SOCKET = "/var/run/docker.sock"
MARKER_LABEL = "io.wanchuan.qa.scoped-pg-launch-marker"
GUEST_CHECK = r'''
import hashlib,json,os,re,stat,sys,time,types
from pathlib import Path
def need(ok):
    if not ok: raise SystemExit(2)
need(len(sys.argv)==16)
# Snapshot every launcher operand before this interpreter is repurposed for
# the provisioner. There are no argv lookups after the destructive reset.
(uid_text,gid_text,contract_sha,source_sha,source_tree,image_ref,launcher_sha,
 snapshot_fs,snapshot_device,snapshot_inode,snapshot_root,run_id,deadline_text,
 host_time_inode,clock_bind)=tuple(sys.argv[1:])
uid,gid=int(uid_text),int(gid_text)
need(uid != 0 and os.getuid()==os.geteuid()==uid and os.getgid()==os.getegid()==gid)
need(re.fullmatch(r"[0-9a-f]{64}",run_id) is not None and run_id!="0"*64)
need(re.fullmatch(r"[1-9][0-9]{0,19}",deadline_text) is not None)
need(re.fullmatch(r"[1-9][0-9]{0,19}",host_time_inode) is not None)
boot=Path("/proc/sys/kernel/random/boot_id").read_bytes()
need(re.fullmatch(rb"[0-9a-f-]{36}\n",boot) is not None)
need(os.stat("/proc/self/ns/time").st_ino==int(host_time_inode))
need(hashlib.sha256(run_id.encode("ascii")+b"\0"+boot).hexdigest()==clock_bind)
deadline_ns=int(deadline_text)
need(90_000_000_000 <= deadline_ns-time.monotonic_ns() <= 180_000_000_000)
s=dict(line.split(":",1) for line in Path("/proc/self/status").read_text().splitlines() if ":" in line)
need(s["NoNewPrivs"].strip()=="1" and s["Seccomp"].strip()=="2")
need(not any(int(s[k].strip(),16) for k in ("CapInh","CapPrm","CapEff","CapBnd","CapAmb")))
need(set(os.listdir("/sys/class/net"))=={"lo"})
need(int(Path("/sys/class/net/lo/flags").read_text(),16)&1)
for f,index,skip in (("/proc/net/route",0,1),("/proc/net/ipv6_route",-1,0)):
    need(all(row.split()[index]=="lo" for row in Path(f).read_text().splitlines()[skip:] if row.strip()))
want={"/fixture":"ro","/output":"rw"}
for row in Path("/proc/self/mountinfo").read_text().splitlines():
    fields=row.split(" - ",1)[0].split(); target=fields[4]
    if target in ("/fixture","/output"):
        mode=want.pop(target,None)
        need(mode is not None and set(fields[5].split(","))&{"ro","rw"}=={mode})
        need(not any(x.startswith(("shared:","master:","propagate_from:")) for x in fields[6:]))
    else:
        need(not target.startswith(("/fixture/","/output/")))
need(not want)
p=Path("/output"); need(p.stat().st_uid==uid and stat.S_IMODE(p.stat().st_mode)==0o700)
# Do not import a staged module before checking its provenance. Read only a
# bounded, nonlinked regular file and compile the exact immutable bytes read.
def checked_program(path,pin):
    fd=os.open(path,os.O_RDONLY|os.O_NONBLOCK|os.O_CLOEXEC|os.O_NOFOLLOW)
    with os.fdopen(fd,"rb") as f:
        s=os.fstat(f.fileno())
        need(stat.S_ISREG(s.st_mode) and s.st_nlink==1 and not s.st_mode&0o222 and 0<s.st_size<=1048576)
        raw=f.read(1048577)
    need(len(raw)==s.st_size and hashlib.sha256(raw).hexdigest()==pin)
    return compile(raw,path,"exec",dont_inherit=True)
launch_path="/fixture/source/ops/qa/scoped-chat-pg-provision/launch.py"
launcher={"__name__":"checked_launcher","__file__":launch_path}
exec(checked_program(launch_path,launcher_sha),launcher)
snapshot=launcher["immutable_snapshot"](Path("/fixture"))
need(snapshot[1:]==(snapshot_fs,snapshot_device,snapshot_inode,snapshot_root))
cfg=launcher["verify_stage"](Path("/fixture"),contract_sha,launcher_sha)
need((cfg["source_sha"],cfg["source_tree"],cfg["image"])==(source_sha,source_tree,image_ref))
provision_path="/fixture/"+launcher["PROVISION"]
program=checked_program(provision_path,cfg["files"][launcher["PROVISION"]]["sha256"])
os.umask(0o077)
need(90_000_000_000 <= deadline_ns-time.monotonic_ns() <= 180_000_000_000)
guest={"format":"newapi-scoped-chat-pg-provision-v1","contract_sha256":contract_sha,
       "source_sha":source_sha,"source_tree":source_tree,"image":image_ref,"run_id":run_id,
       "nonroot":True,"network":"none","interfaces":["lo"],
       "two_private_mounts":True,"no_new_privileges":True,"seccomp":True,
       "immutable_snapshot_fs":snapshot[1],"checked_provision_source":True}
guest_raw=(json.dumps(guest,sort_keys=True,separators=(",",":"))+"\n").encode("ascii")
with open("/output/capsule-guest.json","xb") as out:
    need(out.write(guest_raw)==len(guest_raw))
os.environ.update({"QA_SCOPED_PROVISION_AUTHORIZED":"yes",
    "QA_APPROVED_CONTRACT_SHA256":contract_sha,"QA_SOURCE_SHA":source_sha,"QA_SOURCE_TREE":source_tree,
    "QA_RECEIPT_RUN_ID":run_id,"QA_OUTER_DEADLINE_MONOTONIC_NS":deadline_text})
# Fixed CLI semantics in this isolated interpreter. There is no second read of
# the checked program (including from .pyc), no staged sys.path and no shell.
main=types.ModuleType("__main__"); main.__file__=provision_path
sys.modules["__main__"]=main
main.__dict__["__scoped_chat_capsule_launch__"]={"run_id":run_id,
    "outer_deadline_monotonic_ns":deadline_ns,"launcher_sha256":launcher_sha,
    "guest_receipt_sha256":hashlib.sha256(guest_raw).hexdigest(),"contract_sha256":contract_sha}
sys.argv=[provision_path,"/fixture/contract.json","/output"]
exec(program,main.__dict__)
'''


def require(condition, reason):
    if not condition:
        raise ValueError(reason)


def sha256(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def unique_object(pairs):
    result = {}
    for key, value in pairs:
        require(key not in result, "duplicate manifest key")
        result[key] = value
    return result


def canonical_directory(value):
    require(re.fullmatch(r"/[a-zA-Z0-9_./-]+", value), "unsafe path")
    path = Path(value)
    require(str(path) == value and path.resolve(strict=True) == path,
            "noncanonical or linked path")
    require(path.is_dir(), "directory required")
    return path


def immutable_snapshot(root):
    """Require an operator-owned immutable image, not a readonly view of rw data."""
    exact = []
    for row in Path("/proc/self/mountinfo").read_text().splitlines():
        left, right = row.split(" - ", 1)
        fields, backing = left.split(), right.split()
        target = fields[4]
        require(not target.startswith(str(root) + "/"), "nested staged mount")
        if target == str(root):
            exact.append((fields, backing))
    require(len(exact) == 1, "dedicated immutable stage mount required")
    fields, backing = exact[0]
    require(fields[3] == "/" and "ro" in fields[5].split(",")
            and "ro" in backing[2].split(",") and backing[0] in {"erofs", "squashfs"}
            and os.statvfs(root).f_flag & os.ST_RDONLY, "stage backing must itself be immutable")
    info = root.lstat()
    major_minor = f"{os.major(info.st_dev)}:{os.minor(info.st_dev)}"
    require(fields[2] == major_minor, "stage mount device changed")
    return fields[0], backing[0], major_minor, str(info.st_ino), fields[3]


def verify_stage(root, approved_sha, launcher_sha):
    require(HEX64.fullmatch(approved_sha), "approved contract digest required")
    info = root.lstat()
    require(not info.st_mode & 0o222, "staging root must have no write bits")
    contract = root / "contract.json"
    info = contract.lstat()
    require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and not info.st_mode & 0o222
            and 0 < info.st_size <= 8 * 1024 * 1024, "contract type or size")
    raw = contract.read_bytes()
    require(hashlib.sha256(raw).hexdigest() == approved_sha, "unapproved contract")
    cfg = json.loads(raw, object_pairs_hook=unique_object)
    require(set(cfg) == {"format", "image", "source_sha", "source_tree",
                         "cpus", "memory_mib", "files"}, "contract fields")
    require(cfg["format"] == PROFILE, "contract profile")
    require(re.fullmatch(r"[a-z0-9][a-z0-9./_-]*@sha256:[0-9a-f]{64}", cfg["image"]),
            "immutable approved local image required")
    require(HEX40.fullmatch(cfg["source_sha"]) and HEX40.fullmatch(cfg["source_tree"]),
            "source identity")
    require(type(cfg["cpus"]) is int and 1 <= cfg["cpus"] <= 32, "CPU budget")
    require(type(cfg["memory_mib"]) is int and 1024 <= cfg["memory_mib"] <= 65536,
            "memory budget")
    files = cfg["files"]
    require(type(files) is dict and 0 < len(files) <= 100000, "file manifest")
    require({LAUNCH, PROVISION, RECEIPT, RUNTIME_INVENTORY, "artifacts/base-source.json",
             "source/ops/qa/scoped-chat-pg-base/source-manifest.json"} <= files.keys(),
            "fixed entrypoint or source artifact missing")
    directories = {"."}
    forbidden = {".git", ".env", ".aws", ".ssh", ".kube", ".netrc", ".pgpass",
                 ".pg_service.conf", "credentials.json", "config.json"}
    for name, spec in files.items():
        require(re.fullmatch(r"[a-zA-Z0-9_@.+/-]+", name)
                and name.startswith(("source/", "runtime/", "artifacts/"))
                and not any(p in ("", ".", "..") or p in forbidden
                            for p in name.split("/")), "unsafe staged entry")
        require(type(spec) is dict and set(spec) == {"sha256", "mode"}
                and HEX64.fullmatch(spec["sha256"])
                and spec["mode"] in ("0400", "0444", "0500", "0555"),
                "file identity")
        directories.update(p.as_posix() for p in Path(name).parents)
    seen = set()
    device = root.stat().st_dev
    def fail_walk(error):
        raise error
    for current, children, names in os.walk(root, followlinks=False, onerror=fail_walk):
        for name in children + names:
            path = Path(current) / name
            entry = path.lstat()
            rel = path.relative_to(root).as_posix()
            require(entry.st_dev == device and not entry.st_mode & 0o222,
                    "foreign device or writable staged entry")
            if name in children:
                require(stat.S_ISDIR(entry.st_mode) and rel in directories,
                        "linked or unexpected directory")
                continue
            require(stat.S_ISREG(entry.st_mode) and entry.st_nlink == 1,
                    "staged files must be single-link regular files")
            if rel == "contract.json":
                continue
            require(rel in files and rel not in seen, "unexpected staged file")
            spec = files[rel]
            require(format(stat.S_IMODE(entry.st_mode), "04o") == spec["mode"]
                    and sha256(path) == spec["sha256"], "staged file identity mismatch")
            seen.add(rel)
    require(seen == files.keys(), "incomplete staging")
    require(launcher_sha == files[LAUNCH]["sha256"], "launcher source mismatch")
    return cfg


def write_json(path, value):
    raw = (json.dumps(value, sort_keys=True, indent=2) + "\n").encode("ascii")
    with path.open("xb") as output:
        require(output.write(raw) == len(raw), "partial evidence write")
    return raw


def _bounded_file(path, limit, *, base_fd=None, expected_mode=None, owner_uid=None, immutable=False):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK, dir_fd=base_fd)
    with os.fdopen(fd, "rb") as stream:
        before = os.fstat(stream.fileno())
        require(stat.S_ISREG(before.st_mode) and before.st_nlink == 1 and 0 < before.st_size <= limit
                and (not immutable or not before.st_mode & 0o222)
                and (expected_mode is None or stat.S_IMODE(before.st_mode) == expected_mode)
                and (owner_uid is None or before.st_uid == owner_uid), "evidence file identity")
        data = stream.read(limit + 1)
        after = os.fstat(stream.fileno())
        named = os.stat(path, dir_fd=base_fd, follow_symlinks=False)
        signature = lambda s: (s.st_dev, s.st_ino, s.st_size, s.st_mtime_ns, s.st_ctime_ns, s.st_mode, s.st_nlink, s.st_uid)
        require(len(data) == before.st_size and signature(before) == signature(after) == signature(named),
                "evidence file changed during read")
    return data


def _load_receipt_verifier(root, approved_sha, cfg, snapshot):
    require(immutable_snapshot(root) == snapshot, "immutable acceptance inputs changed")
    contract_raw = _bounded_file(root / "contract.json", 8 << 20, immutable=True)
    require(hashlib.sha256(contract_raw).hexdigest() == approved_sha, "acceptance contract digest mismatch")
    files = cfg["files"]
    raw_by_path = {}
    for rel, size in ((RECEIPT, 1 << 20), (RUNTIME_INVENTORY, 2 << 20)):
        raw = _bounded_file(root / rel, size, expected_mode=int(files[rel]["mode"], 8), immutable=True)
        require(hashlib.sha256(raw).hexdigest() == files[rel]["sha256"], "acceptance source/inventory digest mismatch")
        raw_by_path[rel] = raw
    require(immutable_snapshot(root) == snapshot, "immutable acceptance inputs changed")
    source = str(root / RECEIPT)
    checked = {"__name__": "checked_scoped_receipt", "__file__": source}
    exec(compile(raw_by_path[RECEIPT], source, "exec", dont_inherit=True), checked)
    verifier = checked.get("validate_completed_run")
    require(callable(verifier), "checked receipt verifier absent")
    return contract_raw, raw_by_path[RUNTIME_INVENTORY], verifier


def _take_receipts(evidence, expected_identity, owner_uid):
    # Guest must already be gone. Read this run's private immutable-ID output,
    # never a path supplied by a receipt or followable symlink.
    fd = os.open(evidence, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC)
    try:
        identity = lambda s: (s.st_dev, s.st_ino, s.st_uid, stat.S_IMODE(s.st_mode))
        require(identity(os.fstat(fd)) == expected_identity == identity(evidence.lstat()), "evidence directory changed")
        try:
            os.stat("runner-failure.json", dir_fd=fd, follow_symlinks=False)
        except FileNotFoundError:
            no_failure = True
        else:
            no_failure = False
        require(no_failure, "guest emitted contradictory or refused result")
        raw = tuple(_bounded_file(name, 32768, base_fd=fd, expected_mode=0o600, owner_uid=owner_uid)
                    for name in ("capsule-host.json", "capsule-guest.json", "provision-receipt.json"))
        require(identity(os.fstat(fd)) == expected_identity == identity(evidence.lstat()), "evidence directory changed")
        return raw
    finally:
        os.close(fd)


def _clean_exit(container):
    state = container["State"]
    require(state["Status"] == "exited" and type(state["Pid"]) is int and state["Pid"] == 0
            and type(state["ExitCode"]) is int and state["ExitCode"] == 0
            and all(state[key] is False for key in ("Running", "Paused", "Restarting", "OOMKilled", "Dead"))
            and state["Error"] == "" and type(container["RestartCount"]) is int and container["RestartCount"] == 0,
            "container did not exit cleanly")
    return state


def verify_identity(c, cid, name, marker, image_id, image_ref):
    m = c["Config"]
    require(re.fullmatch(r"[0-9a-f]{64}", cid) and c["Id"] == cid
            and c["Name"] == "/" + name and c["Image"] == image_id
            and m["Image"] == image_ref and (m.get("Labels") or {}).get(MARKER_LABEL) == marker,
            "container custody not proven")


def verify_container(c, cid, name, marker, image_id, user, stage, evidence, cfg, guest_args,
                     *, before_start=True):
    h, m = c["HostConfig"], c["Config"]
    verify_identity(c, cid, name, marker, image_id, cfg["image"])
    if before_start:
        require(c["State"]["Status"] == "created", "unexpected container state before start")
    require(c["Path"] == "/usr/bin/env" and m["Entrypoint"] == ["/usr/bin/env"]
            and c["Args"] == m["Cmd"] == guest_args and m["User"] == user,
            "container entrypoint")
    require(not any(m.get(k) for k in ("OpenStdin", "StdinOnce", "AttachStdin", "Tty")),
            "unexpected interactive container")
    require(h["NetworkMode"] == "none"
            and set((c["NetworkSettings"].get("Networks") or {})) <= {"none"}, "network isolation")
    require(not h["Privileged"] and h["ReadonlyRootfs"] and h["IpcMode"] == "private"
            and not any(h.get(k) for k in ("PidMode", "UsernsMode", "UTSMode")), "namespace isolation")
    require(not any(h.get(k) for k in ("Binds", "VolumesFrom", "CapAdd", "Devices", "DeviceRequests",
                "DeviceCgroupRules", "PortBindings", "Links", "ExtraHosts", "Dns", "DnsOptions", "DnsSearch", "GroupAdd")),
            "unexpected host access")
    require(not h["PublishAllPorts"] and h["CapDrop"] == ["ALL"]
            and h["SecurityOpt"] in (["no-new-privileges=true"], ["no-new-privileges:true"]),
            "privilege configuration")
    require(h["LogConfig"]["Type"] == "none" and not h["LogConfig"].get("Config")
            and m["Healthcheck"]["Test"] == ["NONE"] and h["Init"] is True,
            "container lifecycle")
    require((h["Tmpfs"] or {}) == {"/tmp": "rw,nosuid,nodev,noexec,mode=1777"}
            and h["PidsLimit"] == 256, "temporary storage or process budget")
    require(h["NanoCpus"] == cfg["cpus"] * 10**9
            and h["Memory"] == h["MemorySwap"] == cfg["memory_mib"] * 1024**2,
            "resource budget mismatch")
    for item in m["Env"] or ():
        key, sep, value = item.partition("=")
        require(sep and key in {"PATH", "LANG", "LC_ALL", "TZ"}
                and (key != "PATH" or all(p in ("/usr/local/sbin", "/usr/local/bin", "/usr/sbin", "/usr/bin", "/bin", "/sbin")
                                        for p in value.split(":"))), "unexpected image environment")
    want = {"/fixture": (str(stage), True), "/output": (str(evidence), False)}
    require(len(h["Mounts"]) == 2, "exactly two host mounts required")
    for mount in h["Mounts"]:
        require(mount["Target"] in want, "unexpected mount target")
        source, readonly = want.pop(mount["Target"])
        require(mount["Type"] == "bind" and mount["Source"] == source
                and mount.get("ReadOnly", False) is readonly
                and mount["BindOptions"]["NonRecursive"] is True
                and mount["BindOptions"]["Propagation"] == "rprivate", "host mount isolation")
    require(not want, "missing host mount")
    want = {"/fixture": (str(stage), False), "/output": (str(evidence), True)}
    tmpfs_seen = False
    for mount in c["Mounts"]:
        if mount["Type"] == "tmpfs" and mount["Destination"] == "/tmp":
            require(not tmpfs_seen, "duplicate temporary mount")
            tmpfs_seen = True
            continue
        require(mount["Destination"] in want, "unexpected effective mount")
        source, writable = want.pop(mount["Destination"])
        require(mount["Type"] == "bind" and mount["Source"] == source
                and mount["RW"] is writable and mount["Propagation"] == "rprivate", "effective mount isolation")
    require(not want, "missing effective mount")


def launch(root, parent, approved_sha, cfg, launcher_sha, snapshot):
    require(OUTER_ACCEPTANCE_ENABLED, "outer fixture acceptance not enabled in this source")
    contract_raw, inventory_raw, validate_receipt = _load_receipt_verifier(root, approved_sha, cfg, snapshot)
    info = Path(DOCKER).stat()
    require(stat.S_ISREG(info.st_mode) and info.st_uid == 0 and not info.st_mode & 0o022
            and os.access(DOCKER, os.X_OK), "trusted local Docker CLI absent")
    require(stat.S_ISSOCK(Path(SOCKET).stat().st_mode), "local Docker socket absent")
    # This launcher never installs Docker, registers an image or downloads it.
    os.umask(0o077)
    out = Path(tempfile.mkdtemp(prefix="scoped-pg-", dir=parent))
    cli, evidence = out / "cli", out / "evidence"
    cli.mkdir(mode=0o700)
    evidence.mkdir(mode=0o700)
    evidence_stat = evidence.lstat()
    evidence_identity = (evidence_stat.st_dev, evidence_stat.st_ino, evidence_stat.st_uid,
                         stat.S_IMODE(evidence_stat.st_mode))
    require(stat.S_ISDIR(evidence_stat.st_mode) and evidence_identity[2:] == (os.getuid(), 0o700),
            "private evidence ownership missing")
    env = {"PATH": "/usr/bin:/bin", "HOME": str(cli), "DOCKER_CONFIG": str(cli)}
    def docker(*args, timeout=20):
        require(type(timeout) in (int, float) and 0 < timeout <= 20, "bounded local command deadline required")
        result = subprocess.run([DOCKER, "--host", "unix://" + SOCKET, *args],
            env=env, cwd=out, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
            stderr=subprocess.PIPE, timeout=timeout, check=False)
        require(result.returncode == 0 and len(result.stdout) <= 8 * 1024 * 1024,
                "local Docker operation refused")
        return result.stdout.decode("utf-8", errors="strict")
    def inspect(*args, timeout=20):
        value = json.loads(docker(*args, timeout=timeout), object_pairs_hook=unique_object)
        require(type(value) is list and len(value) == 1, "ambiguous Docker identity")
        return value[0]
    image = inspect("image", "inspect", cfg["image"])
    require(image["Os"] == "linux" and cfg["image"] in (image.get("RepoDigests") or [])
            and not image["Config"].get("Volumes") and not image["Config"].get("ExposedPorts")
            and re.fullmatch(r"sha256:[0-9a-f]{64}", image["Id"]), "approved local image unavailable")
    uid, gid = os.getuid(), os.getgid()
    run_id = secrets.token_hex(32)
    require(run_id != "0" * 64, "run identity unavailable")
    host_time_inode = str(Path("/proc/self/ns/time").stat().st_ino)
    boot = Path("/proc/sys/kernel/random/boot_id").read_bytes()
    require(re.fullmatch(rb"[0-9a-f-]{36}\n", boot) is not None, "host boot identity unavailable")
    clock_bind = hashlib.sha256(run_id.encode("ascii") + b"\0" + boot).hexdigest()
    started_ns = time.monotonic_ns()
    deadline_ns = started_ns + CAPSULE_BUDGET_NS
    def remaining_timeout():
        return min(20, (deadline_ns - time.monotonic_ns()) / 1_000_000_000)
    guest_args = ["-i", "PATH=/usr/bin:/bin", "HOME=/tmp", "LANG=C", "LC_ALL=C", "TZ=UTC",
        "/usr/bin/python3", "-I", "-B", "-c", GUEST_CHECK, str(uid), str(gid), approved_sha,
        cfg["source_sha"], cfg["source_tree"], cfg["image"], launcher_sha, *snapshot[1:],
        run_id, str(deadline_ns), host_time_inode, clock_bind]
    name = "newapi-qa-scoped-pg-" + secrets.token_hex(16)
    marker = secrets.token_hex(32)
    write_json(out / "create-intent.json", {"name": name, "marker_label": MARKER_LABEL,
        "marker": marker, "run_id": run_id, "image": cfg["image"], "image_content_id": image["Id"],
        "contract_sha256": approved_sha, "staging": str(root), "evidence": str(evidence)})
    print("Scoped Chat capsule private evidence:", evidence, flush=True)
    reported_cid = None
    owned_cid = None
    eligible_to_start = False
    create_invoked = False
    normally_removed = False

    def attest(container, cid, *, before_start=True):
        verify_container(container, cid, name, marker, image["Id"], f"{uid}:{gid}",
                         root, evidence, cfg, guest_args, before_start=before_start)

    def custody_from_name():
        # Only a read-only exact-name lookup. A transient create failure can
        # leave an object even when the CLI never returns its ID. A match must
        # satisfy the entire pre-start isolation profile and the unique marker.
        observed = inspect("container", "inspect", name)
        recovered = observed["Id"]
        require(reported_cid is None or recovered == reported_cid, "reported container ID changed")
        attest(observed, recovered)
        return recovered

    try:
        require(immutable_snapshot(root) == snapshot, "staging changed before create")
        create_invoked = True
        returned = docker("create", "--name", name, "--label", f"{MARKER_LABEL}={marker}",
            "--pull", "never", "--network", "none", "--user", f"{uid}:{gid}",
            "--cap-drop", "ALL", "--security-opt", "no-new-privileges=true", "--ipc", "private",
            "--log-driver", "none", "--interactive=false", "--tty=false", "--init", "--read-only",
            "--no-healthcheck", "--pids-limit", "256", "--cpus", str(cfg["cpus"]),
            "--memory", f'{cfg["memory_mib"]}m', "--memory-swap", f'{cfg["memory_mib"]}m',
            "--tmpfs", "/tmp:rw,nosuid,nodev,noexec,mode=1777",
            "--mount", f"type=bind,source={root},target=/fixture,readonly,bind-recursive=disabled,bind-propagation=rprivate",
            "--mount", f"type=bind,source={evidence},target=/output,bind-recursive=disabled,bind-propagation=rprivate",
            "--entrypoint", "/usr/bin/env", cfg["image"], *guest_args, timeout=remaining_timeout()).strip()
        require(re.fullmatch(r"[0-9a-f]{64}", returned), "invalid created container identity")
        reported_cid = returned
        created = inspect("container", "inspect", reported_cid, timeout=remaining_timeout())
        attest(created, reported_cid)
        owned_cid = reported_cid
        write_json(out / "created-container.json", {"container_id": owned_cid,
            "contract_sha256": approved_sha, "image": cfg["image"]})
        require(immutable_snapshot(root) == snapshot, "staging changed before start")
        verify_stage(root, approved_sha, launcher_sha)
        host_written = write_json(evidence / "capsule-host.json", {"format": PROFILE, "contract_sha256": approved_sha,
            "source_sha": cfg["source_sha"], "source_tree": cfg["source_tree"], "image": cfg["image"], "run_id": run_id,
            "image_content_id": image["Id"], "container_id": owned_cid, "network": "none", "host_mount_count": 2,
            "nonrecursive_mounts": True, "ports_published": False, "cpus": cfg["cpus"],
            "memory_mib": cfg["memory_mib"], "pids_limit": 256, "immutable_snapshot_fs": snapshot[1],
            "staging_identity": list(snapshot), "launcher_sha256": launcher_sha})
        eligible_to_start = True
        start_invoked_ns = time.monotonic_ns()
        require(deadline_ns - start_invoked_ns >= 90_000_000_000, "insufficient same-capsule work and drain budget")
        require(docker("start", owned_cid, timeout=remaining_timeout()).strip() == owned_cid,
                "container start acknowledgement changed")
        while True:
            require(immutable_snapshot(root) == snapshot, "staging changed during run")
            observed = inspect("container", "inspect", owned_cid, timeout=remaining_timeout())
            attest(observed, owned_cid, before_start=False)
            observed_exit_ns = time.monotonic_ns()
            require(start_invoked_ns < observed_exit_ns < deadline_ns, "capsule observation past deadline")
            if observed["State"]["Status"] == "exited":
                state = _clean_exit(observed)
                break
            require(observed["State"]["Status"] == "running" and observed["State"]["OOMKilled"] is False
                    and observed["State"]["Running"] is True and observed["RestartCount"] == 0,
                    "capsule lifecycle timeout or unexpected state")
            time.sleep(min(1, max(0, remaining_timeout())))
        write_json(out / "capsule-exit.json", {"run_id": run_id, "exit_code": state["ExitCode"],
            "oom_killed": state["OOMKilled"], "finished_at": state["FinishedAt"],
            "started_monotonic_ns": start_invoked_ns, "observed_exit_monotonic_ns": observed_exit_ns,
            "deadline_monotonic_ns": deadline_ns})
        require(immutable_snapshot(root) == snapshot, "staging changed at completion")
        # This is never the --force failure cleanup path. Plain rm refuses if
        # an unexpected running incarnation still holds the named ID. An
        # acknowledged removal is required even for a valid guest packet.
        removed = docker("rm", owned_cid, timeout=remaining_timeout()).strip()
        require(removed == owned_cid, "plain exact-ID removal not acknowledged")
        normally_removed = True
        require(time.monotonic_ns() < deadline_ns, "capsule cleanup exceeded deadline")
        host_raw, guest_raw, provision_raw = _take_receipts(evidence, evidence_identity, uid)
        require(host_raw == host_written, "host receipt bytes changed")
        require(immutable_snapshot(root) == snapshot, "staging changed during receipt readback")
        # This dictionary is formed only on the narrow path through the
        # independently observed exit and cleanup above. No exception, timeout,
        # signal path or force cleanup can synthesize a success observation.
        receipt = validate_receipt(approved_contract_raw=contract_raw,
            approved_contract_sha256=approved_sha, approved_inventory_raw=inventory_raw,
            host_receipt_raw=host_raw, guest_receipt_raw=guest_raw, runner_receipt_raw=provision_raw,
            host_observation={"run_id": run_id, "container_id": owned_cid, "image_content_id": image["Id"],
                "staging_identity": list(snapshot), "state": state["Status"], "pid": state["Pid"],
                "exit_code": state["ExitCode"], "oom_killed": state["OOMKilled"],
                "timed_out": False, "cancelled": False, "forced_stop": False,
                "identity_revalidated": True, "staging_unchanged": True,
                "failure_artifact_present": False, "cleanup_mode": "remove-exited",
                "started_monotonic_ns": start_invoked_ns, "observed_exit_monotonic_ns": observed_exit_ns,
                "deadline_monotonic_ns": deadline_ns})
        require(time.monotonic_ns() < deadline_ns, "receipt verification exceeded deadline")
        write_json(out / "capsule-accepted.json", receipt)
    finally:
        if create_invoked and not normally_removed:
            try:
                if owned_cid is None:
                    owned_cid = custody_from_name()
                    write_json(out / "recovered-container.json", {"container_id": owned_cid,
                        "contract_sha256": approved_sha, "image": cfg["image"]})
                # Re-check the full profile by immutable ID before deleting.
                # Never pass the readable name or an unverified returned ID to rm.
                observed = inspect("container", "inspect", owned_cid)
                attest(observed, owned_cid, before_start=not eligible_to_start)
                if observed["State"]["Status"] in ("created", "exited") and observed["State"]["Running"] is False:
                    docker("rm", owned_cid)
                else:
                    docker("rm", "--force", owned_cid)
            except (OSError, ValueError, TypeError, KeyError, AttributeError, IndexError,
                    subprocess.SubprocessError):
                print("Capsule custody or cleanup unconfirmed; retain private create intent and evidence."
                      " No container was selected by name for deletion.", file=sys.stderr)
    print("Validated the exact same-run isolated fixture evidence after plain capsule removal.")


def main():
    require(OUTER_ACCEPTANCE_ENABLED, "outer fixture acceptance not enabled in this source")
    require(os.environ.get("QA_SCOPED_PROVISION_AUTHORIZED") == "yes",
            "execution not authorized")
    require(len(sys.argv) == 4, "expected staging, private evidence parent, contract SHA-256")
    require(sys.platform == "linux" and sys.flags.isolated and sys.dont_write_bytecode,
            "Linux and isolated Python -I -B required")
    root = canonical_directory(sys.argv[1])
    parent = canonical_directory(sys.argv[2])
    require(root != parent and root not in parent.parents and parent not in root.parents,
            "staging and evidence must be disjoint")
    require(os.getuid() != 0 and parent.stat().st_uid == os.getuid()
            and stat.S_IMODE(parent.stat().st_mode) == 0o700,
            "nonroot mode-0700 owned evidence parent required")
    snapshot = immutable_snapshot(root)
    launcher_sha = sha256(Path(__file__).resolve(strict=True))
    cfg = verify_stage(root, sys.argv[3], launcher_sha)
    require(immutable_snapshot(root) == snapshot, "staging changed during validation")
    def interrupted(signum, frame):
        raise InterruptedError("launcher interrupted")
    for signum in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
        signal.signal(signum, interrupted)
    launch(root, parent, sys.argv[3], cfg, launcher_sha, snapshot)


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, TypeError, KeyError, AttributeError, IndexError, RecursionError,
            subprocess.SubprocessError):
        print("Scoped Chat fixture refused; no host fallback or network retry.", file=sys.stderr)
        sys.exit(2)
