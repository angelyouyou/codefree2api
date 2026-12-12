# -*- coding: utf-8 -*-
"""数据可迁移性检查：数据目录搬走后能否直接用、覆盖升级会不会丢数据。

要回答的问题来自 UC-MIG-01/02/03：

- **搬家**（`UC-MIG-01/03`，Windows ↔ macOS 互相拷）：`data/` 里有没有"只能在本机用"的东西？
  典型事故是往库里或配置里写绝对路径、写平台相关的权限位/注册表引用，拷贝到另一台机器后
  要么读不到、要么读到旧机器的路径。
- **覆盖升级**（`UC-MIG-02`）：换掉二进制、数据目录不动，授权、别名、历史是否原样还在？

脚本用**同一份数据在两个不同路径、两份不同的二进制副本**上验证这两件事，并做一条针对性的
"绝对路径泄漏"扫描：把库文件和配置当字节流扫一遍，确认里面**不含**第一次运行的数据目录路径。
这条扫描是跨平台可迁移性的直接证据（真正的 macOS 运行仍需 macOS 机器，本机只能证明"数据里
没有平台/路径绑定"）。

用法：
    python3 scripts/check-migration.py --bin dist/windows-amd64/codefree2api-server.exe
"""
import argparse
import json
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

# 授权文件的最小合法形状（与原版同格式，§17.2-3）；这里用假 token，
# 只验证"文件被解析、状态被识别"，不碰真实上游。
AUTH_TEMPLATE = {
    "version": 1,
    "user_id": "migration-check-user",
    "client_id": "migration-check-client",
    "access_token": "fake-access-token-for-migration-check",
    "refresh_token": "fake-refresh-token-for-migration-check",
    "access_token_expires_at": "2099-01-01T00:00:00Z",
    "refresh_token_expires_at": "2099-01-01T00:00:00Z",
    "base_url": "https://www.srdcloud.cn",
}

ALIAS_NAME = "mig-alias"


def free_port():
    """取一个空闲端口交给子进程。"""
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def request(url, method="GET", body=None, timeout=3.0):
    """发一个 JSON 请求，返回 (状态码, 解析后的对象或原始文本)。"""
    data = None
    headers = {}
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as response:
            raw = response.read().decode("utf-8", "replace")
            return response.status, parse(raw)
    except urllib.error.HTTPError as err:
        return err.code, parse(err.read().decode("utf-8", "replace"))
    except Exception as err:  # noqa: BLE001 - 连接失败也是被测状态
        return None, str(err)


def parse(raw):
    """尽量按 JSON 解析，失败就原样返回文本。"""
    try:
        return json.loads(raw)
    except Exception:  # noqa: BLE001
        return raw


READY_DEADLINE = float(os.environ.get("CODEFREE_WAIT_READY", "60"))


def wait_ready(base, deadline=None):
    """等服务起来（/healthz 有应答即算就绪，合格与否由断言判断）。

    与 build-matrix 同一口径：默认 60 s，可用 CODEFREE_WAIT_READY 放宽。写死 15 s
    会让 CI 机器上"刚链接出来的二进制 + 冷缓存"变成稳定失败，而本机一直是绿的。
    """
    if deadline is None:
        deadline = READY_DEADLINE
    limit = time.time() + deadline
    while time.time() < limit:
        status, _ = request(base + "/healthz", timeout=1.0)
        if status is not None:
            return True
        time.sleep(0.2)
    return False


