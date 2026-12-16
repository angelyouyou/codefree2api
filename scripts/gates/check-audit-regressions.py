# -*- coding: utf-8 -*-
"""审计问题的静态回归守卫。

审计报告 [deep-code-audit-2026-12-15.md] 里有一类结论不是"某个函数返回对"，
而是"某类结构不许重新出现"：

1. `cmd/server` 只做进程入口，业务编排必须留在 bootstrap；
2. SSE 的协议头只能由 `internal/api/sse.go` 统一写，三套协议不得各写一份；
3. 前端定时器只能来自 `hooks/usePolling.ts`，页面不得重新散落 `setInterval`；
4. 自启的实现归属固定在 `autostart`，旧文件不得复活；
5. 签名密钥不得在源码里写死明文：本地由 `.env` / `CODEFREE_SIGNING_SECRET` 提供，
   发布构建只允许通过 `-ldflags -X` 注入 `CompiledSigningSecret`。

这五类问题编译能过、单测也可能过，所以用本脚本把它们钉成 CI 断言。
运行时行为（OpenAPI 漂移、历史搜索不发请求）仍由 Go/前端测试覆盖；
本脚本只补"结构回退"这一类。

用法：
    python scripts/gates/check-audit-regressions.py
    python scripts/gates/check-audit-regressions.py --self-test
"""

import argparse
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源

ROOT = layout.ROOT
SRC = os.path.join(ROOT, "src")
API_DIR = os.path.join(SRC, "internal", "api")
FRONTEND = os.path.join(SRC, "web", "console-src", "src")
ENTRY_DIR = os.path.join(SRC, "cmd", "server")

# cmd/server 的 main.go 只允许 import 这些包。新增依赖意味着入口又长出了逻辑。
ENTRY_ALLOWED_IMPORTS = {"os", "runtime", "codefree2api/internal/bootstrap"}
ENTRY_MAX_LINES = 80

# SSE 头的唯一定义点；其余 handler 只能调用 beginSSEStream。
SSE_ALLOWED_FILES = {"sse.go", "wire.go"}
SSE_HEADER_NAMES = {
    "headerContentType",
    "headerCacheControl",
    "headerConnection",
    "headerAccelBuffering",
}

# 定时器只允许出现在统一 hook 里；测试目录不参与。
POLLING_ALLOWED = "hooks/usePolling.ts"
POLLING_PAGES = (
    "App.tsx",
    "pages/auth/AuthPage.tsx",
    "pages/history/HistoryPage.tsx",
    "pages/overview/OverviewPage.tsx",
)

REQUIRED_FILES = (
    "src/internal/autostart/config.go",
    "src/internal/autostart/config_test.go",
)
FORBIDDEN_FILES = ()


def read(rel):
    """按仓库相对路径读取 UTF-8 文本。"""
    with open(os.path.join(ROOT, rel), encoding="utf-8") as handle:
        return handle.read()


def go_files(directory):
    """返回目录下的非测试 Go 文件（文件名 -> 文本）。"""
    found = {}
    for name in sorted(os.listdir(directory)):
        if name.endswith(".go") and not name.endswith("_test.go"):
            found[name] = read(os.path.relpath(os.path.join(directory, name), ROOT))
    return found


def check_entry(files):
    """入口文件必须是单个 main.go，且不承载业务 import/函数。"""
    problems = []
    if sorted(files) != ["main.go"]:
        problems.append("cmd/server 只允许 main.go（实际：%s）" % ", ".join(sorted(files)))
        return problems
    text = files["main.go"]
    line_count = len(text.splitlines())
    if line_count > ENTRY_MAX_LINES:
        problems.append("cmd/server/main.go 有 %d 行，超过入口上限 %d" % (line_count, ENTRY_MAX_LINES))
    funcs = re.findall(r"^func\s+([A-Za-z0-9_]+)\s*\(", text, re.MULTILINE)
    if funcs != ["main"]:
        problems.append("cmd/server/main.go 只允许 func main（实际：%s）" % ", ".join(funcs))
    block = re.search(r"import\s*\((.*?)\)", text, re.DOTALL)
    imports = set(re.findall(r'"([^"]+)"', block.group(1))) if block else set()
    imports.update(re.findall(r'^import\s+(?:[A-Za-z0-9_]+\s+)?"([^"]+)"', text, re.MULTILINE))
    extra = imports - ENTRY_ALLOWED_IMPORTS
    if extra:
        problems.append("cmd/server/main.go 出现越界 import：%s" % ", ".join(sorted(extra)))
    return problems


