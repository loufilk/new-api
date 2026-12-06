#!/usr/bin/env python3
"""Source-only fixed ACL/artifact review core; NOT a cluster installer yet.

The CLI fails closed before a database/process/listener operation. Pure helpers
are intentionally separable for source regression without PostgreSQL authority.
"""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import re
import stat
import sys
import time
import types
from collections.abc import Mapping

FORMAT = "newapi-scoped-chat-pg-provision-v1"
DATABASE = "newapi_scoped_original_qa"
RUNTIME = "newapi_scoped_original_runtime"
CONTROL = "newapi_scoped_original_control"
INSTALLER = "newapi_scoped_original_installer"
PG_VERSION = "180006"
CAPSULE_ENTRYPOINT_ENABLED = False
FIXTURE_ROOT = Path("/fixture")
EVIDENCE_ROOT = Path("/output")
CONTRACT_PATH = FIXTURE_ROOT / "contract.json"
RUNTIME_INVENTORY = "artifacts/lifecycle-runtime.json"
DEPENDENCY_REVIEW = "artifacts/lifecycle-dependency-review.json"
BASE_ARTIFACT = "artifacts/base-source.json"
SOURCE_MANIFEST = "source/ops/qa/scoped-chat-pg-base/source-manifest.json"
MODULE_ROOT = "source/ops/qa/scoped-chat-pg-provision/"
MODULES = ("launch", "lifecycle_contract", "bootstrap", "seal", "receipt", "runner")
OUTER_TEST_MARKER = b"scoped_chat_external_e2e_wrapper_verified_v1"
GUARD_SHA256 = "81950b0d28ae67c3f127d4c287535db5ebf63f60b82e229774af0548d664994e"
MANIFEST_SHA256 = "c9d3518845a8b1565bfe20a3e2b57eba9c7c344e4069424804d2f08cfdc26e7a"
OPTIONS_DDL = "ALTER TABLE public.options ADD COLUMN qa_row_lock boolean CONSTRAINT scoped_chat_qa_row_lock_null CHECK (qa_row_lock IS NULL)"
RELATIONS = (
    ("users", "User"), ("tokens", "Token"), ("channels", "Channel"),
    ("options", "Option"), ("billing_finalizations", "BillingFinalization"),
    ("balance_ledger_operations", "BalanceLedgerOperation"),
    ("balance_ledger", "BalanceLedger"), ("bonus_source_lots", "BonusSourceLot"),
    ("bonus_source_states", "BonusSourceState"),
    ("bonus_source_accounts", "BonusSourceAccount"),
)
BILLING_UPDATE = (
    "user_id source token_id token_fingerprint source_held token_held pre_consumed "
    "paid bonus reward subscription_id subscription_period state actual_quota "
    "settlement_recovery settlement_log_retry_at task_id task_public_id attempts "
    "first_error_code first_error_class last_error_code last_error_class "
    "first_failed_at last_attempt_at next_retry_at escalated_at created_at updated_at"
).split()
DISPATCH_UPDATE = (
    "attempt_id owner_digest token_revision user_revision user_auth_version "
    "quote_json quote_digest outbound_digest target_digest recovery_json state "
    "response_digest prompt_tokens completion_tokens total_tokens actual_quota "
    "rounded_quota review_reason"
).split()
# No SELECT on the private guard, and no table-level UPDATE anywhere.
# UPDATE(id) permits the existing ledger FOR UPDATE, not changed ledger fields.
ACL = {
    "users": {"select": True, "insert": "*", "update": "quota quota_paid quota_bonus quota_reward used_quota request_count".split()},
    "tokens": {"select": True, "insert": "*", "update": "remain_quota used_quota accessed_time".split()},
    "channels": {"select": True, "insert": "*", "update": ["used_quota"]},
    "options": {"select": True, "insert": ["key", "value"], "update": ["qa_row_lock"]},
    "billing_finalizations": {"select": True, "insert": "*", "update": BILLING_UPDATE},
    "balance_ledger_operations": {"select": True, "insert": "*", "update": ["id"]},
    "balance_ledger": {"select": True, "insert": "*", "update": ["id"]},
    "scoped_chat_dispatches_v1": {"select": True, "insert": "*", "update": DISPATCH_UPDATE},
    "bonus_source_accounts": {"select": True, "insert": "*", "update": []},
    "bonus_source_lots": {"select": True, "insert": [], "update": []},
    "bonus_source_states": {"select": True, "insert": [], "update": []},
    "scoped_chat_original_qa_manifest": {"select": True, "insert": [], "update": []},
    "user_call_interceptions": {"select": True, "insert": [], "update": []},
}
SEQUENCE_INSERT_TABLES = ("users", "tokens", "channels", "balance_ledger_operations", "balance_ledger")


