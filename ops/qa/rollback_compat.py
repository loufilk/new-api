#!/usr/bin/env python3
"""Offline rollback-record consistency only; never selects or starts a fallback."""
import argparse
import hashlib
import json
from pathlib import Path
import sys

# Fixed in-repository imports. No plugin, user-selected module or app bootstrap.
CORE = Path(__file__).resolve().parent / "core-upgrade"
sys.path.insert(0, str(CORE))
from capsule_receipts import InvalidEvidence, hex_value, need, read_json
from lifecycle import STAGES, same_record, shape, validate_pins, verify_records

FORMAT = "core-rollback-compat-records-v1"
ROLES = ("baseline", "candidate", "rollback")
TARGET_KEYS = {"revision", "tree", "image", "platform_manifest", "content_id",
               "binary_sha256", "version", "os", "architecture"}
STORE_KEYS = {"pg_system_id", "database_oid", "postgres_version", "fsync",
              "full_page_writes", "synchronous_commit"}
HARNESS = ("rollback_compat.py", "core-upgrade/lifecycle.py",
           "core-upgrade/capsule_receipts.py", "core-upgrade/reconcile.py",
           "core-upgrade/price_oracle.py")
LIMIT = 64 * 1024 * 1024


def validate_contract(contract, lifecycle_pins):
    shape(contract, {"format", "lifecycle_pins_sha256", "lifecycle_records_sha256",
                     "targets", "databases", "harness"}, "compat_contract_schema")
    need(contract["format"] == FORMAT, "compat_format")
    need(all(hex_value(contract[key], 64) for key in
             ("lifecycle_pins_sha256", "lifecycle_records_sha256")), "lifecycle_digest")
    validate_pins(lifecycle_pins)
    shape(contract["targets"], ROLES, "compat_target_roles")
    for role in ROLES:
        target = contract["targets"][role]
        shape(target, TARGET_KEYS, "compat_target_schema")
        need(hex_value(target["tree"], 40) and target["tree"] != "0" * 40,
             "compat_source_tree")
        need(target["os"] == "linux" and target["architecture"] in ("amd64", "arm64"),
             "compat_platform")
        need(type(target["platform_manifest"]) is str and
             target["platform_manifest"].startswith("sha256:") and
             hex_value(target["platform_manifest"][7:], 64), "compat_manifest")
        image = lifecycle_pins["images"][role]
        need(all(same_record(target[key], value) for key, value in image.items()),
             "compat_lifecycle_image_mismatch")
        need(target["revision"] != "0" * 40 and
             all(target[key] != "sha256:" + "0" * 64 for key in
                 ("platform_manifest", "content_id")), "compat_zero_identity")
    for key in ("tree", "platform_manifest"):
        need(len({contract["targets"][role][key] for role in ROLES}) == 3,
             "compat_distinct_targets")
    need(len({contract["targets"][role]["architecture"] for role in ROLES}) == 1,
         "compat_same_architecture")
    shape(contract["databases"], {"primary", "log"}, "compat_databases")
    for store in contract["databases"].values():
        shape(store, STORE_KEYS, "compat_store_schema")
        # Reuse the typed PG environment checker without creating a connection.
        env = dict(lifecycle_pins["environment"])
        env.update(store)
        check = dict(lifecycle_pins, environment=env)
        validate_pins(check)
    need(all(same_record(contract["databases"]["primary"][key],
                         lifecycle_pins["environment"][key]) for key in STORE_KEYS),
         "compat_primary_binding")
    shape(contract["harness"], HARNESS, "compat_harness_inventory")
    need(all(hex_value(value, 64) for value in contract["harness"].values()),
         "compat_harness_hash")
    need(all(contract["harness"]["core-upgrade/" + name] == value
             for name, value in lifecycle_pins["harness"].items()),
         "compat_harness_binding")


