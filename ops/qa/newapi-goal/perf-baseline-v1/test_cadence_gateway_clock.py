"""Fabricated, re-sealed clock proofs only. No clock reads, IPC or process changes."""

import copy
import unittest

import cadence_gateway_supervisor_preflight as q
import test_cadence_gateway_supervisor_preflight as prior

RUN, BOOT = prior.RUN, prior.BOOT
KERNEL, INODE = "6.10.1-qa", 410
CHALLENGE, REPLY = "1" * 32, "2" * 32
API = {"name": "CLOCK_MONOTONIC", "id": 1, "via": "clock_gettime_ns", "divisor": 1000}
V2, rawpin = q.CLOCK_GATE, prior.rawpin


def reads(subject, inode):
    return [{"path": f"/proc/{subject}/ns/{tail}", **({"inode": inode} if inode is not None else {"errno": 2})}
            for tail in ("time", "time_for_children")]


def stage_fixture(enabled, edit=None):
    row, proofs = prior.staging()
    row["schema"] = V2 + ":stage"
    inode = INODE if enabled else None
    cfg = b"CONFIG_NET_NS=y\n" + (b"CONFIG_TIME_NS=y\n" if enabled else b"# CONFIG_TIME_NS is not set\n")
    configs = {"outer": cfg, "inner": cfg}
    samples = {}
    for side, identity in (("outer", row["outer"]), ("inner", row["inner"])):
        samples[side] = {"schema": "clock-probe-v1", "side": side, "run": RUN, "boot": BOOT,
                         "kernel": KERNEL, "net": identity["net"], "user": identity["user"],
                         "clock": API.copy(), "at_us": 700_000, "config_source": "/proc/config.gz",
                         "boot_source": "/proc/sys/kernel/random/boot_id", "ns_reads": reads("self", inode)}
    messages = {"outer": {"send_us": 850_000, "receive_us": 875_000},
                "inner": {"receive_us": 855_000, "send_us": 870_000}}
    for side, transcript in messages.items():
        transcript.update(side=side, schema="clock-ipc-v1", run=RUN, clock=API.copy(), challenge=CHALLENGE,
                          echo=CHALLENGE, reply_nonce=REPLY, transport="owned-anonymous-pipes", exchanges=1)
    if edit:
        edit(configs, samples, messages)
    for side, sample in samples.items():
        sample["config_sha"] = q.digest(configs[side])
    clock_proofs = {"config-" + side: raw for side, raw in configs.items()}
    clock_proofs.update({"clock-" + side: q.canonical(sample) for side, sample in samples.items()})
    for side, transcript in messages.items():
        peer = "inner" if side == "outer" else "outer"
        transcript["local_probe"] = q.digest(clock_proofs["clock-" + side])
        transcript["peer_probe"] = q.digest(clock_proofs["clock-" + peer])
        clock_proofs["ipc-" + side] = q.canonical(transcript)
    authority = {"pins": prior.pins(clock_proofs), "challenge": CHALLENGE}
    domain = {"schema": "native-chat-clock-domain-v1",
              "kind": "time-ns-inode" if enabled else "kernel-global-monotonic",
              "boot": BOOT, "kernel": KERNEL, "config_sha": q.digest(configs["outer"]), "clock": API.copy(),
              "established_us": messages["outer"]["receive_us"],
              "evidence_sha": q.digest(q.canonical(authority["pins"]))}
    if enabled:
        domain["inode"] = INODE
    for side in ("outer", "inner"):
        del row[side]["time"]
        row[side]["clock"] = copy.deepcopy(domain)
    boot = q.document(proofs["bootstrap"], q.digest(proofs["bootstrap"]))
    boot["outer"] = copy.deepcopy(row["outer"])
    del boot["inner"]["time"]
    boot["inner"]["clock"] = copy.deepcopy(domain)
    proofs["bootstrap"] = q.canonical(boot)
    proofs.update(clock_proofs)
    row["proofs"] = prior.pins(proofs)
    return row, proofs, authority


def staged(row, proofs, authority):
    return q.stage(*rawpin(row), proofs, revision=prior.REV, tree=prior.TREE, clock_authority=authority)


def ready_fixture(row, stage, edit=None):
    sample, proofs = prior.ready(row, stage)
    sample["schema"] = V2 + ":ready"
    domain = row["outer"]["clock"]
    for role in sample["roles"].values():
        del role["time"]
        role["clock"] = copy.deepcopy(domain)
    subjects = {"supervisor": sample["namespace"], **sample["roles"]}
    live = {"schema": "clock-live-v1", "stage": stage.pin, "clock": copy.deepcopy(domain),
            "at_us": sample["measured_at_us"], "reads": {
                name: {"pid": s["pid"], "birth": s["start_ticks"], "boot": BOOT,
                       "ns_reads": reads(s["pid"], domain.get("inode"))} for name,s in subjects.items()}}
    if edit:
        edit(sample, live)
    proofs["listeners"] = q.canonical({"namespace": sample["namespace"], "roles": sample["roles"]})
    proofs["clock-live"] = q.canonical(live)
    sample["proofs"] = prior.pins(proofs)
    return sample, proofs


