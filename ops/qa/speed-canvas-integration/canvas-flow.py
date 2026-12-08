#!/usr/bin/env python3
"""Real Canvas/NewAPI protocol and wallet checks in the owned local supervisor.

Only the model provider is synthetic. Login, authorization, exchange, Canvas
sessions, relay, token management and accounting use the running applications.
Raw credentials, authorization codes and response bodies stay in memory.
"""

import argparse
import hashlib
import http.cookiejar
import json
import re
import subprocess
import sys
import time
import traceback
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path


QA = Path(__file__).resolve().parent
REPO = QA.parents[2]
PSQL = REPO.parent / "runtime/postgresql-18.6/bin/psql"
STATE_ROOT = Path("/workspace/scratch/7d6b6c3a08e2/runtime")
CANVAS_COMMIT = "f45b663b691dec819b32b8b990b51386fac42f18"


class CheckFailure(Exception):
    pass


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *_args, **_kwargs):
        return None


class LocalBrowserCookies(http.cookiejar.DefaultCookiePolicy):
    """Match browsers' secure-cookie exception for the exact localhost fixture."""

    def return_ok_secure(self, cookie, request):
        parsed = urllib.parse.urlsplit(request.full_url)
        if parsed.scheme == "http" and parsed.hostname == "localhost":
            return True
        return super().return_ok_secure(cookie, request)


class Client:
    def __init__(self, main_url, canvas_url):
        self.origins = {main_url, canvas_url}
        self.cookies = http.cookiejar.CookieJar(policy=LocalBrowserCookies())
        self.opener = urllib.request.build_opener(
            urllib.request.ProxyHandler({}),
            urllib.request.HTTPCookieProcessor(self.cookies), NoRedirect(),
        )

    def request(self, url, method="GET", body=None, headers=None):
        parsed = urllib.parse.urlsplit(url)
        if f"{parsed.scheme}://{parsed.netloc}" not in self.origins:
            raise CheckFailure("HTTP target escaped the owned local origins")
        outgoing = dict(headers or {})
        payload = None
        if body is not None:
            payload = json.dumps(body, ensure_ascii=False).encode()
            outgoing["Content-Type"] = "application/json"
        request = urllib.request.Request(url, data=payload, headers=outgoing, method=method)
        try:
            response = self.opener.open(request, timeout=25)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            raw = response.read()
            try:
                data = json.loads(raw)
            except (ValueError, UnicodeDecodeError):
                data = None
            return response.status, response.headers, data, raw


