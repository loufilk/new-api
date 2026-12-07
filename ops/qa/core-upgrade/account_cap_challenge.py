#!/usr/bin/env python3
"""Real HTTP two-Key admission challenge in the owned coreupgrade fixture."""
import argparse
import asyncio
import hashlib
import json
import os
import pathlib
import re
import secrets
import subprocess
import time
import uuid

from aiohttp import ClientSession, ClientTimeout
from harness import observe_chat_frame, read_chat_stream
from preflight import verify_build
from query_mode_evidence import capture_mode, configured_mode, verify_mode
from price_oracle import expected_quota, load_contract
from reconcile import REQUEST, check_owner, read_rows, strict_json, valid_id, wallet_operations

DSN = "postgres://qa@127.0.0.1:56561/coreupgrade?sslmode=disable"
GATEWAY = "http://127.0.0.1:56563"
MOCK = "http://127.0.0.1:56564"
PRICING = "SELECT row_to_json(t) FROM (SELECT key,value FROM options WHERE key IN ('ModelRatio','CompletionRatio','GroupRatio','GroupGroupRatio','ModelPrice','billing_setting.billing_mode') ORDER BY key)t"
SNAPSHOT = """SELECT json_build_object(
 'user',(SELECT row_to_json(t) FROM (SELECT id,quota,quota_paid,quota_bonus,quota_reward,used_quota FROM users WHERE id=5301)t),
 'tokens',(SELECT json_agg(t) FROM (SELECT id,user_id,remain_quota,used_quota,status,unlimited_quota FROM tokens WHERE id IN(5401,5403) ORDER BY id)t),
 'owners',coalesce((SELECT json_agg(t) FROM (SELECT request_id,user_id,token_id,source,state,actual_quota,pre_consumed,source_held,token_held,paid,bonus,reward,next_retry_at,settlement_log_retry_at FROM billing_finalizations WHERE user_id=5301 ORDER BY request_id)t),'[]'),
 'ledger',coalesce((SELECT json_agg(t) FROM (SELECT l.id AS ledger_id,l.operation_id,o.idempotency_key,l.request_id,l.user_id,l.account,l.delta,o.operation,l.reference_type,l.reference_id,l.reason FROM balance_ledger l LEFT JOIN balance_ledger_operations o ON o.id=l.operation_id WHERE l.user_id=5301 ORDER BY l.id)t),'[]'),
 'operations',coalesce((SELECT json_agg(t) FROM (SELECT id,idempotency_key,user_id,operation,total_before,total_after FROM balance_ledger_operations WHERE user_id=5301 ORDER BY id)t),'[]'),
 'logs',coalesce((SELECT json_agg(t) FROM (SELECT id,request_id,upstream_request_id,user_id,token_id,quota,type,prompt_tokens,completion_tokens,model_name,"group",other FROM logs WHERE user_id=5301 ORDER BY id)t),'[]'))"""
EPOCH = """SELECT json_build_object('system_identifier',c.system_identifier::text,
 'database_oid',d.oid::bigint,'owner_oid',n.nspowner::bigint,'login_oid',e.login_oid::bigint,
 'phase',e.phase,'generation',e.generation,'candidate_sha256',e.candidate_sha256,
 'retired_login_oids',e.retired_login_ids::jsonb)
FROM pg_control_system() c CROSS JOIN pg_database d CROSS JOIN pg_namespace n
CROSS JOIN newapi_account_admission_control_v1.writer_epoch e
WHERE d.datname=current_database() AND n.nspname='newapi_account_admission_control_v1' AND e.singleton"""


def require(value, message):
    if not value:
        raise ValueError(message)


def digest_file(path):
    with pathlib.Path(path).open("rb") as source:
        return hashlib.file_digest(source, "sha256").hexdigest()


