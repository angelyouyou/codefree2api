# -*- coding: utf-8 -*-
"""shell 脚本的跨平台可移植性守卫（macOS 的 bash 3.2 / BSD 工具链）。

这个仓库的脚本几乎都是在 Windows（Git Bash，bash 5 + GNU coreutils）上写出来的，
而 CI 里也要在 macOS 上跑同一批脚本。三次真红都来自同一类问题——**GNU 与 BSD 的差异**，
而且都只在 macOS 上炸：

1. `$port_file）` 这类「变量紧跟中文」的写法：bash 3.2 把 UTF-8 高位字节也当成变量名的
   一部分，在 `set -u` 下报 `unbound variable`（Git Bash 的 bash 5 不报）。
2. `stat -c %a`：BSD stat 没有 `-c`，权限断言会静默读成空值。
3. `cp -p -- a b`：BSD cp 把 `--` 当非法选项。

所以用一条静态检查把这三类钉住，别等 macOS runner 替我们发现。退出码：0 通过、1 有问题。

用法：
    python scripts/gates/check-shell-portability.py            # 扫仓库里的 shell 脚本
    python scripts/gates/check-shell-portability.py --self-test # 负向对照：坏样本必须被报出来
"""

import argparse
import io
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT

# 只扫"会在 macOS 上被真跑"的脚本；测试夹具里的 Windows 专用片段不在其中。
SCAN_DIRS = ("scripts", "tests", "packaging")
SCAN_FILES = ("docs/assets/baseline/setup.sh",)

VAR_THEN_MULTIBYTE = re.compile(r"\$([A-Za-z_][A-Za-z0-9_]*)([^\x00-\x7f])")
GNU_ONLY = [
    (re.compile(r"(?<!\|)\bstat\s+-c\b"), "BSD stat 没有 -c（用 stat -c … || stat -f %Lp）"),
    (re.compile(r"\bcp\s+-[a-zA-Z]*p?\s+--\s"), "BSD cp 不接受 --（去掉它，路径不会以 - 开头）"),
    (re.compile(r"(?<!\|)\breadlink\s+-f\b"), "BSD readlink 没有 -f"),
    (re.compile(r"\bsed\s+-i\s+['\"]?[^'\"]*['\"]?\s+\S"), "BSD sed -i 需要显式备份后缀（sed -i ''）"),
]


def shell_files():
    found = []
    for folder in SCAN_DIRS:
        base = os.path.join(ROOT, folder)
        for dirpath, dirnames, filenames in os.walk(base):
            dirnames[:] = [d for d in dirnames if d not in ("node_modules", "__pycache__", "dist")]
            for name in filenames:
                if name.endswith(".sh"):
                    found.append(os.path.relpath(os.path.join(dirpath, name), ROOT))
    for rel in SCAN_FILES:
        path = os.path.join(ROOT, rel)
        if os.path.exists(path):
            found.append(rel)
    return sorted(set(found))


def scan_text(rel, text):
    """返回 [(行号, 说明)]；一行只报一次，先报最具体的。"""
    problems = []
    for number, line in enumerate(text.splitlines(), 1):
        stripped = line.lstrip()
        if stripped.startswith("#"):
            continue
        match = VAR_THEN_MULTIBYTE.search(line)
        if match:
            problems.append((number, "`$%s` 紧跟非 ASCII 字符（macOS 的 bash 3.2 会把它算进变量名）："
                                     "改成 `${%s}`" % (match.group(1), match.group(1))))
            continue
        for pattern, note in GNU_ONLY:
            if pattern.search(line):
                problems.append((number, note))
                break
    return problems


SELF_TEST_SAMPLES = {
    "bad-var": ('echo "未启动：$port_file）"', True),
    "bad-stat": ("actual=\"$(stat -c '%a' \"$1\")\"", True),
    "bad-cp": ('cp -p -- "$target" "$backup"', True),
    "ok-braced": ('echo "未启动：${port_file}）"', False),
    "ok-stat-fallback": ("actual=\"$(stat -c '%a' \"$1\" || stat -f '%Lp' \"$1\")\"", True),
    "ok-plain": ("for _ in $(seq 1 200); do sleep 0.05; done", False),
}


def self_test():
    """负向对照：坏样本必须被报出来，好样本必须干净。

    注意 ok-stat-fallback 里仍然含 `stat -c`，会被报——这是**故意**的：我们自己知道那
    是回退写法，但静态检查无法区分，所以本文件的规则只用于"别处新写的代码"，而
    run.sh 里那一行用 `# noqa: shell-portability` 标注豁免。
    """
    failures = 0
    for name, (text, should_report) in SELF_TEST_SAMPLES.items():
        reported = bool(scan_text("self-test.sh", text))
        ok = reported == should_report
        print("  %s %s（报出=%s，期望=%s）" % ("ok  " if ok else "FAIL", name, reported, should_report))
        failures += 0 if ok else 1
    return failures


def main():
    parser = argparse.ArgumentParser(description="shell 脚本跨平台可移植性守卫")
    parser.add_argument("--self-test", action="store_true", help="只跑负向对照样本")
    args = parser.parse_args()

    if args.self_test:
        failures = self_test()
        print("自检：%d 项失败" % failures)
        return 1 if failures else 0

    problems = 0
    files = shell_files()
    for rel in files:
        text = io.open(os.path.join(ROOT, rel), encoding="utf-8").read()
        # 允许逐行豁免：行尾写 `# noqa: shell-portability`。
        kept = []
        for number, line in enumerate(text.splitlines(), 1):
            if "noqa: shell-portability" in line:
                continue
            kept.append(line)
        for number, note in scan_text(rel, "\n".join(kept)):
            print("  ✗ %s:%d %s" % (rel, number, note))
            problems += 1

    if problems:
        print("✗ shell 可移植性：%d 处（这些写法只在 BSD/macOS 上炸）" % problems)
        return 1
    print("✓ shell 可移植性：%d 个脚本，无「变量紧跟中文」「GNU-only 写法」" % len(files))
    return 0


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    raise SystemExit(main())
