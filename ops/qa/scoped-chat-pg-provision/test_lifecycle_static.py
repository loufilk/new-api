"""Future contract-only tests. Not PG, isolation or acceptance evidence.

Synthetic repeated-digit hashes and dummy file contents are not approvable
runtime artifacts. No test in this file starts a process or opens a socket.
"""

import copy
import hashlib
import importlib.util
import json
from pathlib import Path
import sys
import tempfile
import unittest


HERE = Path(__file__).resolve().parent
SPEC = importlib.util.spec_from_file_location("scoped_lifecycle_contract_tested", HERE / "lifecycle_contract.py")
M = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = M
SPEC.loader.exec_module(M)


def fixture():
    runtime = sorted((*M.TOOLS, M.TEST, "runtime/pg18.6/lib/libpq.so.5", "runtime/pg18.6/share/postgres.bki"))
    files = {path: {"sha256": "a" * 64, "mode": "0555" if path in M.TOOLS or path == M.TEST else "0444"} for path in runtime}
    files[M.SOURCE] = {"sha256": "b" * 64, "mode": "0444"}
    files[M.DEPENDENCIES] = {"sha256": "c" * 64, "mode": "0444"}
    outer = {"image": "fixture/pg@sha256:" + "d" * 64, "source_sha": "e" * 40, "source_tree": "f" * 40, "files": files}
    cfg = {"format": M.FORMAT, "image": outer["image"], "source_sha": outer["source_sha"],
           "source_tree": outer["source_tree"], "postgres_version_num": 180006, "runtime_files": runtime,
           "dependency_review_sha256": "c" * 64,
           "test_build": {"package": "./e2e/billingrecovery", "tag": "scoped_chat_original_pg_qa", "go_version": "go1.27.4",
                          "source_sha": outer["source_sha"], "source_tree": outer["source_tree"],
                          "path": M.TEST, "sha256": files[M.TEST]["sha256"], "args": list(M.TEST_ARGS)}}
    return outer, cfg


def pin(outer, cfg):
    raw = json.dumps(cfg, sort_keys=True).encode()
    outer["files"][M.INVENTORY] = {"sha256": hashlib.sha256(raw).hexdigest(), "mode": "0444"}
    return raw


class InventoryContract(unittest.TestCase):
    def test_exact_inventory_only_describes_bytes(self):
        outer, cfg = fixture()
        self.assertEqual(M.validate_inventory(pin(outer, cfg), outer), cfg)
        self.assertFalse(M.RUNTIME_ADAPTER_IMPLEMENTED)
        with self.assertRaisesRegex(M.Refused, "^adapter-unavailable$"):
            M.require_runtime_adapter()

    def test_identity_version_selector_and_build_rejected(self):
        mutations = (
            lambda c: c.update(image="fixture/pg:18.6"),
            lambda c: c.update(source_sha="1" * 40),
            lambda c: c.update(source_tree="1" * 40),
            lambda c: c.update(postgres_version_num=190000),
            lambda c: c["test_build"].update(package="./model"),
            lambda c: c["test_build"].update(tag=""),
            lambda c: c["test_build"].update(go_version="go1.27.3"),
            lambda c: c["test_build"].update(args=["-test.run=.*"]),
            lambda c: c["test_build"].update(path="runtime/anything"),
            lambda c: c["test_build"].update(sha256="0" * 64),
        )
        for change in mutations:
            outer, cfg = fixture()
            change(cfg)
            with self.subTest(change=change), self.assertRaises(M.Refused):
                M.validate_inventory(pin(outer, cfg), outer)

    def test_missing_extra_writable_unreviewed_closure_rejected(self):
        outer, cfg = fixture()
        raw = pin(outer, cfg)
        for changed in (
            {**outer["files"], M.TOOLS[0]: {"sha256": "a" * 64, "mode": "0755"}},
            {k: v for k, v in outer["files"].items() if k != M.TOOLS[0]},
            {**outer["files"], "runtime/unrelated": {"sha256": "1" * 64, "mode": "0555"}},
            {k: v for k, v in outer["files"].items() if k != M.DEPENDENCIES},
        ):
            with self.subTest(changed=changed), self.assertRaises(M.Refused):
                M.validate_inventory(raw, {**outer, "files": changed})

    def test_duplicate_unknown_or_unpinned_json_refused(self):
        outer, cfg = fixture()
        raw = pin(outer, cfg)
        with self.assertRaises(M.Refused):
            M.validate_inventory(raw + b" ", outer)
        for raw in (b'{"format":1,"format":2}', json.dumps({**cfg, "command": "anything"}).encode()):
            outer["files"][M.INVENTORY]["sha256"] = hashlib.sha256(raw).hexdigest()
            with self.assertRaises(M.Refused):
                M.validate_inventory(raw, outer)

    def test_regular_file_hash_mode_and_link_checks(self):
        outer, cfg = fixture()
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            for rel in cfg["runtime_files"]:
                path = root / rel
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes(b"not-an-executable-test-fixture")
                path.chmod(int(outer["files"][rel]["mode"], 8))
                outer["files"][rel]["sha256"] = hashlib.sha256(path.read_bytes()).hexdigest()
            cfg["test_build"]["sha256"] = outer["files"][M.TEST]["sha256"]
            raw = pin(outer, cfg)
            M.verify_runtime_files(root, outer, raw)
            path = root / M.TEST
            path.chmod(0o755)
            with self.assertRaisesRegex(M.Refused, "runtime-mode-changed"):
                M.verify_runtime_files(root, outer, raw)
            path.chmod(0o555)
            path.unlink()
            path.symlink_to(root / M.TOOLS[0])
            with self.assertRaisesRegex(M.Refused, "runtime-not-regular"):
                M.verify_runtime_files(root, outer, raw)