class Refused(ValueError):
    """No payload/credential should be interpolated into refusal messages."""


def require(ok: bool, reason: str) -> None:
    if not ok:
        raise Refused(reason)


def sha256(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def strict_json(raw: bytes, limit: int = 2 << 20):
    require(type(raw) is bytes and 0 < len(raw) <= limit, "invalid JSON extent")
    def pairs(values):
        obj = {}
        for key, value in values:
            require(key not in obj, "duplicate JSON key")
            obj[key] = value
        return obj
    try:
        return json.loads(raw.decode("utf-8"), object_pairs_hook=pairs,
                          parse_constant=lambda _: (_ for _ in ()).throw(Refused("non-finite JSON")))
    except (UnicodeError, json.JSONDecodeError) as exc:
        raise Refused("invalid JSON") from exc


def exact_keys(value, keys, reason: str) -> None:
    require(type(value) is dict and set(value) == set(keys), reason)


def digest_string(value) -> bool:
    return type(value) is str and re.fullmatch(r"[0-9a-f]{64}", value) is not None


def validate_source(manifest_raw: bytes, sources: Mapping[str, bytes]):
    require(sha256(manifest_raw) == MANIFEST_SHA256, "source manifest mismatch")
    manifest = strict_json(manifest_raw)
    exact_keys(manifest, ("format", "source_commit", "postgres_version_num", "go_version", "dependencies", "sha256"), "manifest keys")
    require(manifest["format"] == "newapi-scoped-original-pg-base-source-v1" and
            manifest["source_commit"] == "fdb47de0521eac651cad320541098889ce4b320f" and
            manifest["postgres_version_num"] == PG_VERSION and
            manifest["go_version"] == "go1.27.4" and
            manifest["dependencies"] == {"gorm.io/gorm": "v1.31.2", "gorm.io/driver/postgres": "v1.6.3"}, "manifest provenance")
    pins = manifest["sha256"]
    require(type(pins) is dict and len(pins) == 24 and set(sources) == set(pins), "source inventory")
    for path, expected in pins.items():
        body = sources[path]
        require(type(body) is bytes and 0 < len(body) <= 2 << 20 and
                digest_string(expected) and sha256(body) == expected, "pinned source mismatch")
    return manifest


def validate_contract(raw: bytes, approved_digest: str, source_sha: str, source_tree: str):
    """Static contract validation only. An env string is NOT OCI proof."""
    require(digest_string(approved_digest) and sha256(raw) == approved_digest, "contract digest mismatch")
    contract = strict_json(raw, 8 << 20)
    exact_keys(contract, ("format", "image", "source_sha", "source_tree", "cpus", "memory_mib", "files"), "contract keys")
    require(contract["format"] == FORMAT, "contract format")
    require(type(contract["image"]) is str and re.fullmatch(r"[a-z0-9][a-z0-9./_-]*@sha256:[0-9a-f]{64}", contract["image"]) is not None, "image digest required")
    for field, value in (("source_sha", source_sha), ("source_tree", source_tree)):
        require(type(value) is str and re.fullmatch(r"[0-9a-f]{40}", value) is not None and contract[field] == value, "candidate identity mismatch")
    require(type(contract["cpus"]) is int and 1 <= contract["cpus"] <= 32 and
            type(contract["memory_mib"]) is int and 1024 <= contract["memory_mib"] <= 65536, "resource bounds")
    files = contract["files"]
    require(type(files) is dict and 0 < len(files) <= 100000, "file inventory bounds")
    required = {"artifacts/base-source.json", "source/ops/qa/scoped-chat-pg-base/source-manifest.json",
                "source/ops/qa/scoped-chat-pg-provision/provision.py",
                "source/ops/qa/scoped-chat-pg-provision/launch.py"}
    require(required <= set(files), "missing artifact inputs")
    for path, entry in files.items():
        require(type(path) is str and re.fullmatch(r"[A-Za-z0-9_@.+/-]+", path) is not None and
                path.startswith(("source/", "runtime/", "artifacts/")) and
                all(part not in ("", ".", "..", ".env", ".aws", ".ssh", ".kube", ".git", ".netrc", ".pgpass", ".pg_service.conf", "credentials.json", "config.json") for part in path.split("/")), "file path refused")
        exact_keys(entry, ("sha256", "mode"), "file entry keys")
        require(digest_string(entry["sha256"]) and entry["mode"] in ("0400", "0444", "0500", "0555", "0600", "0644", "0700", "0755"), "file identity/mode")
    return contract


def validate_relation(entry, relation: str, model: str) -> None:
    exact_keys(entry, ("relation", "model", "ddl"), "relation shape")
    require(entry["relation"] == "public." + relation and entry["model"] == model, "relation ordering mismatch")
    statements = entry["ddl"]
    require(type(statements) is list and 1 <= len(statements) <= 64, "relation DDL extent")
    index = re.compile(r'CREATE (?:UNIQUE )?INDEX "[a-z_][a-z0-9_]*" ON "public"\."' + relation + r'" \("[a-z_][a-z0-9_]*"(?:,"[a-z_][a-z0-9_]*")*\)')
    for position, statement in enumerate(statements):
        require(type(statement) is str and 0 < len(statement) <= 65536 and
                not any(token in statement for token in (";", "\r", "\n", "\x00", "--", "/*", "*/")) and
                re.search(r"(?i)\bIF\s+(?:NOT\s+)?EXISTS\b", statement) is None, "DDL lexical shape")
        if position == 0:
            require(statement.startswith('CREATE TABLE "public"."' + relation + '" (') and statement.endswith(")"), "table target")
        else:
            require(index.fullmatch(statement) is not None, "index target")
    require(statements[1:] == sorted(set(statements[1:])), "index order/duplicate")


def validate_artifact(raw: bytes, manifest_raw: bytes, expected_sha256: str,
                      sources: Mapping[str, bytes]):
    """Validate immutable reviewed bytes, not permission to execute their DDL."""
    require(digest_string(expected_sha256), "invalid artifact digest")
    require(sha256(raw) == expected_sha256, "artifact digest mismatch")
    manifest = validate_source(manifest_raw, sources)
    artifact = strict_json(raw, 512 << 10)
    require(type(artifact) is dict, "artifact shape")
    require(set(artifact) == {"kind", "executed_sql", "qualified_database", "source", "base", "external_only_extension", "dispatch_ddl_source", "options_row_lock_ddl", "guard_prosrc", "guard_prosrc_sha256"}, "artifact keys")
    require(artifact["executed_sql"] is False and artifact["qualified_database"] is False, "renderer authority claim")
    require(artifact["kind"] == "review-only-not-an-installer", "renderer kind")
    require(artifact["source"] == manifest and manifest["postgres_version_num"] == PG_VERSION, "artifact source mismatch")
    require(artifact["guard_prosrc_sha256"] == GUARD_SHA256, "guard digest mismatch")
    body = artifact["guard_prosrc"]
    require(type(body) is str and sha256(body.encode()) == GUARD_SHA256, "guard body mismatch")
    require(artifact["options_row_lock_ddl"] == OPTIONS_DDL, "options lock shape mismatch")
    dispatch = artifact["dispatch_ddl_source"]
    require(type(dispatch) is str and dispatch.encode() == sources["model/scoped_chat_dispatch_schema.sql"], "dispatch source mismatch")
    base = artifact["base"]
    require(type(base) is list and len(base) == len(RELATIONS), "base relation count")
    for entry, (relation, model) in zip(base, RELATIONS):
        validate_relation(entry, relation, model)
    validate_relation(artifact["external_only_extension"], "user_call_interceptions", "UserCallInterception")
    return artifact


def runtime_grant_source() -> tuple[str, ...]:
    """Fixed SQL review strings, deliberately neither an installer nor executor.

    Do not infer sequence names or perform broad grants. The independent future
    installer must derive exact sequence dependencies and inspect all effective
    table/column ACLs, including implicit owner and PUBLIC/default privileges.
    """
    grants = []
    for relation, rule in ACL.items():
        privileges = ["SELECT"] if rule["select"] else []
        if rule["insert"] == "*":
            privileges.append("INSERT")
        elif rule["insert"]:
            privileges.append("INSERT (" + ", ".join(rule["insert"]) + ")")
        if rule["update"]:
            privileges.append("UPDATE (" + ", ".join(rule["update"]) + ")")
        grants.append("GRANT " + ", ".join(privileges) + " ON public." + relation + " TO " + RUNTIME + ";")
    return tuple(grants)


def _read_immutable(path, limit, approved_mode=None):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as stream:
        item = os.fstat(stream.fileno())
        require(stat.S_ISREG(item.st_mode) and item.st_nlink == 1 and 0 < item.st_size <= limit,
                "fixed input file extent or type")
        mode = stat.S_IMODE(item.st_mode)
        if approved_mode is not None:
            require(format(mode, "04o") == approved_mode and not mode & 0o222, "immutable input mode mismatch")
        raw = stream.read(limit + 1)
        require(len(raw) == item.st_size, "fixed input changed while reading")
    return raw


def _pinned_bytes(relative, outer, limit):
    spec = outer["files"][relative]  # paths have passed validate_contract
    raw = _read_immutable(FIXTURE_ROOT / relative, limit, spec["mode"])
    require(sha256(raw) == spec["sha256"], "fixed input digest mismatch")
    return raw


def _checked_module(kind, outer):
    # Nothing is imported from the stage's sys.path. The mapping is closed;
    # compile/exec use exactly the bytes hashed against the approved contract.
    require(kind in MODULES, "unapproved capsule module")
    relative = MODULE_ROOT + kind + ".py"
    raw = _pinned_bytes(relative, outer, 1 << 20)
    name = "_newapi_scoped_pg_approved_" + kind
    require(name not in sys.modules, "capsule module reload refused")
    module = types.ModuleType(name)
    module.__file__ = str(FIXTURE_ROOT / relative)
    program = compile(raw, module.__file__, "exec", dont_inherit=True)
    sys.modules[name] = module
    try:
        exec(program, module.__dict__)
    except BaseException:
        del sys.modules[name]
        raise
    return module


def _checked_launch_context():
    require(sys.platform == "linux" and sys.flags.isolated and sys.dont_write_bytecode
            and os.getuid() == os.geteuid() != 0, "isolated nonroot capsule interpreter required")
    require(sys.argv == [str(FIXTURE_ROOT / (MODULE_ROOT + "provision.py")),
                        str(CONTRACT_PATH), str(EVIDENCE_ROOT)], "fixed provision entrypoint arguments required")
    ticket = globals().get("__scoped_chat_capsule_launch__")
    exact_keys(ticket, ("run_id", "outer_deadline_monotonic_ns", "launcher_sha256",
                        "guest_receipt_sha256", "contract_sha256"), "checked launcher handoff missing")
    require(os.environ.get("QA_SCOPED_PROVISION_AUTHORIZED") == "yes" and
            all(digest_string(ticket[key]) for key in ("run_id", "launcher_sha256",
                                                     "guest_receipt_sha256", "contract_sha256")),
            "capsule launch provenance refused")
    require(os.environ.get("QA_RECEIPT_RUN_ID") == ticket["run_id"]
            and os.environ.get("QA_APPROVED_CONTRACT_SHA256") == ticket["contract_sha256"],
            "capsule handoff identity mismatch")
    fixed_env = {"PATH": "/usr/bin:/bin", "HOME": "/tmp", "LANG": "C", "LC_ALL": "C", "TZ": "UTC"}
    environment_keys = set(fixed_env) | {"QA_SCOPED_PROVISION_AUTHORIZED", "QA_APPROVED_CONTRACT_SHA256",
        "QA_SOURCE_SHA", "QA_SOURCE_TREE", "QA_RECEIPT_RUN_ID", "QA_OUTER_DEADLINE_MONOTONIC_NS"}
    require(set(os.environ) == environment_keys and all(os.environ[key] == val for key, val in fixed_env.items()),
            "unscreened guest environment refused")
    now_ns = time.monotonic_ns()
    deadline = ticket["outer_deadline_monotonic_ns"]
    require(type(deadline) is int and now_ns < deadline <= now_ns + 180_000_000_000
            and os.environ.get("QA_OUTER_DEADLINE_MONOTONIC_NS") == str(deadline),
            "shared absolute capsule deadline refused")
    out = EVIDENCE_ROOT.lstat()
    require(stat.S_ISDIR(out.st_mode) and out.st_uid == os.getuid() and stat.S_IMODE(out.st_mode) == 0o700,
            "private capsule evidence required")
    guest = _read_immutable(EVIDENCE_ROOT / "capsule-guest.json", 32768)
    guest_mode = (EVIDENCE_ROOT / "capsule-guest.json").lstat()
    require(stat.S_IMODE(guest_mode.st_mode) == 0o600 and guest_mode.st_uid == os.getuid()
            and sha256(guest) == ticket["guest_receipt_sha256"], "guest receipt bytes mismatch")
    raw_contract = _read_immutable(CONTRACT_PATH, 8 << 20)
    outer = validate_contract(raw_contract, ticket["contract_sha256"],
                              os.environ.get("QA_SOURCE_SHA"), os.environ.get("QA_SOURCE_TREE"))
    require(outer["files"][MODULE_ROOT + "launch.py"]["sha256"] == ticket["launcher_sha256"],
            "launcher source identity mismatch")
    observation = strict_json(guest, 32768)
    require(type(observation) is dict and observation.get("format") == FORMAT and
            observation.get("run_id") == ticket["run_id"] and
            observation.get("contract_sha256") == ticket["contract_sha256"] and
            all(observation.get(key) == outer[key] for key in ("source_sha", "source_tree", "image")) and
            observation.get("network") == "none" and observation.get("interfaces") == ["lo"] and
            all(observation.get(key) is True for key in ("nonroot", "two_private_mounts", "no_new_privileges",
                "seccomp", "checked_provision_source")), "same-capsule guest receipt refused")
    return outer, ticket


def _run_checked_capsule():
    require(CAPSULE_ENTRYPOINT_ENABLED, "scoped entrypoint disabled")
    outer, ticket = _checked_launch_context()
    launcher = _checked_module("launch", outer)
    snap = launcher.immutable_snapshot(FIXTURE_ROOT)
    require(launcher.verify_stage(FIXTURE_ROOT, ticket["contract_sha256"], ticket["launcher_sha256"]) == outer
            and launcher.immutable_snapshot(FIXTURE_ROOT) == snap, "immutable staged contract changed")
    lifecycle = _checked_module("lifecycle_contract", outer)
    inventory = _pinned_bytes(RUNTIME_INVENTORY, outer, 2 << 20)
    _pinned_bytes(DEPENDENCY_REVIEW, outer, 2 << 20)
    lifecycle.verify_runtime_files(FIXTURE_ROOT, outer, inventory)
    manifest_raw = _pinned_bytes(SOURCE_MANIFEST, outer, 2 << 20)
    pins = strict_json(manifest_raw)["sha256"]
    require(type(pins) is dict and len(pins) == 24, "fixed renderer source inventory mismatch")
    sources = {path: _pinned_bytes("source/" + path, outer, 2 << 20) for path in pins}
    artifact = validate_artifact(_pinned_bytes(BASE_ARTIFACT, outer, 512 << 10), manifest_raw,
                                 outer["files"][BASE_ARTIFACT]["sha256"], sources)
    bootstrap = _checked_module("bootstrap", outer)
    seal = _checked_module("seal", outer)
    receipt = _checked_module("receipt", outer)
    runner = _checked_module("runner", outer)
    require(runner.MARKER == OUTER_TEST_MARKER and time.monotonic_ns() < ticket["outer_deadline_monotonic_ns"],
            "fixed runner proof or deadline mismatch")
    require(sha256(_read_immutable(EVIDENCE_ROOT / "capsule-guest.json", 32768)) == ticket["guest_receipt_sha256"],
            "guest receipt changed before fixed run")
    runner.run_same_capsule(outer, artifact, bootstrap, lifecycle, sys.modules[__name__], seal,
                            receipt_verifier=receipt, run_id=ticket["run_id"],
                            outer_end=ticket["outer_deadline_monotonic_ns"] / 1_000_000_000)
    require(sha256(_read_immutable(EVIDENCE_ROOT / "capsule-guest.json", 32768)) == ticket["guest_receipt_sha256"]
            and time.monotonic_ns() < ticket["outer_deadline_monotonic_ns"], "capsule binding changed at completion")


def main() -> int:
    if not CAPSULE_ENTRYPOINT_ENABLED:
        print("REFUSED: scoped capsule entrypoint is unqualified and disabled", file=sys.stderr)
        return 2
    try:
        _run_checked_capsule()
    except BaseException:
        # Never expose a traceback, raw output, SQL, credentials, arguments or
        # payloads. Private redacted runner evidence records terminal failures.
        print("REFUSED: checked same-capsule provisioning did not complete", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
