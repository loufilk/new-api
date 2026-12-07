"""Authored source regressions, not run during preparatory delivery.

All tests are pure input/ACL/source shape checks. No SQL, PostgreSQL, subprocess,
socket, renderer, application initialization or runtime privilege assertion.
"""
import ast
from contextlib import redirect_stderr
import importlib.util
import io
import json
from pathlib import Path
import unittest

PATH = Path(__file__).with_name("provision.py")
SPEC = importlib.util.spec_from_file_location("scoped_provision_source", PATH)
p = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(p)


def encoded(value):
    return json.dumps(value, sort_keys=True).encode()


class SourceValidation(unittest.TestCase):
    def test_json_duplicate_keys_refused(self):
        with self.assertRaises(p.Refused):
            p.strict_json(b'{"source_sha":"a","source_sha":"b"}')

    def test_json_nested_duplicate_keys_refused(self):
        with self.assertRaises(p.Refused):
            p.strict_json(b'{"files":{"x":1,"x":2}}')

    def test_json_nonfinite_refused(self):
        for raw in (b"NaN", b"Infinity", b"-Infinity"):
            with self.subTest(raw=raw), self.assertRaises(p.Refused):
                p.strict_json(raw)

    def test_json_invalid_encoding_and_extent_refused(self):
        for raw in (b"", b"\xff", b"[]" * 100):
            with self.subTest(raw=raw), self.assertRaises(p.Refused):
                p.strict_json(raw, 64)

    def test_contract_no_user_target(self):
        # A complete positive shape here is only a static parser fixture, not an
        # approved image or runnable provisioning contract.
        contract = self.contract()
        for name, value in (("dsn", "postgres://invalid"), ("port", 5432),
                            ("bootstrap", True), ("sql", "SELECT 1")):
            changed = dict(contract, **{name: value})
            raw = encoded(changed)
            with self.subTest(name=name), self.assertRaises(p.Refused):
                p.validate_contract(raw, p.sha256(raw), "a" * 40, "b" * 40)

    @staticmethod
    def contract():
        names = ("artifacts/base-source.json", "source/ops/qa/scoped-chat-pg-base/source-manifest.json",
                 "source/ops/qa/scoped-chat-pg-provision/provision.py",
                 "source/ops/qa/scoped-chat-pg-provision/launch.py")
        return {"format": p.FORMAT, "image": "example.invalid/qa@sha256:" + "c" * 64,
                "source_sha": "a" * 40, "source_tree": "b" * 40,
                "cpus": 2, "memory_mib": 1024,
                "files": {name: {"sha256": "d" * 64, "mode": "0444"} for name in names}}

    def test_contract_parser_shape_only(self):
        raw = encoded(self.contract())
        self.assertEqual(p.validate_contract(raw, p.sha256(raw), "a" * 40, "b" * 40)["cpus"], 2)

    def test_contract_digest_and_candidate_refused(self):
        raw = encoded(self.contract())
        for digest, revision, tree in (("e" * 64, "a" * 40, "b" * 40),
                                       (p.sha256(raw), "e" * 40, "b" * 40),
                                       (p.sha256(raw), "a" * 40, "e" * 40)):
            with self.subTest(digest=digest, revision=revision), self.assertRaises(p.Refused):
                p.validate_contract(raw, digest, revision, tree)

    def test_contract_latest_tag_refused(self):
        contract = self.contract()
        contract["image"] = "example.invalid/qa:latest"
        raw = encoded(contract)
        with self.assertRaises(p.Refused):
            p.validate_contract(raw, p.sha256(raw), "a" * 40, "b" * 40)

    def test_bool_and_resource_overflow_refused(self):
        for key, value in (("cpus", True), ("cpus", 33), ("memory_mib", 1023)):
            contract = self.contract()
            contract[key] = value
            raw = encoded(contract)
            with self.subTest(key=key, value=value), self.assertRaises(p.Refused):
                p.validate_contract(raw, p.sha256(raw), "a" * 40, "b" * 40)

    def test_paths_and_modes_refused(self):
        for path, mode in (("source/../outside", "0444"), ("/source/a", "0444"),
                           ("source/.git/config", "0444"), ("runtime/.pgpass", "0400"),
                           ("source/normal", "0666")):
            contract = self.contract()
            contract["files"][path] = {"sha256": "d" * 64, "mode": mode}
            raw = encoded(contract)
            with self.subTest(path=path), self.assertRaises(p.Refused):
                p.validate_contract(raw, p.sha256(raw), "a" * 40, "b" * 40)

    def test_relation_requires_public_prefix(self):
        entry = {"relation": "public.options", "model": "Option",
                 "ddl": ['CREATE TABLE "public"."options" ("key" text)']}
        p.validate_relation(entry, "options", "Option")
        entry["relation"] = "options"
        with self.assertRaises(p.Refused):
            p.validate_relation(entry, "options", "Option")

    def test_indexes_cannot_redirect_or_repeat(self):
        table = 'CREATE TABLE "public"."options" ("key" text)'
        variants = [
            ['CREATE INDEX "idx" ON "public"."tokens" ("key")'],
            ['CREATE INDEX IF NOT EXISTS "idx" ON "public"."options" ("key")'],
            ['CREATE INDEX "idx" ON "public"."options" ("key"); SELECT 1'],
            ['CREATE INDEX "idx" ON "public"."options" ("key")'] * 2,
            ['CREATE INDEX "idx" ON "public"."options" (lower("key"))'],
        ]
        for suffix in variants:
            with self.subTest(suffix=suffix), self.assertRaises(p.Refused):
                p.validate_relation({"relation": "public.options", "model": "Option", "ddl": [table] + suffix}, "options", "Option")

    def test_unpinned_source_and_guard_digest_refused(self):
        with self.assertRaises(p.Refused):
            p.validate_source(b"{}", {})
        with self.assertRaises(p.Refused):
            p.validate_artifact(b"{}", b"{}", "0" * 64, {})
        self.assertEqual(p.GUARD_SHA256, "81950b0d28ae67c3f127d4c287535db5ebf63f60b82e229774af0548d664994e")
        self.assertEqual(p.MANIFEST_SHA256, "c9d3518845a8b1565bfe20a3e2b57eba9c7c344e4069424804d2f08cfdc26e7a")

    def test_options_only_null_column_update(self):
        self.assertEqual(p.ACL["options"], {"select": True, "insert": ["key", "value"], "update": ["qa_row_lock"]})
        self.assertEqual(p.OPTIONS_DDL, "ALTER TABLE public.options ADD COLUMN qa_row_lock boolean CONSTRAINT scoped_chat_qa_row_lock_null CHECK (qa_row_lock IS NULL)")
        grants = p.runtime_grant_source()
        self.assertIn("GRANT SELECT, INSERT (key, value), UPDATE (qa_row_lock) ON public.options TO newapi_scoped_original_runtime;", grants)

    def test_ledger_lock_grants_and_no_guard_read(self):
        for table in ("balance_ledger", "balance_ledger_operations"):
            self.assertEqual(p.ACL[table]["update"], ["id"])
        self.assertNotIn("guard", p.ACL)
        self.assertEqual(p.ACL["user_call_interceptions"], {"select": True, "insert": [], "update": []})

    def test_full_struct_updates_and_sequence_allowlist(self):
        self.assertEqual(len(p.BILLING_UPDATE), 29)
        self.assertEqual(len(p.DISPATCH_UPDATE), 18)
        self.assertNotIn("request_id", p.BILLING_UPDATE)
        self.assertNotIn("request_id", p.DISPATCH_UPDATE)
        self.assertEqual(p.SEQUENCE_INSERT_TABLES, ("users", "tokens", "channels", "balance_ledger_operations", "balance_ledger"))
        grants = "\n".join(p.runtime_grant_source())
        for forbidden in ("GRANT ALL", "WITH GRANT OPTION", "DELETE", "TRUNCATE", "REFERENCES", "MAINTAIN", "SEQUENCE"):
            self.assertNotIn(forbidden, grants)

    def test_main_unconditionally_refuses(self):
        with redirect_stderr(io.StringIO()) as output:
            self.assertEqual(p.main(), 2)
        self.assertIn("not implemented", output.getvalue())

    def test_source_has_no_runtime_authority(self):
        tree = ast.parse(PATH.read_text())
        imports = {node.names[0].name.split(".")[0] if isinstance(node, ast.Import) else node.module.split(".")[0]
                   for node in ast.walk(tree) if isinstance(node, (ast.Import, ast.ImportFrom))}
        self.assertFalse(imports & {"subprocess", "socket", "os", "psycopg", "psycopg2", "sqlite3", "urllib"})
        self.assertFalse(any(isinstance(node, ast.Call) and isinstance(node.func, ast.Name)
                             and node.func.id in {"eval", "exec", "open", "__import__"} for node in ast.walk(tree)))


if __name__ == "__main__":
    unittest.main()
