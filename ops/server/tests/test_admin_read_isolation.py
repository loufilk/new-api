"""Real loopback Caddy contract for the opt-in admin-read snippet.

NOT RUN during the source-only checkpoint. Later execution requires an explicit
CADDY_BIN pointing at the approved binary; never downloads or uses production.
These HTTP receivers prove proxy routing, not Go auth/SQL/worker correctness.
"""

from __future__ import annotations

import collections
import http.client
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import threading
import time
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


SERVER = Path(__file__).resolve().parents[1]
ISOLATION = SERVER / "isolation"
EXPECTED_PATHS = {
    "/api/log/", "/api/log/stat", "/api/log/export",
    "/api/data/", "/api/data/users", "/api/data/flow",
}


class ExportProbe:
    def __init__(self, mode: str):
        self.mode = mode
        self.started = threading.Event()
        self.release = threading.Event()
        self.canceled = threading.Event()
        self.done = threading.Event()
        self.failure: str | None = None


class Receiver(ThreadingHTTPServer):
    daemon_threads = True

    def __init__(self, name: str):
        super().__init__(("127.0.0.1", 0), ReceiverHandler)
        self.name = name
        self.events: list[dict] = []
        self.events_lock = threading.Lock()
        self.exports: dict[str, ExportProbe] = {}

    def snapshot(self) -> list[dict]:
        with self.events_lock:
            return list(self.events)

    def clear(self) -> None:
        with self.events_lock:
            self.events.clear()


class ReceiverHandler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def do_GET(self) -> None:
        body = self.rfile.read(int(self.headers.get("Content-Length", "0")))
        event = {
            "receiver": self.server.name,
            "method": self.command,
            "path": self.path,
            "host": self.headers.get("Host"),
            "forwarded_host": self.headers.get("X-Forwarded-Host"),
            "forwarded_proto": self.headers.get("X-Forwarded-Proto"),
            "origin": self.headers.get("Origin"),
            "cookie": self.headers.get("Cookie"),
            "authorization": self.headers.get("Authorization"),
            "body": body.decode("utf-8"),
        }
        with self.server.events_lock:
            self.server.events.append(event)
        export_id = self.headers.get("X-Fixture-Export")
        if export_id:
            self.stream_export(self.server.exports[export_id])
            return
        status = int(self.headers.get("X-Fixture-Status", "200"))
        encoded = json.dumps(event).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(encoded)))
        # The isolated snippet must replace an accidental upstream cache policy.
        self.send_header("Cache-Control", "public, max-age=300")
        self.send_header("Cache-Control", "stale-while-revalidate=60")
        self.send_header("Set-Cookie", "fixture_refresh=unused; Path=/api/user/auth; HttpOnly; SameSite=Strict; Secure")
        self.send_header("Set-Cookie", "fixture_other=unused; Path=/; HttpOnly; SameSite=Strict; Secure")
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(encoded)

    def stream_export(self, probe: ExportProbe) -> None:
        # An actual chunked, long-lived HTTP response; not a sleeping response
        # that completes before the cancellation/rollback assertion.
        self.close_connection = True
        self.send_response(200)
        self.send_header("Content-Type", "application/x-ndjson")
        self.send_header("Transfer-Encoding", "chunked")
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        first = b'{"fixture":"export-start"}\n'
        try:
            self.wfile.write(f"{len(first):x}\r\n".encode() + first + b"\r\n")
            self.wfile.flush()
            probe.started.set()
            if probe.mode == "cancel":
                # Observe Caddy closing the upstream side after downstream
                # cancellation. A bounded socket deadline is a failing gate,
                # not a delay used to manufacture success.
                self.connection.settimeout(5)
                if self.connection.recv(1) == b"":
                    probe.canceled.set()
                else:
                    probe.failure = "unexpected bytes after fixture request"
            elif probe.mode == "partial-failure":
                return  # Intentionally omit final chunk and terminal record.
            elif probe.mode == "hold":
                if not probe.release.wait(timeout=10):
                    probe.failure = "export was not released before deadline"
                    return
                terminal = b'{"success":true,"count":1}\n'
                self.wfile.write(f"{len(terminal):x}\r\n".encode() + terminal + b"\r\n0\r\n\r\n")
                self.wfile.flush()
            else:
                probe.failure = "unknown fixture mode"
        except (OSError, TimeoutError) as error:
            probe.failure = type(error).__name__
        finally:
            probe.done.set()

    do_HEAD = do_POST = do_PUT = do_PATCH = do_DELETE = do_OPTIONS = do_GET

    def log_message(self, *_args) -> None:
        pass  # Synthetic credentials are never logged.


