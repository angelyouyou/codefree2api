# -*- coding: utf-8 -*-
"""数据可迁移性检查：数据目录搬走后能否直接用、覆盖升级会不会丢数据。

要回答的问题来自 TC-MIG-01/02/03：

- **搬家**（`TC-MIG-01/03`，Windows ↔ macOS 互相拷）：`data/` 里有没有"只能在本机用"的东西？
  典型事故是往库里或配置里写绝对路径、写平台相关的权限位/注册表引用，拷贝到另一台机器后
  要么读不到、要么读到旧机器的路径。
- **覆盖升级**（`TC-MIG-02`）：换掉二进制、数据目录不动，授权、别名、历史是否原样还在？

脚本用**同一份数据在两个不同路径、两份不同的二进制副本**上验证这两件事，并做一条针对性的
"绝对路径泄漏"扫描：把库文件和配置当字节流扫一遍，确认里面**不含**第一次运行的数据目录路径。
这条扫描是跨平台可迁移性的直接证据（真正的 macOS 运行仍需 macOS 机器，本机只能证明"数据里
没有平台/路径绑定"）。

跨平台搬家（IR-014 / SR-014-01 / A-32，v1.31 新增）分两段，在两台 runner 上分别执行：

    # 平台 A：造一份真实数据目录并打包（附带清单）
    python3 scripts/gates/check-migration.py --bin <A 平台二进制> --export dist/staging/migration/fixture.tar.gz
    # 平台 B：解包 → 用 B 平台二进制启动 → 回读别名/授权/留档
    python3 scripts/gates/check-migration.py --bin <B 平台二进制> --import dist/staging/migration/fixture.tar.gz

清单里记的是导出侧的**事实**（数据目录路径、别名映射、授权文件 sha256、留档行数），
导入侧拿它当期望值，不写死任何平台假设。

用法：
    python3 scripts/gates/check-migration.py --bin dist/bin/windows-amd64/codefree2api-server.exe
"""
import hashlib
import platform
import sqlite3
import tarfile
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

# 脚本位于 scripts/<子目录>/，公共模块 layout.py 仍在 scripts/：把上一级加入 sys.path。
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT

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
    """等 /healthz 返回 200（真正就绪）；一直 503 时按"进程活着"返回。

    与 build-matrix 同一口径：必须等 200，不能"有应答就继续"。数据库打开到首个健康
    快照之间有几毫秒空窗，快机器会抢在空窗里拿到 503，随后立刻查 /v1/models 就是 503
    "未返回模型"——看起来像模型目录坏了，其实只是问早了。

    默认 60 s，可用 CODEFREE_WAIT_READY 放宽。写死 15 s 会让 CI 机器上"刚链接出来的
    二进制 + 冷缓存"变成稳定失败，而本机一直是绿的。
    """
    if deadline is None:
        deadline = READY_DEADLINE
    limit = time.time() + deadline
    answered = False
    while time.time() < limit:
        status, _ = request(base + "/healthz", timeout=1.0)
        if status == 200:
            return True
        if status is not None:
            answered = True
        time.sleep(0.2)
    return answered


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


def count_rows(db_path, table):
    """数一张表的行数；库不存在或表不存在时返回 None（由调用方判失败）。"""
    if not os.path.exists(db_path):
        return None
    try:
        with sqlite3.connect(db_path) as conn:
            return conn.execute("SELECT COUNT(*) FROM " + table).fetchone()[0]
    except sqlite3.Error:
        return None


