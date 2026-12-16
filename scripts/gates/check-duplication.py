#!/usr/bin/env python3
"""check-duplication.py —— 重复代码门禁（重复行占比 ≤ 3%）。

检测交给 `dupl`（mibk/dupl，MIT）：它按 token 序列做后缀树匹配，阈值以"token 数"计，
不会被"变量改名"骗过。本脚本负责三件 dupl 不干的事：

1. **定范围**：默认只扫业务代码（排除 *_test.go）；测试里成片的夹具与断言是并行
   结构，纳入 3% 只会逼人为了指标删测试，故默认不计（`--include-tests` 可看）。
2. **换算成百分比**：dupl 只报"哪几段互为克隆"，本脚本把每组除首段外的行数累加，
   除以扫描范围的**非空物理行数**，得到"重复行占比"。
3. **给结论**：超过 `--max-percent` 以 1 退出；dupl 装不上（离线且无缓存）以 3 退出，
   与仓库其它 check-*.py 的"环境跳过"约定一致——跳过不等于通过。

口径说明（写进 docs/design/code-quality.md）：
- 克隆判定：`dupl -threshold 40`（约 8~12 行同构代码）；
- 重复行：同组克隆里**除首次出现外**的每一段行数之和（同一行被多组覆盖会重复计数，
  即偏保守、偏高，不会把超标记成达标）；
- 占比 = 重复行 / 扫描文件非空行；阈值 3%。
"""

import argparse
import os
import re
import shutil
import subprocess
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
SRC = os.path.join(ROOT, "src")

# 固定版本：门禁工具本身也要可复现；@latest 会让"今天绿、明天红"变成运气问题。
DUPL_VERSION = "v1.1.0"
DUPL_MODULE = "github.com/mibk/dupl@%s" % DUPL_VERSION

# dupl 的输出形如：
#   found 2 clones:
#     internal/a.go:10,20
#     internal/b.go:30,40
GROUP_HEAD = re.compile(r"^found (\d+) clones?:$")
CLONE_LINE = re.compile(r"^\s+(\S.*?):(\d+),(\d+)$")


def run(cmd, cwd):
    """执行命令并返回 (退出码, 合并输出)。"""
    try:
        proc = subprocess.run(
            cmd,
            cwd=cwd,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
            encoding="utf-8",
            errors="replace",
        )
        return proc.returncode, proc.stdout
    except FileNotFoundError:
        return 127, ""


def list_files(include_tests):
    """列出参与扫描的 .go 文件（相对 src，正斜杠），顺序稳定便于复现。"""
    files = []
    for base, dirs, names in os.walk(SRC):
        dirs[:] = sorted(d for d in dirs if d not in (".git", "vendor", "testdata", "node_modules"))
        for name in sorted(names):
            if not name.endswith(".go"):
                continue
            if not include_tests and name.endswith("_test.go"):
                continue
            rel = os.path.relpath(os.path.join(base, name), SRC).replace(os.sep, "/")
            files.append(rel)
    return files


def count_lines(paths):
    """统计非空行数（分母）。空行不参与，避免"代码越稀占比越低"的错觉。"""
    total = 0
    for rel in paths:
        with open(os.path.join(SRC, rel), encoding="utf-8", errors="replace") as fh:
            for line in fh:
                if line.strip():
                    total += 1
    return total


def parse_groups(output):
    """把 dupl 输出解析成 [[(path, start, end), ...], ...]。"""
    groups = []
    current = None
    for line in output.splitlines():
        head = GROUP_HEAD.match(line.strip())
        if head:
            if current:
                groups.append(current)
            current = []
            continue
        hit = CLONE_LINE.match(line)
        if hit and current is not None:
            current.append((hit.group(1), int(hit.group(2)), int(hit.group(3))))
    if current:
        groups.append(current)
    return [g for g in groups if len(g) >= 2]


def duplicated_lines(groups):
    """每组除首次出现外的行数之和（保守口径，重叠不扣除）。"""
    dup = 0
    for group in groups:
        for _path, start, end in group[1:]:
            dup += max(0, end - start + 1)
    return dup


def main():
    ap = argparse.ArgumentParser(description="重复代码占比 ≤ 3% 的门禁")
    ap.add_argument("--threshold", type=int, default=40, help="dupl 的克隆阈值（token 数，默认 40）")
    ap.add_argument("--max-percent", type=float, default=3.0, help="允许的重复行占比（默认 3%%）")
    ap.add_argument("--include-tests", action="store_true", help="把 *_test.go 也计入")
    ap.add_argument("--verbose", action="store_true", help="打印每段克隆的位置")
    args = ap.parse_args()

    files = list_files(args.include_tests)
    if not files:
        print("重复代码门禁跳过：没有找到 Go 文件（环境跳过）")
        return 3

    # 优先用已安装的 dupl（CI/开发机的 PATH 或 GOPATH/bin），离线时也能跑；
    # 没有二进制才回退到 `go run`，保持工具版本可复现。
    dupl = shutil.which("dupl")
    if not dupl:
        go_path = os.environ.get("GOPATH", os.path.expanduser("~/go")).split(os.pathsep)[0]
        candidate = os.path.join(go_path, "bin", "dupl")
        if os.access(candidate, os.X_OK):
            dupl = candidate
    if dupl:
        cmd = [dupl, "-threshold", str(args.threshold), "."]
    else:
        cmd = ["go", "run", DUPL_MODULE, "-threshold", str(args.threshold), "."]
    code, out = run(cmd, SRC)
    if code == 127:
        print("重复代码门禁跳过：本机没有 go（环境跳过，不等于通过）")
        return 3
    if code != 0:
        # 网络不可用且模块缓存里没有 dupl：按环境跳过，但必须说清原因。
        print(out.strip())
        print("重复代码门禁跳过：无法运行 dupl（离线且无模块缓存，环境跳过）")
        return 3

    groups = parse_groups(out)
    if args.verbose:
        for group in groups:
            print("克隆组：")
            for path, start, end in group:
                print("  %s:%d,%d" % (path, start, end))

    # dupl 扫描的是整个包目录，会把 _test.go 也带上；默认口径要把它剔掉，
    # 否则"业务代码重复率"会被测试夹具污染。
    if not args.include_tests:
        groups = [[c for c in group if not c[0].endswith("_test.go")] for group in groups]
        groups = [g for g in groups if len(g) >= 2]

    total = count_lines(files)
    dup = duplicated_lines(groups)
    percent = (dup * 100.0 / total) if total else 0.0

    print("重复代码：%d 行 / %d 行 = %.2f%%（阈值 %.1f%%，克隆组 %d，token 阈值 %d）"
          % (dup, total, percent, args.max_percent, len(groups), args.threshold))
    if percent > args.max_percent:
        print("重复代码门禁失败：请提取公共函数或参数化差异（详见 docs/design/code-quality.md §4.1）")
        return 1
    print("重复代码门禁通过。")
    return 0


if __name__ == "__main__":
    sys.exit(main())
