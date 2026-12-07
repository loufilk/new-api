import unittest

from rollback_rehearsal import verify_old_startup_refusal


class RollbackRefusalTest(unittest.TestCase):
    def test_actual_sanitized_old_artifact_and_pg_reason(self):
        app = "failed to initialize database, got error postgres error SQLSTATE 28000\n[FATAL] [cannot open PostgreSQL database configured by SQL_DSN]"
        pg = '2026-12-07 11:05:11 [237] FATAL:  role "newapi_legacy_runtime" is not permitted to log in\n'
        role = {"rolname": "newapi_legacy_runtime", "rolcanlogin": False}
        verify_old_startup_refusal("retired-login", 1, app, pg, role)
        for changed in ((0, app, pg, role), (1, app.replace("28000", "28P01"), pg, role),
                        (1, app, "", role), (1, app, pg.replace("newapi_legacy_runtime", "other_login"), role),
                        (1, app, pg, {**role, "rolcanlogin": True})):
            with self.subTest(changed=changed), self.assertRaises(ValueError):
                verify_old_startup_refusal("retired-login", *changed)

    def test_receipt_barrier_requires_still_usable_old_login(self):
        app = "missing or invalid im21 primary receipt for this executable/schema"
        role = {"rolname": "newapi_legacy_runtime", "rolcanlogin": True}
        verify_old_startup_refusal("candidate-receipt", 1, app, "", role)
        with self.assertRaises(ValueError):
            verify_old_startup_refusal("candidate-receipt", 1, app, "", {**role, "rolcanlogin": False})