def verify_challenge(directory, expected_revision=None, expected_binary_sha256=None, expected_query_mode=None):
    """Recompute from raw SQL/HTTP/upstream evidence; never trust result.json."""
    directory = pathlib.Path(directory)
    problems = []
    try:
        context = strict_json((directory / "context.json").read_text())
        snapshots = strict_json((directory / "snapshots.json").read_text())
        http = read_rows(directory, "http.jsonl")
        mock = read_rows(directory, "mock.jsonl")
        policies = read_rows(directory, "policies.jsonl")
        upstream = read_rows(directory, "upstream.jsonl")
        epoch_before = strict_json((directory / "epoch-before.json").read_text())
        epoch_after = strict_json((directory / "epoch-after.json").read_text())
        contract = load_contract(directory)
        require(context["schema"] == 1 and re.fullmatch(r"[0-9a-f]{40}", context["source_sha"]), "invalid challenge provenance")
        require(re.fullmatch(r"[0-9a-f]{64}", context["binary_sha256"]) and context["binary_sha256"] == context["gateway_exe_sha256"] == context["manifest"]["candidate_sha256"], "candidate, actual process and epoch disagree")
        verify_build(context["go_build_metadata"], context["source_sha"])
        if expected_revision is not None:
            require(context["source_sha"] == expected_revision, "challenge source differs from qualified candidate")
        if expected_binary_sha256 is not None:
            require(context["binary_sha256"] == expected_binary_sha256, "challenge executable differs from qualified candidate")
        if expected_query_mode is not None:
            proof = context.get("native_query_mode")
            if proof is None and expected_query_mode == "simple":
                # Historical challenges predate this opt-in transport mode.
                pass
            else:
                require(type(proof) is dict, "missing actual challenge native query mode")
                require(type(context.get("gateway_pid")) is int and context["gateway_pid"] > 0
                        and proof.get("pid") == context["gateway_pid"], "challenge query-mode witness belongs to another gateway")
                startup = (directory / "gateway-query-mode-startup.log").read_bytes()
                verify_mode(proof, expected_query_mode, context["binary_sha256"], startup,
                            expected_role="gateway", expected_pid=context["gateway_pid"], startup_log_is_fragment=True)
        manifest = context["manifest"]
        identity = context["runtime_identity"]
        expected_identity = {"database": "coreupgrade", "server_address": "127.0.0.1", "port": 56561, "version": "180006", "fsync": "on", "full_page_writes": "on", "synchronous_commit": "on",
                             "system_identifier": manifest["system_identifier"], "database_oid": manifest["database_oid"]}
        require(identity == expected_identity and type(identity["database_oid"]) is int and identity["database_oid"] > 0 and re.fullmatch(r"[1-9][0-9]{0,19}", identity["system_identifier"]), "challenge database identity or durability mismatch")
        require(manifest["version"] == "ordinary-wallet-v1" and manifest["allowed_upstream_origins"] == [MOCK], "challenge manifest scope mismatch")
        expected_epoch = {key: manifest[key] for key in ("system_identifier", "database_oid", "owner_oid", "login_oid", "generation", "candidate_sha256", "retired_login_oids")}
        require(epoch_before == epoch_after == {**expected_epoch, "phase": "qualified"}, "actual writer epoch changed or differs from manifest")
        require(len(policies) == 3 and [r["stage"] for r in policies] == ["original", "limited", "restored"], "missing policy transition evidence")
        original, limited, restored = [r["value"] for r in policies]
        require(original["user_id"] == 5301 and original["enabled"] is True and original["max_pending"] == 768 and original["max_reserved_quota"] == 100000000, "unexpected original finite policy")
        require(limited == {**original, "max_pending": 1, "revision": original["revision"] + 1}, "cap challenge did not limit the same account")
        require(restored == {**original, "revision": original["revision"] + 2}, "original cap was not restored with a new revision")
        require(len(http) == 3 and [r["name"] for r in http] == ["first_stream", "second_key_refused", "second_key_after_release"], "missing HTTP sequence")
        first, refused, second = http
        ids = [r["request_id"] for r in http]
        require(all(valid_id(rid, REQUEST) for rid in ids) and len(set(ids)) == 3, "missing or repeated original request IDs")
        require(first["token_id"] == 5401 and refused["token_id"] == second["token_id"] == 5403, "challenge did not use two different Keys")
        require(first["status"] == second["status"] == 200 and first["terminal"] is True and second["terminal"] is True, "accepted requests did not complete")
        require(refused["status"] == 429 and refused["body"]["error"]["code"] == "billing_account_admission_limit", "missing verified account cap refusal")
        require(len(mock) == 4 and [r["stage"] for r in mock] == ["before", "held_before_refusal", "held_after_refusal", "final"], "missing upstream observations")
        states = [r["value"] for r in mock]
        for state in states:
            require(state["kind"] == "coreqa-mock-v1" and state["pid"] == context["mock_pid"], "unbound upstream process")
            require(all(type(state[k]) is int and state[k] >= 0 for k in ("received", "accepted", "active")), "invalid upstream counters")
        before_mock, held_mock, rejected_mock, final_mock = states
        require(before_mock["active"] == final_mock["active"] == 0 and held_mock["active"] == rejected_mock["active"] == 1, "cap was not challenged while the first stream was active")
        for key in ("received", "accepted"):
            require(held_mock[key] == rejected_mock[key] == before_mock[key] + 1 and final_mock[key] == before_mock[key] + 2, "refused call dispatched or successful call duplicated")
        before = snapshots["before"]
        held = snapshots["held_before_refusal"]
        rejected = snapshots["held_after_refusal"]
        released = snapshots["after_first_settle"]
        final = snapshots["final"]
        for name, primary in (("owners", "request_id"), ("ledger", "ledger_id"), ("operations", "id"), ("logs", "id")):
            prior = {r[primary]: r for r in before[name]}
            require(len(prior) == len(before[name]), "duplicate original " + name)
            for snapshot in (held, rejected, released, final):
                current = {r[primary]: r for r in snapshot[name]}
                require(len(current) == len(snapshot[name]) and all(current.get(key) == value for key, value in prior.items()), "original history changed in " + name)
        for key in ("user", "tokens", "owners", "ledger", "operations"):
            require(held[key] == rejected[key], "refusal changed " + key)
        active = [r for r in held["owners"] if r["state"] not in ("settled", "refunded")]
        require(len(active) == 1 and active[0]["request_id"] == first["request_id"] and active[0]["state"] == "held_v2" and active[0]["token_id"] == 5401 and active[0]["source_held"] > 0, "first Key did not occupy the durable account hold")
        require(not any(r["request_id"] == refused["request_id"] for r in final["owners"] + final["ledger"]), "refused request left a financial owner or ledger row")
        require(not any(r["request_id"] == refused["request_id"] and r["type"] == 2 for r in final["logs"]), "refused request acquired a consume log")
        require(len(upstream) == 2 and {r["fixture_id"] for r in upstream} == {first["fixture_id"], second["fixture_id"]}, "unexplained upstream call")
        require(len({r["upstream_attempt_id"] for r in upstream}) == 2, "upstream attempts were not independently identified")
        released_owners = [r for r in released["owners"] if r["request_id"] == first["request_id"]]
        require(len(released_owners) == 1 and released_owners[0]["state"] == "settled" and not any(r["state"] not in ("settled", "refunded") for r in released["owners"]), "first capacity was not released before the next request")
        require(not any(r["request_id"] == second["request_id"] for r in released["owners"]), "successful second-Key owner predates released capacity")
        require(not any(r["request_id"] == refused["request_id"] for r in released["owners"] + released["ledger"]), "refusal acquired residue before capacity release")
        before_second_key = [r for r in before["tokens"] if r["id"] == 5403]
        released_second_key = [r for r in released["tokens"] if r["id"] == 5403]
        require(len(before_second_key) == 1 and before_second_key == released_second_key, "second Key was charged before capacity release")
        old_owners = {r["request_id"] for r in before["owners"]}
        require(len({r["request_id"] for r in final["owners"]}) == len(final["owners"]) and {r["request_id"] for r in final["owners"]} - old_owners == {first["request_id"], second["request_id"]}, "unexpected or duplicate financial owner")
        old_lines = {r["ledger_id"] for r in before["ledger"]}
        new_lines = [r for r in final["ledger"] if r["ledger_id"] not in old_lines]
        require(all(r["request_id"] in (first["request_id"], second["request_id"]) for r in new_lines), "unexpected new ledger entry")
        old_operations = {r["id"] for r in before["operations"]}
        require({r["id"] for r in final["operations"]} - old_operations == {r["operation_id"] for r in new_lines}, "unexplained financial operation")
        old_logs = {r["id"] for r in before["logs"]}
        new_logs = [r for r in final["logs"] if r["id"] not in old_logs]
        require(len(new_logs) == 2 and {r["request_id"] for r in new_logs} == {first["request_id"], second["request_id"]} and all(r["type"] == 2 for r in new_logs), "unexpected new usage logs")
        total = 0
        quota_by_key = {}
        for row in (first, second):
            rid, token = row["request_id"], row["token_id"]
            owners = [r for r in final["owners"] if r["request_id"] == rid]
            logs = [r for r in final["logs"] if r["request_id"] == rid and r["type"] == 2]
            calls = [r for r in upstream if r["fixture_id"] == row["fixture_id"]]
            require(len(owners) == len(logs) == len(calls) == 1, "accepted request lacks unique owner, log or upstream call")
            owner, log, call = owners[0], logs[0], calls[0]
            require(check_owner(owner, 5301, token) and owner["state"] == "settled", "accepted owner did not settle with the original identity")
            quota = expected_quota(contract, call, log)
            require(owner["actual_quota"] == log["quota"] == quota and log["token_id"] == token and log["user_id"] == 5301, "accepted request charge mismatch")
            require(call["terminal"] is True and call["upstream_attempt_id"] == row["upstream_attempt_id"] == log["upstream_request_id"], "upstream completion was not tied to the original request")
            trace = strict_json(log["other"]).get("admin_info", {}).get("account_admission")
            require(trace == {"version": "ordinary-wallet-v1", "policy_revision": limited["revision"], "writer_generation": manifest["generation"], "upstream_origin": MOCK, "response_received": True}, "actual consume admission trace differs from the limited policy or epoch")
            lines = [r for r in final["ledger"] if r["request_id"] == rid]
            require(wallet_operations(lines, rid, 5301, owner["source_held"], quota, False), "accepted request signed ledger operations mismatch")
            require(len({r["operation_id"] for r in lines}) == len(lines), "duplicate money operation")
            operations = {r["id"]: r for r in final["operations"]}
            for line in lines:
                operation = operations[line["operation_id"]]
                require(operation["idempotency_key"] == line["idempotency_key"] and operation["user_id"] == 5301 and operation["operation"] == line["operation"] and operation["total_after"] - operation["total_before"] == line["delta"], "financial operation header differs from its original ledger line")
            total += quota
            quota_by_key[token] = quota
        for field in ("quota", "quota_paid"):
            require(before["user"][field] - final["user"][field] == total, "wallet conservation failed")
        for field in ("quota_bonus", "quota_reward"):
            require(before["user"][field] == final["user"][field] == 0, "unexpected funding account")
        original_tokens = {r["id"]: r for r in before["tokens"]}
        require(set(original_tokens) == {5401, 5403} and len(before["tokens"]) == len(final["tokens"]) == 2 and {r["id"] for r in final["tokens"]} == set(original_tokens), "missing original Key identities")
        for token in final["tokens"]:
            original_token = original_tokens[token["id"]]
            require(token["user_id"] == 5301 and original_token["remain_quota"] - token["remain_quota"] == quota_by_key[token["id"]] and token["used_quota"] - original_token["used_quota"] == quota_by_key[token["id"]], "Key conservation failed")
        require(not any(r["state"] not in ("settled", "refunded") or r["next_retry_at"] or r["settlement_log_retry_at"] for r in final["owners"]), "challenge left an unresolved owner")
    except (OSError, ValueError, TypeError, KeyError, IndexError, SystemExit) as exc:
        problems.append(str(exc))
    return problems


