"""Fabricated offline evidence only: no subprocesses, listeners, or runtime accounts."""

import copy
import os
import tempfile
import unittest
from pathlib import Path

import cadence_gateway_supervisor_preflight as q

REV, TREE, RUN = "a" * 40, "b" * 40, "abcdef012345"
BOOT = "01234567-89ab-cdef-0123-456789abcdef"
ID = "chatcmpl-coreqa-" + "4" * 32
LOCAL = "5" * 39
MARKER = "coreqa:" + RUN + ":hot:long:0"
ROOT = "/tmp/newapi-chat-supervisor-" + RUN
CLOCK = {"boot": BOOT, "time": 400}
BUILD = q.build_layout(RUN)


def rawpin(row):
    raw = q.canonical(row)
    return raw, q.digest(raw)


def pins(proofs):
    return {key: q.digest(raw) for key, raw in proofs.items()}


def staging():
    files = {k: q.digest(k.encode()) for k in q.FILES} | q.PINNED_RUNTIME
    outer = {"boot": BOOT, "net": 201, "user": 301, "time": 400}
    inner = {"boot": BOOT, "net": 202, "user": 302, "time": 400, "uid": 1000, "gid": 1000,
             "caps": [0]*5, "seccomp": 2, "nnpriv": True, "interfaces": [[q.HOST, "lo", True]],
             "off_loopback_routes": 0, "inherited_sockets": 0, "tmpfs": True, "nested_mounts": 0,
             "limits": {"free_bytes": 2_200_000_000, "nofile": 16384}, "listeners": [],
             "pid": 100, "start_ticks": 10000}
    layout = {"checkout_layout": "repository-relative", "checkout": BUILD["checkout"],
              "filesystem": "tmpfs", "fresh": True,
              "root": ROOT, "cwd": ROOT+"/work", "HOME": ROOT+"/home", "TMPDIR": ROOT+"/tmp",
              "XDG_CACHE_HOME": ROOT+"/cache", "body_cache": ROOT+"/tmp/new-api-body-cache",
              "body_cache_override": ""}
    env = {"CGO_ENABLED": "0", "GOTOOLCHAIN": "local", "GOFLAGS": "", "GOWORK": "off",
           "GOPROXY": "off", "GOOS": "linux", "GOARCH": "amd64", "GOENV": "off"}
    values = {
        "source": {"native": [REV,TREE], "connector": [REV,TREE], "dirty": False, "anchor_ancestor": True,
                   "clean_after_gateway": True, "clean_after_seed": True},
        "modules": {"sums": {f: "a"*64 for f in q.MODULES}, "graph": "b"*64},
        "build": {"env": env, "paths": BUILD, "records": {
            name: {"argv": q.build_argv(name, RUN), "output": BUILD["artifacts"] + "/" + name,
                   "cwd": BUILD["checkout"], "go_sha": files["go"], "sha": files[name],
                   "go_build_id": "a"*36} for name in ("gateway", "seed")}},
        "python-runtime": {"version": "3.12.16", "exes": {"python": files["python"]}, "inventory_sha": "b"*64},
        "pg-runtime": {"version": "18.6", "inventory_sha": "c"*64,
                       "exes": {name: files[name] for name in ("postgres", "initdb", "psql", "createdb")}},
        "redis-runtime": {"version": "8.8.0", "inventory_sha": "d"*64,
                          "exes": {name: files[name] for name in ("redis", "redis-cli")}},
        "bootstrap": {"outer": outer, "inner": {k: inner[k] for k in
                     ("boot", "net", "user", "time", "uid", "gid", "pid", "start_ticks")},
                      "fresh": True, "enforced_seccomp": True, "mounts_reviewed": True,
                      "lock": "/tmp/newapi-perf-baseline-v1-1000.lock", "same_uid_flock_exclusive": True,
                      "inherited_socket_count": 0, "proxies": False},
    }
    proofs = {k: q.canonical(v) for k, v in values.items()}
    for role, tag in (("gateway", "api_only"), ("seed", "core_upgrade_qa")):
        main = "github.com/QuantumNous/new-api" + ("/ops/qa/core-upgrade" if role == "seed" else "")
        opts = {"vcs": "git", "vcs.revision": REV, "vcs.modified": "false", "GOOS": "linux",
                "GOARCH": "amd64", "CGO_ENABLED": "0", "-tags": tag, "-trimpath": "true",
                "-compiler": "gc", "-buildmode": "exe"}
        proofs[role + "-buildinfo"] = (f"{BUILD['artifacts']}/{role}: go1.27.5\n\tpath\t{main}\n" +
                                       "".join(f"\tbuild\t{k}={v}\n" for k, v in opts.items())).encode()
    return {"schema": q.GATE + ":stage", "run": RUN, "base": q.BASE, "revision": REV,
            "tree": TREE, "outer": outer, "inner": inner, "layout": layout, "files": files,
            "proofs": pins(proofs), "synthetic_only": True}, proofs


