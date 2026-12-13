# -*- coding: utf-8 -*-
"""仓库布局守卫：dist/ 只有四桶、目录归属固定、旧路径不得复活。

为什么需要它：布局是"约定"，而约定会漂移。上一版里同一件事有五种写法
（`dist/<goos>-<goarch>`、`dist/host`、`dist/assemble/macos`、`dist/release`、
根下的 `dist/*.json`），三份目录文档各抄一份树，抄完就过期——代码没错、测试全绿，
但新人按文档找不到东西。这个脚本把"文档里写的布局"变成可执行的断言：

1. **四桶存在性**：`dist/` 下只允许 `bin/ staging/ reports/ release/` 四个目录（产物树在
   仓库里不存在，所以这一条只在跑过构建时有约束力）；
2. **必备路径**：Windows 安装包脚本在 `packaging/windows/`、目标机自启/配置在
   `deploy/windows/`、报告在 `docs/reports/`、前端测试只有
   `tests/console`、`go.work.sum` 入库等；
3. **禁用路径**：旧分桶与已搬走的文件不得重新出现（`deploy/linux`、`tests/ui`、
   `dist/host`、`dist/release`、`packaging/windows/install.ps1` …）；
4. **旧字样扫描**：scripts / build / deploy / tests / .github / Makefile / README 与
   三份当前目录文档里不得残留旧路径字样，防止"代码搬了、注释没搬"。

第四条的扫描对象是**当前有效**的文件；`docs/design/document-audit.md`、
`docs/analysis/`、`docs/requirements/rtm-ir-sr-ar.md` 是历史快照/变更记录，刻意保留原文，
不在扫描范围内。`docs/reports/` 是生成物，同样不扫（它的内容由生成脚本决定）。

用法：
    python scripts/gates/check-layout.py
    python scripts/gates/check-layout.py --self-test   # 负向对照：坏样本必须被报出来

退出码：0 通过；1 有违规。
"""

import argparse
import os
import sys
import tempfile

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT

DIST_BUCKETS = ("bin", "staging", "reports", "release")

# 必备路径：相对仓库根。
REQUIRED = [
    # —— 安装/部署与打包脚本：目标机执行的东西在 deploy/，打包在 build/ ——
    # Windows 安装已改为 Inno Setup 安装包（packaging/windows/installer.iss），
    # 旧的 PowerShell 安装（deploy/windows/install.ps1）已废弃并从交付件移除。
    "deploy/windows/install-autostart.ps1",
    "deploy/windows/config.yaml.example",
    "packaging/windows/package.ps1",
    "packaging/windows/installer.iss",
    "packaging/windows/build-installer.ps1",
    "packaging/macos/bundle.sh",
    # —— 生成报告：机器结果住在 docs/reports/，与静态素材 docs/assets/ 分开 ——
    "docs/reports/build-matrix.md",
    "docs/reports/ci-report.md",
    "docs/reports/platform-parity.md",
    "docs/reports/uc-coverage.md",
    # —— 前端测试：一个 package、两个脚本 ——
    "tests/console/package.json",
    "tests/console/package-lock.json",
    "tests/console/smoke.mjs",
    "tests/console/auth-flow.mjs",
    # —— 布局的单一来源与 CI 取路径的小工具 ——
    "scripts/layout.py",
    "scripts/build/hostbin.py",
    # —— 工作区：只有 use ./src（ADR-0006），校验和入库（否则每台机器各生成一份） ——
    "go.work",
    "go.work.sum",
    # —— 目录树文档只有一份权威版本 ——
    "docs/design/workspace-layout.md",
]

# 禁用路径：旧布局/旧归属，出现即失败。
FORBIDDEN_PATHS = [
    "build",                 # 打包脚本目录已改名 packaging/，避免被误读成构建中间产物
    "deploy/linux",          # Linux 不是交付平台（ADR-0005）
    "tests/ui",              # 已并入 tests/console
    "tests/go.mod",          # 测试不再有独立 module（ADR-0006）
    "packaging/windows/install.ps1",
    "packaging/windows/uninstall.ps1",
    "packaging/windows/config.yaml.example",
    "deploy/windows/install.ps1",
    "deploy/windows/uninstall.ps1",
    "dist/host",
    "dist/stage",
    "dist/out",
    "dist/report",
    "dist/assemble",
    "dist/parity",
    "dist/migration",
    "dist/desktop",
    "dist/win-package-amd64",
    "dist/build-matrix.json",
    "dist/ci-report.json",
    "dist/migration-check.json",
    "docs/assets/build-matrix.md",
    "docs/assets/ci-report.md",
    "docs/assets/platform-parity.md",
    "docs/assets/uc-coverage.md",
]