def scan_sse(files):
    """SSE 头只能从 sse.go 写，beginSSEStream 只能定义一次。"""
    problems = []
    definitions = 0
    for name, text in files.items():
        definitions += len(re.findall(r"^func\s+beginSSEStream\s*\(", text, re.MULTILINE))
    if definitions != 1:
        problems.append("beginSSEStream 必须恰好定义一次（实际：%d）" % definitions)

    for name, text in files.items():
        if name in SSE_ALLOWED_FILES:
            continue
        for number, line in enumerate(text.splitlines(), 1):
            if line.lstrip().startswith("//"):
                continue
            is_header_write = re.search(r"\.(?:Set|Add)\s*\(", line) is not None
            if is_header_write and ("X-Accel-Buffering" in line or "text/event-stream" in line):
                problems.append("%s:%d 重新手写了 SSE 协议头，请调用 beginSSEStream" % (name, number))
                continue
            match = re.search(r"Header\(\)\.(?:Set|Add)\(\s*([A-Za-z0-9_]+)", line)
            if match and match.group(1) in SSE_HEADER_NAMES:
                problems.append("%s:%d 重新手写了 SSE 协议头，请调用 beginSSEStream" % (name, number))
    return problems


def scan_polling(files):
    """定时器只允许在 usePolling，且审计涉及的页面必须使用该 hook。"""
    problems = []
    for rel, text in files.items():
        if rel == POLLING_ALLOWED:
            continue
        if "test/" in rel or rel.startswith("api/generated/") or rel.endswith(".d.ts"):
            continue
        if re.search(r"\bsetInterval\s*\(", text):
            problems.append("%s 重新散落了 setInterval，请使用 @/hooks/usePolling" % rel)

    for rel in POLLING_PAGES:
        if "usePolling(" not in files.get(rel, ""):
            problems.append("%s 未使用统一 usePolling" % rel)
    return problems


def scan_placement():
    """自启归属固定，旧路径与旧 import 不得复活。"""
    problems = []
    for rel in REQUIRED_FILES:
        if not os.path.exists(os.path.join(ROOT, rel)):
            problems.append("缺少必备文件：%s" % rel)
    for rel in FORBIDDEN_FILES:
        if os.path.exists(os.path.join(ROOT, rel)):
            problems.append("旧归属文件复活：%s" % rel)

    launchd = read("src/internal/autostart/launchd.go")
    if "internal/desktop" in launchd:
        problems.append("autostart/launchd.go 不得再 import internal/desktop")
    menu = read("src/internal/desktop/menu.go")
    for token in ("TaskName", "LaunchdPlist", "ScheduledTaskArgs"):
        if token in menu:
            problems.append("desktop/menu.go 又混入自启配置：%s" % token)
    return problems


QUOTA_TOOL = "scripts/tools/quota.py"


def check_quota_secret_text(text):
    """额度工具只能从环境变量/.env 取签名密钥，禁止再引入默认常量。"""
    problems = []
    if "DEFAULT_SECRET" in text:
        problems.append("quota.py 不得内置默认签名密钥")
    if 'os.environ.get("CODEFREE_SIGNING_SECRET")' not in text:
        problems.append("quota.py 必须从 CODEFREE_SIGNING_SECRET 读取签名密钥")
    return problems