def stage(row, proofs):
    raw, pin = rawpin(row)
    return q.stage(raw, pin, proofs, revision=REV, tree=TREE)


def ready(row, st):
    after = copy.deepcopy(row["inner"])
    after["limits"]["free_bytes"] = 2_100_000_000
    roles = {}
    for i, (role, port) in enumerate(q.PORTS.items(), 1):
        roles[role] = {"pid": 110+i, "parent": 100, "start_ticks": 10000+i,
                       "boot": BOOT, "net": 202, "user": 302, "time": 400,
                       "uid": 1000, "gid": 1000, "caps": [0]*5, "nnpriv": True,
                       "seccomp": 2, "exe": row["files"][role], "socket_inode": 990+i,
                       "family": "tcp4", "bind": q.HOST, "port": port}
        if role == "gateway":
            roles[role]["stdout_pipe"] = {"fd": 1, "kind": "pipe", "inode": 6400}
        after["listeners"].append(["tcp4", q.HOST, port, 990+i])
    sample = {"schema": q.GATE + ":ready", "stage": st.pin, "measured_at_us": 1_000_000,
            "namespace": after, "roles": roles, "fixture": "9"*64,
            "postgres": {"build": "18.6", "pid": 111, "database": "coreupgrade", "user": "qa",
                         "data": ROOT+"/pgdata", "is_recovery": False, "system_id": "1999999999999999999",
                         "address": q.HOST, "port": 56561, "version_num": 180006, "fsync": "on",
                         "synchronous_commit": "on", "full_page_writes": "on", "max_connections": 100},
            "redis": {"pid": 112, "run_id": "9"*40, "address": q.HOST, "port": 56562,
                      "data": ROOT+"/redis", "version": "8.8.0", "appendonly": "yes",
                      "appendfsync": "everysec", "group_exists": True, "queue": [0,0,0]},
            "gateway": {"pid": 113, "mode": "speed_first", "node": "master", "migration": "serve",
                        "fresh_data": True, "db": "coreupgrade", "log_db": "coreupgrade", "pg_port": 56561,
                        "redis_port": 56562, "sqlite_files": 0, "prior_receipts": 0,
                        "channel_key_is_fixture": True, "options_default": True, "plugins_disabled": True,
                        "chat_to_responses_disabled": True, "body_cache_override": "", "hot_user": 5301,
                        "hot_token": 5401, "reservation_mode": "off", "readyz": True},
            "channels": [[5501, 1, "http://127.0.0.1:56564", q.MODEL]],
            "abilities": [[5501, "default", q.MODEL]]}
    proofs = {k: q.canonical(v) for k, v in {
        "listeners": {"namespace": after, "roles": roles}, "pg": sample["postgres"],
        "redis": sample["redis"], "gateway": sample["gateway"],
        "fixture": {"fixture_sha": sample["fixture"], "synthetic_only": True,
                    "users": [5301, 5302], "tokens": [5401, 5402],
                    "channels": sample["channels"], "abilities": sample["abilities"]},
    }.items()}
    return sample | {"proofs": pins(proofs)}, proofs


def offer(stage_row, good):
    receipts = q.document(good.receipt, q.digest(good.receipt))
    files = stage_row["files"]
    pins = {k: files[k] for k in (*q.PORTS, "supervisor", "cadence", "seed", "python")}
    pins.update({k: files["adapter"] for k in ("producer", "receiver", "recorder")})
    pins.update(fixture=receipts["fixture"], admission=q.digest(good.receipt))
    return {"schema": "coreqa-chat-hop-v1", "revision": REV, "fixture_id": MARKER, "mode": "clean",
            "offer_us": 12_000_000, "outer_ns": 201, "inner_ns": 202, "pins": pins, "pids": receipts["pids"]}