def verify_compat(contract, records, lifecycle_pins, lifecycle_records):
    validate_contract(contract, lifecycle_pins)
    # Do not replace the original per-request ledger/Key/body/long-field checks.
    original = verify_records(lifecycle_pins, lifecycle_records)
    shape(records, {"format", "mode", "stages"}, "compat_record_schema")
    need(records["format"] == FORMAT and records["mode"] == "same_upgraded_database",
         "compat_not_application_switchback")
    need(type(records["stages"]) is list and len(records["stages"]) == 4,
         "compat_stage_count")
    for index, stage in enumerate(records["stages"]):
        shape(stage, {"name", "container_id", "observed_target", "databases",
                      "restore_count", "replacement_count", "rollback_ddl_count",
                      "old_writer_count", "capture_sha256"}, "compat_stage_schema")
        name = STAGES[index]
        expected = contract["targets"]["candidate" if name in ("upgrade", "reupgrade") else name]
        need(stage["name"] == name and same_record(stage["observed_target"], expected),
             "compat_runtime_target")
        need(stage["container_id"] == lifecycle_records["stages"][index]["serving"]["container_id"],
             "compat_container_binding")
        need(same_record(stage["databases"], contract["databases"]),
             "compat_database_changed")
        need(all(type(stage[key]) is int and stage[key] == 0 for key in
                 ("restore_count", "replacement_count", "rollback_ddl_count", "old_writer_count")),
             "compat_disallowed_operation")
        # Capture digest points to independently retained immutable observations;
        # a matching digest is not an attestation of their authenticity/completeness.
        need(hex_value(stage["capture_sha256"], 64) and stage["capture_sha256"] != "0" * 64,
             "compat_capture_missing")
    return {"result": "recorded_evidence_consistent", "scope": "synthetic_paid_wallet_switchback",
            "runtime_verified": False, "compatible_rollback_qualified": False,
            "production_approved": False, "artifact_provenance_verified": False,
            "acl_verified": False, "full_business_coverage_verified": False,
            "stages": original["stages"]}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--contract", required=True)
    parser.add_argument("--approved-contract-sha256", required=True)
    parser.add_argument("--records", required=True)
    parser.add_argument("--lifecycle-pins", required=True)
    parser.add_argument("--lifecycle-records", required=True)
    args = parser.parse_args()
    try:
        need(hex_value(args.approved_contract_sha256, 64), "compat_external_digest_required")
        contract, contract_hash = read_json(args.contract, LIMIT)
        need(contract_hash == args.approved_contract_sha256, "compat_contract_digest_mismatch")
        pins, pins_hash = read_json(args.lifecycle_pins, LIMIT)
        lifecycle, lifecycle_hash = read_json(args.lifecycle_records, LIMIT)
        records, records_hash = read_json(args.records, LIMIT)
        validate_contract(contract, pins)
        need(contract["lifecycle_pins_sha256"] == pins_hash and
             contract["lifecycle_records_sha256"] == lifecycle_hash, "compat_linked_evidence_mismatch")
        base = Path(__file__).resolve().parent
        for name in HARNESS:
            need(hashlib.sha256((base / name).read_bytes()).hexdigest() == contract["harness"][name],
                 "compat_source_changed")
        result = verify_compat(contract, records, pins, lifecycle)
        result.update(contract_sha256=contract_hash, records_sha256=records_hash,
                      lifecycle_pins_sha256=pins_hash, lifecycle_records_sha256=lifecycle_hash)
        print(json.dumps(result, sort_keys=True))
        return 0
    except (InvalidEvidence, OSError, ValueError, KeyError, TypeError, OverflowError, RecursionError) as exc:
        code = str(exc) if isinstance(exc, InvalidEvidence) else "invalid_or_unreadable_compat_evidence"
        print(json.dumps({"result": "rejected", "reason": code, "runtime_verified": False,
                          "compatible_rollback_qualified": False, "production_approved": False}, sort_keys=True))
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
