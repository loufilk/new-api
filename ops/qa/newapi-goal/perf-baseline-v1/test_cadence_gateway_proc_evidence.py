"""Offline fabricated proc projections only. No real /proc, sockets or pidfds."""

import copy
import hashlib
import json
import unittest

import cadence_gateway_proc_evidence as p

SUPERVISOR, UID, GID = 100, 1006, 1007
TIME_INODE = 405
TCP4 = b"  sl local_address rem_address st tx_queue rx_queue tr tm->when retrnsmt uid timeout inode\n"
TCP6 = TCP4.replace(b"rem_address", b"remote_address")


def stage_clock(*, enabled=True):
    row = {"schema": "native-chat-clock-domain-v1", "boot": "01234567-89ab-cdef-0123-456789abcdef",
           "kernel": "6.10.1-fixture", "config_sha": "4"*64, "evidence_sha": "5"*64,
           "clock": {"name": "CLOCK_MONOTONIC", "id": 1, "via": "clock_gettime_ns", "divisor": 1000},
           "established_us": 100_000,
           "kind": "time-ns-inode" if enabled else "kernel-global-monotonic"}
    return row | {"inode": TIME_INODE} if enabled else row


def proc_stat(pid, parent, birth, comm=b"worker (a) ) next", state=b"S"):
    # tail index 19 is field 22 (starttime); earlier numeric fields are not times.
    fields = [state, str(parent).encode()] + [b"0"]*17 + [str(birth).encode()] + [b"0"]*30
    return str(pid).encode() + b" (" + comm + b") " + b" ".join(fields) + b"\n"


def proc_status(pid, parent, uid=UID, gid=GID):
    return (f"Name:\tfixture\n"
            f"Pid:\t{pid}\nTgid:\t{pid}\nPPid:\t{parent}\n"
            f"NSpid:\t{pid}\nNStgid:\t{pid}\nUid:\t{uid} {uid} {uid} {uid}\n"
            f"Gid:\t{gid} {gid} {gid} {gid}\nState:\tS (sleeping)\n"
            "TracerPid:\t0\nNoNewPrivs:\t1\nSeccomp:\t2\n"
            + "".join(f"{k}:\t0000000000000000\n" for k in p.CAP_FIELDS)).encode()


def tcp_row(slot, port, inode, *, address="0100007F", state="0A", uid=UID, remote=None):
    remote = remote or ("0"*len(address)+":0000")
    tail = "3 0000000000000000" if state == "06" else "1 0000000000000000 100 0 0 10 64"
    return (f" {slot}: {address}:{port:04X} {remote} {state} 00000000:00000000 00:00000000 "
            f"00000000 {uid} 0 {inode} {tail}\n").encode()


def sample(*, enabled=True):
    scope = {"net": 401, "user": 402, "pidns": 403, "mount": 404,
             "uid": UID, "gid": GID, "clock": stage_clock(enabled=enabled)}
    clock_ref = p.clock_ref(scope["clock"])
    link = f"time:[{TIME_INODE}]".encode() if enabled else 2
    ns = {"net": b"net:[401]", "user": b"user:[402]", "pid": b"pid:[403]", "mnt": b"mnt:[404]",
          "time": link, "time_for_children": link}
    reg, early, late = {}, {}, {}
    tcp = TCP4
    # Include a normal non-listening TIME_WAIT row with inode zero.
    tcp += tcp_row(0, 56563, 0, state="06", uid=0, remote="0100007F:9C40")
    for i, r in enumerate(("supervisor", "postgres", "redis", "gateway")):
        identity = {"pid": SUPERVISOR+i, "birth": 1_000+i, "lease": str(i+1)*32}
        reg[r] = identity
        pid, birth = identity["pid"], identity["birth"]
        parent = 50 if r == "supervisor" else SUPERVISOR
        fds = [[0,b"<non-socket>"], [1,b"<non-socket>"], [2,b"<non-socket>"]]
        if r != "supervisor":
            fds += [[10+i, f"socket:[{8000+i}]".encode()]]
            tcp += tcp_row(i, p.PORTS[r], 8000+i)
        for bucket, phase in ((early, 100_100), (late, 100_300)):
            at = phase + 10*i
            bucket[r] = {"stat": proc_stat(pid,parent,birth), "status": proc_status(pid,parent),
                         "ns": ns.copy(), "clock_ref": clock_ref, "at_us": at, "complete": True,
                         "guard": {"lease": identity["lease"], "probe": "held-original-pidfd",
                                   "before_us": at-1, "after_us": at+1, "before_flags": 0, "after_flags": 0},
                         "fds": copy.deepcopy(fds)}
    table = {"subject_pid": SUPERVISOR, "subject_birth": 1000, "net": 401, "clock_ref": clock_ref,
             "begin_us": 100_200, "end_us": 100_205, "tcp4": tcp, "tcp6": TCP6}
    return {"scope":scope, "registry":reg, "before":early, "after":late,
            "first":table, "last":table | {"begin_us":100_220,"end_us":100_225}}


