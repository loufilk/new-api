"""Pure matching of owned synthetic-fixture proc snapshots; never reads procfs."""

import hashlib
import json
import re
from dataclasses import dataclass

PORTS = {"postgres": 56561, "redis": 56562, "gateway": 56563}
SUBJECTS = {"supervisor", *PORTS}
HOST = "127.0.0.1"
PORT_HEX = b"0100007F"
MAX_WINDOW_US = 250_000
MAX_FDS = 1024
TCP_HEADER = b"sl local_address rem_address st tx_queue rx_queue tr tm->when retrnsmt uid timeout inode".split()
CAP_FIELDS = ("CapInh", "CapPrm", "CapEff", "CapBnd", "CapAmb")


class Refusal(ValueError):
    """Fixed diagnostic string; does not expose raw proc/FD output."""


@dataclass(frozen=True)
class Owner:
    role: str
    pid: int
    birth: int
    fd: int
    inode: int
    port: int


def require(ok, reason="invalid-evidence"):
    if not ok:
        raise Refusal(reason)


def shape(value, names):
    require(type(value) is dict and set(value) == set(names))
    return value


def integer(value, minimum=1, maximum=2**64-1):
    return type(value) is int and minimum <= value <= maximum


def uint(value, minimum=1, maximum=2**64-1, reason="invalid-number"):
    require(type(value) is bytes and re.fullmatch(br"(?:0|[1-9][0-9]{0,19})", value), reason)
    n = int(value)
    require(integer(n, minimum, maximum), reason)
    return n


def text_match(value, pattern):
    return type(value) is str and re.fullmatch(pattern, value) is not None


def lines(raw, size, count, reason):
    require(type(raw) is bytes and 0 < len(raw) <= size and raw.endswith(b"\n")
            and b"\r" not in raw and b"\0" not in raw and raw.count(b"\n") <= count, reason)
    return raw[:-1].split(b"\n")


def stat_identity(raw):
    """Return PID, PPID, and starttime ticks; comm is never returned."""
    line, = lines(raw, 8192, 1, "stat-shape")
    pid, marker, rest = line.partition(b" (")
    comm, end, tail = rest.rpartition(b") ")
    require(marker and end and len(comm) <= 1024, "stat-comm")
    fields = tail.split()
    require(20 <= len(fields) <= 64 and fields[0] in (b"R", b"S")
            and all(re.fullmatch(br"-?[0-9]{1,20}", v) for v in fields[1:]), "stat-fields-or-state")
    return uint(pid, 2, 2**31-1), uint(fields[1], 0, 2**31-1), uint(fields[19])


def status_matches(raw, pid, parent, uid, gid):
    fields = {}
    for line in lines(raw, 16_384, 128, "status-shape"):
        k, sep, v = line.partition(b":")
        require(sep and re.fullmatch(br"[a-zA-Z][a-zA-Z0-9_]*", k) and k not in fields, "status-duplicate-or-key")
        fields[k] = v.strip()
    for name, wanted in ((b"Pid", pid), (b"Tgid", pid), (b"PPid", parent), (b"NSpid", pid), (b"NStgid", pid)):
        # Single same-procfs index only; ambiguous ancestor PID views are inadmissible.
        require(uint(fields.get(name), 0, 2**31-1, "status-pid-view") == wanted, "status-pid-mismatch")
    for name, wanted in ((b"Uid", uid), (b"Gid", gid)):
        values = fields.get(name, b"").split()
        require(len(values) == 4 and all(uint(v, 1, 2**32-2) == wanted for v in values), "status-owner")
    require(fields.get(b"State", b"").split()[:1] in ([b"R"], [b"S"]), "status-state")
    require(fields.get(b"NoNewPrivs") == b"1" and fields.get(b"Seccomp") == b"2"
            and fields.get(b"TracerPid") == b"0", "status-confinement")
    require(all(fields.get(k.encode()) == b"0000000000000000" for k in CAP_FIELDS), "status-capabilities")


def listen_tail(fields):
    # Linux v6.18.64 get_tcp4_sock/get_tcp6_sock, original Dot x86_64.
    require(len(fields) == 17, "tcp-listener-tail")
    refs, pointer, rto, ato, ack, cwnd, backlog = fields[10:]
    uint(refs, 1, 2**31-1, "tcp-listener-refcount")
    require(re.fullmatch(br"[0-9a-f]{16}", pointer) is not None, "tcp-listener-pointer-field")
    uint(rto, 0, reason="tcp-listener-rto")
    uint(ato, 0, reason="tcp-listener-ato")
    uint(ack, 0, 2**32-1, "tcp-listener-ack")
    uint(cwnd, 0, 2**32-1, "tcp-listener-cwnd")
    uint(backlog, 0, 2**31-1, "tcp-listener-backlog")