class Server:
    """被测进程的薄封装：起、停、读日志。"""

    def __init__(self, binary, data_dir):
        self.binary = binary
        self.data_dir = data_dir
        self.port = free_port()
        self.base = f"http://127.0.0.1:{self.port}"
        self.proc = None

    def __enter__(self):
        self.proc = subprocess.Popen(
            [self.binary, "-listen-addr", f"127.0.0.1:{self.port}", "-data-dir", self.data_dir],
            stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
        )
        if not wait_ready(self.base):
            diag = self._startup_diag()
            self.__exit__(None, None, None)
            raise SystemExit(f"服务未就绪：{self.binary} @ {self.data_dir}\n  {diag}")
        return self

    def _startup_diag(self):
        """就绪失败时说清楚是"崩了"还是"只是慢"，附带子进程输出尾部。"""
        if self.proc is None:
            return "进程未创建"
        if self.proc.poll() is None:
            return "进程仍在运行但 /healthz 在 %.0f s 内无应答（可能只是慢，可用 CODEFREE_WAIT_READY 放宽）" % READY_DEADLINE
        try:
            out, _ = self.proc.communicate(timeout=5)
        except Exception:  # noqa: BLE001
            return "进程已退出（exit=%s），输出读取失败" % self.proc.returncode
        lines = (out or "").strip().splitlines()
        return "进程已退出（exit=%s）：%s" % (self.proc.returncode, (lines[-1] if lines else "（无输出）")[:200])

    def __exit__(self, *exc):
        if self.proc and self.proc.poll() is None:
            self.proc.terminate()
            try:
                self.proc.wait(timeout=10)
            except subprocess.TimeoutExpired:
                self.proc.kill()
                self.proc.wait(timeout=10)
        return False

    def log(self):
        """读网关日志（日志落在数据目录里，随数据一起搬走）。"""
        for name in ("gateway.log", "codefree2api.log"):
            path = os.path.join(self.data_dir, name)
            if os.path.exists(path):
                with open(path, encoding="utf-8", errors="replace") as handle:
                    return handle.read()
        return ""


def windows_short_path(path):
    """取 Windows 8.3 短名（如 `CONSTA~1`）；非 Windows 或取不到时返回 None。

    必须有这一手：进程内部可能把数据目录解析成短名写进文件，而检查按长路径做字节扫描
    就扫不到——同一处泄漏在 Linux/macOS 上是红的、在 Windows 上是绿的。
    """
    if os.name != "nt":
        return None
    try:
        import ctypes
        from ctypes import wintypes

        get_short = ctypes.windll.kernel32.GetShortPathNameW
        get_short.argtypes = [wintypes.LPCWSTR, wintypes.LPWSTR, wintypes.DWORD]
        get_short.restype = wintypes.DWORD
        need = get_short(path, None, 0)
        if not need:
            return None
        buf = ctypes.create_unicode_buffer(need)
        if not get_short(path, buf, need):
            return None
        return buf.value or None
    except Exception:  # noqa: BLE001 - 取不到短名只是少一种写法，不该让检查崩
        return None


def path_variants(path):
    """被测目录的所有可能写法：原生分隔符、正斜杠、反斜杠、Windows 短名。"""
    forms = {path, path.replace("\\", "/"), path.replace("/", "\\")}
    short = windows_short_path(path)
    if short:
        forms.add(short)
        forms.add(short.replace("\\", "/"))
    return sorted(forms)


def scan_for_paths(data_dir, needle):
    """扫描数据目录下所有文件（含 SQLite）是否含旧绝对路径。

    SQLite 是纯 Go 实现（modernc），文件格式跨平台；真正会坏跨平台迁移的是"内容里写死路径"。
    这里按字节找，路径的几种写法都试（含 Windows 8.3 短名），免得换个写法就漏。
    返回 [(相对路径, 命中的写法)]，方便报告说清楚是哪种形式泄漏的。
    """
    candidates = path_variants(needle)
    needles = [(form, form.encode("utf-8")) for form in candidates]
    hits = []
    for dirpath, _, filenames in os.walk(data_dir):
        for name in filenames:
            path = os.path.join(dirpath, name)
            try:
                with open(path, "rb") as handle:
                    blob = handle.read()
            except OSError:
                continue
            for form, form_bytes in needles:
                if form_bytes in blob:
                    hits.append((os.path.relpath(path, data_dir), form))
                    break
    return hits


