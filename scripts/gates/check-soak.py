# -*- coding: utf-8 -*-
"""IR-010 / SR-010-02 / A-27：长时间运行 + 留档清理的机器验证（soak）。

「长跑一周不出问题」没法在 CI 里等一周，但可以把它拆成三件可判的事，每件都在几分钟内
有结论：

1. **稳定性**：真起网关，用本地假上游按固定并发打满一段时间，要求 0 失败、状态码全 200、
   p95 时延在可解释范围内；
2. **库不失控**：每 2 秒采一次 `responses` 行数、库文件字节数、进程 RSS。行数必须与成功
   请求数一致（不多不少——多了是重复写入，少了是静默丢档）；
3. **过期会被删**：重启时用 `--response-retention 1s`，`responses` 必须被清空，而
   `requests`（用量历史）必须**还在**——这一条把「清理」与「删库」分开。

负向对照（必须有，否则第 3 条不成立）：中间插一次「`--response-retention 168h` 重启」，
此时 `responses` 行数必须**一条不少**。如果没有这个对照，那么"重启后表空了"也可能是
启动时把库删了重建，而不是清理逻辑在按时间删。

为什么用本地假上游而不是真上游：soak 要的是"网关自己在压力下的行为"，真上游的限流/抖动
会把网关的问题盖住（也会烧额度）。假上游只实现 chat 一个端点，返回固定的 JSON / SSE。
"""
import argparse
import json
import os
import shutil
import socket
import socketserver
import sqlite3
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

# 脚本位于 scripts/<子目录>/，公共模块 layout.py 仍在 scripts/：把上一级加入 sys.path。
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
IS_WIN = os.name == "nt"

PROVIDERS = {
    "data": [
        {
            "id": "soak-provider",
            "models": [
                {"model": "soak-model", "name": "Soak Model", "context_length": 32768,
                 "max_tokens": 1024, "capabilities": {"reasoning": False, "tools": False}},
            ],
        }
    ]
}


class LoopbackHTTPServer(ThreadingHTTPServer):
    """只绑回环的 HTTP 服务，跳过 `socket.getfqdn()` 的反向 DNS。

    `http.server.HTTPServer.server_bind` 会调 `socket.getfqdn(host)`；在没有反向解析的
    机器上这一句会卡住几十秒。假上游绑的是 127.0.0.1，不需要这个名字。
    """

    daemon_threads = True

    def server_bind(self):
        socketserver.TCPServer.server_bind(self)
        host, port = self.server_address[:2]
        self.server_name = host
        self.server_port = port

