#!/usr/bin/env python3
"""Loopback-only provider, pool projection and payment display for UI review."""
import base64
import json
import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import time
from urllib.parse import urlsplit

PNG = base64.b64decode(
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4z8DwHwAFgAI/ScLbtAAAAABJRU5ErkJggg=="
)
MODELS = ("gpt-qa-chat", "gpt-4o-mini", "gpt-image-1")


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_args):
        # Request URLs may contain the synthetic public-payment fragment/query.
        pass

    def respond(self, body, status=200, content_type="application/json"):
        raw = body if isinstance(body, bytes) else json.dumps(body, separators=(",", ":")).encode()
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(raw)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self):
        path = urlsplit(self.path).path
        if path == "/health":
            return self.respond({"success": True, "synthetic_only": True})
        if path == "/fixture.png":
            return self.respond(PNG, content_type="image/png")
        if path == "/v1/models":
            return self.respond({"object": "list", "data": [
                {"id": model, "object": "model", "created": 1, "owned_by": "local-qa"} for model in MODELS
            ]})
        if path == "/api/v1/admin/accounts":
            if self.headers.get("x-api-key") != os.environ["QA_POOL_ADMIN_KEY"]:
                return self.respond({"code": 401}, 401)
            return self.respond({"code": 0, "data": {"items": [{
                "id": 1, "platform": "openai", "type": "oauth", "status": "active",
                "schedulable": True, "concurrency": 4, "current_concurrency": 1, "group_ids": [1],
                "credentials": {"plan_type": "plus"},
                "extra": {"codex_5h_used_percent": 12, "codex_7d_used_percent": 4},
                "last_used_at": int(time.time()),
            }], "total": 1, "page": 1}})
        if path in ("/pay", "/submit.php"):
            return self.respond(
                "<!doctype html><html lang='zh'><meta charset='utf-8'><title>本地模拟收银台</title>"
                "<h1>本地模拟收银台</h1><p>合成验收订单，不接入外部支付服务。</p></html>".encode(),
                content_type="text/html; charset=utf-8",
            )
        return self.respond({"error": {"message": "Unknown local fixture endpoint"}}, 404)

    def do_POST(self):
        path = urlsplit(self.path).path
        size = int(self.headers.get("Content-Length", "0"))
        if size < 0 or size > 32 * 1024 * 1024:
            return self.respond({"error": {"message": "Local fixture request too large"}}, 413)
        raw = self.rfile.read(size)
        if path in ("/pay", "/submit.php"):
            return self.respond(
                "<!doctype html><html lang='zh'><meta charset='utf-8'><title>本地模拟收银台</title>"
                "<h1>本地模拟收银台</h1><p>已接收合成验收订单表单，不接入外部支付服务。</p></html>".encode(),
                content_type="text/html; charset=utf-8",
            )
        try:
            body = json.loads(raw) if raw and "json" in self.headers.get("Content-Type", "") else {}
        except (ValueError, UnicodeDecodeError):
            return self.respond({"error": {"message": "Invalid fixture request"}}, 400)
        if path == "/v1/chat/completions":
            model = body.get("model", "gpt-qa-chat")
            usage = {"prompt_tokens": 128, "completion_tokens": 16, "total_tokens": 144}
            base = {"id": "chatcmpl-qa-" + str(time.time_ns()), "created": int(time.time()), "model": model}
            if body.get("stream"):
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.send_header("Connection", "close")
                self.end_headers()
                for delta, finish in (({"role": "assistant", "content": "本地模型联调成功。"}, None), ({}, "stop")):
                    chunk = {**base, "object": "chat.completion.chunk", "choices": [
                        {"index": 0, "delta": delta, "finish_reason": finish}
                    ]}
                    if finish:
                        chunk["usage"] = usage
                    self.wfile.write(b"data: " + json.dumps(chunk, ensure_ascii=False).encode() + b"\n\n")
                    self.wfile.flush()
                self.wfile.write(b"data: [DONE]\n\n")
                self.wfile.flush()
                self.close_connection = True
                return
            return self.respond({**base, "object": "chat.completion", "choices": [
                {"index": 0, "message": {"role": "assistant", "content": "本地模型联调成功。"}, "finish_reason": "stop"}
            ], "usage": usage})
        if path in ("/v1/images/generations", "/v1/images/edits"):
            return self.respond({"created": int(time.time()), "data": [{
                "b64_json": base64.b64encode(PNG).decode(), "revised_prompt": "本地验收图片"
            }], "usage": {"input_tokens": 128, "output_tokens": 16, "total_tokens": 144,
                          "input_tokens_details": {"text_tokens": 128, "image_tokens": 0}}})
        return self.respond({"error": {"message": "Unknown local fixture endpoint"}}, 404)


if __name__ == "__main__":
    if os.environ.get("SPEED_CANVAS_QA_OWNED") != "1" or not os.environ.get("QA_POOL_ADMIN_KEY"):
        raise SystemExit("Requires the owned local QA supervisor")
    server = ThreadingHTTPServer(("127.0.0.1", 56564), Handler)
    server.daemon_threads = True
    print("Local synthetic provider listening on loopback", flush=True)
    server.serve_forever()