# 旧字样：出现在当前有效文件里即失败（说明注释/用法/CI 没跟着搬）。
LEGACY_TOKENS = [
    "build/macos",
    "build/windows",
    "build/icons",
    "build/quickstart",
    "build\\macos",
    "build\\windows",
    "build\\icons",
    "build\\quickstart",
    "dist\\stage\\",
    "dist\\out\\",
    "dist\\report\\",
    "dist/host",
    "dist/stage/",
    "dist/out/",
    "dist/report/",
    "dist/assemble",
    "dist/parity",
    "dist/migration",
    "dist/desktop",
    "dist/win-package-",
    "dist/windows-amd64",
    "dist/windows-arm64",
    "dist/darwin-amd64",
    "dist/darwin-arm64",
    "dist/darwin-universal",
    "dist/build-matrix.json",
    "dist/ci-report.json",
    "dist/migration-check.json",
    "tests/ui",
    "packaging/windows/install.ps1",
    "packaging/windows/uninstall.ps1",
    "packaging/windows/config.yaml.example",
    "docs/assets/build-matrix.md",
    "docs/assets/ci-report.md",
    "docs/assets/platform-parity.md",
    "docs/assets/uc-coverage.md",
]

SCAN_DIRS = ["scripts", "packaging", "deploy", "tests", ".github"]
SCAN_EXTS = {".py", ".sh", ".ps1", ".yml", ".yaml", ".mjs", ".js", ".json", ".md", ".cmd"}
SCAN_FILES = [
    "Makefile",
    "README.md",
    "docs/design/workspace-layout.md",
    "docs/design/design-and-implementation.md",
    "docs/guides/install-and-deploy.md",
]
# 这两个文件本身要写出旧名字（说明为什么禁用它），不参与扫描。
ALLOW_FILES = {"scripts/layout.py", "scripts/gates/check-layout.py", "scripts/build/hostbin.py"}
# 有意引用旧路径的行尾标记（只豁免该行）。
INTENTIONAL = "layout-guard:ok"
SKIP_DIRS = {"node_modules", ".git", "dist", "__pycache__"}


def rel(root, path):
    return os.path.relpath(path, root).replace(os.sep, "/")


def iter_scan_files(root):
    """列出需要扫描旧字样的文件（当前有效文件，不含历史快照与生成物）。"""
    seen = []
    for name in SCAN_FILES:
        path = os.path.join(root, name)
        if os.path.isfile(path):
            seen.append(path)
    for top in SCAN_DIRS:
        base = os.path.join(root, top)
        for dirpath, dirnames, filenames in os.walk(base):
            dirnames[:] = [d for d in dirnames if d not in SKIP_DIRS]
            for name in filenames:
                if os.path.splitext(name)[1] in SCAN_EXTS:
                    seen.append(os.path.join(dirpath, name))
    return sorted(set(seen))


def check_required(root, fails):
    for name in REQUIRED:
        if not os.path.exists(os.path.join(root, name)):
            fails.append(("必备路径不存在", name))


def check_forbidden(root, fails):
    for name in FORBIDDEN_PATHS:
        if os.path.exists(os.path.join(root, name)):
            fails.append(("禁用路径复活", name))


def check_buckets(root, fails):
    dist = os.path.join(root, "dist")
    if not os.path.isdir(dist):
        return 0
    # Finder / 资源管理器在目录里顺手扔的元数据文件不算产物，也不是谁"放错了桶"——
    # 它们由 .gitignore 兜住，这里若报出来只会让人删一个又冒一个。
    junk = {".DS_Store", "Thumbs.db", "desktop.ini"}
    checked = 0
    for name in sorted(os.listdir(dist)):
        if name in junk:
            continue
        if not os.path.isdir(os.path.join(dist, name)):
            fails.append(("dist/ 根下只允许目录（临时文件进 stage/ 或 out/）", "dist/" + name))
            continue
        checked += 1
        if name not in DIST_BUCKETS:
            fails.append(("dist/ 只允许 bin|staging|reports|release", "dist/" + name))
    return checked


def scan_tokens(root, fails):
    hits = 0
    for path in iter_scan_files(root):
        relpath = rel(root, path)
        if relpath in ALLOW_FILES:
            continue
        try:
            text = open(path, encoding="utf-8", errors="replace").read()
        except OSError as exc:
            fails.append(("读不了文件", "%s: %s" % (relpath, exc)))
            continue
        for lineno, line in enumerate(text.splitlines(), 1):
            # 有意提到旧路径的行（"禁用的旧名字"表、迁移映射表）用行尾标记豁免；
            # 只豁免那一行，同文件其他位置照查——比整文件白名单精确。
            if INTENTIONAL in line:
                continue
            for token in LEGACY_TOKENS:
                if token in line:
                    hits += 1
                    fails.append(("旧路径字样 %s" % token, "%s:%d" % (relpath, lineno)))
                    break
    return hits



