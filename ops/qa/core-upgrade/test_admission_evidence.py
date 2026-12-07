import copy
import json
import pathlib
import tempfile
import unittest

from admission_evidence import admission_findings
from test_reconcile import write_export


def admission_fixture(binary_digest):
    config = {"version": "ordinary-wallet-v1", "candidate_sha256": binary_digest,
              "allowed_upstream_origins": ["http://127.0.0.1:56564"],
              "system_identifier": "123456789123456789", "database_oid": 10001,
              "login_oid": 10002, "owner_oid": 10003, "generation": 1, "retired_login_oids": [10004]}
    unsafe = dict.fromkeys(("rolsuper", "rolcreatedb", "rolcreaterole", "rolbypassrls", "rolreplication"), False)
    snapshot = {"system_identifier": config["system_identifier"], "database_oid": config["database_oid"],
                "policies": [
                    {"user_id": 5301, "enabled": True, "max_pending": 768, "max_reserved_quota": 100000000, "revision": 1},
                    {"user_id": 5302, "enabled": True, "max_pending": 64, "max_reserved_quota": 10000000, "revision": 1}],
                "epoch": {"singleton": True, "phase": "qualified", "generation": 1, "login_oid": 10002,
                          "owner_oid": 10003, "candidate_sha256": binary_digest, "retired_login_ids": "[10004]"},
                "runtime": {**unsafe, "oid": 10002, "rolcanlogin": True, "rolinherit": False},
                "retired": [{**unsafe, "oid": 10004, "rolcanlogin": False}]}
    return {"admission-runtime.json": config, "admission-before.json": snapshot,
            "admission-after.json": copy.deepcopy(snapshot)}


def admission_trace():
    return {"version": "ordinary-wallet-v1", "policy_revision": 1, "writer_generation": 1,
            "upstream_origin": "http://127.0.0.1:56564", "response_received": True}


class AdmissionEvidenceTest(unittest.TestCase):
    def fixture(self):
        data = admission_fixture("c" * 64)
        data["usage.jsonl"] = [{"user_id": 5301, "type": 2, "other": json.dumps({"admin_info": {
            "output_reservation": {"mode": "enforce", "status": "reserved"}, "account_admission": admission_trace()}})}]
        return data

    def check(self, data):
        with tempfile.TemporaryDirectory() as temporary:
            root = pathlib.Path(temporary)
            write_export(root, data)
            return admission_findings(root, {"binaries": {"QA_BINARY": {"sha256": "c" * 64}}})

    def test_trace_is_bound_to_actual_executable_policy_and_epoch(self):
        self.assertEqual(self.check(self.fixture()), [])
        for key, value in (("policy_revision", 2), ("writer_generation", 2), ("response_received", False),
                           ("response_received", 1), ("upstream_origin", "http://127.0.0.1:1"),
                           ("version", "other"), ("policy_revision", True)):
            data = self.fixture()
            metadata = json.loads(data["usage.jsonl"][0]["other"])
            metadata["admin_info"]["account_admission"][key] = value
            data["usage.jsonl"][0]["other"] = json.dumps(metadata)
            with self.subTest(key=key, value=value):
                self.assertTrue(self.check(data))

    def test_enforced_reservation_alone_does_not_prove_account_admission(self):
        data = self.fixture()
        metadata = json.loads(data["usage.jsonl"][0]["other"])
        del metadata["admin_info"]["account_admission"]
        data["usage.jsonl"][0]["other"] = json.dumps(metadata)
        self.assertTrue(self.check(data))
        data["usage.jsonl"] = []
        self.assertTrue(self.check(data))

    def test_manifest_and_epoch_agreeing_on_another_binary_fails(self):
        data = self.fixture()
        data["admission-runtime.json"]["candidate_sha256"] = "b" * 64
        for name in ("admission-before.json", "admission-after.json"):
            data[name]["epoch"]["candidate_sha256"] = "b" * 64
        self.assertTrue(self.check(data))

    def test_policy_change_disabled_cap_or_live_old_login_fails(self):
        mutations = (lambda d: d["admission-after.json"]["policies"][0].update(revision=2),
                     lambda d: d["admission-before.json"]["policies"][0].update(enabled=False),
                     lambda d: d["admission-before.json"]["policies"][0].update(max_pending=4096),
                     lambda d: d["admission-before.json"]["retired"][0].update(rolcanlogin=True),
                     lambda d: d["admission-before.json"]["runtime"].update(rolsuper=True),
                     lambda d: d["admission-before.json"]["epoch"].update(login_oid=10004))
        for mutation in mutations:
            data = self.fixture()
            mutation(data)
            self.assertTrue(self.check(data))