class Flow:
    def __init__(self, args):
        self.state = args.state_dir.resolve()
        if self.state.parent != STATE_ROOT or (self.state / "owner").read_text().strip() != "speed-canvas-local-preview-v1":
            raise CheckFailure("Requires an owned local preview fixture")
        self.output = args.output_dir.resolve()
        if not self.output.is_relative_to(QA / "results"):
            raise CheckFailure("Evidence must be inside this QA results directory")
        self.output.mkdir(parents=True, exist_ok=True)
        if (self.output / "summary.json").exists():
            raise CheckFailure("Refusing to overwrite a previous protocol result")
        self.fixture = json.loads((self.state / "fixture.private.json").read_text())
        self.private = json.loads((self.state / "private.json").read_text())
        if self.fixture.get("synthetic_only") is not True:
            raise CheckFailure("Requires synthetic fixture ownership")
        self.main = self.private["QA_PUBLIC_URL"].rstrip("/")
        self.canvas = self.private["QA_CANVAS_PUBLIC_URL"].rstrip("/")
        if self.main != "http://localhost:3000" or self.canvas != "http://localhost:4301":
            raise CheckFailure("This driver is restricted to the supervisor's local origins")
        self.callback = self.canvas + "/api/auth/callback"
        self.user = self.fixture["users"]["member"]
        self.user_id = int(self.user["id"])
        self.browser = Client(self.main, self.canvas)
        self.admin = Client(self.main, self.canvas)
        self.main_headers = {}
        self.admin_headers = {}
        self.token_id = None
        self.token_disabled = False
        self.started = time.time()
        self.result = {
            "status": "running", "started_unix": int(self.started),
            "main_origin": self.main, "canvas_origin": self.canvas,
            "canvas_source_commit": CANVAS_COMMIT, "user_id": self.user_id,
            "mock_boundary": "model provider only",
            "cookie_policy": "Browser-compatible Secure cookie exception for exact localhost",
            "checks": [], "requests": [],
        }
        for key, command in (("newapi_head", ["git", "rev-parse", "HEAD"]),
                             ("newapi_tree", ["git", "rev-parse", "HEAD^{tree}"])):
            self.result[key] = subprocess.check_output(command, cwd=REPO, text=True).strip()
        self.result["driver_sha256"] = hashlib.sha256(Path(__file__).read_bytes()).hexdigest()
        self.save()

    def save(self):
        target = self.output / "summary.json"
        temporary = self.output / "summary.tmp"
        temporary.write_text(json.dumps(self.result, ensure_ascii=False, indent=2) + "\n")
        temporary.replace(target)

    def check(self, name, passed, **details):
        self.result["checks"].append({"name": name, "passed": bool(passed), **details})
        self.save()
        if not passed:
            raise CheckFailure(name)

    def sql(self, query, database="speed_canvas_ui"):
        if database not in {"speed_canvas_ui", "speed_canvas_studio"}:
            raise CheckFailure("Unowned database")
        result = subprocess.run(
            [str(PSQL), f"postgres://qa@127.0.0.1:56561/{database}?sslmode=disable",
             "-XqAt", "-v", "ON_ERROR_STOP=1"],
            input="BEGIN READ ONLY;\n" + query + "\nCOMMIT;\n", text=True,
            stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=15,
        )
        if result.returncode:
            raise CheckFailure("Read-only local accounting query failed")
        return json.loads(result.stdout)

    def api(self, path, *, admin=False, method="GET", body=None):
        client, headers = (self.admin, self.admin_headers) if admin else (self.browser, self.main_headers)
        status, _, data, _ = client.request(self.main + path, method, body, headers)
        if status != 200 or not isinstance(data, dict) or not data.get("success"):
            raise CheckFailure(f"Main management API failed: {method} {path.split('?')[0]} HTTP {status}")
        return data.get("data")

    def login(self, role, client):
        user = self.fixture["users"][role]
        status, _, data, _ = client.request(
            self.main + "/api/user/login", "POST",
            {"username": user["username"], "password": user["password"]}, {"Origin": self.main},
        )
        token = (data or {}).get("data", {}).get("access_token")
        self.check(role + "_real_password_login", status == 200 and bool(token) and data.get("success"),
                   http_status=status, user_id=int(user["id"]))
        return {"Authorization": "Bearer " + token, "New-Api-User": str(user["id"]), "Origin": self.main}

    def begin_link(self, label):
        status, headers, _, _ = self.browser.request(self.canvas + "/api/auth/login?return_to=%2F")
        location = headers.get("Location", "")
        parsed = urllib.parse.urlsplit(location)
        query = urllib.parse.parse_qs(parsed.query)
        state = query.get("state", [""])[0]
        redirect = query.get("redirect_uri", [""])[0]
        cookie_headers = headers.get_all("Set-Cookie", [])
        self.check(label + "_canvas_login_state", status == 302 and location.startswith(self.main + "/canvas-link?")
                   and redirect == self.callback and re.fullmatch(r"[A-Za-z0-9_-]{16,128}", state) is not None
                   and any("__Host-studio_auth_" in value and "HttpOnly" in value and "Secure" in value for value in cookie_headers),
                   http_status=status, secure_httponly_state=True)
        return state

    def authorize(self, state, label):
        status, _, data, _ = self.browser.request(
            self.main + "/api/user/auth/canvas-link/authorize", "POST",
            {"redirect_uri": self.callback, "state": state}, self.main_headers,
        )
        target = (data or {}).get("data", {}).get("redirect_to", "")
        params = urllib.parse.parse_qs(urllib.parse.urlsplit(target).query)
        self.check(label + "_main_authorize", status == 200 and (data or {}).get("success")
                   and target.startswith(self.callback + "?") and params.get("state") == [state]
                   and bool(params.get("code")), http_status=status)
        return target, params["code"][0]

    def complete_link(self, target, label, expected=302):
        status, headers, _, raw = self.browser.request(target)
        passed = status == expected
        if expected == 302:
            passed = passed and headers.get("Location") == "/" and any(
                "__Host-studio_session=" in value and "HttpOnly" in value and "Secure" in value
                for value in headers.get_all("Set-Cookie", []))
        elif expected == 409:
            passed = passed and "画布令牌不可用" in raw.decode(errors="replace")
        self.check(label + "_canvas_callback", passed, http_status=status)

    def canvas_session(self, label):
        status, _, data, raw = self.browser.request(self.canvas + "/api/session")
        session = (data or {}).get("data", {})
        self.check(label + "_same_account_session", status == 200 and (data or {}).get("success")
                   and session.get("user", {}).get("id") == self.user_id
                   and session.get("relay", {}).get("base_url") == self.canvas + "/relay"
                   and b"sk-" not in raw, http_status=status, user_id=session.get("user", {}).get("id"),
                   api_key_exposed=False)

    def binding(self):
        return self.sql("SELECT COALESCE(jsonb_agg(to_jsonb(x)), '[]') FROM "
                        f"(SELECT user_id, token_id FROM canvas_link_bindings WHERE user_id={self.user_id}) x;")

    def tokens(self):
        return self.api("/api/token/?p=1&page_size=100")["items"]

    def wallet(self):
        data = self.api("/api/user/self")
        return {key: int(data[key]) for key in ("id", "quota", "used_quota", "request_count")}

    def snapshot(self):
        return self.sql("SELECT jsonb_build_object('wallet', (SELECT to_jsonb(x) FROM "
                        f"(SELECT id,quota,quota_paid,quota_bonus,quota_reward,used_quota,request_count FROM users WHERE id={self.user_id}) x),"
                        "'token', (SELECT to_jsonb(x) FROM "
                        f"(SELECT id,user_id,status,used_quota,remain_quota,unlimited_quota FROM tokens WHERE id={int(self.token_id)}) x));")

    def receipt(self, request_id):
        if re.fullmatch(r"[A-Za-z0-9_-]{1,64}", request_id) is None:
            raise CheckFailure("Unexpected main request ID format")
        return self.sql("SELECT COALESCE(jsonb_agg(to_jsonb(x)), '[]') FROM "
                        "(SELECT event_id,request_id,user_id,token_id,channel_id,model_name,quota,funding_source,prompt_tokens,completion_tokens "
                        f"FROM speed_billing_receipts WHERE request_id='{request_id}') x;")

    def model_request(self, label, endpoint, body, expected_quota):
        before = self.snapshot()
        status, headers, data, raw = self.browser.request(
            self.canvas + "/relay/v1/" + endpoint, "POST", body,
            {"Origin": self.canvas, "X-Studio-User": str(self.user_id)},
        )
        request_id = headers.get("x-oneapi-request-id", "")
        streaming = bool(body.get("stream"))
        content_type = headers.get("Content-Type", "")
        if streaming:
            events = [line[6:] for line in raw.decode(errors="replace").splitlines() if line.startswith("data: ")]
            chunks = [json.loads(event) for event in events if event != "[DONE]"]
            payload_present = any(bool(chunk.get("b64_json") or chunk.get("image", {}).get("b64_json")) for chunk in chunks) if endpoint.startswith("images") else any(
                bool(choice.get("delta", {}).get("content")) for chunk in chunks for choice in chunk.get("choices", []))
            if endpoint.startswith("images"):
                payload_present = payload_present or any("b64_json" in json.dumps(chunk) for chunk in chunks)
            valid = "text/event-stream" in content_type and "[DONE]" in events and payload_present
        else:
            valid = isinstance(data, dict) and bool(data.get("data") if endpoint.startswith("images") else data.get("choices"))
        record = {"name": label, "http_status": status, "request_id": request_id, "model": body["model"],
                  "stream": streaming, "response_bytes": len(raw), "expected_quota": expected_quota}
        self.result["requests"].append(record)
        self.check(label + "_relay_response", status == 200 and valid and bool(request_id),
                   **{key: value for key, value in record.items() if key != "name"})
        deadline = time.monotonic() + 20
        receipt, logs, after = [], [], before
        while time.monotonic() < deadline:
            receipt = self.receipt(request_id)
            logs = self.api("/api/log/?" + urllib.parse.urlencode({"request_id": request_id, "user_id": self.user_id, "type": 2, "p": 1, "page_size": 20}), admin=True)["items"]
            after = self.snapshot()
            if receipt and logs and before["wallet"]["quota"] - after["wallet"]["quota"] == expected_quota:
                break
            time.sleep(0.25)
        # Keep a strict allowlist: management log 'other' can contain diagnostics.
        clean_logs = [{key: row.get(key) for key in ("id", "request_id", "user_id", "token_id", "channel", "model_name", "quota", "prompt_tokens", "completion_tokens", "is_stream")} for row in logs]
        wallet_delta = before["wallet"]["quota"] - after["wallet"]["quota"]
        token_delta = after["token"]["used_quota"] - before["token"]["used_quota"]
        used_delta = after["wallet"]["used_quota"] - before["wallet"]["used_quota"]
        paid_delta = before["wallet"]["quota_paid"] - after["wallet"]["quota_paid"]
        record.update({"before": before, "after": after, "receipts": receipt, "logs": clean_logs,
                       "wallet_delta": wallet_delta, "token_usage_delta": token_delta, "user_usage_delta": used_delta,
                       "paid_wallet_delta": paid_delta})
        self.save()
        identity_match = all(row.get("user_id") == self.user_id and row.get("token_id") == self.token_id
                             and row.get("request_id") == request_id and row.get("quota") == expected_quota
                             and row.get("model_name") == body["model"] for row in receipt + logs)
        self.check(label + "_single_receipt_log_wallet_reconciliation",
                   len(receipt) == 1 and len(logs) == 1 and identity_match
                   and receipt[0]["funding_source"] == "wallet"
                   and receipt[0]["channel_id"] == int(self.fixture["records"]["channel_id"])
                   and logs[0]["channel"] == int(self.fixture["records"]["channel_id"])
                   and wallet_delta == token_delta == used_delta == paid_delta == expected_quota
                   and after["wallet"]["request_count"] - before["wallet"]["request_count"] == 1,
                   request_id=request_id, user_id=self.user_id, token_id=self.token_id, quota=expected_quota)
        self_log = self.api("/api/log/self?" + urllib.parse.urlencode({"request_id": request_id, "type": 2, "p": 1, "page_size": 20}))["items"]
        visible_wallet = self.wallet()
        self.check(label + "_member_dashboard_matches", len(self_log) == 1 and self_log[0].get("quota") == expected_quota
                   and self_log[0].get("token_id") == self.token_id and visible_wallet["quota"] == after["wallet"]["quota"]
                   and visible_wallet["used_quota"] == after["wallet"]["used_quota"], request_id=request_id)

    def set_token_status(self, enabled):
        self.api("/api/token/?status_only=true", method="PUT", body={"id": self.token_id, "status": 1 if enabled else 2})
        self.token_disabled = not enabled

    def ensure_fixture_pricing(self):
        snapshot = self.api("/api/option/model_pricing?model=gpt-image-1", admin=True)
        entries = [entry for entry in snapshot["entries"] if entry["model_name"] == "gpt-image-1"]
        if len(entries) != 1:
            raise CheckFailure("Synthetic image model pricing is missing")
        entry = entries[0]
        pricing = dict(entry["configured"])
        expression_key = "billing_setting.billing_expr"
        original = pricing.get(expression_key)
        corrected = 'tier("qa", fixed(0.01)) * image_count'
        repaired = original == 'tier("qa", fixed(0.01) * image_count)'
        if repaired:
            # Repair the known old QA seed via the same validated, optimistic
            # configuration API that the root settings page uses.
            pricing[expression_key] = corrected
            self.api("/api/option/model_pricing", admin=True, method="PATCH", body={"changes": [{
                "model_name": "gpt-image-1", "expected_version": entry["version"], "pricing": pricing,
            }]})
            snapshot = self.api("/api/option/model_pricing?model=gpt-image-1", admin=True)
            original = snapshot["entries"][0]["configured"].get(expression_key)
        self.check("synthetic_image_price_validated_through_main_api", original == corrected,
                   repaired_old_fixture_parentheses=repaired, expression=corrected, unit_usd="0.01")

    def run(self):
        for label, url in (("main", self.main + "/api/readyz"), ("canvas", self.canvas + "/readyz")):
            status, _, data, _ = self.browser.request(url)
            self.check(label + "_real_database_readiness", status == 200 and (data or {}).get("success"), http_status=status)
        self.main_headers = self.login("member", self.browser)
        self.admin_headers = self.login("root", self.admin)
        self.ensure_fixture_pricing()
        self.check("postgres_18_6", self.sql("SELECT to_jsonb(current_setting('server_version_num'));") == "180006")
        state = self.begin_link("initial")
        status, _, data, _ = self.browser.request(self.main + "/api/user/auth/canvas-link/authorize", "POST",
            {"redirect_uri": self.callback + "?unlisted=1", "state": state}, self.main_headers)
        self.check("unlisted_callback_rejected", status == 400 and not (data or {}).get("success"), http_status=status)
        target, code = self.authorize(state, "initial")
        wrong_state = state[:-1] + ("A" if state[-1] != "A" else "B")
        invalid = self.callback + "?" + urllib.parse.urlencode({"code": code, "state": wrong_state})
        status, _, _, _ = self.browser.request(invalid)
        self.check("mismatched_state_rejected", status == 400, http_status=status)
        status, _, data, _ = self.browser.request(self.main + "/api/canvas-link/exchange", "POST",
            {"code": code, "redirect_uri": self.callback + "?unlisted=1"},
            {"X-Canvas-Link-Secret": self.private["CANVAS_LINK_SECRET"]})
        self.check("exchange_callback_binding_rejected", status == 400 and not (data or {}).get("success"), http_status=status)
        self.complete_link(target, "initial")
        self.canvas_session("initial")
        bindings = self.binding()
        self.check("single_main_binding", len(bindings) == 1 and bindings[0]["user_id"] == self.user_id)
        self.token_id = int(bindings[0]["token_id"])
        tokens = self.tokens()
        issued = [token for token in tokens if token["id"] == self.token_id]
        self.check("dedicated_key_owned_by_main_account", len(issued) == 1 and issued[0]["user_id"] == self.user_id
                   and issued[0]["status"] == 1 and issued[0]["name"] == "Canvas Studio", token_id=self.token_id)
        self.result["token_id"] = self.token_id
        studio_user = self.sql(f"SELECT to_jsonb(x) FROM (SELECT id,token_id,key_status,(key_ciphertext IS NOT NULL) AS encrypted_key_present FROM users WHERE id={self.user_id}) x;", "speed_canvas_studio")
        self.check("canvas_persists_same_user_and_encrypted_key", studio_user["id"] == self.user_id
                   and studio_user["token_id"] == self.token_id and studio_user["encrypted_key_present"]
                   and studio_user["key_status"] == "active", **studio_user)
        status, _, data, _ = self.browser.request(self.main + "/api/canvas-link/exchange", "POST",
            {"code": code, "redirect_uri": self.callback}, {"X-Canvas-Link-Secret": self.private["CANVAS_LINK_SECRET"]})
        self.check("authorization_code_single_use", status == 400 and not (data or {}).get("success"), http_status=status)
        state2 = self.begin_link("repeat")
        target2, _ = self.authorize(state2, "repeat")
        self.complete_link(target2, "repeat")
        self.canvas_session("repeat")
        self.check("repeat_link_reuses_exact_key", self.binding() == bindings and sorted(token["id"] for token in self.tokens()) == sorted(token["id"] for token in tokens), token_id=self.token_id)
        status, _, data, raw = self.browser.request(self.canvas + "/relay/v1/models", headers={"X-Studio-User": str(self.user_id)})
        models = sorted(row.get("id", "") for row in (data or {}).get("data", []))
        self.check("models_from_main_real_relay", status == 200 and {"gpt-qa-chat", "gpt-image-1"}.issubset(models)
                   and b"sk-" not in raw, http_status=status, models=models)
        self.result["wallet_before"] = self.wallet()
        for streaming in (False, True):
            self.model_request("chat_" + ("sse" if streaming else "json"), "chat/completions",
                {"model": "gpt-qa-chat", "messages": [{"role": "user", "content": "Local Canvas account and wallet verification"}], "max_tokens": 64, "stream": streaming}, 80)
            self.model_request("image_" + ("sse" if streaming else "json"), "images/generations",
                {"model": "gpt-image-1", "prompt": "Local Canvas wallet verification", "n": 1,
                 "size": "1024x1024", "response_format": "b64_json", "stream": streaming}, 5000)
        self.result["wallet_after"] = self.wallet()
        self.check("aggregate_wallet_charge_matches_four_requests", self.result["wallet_before"]["quota"] - self.result["wallet_after"]["quota"] == 10160,
                   total_quota=10160, total_usd="0.02032", paid_requests=4)
        frozen_wallet = self.snapshot()
        status, _, data, _ = self.browser.request(self.canvas + "/relay/v1/chat/completions", "POST",
            {"model": "gpt-qa-chat", "messages": [{"role": "user", "content": "must reject wrong account"}]},
            {"Origin": self.canvas, "X-Studio-User": str(self.user_id + 1)})
        self.check("stale_browser_account_rejected", status == 409 and (data or {}).get("code") == "STUDIO_USER_MISMATCH", http_status=status)
        self.set_token_status(False)
        try:
            status, _, data, _ = self.browser.request(self.canvas + "/relay/v1/chat/completions", "POST",
                {"model": "gpt-qa-chat", "messages": [{"role": "user", "content": "must reject disabled key"}]},
                {"Origin": self.canvas, "X-Studio-User": str(self.user_id)})
            self.check("disabled_key_cannot_charge", status in (401, 403) and (data or {}).get("code") == "STUDIO_RELINK_REQUIRED", http_status=status)
            status, _, data, _ = self.browser.request(self.canvas + "/api/session")
            self.check("rejected_key_requires_relink", status in (401, 403) and (data or {}).get("code") == "STUDIO_RELINK_REQUIRED", http_status=status)
            disabled_state = self.begin_link("disabled")
            disabled_target, _ = self.authorize(disabled_state, "disabled")
            self.complete_link(disabled_target, "disabled", expected=409)
            self.check("disabled_key_not_replaced", self.binding() == bindings and sorted(token["id"] for token in self.tokens()) == sorted(token["id"] for token in tokens), token_id=self.token_id)
        finally:
            self.set_token_status(True)
        recovery_state = self.begin_link("recovered")
        recovered_target, _ = self.authorize(recovery_state, "recovered")
        self.complete_link(recovered_target, "recovered")
        self.canvas_session("recovered")
        recovered = self.snapshot()
        self.check("failed_requests_do_not_change_wallet", recovered["wallet"] == frozen_wallet["wallet"]
                   and recovered["token"]["used_quota"] == frozen_wallet["token"]["used_quota"] and recovered["token"]["status"] == 1)
        self.check("recovered_link_keeps_same_key", self.binding() == bindings, token_id=self.token_id)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--state-dir", type=Path, required=True)
    parser.add_argument("--output-dir", type=Path, required=True)
    args = parser.parse_args()
    flow = None
    try:
        flow = Flow(args)
        flow.run()
        flow.result["status"] = "passed"
    except CheckFailure as error:
        if flow is None:
            print("Canvas protocol setup failed: " + str(error), flush=True)
            return 1
        flow.result["status"] = "failed"
        flow.result["failure"] = str(error)
    except Exception as error:
        # Library/network exception messages can contain credential-bearing URLs.
        if flow is None:
            print("Canvas protocol setup failed: " + type(error).__name__, flush=True)
            return 1
        flow.result["status"] = "failed"
        flow.result["failure"] = "Unexpected " + type(error).__name__ + "; raw exception suppressed"
        flow.result["failure_frames"] = [{"file": Path(frame.filename).name, "line": frame.lineno, "function": frame.name}
                                         for frame in traceback.extract_tb(error.__traceback__)]
    finally:
        if flow is not None:
            if flow.token_disabled:
                try:
                    flow.set_token_status(True)
                    flow.result["cleanup"] = "dedicated key re-enabled"
                except Exception:
                    flow.result["cleanup"] = "dedicated key restore failed"
            flow.result["duration_seconds"] = round(time.time() - flow.started, 3)
            flow.result["passed_checks"] = sum(check["passed"] for check in flow.result["checks"])
            flow.result["failed_checks"] = sum(not check["passed"] for check in flow.result["checks"])
            flow.save()
            print(json.dumps({key: flow.result.get(key) for key in ("status", "passed_checks", "failed_checks", "failure", "duration_seconds")}), flush=True)
    return 0 if flow.result["status"] == "passed" else 1


if __name__ == "__main__":
    sys.exit(main())
