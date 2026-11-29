"""Check the actual Caddyfile with real Caddy and a loopback-only New API double.

CADDY_BIN=/path/to/caddy python3 -m unittest discover -s ops/server/tests -p test_orange_home.py
"""
import contextlib
import http.client
import http.server
import os
import pathlib
import shutil
import socket
import subprocess
import tempfile
import threading
import time
import unittest

CADDYFILE = pathlib.Path(__file__).resolve().parents[1] / "Caddyfile"
CADDY = os.environ.get("CADDY_BIN") or shutil.which("caddy")


def local_config(text, port, upstream, legacy, retained):
    """Keep the actual route tree. Replace only origin addresses and fixture roots."""
    text = text.replace("http://:8081 {", f"http://127.0.0.1:{port} {{")
    text = text.replace("bind 127.0.0.1 10.77.0.1", "bind 127.0.0.1")
    text = text.replace("127.0.0.1:8081", f"127.0.0.1:{port}")
    text = text.replace("127.0.0.1:3000", f"127.0.0.1:{upstream}")
    text = text.replace("/opt/middle/web-home/current", str(legacy))
    text = text.replace("/opt/middle/new-api-static", str(retained))
    return text.split("# P0-6:")[0].replace("{\n", "{\n\tadmin off\n\tauto_https off\n", 1)


class Backend(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.respond()

    def do_HEAD(self):
        self.respond()

    def respond(self):
        # Public read adapters must strip browser credentials; regular auth
        # endpoints deliberately retain theirs.
        body = f"UPSTREAM {self.path} {self.headers.get('Cookie', '-')} {self.headers.get('Authorization', '-')}".encode()
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Set-Cookie", "synthetic=test")
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    def log_message(self, *_):
        pass


@unittest.skipUnless(CADDY, "set CADDY_BIN to run the real edge integration")
class OrangeHomeEdgeTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.work = pathlib.Path(temp.name)
        self.orange = self.work / "orange"
        self.legacy = self.work / "legacy"
        self.retained = self.work / "retained"
        for base, items in [
            (self.orange, {"index.html": "ORANGE", "assets/home.js": "asset"}),
            (self.legacy, {"index.html": "LEGACY", "docs/quickstart/index.html": "DOCS",
                           "models/index.html": "MODELS", "robots.txt": "ROBOTS",
                           "sitemap.xml": "SITEMAP", "orange-home-other/index.html": "SIMILAR"}),
            (self.retained, {"static/demo.js": "RETAINED"}),
        ]:
            for name, value in items.items():
                target = base / name
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_text(value)
        self.backend = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Backend)
        thread = threading.Thread(target=self.backend.serve_forever, daemon=True)
        thread.start()
        self.addCleanup(self.backend.server_close)
        self.addCleanup(self.backend.shutdown)

    @contextlib.contextmanager
    def edge(self, mode):
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            self.port = sock.getsockname()[1]
        config = self.work / "Caddyfile"
        config.write_text(local_config(CADDYFILE.read_text(), self.port, self.backend.server_port, self.legacy, self.retained))
        env = {**os.environ, "CHUANAPI_ORANGE_DIR": str(self.orange), "XDG_DATA_HOME": str(self.work / "data"), "XDG_CONFIG_HOME": str(self.work / "config")}
        env.pop("CHUANAPI_ORANGE_HOME", None)
        if mode is not None:
            env["CHUANAPI_ORANGE_HOME"] = mode
        with tempfile.TemporaryFile() as log:
            proc = subprocess.Popen([CADDY, "run", "--config", str(config), "--adapter", "caddyfile"], env=env, stdout=log, stderr=log)
            try:
                for _ in range(200):
                    try:
                        self.get("/robots.txt")
                        break
                    except OSError:
                        if proc.poll() is not None:
                            log.seek(0)
                            self.fail(log.read().decode())
                        time.sleep(0.025)
                else:
                    self.fail("Caddy was not ready")
                yield
            finally:
                proc.terminate()
                proc.wait(timeout=10)

    def get(self, path, method="GET"):
        with contextlib.closing(http.client.HTTPConnection("127.0.0.1", self.port, timeout=4)) as conn:
            conn.request(method, path, headers={"Cookie": "synthetic=browser", "Authorization": "Bearer synthetic"})
            res = conn.getresponse()
            return res.status, res.headers, res.read().decode()

    def test_modes_and_existing_ownership(self):
        for mode in (None, "invalid", "preview", "live"):
            with self.subTest(mode=mode), self.edge(mode):
                enabled = mode in ("preview", "live")
                for path in ("/", "/?aff=abc"):
                    status, headers, body = self.get(path)
                    self.assertEqual((status, body), (200, "ORANGE" if mode == "live" else "LEGACY"))
                    self.assertNotIn("noindex", headers.get("X-Robots-Tag", ""))
                    self.assertEqual(self.get(path, "HEAD")[2], "")
                status, headers, body = self.get("/orange-home/")
                self.assertEqual(status, 200 if enabled else 404)
                if enabled:
                    self.assertEqual(body, "ORANGE")
                    self.assertIn("noindex", headers["X-Robots-Tag"])
                    self.assertIn("no-store", headers["Cache-Control"])
                self.assertEqual(self.get("/orange-home/assets/home.js")[0:3:2], (200, "asset") if enabled else (404, ""))
                self.assertEqual(self.get("/orange-home/assets/missing.css")[0], 404)
                self.assertNotEqual(self.get("/orange-home/index.html")[2], "ORANGE")
                for raw_path in ("/docs/../", "/%2e/", "//"):
                    self.assertNotEqual(self.get(raw_path)[2], "ORANGE")
                self.assertNotEqual(self.get("/", "POST")[2], "ORANGE")
                for path, value in [("/index.html", "LEGACY"), ("/docs/quickstart/", "DOCS"), ("/models/", "MODELS"), ("/robots.txt", "ROBOTS"),
                                    ("/sitemap.xml", "SITEMAP"), ("/orange-home-other/", "SIMILAR"), ("/static/demo.js", "RETAINED")]:
                    self.assertEqual(self.get(path)[0:3:2], (200, value))
                for path in ("/sign-in", "/sign-up", "/register?aff=abc", "/dashboard", "/keys", "/pricing", "/pricing/demo", "/help",
                             "/support", "/partner-applications", "/oauth/google", "/api/status", "/v1/models", "/llms.txt"):
                    self.assertEqual(self.get(path)[2], "UPSTREAM " + path + " synthetic=browser Bearer synthetic")
                for url, backend in [("/public-api/status", "/api/chuanapi/public-config"), ("/public-api/pricing", "/public-api/pricing")]:
                    status, headers, body = self.get(url)
                    self.assertEqual((status, body), (200, f"UPSTREAM {backend} - -"))
                    self.assertNotIn("Set-Cookie", headers)
                    self.assertEqual(self.get(url, "POST")[0], 405)
                self.assertEqual(self.get("/api/readyz")[0], 404)

    def test_live_missing_build_preserves_root(self):
        (self.orange / "index.html").unlink()
        with self.edge("live"):
            self.assertEqual(self.get("/")[0:3:2], (200, "LEGACY"))


if __name__ == "__main__":
    unittest.main()