class Admission(unittest.TestCase):
    def setUp(self):
        self.man, self.proofs = staging()
        self.st = stage(self.man, self.proofs)
        self.samples, self.measure = ready(self.man, self.st)

    def valid_ready(self):
        return q.adapter_receipt(self.st, *rawpin(self.samples), self.measure)

    def checked_offer(self, good, plan=None, *, now=11_999_999, ack_time=11_500_000, clock=CLOCK):
        raw, pin = rawpin(plan if plan is not None else offer(self.man, good))
        ack = {"schema": q.GATE+":ack", "stage": self.st.pin, "ready": good.pin, "plan": pin,
               "clock": clock, "acknowledged_us": ack_time}
        return q.check_one_offer(self.st, good, raw, pin, *rawpin(ack), now)

    def test_clean_only_for_pinned_matching_ready(self):
        good = self.valid_ready()
        plan = offer(self.man, good)
        out = self.checked_offer(good, plan)
        self.assertEqual(out.ready_pin, good.pin)
        self.assertEqual(self.checked_offer(good, plan, ack_time=1_000_000).ready_pin, good.pin)
        for changes, now in (({"mode": "tail"}, 11_000_000), ({}, 12_000_000),
                             ({"offer_us": 130_000_000}, 12_000_000),
                             ({"outer_ns": 202}, 11_000_000)):
            with self.subTest(changes=changes, now=now), self.assertRaises(q.Refusal):
                self.checked_offer(good, plan | changes, now=now, ack_time=2_000_000)

    def test_ack_anchors_ready_offer_time_and_clock(self):
        good = self.valid_ready()
        for time, query, clock in ((999_999, 11_800_000, CLOCK),
                                   (12_000_000, 11_999_999, CLOCK),
                                   (11_900_000, 11_899_999, CLOCK),
                                   (11_500_000, 11_800_000, CLOCK | {"time": 401})):
            with self.subTest(time=time, clock=clock), self.assertRaises(q.Refusal):
                self.checked_offer(good, ack_time=time, now=query, clock=clock)

    def test_pin_json_false_branch_and_preview_only(self):
        raw, _ = rawpin(self.man)
        with self.assertRaisesRegex(q.Refusal, "pin-mismatch"):
            q.stage(raw, "0"*64, self.proofs, revision=REV, tree=TREE)
        for raw in (b'{"a":1,"a":1}', b'{"a":1.5}', b' {"a":1}', b'{"a":NaN}', b'{"a":"\xff"}'):
            with self.subTest(raw=raw), self.assertRaises(q.Refusal):
                q.document(raw, q.digest(raw))
        with self.assertRaises(q.Refusal):
            stage(self.man | {"tree": "0"*40}, self.proofs)

    def test_pgo_off_requires_independent_argv_and_no_selected_profile(self):
        for at in ("build", "gateway-buildinfo", "bootstrap"):
            pp = self.proofs.copy()
            if at == "build":
                r = q.document(pp[at], q.digest(pp[at]))
                r["records"]["seed"]["argv"][2] = "-pgo=auto"
                pp[at] = q.canonical(r)
            elif at == "gateway-buildinfo":
                pp[at] += b"\tbuild\t-pgo=/old.prof\n"
            else:
                r = q.document(pp[at], q.digest(pp[at]))
                r["lock"] = "/tmp/other.lock"
                pp[at] = q.canonical(r)
            with self.subTest(at=at), self.assertRaises(q.Refusal):
                stage(self.man | {"proofs": pins(pp)}, pp)

    def test_go_cwd_absolute_output_and_tool_bytes_are_tied_to_command(self):
        for key, changed in (("cwd", "/tmp/unapproved"), ("output", BUILD["checkout"]+"/seed"),
                             ("go_sha", "d"*64), ("argv", ["go","build","./ops/qa/core-upgrade"])):
            pp = self.proofs.copy()
            row = q.document(pp["build"], q.digest(pp["build"]))
            row["records"]["seed"][key] = changed
            pp["build"] = q.canonical(row)
            with self.subTest(key=key), self.assertRaises(q.Refusal):
                stage(self.man | {"proofs": pins(pp)}, pp)

    def test_wrong_direct_owner_listener_boot_namespace_and_queue(self):
        for edit in (
            lambda r: r["roles"]["gateway"].update(parent=2),
            lambda r: r["roles"]["gateway"].update(start_ticks=9),
            lambda r: r["roles"]["gateway"].update(user=301),
            lambda r: r["namespace"].update(interfaces=[[q.HOST, "eth0", True]]),
            lambda r: r["roles"]["redis"].update(bind="0.0.0.0"),
            lambda r: r["roles"]["redis"].update(socket_inode=r["roles"]["gateway"]["socket_inode"]),
            lambda r: r["roles"]["gateway"].update(uid=True),
            lambda r: r["roles"]["gateway"].update(stdout_pipe={"kind": "file", "fd": 1, "inode": 6400}),
            lambda r: r["namespace"].update(listeners=r["namespace"]["listeners"]+[["tcp6","::",56564,1]]),
            lambda r: r["namespace"].update(time=405),
            lambda r: r["namespace"].update(net=201),
            lambda r: r["redis"].update(group_exists=False),
            lambda r: r["redis"].update(queue=[0,1,0]),
            lambda r: r["gateway"].update(body_cache_override="/tmp"),
        ):
            broken = copy.deepcopy(self.samples)
            edit(broken)
            with self.assertRaises(q.Refusal):
                q.adapter_receipt(self.st, *rawpin(broken), self.measure)

    def test_ready_fixture_projection_excludes_any_key(self):
        proofs = self.measure.copy()
        row = q.document(proofs["fixture"], q.digest(proofs["fixture"]))
        proofs["fixture"] = q.canonical(row | {"key": "fabricated"})
        with self.assertRaises(q.Refusal):
            q.adapter_receipt(self.st, *rawpin(self.samples | {"proofs": pins(proofs)}), proofs)

    def test_sealed_member_fails_on_alias_or_writable_evidence(self):
        with tempfile.TemporaryDirectory() as d:
            parent = Path(d)
            raw, pin = rawpin({"synthetic_only": True})
            path = parent / "proof.json"
            path.write_bytes(raw)
            directory = os.open(parent, os.O_RDONLY | os.O_DIRECTORY)
            try:
                path.chmod(0o600)
                with self.assertRaisesRegex(q.Refusal, "not-sealed"):
                    q.sealed_member(directory, "proof.json", pin)
                path.chmod(0o400)
                self.assertEqual(q.sealed_member(directory, "proof.json", pin), raw)
                (parent / "link.json").symlink_to(path)
                with self.assertRaisesRegex(q.Refusal, "not-sealed"):
                    q.sealed_member(directory, "link.json", pin)
                with self.assertRaises(q.Refusal):
                    q.sealed_member(directory, "../proof.json", pin)
            finally:
                os.close(directory)

    def test_disk_budgets_and_private_roots(self):
        q.resource_margin(1_730_000_000, 1_550_000_000, ready=True)
        with self.assertRaisesRegex(q.Refusal, "fixture-disk-reserve"):
            q.resource_margin(1_730_000_000, 1_549_999_999, ready=True)
        q.resource_margin(1_730_000_000, 1_530_000_000, ready=False)
        with self.assertRaises(q.Refusal):
            q.resource_margin(1_730_000_000, 1_529_999_999, ready=False)
        with self.assertRaises(q.Refusal):
            q.check_empty_paths(Path("/tmp"), RUN, Path("/unreadable"))

    def close_bundle(self, good, o):
        plan = q.document(o.raw, o.pin)
        offered, origin = plan["offer_us"], plan["offer_us"] + 1_000
        gen = [origin + (i+1)*q.P + 100 for i in range(8)]
        gen.append(gen[-1] + 50)
        nonce = "0123456789ab"
        parts = [nonce, "广", "州", "1", "2", "3", "4"]
        identity = {"id": ID, "model": q.MODEL, "object": "chat.completion.chunk", "created": 1}
        text = [identity | {"choices": [{"index": 0, "delta": {"content": s}, "finish_reason": None}]}
                for s in parts]
        usage = {"prompt_tokens": 128, "completion_tokens": 16, "total_tokens": 144}
        src_frames = text + [identity | {"choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
                                         "usage": usage}]
        payloads = [q.canonical(x).decode() for x in src_frames] + ["[DONE]"]
        source_events = [[at, "", p] for at,p in zip(gen,payloads)]
        source_writes = [[at+5, i] for i,at in enumerate(gen,1)]
        downstream = []
        # Reframe the first nonce; matching is not cross-leg byte equality.
        for i, part in enumerate((nonce[:6], nonce[6:])):
            row = copy.deepcopy(text[0])
            row["choices"][0]["delta"]["content"] = part
            downstream.append([gen[0]+80+i*20, "", q.canonical(row).decode()])
        downstream += [[t+80, "", p] for t,p in zip(gen[1:8],payloads[1:8])]
        downstream.append([gen[8]+100, "", "[DONE]"])
        wire = b": PING\n\n" + b"".join(b"data: " + v[2].encode() + b"\n\n" for v in downstream)
        request = {"model": q.MODEL, "messages": [{"role": "user", "content": MARKER}],
                   "max_tokens": 16, "stream": True, "stream_options": {"include_usage": True}}
        eof = downstream[-1][0]+400
        source = {"marker": MARKER, "requests": 1, "status": 200, "id": ID, "nonce": nonce,
                  "events": source_events, "writes": source_writes, "body_sha": q.digest(q.canonical(request)+b"\n"),
                  "arrival_us": offered+500, "origin_us": origin, "write_eof_start_us": gen[8]+10,
                  "write_eof_us": gen[8]+15}
        client = {"marker": MARKER, "status": 200, "complete": True, "remaining": 0,
                  "body_sha": q.digest(q.canonical(request)), "response_sha": q.digest(wire),
                  "request_id": LOCAL, "events": downstream, "start_us": offered+100,
                  "headers_us": gen[0]+10, "eof_us": eof}
        result = {"gateway_id": LOCAL, "client_id": ID, "source_id": ID, "mode": "clean",
                  "expected_control": True, "clean_cadence": True, "source_end": "done", "client_end": "done",
                  "native_identity": "exact", "id_preserved": True, "late_ticks": [], "capacity_claim": False,
                  "local_settlement": "not-checked", "source_arrival_us": 500, "source_ready_us": 1_000,
                  "source_write_eof_start_us": 1_025_160, "source_write_eof_us": 1_025_165,
                  "first_us": 129_180, "milestones_us": [129_200, 257_180, 385_180, 513_180,
                                                       641_180, 769_180, 897_180],
                  "last_us": 1_025_250, "eof_us": 1_025_650}
        capture_at = eof+1_000
        observed = {"schema": q.GATE+":capture-observed", "ack": o.ack_pin, "plan": o.pin,
                    "clock": CLOCK, "observed_us": capture_at}
        actions = [{"role": name, "pid": self.samples["roles"][name]["pid"],
                    "start_ticks": self.samples["roles"][name]["start_ticks"], "exit": 0,
                    "signal_us": capture_at+(i*100)+10, "exit_observed_us": capture_at+(i*100)+95}
                   for i,name in enumerate(("gateway","redis","postgres"))]
        stopped = {"at_us": capture_at+305, "actions": actions, "listeners": [], "forced": False,
                   "ns": 202, "clock": CLOCK}
        gateway = self.samples["roles"]["gateway"]
        stdout = (b"synthetic local gateway starting\n" + self.gin_row("GET", "/api/readyz")
                  + self.gin_row("POST", q.PROTOCOL) + b"server drained\n")
        extent = {"schema": q.GATE+":stdout", "plan": o.pin, "ready": good.pin, "clock": CLOCK,
                  "gateway": {k: gateway[k] for k in ("pid","start_ticks","exe","stdout_pipe")},
                  "opened_us": 500_000, "eof_us": capture_at+80, "sealed_us": capture_at+330,
                  "gaps": 0, "sole_writer": True, "merged_stderr": False, "from_spawn_to_eof": True}
        return {"parts": {"started": {"at": 11_800_000, "plan": o.pin}, "source": source, "client": client},
                "result": result, "observed": observed, "stop": stopped, "stdout": stdout, "extent": extent,
                "close_at": capture_at+345}

    @staticmethod
    def gin_row(method, path, request_id=LOCAL, status=200):
        return (f"[GIN] 2026/12/17 - 08:30:00 | relay | {request_id} | {status:3d} | "
                f" 1ms |       127.0.0.1 | {method:>7} {path}\n").encode()

    def close(self, good, o, sample):
        # Re-seal the entire evidence graph after each semantic edit.
        parts = {k:q.canonical(v) for k,v in sample["parts"].items()}
        capture, cap = rawpin({"plan": o.pin, **pins(parts), "issues": []})
        observed, seen_pin = rawpin(sample["observed"] | {"capture_close": cap})
        result, res_pin = rawpin({"plan": o.pin, "capture_close": cap, "result": sample["result"]})
        log = sample["stdout"]
        extent, ext_pin = rawpin({"sha": q.digest(log), "range": [0,len(log)]} | sample["extent"])
        stop, stop_pin = rawpin(sample["stop"])
        final = rawpin({"schema": q.GATE+":close", "stage": self.st.pin, "ready": good.pin,
                        "ack": o.ack_pin, "plan": o.pin, "capture_close": cap, "capture_observed": seen_pin,
                        "adapter_result": res_pin, "stdout_extent": ext_pin, "lifecycle": stop_pin,
                        "at_us": sample["close_at"]})
        q.verify_close(*final, o, good, capture_close_bytes=capture, capture_pin=cap, capture_parts=parts,
                       result_raw=result, result_pin=res_pin, capture_observed_raw=observed,
                       capture_observed_pin=seen_pin, stdout_raw=log, stdout_extent_raw=extent,
                       stdout_extent_pin=ext_pin, stop_raw=stop, stop_pin=stop_pin)

    def test_full_clean_reframed_trace_and_actual_stdout_extent(self):
        good = self.valid_ready()
        o = self.checked_offer(good)
        self.close(good, o, self.close_bundle(good, o))

    def test_close_members_must_follow_ready_ack_eof_and_capture_observation(self):
        good = self.valid_ready()
        o = self.checked_offer(good)
        base = self.close_bundle(good, o)
        for update, reason in (
            (lambda r:r["parts"]["started"].update(at=11_499_999), "started-before-approval"),
            (lambda r:r["observed"].update(observed_us=base["parts"]["client"]["eof_us"]-1),
             "capture-observed-before-eof"),
            (lambda r:r["stop"]["actions"][0].update(signal_us=base["observed"]["observed_us"]-1),
             "stop-before-verified-close"),
            (lambda r:r["stop"]["actions"][1].update(pid=999), "invalid-evidence"),
            (lambda r:r.update(close_at=base["extent"]["sealed_us"]-1), "unbounded-close"),
        ):
            altered = copy.deepcopy(base)
            update(altered)
            with self.subTest(reason=reason), self.assertRaisesRegex(q.Refusal, reason):
                self.close(good, o, altered)

    def test_resealed_stream_and_adapter_result_contradictions(self):
        good = self.valid_ready()
        o = self.checked_offer(good)
        base = self.close_bundle(good, o)

        def change_nonce_fragment(r):
            e = r["parts"]["client"]["events"][0]
            e[2] = e[2].replace("012345", "123456")

        for update, reason in (
            (lambda r:r["parts"]["source"].update(events=[]), "event-count"),
            (lambda r:r["parts"]["client"]["events"].pop(), "incomplete-stream"),
            (change_nonce_fragment, "client-marker"),
            (lambda r:r["parts"]["source"]["writes"][0].__setitem__(0,
                base["parts"]["source"]["events"][1][0]-1), "source-write-clock"),
            (lambda r:r["result"].update(eof_us=1_025_651), "invalid-evidence"),
            (lambda r:r.update(result={"mode": "clean", "expected_control": True,
                                       "clean_cadence": True, "native_identity": "exact"}), "invalid-evidence"),
        ):
            altered = copy.deepcopy(base)
            update(altered)
            with self.subTest(reason=reason), self.assertRaisesRegex(q.Refusal, reason):
                self.close(good, o, altered)

    def test_stdout_checks_all_candidate_posts_and_pinned_writer(self):
        good = self.valid_ready()
        o = self.checked_offer(good)
        base = self.close_bundle(good, o)
        for update, reason in (
            (lambda r:r.update(stdout=r["stdout"]+self.gin_row("POST", q.PROTOCOL+"?bad=1", "7"*39, 401)),
             "invalid-evidence"),
            (lambda r:r["extent"]["gateway"].update(pid=999), "invalid-evidence"),
            (lambda r:r["extent"]["gateway"].update(start_ticks=989898), "invalid-evidence"),
            (lambda r:r["extent"].update(gaps=1), "invalid-evidence"),
            (lambda r:r["extent"].update(range=[1,len(r["stdout"])]), "invalid-evidence"),
            (lambda r:r["extent"].update(eof_us=base["stop"]["actions"][0]["signal_us"]-1),
             "stdout-chronology"),
        ):
            altered = copy.deepcopy(base)
            update(altered)
            with self.subTest(reason=reason), self.assertRaisesRegex(q.Refusal, reason):
                self.close(good, o, altered)
