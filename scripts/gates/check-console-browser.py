#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""控制台的真实浏览器回归：证明 app.js 在真浏览器里能跑完，而不是只在 jsdom 里过。

为什么必须有这一步：`tests/console` 用的是 jsdom，它没有真正的布局、样式与 Chromium 的
DOM 实现。历史上这类差异踩过两次——一次是 `.js` 的 MIME 被宿主注册表当成 `text/plain`
（页面白屏，jsdom 看不出来），一次是相对路径解析依赖 `<base>` 行为。两次都只在真浏览器里
暴露。所以这里起一个真服务，用本机 Chromium 内核（Edge/Chrome）无头加载 `/console/`。

判据不是「页面有 HTML」——静态 index.html 本来就有。判据是**首屏的加载占位被 JS 换掉了**：
`index.html` 里 `#recentActivity` 静态内容写的是「正在加载最近请求…」，只有 app.js 执行
完 fetch 回调之后才会变成记录列表或「暂无记录」/「加载失败」。占位还在 = 脚本没跑或报了错。

用法：
    python scripts/gates/check-console-browser.py
    python scripts/gates/check-console-browser.py --exe dist/bin/windows-amd64/codefree2api-server.exe
    python scripts/gates/check-console-browser.py --self-test      # 负向对照：断言检查本身会失败

