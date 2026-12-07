"""Reconcile per-request admission witnesses against captured database state."""
import re

from reconcile import integer, read_rows, strict_json


def admission_findings(root, provenance):
    config = strict_json((root / "admission-runtime.json").read_text())
    before = strict_json((root / "admission-before.json").read_text())
    after = strict_json((root / "admission-after.json").read_text())
    if any(type(value) is not dict for value in (config, before, after)):
        raise ValueError("account admission evidence must contain objects")
    findings = []
    if before != after:
        findings.append("account admission database policy or epoch changed during the campaign")
    binary = provenance["binaries"]["QA_BINARY"]["sha256"]
    if (config.get("version") != "ordinary-wallet-v1" or config.get("candidate_sha256") != binary
            or config.get("allowed_upstream_origins") != ["http://127.0.0.1:56564"]
            or not isinstance(config.get("system_identifier"), str)
            or not re.fullmatch(r"[1-9][0-9]{0,19}", config.get("system_identifier", ""))
            or not integer(config.get("generation"), 1, 2**63-1)
            or any(not integer(config.get(key), 1, 2**32-1) for key in ("database_oid", "login_oid", "owner_oid"))):
        findings.append("account admission manifest does not bind the actual candidate and owned upstream")
    expected_policies = [
        {"user_id": 5301, "enabled": True, "max_pending": 768, "max_reserved_quota": 100000000, "revision": 1},
        {"user_id": 5302, "enabled": True, "max_pending": 64, "max_reserved_quota": 10000000, "revision": 1},
    ]
    if (type(before.get("policies")) is not list or before["policies"] != expected_policies
            or any(type(p.get("enabled")) is not bool or
                   any(type(p.get(k)) is not int for k in ("user_id", "max_pending", "max_reserved_quota", "revision"))
                   for p in before.get("policies", []))):
        findings.append("captured account policies differ from the bounded hot/control campaign")
    epoch, runtime = before.get("epoch", {}), before.get("runtime", {})
    if type(epoch) is not dict or type(runtime) is not dict:
        raise ValueError("invalid captured admission epoch or runtime role")
    if (before.get("system_identifier") != config.get("system_identifier")
            or before.get("database_oid") != config.get("database_oid")
            or not integer(before.get("database_oid"), 1, 2**32-1)
            or epoch.get("singleton") is not True or epoch.get("phase") != "qualified"
            or not integer(epoch.get("generation"), 1, 2**63-1)
            or epoch.get("generation") != config.get("generation")
            or epoch.get("login_oid") != config.get("login_oid")
            or epoch.get("owner_oid") != config.get("owner_oid")
            or any(not integer(epoch.get(key), 1, 2**32-1) for key in ("login_oid", "owner_oid"))
            or epoch.get("candidate_sha256") != binary
            or strict_json(epoch.get("retired_login_ids", "null")) != config.get("retired_login_oids")):
        findings.append("captured database writer epoch differs from the executable-bound admission manifest")
    unsafe = ("rolsuper", "rolcreatedb", "rolcreaterole", "rolbypassrls", "rolreplication")
    retired = before.get("retired", [])
    if (runtime.get("oid") != config.get("login_oid") or not integer(runtime.get("oid"), 1, 2**32-1)
            or runtime.get("rolcanlogin") is not True
            or runtime.get("rolinherit") is not False or any(runtime.get(key) is not False for key in unsafe)
            or type(retired) is not list or not retired or [r.get("oid") for r in retired] != config.get("retired_login_oids")
            or any(not integer(r.get("oid"), 1, 2**32-1) or r.get("rolcanlogin") is not False
                   or any(r.get(key) is not False for key in unsafe) for r in retired)):
        findings.append("captured runtime and retired writer roles do not match the isolated handoff")
    policies = {p["user_id"]: p for p in expected_policies}
    consumed = 0
    for row in read_rows(root, "usage.jsonl"):
        if row.get("type") != 2:
            continue
        consumed += 1
        metadata = strict_json(row["other"])
        if type(metadata) is not dict or type(metadata.get("admin_info")) is not dict:
            findings.append("a consume log has invalid admission metadata")
            break
        admin = metadata.get("admin_info", {})
        reservation, trace = admin.get("output_reservation", {}), admin.get("account_admission", {})
        if type(reservation) is not dict or type(trace) is not dict:
            findings.append("a consume log has invalid admission metadata")
            break
        if reservation.get("mode") != "enforce" or reservation.get("status") != "reserved":
            findings.append("a consume log lacks enforced final-wire reservation evidence")
            break
        policy = policies.get(row.get("user_id"))
        if (policy is None or trace.get("version") != "ordinary-wallet-v1"
                or type(trace.get("policy_revision")) is not int or trace["policy_revision"] != policy["revision"]
                or type(trace.get("writer_generation")) is not int or trace["writer_generation"] != epoch.get("generation")
                or trace.get("upstream_origin") != "http://127.0.0.1:56564" or trace.get("response_received") is not True):
            findings.append("a consume log lacks its original checked account-admission HTTP witness")
            break
    if consumed == 0:
        findings.append("no consume logs establish actual account-admission use")
    return findings