class AdminReadIsolationContract(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        binary = os.environ.get("CADDY_BIN", "")
        if not binary or not Path(binary).is_file():
            raise RuntimeError("CADDY_BIN must name an approved local binary; no test was run")
        cls.binary = str(Path(binary).resolve())
        cls.temp = tempfile.TemporaryDirectory(prefix="newapi-admin-read-proxy-")
        cls.addClassCleanup(cls.temp.cleanup)
        cls.receivers: list[Receiver] = []
        cls.threads: list[threading.Thread] = []
        cls.addClassCleanup(cls.stop_receivers)
        for name in ("original", "admin"):
            server = Receiver(name)
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            cls.receivers.append(server)
            cls.threads.append(thread)
            thread.start()
        cls.original, cls.admin = cls.receivers
        cls.processes: list[subprocess.Popen] = []
        cls.configs: dict[str, Path] = {}
        cls.admin_addresses: dict[str, str] = {}
        cls.log_files = []
        cls.addClassCleanup(cls.stop_proxies)
        cls.enabled_port = cls.start_proxy("enabled", enabled=True)
        cls.disabled_port = cls.start_proxy("disabled", enabled=False)
        # An unbound destination exercises the proxy's own error path. It is a
        # loopback fixture, not a health probe of any external/production host.
        with socket.socket() as unused:
            unused.bind(("127.0.0.1", 0))
            cls.unavailable_port = unused.getsockname()[1]
        cls.failed_port = cls.start_proxy("unavailable", enabled=True, target_port=cls.unavailable_port)

    @classmethod
    def stop_receivers(cls) -> None:
        for server in getattr(cls, "receivers", []):
            server.shutdown()
            server.server_close()
        for thread in getattr(cls, "threads", []):
            thread.join(timeout=2)

    @classmethod
    def stop_proxies(cls) -> None:
        for process in getattr(cls, "processes", []):
            if process.poll() is None:
                process.terminate()
                try:
                    process.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait(timeout=5)
        for stream in getattr(cls, "log_files", []):
            stream.close()

    @classmethod
    def start_proxy(cls, name: str, *, enabled: bool, target_port: int | None = None) -> int:
        with socket.socket() as listener:
            listener.bind(("127.0.0.1", 0))
            port = listener.getsockname()[1]
        target_port = target_port or cls.admin.server_port
        snippet = (ISOLATION / "admin-reads.caddy").read_text(encoding="utf-8")
        activation = (
            f"import newapi_isolated_admin_reads http://127.0.0.1:{target_port} https"
            if enabled else "# no isolation import: unchanged original handler"
        )
        config = Path(cls.temp.name) / f"{name}.caddy"
        cls.configs[name] = config
        with socket.socket() as admin_listener:
            admin_listener.bind(("127.0.0.1", 0))
            admin_address = f"127.0.0.1:{admin_listener.getsockname()[1]}"
        cls.admin_addresses[name] = admin_address
        config.write_text(
            "{\n admin " + admin_address + "\n auto_https off\n}\n" + snippet + f"""
http://:{port} {{
 bind 127.0.0.1
 route {{
  @private_probes path /api/healthz /api/readyz
  respond @private_probes 404
  {activation}
  reverse_proxy http://127.0.0.1:{cls.original.server_port}
 }}
}}
""", encoding="utf-8")
        # Validate the actual Caddy grammar, not a hand-written matcher emulator.
        subprocess.run([cls.binary, "validate", "--config", str(config), "--adapter", "caddyfile"],
                       check=True, capture_output=True, text=True, timeout=20)
        log = (Path(cls.temp.name) / f"{name}.log").open("wb")
        cls.log_files.append(log)
        process = subprocess.Popen([cls.binary, "run", "--config", str(config), "--adapter", "caddyfile"],
                                   stdout=log, stderr=subprocess.STDOUT)
        cls.processes.append(process)
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            if process.poll() is not None:
                raise RuntimeError(f"{name}: isolated Caddy exited before readiness")
            try:
                with socket.create_connection(("127.0.0.1", port), timeout=0.1):
                    return port
            except OSError:
                time.sleep(0.025)
        raise RuntimeError(f"{name}: isolated Caddy did not bind before deadline")

    def setUp(self) -> None:
        self.original.clear()
        self.admin.clear()

    def request(self, method: str, path: str, *, port: int | None = None,
                headers: dict | None = None, body: str | None = None) -> tuple[int, http.client.HTTPMessage, bytes]:
        connection = http.client.HTTPConnection("127.0.0.1", port or self.enabled_port, timeout=5)
        try:
            connection.request(method, path, body=body, headers=headers or {})
            response = connection.getresponse()
            return response.status, response.headers, response.read()
        finally:
            connection.close()

    def test_allowlist_matches_real_manifest(self) -> None:
        manifest = json.loads((ISOLATION / "admin-read-routes.json").read_text(encoding="utf-8"))
        self.assertEqual(len(manifest["routes"]), 6)
        self.assertEqual({route["method"] for route in manifest["routes"]}, {"GET"})
        self.assertEqual({route["path"] for route in manifest["routes"]}, EXPECTED_PATHS)
        for path in sorted(EXPECTED_PATHS):
            status, headers, body = self.request("GET", path)
            self.assertEqual(status, 200)
            self.assertEqual(json.loads(body)["receiver"], "admin")
            self.assertEqual(headers.get_all("Cache-Control"), ["private, no-store"])
        self.assertEqual(len(self.original.snapshot()), 0)
        self.assertEqual(collections.Counter(event["path"] for event in self.admin.snapshot()),
                         collections.Counter(EXPECTED_PATHS))

    def test_non_get_and_neighbor_routes_stay_on_original(self) -> None:
        for method in ("HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"):
            for path in sorted(EXPECTED_PATHS):
                status, _, _ = self.request(method, path)
                self.assertEqual(status, 200)
        for path in (
            "/api/log", "/api/log/stat/", "/api/log/self", "/api/log/self/export",
            "/api/log/token", "/api/log/search", "/api/data/self", "/api/data/flow/self",
            "/api/data/perf-metrics/summary", "/api/user/auth/session", "/api/missing",
            "/dashboard/billing/usage", "/v1/dashboard/billing/subscription", "/plugin-fixture/query",
            "/API/log/stat", "/api/LOG/stat", "/api/log/STAT", "/api/%6cog/stat",
            "/api/log%2fstat", "/api/log/%73tat", "/api//log/stat", "/api/log/./stat",
            "/api/other/../log/stat", "/api/log/stat%2f", "/api/data/users/",
        ):
            status, _, body = self.request("GET", path)
            self.assertEqual(status, 200)
            self.assertEqual(json.loads(body)["receiver"], "original")
        for path in ("/v1/messages", "/api/user/playground/chat", "/api/user/key-diagnostics/runs",
                     "/v1/images/tasks", "/api/user/usdt/notify", "/api/stripe/webhook"):
            status, _, body = self.request("POST", path, body="fixture-body")
            self.assertEqual(status, 200)
            self.assertEqual(json.loads(body)["body"], "fixture-body")
            self.assertEqual(json.loads(body)["receiver"], "original")
        self.assertEqual(self.admin.snapshot(), [])

    def test_query_host_credentials_and_response_cookie_are_not_rewritten(self) -> None:
        path = "/api/log/stat?username=a%2Bb&group=x%2Fy&user_id=1&user_id=2"
        supplied = {
            "Host": "isolated.example:8443", "Origin": "https://isolated.example:8443",
            "X-Forwarded-Host": "spoof.invalid", "X-Forwarded-Proto": "http",
            "Cookie": "fixture=not-a-session", "Authorization": "Bearer fixture-not-a-credential",
        }
        status, headers, body = self.request("GET", path, headers=supplied)
        self.assertEqual(status, 200)
        event = json.loads(body)
        self.assertEqual(event["path"], path)
        self.assertEqual(event["host"], "isolated.example:8443")
        self.assertEqual(event["forwarded_host"], "isolated.example:8443")
        self.assertEqual(event["forwarded_proto"], "https")
        self.assertEqual(event["origin"], supplied["Origin"])
        self.assertEqual(event["cookie"], supplied["Cookie"])
        self.assertEqual(event["authorization"], supplied["Authorization"])
        self.assertEqual(headers.get_all("Set-Cookie"), [
            "fixture_refresh=unused; Path=/api/user/auth; HttpOnly; SameSite=Strict; Secure",
            "fixture_other=unused; Path=/; HttpOnly; SameSite=Strict; Secure",
        ])
        self.assertEqual(len(self.admin.snapshot()), 1)
        self.assertEqual(self.original.snapshot(), [])

    def test_upstream_status_preserved_without_gateway_fallback(self) -> None:
        for status in (401, 403, 429, 500, 503):
            actual, headers, body = self.request("GET", "/api/data/users", headers={"X-Fixture-Status": str(status)})
            self.assertEqual(actual, status)
            self.assertEqual(json.loads(body)["receiver"], "admin")
            self.assertEqual(headers.get_all("Cache-Control"), ["private, no-store"])
        self.assertEqual(len(self.admin.snapshot()), 5)
        self.assertEqual(self.original.snapshot(), [])

    def test_unavailable_target_is_not_silently_routed_to_gateway(self) -> None:
        status, headers, _ = self.request("GET", "/api/log/stat", port=self.failed_port)
        self.assertEqual(status, 502)
        self.assertEqual(headers.get_all("Cache-Control"), ["private, no-store"])
        self.assertEqual(self.admin.snapshot(), [])
        self.assertEqual(self.original.snapshot(), [])

    def test_export_cancel_reaches_its_single_receiver(self) -> None:
        for name, port, receiver in (("enabled", self.enabled_port, self.admin),
                                     ("disabled", self.disabled_port, self.original)):
            with self.subTest(placement=name):
                self.admin.clear()
                self.original.clear()
                probe = ExportProbe("cancel")
                receiver.exports[name] = probe
                connection = http.client.HTTPConnection("127.0.0.1", port, timeout=5)
                response = None
                try:
                    connection.request("GET", "/api/log/export", headers={"X-Fixture-Export": name})
                    response = connection.getresponse()
                    self.assertEqual(response.status, 200)
                    self.assertEqual(response.readline(), b'{"fixture":"export-start"}\n')
                    self.assertTrue(probe.started.is_set())
                finally:
                    if response is not None:
                        response.close()
                    connection.close()
                self.assertTrue(probe.done.wait(timeout=6), "upstream did not observe cancellation")
                self.assertIsNone(probe.failure)
                self.assertTrue(probe.canceled.is_set(), "HTTP 200 headers do not prove a canceled export completed")
                self.assertEqual(len(receiver.snapshot()), 1)
                other = self.original if receiver is self.admin else self.admin
                self.assertEqual(other.snapshot(), [])

    def test_partial_export_failure_has_no_terminal_success_or_gateway_replay(self) -> None:
        probe = ExportProbe("partial-failure")
        self.admin.exports["partial"] = probe
        connection = http.client.HTTPConnection("127.0.0.1", self.enabled_port, timeout=5)
        try:
            connection.request("GET", "/api/log/export", headers={"X-Fixture-Export": "partial"})
            response = connection.getresponse()
            self.assertEqual(response.status, 200, "headers were already committed")
            self.assertEqual(response.readline(), b'{"fixture":"export-start"}\n')
            # v2.6.2 can log a body-copy error and finish the outer HTTP
            # response normally; other versions can expose IncompleteRead.
            # Neither a 200 nor a clean HTTP end supplies the missing business
            # terminal. Keep both transport observations visible to the caller.
            try:
                remaining = response.read()
                transport_end = "http-ended-without-business-terminal"
            except http.client.IncompleteRead as failure:
                remaining = failure.partial
                transport_end = "incomplete-http-body"
            self.assertNotIn(b'"success":true', remaining, transport_end)
            self.assertEqual(remaining, b"", transport_end)
        finally:
            connection.close()
        self.assertTrue(probe.done.wait(timeout=5))
        self.assertEqual(len(self.admin.snapshot()), 1)
        self.assertEqual(self.original.snapshot(), [])

    def test_rollback_sends_new_reads_to_original_without_replaying_active_export(self) -> None:
        probe = ExportProbe("hold")
        self.admin.exports["rollback"] = probe
        connection = http.client.HTTPConnection("127.0.0.1", self.enabled_port, timeout=5)
        config = self.configs["enabled"]
        original_text = config.read_text(encoding="utf-8")
        activation = f"import newapi_isolated_admin_reads http://127.0.0.1:{self.admin.server_port} https"
        self.assertEqual(original_text.count(activation), 1)
        rollback = config.with_name("enabled-rollback.caddy")
        rollback.write_text(original_text.replace(activation, "# isolation disabled"), encoding="utf-8")
        try:
            connection.request("GET", "/api/log/export", headers={"X-Fixture-Export": "rollback"})
            response = connection.getresponse()
            self.assertEqual(response.status, 200)
            self.assertEqual(response.readline(), b'{"fixture":"export-start"}\n')
            self.assertTrue(probe.started.is_set())
            subprocess.run([self.binary, "reload", "--address", self.admin_addresses["enabled"],
                            "--config", str(rollback), "--adapter", "caddyfile"],
                           check=True, capture_output=True, text=True, timeout=20)
            status, headers, body = self.request("GET", "/api/log/stat")
            self.assertEqual(status, 200)
            self.assertEqual(json.loads(body)["receiver"], "original")
            self.assertEqual(headers.get_all("Cache-Control"), ["public, max-age=300", "stale-while-revalidate=60"])
            probe.release.set()
            remaining = response.read()
            self.assertEqual(remaining, b'{"success":true,"count":1}\n')
            self.assertTrue(probe.done.wait(timeout=5))
            self.assertIsNone(probe.failure)
            self.assertEqual(len(self.admin.snapshot()), 1)
            self.assertEqual(len(self.original.snapshot()), 1)
        finally:
            probe.release.set()
            connection.close()
            subprocess.run([self.binary, "reload", "--address", self.admin_addresses["enabled"],
                            "--config", str(config), "--adapter", "caddyfile"],
                           check=True, capture_output=True, text=True, timeout=20)

    def test_unimported_template_and_private_probes_preserve_original_behavior(self) -> None:
        for path in sorted(EXPECTED_PATHS):
            status, headers, body = self.request("GET", path, port=self.disabled_port)
            self.assertEqual(status, 200)
            self.assertEqual(json.loads(body)["receiver"], "original")
            self.assertEqual(headers.get_all("Cache-Control"), ["public, max-age=300", "stale-while-revalidate=60"])
        for port in (self.enabled_port, self.disabled_port):
            for method in ("GET", "HEAD"):
                for path in ("/api/healthz", "/api/readyz"):
                    status, _, _ = self.request(method, path, port=port)
                    self.assertEqual(status, 404)
        self.assertEqual(self.admin.snapshot(), [])
        self.assertEqual(len(self.original.snapshot()), 6)


if __name__ == "__main__":
    unittest.main(verbosity=2)