def ready(stage, sample, proofs):
    return q.adapter_receipt(stage, *rawpin(sample), proofs, independent_clock_pin=sample["proofs"]["clock-live"])


def offer(row, stage, receipt, edit=None):
    raw, plan_pin = rawpin(prior.offer(row, receipt))
    ack = {"schema": V2 + ":ack", "plan": plan_pin, "stage": stage.pin, "ready": receipt.pin,
           "clock": copy.deepcopy(row["outer"]["clock"]), "clock_live": receipt.clock_pin,
           "acknowledged_us": 11_500_000}
    if edit:
        edit(ack)
    return q.check_one_offer(stage, receipt, raw, plan_pin, *rawpin(ack), 11_999_999)


def close(row, stage, sample, receipt, offered, edit=None):
    prior_fixture = prior.Admission("test_full_clean_reframed_trace_and_actual_stdout_extent")
    prior_fixture.samples = sample
    data = prior_fixture.close_bundle(receipt, offered)
    domain = {"clock": copy.deepcopy(row["outer"]["clock"]), "clock_live": receipt.clock_pin}
    for key, kind in (("observed", "capture-observed"), ("stop", "stop"), ("extent", "stdout")):
        data[key].update(schema=V2 + ":" + kind, clock=copy.deepcopy(domain["clock"]))
    data["result_domain"] = {"schema": V2 + ":adapter-result", **copy.deepcopy(domain)}
    if edit:
        edit(data, domain)
    parts = {k: q.canonical(v) for k,v in data["parts"].items()}
    cap, cap_pin = rawpin({"plan": offered.pin, **prior.pins(parts), "issues": []})
    witness, witness_pin = rawpin(data["observed"] | {"capture_close": cap_pin})
    result, result_pin = rawpin({"plan": offered.pin, "capture_close": cap_pin, "result": data["result"],
                                 **data["result_domain"]})
    stdout = data["stdout"]
    extent, extent_pin = rawpin(data["extent"] | {"sha": q.digest(stdout), "range": [0,len(stdout)]})
    stop, stop_pin = rawpin(data["stop"])
    final = rawpin({"schema": V2 + ":close", "stage": stage.pin, "ready": receipt.pin, "ack": offered.ack_pin,
                    "plan": offered.pin, "capture_close": cap_pin, "capture_observed": witness_pin,
                    "adapter_result": result_pin, "stdout_extent": extent_pin, "lifecycle": stop_pin,
                    "at_us": data["close_at"], **domain})
    q.verify_close(*final, offered, receipt, capture_close_bytes=cap, capture_pin=cap_pin, capture_parts=parts,
                   result_raw=result, result_pin=result_pin, capture_observed_raw=witness,
                   capture_observed_pin=witness_pin, stdout_raw=stdout, stdout_extent_raw=extent,
                   stdout_extent_pin=extent_pin, stop_raw=stop, stop_pin=stop_pin)