class Challenge:
    def __init__(self, args):
        self.args = args
        self.output = pathlib.Path(args.output)
        require(os.environ.get("QA_RUN_AUTHORIZED") == "yes" and os.environ.get("SQL_DSN") == DSN, "challenge requires the explicitly owned loopback fixture")
        require(self.output.is_absolute() and not self.output.exists(), "new absolute challenge evidence path required")
        self.output.mkdir(mode=0o700)
        self.psql = pathlib.Path(os.environ["QA_RUNTIME"]) / "pg18/usr/lib/postgresql/18/bin/psql"
        self.fixture = strict_json(pathlib.Path(args.fixture).read_text())
        require(self.fixture.get("synthetic_only") is True and self.fixture.get("base_url") == GATEWAY and self.fixture["keys"]["hot"]["user_id"] == 5301 and self.fixture["keys"]["hot"]["token_id"] == 5401, "unknown synthetic fixture")
        self.manifest = strict_json(pathlib.Path(args.config).read_text())
        self.upstream_path = pathlib.Path(args.upstream_log)
        require(self.upstream_path.is_absolute(), "absolute owned upstream log required")
        self.upstream_offset = len(self.upstream_path.read_text().splitlines())
        self.snapshots = {}
        self.http = []
        self.run_id = uuid.uuid4().hex[:12]

    def sql(self, statement):
        result = subprocess.run([str(self.psql), DSN, "-XqAt", "-v", "ON_ERROR_STOP=1"], input=statement, text=True, capture_output=True, check=True, timeout=10,
                                env={**os.environ, "PGOPTIONS": "-c statement_timeout=8000 -c lock_timeout=1500"})
        return result.stdout.strip()

    def record(self, name, value):
        with (self.output / name).open("a") as target:
            target.write(json.dumps(value, allow_nan=False) + "\n")

    def snapshot(self, stage):
        self.snapshots[stage] = strict_json(self.sql(SNAPSHOT))
        (self.output / "snapshots.json").write_text(json.dumps(self.snapshots, indent=2))

    def policy(self, stage):
        row = strict_json(self.sql("SELECT row_to_json(p) FROM public.billing_account_admission_policies p WHERE user_id=5301"))
        self.record("policies.jsonl", {"stage": stage, "value": row})
        return row

    async def mock(self, client, stage):
        async with client.get(MOCK + "/state", allow_redirects=False) as response:
            require(response.status == 200, "mock state unavailable")
            value = strict_json(await response.read())
        require(value["kind"] == "coreqa-mock-v1" and value["pid"] == self.args.mock_pid, "foreign mock process")
        self.record("mock.jsonl", {"stage": stage, "value": value})
        return value

    async def settled(self, request_id):
        require(valid_id(request_id, REQUEST), "invalid original request ID")
        deadline = time.monotonic() + 30
        while time.monotonic() < deadline:
            value = self.sql("SELECT EXISTS(SELECT 1 FROM billing_finalizations b WHERE b.request_id='" + request_id + "' AND b.state='settled' AND b.next_retry_at=0 AND b.settlement_log_retry_at=0 AND EXISTS(SELECT 1 FROM logs l WHERE l.request_id=b.request_id AND l.type=2))")
            if value == "t":
                return
            await asyncio.sleep(.1)
        raise ValueError("accepted request did not settle and log")

    async def run(self):
        binary = pathlib.Path(os.environ["QA_BINARY"])
        build = subprocess.check_output(["go", "version", "-m", str(binary)], text=True)
        revision = os.environ["QA_BINARY_REVISION"]
        verify_build(build, revision)
        binary_sha = digest_file(binary)
        process_sha = digest_file(f"/proc/{self.args.gateway_pid}/exe")
        require(binary_sha == process_sha == self.manifest["candidate_sha256"], "actual gateway and epoch do not match candidate binary")
        identity = strict_json(self.sql("SELECT json_build_object('database',current_database(),'server_address',host(inet_server_addr()),'port',inet_server_port(),'version',current_setting('server_version_num'),'fsync',current_setting('fsync'),'full_page_writes',current_setting('full_page_writes'),'synchronous_commit',current_setting('synchronous_commit'),'system_identifier',c.system_identifier::text,'database_oid',d.oid::bigint) FROM pg_control_system() c CROSS JOIN pg_database d WHERE d.datname=current_database()"))
        require(identity["database"] == "coreupgrade" and identity["server_address"] == "127.0.0.1" and identity["port"] == 56561 and identity["version"] == "180006", "foreign database")
        context = {"schema": 1, "source_sha": revision, "binary_sha256": binary_sha, "gateway_exe_sha256": process_sha, "go_build_metadata": build,
                   "gateway_pid": self.args.gateway_pid, "mock_pid": self.args.mock_pid, "manifest": self.manifest, "runtime_identity": identity,
                   "challenge_script_sha256": digest_file(__file__)}
        mode = configured_mode()
        if self.args.gateway_log:
            proof = capture_mode(self.args.gateway_pid, mode, self.args.gateway_log, "gateway", self.args.gateway_log_start_offset)
            # Save the exact observed prefix/segment, independently of the
            # context summary and later appends to the live gateway log.
            startup = pathlib.Path(self.args.gateway_log).read_bytes()[proof["log_start_offset"]:proof["log_end_offset"]]
            verify_mode(proof, mode, binary_sha, startup, expected_role="gateway",
                        expected_pid=self.args.gateway_pid, startup_log_is_fragment=True)
            (self.output / "gateway-query-mode-startup.log").write_bytes(startup)
            context["native_query_mode"] = proof
        elif mode != "simple":
            raise ValueError("native plan reuse challenge requires the actual gateway startup log")
        (self.output / "context.json").write_text(json.dumps(context, indent=2))
        (self.output / "epoch-before.json").write_text(self.sql(EPOCH) + "\n")
        (self.output / "fixture-contract.json").write_bytes(pathlib.Path(self.args.fixture).with_name("fixture-contract.json").read_bytes())
        (self.output / "pricing-options-before.jsonl").write_text(self.sql(PRICING) + "\n")
        original = self.policy("original")
        require(original["enabled"] is True and original["max_pending"] == 768 and original["max_reserved_quota"] == 100000000 and type(original["revision"]) is int and original["revision"] > 0, "finite original cap required")
        require(self.sql("SELECT NOT EXISTS(SELECT 1 FROM tokens WHERE id=5403) AND NOT EXISTS(SELECT 1 FROM billing_finalizations WHERE state NOT IN('settled','refunded') OR next_retry_at<>0 OR settlement_log_retry_at<>0)") == "t", "challenge requires a new second Key and no outstanding owners")
        second_key = secrets.token_hex(32)
        # Generated hex is passed on stdin, never a command argument or artifact.
        self.sql("INSERT INTO tokens SELECT (jsonb_populate_record(NULL::tokens,to_jsonb(t)||jsonb_build_object('id',5403,'key','" + second_key + "','name','coreqa_cap_second','remain_quota',1000000000,'used_quota',0))).* FROM tokens t WHERE id=5401 AND user_id=5301")
        self.snapshot("before")
        changed = self.sql("BEGIN; SELECT id FROM users WHERE id=5301 FOR UPDATE; UPDATE public.billing_account_admission_policies SET max_pending=1,revision=revision+1 WHERE user_id=5301 AND revision=" + str(original["revision"]) + " RETURNING revision; COMMIT;")
        require(changed.splitlines() == ["5301", str(original["revision"] + 1)], "policy revision changed unexpectedly")
        self.policy("limited")
        async with ClientSession(timeout=ClientTimeout(total=180), trust_env=False) as client:
            require((await self.mock(client, "before"))["active"] == 0, "upstream was already active")
            first_id = f"coreqa:{self.run_id}:hot:long:0"
            first_payload = {"model": "gpt-4o-mini", "messages": [{"role": "user", "content": first_id}], "max_tokens": 16, "stream": True, "stream_options": {"include_usage": True}}
            began = time.perf_counter()
            async with client.post(GATEWAY + "/v1/chat/completions", json=first_payload, headers={"Authorization": "Bearer " + self.fixture["keys"]["hot"]["key"]}, allow_redirects=False) as first_response:
                first = {"name": "first_stream", "token_id": 5401, "fixture_id": first_id, "status": first_response.status, "request_id": first_response.headers.get("X-Oneapi-Request-Id")}
                self.record("http-progress.jsonl", first)
                require(first_response.status == 200, "first Key did not enter native stream")
                self.snapshot("held_before_refusal")
                require((await self.mock(client, "held_before_refusal"))["active"] == 1, "first stream was not active at the cap boundary")
                second_id = f"coreqa:{self.run_id}:hot:short:1"
                second_payload = {"model": "gpt-4o-mini", "messages": [{"role": "user", "content": second_id}], "max_tokens": 16, "stream": False}
                async with client.post(GATEWAY + "/v1/chat/completions", json=second_payload, headers={"Authorization": "Bearer sk-" + second_key}, allow_redirects=False) as refusal:
                    refused = {"name": "second_key_refused", "token_id": 5403, "fixture_id": second_id, "status": refusal.status, "request_id": refusal.headers.get("X-Oneapi-Request-Id"), "body": strict_json(await refusal.read())}
                self.record("http-progress.jsonl", refused)
                self.snapshot("held_after_refusal")
                await self.mock(client, "held_after_refusal")
                first["terminal"] = await read_chat_stream(first_response, first, began)
                first["duration_ms"] = (time.perf_counter() - began) * 1000
            self.record("http.jsonl", first)
            self.record("http.jsonl", refused)
            await self.settled(first["request_id"])
            require(refused["status"] == 429 and refused["body"].get("error", {}).get("code") == "billing_account_admission_limit", "second Key was not refused by account admission")
            self.snapshot("after_first_settle")
            second_id = f"coreqa:{self.run_id}:hot:short:2"
            second_payload["messages"][0]["content"] = second_id
            began = time.perf_counter()
            async with client.post(GATEWAY + "/v1/chat/completions", json=second_payload, headers={"Authorization": "Bearer sk-" + second_key}, allow_redirects=False) as response:
                second = {"name": "second_key_after_release", "token_id": 5403, "fixture_id": second_id, "status": response.status, "request_id": response.headers.get("X-Oneapi-Request-Id")}
                require(response.status == 200, "second Key did not recover released capacity")
                second["terminal"] = observe_chat_frame(second, strict_json(await response.read()), began, "message")
            self.record("http.jsonl", second)
            await self.settled(second["request_id"])
            await self.mock(client, "final")
        restored = self.sql("BEGIN; SELECT id FROM users WHERE id=5301 FOR UPDATE; UPDATE public.billing_account_admission_policies SET max_pending=768,revision=revision+1 WHERE user_id=5301 AND revision=" + str(original["revision"] + 1) + " RETURNING revision; COMMIT;")
        require(restored.splitlines() == ["5301", str(original["revision"] + 2)], "policy restoration lost its revision")
        self.policy("restored")
        self.snapshot("final")
        (self.output / "epoch-after.json").write_text(self.sql(EPOCH) + "\n")
        (self.output / "pricing-options-after.jsonl").write_text(self.sql(PRICING) + "\n")
        new_upstream = self.upstream_path.read_text().splitlines()[self.upstream_offset:]
        (self.output / "upstream.jsonl").write_text("\n".join(new_upstream) + "\n")
        findings = verify_challenge(self.output, revision, binary_sha, mode)
        report = {"passed": not findings, "findings": findings, "source_sha": revision, "binary_sha256": binary_sha}
        (self.output / "result.json").write_text(json.dumps(report, indent=2))
        require(not findings, "; ".join(findings))
        print(json.dumps(report), flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--verify", action="store_true")
    parser.add_argument("--output", required=True)
    parser.add_argument("--expected-revision")
    parser.add_argument("--expected-binary-sha256")
    parser.add_argument("--expected-query-mode", choices=("simple", "pgx-cache-v1"))
    parser.add_argument("--fixture")
    parser.add_argument("--config")
    parser.add_argument("--upstream-log")
    parser.add_argument("--gateway-pid", type=int)
    parser.add_argument("--gateway-log")
    parser.add_argument("--gateway-log-start-offset", type=int, default=0)
    parser.add_argument("--mock-pid", type=int)
    args = parser.parse_args()
    if args.verify:
        findings = verify_challenge(args.output, args.expected_revision, args.expected_binary_sha256, args.expected_query_mode)
        print(json.dumps({"passed": not findings, "findings": findings}))
        return bool(findings)
    require(all((args.fixture, args.config, args.upstream_log, args.gateway_pid, args.mock_pid)), "actual fixture, manifest, upstream log and process IDs required")
    asyncio.run(Challenge(args).run())
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
