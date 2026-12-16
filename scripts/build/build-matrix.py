# -*- coding: utf-8 -*-
"""构建矩阵：交叉编译四平台制品，校验制品元数据，并在本机冒烟。

为什么要有这个脚本：`make build-all` 只证明"命令没报错"，而制品是不是真的对应
`GOOS/GOARCH`、是不是真的 `CGO_ENABLED=0`、是不是真能起来，都需要额外证据。
交叉编译最容易出的事故是"四个制品其实是同一个架构"或"某个目标悄悄用了 cgo"，
这类问题在目标平台上才炸，越晚发现越贵。

脚本做四件事：

1. **构建**：windows/amd64、windows/arm64、darwin/amd64、darwin/arm64，统一
   `CGO_ENABLED=0 -trimpath -ldflags "-s -w -X main.version=<ver>"`；
   若设置了 `CODEFREE_SIGNING_SECRET`，同时把全局签名密钥注入发布二进制。
2. **元数据校验**：用 `go version -m` 读出每个制品内嵌的 build settings，断言
   `GOOS`/`GOARCH` 与目标一致、`CGO_ENABLED=0`；再按文件头魔数确认格式
   （Windows 是 `MZ`，macOS 是 Mach-O）。
3. **本机冒烟**：只对"能在这台机器上跑"的制品执行——`-version` 输出、
   起服务、`/healthz` 200、`/v1/models` 非空、优雅退出。跨平台制品只验构建与元数据，
   运行时行为留给目标平台（文档里必须写清这条边界）。
4. **留证**：sha256 + 字节数 + 元数据写成 JSON 与 Markdown 表，供文档引用。

用法：
    python3 scripts/build/build-matrix.py
    python3 scripts/build/build-matrix.py --version 1.9.0 --markdown docs/reports/build-matrix.md
"""
import argparse
import hashlib
import json
import os
import shutil
import socket
import subprocess
import sys
from datetime import datetime
import tempfile
import time
import urllib.error
import urllib.request

# 脚本位于 scripts/<子目录>/，公共模块 layout.py 仍在 scripts/：把上一级加入 sys.path。
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
SRC = os.path.join(ROOT, "src")
DIST = layout.DIST

# 目标矩阵：与《设计文档》§11.1 的制品矩阵一一对应（顺序即报告顺序）。
TARGETS = [
    (goos, arch, layout.server_name(goos))
    for goos, arch in (("windows", "amd64"), ("windows", "arm64"),
                       ("darwin", "amd64"), ("darwin", "arm64"))
]

MAGIC = {
    "windows": b"MZ",
    "darwin": b"\xcf\xfa\xed\xfe",  # Mach-O 64 位小端（arm64/amd64 均可能，兜底见下）
}

# 发布构建注入的全局签名密钥变量；源码里保持空值，CI Secret 只进构建参数。
SIGNING_SECRET_LDFLAG = "codefree2api/internal/upstream.CompiledSigningSecret"


def signing_secret_ldflag():
    """把 CI 注入的签名密钥转成 -X 参数；本地无 Secret 时返回空串。"""
    secret = os.environ.get("CODEFREE_SIGNING_SECRET", "").strip()
    if not secret:
        return ""
    return f" -X {SIGNING_SECRET_LDFLAG}={secret}"


def go_binary(explicit):
    """定位 go 可执行文件：优先命令行，其次 PATH。"""
    if explicit:
        return explicit
    found = shutil.which("go")
    if not found:
        raise SystemExit("找不到 go：请用 --go 指定，或把 Go 加进 PATH")
    return found


def run(cmd, cwd=None, env=None, timeout=600):
    """执行命令并返回 CompletedProcess；失败时把 stderr 带进异常信息。"""
    return subprocess.run(
        cmd, cwd=cwd, env=env, timeout=timeout,
        stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
    )


