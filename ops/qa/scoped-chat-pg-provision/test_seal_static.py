"""Authored pure source regressions; do not execute until accepted source gate."""
import ast
import importlib.util
import json
from pathlib import Path
import sys
import unittest

PATH = Path(__file__).with_name("seal.py")
spec = importlib.util.spec_from_file_location("sealed_source_fixture", PATH)
s = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = s
spec.loader.exec_module(s)

SYSTEM = "18446744073709550003"
NONCE = "c" * 64
OID = 20004


def acl():
    return {table: {"select": True, "insert": "*" if ins == "*" else ins.split(),
                    "update": upd.split()} for table, (ins, upd) in s._EXPECTED_ACL.items()}


class SealSource(unittest.TestCase):
    def test_roles_then_database_outside_transaction(self):
        sql = s._bounded_psql(s.provision_roles(SYSTEM)).decode()
        self.assertIn("COMMIT;\nCREATE DATABASE " + s.DATABASE, sql)
        self.assertIn("TEMPLATE template0", sql)
        self.assertEqual(sql.count("CREATE ROLE "), 3)
        self.assertNotIn("IF NOT EXISTS", sql)
        self.assertIn("pg_catalog.inet_server_addr() = '127.0.0.1'", sql)

    def test_original_oid_is_read_once_and_rejects_trailing_rows(self):
        self.assertEqual(s.parse_runtime_oid(b"20004\n"), OID)
        for raw in (b"020004\n", b"4294967296\n", b"0\n", b"20004\n20004\n", b"20004\r\n"):
            with self.subTest(raw=raw), self.assertRaises(s.Refused):
                s.parse_runtime_oid(raw)

    def test_guard_values_send_separately(self):
        step = s.guard_insert(OID, NONCE)
        self.assertNotIn(NONCE, step.sql)
        self.assertNotIn(NONCE, repr(step))
        self.assertIn("$1::pg_catalog.oid", step.sql)
        self.assertIn("$2::pg_catalog.text", step.sql)
        text = s._bounded_psql((step,)).decode()
        self.assertIn(f"\n\\bind {OID} {NONCE}\n\\g\n", text)
        self.assertNotIn(");\n\\bind", text)

    def test_guard_rejects_metadata_and_synthetic_caller_injection(self):
        for oid, nonce in ((True, NONCE), (0, NONCE), (OID, "0" * 64),
                           (OID, "c" * 63 + "'"), (OID, NONCE + "\n\\! false")):
            with self.subTest(oid=oid), self.assertRaises(s.Refused):
                s.guard_insert(oid, nonce)

    def test_system_identity_bind_and_private_gset(self):
        plan = s._bounded_psql(s.read_runtime_oid(SYSTEM)).decode()
        self.assertIn(f"\\bind {SYSTEM}\n\\gset qa_\n\\unset qa_bound", plan)
        self.assertNotIn(SYSTEM, s.read_runtime_oid(SYSTEM)[0].sql)
        for value in ("01", "18446744073709551616", "1\n\\g", 1):
            with self.subTest(value=value), self.assertRaises(s.Refused):
                s.provision_roles(value)

    def test_acl_options_and_ledger_original_lock_only(self):
        grants = s._acl_grants(acl())
        self.assertIn(f"GRANT SELECT, INSERT (key, value), UPDATE (qa_row_lock) ON public.options TO {s.RUNTIME};", grants)
        self.assertIn(f"GRANT SELECT, INSERT, UPDATE (id) ON public.balance_ledger TO {s.RUNTIME};", grants)
        self.assertIn(f"GRANT SELECT ON public.user_call_interceptions TO {s.RUNTIME};", grants)
        self.assertNotIn("ON ALL SEQUENCES", s._SEQ_GRANTS.sql)
        self.assertIn("pg_catalog.pg_get_serial_sequence", s._SEQ_GRANTS.sql)
        values = acl()
        values["options"]["update"].append("value")
        with self.assertRaises(s.Refused):
            s._acl_grants(values)

    def test_acl_negative_checks_include_table_and_column_privileges(self):
        sql = s._catalog_acl_assertion(acl()).sql
        for clause in ("TRIGGER,MAINTAIN", "CONNECT WITH GRANT OPTION",
                       "pg_catalog.has_column_privilege", "pg_catalog.has_sequence_privilege",
                       "pg_catalog.pg_default_acl", "qa_row_lock IS NULL"):
            self.assertIn(clause, sql)

    def test_bootstrap_and_installer_sealed_before_commit(self):
        plan = s.seal_transaction(SYSTEM, OID, acl())
        self.assertEqual(plan[-1].sql, "COMMIT")
        self.assertIn(f"ALTER ROLE {s.BOOTSTRAP} NOLOGIN NOSUPERUSER", plan[-3].sql)
        self.assertIn("PASSWORD NULL", plan[-3].sql)
        self.assertIn("rolcanlogin =", plan[-2].sql)

    def test_runtime_select_only_transaction_preserves_guard_row_lock(self):
        plan = s.runtime_readback(SYSTEM, OID, NONCE)
        self.assertEqual(plan[0].sql, "BEGIN READ WRITE")
        self.assertEqual(plan[-1].sql, "ROLLBACK")
        self.assertIn(".require_writer(1, $1::pg_catalog.text)", plan[-2].sql)
        self.assertNotIn(NONCE, plan[-2].sql)
        self.assertFalse(any(step.sql.startswith(("GRANT ", "CREATE ", "ALTER ", "INSERT ", "UPDATE ")) for step in plan))

    def test_exact_sealed_receipt_rejects_metadata_or_extra_payload(self):
        value = {"system_id": SYSTEM, "login_oid": OID, "generation": 1,
                 "guard_sha256": s.GUARD_SHA256, "server_version_num": 180006,
                 "bootstrap_disconnected": True, "installer_sealed": True,
                 "control_nologin": True, "durability_on": True, "port": s.PORT,
                 "database_oid": 20500, "control_owner_oid": 20501}
        def encode(obj):
            return json.dumps(obj).encode() + b"\n"
        self.assertEqual(s.parse_runtime_receipt(encode(value), SYSTEM, OID), value)
        for changed in (dict(value, bootstrap_disconnected=1), dict(value, port=5432),
                        dict(value, password=NONCE), dict(value, control_owner_oid=OID),
                        dict(value, login_oid=1002)):
            with self.subTest(keys=sorted(changed)), self.assertRaises(s.Refused):
                s.parse_runtime_receipt(encode(changed), SYSTEM, OID)
        for raw in (encode(value) * 2, b'{"port":1,"port":2}\n', b'{"x":1}'):
            with self.assertRaises(s.Refused):
                s.parse_runtime_receipt(raw, SYSTEM, OID)

    def test_fixed_psql_transport_and_secret_fd_contract(self):
        runtime = s.psql_invocation("runtime_readback", 17)
        self.assertIn("--host=127.0.0.1", runtime.args)
        self.assertIn(f"--username={s.RUNTIME}", runtime.args)
        self.assertIn(f"--dbname={s.DATABASE}", runtime.args)
        self.assertEqual(runtime.env["PGSSLMODE"], "disable")
        self.assertEqual(runtime.env["PGPASSFILE"], "/proc/self/fd/17")
        self.assertEqual(runtime.pass_fds, (17,))
        self.assertNotIn("PGPASSWORD", runtime.env)
        self.assertNotIn("PGSERVICE", runtime.env)
        self.assertNotIn("PGOPTIONS", runtime.env)
        self.assertNotIn(NONCE, repr(runtime))
        self.assertEqual(s.passfile_source("roles", NONCE),
                         f"127.0.0.1:{s.PORT}:postgres:{s.BOOTSTRAP}:{NONCE}\n".encode())

    def test_unapproved_phase_and_arbitrary_psql_meta_refused(self):
        with self.assertRaises(s.Refused):
            s.psql_invocation("other_database", 17)
        with self.assertRaises(s.Refused):
            s.psql_invocation("roles", 0)
        with self.assertRaises(s.Refused):
            s._bounded_psql((s.Statement("SELECT 1\n\\! whoami"),))
        with self.assertRaises(s.Refused):
            s._bounded_psql((s.Statement("SELECT $1", ("bogus text",)),))

    def test_source_imports_no_executor_or_socket(self):
        tree = ast.parse(PATH.read_text())
        names = {i.name.split(".")[0] for n in ast.walk(tree) if isinstance(n, ast.Import) for i in n.names}
        names |= {(n.module or "").split(".")[0] for n in ast.walk(tree) if isinstance(n, ast.ImportFrom)}
        self.assertFalse(names & {"subprocess", "socket", "os", "psycopg", "psycopg2", "urllib"})


if __name__ == "__main__":
    unittest.main()