def tcp_listeners(raw, family):
    """Return (normalized endpoint bytes, uid, socket_inode) for kernel TCP LISTEN rows."""
    require(type(family) is int and family in (4, 6), "tcp-family")
    header, *rows = lines(raw, 131_072, 513, "tcp-shape")
    columns = header.split()
    require(len(columns) == len(TCP_HEADER) and columns[2] in (b"rem_address", b"remote_address"), "tcp-header")
    columns[2] = b"rem_address"
    require(columns == TCP_HEADER, "tcp-header")
    width = 8 if family == 4 else 32
    address = br"[0-9A-Fa-f]{%d}:[0-9A-Fa-f]{4}" % width
    valid_states = tuple(f"{n:02X}".encode() for n in range(1, 14))
    inodes, slots = set(), set()
    found = []
    for row in rows:
        f = row.split()
        require(10 <= len(f) <= 24 and f[0].endswith(b":"), "tcp-columns")
        slot = uint(f[0][:-1], 0, 2**31-1)
        require(slot not in slots and f[3] in valid_states
                and all(re.fullmatch(address, value) for value in f[1:3]), "tcp-row")
        slots.add(slot)
        require(re.fullmatch(br"[0-9A-Fa-f]{8}:[0-9A-Fa-f]{8}", f[4]) is not None
                and re.fullmatch(br"[0-9A-Fa-f]{2}:[0-9A-Fa-f]{8}", f[5]) is not None
                and re.fullmatch(br"[0-9A-Fa-f]{8}", f[6]) is not None, "tcp-row")
        uid, inode = uint(f[7], 0, 2**32-2), uint(f[9], 0)
        uint(f[8], 0)
        if f[3] == b"0A":
            listen_tail(f)
            require(inode > 0 and inode not in inodes and f[2] == b"0"*width+b":0000", "tcp-listener")
            inodes.add(inode)
            found.append((f[1].upper(), uid, inode))
    return tuple(found)


def socket_fds(rows):
    """Parse successful fd readlink projections; do not accept ordinary path targets."""
    require(type(rows) in (list, tuple) and len(rows) <= MAX_FDS, "fd-shape")
    seen, sockets = set(), {}
    for row in rows:
        require(type(row) in (list, tuple) and len(row) == 2, "fd-row")
        fd, target = row
        require(integer(fd, 0, 2**31-1) and fd not in seen and type(target) is bytes
                and len(target) <= 40, "fd-row-or-alias")
        seen.add(fd)
        if target != b"<non-socket>":
            m = re.fullmatch(br"socket:\[([1-9][0-9]{0,19})\]", target)
            require(m is not None, "unobserved-fd")
            sockets[fd] = uint(m[1], 1)
    return sockets


def clock_ref(domain):
    """Validate shape of previous v2 approval, not its proof or actual clock."""
    require(type(domain) is dict, "clock-domain")
    kind = domain.get("kind")
    require(kind in ("time-ns-inode", "kernel-global-monotonic"), "clock-domain")
    keys = {"schema", "kind", "boot", "kernel", "config_sha", "evidence_sha", "clock", "established_us"}
    shape(domain, keys | ({"inode"} if kind == "time-ns-inode" else set()))
    require(domain["schema"] == "native-chat-clock-domain-v1"
            and text_match(domain["boot"], r"[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}")
            and text_match(domain["kernel"], r"[A-Za-z0-9_.+~-]{1,96}")
            and all(text_match(domain[k], "[a-f0-9]{64}") for k in ("config_sha", "evidence_sha"))
            and integer(domain["established_us"]), "clock-domain")
    clock = shape(domain["clock"], ("name", "id", "via", "divisor"))
    require(clock["name"] == "CLOCK_MONOTONIC" and clock["via"] == "clock_gettime_ns"
            and type(clock["id"]) is int and clock["id"] == 1
            and type(clock["divisor"]) is int and clock["divisor"] == 1000, "clock-domain")
    if kind == "time-ns-inode":
        require(integer(domain["inode"]), "time-ns-unobserved")
    body = json.dumps(domain, sort_keys=True, separators=(",", ":"), ensure_ascii=False).encode()
    return hashlib.sha256(body).hexdigest()


def ns_match(links, scope):
    shape(links, ("net", "user", "pid", "mnt", "time", "time_for_children"))
    for tag, attr in (("net","net"), ("user","user"), ("pid","pidns"), ("mnt","mount")):
        require(type(links[tag]) is bytes and links[tag] == f"{tag}:[{scope[attr]}]".encode(), "namespace")
    for key in ("time", "time_for_children"):
        link = links[key]
        inode = scope["clock"].get("inode")
        if inode is not None:
            require(type(link) is bytes and link == f"time:[{inode}]".encode(), "time-namespace")
        else:
            # Independently approved disabled config, never fallback on a read failure.
            require(type(link) is int and link == 2, "time-namespace")