class StubUpstream(BaseHTTPRequestHandler):
    """最小假上游：chat 端点 + 目录端点。鉴权头一律不管——要测的是网关，不是签名。"""

    protocol_version = "HTTP/1.1"

    def log_message(self, *_args):  # 静默：soak 里每个请求一行会淹掉报告
        return

    def _json(self, payload, status=200):
        body = json.dumps(payload).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Connection", "close")
        self.end_headers()
        self.wfile.write(body)
        self.close_connection = True

    def do_GET(self):
        if self.path.startswith("/api/acbackend/modelproviders"):
            return self._json(PROVIDERS)
        if self.path.startswith("/api/acbackend/modelmgr"):
            return self._json({"data": [{"version": "9.9.9"}]})
        return self._json({"error": "not found"}, 404)

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length) if length else b"{}"
        try:
            payload = json.loads(raw.decode("utf-8"))
        except Exception:  # noqa: BLE001 - 非法请求体交给 400 分支
            return self._json({"error": "bad json"}, 400)
        if self.path.startswith("/api/acbackend/codechat/v1/completions"):
            if payload.get("stream"):
                self._sse(payload)
            else:
                self._json({
                    "id": "chatcmpl-soak",
                    "object": "chat.completion",
                    "model": payload.get("model") or "soak-model",
                    "choices": [{"index": 0, "message": {"role": "assistant", "content": "ok"},
                                 "finish_reason": "stop"}],
                    "usage": {"prompt_tokens": 3, "completion_tokens": 1, "total_tokens": 4},
                })
            return
        return self._json({"error": "not found"}, 404)

    def _sse(self, payload):
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        self.end_headers()
        model = payload.get("model") or "soak-model"
        chunk = {"id": "chatcmpl-soak", "object": "chat.completion.chunk", "model": model,
                 "choices": [{"index": 0, "delta": {"content": "ok"}, "finish_reason": None}]}
        self.wfile.write(("data: " + json.dumps(chunk) + "\n\n").encode("utf-8"))
        final = {"id": "chatcmpl-soak", "object": "chat.completion.chunk", "model": model,
                 "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}]}
        self.wfile.write(("data: " + json.dumps(final) + "\n\n").encode("utf-8"))
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()
        self.close_connection = True


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def wait_ready(base, deadline=90.0):
    end = time.time() + deadline
    while time.time() < end:
        try:
            with urllib.request.urlopen(base + "/healthz", timeout=3) as resp:
                if resp.status == 200:
                    return True
        except Exception:  # noqa: BLE001 - 还没起来
            pass
        time.sleep(0.3)
    return False


def fetch_models(base):
    with urllib.request.urlopen(base + "/v1/models", timeout=10) as resp:
        return [item["id"] for item in (json.loads(resp.read().decode("utf-8")).get("data") or [])]


def wait_until_expired(db_path, retention_seconds, margin=0.6):
    """等到**最新一行**也严格老于保留期，再重启做清理断言。

    直接「压完就重启」会让判据变成看运气：最后几百毫秒写进去的行还没过期，1s 保留重启后
    自然还在库里，于是报「清理没生效」——这其实是判据自己在撒谎（本机 8 秒短跑就复现了）。
    所以先把前提等出来：库里的 `created_at` 是毫秒。
    """
    newest = None
    try:
        with sqlite3.connect(db_path) as conn:
            row = conn.execute("SELECT MAX(created_at) FROM responses").fetchone()
            newest = row[0] if row else None
    except sqlite3.Error:
        return 0.0
    if newest is None:
        return 0.0
    age = time.time() - newest / 1000.0
    need = retention_seconds + margin - age
    if need > 0:
        time.sleep(need)
    return max(need, 0.0)


def count_rows(db_path, table):
    if not os.path.exists(db_path):
        return None
    with sqlite3.connect(db_path) as conn:
        return conn.execute("SELECT COUNT(*) FROM " + table).fetchone()[0]


def db_bytes(db_path):
    total = 0
    for suffix in ("", "-wal", "-shm"):
        path = db_path + suffix
        if os.path.exists(path):
            total += os.path.getsize(path)
    return total


def rss_mb(pid):
    """取进程常驻内存（MB）。取不到就返回 None——这是观测项，不作为判据。"""
    try:
        if IS_WIN:
            proc = subprocess.run(["tasklist", "/FI", "PID eq %d" % pid, "/FO", "CSV", "/NH"],
                                  capture_output=True, text=True, timeout=20)
            line = (proc.stdout or "").strip().splitlines()
            if not line or "No tasks" in line[0] or "没有运行" in line[0]:
                return None
            fields = line[0].split('","')
            mem = fields[-1].strip('"').replace(",", "").replace(" K", "").replace("K", "")
            return round(float(mem) / 1024.0, 1)
        if os.path.exists("/proc/%d/status" % pid):
            with open("/proc/%d/status" % pid, encoding="utf-8") as handle:
                for row in handle:
                    if row.startswith("VmRSS:"):
                        return round(float(row.split()[1]) / 1024.0, 1)
            return None
        proc = subprocess.run(["ps", "-o", "rss=", "-p", str(pid)], capture_output=True, text=True, timeout=20)
        text = (proc.stdout or "").strip()
        return round(float(text) / 1024.0, 1) if text else None
    except Exception:  # noqa: BLE001 - 观测失败不算用例失败
        return None


class Daemon:
    """管一次网关进程的起停：数据目录与库路径都进同一临时目录，实例之间可复用。"""

    def __init__(self, binary, workdir, hub_port, retention, listen=None):
        self.binary = binary
        self.workdir = workdir
        self.hub_port = hub_port
        self.retention = retention
        self.listen = listen or free_port()
        self.proc = None
        self.log_path = os.path.join(workdir, "daemon.log")

    def start(self):
        env = os.environ.copy()
        env.update({
            "CODEFREE_ACCESS_TOKEN": "soak-access-token",
            "CODEFREE_USER_ID": "1",
            "CODEFREE_SIGNING_SECRET": "KioqKioqKioqKioqKioqKioqKioqKioqKioqKioqKio=",
            "CODEFREE_O_STORE": os.path.join(self.workdir, "absent-store.json"),
            "CODEFREE_CLIENT_SECRET": "soak-client-secret",
        })
        args = [
            self.binary,
            "-listen-addr", "127.0.0.1:%d" % self.listen,
            "-data-dir", self.workdir,
            "-auth-file", os.path.join(self.workdir, "auth.json"),
            "-sqlite-path", os.path.join(self.workdir, "cf.db"),
            "-log-file", os.path.join(self.workdir, "gateway.log"),
            "-base-url", "http://127.0.0.1:%d" % self.hub_port,
            "-auth-mode", "environment",
            "-response-retention", self.retention,
            "-max-concurrent", "16",
        ]
        log = open(self.log_path, "ab")
        self.proc = subprocess.Popen(args, stdout=log, stderr=subprocess.STDOUT, env=env)
        self.base = "http://127.0.0.1:%d" % self.listen
        if not wait_ready(self.base):
            tail = ""
            try:
                with open(self.log_path, encoding="utf-8", errors="replace") as handle:
                    tail = handle.read()[-600:]
            except OSError:
                pass
            raise SystemExit("网关未就绪（exit=%s）：\n%s" % (self.proc.poll(), tail))
        return self

    def stop(self):
        if self.proc is None or self.proc.poll() is not None:
            return
        self.proc.terminate()
        try:
            self.proc.wait(timeout=20)
        except subprocess.TimeoutExpired:
            self.proc.kill()


def chat(base, model, index, stream=False):
    """一次请求。stream=True 打 chat 面（验 SSE 通路），否则打 /v1/responses。

    两条面都会写 responses 表：Responses API 存完整请求/响应，Chat 面存最终响应。
    判据 2 因此比较两类成功数之和，而不是只看 /v1/responses。
    """
    if stream:
        path = "/v1/chat/completions"
        body = json.dumps({
            "model": model,
            "messages": [{"role": "user", "content": "soak-%d" % index}],
            "stream": True,
        }).encode("utf-8")
    else:
        path = "/v1/responses"
        body = json.dumps({
            "model": model,
            "input": [{"role": "user", "content": "soak-%d" % index}],
            # store=true 才会写 responses 表（关掉它就没有留档，也就没有可清理的东西）。
            "store": True,
        }).encode("utf-8")
    request = urllib.request.Request(base + path, data=body,
                                    headers={"Content-Type": "application/json"})
    started = time.time()
    with urllib.request.urlopen(request, timeout=60) as resp:
        payload = resp.read()
        return resp.status, len(payload), time.time() - started


def main():
    parser = argparse.ArgumentParser(description="IR-010 soak + 留档清理验证")
    parser.add_argument("--bin", help="网关制品路径（缺省 dist/bin/<本机平台> 下的制品）")
    parser.add_argument("--duration", type=float, default=60.0, help="施压秒数")
    parser.add_argument("--concurrency", type=int, default=8, help="并发 worker 数")
    parser.add_argument("--rps", type=float, default=40.0, help="总请求速率上限（0=不限速）")
    parser.add_argument("--requests", type=int, default=0, help="总请求数上限（0=只按时长，推荐）")
    parser.add_argument("--json", help="把观测结果写成 JSON")
    args = parser.parse_args()

    binary = args.bin or layout.host_bin()
    if not os.path.exists(binary):
        print("找不到制品：%s（先构建本机目标）" % binary)
        return 3

    workdir = tempfile.mkdtemp(prefix="cf-soak-")
    hub_port = free_port()
    hub = LoopbackHTTPServer(("127.0.0.1", hub_port), StubUpstream)
    threading.Thread(target=hub.serve_forever, daemon=True).start()

    daemon = Daemon(binary, workdir, hub_port, "168h")
    db_path = os.path.join(workdir, "cf.db")
    failures = []
    latencies = []
    statuses = {}
    samples = []
    lock = threading.Lock()
    stop_at = None

    # 令牌桶：所有 worker 共享一个"下一次可以发请求的时刻"，把总速率压在 --rps 以内。
    gate = {"next": time.time()}

    def wait_slot():
        if args.rps <= 0:
            return
        with lock:
            now = time.time()
            slot = max(now, gate["next"])
            gate["next"] = slot + 1.0 / args.rps
        delay = slot - time.time()
        if delay > 0:
            time.sleep(min(delay, 0.5))

    def worker(worker_id):
        index = 0
        while time.time() < stop_at:
            wait_slot()
            with lock:
                if args.requests and total_sent[0] >= args.requests:
                    return
                total_sent[0] += 1
                seq = total_sent[0]
            index += 1
            stream = seq % 10 == 0  # 每 10 个走一次 SSE，两条路径都要压
            try:
                status, size, elapsed = chat(daemon.base, model, seq, stream)
                with lock:
                    statuses[status] = statuses.get(status, 0) + 1
                    latencies.append(elapsed)
                    if status == 200 and size > 0:
                        if stream:
                            counters["chat_ok"] += 1
                        else:
                            counters["responses_ok"] += 1
                    if status != 200 or size <= 0:
                        failures.append("请求 %d（%s）：status=%d size=%d"
                                        % (seq, "chat" if stream else "responses", status, size))
            except Exception as exc:  # noqa: BLE001 - 任何异常都算失败
                with lock:
                    failures.append("请求 %d：%s" % (seq, exc))

    total_sent = [0]
    counters = {"responses_ok": 0, "chat_ok": 0}
    try:
        daemon.start()
        model = "soak-model"
        available = fetch_models(daemon.base)
        if model not in available:
            if not available:
                raise SystemExit("/v1/models 为空，无法施压（目录同步失败？）")
            model = available[0]
            print("假上游目录未生效，退回使用 %s" % model)
        print("开始施压：%s 上 %s，%.0f s，并发 %d..." % (daemon.base, model, args.duration, args.concurrency))

        stop_at = time.time() + args.duration
        threads = [threading.Thread(target=worker, args=(i,), daemon=True) for i in range(args.concurrency)]
        for thread in threads:
            thread.start()

        # 采样：每 2 秒记一次行数/字节数/RSS，用来判断"库是否失控"而不是只看终点。
        while any(thread.is_alive() for thread in threads):
            samples.append({
                "t": round(time.time() - (stop_at - args.duration), 1),
                "responses": count_rows(db_path, "responses"),
                "requests": count_rows(db_path, "requests"),
                "db_bytes": db_bytes(db_path),
                "rss_mb": rss_mb(daemon.proc.pid),
            })
            time.sleep(2)
        for thread in threads:
            thread.join()

        sent = total_sent[0]
        ok = counters["responses_ok"]
        chat_ok = counters["chat_ok"]
        rows_responses = count_rows(db_path, "responses")
        rows_requests = count_rows(db_path, "requests")
        samples.append({
            "t": "final", "responses": rows_responses, "requests": rows_requests,
            "db_bytes": db_bytes(db_path), "rss_mb": rss_mb(daemon.proc.pid),
        })
        latencies.sort()
        p95 = latencies[int(len(latencies) * 0.95)] if latencies else 0.0
        report = {
            "sent": sent, "ok": ok, "chat_ok": chat_ok, "statuses": statuses, "failures": failures[:20],
            "failure_count": len(failures), "p95_s": round(p95, 3),
            "responses_rows": rows_responses, "requests_rows": rows_requests,
            "db_bytes": db_bytes(db_path), "samples": samples,
        }
        print("施压结束：%d 请求（/v1/responses %d 成功、SSE chat %d 成功），p95 %.3f s，"
              "responses=%s requests=%s db=%d B"
              % (sent, ok, chat_ok, p95, rows_responses, rows_requests, db_bytes(db_path)))

        # —— 判据 1：没有失败 ——
        if failures:
            print("✗ 施压期间出现失败（前 5 条）：")
            for item in failures[:5]:
                print("   · %s" % item)

        # —— 判据 2：行数与成功留档数一致（多了=重复写，少了=静默丢档）——
        archived = ok + chat_ok
        if rows_responses != archived:
            failures.append("responses 行数 %s 与成功留档数 %d 不一致"
                            "（/v1/responses %d + chat %d；多了=重复写，少了=静默丢档）"
                            % (rows_responses, archived, ok, chat_ok))
        if rows_requests < sent:
            failures.append("requests 行数 %s 少于转发总数 %d（用量历史丢了）" % (rows_requests, sent))
        # 库体积上限：每个响应都很小（几十字节），体积应与行数线性。超了说明有重复写入
        # 或元数据膨胀——这类问题跑一周才会显形，但在 30 秒里就能看出斜率不对。
        budget = 64 * 1024 * 1024
        if db_bytes(db_path) > budget:
            failures.append("库体积 %d 字节超过预算 %d（行数 %s，斜率不对）"
                            % (db_bytes(db_path), budget, rows_responses))

        # —— 判据 3（负向对照）：168h 保留期重启，行数必须一条不少 ——
        daemon.stop()
        daemon = Daemon(binary, workdir, hub_port, "168h", listen=daemon.listen).start()
        rows_after_keep = count_rows(db_path, "responses")
        report["responses_after_168h_restart"] = rows_after_keep
        if rows_after_keep != rows_responses:
            failures.append("保留 168h 时重启不该删档：重启前 %s，重启后 %s"
                            % (rows_responses, rows_after_keep))
        else:
            print("负向对照成立：保留 168h 重启后 responses 仍为 %s 条" % rows_after_keep)

        # —— 判据 4：保留 1s 重启，responses 必须清空，requests 必须留下 ——
        # 先把「每一行都老于 1s」这个前提等出来，否则断言的是时序运气。
        waited = wait_until_expired(db_path, 1.0)
        report["cleanup_precondition_wait_s"] = round(waited, 2)
        if waited:
            print("清理前置：等 %.2f s 让最新一行也老于保留期" % waited)
        daemon.stop()
        daemon = Daemon(binary, workdir, hub_port, "1s", listen=daemon.listen).start()
        rows_after_clean = count_rows(db_path, "responses")
        rows_requests_after = count_rows(db_path, "requests")
        report["responses_after_1s_restart"] = rows_after_clean
        report["requests_after_1s_restart"] = rows_requests_after
        if rows_after_clean != 0:
            failures.append("保留 1s 重启后 responses 仍有 %s 条（清理没生效）" % rows_after_clean)
        if rows_requests_after < rows_requests:
            failures.append("清理把用量历史也删了：%s → %s" % (rows_requests, rows_requests_after))
        if rows_after_clean == 0 and rows_requests_after >= rows_requests:
            print("留档清理生效：responses %s → 0，requests 保留 %s 条" % (rows_responses, rows_requests_after))
        report["db_bytes_after_cleanup"] = db_bytes(db_path)
    finally:
        if daemon.proc is not None:
            daemon.stop()
        hub.shutdown()
        shutil.rmtree(workdir, ignore_errors=True)

    if args.json:
        os.makedirs(os.path.dirname(os.path.abspath(args.json)), exist_ok=True)
        with open(args.json, "w", encoding="utf-8", newline="\n") as handle:
            json.dump(report, handle, ensure_ascii=False, indent=2)
            handle.write("\n")

    if failures:
        print("✗ IR-010 soak 未通过：")
        for item in failures:
            print("   · %s" % item)
        return 1
    print("✓ IR-010 soak 通过：0 失败、库行数与成功数一致、168h 保留不动档、1s 保留清空留档且不删用量历史")
    return 0


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    raise SystemExit(main())
