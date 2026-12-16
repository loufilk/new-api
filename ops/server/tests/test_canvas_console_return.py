"""Exercise the deployed Caddy route tree with an explicit local CADDY_BIN."""

from __future__ import annotations

import http.client
from itertools import product
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import threading
import time
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


class BackendHandler(BaseHTTPRequestHandler):
    def do_GET(self) -> None:
        status = self.headers.get("X-Fixture-Status", "200")
        if status == "disconnect":
            # No upstream response: Caddy itself must generate the error.
            self.close_connection = True
            return
        self.send_response(int(status))
        if "X-Fixture-Status" in self.headers:
            self.send_header("Set-Cookie", "fixture=upstream")
            self.send_header("X-Fixture-Auth", str("Authorization" in self.headers))
        if "X-Fixture-Private" in self.headers:
            self.send_header("Cache-Control", "private, max-age=30")
        if "X-Fixture-No-Store" in self.headers:
            self.send_header("Cache-Control", "no-store")
        self.send_header("X-Fixture-Owner", "new-api")
        self.send_header("X-Fixture-Path", self.path)
        self.send_header("X-Fixture-Method", self.command)
        self.send_header("X-Fixture-Cookie", self.headers.get("Cookie", ""))
        self.send_header("Content-Length", "0")
        self.end_headers()

    do_HEAD = do_GET

    def log_message(self, *_args) -> None:
        pass


class CanvasConsoleReturnTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        binary = os.environ.get("CADDY_BIN", "")
        if not binary or not Path(binary).is_file():
            raise RuntimeError("CADDY_BIN must name an approved local binary")
        source = Path(os.environ.get(
            "CADDY_TEST_CONFIG", Path(__file__).resolve().parents[1] / "Caddyfile"
        ))
        cls.temp = tempfile.TemporaryDirectory(prefix="newapi-console-return-")
        cls.addClassCleanup(cls.temp.cleanup)
        root = Path(cls.temp.name)
        web = root / "web-home"
        for page in ("index.html", "console/index.html", "console/child.html",
                     "console-other.html", "console-other/path.html"):
            target = web / page
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text("web-home fixture", encoding="utf-8")
        (root / "new-api-static/static").mkdir(parents=True)
        (root / "new-api-static/static/retained.js").write_bytes(b"chunk")

        backend = ThreadingHTTPServer(("127.0.0.1", 0), BackendHandler)
        cls.addClassCleanup(backend.server_close)
        cls.addClassCleanup(backend.shutdown)
        thread = threading.Thread(target=backend.serve_forever, daemon=True)
        thread.start()

        with socket.socket() as proxy_port, socket.socket() as private_port:
            proxy_port.bind(("127.0.0.1", 0))
            private_port.bind(("127.0.0.1", 0))
            cls.port = proxy_port.getsockname()[1]
            private = private_port.getsockname()[1]

        # Keep the complete production route tree, including its static fallback.
        # Only isolate listeners, upstream addresses, roots and the admin endpoint.
        text = source.read_text(encoding="utf-8")
        text = text.replace("{\n", "{\n\tadmin off\n\tauto_https off\n", 1)
        text = text.replace("10.77.0.2", "127.0.0.3")
        text = text.replace("10.77.0.1", "127.0.0.2")
        text = text.replace(":8081", f":{cls.port}")
        text = text.replace(":18080", f":{private}")
        text = text.replace("http://127.0.0.1:3000", f"http://127.0.0.1:{backend.server_port}")
        text = text.replace("http://127.0.0.1:8080", f"http://127.0.0.1:{backend.server_port}")
        text = text.replace("/opt/middle/web-home/current", str(web))
        text = text.replace("/opt/middle/new-api-static", str(root / "new-api-static"))
        config = root / "Caddyfile"
        config.write_text(text, encoding="utf-8")
        env = {**os.environ, "XDG_CONFIG_HOME": str(root / "config"),
               "XDG_DATA_HOME": str(root / "data")}
        subprocess.run([binary, "validate", "--config", str(config),
                        "--adapter", "caddyfile"], check=True,
                       capture_output=True, text=True, timeout=20, env=env)
        cls.log = (root / "caddy.log").open("wb")
        cls.addClassCleanup(cls.log.close)
        cls.process = subprocess.Popen(
            [binary, "run", "--config", str(config), "--adapter", "caddyfile"],
            stdout=cls.log, stderr=subprocess.STDOUT, env=env,
        )
        cls.addClassCleanup(cls.stop_proxy)
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            if cls.process.poll() is not None:
                raise RuntimeError("isolated Caddy exited before readiness")
            try:
                with socket.create_connection(("127.0.0.1", cls.port), timeout=0.1):
                    return
            except OSError:
                time.sleep(0.025)
        raise RuntimeError("isolated Caddy did not bind before deadline")

    @classmethod
    def stop_proxy(cls) -> None:
        if cls.process.poll() is None:
            cls.process.terminate()
            try:
                cls.process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                cls.process.kill()
                cls.process.wait(timeout=5)

    def request(self, method: str, path: str, **headers):
        connection = http.client.HTTPConnection("127.0.0.1", self.port, timeout=5)
        try:
            connection.request(method, path, headers={"Cookie": "fixture=unused", **headers})
            response = connection.getresponse()
            return response.status, response.headers, response.read()
        finally:
            connection.close()

    def test_cache_policy_depends_on_actual_response_status(self) -> None:
        policies = {
            "/public-api/status": "public, max-age=15, stale-while-revalidate=30, stale-if-error=60",
            "/public-api/pricing": "public, max-age=60, stale-while-revalidate=120, stale-if-error=300",
            "/static/fallback.js": "public, max-age=31536000, immutable",
        }
        codes = (200, 206, 304, 302, 400, 404, 429, 500, 502, 503)
        for path, method, code, no_store in product(policies, ("GET", "HEAD"), codes, (True, False)):
            with self.subTest(path=path, method=method, code=code, no_store=no_store):
                request = {"X-Fixture-Status": str(code), "Authorization": "fixture"}
                if no_store:
                    request["X-Fixture-No-Store"] = "1"
                status, headers, _ = self.request(method, path, **request)
                self.assertEqual(status, code)
                expected = policies[path] if code in (200, 206, 304) else "no-store"
                if path.startswith("/static/") and no_store:
                    expected = "no-store"
                self.assertEqual(headers.get_all("Cache-Control"), [expected])
                if path.startswith("/public-api/"):
                    self.assertEqual(headers["X-Fixture-Cookie"], "")
                    self.assertEqual(headers["X-Fixture-Auth"], "False")
                    self.assertIsNone(headers.get("Set-Cookie"))

        for path, method in product(policies, ("GET", "HEAD")):
            with self.subTest(path=path, method=method, origin="disconnected"):
                status, headers, _ = self.request(method, path, **{"X-Fixture-Status": "disconnect"})
                self.assertEqual(status, 502)
                self.assertEqual(headers.get_all("Cache-Control"), ["no-store"])

        for path in ("/public-api/status", "/public-api/pricing"):
            with self.subTest(path=path, method="POST"):
                status, headers, _ = self.request("POST", path)
                self.assertEqual(status, 405)
                self.assertEqual(headers.get_all("Cache-Control"), ["no-store"])

    def test_static_fallback_preserves_restrictive_cache_directives(self) -> None:
        for method, code, multiple in product(("GET", "HEAD"), (200, 206, 304), (False, True)):
            with self.subTest(method=method, code=code, multiple=multiple):
                request = {"X-Fixture-Status": str(code), "X-Fixture-Private": "1"}
                if multiple:
                    request["X-Fixture-No-Store"] = "1"
                status, headers, _ = self.request(method, "/static/fallback.js", **request)
                self.assertEqual(status, code)
                expected = "private, max-age=30" + (",no-store" if multiple else "")
                self.assertEqual(headers.get_all("Cache-Control"), [expected])

    def test_retained_chunk_uses_local_cache_policy(self) -> None:
        path = "/static/retained.js"
        policy = ["public, max-age=31536000, immutable"]
        status, headers, body = self.request("GET", path)
        self.assertEqual((status, body), (200, b"chunk"))
        self.assertEqual(headers.get_all("Cache-Control"), policy)
        self.assertIsNone(headers.get("X-Fixture-Owner"))
        for request, expected in (({"Range": "bytes=0-2"}, 206),
                                  ({"If-None-Match": headers["ETag"]}, 304),
                                  ({"Range": "bytes=10-12"}, 416)):
            with self.subTest(code=expected):
                status, response, _ = self.request("GET", path, **request)
                self.assertEqual(status, expected)
                self.assertEqual(response.get_all("Cache-Control"), ["no-store"] if status == 416 else policy)

    def test_exact_console_returns_preserve_method_query_and_session(self) -> None:
        for method in ("GET", "HEAD"):
            for path in ("/console", "/console/", "/console?from=canvas%2Fqa&x=1"):
                with self.subTest(method=method, path=path):
                    status, headers, _body = self.request(method, path)
                    self.assertEqual(status, 200)
                    self.assertEqual(headers.get("X-Fixture-Owner"), "new-api")
                    self.assertEqual(headers.get("X-Fixture-Method"), method)
                    self.assertEqual(headers.get("X-Fixture-Path"), path)
                    self.assertEqual(headers.get("X-Fixture-Cookie"), "fixture=unused")

    def test_console_children_and_similar_names_stay_with_web_home(self) -> None:
        for path in ("/console/child", "/console-other", "/console-other/path"):
            with self.subTest(path=path):
                status, headers, body = self.request("GET", path)
                self.assertEqual(status, 200)
                self.assertIsNone(headers.get("X-Fixture-Owner"))
                self.assertEqual(body, b"web-home fixture")

    def test_existing_canvas_and_dashboard_routes_keep_backend_ownership(self) -> None:
        for path in ("/canvas-link?state=fixture", "/dashboard/overview",
                     "/system-settings/auth/canvas"):
            with self.subTest(path=path):
                status, headers, _body = self.request("GET", path)
                self.assertEqual(status, 200)
                self.assertEqual(headers.get("X-Fixture-Owner"), "new-api")
                self.assertEqual(headers.get("X-Fixture-Path"), path)

    def test_public_home_stays_with_web_home(self) -> None:
        status, headers, body = self.request("GET", "/")
        self.assertEqual(status, 200)
        self.assertIsNone(headers.get("X-Fixture-Owner"))
        self.assertEqual(body, b"web-home fixture")


if __name__ == "__main__":
    unittest.main()