class ClockEvidence(unittest.TestCase):
    def prepared(self, enabled):
        row, proofs, authority = stage_fixture(enabled)
        stage = staged(row, proofs, authority)
        sample, measured = ready_fixture(row, stage)
        return row, stage, sample, ready(stage, sample, measured)

    def test_both_observed_clock_kinds_survive_complete_v2_joins(self):
        for support in (True, False):
            with self.subTest(support=support):
                row, stage, sample, receipt = self.prepared(support)
                clock = row["outer"]["clock"]
                self.assertEqual(clock["kind"], "time-ns-inode" if support else "kernel-global-monotonic")
                self.assertEqual(clock.get("inode"), INODE if support else None)
                close(row, stage, sample, receipt, offer(row, stage, receipt))

    def test_unknown_and_contradictory_kconfig_cannot_choose_clock_kind(self):
        cases = (b"CONFIG_NET_NS=y\n", b"CONFIG_TIME_NS=m\n", b"# CONFIG_TIME_NS is not set\nCONFIG_TIME_NS=y\n",
                 b"CONFIG_TIME_NS=y\nCONFIG_TIME_NS=y\n", b"CONFIG_TIME_NS=y\r\n",
                 b"CONFIG_TIME_NS=y\n" + b"#" * 524_288)
        for bad in cases:
            with self.subTest(bad=bad[:40]), self.assertRaises(q.Refusal):
                staged(*stage_fixture(False, lambda c, _s, _t:c.update(outer=bad, inner=bad)))

    def test_same_config_and_real_namespace_probe_are_mandatory(self):
        cases = (
            (True, lambda _c,s,_t:s["inner"].update(ns_reads=reads("self",None))),
            (True, lambda _c,s,_t:s["inner"]["ns_reads"][0].update(inode=INODE+1)),
            (True, lambda _c,s,_t:s["outer"]["ns_reads"][1].update(inode=0)),
            (False, lambda _c,s,_t:s["outer"]["ns_reads"][0].update(errno=13)),
            (False, lambda _c,s,_t:s["inner"].update(ns_reads=reads("self",INODE))),
            (False, lambda c,_s,_t:c.update(inner=c["inner"]+b"CONFIG_EXAMPLE=y\n")),
            (False, lambda _c,s,_t:s["inner"].update(boot="01234567-89ab-cdef-0123-555555555555")),
            (False, lambda _c,s,_t:s["inner"].update(kernel="6.10.3-qa")),
            (False, lambda _c,s,_t:s["inner"].update(clock=API|{"name":"CLOCK_REALTIME","id":0})),
        )
        for i, (support, edit) in enumerate(cases):
            with self.subTest(case=i), self.assertRaises(q.Refusal):
                staged(*stage_fixture(support, edit))

    def test_resealed_label_cannot_override_the_running_config(self):
        row, proofs, authority = stage_fixture(True)
        boot = q.document(proofs["bootstrap"], q.digest(proofs["bootstrap"]))
        for k in ("outer", "inner"):
            row[k]["clock"].update(kind="kernel-global-monotonic")
            del row[k]["clock"]["inode"]
            boot[k]["clock"] = copy.deepcopy(row[k]["clock"])
        changed = proofs | {"bootstrap": q.canonical(boot)}
        row["proofs"] = prior.pins(changed)
        with self.assertRaises(q.Refusal):
            staged(row, changed, authority)

    def test_external_challenge_and_each_ipc_timestamp_are_checked(self):
        for i, edit in enumerate((
            lambda _c,_s,t:t["inner"].update(echo="0"*32),
            lambda _c,_s,t:t["inner"].update(reply_nonce="3"*32),
            lambda _c,_s,t:t["outer"].update(receive_us=869_999),
            lambda _c,_s,t:t["inner"].update(receive_us=849_999),
            lambda _c,_s,t:t["outer"].update(receive_us=1_100_001),
            lambda _c,_s,t:t["inner"].update(exchanges=2),
        )):
            with self.subTest(case=i), self.assertRaises(q.Refusal):
                staged(*stage_fixture(False, edit))
        staged(*stage_fixture(False, lambda _c,_s,t:t["outer"].update(receive_us=1_100_000)))
        row, proofs, authority = stage_fixture(False)
        for value in (None, authority|{"challenge":"8"*32},
                      authority|{"pins":authority["pins"]|{"ipc-inner":"9"*64}}):
            with self.assertRaises(q.Refusal):
                staged(row, proofs, value)

    def test_legacy_cannot_fall_back_to_synthetic_time(self):
        row, proofs = prior.staging()
        prior.stage(row, proofs)
        for value in (0, None, "kernel-global-monotonic"):
            invalid = copy.deepcopy(row)
            invalid["outer"]["time"] = invalid["inner"]["time"] = value
            boot = q.document(proofs["bootstrap"], q.digest(proofs["bootstrap"]))
            boot["inner"]["time"] = boot["outer"]["time"] = value
            changed = proofs | {"bootstrap": q.canonical(boot)}
            invalid["proofs"] = prior.pins(changed)
            with self.subTest(value=value), self.assertRaises(q.Refusal):
                prior.stage(invalid, changed)

    def test_ready_roles_clock_authority_and_scoped_pid_must_match(self):
        row, proofs, authority = stage_fixture(False)
        stage = staged(row, proofs, authority)
        for i, edit in enumerate((
            lambda s,_l:s["roles"]["redis"]["clock"].update(kind="time-ns-inode",inode=INODE),
            lambda _s,l:l["reads"]["redis"].update(birth=99),
            lambda _s,l:l["reads"]["postgres"].update(ns_reads=reads(111,INODE)),
            lambda _s,l:l["reads"]["gateway"].update(ns_reads=reads(111,None)),
            lambda s,l:(s.update(measured_at_us=874_999), l.update(at_us=874_999)),
        )):
            sample, measured = ready_fixture(row, stage, edit)
            with self.subTest(case=i), self.assertRaises(q.Refusal):
                ready(stage, sample, measured)
        sample, measured = ready_fixture(row, stage)
        with self.assertRaisesRegex(q.Refusal, "clock-live-authority"):
            q.adapter_receipt(stage, *rawpin(sample), measured)

    def test_resealed_ack_capture_result_stdout_stop_and_final_cannot_cross_domains(self):
        row, stage, sample, receipt = self.prepared(False)
        with self.assertRaises(q.Refusal):
            offer(row, stage, receipt, lambda ack:ack["clock"].update(evidence_sha="8"*64))
        offered = offer(row, stage, receipt)
        for key in ("observed", "result_domain", "stop", "extent", "final"):
            edit = (lambda _d,f:f["clock"].update(evidence_sha="8"*64)) if key == "final" else (
                lambda d,_f:d[key]["clock"].update(evidence_sha="8"*64))
            with self.subTest(key=key), self.assertRaises(q.Refusal):
                close(row, stage, sample, receipt, offered, edit)