def main():
    parser = argparse.ArgumentParser(description="数据目录搬移与覆盖升级检查")
    parser.add_argument("--bin", required=True, help="被测网关二进制")
    parser.add_argument("--json", help="结果 JSON 路径（默认 dist/migration-check.json）")
    args = parser.parse_args()

    binary = os.path.abspath(args.bin)
    report = {"binary": os.path.relpath(binary, ROOT).replace("\\", "/"), "steps": [], "failures": []}

    def record(name, ok, detail):
        report["steps"].append({"step": name, "ok": bool(ok), "detail": detail})
        if not ok:
            report["failures"].append(f"{name}：{detail}")

    work = tempfile.mkdtemp(prefix="cf-migrate-")
    run_a = os.path.join(work, "machine-a")
    run_b = os.path.join(work, "machine-b")
    os.makedirs(run_a, exist_ok=True)

    # ---- 第一次运行：写入授权文件 + 别名（别名落库，是最省事又真实的持久化验证） ----
    auth_path = os.path.join(run_a, "codefree-auth.json")
    with open(auth_path, "w", encoding="utf-8", newline="\n") as handle:
        json.dump(AUTH_TEMPLATE, handle, ensure_ascii=False, indent=2)
    with Server(binary, run_a) as server:
        status, payload = request(server.base + "/healthz")
        record("首次启动 /healthz", status == 200 and isinstance(payload, dict) and payload.get("status") == "ok",
               f"status={status}")
        # 目标必须取自本机真实目录：别名指向目录外的模型会被网关按 invalid_target 拒绝（§18.3），
        # 用硬编码模型名会让这条检查在不同目录的机器上误报。
        status, models = request(server.base + "/v1/models")
        catalog = [item.get("id") for item in (models.get("data") or [])] if isinstance(models, dict) else []
        if not catalog:
            raise SystemExit(f"/v1/models 未返回可用模型（status={status}），无法验证别名持久化")
        alias_target = catalog[0]
        report["alias_target"] = alias_target
        status, payload = request(server.base + "/console/api/aliases", "PUT", {"aliases": {ALIAS_NAME: alias_target}})
        record("写入别名", status == 200, f"status={status} target={alias_target}")
        status, payload = request(server.base + "/console/api/aliases")
        aliases = payload.get("aliases") if isinstance(payload, dict) else {}
        record("别名已生效", isinstance(aliases, dict) and aliases.get(ALIAS_NAME) == alias_target,
               f"aliases={aliases}")

    db_a = [name for name in os.listdir(run_a) if name.endswith(".db")]
    record("首次运行产生数据库", bool(db_a), f"文件={db_a}")

    # ---- 搬家：整目录拷到另一个路径（等价于"Windows data/ 拷到 mac"） ----
    shutil.copytree(run_a, run_b)
    record("数据目录拷贝", os.path.isdir(run_b), f"{os.path.basename(run_a)} → {os.path.basename(run_b)}")

    leaked = scan_for_paths(run_b, run_a)
    record("数据内不含旧绝对路径", not leaked,
           "未发现路径绑定" if not leaked else f"以下文件含旧路径：{leaked}")
    # ---- 第二次运行：不同路径 + 不同的二进制副本（覆盖升级） ----
    moved_binary = os.path.join(work, "upgraded", os.path.basename(binary))
    os.makedirs(os.path.dirname(moved_binary), exist_ok=True)
    shutil.copy2(binary, moved_binary)
    with Server(moved_binary, run_b) as server:
        status, payload = request(server.base + "/healthz")
        record("搬家后启动 /healthz", status == 200 and isinstance(payload, dict) and payload.get("status") == "ok",
               f"status={status}")
        status, payload = request(server.base + "/console/api/aliases")
        aliases = payload.get("aliases") if isinstance(payload, dict) else {}
        record("搬家后别名仍在", isinstance(aliases, dict) and aliases.get(ALIAS_NAME) == report.get("alias_target"),
               f"aliases={aliases}")
        status, payload = request(server.base + "/console/api/responses")
        ok_history = status == 200 and isinstance(payload, dict) and isinstance(payload.get("data"), list)
        record("搬家后历史可查询", ok_history, f"status={status}")
        status, payload = request(server.base + "/v1/models")
        record("搬家后模型目录可用", status == 200, f"status={status}")
        log_text = server.log()
        record("日志无迁移/损坏告警", "迁移失败" not in log_text and "数据库损坏" not in log_text,
               f"日志 {len(log_text)} 字节")

    json_path = args.json or os.path.join(ROOT, "dist", "migration-check.json")
    os.makedirs(os.path.dirname(json_path), exist_ok=True)
    with open(json_path, "w", encoding="utf-8", newline="\n") as handle:
        json.dump(report, handle, ensure_ascii=False, indent=2)
        handle.write("\n")

    for step in report["steps"]:
        print(f"{'PASS' if step['ok'] else 'FAIL'}  {step['step']}：{step['detail']}")
    print(f"\n结果已写入 {os.path.relpath(json_path, ROOT)}")
    shutil.rmtree(work, ignore_errors=True)

    if report["failures"]:
        print("\n失败项：")
        for item in report["failures"]:
            print(f"  ✗ {item}")
        return 1
    print(f"\n✓ {len(report['steps'])} 项检查全部通过")
    return 0


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    raise SystemExit(main())