def subject(sample, expected, parent, scope, ref, *, supervisor):
    shape(sample, ("stat", "status", "ns", "clock_ref", "at_us", "guard", "fds", "complete"))
    guard = shape(sample["guard"], ("lease", "probe", "before_us", "after_us", "before_flags", "after_flags"))
    require(guard["lease"] == expected["lease"] and guard["probe"] == "held-original-pidfd"
            and type(guard["before_flags"]) is int and guard["before_flags"] == 0
            and type(guard["after_flags"]) is int and guard["after_flags"] == 0, "lifetime-unknown")
    begin, at, end = guard["before_us"], sample["at_us"], guard["after_us"]
    require(integer(begin, scope["clock"]["established_us"]) and integer(at, begin) and integer(end, at)
            and begin < end and sample["clock_ref"] == ref and sample["complete"] is True,
            "snapshot-scope-or-order")
    pid, ppid, birth = stat_identity(sample["stat"])
    require(pid == expected["pid"] and birth == expected["birth"]
            and (supervisor or ppid == parent), "pid-birth-or-parent")
    status_matches(sample["status"], pid, ppid, scope["uid"], scope["gid"])
    ns_match(sample["ns"], scope)
    return (pid, ppid, birth), socket_fds(sample["fds"]), begin, end


def net_snapshot(raw, owner, net, ref):
    shape(raw, ("subject_pid", "subject_birth", "net", "clock_ref", "begin_us", "end_us", "tcp4", "tcp6"))
    require(all(integer(raw[k], 1) for k in ("subject_pid","subject_birth","net","begin_us","end_us"))
            and raw["subject_pid"] == owner["pid"] and raw["subject_birth"] == owner["birth"]
            and raw["net"] == net and raw["clock_ref"] == ref and raw["begin_us"] < raw["end_us"],
            "net-subject")
    require(not tcp_listeners(raw["tcp6"], 6), "unexpected-ipv6-listener")
    return tcp_listeners(raw["tcp4"], 4)


def match(scope, registry, before, after, first, last):
    """A successful match is conditional on externally attested measurement/custody."""
    shape(scope, ("net", "user", "pidns", "mount", "uid", "gid", "clock"))
    require(all(integer(scope[k]) for k in ("net","user","pidns","mount","uid","gid")), "scope")
    ref = clock_ref(scope["clock"])
    shape(registry, SUBJECTS)
    shape(before, SUBJECTS)
    shape(after, SUBJECTS)
    pids, leases = set(), set()
    for item in registry.values():
        shape(item, ("pid", "birth", "lease"))
        require(integer(item["pid"], 2, 2**31-1) and integer(item["birth"])
                and text_match(item["lease"], "[a-f0-9]{32}") and item["pid"] not in pids
                and item["lease"] not in leases, "registry-identity")
        pids.add(item["pid"])
        leases.add(item["lease"])
    lead = registry["supervisor"]
    early, late = ({r: subject(s, registry[r], lead["pid"], scope, ref, supervisor=r=="supervisor")
                    for r,s in batch.items()} for batch in (before, after))
    require(all(early[r][0] == late[r][0] for r in SUBJECTS), "identity-changed")
    a = net_snapshot(first, lead, scope["net"], ref)
    b = net_snapshot(last, lead, scope["net"], ref)
    windows = (sorted(frame[2:] for frame in early.values())
               + [(first["begin_us"], first["end_us"]), (last["begin_us"], last["end_us"])]
               + sorted(frame[2:] for frame in late.values()))
    # Every component has positive width. Equality is allowed only at an
    # adjacent boundary, never for a reused or overlapping interval.
    require(all(a[1] <= b[0] for a,b in zip(windows, windows[1:]))
            and 0 < windows[-1][1] - windows[0][0] <= MAX_WINDOW_US, "observation-order")
    require(len(a) == len(b) == len(PORTS) and set(a) == set(b), "listener-set")
    expected = {PORT_HEX + f":{port:04X}".encode(): role for role,port in PORTS.items()}
    require({address for address,_,_ in a} == set(expected), "listener-bind")
    out = []
    for address, uid, inode in a:
        role = expected[address]
        require(uid == scope["uid"], "listener-uid")
        matches = []
        for batch in (early, late):
            links = [(r,fd) for r,frame in batch.items() for fd,target in frame[1].items() if target == inode]
            require(len(links) == 1 and links[0][0] == role, "listener-owner-or-alias")
            matches.append(links[0][1])
        require(matches[0] == matches[1], "listener-fd-changed")
        out.append(Owner(role, registry[role]["pid"], registry[role]["birth"], matches[0], inode, PORTS[role]))
    return tuple(sorted(out, key=lambda item: item.port))


if __name__ == "__main__":
    raise SystemExit("Passive proof parser only; no procfs reads or launcher.")