def check_python_root(root, fails):
    """scripts/ 下的工具必须从 layout.py 取 ROOT，不得再各自向上拼 dirname。

    ROOT 原先散落在 20+ 个脚本里（三层 dirname 复制粘贴），目录一改就要全员跟着改；
    layout.py 是路径唯一来源，再拼一份就会出现第二个真相。脚本仍可用
    `sys.path.insert(...)+import layout` 定位模块，但不能再自己算仓库根。
    """
    base = os.path.join(root, "scripts")
    for dirpath, dirnames, filenames in os.walk(base):
        dirnames[:] = [d for d in dirnames if d not in SKIP_DIRS]
        for name in filenames:
            if not name.endswith(".py"):
                continue
            path = os.path.join(dirpath, name)
            relpath = rel(root, path)
            if relpath == "scripts/layout.py":
                continue
            text = open(path, encoding="utf-8", errors="replace").read()
            for lineno, line in enumerate(text.splitlines(), 1):
                if line.strip().startswith("ROOT = os.path.dirname("):
                    fails.append(("脚本应从 layout 取 ROOT，不得自拼",
                                  "%s:%d" % (relpath, lineno)))


def check_go_work(root, fails):
    path = os.path.join(root, "go.work")
    if not os.path.isfile(path):
        fails.append(("必备路径不存在", "go.work"))
        return
    text = open(path, encoding="utf-8").read()
    if "use ./src" not in text:
        fails.append(("go.work 必须 use ./src", "go.work"))
    if "use ./tests" in text:
        fails.append(("go.work 不应包含 ./tests（ADR-0006）", "go.work"))


def run(root):
    fails = []
    check_required(root, fails)
    check_forbidden(root, fails)
    buckets = check_buckets(root, fails)
    hits = scan_tokens(root, fails)
    check_python_root(root, fails)
    check_go_work(root, fails)
    return fails, buckets, hits


def self_test():
    """负向对照：合成一棵坏树，扫描器必须报出旧分桶与旧字样；换成好树必须零违规。"""
    with tempfile.TemporaryDirectory(prefix="cf-layout-self-test-") as tmp:
        for name in REQUIRED:
            path = os.path.join(tmp, name)
            os.makedirs(os.path.dirname(path), exist_ok=True)
            open(path, "w", encoding="utf-8").write("use ./src\n")
        os.makedirs(os.path.join(tmp, "dist", "out"), exist_ok=True)
        os.makedirs(os.path.join(tmp, "scripts"), exist_ok=True)
        open(os.path.join(tmp, "scripts", "bad.py"), "w", encoding="utf-8").write(
            'OUT = "dist/host/codefree2api-server"\n')
        open(os.path.join(tmp, "scripts", "bad_root.py"), "w", encoding="utf-8").write(
            "ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))\n")
        bad, _, bad_hits = run(tmp)
        kinds = [f[0] for f in bad]
        problems = []
        if not any(k == "dist/ 只允许 bin|staging|reports|release" for k in kinds):
            problems.append("没报出 dist/out 这个旧桶")
        if not any(k == "禁用路径复活" for k in kinds):
            problems.append("没报出 dist/out 这个禁用路径")
        if bad_hits == 0:
            problems.append("没报出 dist/host 字样")
        if not any(k == "脚本应从 layout 取 ROOT，不得自拼" for k in kinds):
            problems.append("没报出自拼 ROOT 的脚本")
        if problems:
            print("✗ 布局守卫负向对照失败：%s" % "；".join(problems))
            return 1
        print("✓ 布局守卫负向对照通过：旧分桶 + 旧字样都被报出（%d 条）" % len(bad))

    with tempfile.TemporaryDirectory(prefix="cf-layout-self-test-") as tmp:
        for name in REQUIRED:
            path = os.path.join(tmp, name)
            os.makedirs(os.path.dirname(path), exist_ok=True)
            open(path, "w", encoding="utf-8").write("use ./src\n")
        os.makedirs(os.path.join(tmp, "dist", "release"), exist_ok=True)
        good, _, good_hits = run(tmp)
        if good or good_hits:
            print("✗ 布局守卫正向对照失败：干净树仍报出 %r" % good)
            return 1
        print("✓ 布局守卫正向对照通过：干净树零违规")
    return 0


def main():
    ap = argparse.ArgumentParser(description="仓库布局守卫（dist 四桶 + 目录归属 + 旧路径）")
    ap.add_argument("--self-test", dest="self_test", action="store_true",
                    help="负向/正向对照自检（不检查真实仓库）")
    args = ap.parse_args()
    if args.self_test:
        return self_test()

    fails, buckets, hits = run(ROOT)
    if fails:
        print("✗ 布局守卫发现 %d 条违规：" % len(fails))
        for kind, detail in fails:
            print("  [%s] %s" % (kind, detail))
        print("\n布局权威定义见 docs/design/workspace-layout.md §2；"
              "路径常量见 scripts/layout.py。")
        return 1
    print("✓ 布局守卫通过：%d 条必备路径齐全、%d 条禁用路径未复活、%d 个 dist 桶合规、%d 处旧字样"
          % (len(REQUIRED), len(FORBIDDEN_PATHS), buckets, hits))
    return 0


if __name__ == "__main__":
    sys.exit(main())