退出码：0 通过；1 失败；3 环境里没有浏览器（记为跳过，不算失败）。
"""

import argparse
import glob
import os
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request

for _stream in (sys.stdout, sys.stderr):
    try:
        _stream.reconfigure(encoding="utf-8", errors="replace")
    except Exception:  # noqa: BLE001
        pass

# 脚本位于 scripts/<子目录>/，公共模块 layout.py 仍在 scripts/：把上一级加入 sys.path。
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
PLACEHOLDER = "正在加载最近请求"


def find_browser():
    """找一个 Chromium 内核的可执行文件；找不到返回 None。"""
    candidates = []
    if sys.platform == "win32":
        for base in (os.environ.get("ProgramFiles(x86)", ""), os.environ.get("ProgramFiles", "")):
            if not base:
                continue
            candidates += [
                os.path.join(base, "Microsoft", "Edge", "Application", "msedge.exe"),
                os.path.join(base, "Google", "Chrome", "Application", "chrome.exe"),
            ]
    elif sys.platform == "darwin":
        candidates = [
            "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
            "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
            "/Applications/Chromium.app/Contents/MacOS/Chromium",
        ]
    else:
        for name in ("google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge"):
            found = shutil.which(name)
            if found:
                candidates.append(found)
    for path in candidates:
        if path and os.path.exists(path):
            return path
    return None


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def wait_health(port, timeout=None, proc=None):
    # 60s 默认值与 build-matrix.py / check-migration.py 保持一致：runner 上"刚链接的二进制 +
    # 冷缓存 + 首次扫描"比本机慢得多，20s 会稳定误报成"服务没起来"。可用
    # CODEFREE_WAIT_READY 覆盖。
    if timeout is None:
        timeout = float(os.environ.get("CODEFREE_WAIT_READY", "60"))
    deadline = time.time() + timeout
    while time.time() < deadline:
        if proc is not None and proc.poll() is not None:
            return False
        try:
            with urllib.request.urlopen("http://127.0.0.1:%d/healthz" % port, timeout=1) as resp:
                if resp.status == 200:
                    return True
        except Exception:  # noqa: BLE001 - 还没起来；503 也会抛 HTTPError
            pass
        # 无条件睡：503 走 except 分支、TCP 已通但未就绪时不会命中 continue，
        # 漏掉这一句就会变成"忙等 60 秒把 CPU 烧完"。
        time.sleep(0.2)
    return False


def start_gateway(exe, port, data_dir, workdir):
    """起网关，并把子进程输出写文件——失败时要能说清"为什么没起来"。

    直接把 stdout/stderr 丢 DEVNULL 是这类脚本最常见的坑：CI 上只会看到
    「服务没起来」，而真正的原因（端口、配置、权限、缺库）全被吞掉。
    """
    log_path = os.path.join(workdir, "gateway.out")
    handle = open(log_path, "w+b")
    proc = subprocess.Popen(
        [exe, "-listen-addr", "127.0.0.1:%d" % port, "-data-dir", data_dir],
        stdout=handle,
        stderr=subprocess.STDOUT,
    )
    return proc, handle, log_path


def dump_gateway_log(path, tail=20):
    try:
        with open(path, "r", encoding="utf-8", errors="replace") as handle:
            lines = handle.read().splitlines()
    except OSError as exc:
        print("  （读不到网关输出：%s）" % exc)
        return
    print("  网关输出尾部（%d 行）：" % min(tail, len(lines)))
    for line in lines[-tail:]:
        print("    " + line)


def find_exe():
    for path in (
        layout.host_bin(),
        os.path.join(layout.bin_dir(), "codefree2api-server.exe"),
    ):
        if os.path.exists(path):
            return path
    return None


def build_exe(go, workdir):
    """没有现成产物时现场构建一个。

    CI 的 coverage job 拿不到 build job 的 dist（不同 runner、不传 artifact），
    所以这里允许用 `--go` 现场编一份；编不出来就返回 None，让上层记环境跳过。
    """
    if not go:
        return None
    if not os.path.exists(go) and not shutil.which(go):
        return None
    out = os.path.join(workdir, "codefree2api-server")
    if sys.platform == "win32":
        out += ".exe"
    proc = subprocess.run(
        [go, "build", "-trimpath", "-o", out, "./cmd/server"],
        cwd=os.path.join(ROOT, "src"),
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    if proc.returncode != 0 or not os.path.exists(out):
        print("  现场构建失败：%s" % (proc.stderr or "").strip().splitlines()[-3:])
        return None
    return out


def dump_dom(browser, url, workdir):
    """无头加载 URL 并返回 (渲染后的 DOM, 浏览器 stderr)。"""
    profile = os.path.join(workdir, "browser-profile")
    argv = [
        browser,
        "--headless=new",
        "--disable-gpu",
        "--disable-extensions",
        "--no-first-run",
        "--no-default-browser-check",
        "--user-data-dir=" + profile,
        "--virtual-time-budget=8000",
        "--dump-dom",
        url,
    ]
    proc = subprocess.run(
        argv,
        capture_output=True,
        timeout=90,
        encoding="utf-8",
        errors="replace",
    )
    return proc.stdout or "", proc.stderr or "", proc.returncode


class Report:
    """收集结果，最后统一打印。"""

    def __init__(self):
        self.ok = []
        self.bad = []

    def check(self, name, cond, detail=""):
        (self.ok if cond else self.bad).append(name.strip())
        print("  %s %s%s" % ("OK  " if cond else "FAIL", name, "  [%s]" % detail if detail else ""))
        return bool(cond)

    def finish(self):
        print()
        print("通过 %d，失败 %d" % (len(self.ok), len(self.bad)))
        if self.bad:
            print("失败项：" + "；".join(self.bad))
            return 1
        return 0


def assertions(dom, report, expect_ok=True):
    """对渲染结果做判定；expect_ok=False 时全部反向（负向对照用）。"""
    has_title = 'id="viewTitle"' in dom
    placeholder_gone = PLACEHOLDER not in dom
    # 「占位消失」单独看会在任意非控制台页面上恒真（那些页面本来就没有占位），
    # 所以必须和控制台骨架绑在一起判，否则负向对照会漏一条。
    placeholder_ok = has_title and placeholder_gone
    has_activity = bool(re.search(r'id="recentActivity"[^>]*>.{0,400}?(activity-item|activity-empty)', dom, re.S))
    has_script_tag = "/console/app.js" in dom
    report.check("页面骨架渲染出来（#viewTitle）", has_title == expect_ok, "找到 viewTitle" if has_title else "没找到")
    report.check(
        "加载占位被 JS 替换掉（app.js 真跑完了）",
        placeholder_ok == expect_ok,
        "占位已消失" if placeholder_ok else "占位还在或页面根本不是控制台",
    )
    report.check(
        "最近请求区域落到列表或空态",
        has_activity == expect_ok,
        "有 activity-item/activity-empty" if has_activity else "只有占位",
    )
    report.check("app.js 以绝对路径引用", has_script_tag == expect_ok, "/console/app.js" if has_script_tag else "缺失")


def main(argv=None):
    ap = argparse.ArgumentParser(description="用真实浏览器回归控制台")
    ap.add_argument("--exe", default=None, help="网关可执行文件（默认找 dist/bin/<本机平台>）")
    ap.add_argument("--browser", default=None, help="指定浏览器可执行文件")
    ap.add_argument("--go", default=None, help="没有现成产物时用这个 go 现场构建（可给 go 可执行文件路径）")
    ap.add_argument("--self-test", action="store_true", help="负向对照：断言检查本身会失败")
    args = ap.parse_args(argv)

    browser = args.browser or find_browser()
    if not browser:
        print("找不到 Edge/Chrome/Chromium（这一步记为环境跳过）")
        return 3

    exe = args.exe or find_exe() or build_exe(args.go, tempfile.mkdtemp(prefix="cf-console-build-"))

    if args.self_test:
        # 负向对照：让浏览器加载 `/healthz`（JSON，不是控制台）。这里**不能**用
        # `/console/不存在的路径` 做对照——原版对 `/console/<任意>` 都回 index.html
        # （深链接 SPA 回退，见 internal/api/errors.go），那样对照恒真。
        if not exe:
            print("找不到网关可执行文件，无法起服务")
            return 3
        workdir = tempfile.mkdtemp(prefix="cf-console-neg-")
        port = free_port()
        proc, handle, log_path = start_gateway(exe, port, os.path.join(workdir, "data"), workdir)
        try:
            if not wait_health(port, proc=proc):
                print("服务没起来，无法做负向对照（退出码 %s）" % proc.poll())
                dump_gateway_log(log_path)
                return 1
            print("负向对照：加载 http://127.0.0.1:%d/healthz（JSON，骨架断言必须全红）" % port)
            dom, _, _ = dump_dom(browser, "http://127.0.0.1:%d/healthz" % port, workdir)
            report = Report()
            assertions(dom, report, expect_ok=True)
            crossed = report.finish() == 1
            print()
            print("负向对照%s（非控制台页面上断言必须红）" % ("成立" if crossed else "不成立"))
            return 0 if crossed else 1
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait(timeout=10)
            handle.close()
    if not exe:
        print("找不到网关可执行文件（先跑 go build 出 dist/bin/<本机平台>，或传 --exe）；这一步记为环境跳过")
        return 3

    workdir = tempfile.mkdtemp(prefix="cf-console-browser-")
    data_dir = os.path.join(workdir, "data")
    port = free_port()
    print("浏览器：%s" % browser)
    print("网关：%s（127.0.0.1:%d，数据目录 %s）" % (exe, port, data_dir))
    proc, handle, log_path = start_gateway(exe, port, data_dir, workdir)
    report = Report()
    try:
        if not wait_health(port, proc=proc):
            print("服务没起来（退出码 %s），无法继续（等待上限 %ss，可用 CODEFREE_WAIT_READY 放宽）"
                  % (proc.poll(), os.environ.get("CODEFREE_WAIT_READY", "60")))
            dump_gateway_log(log_path)
            return 1
        dom, err, code = dump_dom(browser, "http://127.0.0.1:%d/console/" % port, workdir)
        print("  DOM 长度 %d 字节，浏览器退出码 %d" % (len(dom), code))
        # 浏览器进程被信号杀死（负退出码）时，它根本没机会加载页面：这既不是控制台的错，
        # 也没法当作"控制台通过"。最常见的原因是宿主环境不允许 Chromium 建自己的沙箱
        # （容器 / 本机安全策略），stderr 里会有 "sandbox initialization failed"。
        # 记环境跳过（退出码 3），不让这一条把整条门禁染红，也不假装验过。
        if code < 0:
            hint = [line for line in err.splitlines() if "sandbox" in line.lower()][:2]
            print("  [跳过] 浏览器进程被信号 %d 杀死，本机无法判定控制台" % -code)
            for line in hint:
                print("  %s" % line.strip())
            print("  （换一台能跑 Chromium 的机器，或在 CI 的 macos-latest 上跑同一条命令）")
            return 3
        assertions(dom, report, expect_ok=True)
        bad_js = [line for line in err.splitlines() if "Uncaught" in line or "SyntaxError" in line]
        report.check("浏览器控制台没有未捕获异常", not bad_js, "；".join(bad_js[:3]))
        return report.finish()
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait(timeout=10)
        handle.close()


if __name__ == "__main__":
    sys.exit(main())