def fixture_pin(data):
    """Model re-sealing outside the pure matcher. Not an operational authority."""
    raw = json.dumps(data, sort_keys=True, separators=(",",":"), default=lambda value: {"bytes": value.hex()})
    return hashlib.sha256(raw.encode()).hexdigest()


class ProcEvidence(unittest.TestCase):
    def submit(self, data, expected_pin):
        received = copy.deepcopy(data)
        self.assertEqual(fixture_pin(received), expected_pin)
        return p.match(**received)

    def test_both_clock_kinds_and_comm_parentheses_are_accepted(self):
        self.assertEqual(p.stat_identity(proc_stat(110,100,2000)), (110,100,2000))
        for enabled in (True,False):
            with self.subTest(enabled=enabled):
                owners = p.match(**sample(enabled=enabled))
                self.assertEqual([(a.role,a.pid,a.birth,a.fd,a.inode,a.port) for a in owners], [
                    ("postgres",101,1001,11,8001,56561), ("redis",102,1002,12,8002,56562),
                    ("gateway",103,1003,13,8003,56563),
                ])

    def test_pid_birth_parent_and_namespace_view_cannot_be_substituted(self):
        def wrong_parent(x):
            for phase in ("before","after"):
                x[phase]["redis"].update(stat=proc_stat(102,101,1002),status=proc_status(102,101))

        for edit in (
            wrong_parent,
            lambda x:x["after"]["gateway"].update(stat=proc_stat(103,100,1004)),
            lambda x:x["after"]["supervisor"].update(stat=proc_stat(100,51,1000),status=proc_status(100,51)),
            lambda x:x["after"]["gateway"].update(stat=proc_stat(103,100,1003,state=b"Z")),
            lambda x:x["before"]["postgres"].update(status=proc_status(101,100).replace(b"NSpid:\t101",b"NSpid:\t1 101")),
            lambda x:x["before"]["redis"].update(status=proc_status(102,100)+b"Pid:\t102\n"),
            lambda x:x["before"]["redis"].update(status=proc_status(102,100,uid=1009)),
        ):
            t=sample()
            edit(t)
            with self.subTest(case=edit.__code__.co_firstlineno), self.assertRaises(p.Refusal):
                p.match(**t)

    def test_lease_and_process_envelope_do_not_use_snapshot_coincidence(self):
        for edit in (
            lambda x:x["after"]["redis"]["guard"].update(before_flags=1),
            lambda x:x["before"]["supervisor"]["guard"].update(lease="a"*32),
            lambda x:x["after"]["postgres"]["guard"].update(probe="raw-pid"),
            lambda x:x["before"]["postgres"].update(complete=False),
            lambda x:x["registry"]["postgres"].update(lease=x["registry"]["redis"]["lease"]),
            lambda x:x["registry"]["postgres"].update(pid=102),
            lambda x:x["after"]["gateway"].update(status=proc_status(103,100).replace(b"NoNewPrivs:\t1",b"NoNewPrivs:\t0")),
            lambda x:x["after"]["gateway"].update(status=proc_status(103,100).replace(b"CapEff:\t0000000000000000",b"CapEff:\t0000000000000001")),
        ):
            t=sample()
            edit(t)
            with self.subTest(case=edit.__code__.co_firstlineno), self.assertRaises(p.Refusal):
                p.match(**t)

    def test_clock_and_numeric_namespace_ambiguity_are_refused(self):
        for enabled,key,value in (
            (True,"time",2), (True,"time_for_children",b"time:[401]"), (False,"time",13),
            (False,"time",b"time:[405]"), (True,"net",b"net:[999]"), (True,"user",b"user:[999]"),
            (True,"pid",b"pid:[999]"), (True,"mnt",b"mnt:[999]"),
        ):
            s=sample(enabled=enabled)
            s["after"]["postgres"]["ns"][key] = value
            with self.subTest(enabled=enabled,key=key,value=value), self.assertRaises(p.Refusal):
                p.match(**s)
        s=sample()
        s["last"]["clock_ref"]="d"*64
        with self.assertRaisesRegex(p.Refusal,"net-subject"):
            p.match(**s)

    def test_wrong_listener_scope_or_ownership_even_if_both_tables_match(self):
        for changes in (
            {"tcp4": sample()["first"]["tcp4"].replace(b"0100007F:",b"00000000:")},
            {"tcp4": sample()["first"]["tcp4"]+tcp_row(4,56564,8004)},
            {"tcp4": sample()["first"]["tcp4"]+tcp_row(2,56561,9004)},
            {"tcp4": sample()["first"]["tcp4"].replace(b" 8003 ", b" 8002 ")},
            {"tcp4": sample()["first"]["tcp4"].replace(b" 1006 ", b" 1008 ")},
            {"tcp6": TCP6 + tcp_row(0,56562,8111,address="0"*31+"1")},
        ):
            s=sample()
            s["first"].update(changes)
            s["last"].update(changes)
            with self.subTest(blob=next(iter(changes.values()))[-70:]), self.assertRaises(p.Refusal):
                p.match(**s)

    def test_foreign_fd_duplicate_missing_and_post_sample_change(self):
        for edit in (
            lambda x:x["after"]["supervisor"]["fds"].append([4,b"socket:[8003]"]),
            lambda x:x["before"]["gateway"]["fds"].append([4,b"socket:[8003]"]),
            lambda x:x["after"]["gateway"]["fds"].append([13,b"<non-socket>"]),
            lambda x:x["after"]["gateway"]["fds"].pop(),
            lambda x:x["after"]["gateway"]["fds"][-1].__setitem__(0,20),
            lambda x:x["before"]["redis"]["fds"].append([15,b"missing"]),
            lambda x:x["before"]["redis"]["fds"].append([15,b"/unprojected/path"]),
        ):
            s=sample()
            edit(s)
            with self.subTest(case=edit.__code__.co_firstlineno), self.assertRaises(p.Refusal):
                p.match(**s)
        s=sample()
        for phase in ("before","after"):
            s[phase]["redis"]["fds"][-1][1]=b"socket:[8003]"
            s[phase]["gateway"]["fds"][-1][1]=b"socket:[8002]"
        with self.assertRaisesRegex(p.Refusal,"listener-owner-or-alias"):
            p.match(**s)

    def test_observation_must_bracket_both_tables_in_bounded_order(self):
        for edit in (
            lambda x:x["first"].update(subject_birth=1001),
            lambda x:x["first"].update(begin_us=100_090),
            lambda x:x["first"].update(end_us=100_260),
            lambda x:x["last"].update(end_us=100_350),
            lambda x:x["before"]["supervisor"]["guard"].update(before_us=99_999),
            lambda x:x["after"]["gateway"]["guard"].update(after_us=350_100),
        ):
            s=sample()
            edit(s)
            with self.subTest(case=edit.__code__.co_firstlineno), self.assertRaises(p.Refusal):
                p.match(**s)

    def test_adjacent_nonempty_intervals_accept_same_kernel_bytes(self):
        s = sample()
        self.assertEqual(s["first"]["tcp4"], s["last"]["tcp4"])
        self.assertEqual(s["first"]["tcp6"], s["last"]["tcp6"])
        cursor = 100_001
        early = list(reversed(s["before"].values()))
        late = list(s["after"].values())
        for obs in early + [s["first"], s["last"]] + late:
            if "guard" in obs:
                obs["guard"].update(before_us=cursor, after_us=cursor+1)
                obs["at_us"] = cursor
            else:
                obs.update(begin_us=cursor,end_us=cursor+1)
            cursor += 1
        self.assertNotEqual(fixture_pin(s["first"]), fixture_pin(s["last"]))
        self.assertEqual(len(self.submit(s, fixture_pin(s))), 3)

    def test_resealed_reuse_or_zero_width_is_rejected(self):
        original = sample()
        baseline_pin = fixture_pin(original)
        # The supplied bytes and all typed evidence are re-sealed, rather than
        # relying on an old digest to reject a copied or zero-width interval.
        def same_table(x):
            x["last"] = copy.deepcopy(x["first"])

        def same_guard(x):
            src, dst = x["before"]["postgres"], x["before"]["redis"]
            dst["guard"].update(before_us=src["guard"]["before_us"], after_us=src["guard"]["after_us"])
            dst["at_us"] = src["at_us"]

        def same_subject_twice(x):
            x["after"]["postgres"] = copy.deepcopy(x["before"]["postgres"])

        def zero_guard(x):
            dst = x["after"]["postgres"]
            dst["guard"].update(before_us=dst["at_us"],after_us=dst["at_us"])

        for edit, reason in (
            (same_table,"observation-order"),
            (same_guard,"observation-order"),
            (same_subject_twice,"observation-order"),
            (zero_guard,"snapshot-scope-or-order"),
            (lambda x:x["first"].update(end_us=x["first"]["begin_us"]),"net-subject"),
            (lambda x:x["last"].update(end_us=x["last"]["begin_us"]),"net-subject"),
        ):
            evidence = copy.deepcopy(original)
            edit(evidence)
            new_pin = fixture_pin(evidence)
            self.assertNotEqual(new_pin, baseline_pin)
            with self.subTest(reason=reason), self.assertRaisesRegex(p.Refusal, reason):
                self.submit(evidence, new_pin)

    def test_listen_tail_required_but_short_time_wait_is_valid(self):
        full = tcp_row(0,56561,8001)
        time_wait = tcp_row(1,56562,0,state="06",uid=0,remote="0100007F:FA12")
        self.assertEqual((len(full.split()),len(time_wait.split())), (17,12))
        self.assertEqual(p.tcp_listeners(TCP4+full+time_wait,4), ((b"0100007F:DCF1",UID,8001),))
        truncated = b" ".join(full.split()[:10])+b"\n"
        self.assertTrue(truncated.endswith(b"8001\n"))
        with self.assertRaisesRegex(p.Refusal, "tcp-listener-tail"):
            p.tcp_listeners(TCP4+truncated,4)

    def test_listener_tail_enforces_decimal_signed_widths_and_64_bit_hex_field(self):
        for at, malformed, reason in (
            (10,b"0","tcp-listener-refcount"),
            (10,b"2147483648","tcp-listener-refcount"),
            (11,b"00000000","tcp-listener-pointer-field"),
            (11,b"000000000000000g","tcp-listener-pointer-field"),
            (12,b"18446744073709551616","tcp-listener-rto"),
            (13,b"-1","tcp-listener-ato"),
            (14,b"4294967296","tcp-listener-ack"),
            (15,b"0x10","tcp-listener-cwnd"),
            (16,b"-1","tcp-listener-backlog"),
        ):
            row = tcp_row(0,56561,8001).split()
            row[at] = malformed
            with self.subTest(field=at, value=malformed), self.assertRaisesRegex(p.Refusal,reason):
                p.tcp_listeners(TCP4+b" ".join(row)+b"\n",4)

    def test_byte_and_row_caps_fail_closed(self):
        for blob in (TCP4[:-1], TCP4 + b"x"*131_072, TCP4 + tcp_row(0,56561,0), TCP4.replace(b"inode",b"bad")):
            with self.subTest(case=blob[:8]), self.assertRaises(p.Refusal):
                p.tcp_listeners(blob,4)
        with self.assertRaises(p.Refusal):
            p.socket_fds([[i,b"<non-socket>"] for i in range(p.MAX_FDS+1)])
        with self.assertRaises(p.Refusal):
            p.stat_identity(proc_stat(101,100,1001)[:-1])