class LifetimeContract(unittest.TestCase):
    def test_one_test_and_no_acceptance_claim(self):
        sequence = M.CapsuleSequence()
        for target in tuple(M.Stage)[1:]:
            sequence.advance(target)
        self.assertEqual(sequence.test_starts, 1)
        self.assertEqual(sequence.contract_receipt()["acceptance"], "not-run")
        self.assertFalse(sequence.contract_receipt()["runtime_verified"])
        with self.assertRaises(M.Refused):
            sequence.advance(M.Stage.TEST)

    def test_failure_only_drains_and_preserves_first_reason(self):
        for stage in tuple(M.Stage)[:-2]:
            sequence = M.CapsuleSequence(stage=stage)
            sequence.fail("test-timeout")
            sequence.fail("reap")
            self.assertEqual(sequence.failure, "test-timeout")
            with self.assertRaises(M.Refused):
                sequence.advance(M.Stage.TEST)
            sequence.advance(M.Stage.REAPED)
            sequence.advance(M.Stage.CLOSED)

    def test_cannot_skip_seal_or_installer_disconnect(self):
        for start in (M.Stage.CLUSTER, M.Stage.SCHEMA, M.Stage.SEALED):
            with self.assertRaises(M.Refused):
                M.CapsuleSequence(stage=start).advance(M.Stage.TEST)

    def test_sealed_identity_only_fixed_target_and_no_secret_receipt(self):
        identity = M.SealedIdentity("1234", 1, 2, 3, 1, "1" * 64, "2" * 64, 15432)
        env = identity.restricted_test_environment()
        self.assertTrue(env["TEST_SCOPED_CHAT_RUNTIME_DSN"].endswith("@127.0.0.1:15432/newapi_scoped_original_qa?sslmode=disable"))
        self.assertFalse(any(key.startswith(("PG", "LD_", "PYTHON")) for key in env))
        self.assertNotIn(identity.password, repr(identity))
        self.assertNotIn(identity.fence_nonce, repr(identity))
        receipt = json.dumps(M.CapsuleSequence().contract_receipt())
        self.assertNotIn(identity.password, receipt)
        self.assertNotIn(identity.fence_nonce, receipt)
        values = dict(system_id="1234", database_oid=1, login_oid=2, control_owner_oid=3,
                      generation=1, fence_nonce="1" * 64, password="2" * 64, port=15432)
        for key, bad in (("password", "arbitrary target/password"), ("fence_nonce", "0" * 64),
                         ("generation", 2), ("port", 543), ("port", True), ("control_owner_oid", 2)):
            changed = copy.deepcopy(values)
            changed[key] = bad
            with self.subTest(field=key), self.assertRaises(M.Refused):
                M.SealedIdentity(**changed).restricted_test_environment()


if __name__ == "__main__":
    unittest.main()