def export_fixture(binary, out_path):
    """造一份真实数据目录并打包：别名、授权文件、留档都要有内容，否则导入侧验不出东西。"""
    work = tempfile.mkdtemp(prefix="cf-mig-export-")
    data_dir = os.path.join(work, "data")
    os.makedirs(data_dir)
    auth_path = os.path.join(data_dir, "codefree-auth.json")
    with open(auth_path, "w", encoding="utf-8", newline="\n") as handle:
        json.dump(AUTH_TEMPLATE, handle, ensure_ascii=False, indent=2)

    steps = []
    with Server(binary, data_dir) as server:
        status, models = request(server.base + "/v1/models")
        catalog = [item.get("id") for item in (models.get("data") or [])] if isinstance(models, dict) else []
        if status != 200 or not catalog:
            # runner 是干净机器：冷启动时目录可能还没装好。等一会儿再要一次，
            # 拿不到才认输——但要说清楚拿到的是什么。
            status, models = request(server.base + "/v1/models", timeout=20.0)
            catalog = [item.get("id") for item in (models.get("data") or [])] if isinstance(models, dict) else []
        if status != 200 or not catalog:
            raise SystemExit("导出失败：/v1/models 未返回模型（status=%s，body=%s）"
                             % (status, str(models)[:200]))
        target = catalog[0]
        status, _ = request(server.base + "/console/api/aliases", "PUT", {"aliases": {ALIAS_NAME: target}})
        steps.append(("写入别名", status == 200, "status=%d target=%s" % (status, target)))
        # 造一条留档：/v1/responses + store=true 才会写 responses 表。
        # 没有凭据的机器上，网关可能要先去上游换令牌才失败，3 秒超时太短。
        status, detail = request(server.base + "/v1/responses", "POST",
                                 {"model": target, "input": [{"role": "user", "content": "mig"}],
                                  "store": True}, timeout=20.0)
        # status=None 表示连响应都没拿到（连接被重置/超时）。在无凭据的 runner 上这是
        # 正常分支：本脚本要验的是"数据目录能不能搬"，不是"上游通不通"。
        steps.append(("写入一条留档", status in (200, 502) or status is None,
                      "status=%s%s" % (status, "（无响应，按本机无凭据处理）" if status is None
                                       else "（502=本机无凭据，属预期）" if status == 502 else "")))

    db_path = None
    for name in os.listdir(data_dir):
        if name.endswith(".db"):
            db_path = os.path.join(data_dir, name)
    rows = count_rows(db_path, "responses") if db_path else None
    steps.append(("导出侧数据库存在", db_path is not None, "db=%s" % (os.path.basename(db_path) if db_path else "无")))
    if db_path and not rows:
        # 没有真实凭据时上游不会给响应，留档表自然是空的；直接按网关自己的 schema 写一行，
        # 让"跨平台之后留档还在"这件事有可断言的对象（本脚本验的是数据可搬迁，不是 API 可用）。
        with sqlite3.connect(db_path) as conn:
            conn.execute(
                "INSERT INTO responses (id, created_at, model, request_json, response_json, previous_response_id)"
                " VALUES (?, ?, ?, ?, ?, NULL)",
                ("mig-fixture-1", int(time.time() * 1000), target, "{}", "{}"))
            conn.commit()
        rows = count_rows(db_path, "responses")
        steps.append(("导出侧预置一条留档", rows == 1, "行数=%s" % rows))

    with open(auth_path, "rb") as handle:
        auth_sha = hashlib.sha256(handle.read()).hexdigest()

    manifest = {
        "schema": 1,
        "platform": {"system": platform.system(), "machine": platform.machine(),
                     "release": platform.release()},
        "exported_at": time.strftime("%Y-%m-%d %H:%M"),
        "data_dir": data_dir,
        "alias": {"name": ALIAS_NAME, "target": target},
        "auth_sha256": auth_sha,
        "responses_rows": rows,
        "binary": os.path.basename(binary),
    }

    os.makedirs(os.path.dirname(os.path.abspath(out_path)), exist_ok=True)
    with tarfile.open(out_path, "w:gz") as tar:
        tar.add(data_dir, arcname="data")
    with open(out_path + ".json", "w", encoding="utf-8", newline="\n") as handle:
        json.dump(manifest, handle, ensure_ascii=False, indent=2)

    print("导出完成：%s（%d 字节）+ 清单 %s.json" % (out_path, os.path.getsize(out_path), out_path))
    for name, ok, detail in steps:
        print("%s  %s：%s" % ("PASS" if ok else "FAIL", name, detail))
    shutil.rmtree(work, ignore_errors=True)
    if not all(ok for _, ok, _ in steps):
        return 1
    return 0


