"""Invented, non-executed evidence. These are not a rollback rehearsal."""
import copy
import unittest

from rollback_compat import (
    FORMAT, HARNESS, ROLES, STORE_KEYS, InvalidEvidence, verify_compat,
)
from test_lifecycle import invented_fixture


def invented_compat():
    pins, lifecycle = invented_fixture()
    targets = {}
    for index, role in enumerate(ROLES, 1):
        targets[role] = dict(pins["images"][role], tree=f"{index + 10:040x}",
                             platform_manifest="sha256:" + f"{index + 20:064x}",
                             os="linux", architecture="amd64")
    primary = {key: pins["environment"][key] for key in STORE_KEYS}
    log = dict(primary, database_oid=4321)
    hashes = {name: "a" * 64 for name in HARNESS}
    contract = {"format": FORMAT, "targets": targets,
                "lifecycle_pins_sha256": "b" * 64,
                "lifecycle_records_sha256": "c" * 64,
                "databases": {"primary": primary, "log": log}, "harness": hashes}
    records = {"format": FORMAT, "mode": "same_upgraded_database", "stages": []}
    for index, stage in enumerate(lifecycle["stages"]):
        name = stage["name"]
        role = "candidate" if name in ("upgrade", "reupgrade") else name
        records["stages"].append({"name": name,
            "container_id": stage["serving"]["container_id"],
            "observed_target": copy.deepcopy(targets[role]),
            "databases": copy.deepcopy(contract["databases"]),
            "restore_count": 0, "replacement_count": 0, "rollback_ddl_count": 0,
            "old_writer_count": 0, "capture_sha256": f"{index + 30:064x}"})
    return contract, records, pins, lifecycle


class RollbackCompatTest(unittest.TestCase):
    def test_invented_record_does_not_qualify_runtime(self):
        result = verify_compat(*invented_compat())
        self.assertEqual(result["result"], "recorded_evidence_consistent")
        for key in ("runtime_verified", "compatible_rollback_qualified", "production_approved",
                    "artifact_provenance_verified", "acl_verified", "full_business_coverage_verified"):
            self.assertIs(result[key], False)

    def test_restore_not_application_rollback(self):
        for mode in ("backup_restore", "same_version_recovery", "PITR", ""):
            with self.subTest(mode=mode):
                fixture = invented_compat()
                fixture[1]["mode"] = mode
                with self.assertRaises(InvalidEvidence):
                    verify_compat(*fixture)

    def test_wrong_image_platform_source_or_version(self):
        for key, value in (("tree", "f" * 40), ("revision", "f" * 40),
                           ("architecture", "arm64"), ("platform_manifest", "sha256:" + "f" * 64),
                           ("binary_sha256", "f" * 64), ("version", "v-unknown")):
            with self.subTest(key=key):
                fixture = invented_compat()
                fixture[1]["stages"][2]["observed_target"][key] = value
                with self.assertRaises(InvalidEvidence):
                    verify_compat(*fixture)

    def test_container_or_log_database_switch_rejected(self):
        fixture = invented_compat()
        fixture[1]["stages"][2]["container_id"] = "f" * 64
        with self.assertRaises(InvalidEvidence):
            verify_compat(*fixture)
        fixture = invented_compat()
        fixture[1]["stages"][2]["databases"]["log"]["database_oid"] += 1
        with self.assertRaises(InvalidEvidence):
            verify_compat(*fixture)

    def test_primary_pin_cannot_disagree_with_original_ledger_capture(self):
        fixture = invented_compat()
        fixture[0]["databases"]["primary"]["database_oid"] += 1
        with self.assertRaises(InvalidEvidence):
            verify_compat(*fixture)

    def test_disallowed_mutation_and_non_integer_zero(self):
        for key in ("restore_count", "replacement_count", "rollback_ddl_count", "old_writer_count"):
            for value in (1, False, "0", -1):
                with self.subTest(key=key, value=value):
                    fixture = invented_compat()
                    fixture[1]["stages"][2][key] = value
                    with self.assertRaises(InvalidEvidence):
                        verify_compat(*fixture)

    def test_candidate_writes_cannot_disappear_in_rollback(self):
        fixture = invented_compat()
        stage = fixture[3]["stages"][2]
        stage["receipts"] = [r for r in stage["receipts"] if r["request_id"] != "upgrade-ok"]
        with self.assertRaises(InvalidEvidence):
            verify_compat(*fixture)

    def test_rollback_write_cannot_disappear_on_reupgrade(self):
        fixture = invented_compat()
        stage = fixture[3]["stages"][3]
        stage["clients"] = [r for r in stage["clients"] if r["request_id"] != "rollback-ok"]
        with self.assertRaises(InvalidEvidence):
            verify_compat(*fixture)

    def test_cannot_replace_rollback_with_original_or_repeat_candidate(self):
        for role in ("baseline", "candidate"):
            with self.subTest(role=role):
                fixture = invented_compat()
                fixture[0]["targets"]["rollback"] = copy.deepcopy(fixture[0]["targets"][role])
                with self.assertRaises(InvalidEvidence):
                    verify_compat(*fixture)

    def test_missing_capture_and_unknown_fields_rejected(self):
        fixture = invented_compat()
        fixture[1]["stages"][2]["capture_sha256"] = "0" * 64
        with self.assertRaises(InvalidEvidence):
            verify_compat(*fixture)
        fixture = invented_compat()
        fixture[1]["compatible_rollback_qualified"] = True
        with self.assertRaises(InvalidEvidence):
            verify_compat(*fixture)


if __name__ == "__main__":
    unittest.main()
