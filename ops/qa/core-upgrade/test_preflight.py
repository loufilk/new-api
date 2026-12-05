import copy
import unittest

from preflight import connection_budget, verify_build, verify_version


class ProvenanceTest(unittest.TestCase):
    revision = "a" * 40

    def metadata(self, revision=None, dirty="false"):
        return "binary:\n\tbuild\tvcs=git\n\tbuild\tvcs.revision=" + (revision or self.revision) + "\n\tbuild\tvcs.modified=" + dirty

    def test_revision_and_version_agree(self):
        self.assertEqual(verify_build(self.metadata(), self.revision)["vcs.revision"], self.revision)
        version = "v1.0.0-rc.51.chuanapi.im.22+g" + self.revision[:12]
        verify_version(version + "\n", version, self.revision)

    def test_wrong_commit_or_dirty_or_missing_vcs_refused(self):
        for text in (self.metadata("b" * 40), self.metadata(dirty="true"), "binary:\n\tbuild\tGOOS=linux"):
            with self.subTest(text=text), self.assertRaises(ValueError):
                verify_build(text, self.revision)

    def test_bare_version_wrong_suffix_and_status_disagreement_refused(self):
        version = "v1.0.0-rc.51.chuanapi.im.22+g" + self.revision[:12]
        for actual, expected in (("v1.0.0-rc.51.chuanapi.im.22", "v1.0.0-rc.51.chuanapi.im.22"),
                                 (version, version.replace("a" * 12, "b" * 12)),
                                 ("v1.0.0-rc.51.chuanapi.im.21", version)):
            with self.subTest(actual=actual), self.assertRaises(ValueError):
                verify_version(actual, expected, self.revision)


class ConnectionBudgetTest(unittest.TestCase):
    def plan(self):
        return {"pg_max_connections": 100, "pg_reserved_connections": 3,
                "operator_and_recovery_reserve": 7, "other_clients_max": 0,
                "includes_surge_and_old_workers": True,
                "process_groups": [{"name": "combined", "simultaneous_instances": 1,
                                    "primary_pool_max": 50, "log_uses_primary_pool": True,
                                    "separate_log_pool_max": 0, "other_pools_max": 0}]}

    def test_shared_pool_single_counted_and_reserve_kept(self):
        result = connection_budget(self.plan())
        self.assertTrue(result["accepted"])
        self.assertEqual(result["headroom"], 40)

    def test_scale_out_same_pool_limit_refused(self):
        plan = self.plan()
        plan["process_groups"][0]["simultaneous_instances"] = 2
        self.assertFalse(connection_budget(plan)["accepted"])

    def test_separate_log_pool_counts_even_same_pg(self):
        plan = self.plan()
        plan["process_groups"][0].update(log_uses_primary_pool=False, separate_log_pool_max=50)
        self.assertFalse(connection_budget(plan)["accepted"])

    def test_missing_overlap_inventory_or_unbounded_pool_refused(self):
        for key, value in (("includes_surge_and_old_workers", False), ("operator_and_recovery_reserve", 0)):
            plan = self.plan()
            plan[key] = value
            with self.subTest(key=key), self.assertRaises(ValueError):
                connection_budget(plan)
        plan = self.plan()
        plan["process_groups"][0]["primary_pool_max"] = 0
        with self.assertRaises(ValueError):
            connection_budget(plan)

    def test_duplicate_process_group_refused(self):
        plan = self.plan()
        plan["process_groups"].append(copy.deepcopy(plan["process_groups"][0]))
        with self.assertRaises(ValueError):
            connection_budget(plan)


if __name__ == "__main__":
    unittest.main()