def check_signing_secret_sources():
    """Go 侧不得写死签名密钥；发布构建只允许 -ldflags 注入。"""
    problems = []
    sign = read("src/internal/upstream/sign.go")
    if "DefaultSigningSecret" in sign:
        problems.append("sign.go 不得内置 DefaultSigningSecret")
    if re.search(r'CompiledSigningSecret\s*[:=]\s*["`]', sign):
        problems.append("CompiledSigningSecret 不得在源码中写死明文")
    if "var CompiledSigningSecret string" not in sign:
        problems.append("sign.go 缺少编译期注入入口 CompiledSigningSecret")
    wire = read("src/internal/bootstrap/upstream_wire.go")
    if "DefaultSigningSecret" in wire or 'source := "builtin"' in wire:
        problems.append("upstream_wire.go 不得回退内置签名密钥")
    if "upstream.CompiledSigningSecret" not in wire:
        problems.append("upstream_wire.go 必须回退编译期注入的签名密钥")
    envfile = read("src/internal/bootstrap/envfile.go")
    if "CODEFREE_ENV_FILE" not in envfile or "applyEnvFile" not in envfile:
        problems.append("bootstrap 缺少 .env 加载入口")
    if "runningInCI" not in envfile:
        problems.append("bootstrap 未在 CI 下跳过 .env")
    return problems


def frontend_files():
    """返回前端 src 下的非测试 TS/TSX 文件（相对 src 的路径 -> 文本）。"""
    found = {}
    for dirpath, dirnames, filenames in os.walk(FRONTEND):
        dirnames[:] = [d for d in dirnames if d not in ("test", "generated", "locales", "node_modules")]
        for name in filenames:
            if name.endswith((".ts", ".tsx")) and not name.endswith(".d.ts"):
                full = os.path.join(dirpath, name)
                rel = os.path.relpath(full, FRONTEND).replace(os.sep, "/")
                found[rel] = read(os.path.relpath(full, ROOT))
    return found


def self_test():
    """负向对照：坏样本必须报出，好样本必须干净。"""
    poll_ok = {rel: "usePolling(f, 1)" for rel in POLLING_PAGES}
    poll_ok[POLLING_ALLOWED] = "setInterval(f, 1)"
    poll_bad = dict(poll_ok)
    poll_bad["pages/history/HistoryPage.tsx"] = "setInterval(f, 1)"
    cases = [
        ("entry-ok", check_entry({"main.go": "package main\nimport (\"os\")\nfunc main() { os.Exit(0) }\n"}), 0),
        ("entry-helper", check_entry({"main.go": "package main\nfunc helper() {}\nfunc main() {}\n"}), 1),
        ("sse-ok", scan_sse({"sse.go": "func beginSSEStream() {}\n", "chat.go": "beginSSEStream(w)\n"}), 0),
        ("sse-dup", scan_sse({"sse.go": "func beginSSEStream() {}\n", "chat.go": "func beginSSEStream() {}\n"}), 1),
        ("sse-header", scan_sse({"sse.go": "func beginSSEStream() {}\n", "chat.go": "w.Header().Set(\"X-Accel-Buffering\", \"no\")\n"}), 1),
        ("poll-ok", scan_polling(poll_ok), 0),
        ("poll-bad", scan_polling(poll_bad), 1),
        ("quota-secret-ok", check_quota_secret_text('secret = os.environ.get("CODEFREE_SIGNING_SECRET")\n'), 0),
        ("quota-secret-bad", check_quota_secret_text('DEFAULT_SECRET = "placeholder"\n'), 1),
    ]
    failures = 0
    for name, problems, expected in cases:
        actual = len(problems)
        ok = (actual > 0) == bool(expected)
        print("  %s %s（问题数=%d，期望有/无=%s）" % ("ok  " if ok else "FAIL", name, actual, bool(expected)))
        failures += 0 if ok else 1
    return failures


def main():
    parser = argparse.ArgumentParser(description="审计问题静态回归守卫")
    parser.add_argument("--self-test", action="store_true", help="只跑负向对照样本")
    args = parser.parse_args()

    if args.self_test:
        failures = self_test()
        print("自检：%d 项失败" % failures)
        return 1 if failures else 0

    problems = []
    problems.extend(check_entry(go_files(ENTRY_DIR)))
    problems.extend(scan_sse(go_files(API_DIR)))
    problems.extend(scan_polling(frontend_files()))
    problems.extend(scan_placement())
    problems.extend(check_quota_secret_text(read(QUOTA_TOOL)))
    problems.extend(check_signing_secret_sources())

    if problems:
        print("✗ 审计回归守卫：%d 处结构回退" % len(problems))
        for item in problems:
            print("  - %s" % item)
        return 1
    print("✓ 审计回归守卫：入口/SSE/轮询/平台归属均未回退")
    return 0


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    raise SystemExit(main())