def import_fixture(binary, fixture_path, expect_fail=False):
    """解包一份**别的平台**导出的数据目录，用本平台的二进制启动并逐项回读。

    这是 IR-014 的核心断言：跨平台之后，别名/授权/留档仍然可读，且数据里没有绑定导出侧的
    绝对路径。失败要能说清是哪一项，所以每项独立记录。
    """
    manifest_path = fixture_path + ".json"
    if not os.path.exists(manifest_path):
        print("缺少清单 %s（导出侧必须生成它）" % manifest_path)
        return 1
    with open(manifest_path, encoding="utf-8") as handle:
        manifest = json.load(handle)

    work = tempfile.mkdtemp(prefix="cf-mig-import-")
    steps = []

    def record(name, ok, detail):
        steps.append({"step": name, "ok": bool(ok), "detail": detail})

    try:
        with tarfile.open(fixture_path, "r:gz") as tar:
            try:
                tar.extractall(work, filter="data")
            except TypeError:  # Python < 3.11 没有 filter 参数
                tar.extractall(work)
        data_dir = os.path.join(work, "data")
        record("解包出 data/", os.path.isdir(data_dir), data_dir)
        if not os.path.isdir(data_dir):
            raise SystemExit("解包失败：没有 data/ 目录")

        # 授权文件必须字节级一致：搬家不该改写凭据（改写等于让用户重新登录）。
        auth_path = os.path.join(data_dir, "codefree-auth.json")
        actual_sha = None
        if os.path.exists(auth_path):
            with open(auth_path, "rb") as handle:
                actual_sha = hashlib.sha256(handle.read()).hexdigest()
        record("授权文件原样保留", actual_sha == manifest.get("auth_sha256"),
               "期望 %s… 实际 %s…" % (str(manifest.get("auth_sha256"))[:12], str(actual_sha)[:12]))

        leaked = scan_for_paths(data_dir, manifest.get("data_dir") or "")
        record("数据内不含导出侧绝对路径", not leaked,
               "未发现路径绑定" if not leaked else "以下文件含旧路径：%s" % leaked)

        with Server(binary, data_dir) as server:
            status, payload = request(server.base + "/healthz")
            record("导入后启动 /healthz", status == 200 and isinstance(payload, dict)
                   and payload.get("status") == "ok", "status=%d" % status)
            status, models = request(server.base + "/v1/models")
            record("导入后模型目录可用", status == 200 and bool((models or {}).get("data")),
                   "status=%d 条数=%d" % (status, len((models or {}).get("data") or [])))
            status, payload = request(server.base + "/console/api/aliases")
            aliases = payload.get("aliases") if isinstance(payload, dict) else {}
            want = manifest.get("alias") or {}
            record("导入后别名仍在", isinstance(aliases, dict)
                   and aliases.get(want.get("name")) == want.get("target"),
                   "期望 %s→%s，实际 %s" % (want.get("name"), want.get("target"), aliases))
            status, payload = request(server.base + "/console/api/responses")
            record("导入后留档可查询", status == 200 and isinstance((payload or {}).get("data"), list),
                   "status=%d" % status)
            log_text = server.log()
            record("日志无迁移/损坏告警", "迁移失败" not in log_text and "数据库损坏" not in log_text,
                   "日志 %d 字节" % len(log_text))

        db_path = None
        for name in os.listdir(data_dir):
            if name.endswith(".db"):
                db_path = os.path.join(data_dir, name)
        rows = count_rows(db_path, "responses") if db_path else None
        record("导入后留档行数不减少",
               rows is not None and (manifest.get("responses_rows") or 0) <= rows,
               "导出侧 %s 条，导入后 %s 条" % (manifest.get("responses_rows"), rows))
    finally:
        shutil.rmtree(work, ignore_errors=True)

    print("导入 %s（导出自 %s/%s）" %
          (os.path.basename(fixture_path), manifest["platform"]["system"], manifest["platform"]["machine"]))
    for step in steps:
        print("%s  %s：%s" % ("PASS" if step["ok"] else "FAIL", step["step"], step["detail"]))
    failed = [step for step in steps if not step["ok"]]
    if expect_fail:
        # 负向对照：清单被篡改（例如别名目标改掉）时，导入**必须**失败。
        # 如果它照样全绿，说明这些断言根本没在判东西。
        if failed:
            print("\n✓ 负向对照成立：篡改后的清单被识别出 %d 项不一致" % len(failed))
            return 0
        print("\n✗ 负向对照失败：篡改后的清单居然全部通过")
        return 1
    if failed:
        print("\n✗ 跨平台导入未通过 %d/%d 项" % (len(failed), len(steps)))
        return 1
    print("\n✓ 跨平台导入 %d 项全部通过" % len(steps))
    return 0


def main():
    parser = argparse.ArgumentParser(description="数据目录搬移与覆盖升级检查")
    parser.add_argument("--bin", required=True, help="被测网关二进制")
    parser.add_argument("--json", help="结果 JSON 路径（默认 dist/reports/migration-check.json）")
    parser.add_argument("--export", metavar="TAR", help="导出可跨平台搬运的数据目录（附带 .json 清单）")
    parser.add_argument("--import", dest="import_path", metavar="TAR", help="导入别的平台导出的 tar")
    parser.add_argument("--expect-fail", action="store_true",
                        help="负向对照：要求这次导入**失败**（配合被篡改的清单使用）")
    args = parser.parse_args()

    if args.export:
        return export_fixture(os.path.abspath(args.bin), args.export)
    if args.import_path:
        return import_fixture(os.path.abspath(args.bin), args.import_path, expect_fail=args.expect_fail)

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

    json_path = args.json or os.path.join(layout.REPORT, "migration-check.json")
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
