#!/usr/bin/env python3
"""setup 脚本联调用的极简网关：只实现 /healthz 与 /v1/models。

为什么不用真实二进制：本测试要覆盖"网关拒绝/鉴权/模型目录"三类分支，
把 mock 做成可切换的，比让真实网关去改配置快得多；真实二进制的联调
另有一组手工实测（见设计文档 §8.3）。

用法：
    python3 mock_gateway.py --port-file /tmp/port --auth-required --api-key secret
监听 127.0.0.1 的临时端口，把实际端口写进 --port-file（避免端口冲突）。
"""

import argparse
import json
import sys
import socketserver
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

MODELS = [
    {
        "id": "GLM-5.3-TokenPlan",
        "object": "model",
        "owned_by": "CodeFree",
        "context_window": 131072,
        "max_output_tokens": 8192,
        "capabilities": {"tools": True, "reasoning": True, "image": True},
    },
    {
        "id": "DeepSeek-V4.1-Flash-1017-TokenPlan",
        "object": "model",
        "owned_by": "CodeFree",
        "context_window": 65536,
        "max_output_tokens": 4096,
        "capabilities": {"tools": True, "reasoning": True},
    },
]


class LoopbackHTTPServer(ThreadingHTTPServer):
    """只绑回环的 HTTP 服务，**跳过** `socket.getfqdn()` 的反向 DNS。

    `http.server.HTTPServer.server_bind` 会调 `socket.getfqdn(host)` 填 `server_name`。
    在没有反向解析、或 DNS 被黑洞的机器上（GitHub 的 macOS runner 就是），这一句会卡住
    几十秒，表现成"网关/=假上游根本没启动、日志里一个字都没有"，而同一份代码在 Windows
    和 Linux 上秒过。自己 bind 一次就够了，不需要那个名字。
    """

    daemon_threads = True

    def server_bind(self):
        socketserver.TCPServer.server_bind(self)
        host, port = self.server_address[:2]
        self.server_name = host
        self.server_port = port

class Handler(BaseHTTPRequestHandler):
    """按启动参数决定是否校验 Bearer、是否声明需要鉴权。"""

    auth_required = False
    api_key = ""
    # 记录请求过的路径与 Authorization，供测试断言。
    seen = []

    def _json(self, status, payload):
        body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def _authorized(self):
        if not self.auth_required:
            return True
        header = self.headers.get("Authorization", "")
        return header == f"Bearer {self.api_key}"

    def do_GET(self):  # noqa: N802 - BaseHTTPRequestHandler 约定
        Handler.seen.append((self.path, self.headers.get("Authorization", "")))
        if self.path == "/healthz":
            self._json(
                200,
                {
                    "status": "ok",
                    "database": "ok",
                    "version": "test",
                    "gateway_auth_required": self.auth_required,
                },
            )
            return
        if self.path == "/v1/models":
            if not self._authorized():
                self._json(401, {"error": {"message": "unauthorized", "type": "invalid_request_error"}})
                return
            self._json(200, {"object": "list", "data": MODELS})
            return
        self._json(404, {"error": {"message": "not found"}})

    def log_message(self, fmt, *args):  # 静音：测试输出只需断言结果
        pass


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--port-file", required=True)
    parser.add_argument("--auth-required", action="store_true")
    parser.add_argument("--api-key", default="")
    args = parser.parse_args()

    Handler.auth_required = args.auth_required
    Handler.api_key = args.api_key
    server = LoopbackHTTPServer(("127.0.0.1", 0), Handler)
    with open(args.port_file, "w", encoding="utf-8") as handle:
        handle.write(str(server.server_address[1]))
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    print("ready", flush=True)
    try:
        thread.join()
    except KeyboardInterrupt:
        pass


if __name__ == "__main__":
    sys.exit(main())
