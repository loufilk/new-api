#!/usr/bin/env bash
# Source-only. Do not invoke until the owner authorizes the consolidated run.
set -euo pipefail
umask 077
die() { printf '%s\n' "Offline CORE fixture refused: $1" >&2; exit 2; }
[[ ${QA_RUN_AUTHORIZED:-} == yes && ${QA_OFFLINE_FIXTURE_AUTHORIZED:-} == yes ]] || die authorization
[[ $# == 3 ]] || die 'expected staging directory, private evidence parent, and approved manifest SHA-256'
input=$1 parent=$2 contract_sha=$3
[[ $input =~ ^/[a-zA-Z0-9_./-]+$ && $parent =~ ^/[a-zA-Z0-9_./-]+$ &&
   $contract_sha =~ ^[0-9a-f]{64}$ ]] || die arguments
[[ $(realpath -e -- "$input") == "$input" && $(realpath -e -- "$parent") == "$parent" ]] || die paths
[[ -d $input && -d $parent && $parent != "$input" && $parent != "$input/"* && $input != "$parent/"* ]] || die 'separate staging and evidence paths required'
uid=$(id -u); gid=$(id -g)
[[ $uid != 0 && $(stat -c %u -- "$parent") == "$uid" &&
   $(stat -c '%a' -- "$parent") == 700 ]] || die 'nonroot owner and mode-0700 evidence parent required'
docker_path=/usr/bin/docker
[[ -x $docker_path && -S /var/run/docker.sock ]] || die 'local Docker Unix socket unavailable'
self=$(realpath -e -- "${BASH_SOURCE[0]}") || die 'launcher identity unavailable'
[[ -f $self ]] || die 'launcher identity unavailable'
verify_inputs='
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import sys

def need(ok):
    if not ok:
        raise ValueError
def record(pairs):
    d = {}
    for k, v in pairs:
        need(k not in d)
        d[k] = v
    return d
def digest(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f,"sha256").hexdigest()

try:
    root, sha, launcher = Path(sys.argv[1]), sys.argv[2], Path(sys.argv[3])
    manifest = root / "contract.json"
    ms = manifest.lstat()
    need(stat.S_ISREG(ms.st_mode) and 0 < ms.st_size <= 8 * 1024 * 1024)
    raw = manifest.read_bytes()
    need(hashlib.sha256(raw).hexdigest() == sha)
    cfg = json.loads(raw, object_pairs_hook=record)
    need(set(cfg) == {"format","image","source_sha","tree","binary_sha","version","cpus","memory_mib","files","bootstrap"})
    need(cfg["format"] == "newapi-core-offline-fixture-v1")
    need(bool(re.fullmatch(r"[a-z0-9][a-z0-9./_-]*@sha256:[0-9a-f]{64}",cfg["image"])))
    for field in ("source_sha","tree","binary_sha"):
        need(bool(re.fullmatch(r"[0-9a-f]{40}",cfg[field])))
    need(bool(re.fullmatch(r"[a-zA-Z0-9._+-]{1,120}",cfg["version"])))
    need(cfg["version"].endswith("+g"+cfg["binary_sha"][:12]))
    need(type(cfg["cpus"]) is int and 1 <= cfg["cpus"] <= 32)
    need(type(cfg["memory_mib"]) is int and 1024 <= cfg["memory_mib"] <= 65536)
    boot = cfg["bootstrap"]
    if boot is not None:
        need(type(boot) is dict and set(boot) == {"sha","version"})
        need(bool(re.fullmatch(r"[0-9a-f]{40}",boot["sha"])))
        need(bool(re.fullmatch(r"[a-zA-Z0-9._+-]{1,120}",boot["version"])))
        need(boot["version"].endswith("+g"+boot["sha"][:12]))
    files = cfg["files"]
    need(type(files) is dict and 0 < len(files) <= 100000)
    harness = "source/ops/qa/core-upgrade/"
    runtime_execs = {"runtime/go/bin/go"}
    runtime_execs |= {"runtime/pg18/usr/lib/postgresql/18/bin/"+tool for tool in
                      ("postgres","initdb","pg_ctl","psql","pg_dump","createdb")}
    runtime_execs |= {"runtime/redis-oci/usr/local/bin/"+tool for tool in ("redis-server","redis-cli")}
    required = {harness+name for name in ("offline-fixture-launch.sh", "run.sh", "compare.py", "gates.py",
        "harness.py", "load_clock.py", "redis_pause.py", "metrics.py", "preflight.py", "price_oracle.py", "reconcile.py", "sample.py", "seed.go",
        "summarize.py")} | {"artifacts/gateway", "artifacts/seed"} | runtime_execs
    allowed_artifacts = {"artifacts/gateway","artifacts/seed"}
    if boot is not None:
        allowed_artifacts.add("artifacts/bootstrap")
    need(required <= files.keys() and any(k.startswith("runtime/") for k in files))
    need({k for k in files if k.startswith("artifacts/")} == allowed_artifacts)
    for name, spec in files.items():
        need(bool(re.fullmatch(r"[a-zA-Z0-9_@.+/-]+",name)))
        need(not any(p in ("",".","..") for p in name.split("/")))
        need(name.startswith(("source/","runtime/","artifacts/")))
        need(not any(p in (".env",".aws",".ssh",".kube",".netrc",".pgpass",".pg_service.conf") for p in name.split("/")))
        need(type(spec) is dict and set(spec) == {"sha256","mode"})
        need(bool(re.fullmatch(r"[0-9a-f]{64}",spec["sha256"])))
        need(spec["mode"] in ("0444","0555","0644","0755","0600","0700"))
    dirs = {Path(k).parent.as_posix() for k in files}
    dirs |= {p.as_posix() for d in tuple(dirs) for p in Path(d).parents}
    seen = set()
    device = root.stat().st_dev
    def fail_walk(error):
        raise error
    for cur, children, names in os.walk(root, followlinks=False,onerror=fail_walk):
        for name in children:
            p = Path(cur)/name
            s = p.lstat()
            need(stat.S_ISDIR(s.st_mode) and s.st_dev == device and not (s.st_mode & 0o022)
                 and p.relative_to(root).as_posix() in dirs)
        for name in names:
            p = Path(cur)/name
            s = p.lstat()
            need(stat.S_ISREG(s.st_mode) and s.st_dev == device and s.st_nlink == 1
                 and not (s.st_mode & 0o022))
            key = p.relative_to(root).as_posix()
            if key == "contract.json":
                continue
            need(key in files and key not in seen)
            spec = files[key]
            need(format(stat.S_IMODE(s.st_mode),"04o") == spec["mode"] and digest(p) == spec["sha256"])
            seen.add(key)
    need(seen == files.keys())
    need(digest(launcher) == files[harness+"offline-fixture-launch.sh"]["sha256"])
    for exe in allowed_artifacts | {harness+"run.sh"} | runtime_execs:
        need(int(files[exe]["mode"],8) & 0o111 != 0)
    for k in ("image","source_sha","tree","binary_sha","version","cpus","memory_mib"):
        print(cfg[k])
    if boot is not None:
        print(boot["sha"]); print(boot["version"])
except (KeyError,TypeError,ValueError,OSError,RecursionError,AttributeError):
    sys.exit(2)
'
profile=$(python3 -I -c "$verify_inputs" "$input" "$contract_sha" "$self") || die 'invalid or unapproved input manifest'
mapfile -t pins <<< "$profile"
[[ ${#pins[@]} == 7 || ${#pins[@]} == 9 ]] || die profile
image=${pins[0]}; revision=${pins[1]}; tree=${pins[2]}
binary_revision=${pins[3]}; version=${pins[4]}; cpus=${pins[5]}; mib=${pins[6]}
bootstrap_args=()
if [[ ${#pins[@]} == 9 ]]; then
    bootstrap_args=(QA_BOOTSTRAP_BINARY=/qa-input/artifacts/bootstrap "QA_BOOTSTRAP_REVISION=${pins[7]}" "QA_BOOTSTRAP_VERSION=${pins[8]}")
fi
out=$(mktemp -d -- "$parent/core-offline.XXXXXXXX") || die output
mkdir -m 700 -- "$out/cli" "$out/evidence" || die output
docker_local() {
    env -i PATH=/usr/bin:/bin HOME="$out/cli" DOCKER_CONFIG="$out/cli" \
        "$docker_path" --host unix:///var/run/docker.sock "$@"
}
cid=
cleanup() { [[ -z $cid ]] || docker_local rm -f "$cid" >/dev/null 2>&1 || :; }
trap cleanup EXIT
trap 'exit 2' HUP INT TERM

# No image pull/build or custom remote runtime. An image-declared volume would
# create hidden host state even before container validation.
image_id=$(docker_local image inspect "$image" 2>/dev/null | python3 -I -c '
import json,re,sys
a,=json.load(sys.stdin)
if (a.get("Os")!="linux" or sys.argv[1] not in (a.get("RepoDigests") or []) or
    a.get("Config",{}).get("Volumes") or not re.fullmatch(r"sha256:[0-9a-f]{64}",a.get("Id",""))):
    sys.exit(2)
print(a["Id"])
' "$image") || die 'locally preloaded pinned Linux QA image missing or declares volumes'

guest_check='
import json,os,sys
from pathlib import Path

uid=int(sys.argv[1])
status=dict(line.split(":",1) for line in Path("/proc/self/status").read_text().splitlines() if ":" in line)
if (os.getuid()!=uid or uid==0 or status["NoNewPrivs"].strip()!="1" or
    status["Seccomp"].strip()!="2" or any(int(status[k].strip(),16) for k in ("CapInh","CapPrm","CapEff","CapBnd","CapAmb"))):
    sys.exit(2)
if set(os.listdir("/sys/class/net"))!={"lo"} or not int(Path("/sys/class/net/lo/flags").read_text(),16)&1:
    sys.exit(2)
for f,offset,skip in (("/proc/net/route",0,1),("/proc/net/ipv6_route",-1,0)):
    if any(row.split()[offset]!="lo" for row in Path(f).read_text().splitlines()[skip:] if row.strip()):
        sys.exit(2)
expected = {"/qa-input":"ro","/qa-evidence":"rw"}
for row in Path("/proc/self/mountinfo").read_text().splitlines():
    prefix=row.split(" - ",1)[0].split()
    target=prefix[4]
    if target in ("/qa-input","/qa-evidence"):
        access=expected.pop(target,None)
        if (access is None or set(prefix[5].split(",")) & {"ro","rw"} != {access} or
            any(f.startswith(("shared:","master:","propagate_from:")) for f in prefix[6:])):
            sys.exit(2)
    elif target.startswith(("/qa-input/","/qa-evidence/")):
        sys.exit(2)
if expected:
    sys.exit(2)
with open("/qa-evidence/capsule-guest.json","x") as out:
    json.dump({"profile":"newapi-core-offline-fixture-v1","source_sha":sys.argv[2],
               "source_tree":sys.argv[3],"manifest_sha256":sys.argv[4],
               "image_digest":sys.argv[5],"interfaces":["lo"],"routes_off_loopback":False,
               "nonroot":True,"capabilities":False,"no_new_privileges":True,"seccomp_filter_active":True,
               "exact_private_guest_binds":True,"guest_submounts":False},out)
'
guest_entry='
umask 077
python3 -I -c "$1" "$2" "$3" "$4" "$5" "$6"
python3 -I -c "$7" /qa-input "$5" /qa-input/source/ops/qa/core-upgrade/offline-fixture-launch.sh >/dev/null
python -I -c "import sys; assert sys.version_info >= (3, 11); import aiohttp"
test "$(git -C /qa-input/source rev-parse HEAD)" = "$3"
test "$(git -C /qa-input/source rev-parse "HEAD^{tree}")" = "$4"
test "$(git -C /qa-input/source rev-parse --is-shallow-repository)" = false
exec /bin/bash /qa-input/source/ops/qa/core-upgrade/run.sh
'
# Pin the complete entrypoint arguments, not just the `env -i` prefix.
guest_args=(-i PATH=/usr/local/bin:/usr/bin:/bin HOME=/tmp GIT_OPTIONAL_LOCKS=0
    QA_RUN_AUTHORIZED=yes QA_RUNTIME=/qa-input/runtime QA_BINARY=/qa-input/artifacts/gateway
    "QA_HARNESS_REVISION=$revision" "QA_BINARY_REVISION=$binary_revision" "QA_BINARY_VERSION=$version"
    QA_SEED_BINARY=/qa-input/artifacts/seed "QA_SEED_REVISION=$revision"
    QA_EVIDENCE=/qa-evidence/run "${bootstrap_args[@]}" /bin/bash -euc "$guest_entry" guest
    "$guest_check" "$uid" "$revision" "$tree" "$contract_sha" "$image" "$verify_inputs")
# Fixed standalone Linux topology: no host namespace, network or daemon socket.
# Every application, worker, mock, database and load process is launched inside.
created=$(docker_local create --pull never --network none --user "$uid:$gid" \
    --cap-drop ALL --security-opt no-new-privileges=true --ipc private \
    --log-driver none --interactive=false --tty=false \
    --init --read-only --no-healthcheck --cpus "$cpus" --memory "${mib}m" --memory-swap "${mib}m" \
    --tmpfs /tmp:rw,nosuid,nodev,noexec,mode=1777 \
    --mount "type=bind,source=$input,target=/qa-input,readonly,bind-recursive=disabled,bind-propagation=rprivate" \
    --mount "type=bind,source=$out/evidence,target=/qa-evidence,bind-recursive=disabled,bind-propagation=rprivate" \
    --entrypoint /usr/bin/env "$image" "${guest_args[@]}" 2>/dev/null) || die 'cannot create approved offline capsule'
[[ $created =~ ^[0-9a-f]{64}$ ]] || die 'unexpected capsule identity'
cid=$created
docker_local inspect "$cid" 2>/dev/null | python3 -I -c '
import json,sys
c,=json.load(sys.stdin)
h=c["HostConfig"]; m=c["Config"]
def need(ok):
    if not ok:
        sys.exit(2)
need(c["Id"]==sys.argv[1] and c["Image"]==sys.argv[2] and c["State"]["Status"]=="created")
need(c["Path"]=="/usr/bin/env" and m["Entrypoint"]==["/usr/bin/env"] and
     c["Args"]==m["Cmd"]==sys.argv[9:] and m["User"]==sys.argv[3])
need(not any(m.get(k) for k in ("OpenStdin","StdinOnce","AttachStdin","Tty")))
need(h["NetworkMode"]=="none" and set((c["NetworkSettings"].get("Networks") or {}))<={"none"})
need(not h["Privileged"] and h["ReadonlyRootfs"] and h["IpcMode"]=="private")
need(not h["PidMode"] and not h["UsernsMode"] and not h.get("UTSMode"))
need(not any(h.get(k) for k in ("Binds","VolumesFrom","CapAdd","Devices","DeviceRequests","DeviceCgroupRules","PortBindings","Links","ExtraHosts","Dns","DnsOptions","DnsSearch","GroupAdd")))
need(not h["PublishAllPorts"] and h["CapDrop"]==["ALL"] and
     h["SecurityOpt"] in (["no-new-privileges=true"],["no-new-privileges:true"]))
need(h["LogConfig"]["Type"]=="none" and not h["LogConfig"].get("Config"))
need(m["Healthcheck"]["Test"]==["NONE"] and (h["Tmpfs"] or {})=={"/tmp":"rw,nosuid,nodev,noexec,mode=1777"})
need(h["NanoCpus"]==int(sys.argv[6])*10**9 and h["Memory"]==h["MemorySwap"]==int(sys.argv[7])*1024**2)
for item in m["Env"] or ():
    key,sep,value=item.partition("=")
    need(sep and key in {"PATH","LANG","LC_ALL","TZ"} and
         (key!="PATH" or all(p in ("/usr/local/sbin","/usr/local/bin","/usr/sbin","/usr/bin","/bin","/sbin")
                            for p in value.split(":"))))
want={"/qa-input":(sys.argv[4],True),"/qa-evidence":(sys.argv[5],False)}
need(len(h["Mounts"])==len(want))
for item in h["Mounts"]:
    source,ro=want.pop(item["Target"])
    # On Moby, the writable mount can omit the false ReadOnly field.
    need(item["Type"]=="bind" and item["Source"]==source and item.get("ReadOnly",False) is ro)
    need(item["BindOptions"]["NonRecursive"] is True and item["BindOptions"]["Propagation"]=="rprivate")
need(not want)
want={"/qa-input":(sys.argv[4],False),"/qa-evidence":(sys.argv[5],True)}
tmpfs_seen=False
for item in c["Mounts"]:
    if item["Type"]=="tmpfs" and item["Destination"]=="/tmp":
        need(not tmpfs_seen)
        tmpfs_seen=True
        continue
    source,rw=want.pop(item["Destination"])
    need(item["Type"]=="bind" and item["Source"]==source and item["RW"] is rw and item["Propagation"]=="rprivate")
need(not want)
print(json.dumps({"profile":"newapi-core-offline-fixture-v1","image_content_id":c["Image"],
                  "manifest_sha256":sys.argv[8],"network_mode":"none","ports_published":False,
                  "readonly_input":True,"nonrecursive_mounts":True,"daemon_log_driver":"none","nonroot":True,
                  "cpus":int(sys.argv[6]),"memory_mib":int(sys.argv[7])}))
' "$cid" "$image_id" "$uid:$gid" "$input" "$out/evidence" "$cpus" "$mib" "$contract_sha" "${guest_args[@]}" >"$out/evidence/capsule-host.json" 2>/dev/null ||
    die 'effective Linux capsule configuration failed closed'

printf '%s\n' "Offline capsule evidence is private: $out/evidence"
rc=0
docker_local start --attach "$cid" >"$out/launcher-private.log" 2>&1 || rc=$?
state=$(docker_local inspect --format '{{.State.Status}} {{.State.ExitCode}}' "$cid" 2>/dev/null) || die 'capsule result unknown'
[[ $rc == 0 && $state == 'exited 0' && -s $out/evidence/capsule-guest.json && -s $out/evidence/capsule-host.json ]] ||
    die 'capsule failed; retain private diagnostics and do not accept partial evidence'
printf '%s\n' 'Offline capsule completed; formal comparison does not yet enforce this receipt.'