def build_target(go, target_os, arch, name, version):
    """构建单个目标，返回制品路径。"""
    out_dir = layout.bin_dir(target_os, arch)
    os.makedirs(out_dir, exist_ok=True)
    out = os.path.join(out_dir, name)
    env = dict(os.environ)
    env.update({"CGO_ENABLED": "0", "GOOS": target_os, "GOARCH": arch})
    ldflags = f"-s -w -X main.version={version}{signing_secret_ldflag()}"
    proc = run([go, "build", "-trimpath", "-ldflags", ldflags, "-o", out, "./cmd/server"],
               cwd=SRC, env=env)
    if proc.returncode != 0:
        raise SystemExit(f"[构建失败] {target_os}/{arch}\n{proc.stdout}")
    return out


def sha256_of(path):
    """算制品摘要，用于发布校验（TC-BLD-05 同源）。"""
    digest = hashlib.sha256()
    with open(path, "rb") as handle:
        for chunk in iter(lambda: handle.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def build_settings(go, path):
    """读 `go version -m` 里内嵌的 build settings（GOOS/GOARCH/CGO_ENABLED 等）。"""
    proc = run([go, "version", "-m", path])
    settings = {}
    for line in proc.stdout.splitlines():
        fields = line.strip().split("\t")
        if len(fields) >= 2 and "=" in fields[-1] and not fields[-1].startswith("build\t"):
            key, _, value = fields[-1].partition("=")
            settings[key] = value
    return settings


def check_format(path, target_os):
    """按文件头魔数确认制品格式，防止"四个制品其实是同一个架构"这类事故。"""
    with open(path, "rb") as handle:
        head = handle.read(4)
    if target_os == "windows":
        return head[:2] == MAGIC["windows"], head[:2].hex()
    # macOS：64 位 Mach-O 可能是 0xfeedfacf（大小端各一）或通用二进制 0xcafebabe。
    ok = head in (b"\xcf\xfa\xed\xfe", b"\xfe\xed\xfa\xcf", b"\xca\xfe\xba\xbe")
    return ok, head.hex()


def free_port():
    """拿一个当前空闲的端口（bind 后立即释放，交给子进程用）。"""
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def fetch(url, timeout=2.0):
    """GET 一个本地 URL，返回 (状态码, 文本)；连接失败返回 (None, 原因)。"""
    try:
        with urllib.request.urlopen(url, timeout=timeout) as response:
            return response.status, response.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as err:  # 非 2xx 也带 body，需要读出来判定
        return err.code, err.read().decode("utf-8", "replace")
    except Exception as err:  # noqa: BLE001 - 网络层什么都可能发生，这里只做记录
        return None, str(err)


READY_DEADLINE = float(os.environ.get("CODEFREE_WAIT_READY", "60"))


def wait_ready(base, deadline=None):
    """等 /healthz 返回 200（真正就绪）；只有一直 503 时才按"进程活着"返回。

    这里必须等 200，不能"有任何响应就算就绪"：数据库打开与首个健康快照之间有一小段
    空窗，快机器（macOS arm64）会稳定抢在空窗里读到 503，而慢机器（Windows + Defender）
    恰好躲过去——那是最难查的一类"换台机器就红"。等不到 200 但 TCP 有应答时仍返回 True，
    让断言把 503 报成健康问题（而不是被误判成"没起来"）。

    默认 60 s 而不是 15 s：CI 机器上首次运行一个刚链接出来的二进制，冷缓存 +
    Defender 扫描 + `-race` 解析可以让启动慢到十几秒。写死 15 s 的后果是本机一直绿、
    runner 上稳定红——那读起来像"产品起不来"，其实只是预算不够。用
    CODEFREE_WAIT_READY 可以在特别慢的机器上继续放宽。
    """
    if deadline is None:
        deadline = READY_DEADLINE
    limit = time.time() + deadline
    answered = False
    while time.time() < limit:
        status, _ = fetch(base + "/healthz", timeout=1.0)
        if status == 200:
            return True
        if status is not None:
            answered = True
        time.sleep(0.2)
    return answered


def startup_diag(proc):
    """就绪失败时给出能读的原因：退出码 + 子进程输出尾部。

    只打印"未就绪"是不够的——那个二进制到底崩了、还是只是慢，一行输出就能分开。
    """
    if proc is None:
        return "进程未创建"
    if proc.poll() is None:
        return "进程仍在运行但 /healthz 在 %.0f s 内无应答（可能只是慢，可用 CODEFREE_WAIT_READY 放宽）" % READY_DEADLINE
    tail = ""
    try:
        out, _ = proc.communicate(timeout=5)
        out = (out or "").strip().splitlines()
        tail = out[-1] if out else "（无输出）"
    except Exception:  # noqa: BLE001
        tail = "（读取输出失败）"
    return "进程已退出（exit=%s）：%s" % (proc.returncode, tail[:160])


def emulation_prefix(go, target_os, arch):
    """非宿主架构能不能在这台机器上真跑？能跑就给出前缀命令。

    为什么要做这件事：以前"跨平台制品"只验了元数据（文件头、格式、摘要），报告里写
    "无法运行"，读的人很容易把它当成"跨平台没测"。实际上 macOS runner 上的
    **Rosetta 2 可以直接跑 darwin/amd64 制品**——这台机器能跑，只是需要一个前缀。
    凡是这台机器真能跑的，就不该再记成"无法运行"。

    返回 ``(前缀列表, 说明)``；跑不了则 ``(None, 原因)``。原因要能读，因为它会进报告。
    """
    host_os = run([go, "env", "GOOS"]).stdout.strip()
    host_arch = run([go, "env", "GOARCH"]).stdout.strip()
    if (target_os, arch) == (host_os, host_arch):
        return [], "本机架构"
    if target_os == "darwin" and host_os == "darwin" and host_arch == "arm64" and arch == "amd64":
        # Rosetta 是否真的装了不能靠猜：跑一个系统命令试一次，失败就当没有。
        probe = run(["arch", "-x86_64", "/usr/bin/true"])
        if probe.returncode == 0:
            return ["arch", "-x86_64"], "Rosetta 2（darwin/amd64 制品跑在 arm64 宿主上）"
        return None, "宿主是 darwin/arm64，但没有 Rosetta 2，无法运行 darwin/amd64 制品"
    if target_os == "darwin" and host_os == "darwin" and host_arch == "amd64" and arch == "arm64":
        return None, "宿主是 darwin/amd64（Intel），没有运行 darwin/arm64 制品的手段"
    if target_os == "windows" and host_os == "windows" and arch != host_arch:
        return None, f"宿主是 windows/{host_arch}，没有运行 windows/{arch} 制品的手段"
    return None, f"本机是 {host_os}/{host_arch}，无法运行 {target_os}/{arch} 制品"


def smoke(go, path, target_os, arch):
    """在能运行的目标上冒烟：版本输出、启动、健康、模型、退出。

    非宿主架构先问 `emulation_prefix`：macOS runner 上的 Rosetta 能跑 amd64 制品，
    这种"能跑"必须跑，否则报告里的"无法运行"会掩盖真实的运行时差异（IR-019 的对拍
    就依赖三平台各跑一次）。真跑不了的才记 `skipped` 并写明原因。
    """
    result = {"ran": False, "reason": ""}
    prefix, how = emulation_prefix(go, target_os, arch)
    if prefix is None:
        result["reason"] = how
        return result
    result["ran"] = True
    result["how"] = how

    def invoke(argv):
        return run(prefix + argv)

    version_proc = invoke([path, "-version"])
    result["version_ok"] = version_proc.returncode == 0
    result["version_out"] = version_proc.stdout.strip().splitlines()[-1] if version_proc.stdout.strip() else ""
    if not result["version_ok"]:
        result["reason"] = "`-version` 执行失败"
        return result

    port = free_port()
    data_dir = tempfile.mkdtemp(prefix="cf-build-matrix-")
    proc = None
    try:
        proc = subprocess.Popen(
            prefix + [path, "-listen-addr", f"127.0.0.1:{port}", "-data-dir", data_dir],
            stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
        )
        base = f"http://127.0.0.1:{port}"
        result["ready"] = wait_ready(base)
        if not result["ready"]:
            result["reason"] = startup_diag(proc)
        if result["ready"]:
            status, body = fetch(base + "/healthz")
            payload = json.loads(body) if status and body.strip().startswith("{") else {}
            result["healthz_status"] = status
            result["healthz_ok"] = status == 200 and payload.get("status") == "ok"
            status, body = fetch(base + "/v1/models")
            result["models_status"] = status
            try:
                models = json.loads(body).get("data") or []
            except Exception:  # noqa: BLE001 - 非法 JSON 直接当 0 条，由断言报错
                models = []
            result["models_count"] = len(models)
            result["models_ok"] = status == 200 and len(models) > 0
        # 退出：POSIX 用 SIGTERM 验优雅退出（TC-OPS-01）；Windows 只能强杀，
        # 平台没有可捕获的 SIGTERM，所以这里不把退出码当断言。
        if os.name == "nt":
            proc.terminate()
            result["shutdown"] = "terminate（Windows 无法投递 SIGTERM，退出码不断言）"
        else:
            proc.terminate()
            try:
                proc.wait(timeout=15)
            except subprocess.TimeoutExpired:
                proc.kill()
            result["shutdown"] = "SIGTERM"
            result["exit_code"] = proc.returncode
            result["exit_ok"] = proc.returncode == 0
        return result
    finally:
        if proc is not None and proc.poll() is None:
            proc.kill()
            proc.wait(timeout=10)
        shutil.rmtree(data_dir, ignore_errors=True)


def main():
    parser = argparse.ArgumentParser(description="四平台构建矩阵 + 制品元数据校验 + 本机冒烟")
    parser.add_argument("--go", help="go 可执行文件路径（默认用 PATH 里的 go）")
    parser.add_argument("--version", default=layout.default_version(), help="写入制品的版本号（-X main.version）")
    parser.add_argument("--json", help="把结果写成 JSON（默认 dist/reports/build-matrix.json）")
    parser.add_argument("--markdown", help="把结果写成 Markdown 表（供文档引用）")
    parser.add_argument("--skip-smoke", action="store_true", help="只构建与校验元数据，不启动服务")
    args = parser.parse_args()

    go = go_binary(args.go)
    rows = []
    failures = []

    for target_os, arch, name in TARGETS:
        path = build_target(go, target_os, arch, name, args.version)
        settings = build_settings(go, path)
        ok_magic, magic_hex = check_format(path, target_os)
        row = {
            "target": f"{target_os}/{arch}",
            "path": os.path.relpath(path, ROOT).replace("\\", "/"),
            "bytes": os.path.getsize(path),
            "sha256": sha256_of(path),
            "goos": settings.get("GOOS", ""),
            "goarch": settings.get("GOARCH", ""),
            "cgo": settings.get("CGO_ENABLED", ""),
            "vcs": settings.get("vcs.revision", ""),
            "magic": magic_hex,
            "format_ok": ok_magic,
        }
        row["meta_ok"] = row["goos"] == target_os and row["goarch"] == arch and row["cgo"] == "0"
        row["smoke"] = {"ran": False, "reason": "已跳过（--skip-smoke）"} if args.skip_smoke \
            else smoke(go, path, target_os, arch)
        if not row["meta_ok"]:
            failures.append(f"{row['target']} 元数据不符：GOOS={row['goos']} GOARCH={row['goarch']} CGO={row['cgo']}")
        if not ok_magic:
            failures.append(f"{row['target']} 文件头不像 {target_os} 制品（{magic_hex}）")
        if row["smoke"].get("ran") and not (
            row["smoke"].get("healthz_ok") and row["smoke"].get("models_ok")
        ):
            failures.append(f"{row['target']} 冒烟失败：{json.dumps(row['smoke'], ensure_ascii=False)}")
        rows.append(row)

    report = {"version": args.version, "go": run([go, "version"]).stdout.strip(), "rows": rows}
    json_path = args.json or os.path.join(layout.REPORT, "build-matrix.json")
    os.makedirs(os.path.dirname(json_path), exist_ok=True)
    with open(json_path, "w", encoding="utf-8", newline="\n") as handle:
        json.dump(report, handle, ensure_ascii=False, indent=2)
        handle.write("\n")

    print(f"Go：{report['go']}")
    print(f"{'目标':<16}{'字节':>12}  {'CGO':<4}{'元数据':<8}{'格式':<6}冒烟")
    for row in rows:
        smoke_state = "跳过" if not row["smoke"].get("ran") else (
            "通过" if row["smoke"].get("healthz_ok") and row["smoke"].get("models_ok") else "失败"
        )
        print(f"{row['target']:<16}{row['bytes']:>12}  {row['cgo']:<4}"
              f"{'OK' if row['meta_ok'] else 'FAIL':<8}{'OK' if row['format_ok'] else 'FAIL':<6}{smoke_state}")
    print(f"结果已写入 {os.path.relpath(json_path, ROOT)}")

    if args.markdown:
        write_markdown(args.markdown, report)
        print(f"Markdown 已写入 {os.path.relpath(args.markdown, ROOT)}")

    if failures:
        print("\n失败项：")
        for item in failures:
            print(f"  ✗ {item}")
        return 1
    print("\n✓ 四平台制品构建成功，元数据与格式校验通过" +
          ("；本机目标冒烟通过" if any(r["smoke"].get("ran") for r in rows) else "；无本机可运行目标"))
    return 0


def write_markdown(path, report):
    """生成给文档引用的表格；"未执行"与"通过"必须能一眼区分。"""
    # 生成时间必须写在表里：没有时间戳的"全绿"无法判断是不是三天前的旧报告。
    stamp = datetime.now().astimezone().strftime("%Y-%m-%d %H:%M:%S %z")
    lines = [
        "# 构建矩阵（四平台制品元数据校验）",
        "",
        f"> 生成于 `{stamp}`；由 `scripts/build/build-matrix.py` 自动生成，勿手改。",
        "> 判据：读 `go version -m` 断言内嵌 GOOS/GOARCH 与 CGO_ENABLED=0，按文件头魔数确认格式，"
        "本机架构可运行的目标再跑一次启动冒烟。",
        "",
        "| 目标 | 字节 | sha256（前 16） | GOOS/GOARCH | CGO | 格式 | 本机运行 |",
        "|---|---|---|---|---|---|---|",
    ]
    for row in report["rows"]:
        if not row["smoke"].get("ran"):
            runtime = f"未执行（{row['smoke'].get('reason', '')}）"
        elif row["smoke"].get("healthz_ok") and row["smoke"].get("models_ok"):
            runtime = (f"通过：`/healthz` {row['smoke'].get('healthz_status')}、"
                       f"`/v1/models` {row['smoke'].get('models_count')} 条、"
                       f"{row['smoke'].get('shutdown')}")
            how = row["smoke"].get("how") or ""
            if how and how != "本机架构":
                # 模拟运行必须显式标注：它证明了"制品在这个架构上能跑"，
                # 但不能被读成"宿主原生架构已验证"。
                runtime = f"通过（{how}）：`/healthz` {row['smoke'].get('healthz_status')}、"                           f"`/v1/models` {row['smoke'].get('models_count')} 条"

        else:
            runtime = "失败"
        lines.append(
            f"| `{row['target']}` | {row['bytes']} | `{row['sha256'][:16]}` | "
            f"{row['goos']}/{row['goarch']} | {row['cgo']} | "
            f"{'ok' if row['format_ok'] else 'bad'}（{row['magic']}） | {runtime} |"
        )
    os.makedirs(os.path.dirname(path) or ".", exist_ok=True)
    with open(path, "w", encoding="utf-8", newline="\n") as handle:
        handle.write("\n".join(lines) + "\n")


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    raise SystemExit(main())
