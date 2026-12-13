#!/usr/bin/env python3
"""check-complexity.py —— 函数规模门禁（圈复杂度 ≤ 10，NBNC ≤ 50）。

为什么门禁在 Go 侧实现、这里只做壳：度量必须和被测代码用同一套语法树，
Python 里另写一套解析器只会和 `go run ./cmd/complexity` 出现口径漂移。
本脚本负责三件事，都是"壳"该干的：

1. 把 `--go` 传下去（CI 里 Go 可能装在非 PATH 位置），并固定工作目录为 src/；
2. 可选把结果写成 Markdown（`--write docs/reports/complexity.md`），进仓库当证据；
3. 工具本身缺失/编译失败时报"环境跳过"（退出码 3），与仓库其它 check-*.py 一致：
   没装 Go 的机器不该被判红，但也绝不假装通过。

阈值口径见 src/cmd/complexity/main.go 的文件头注释（基线 1 + 判定点；NBNC 只数
函数体内非空非注释行，签名行不计）。
"""

import argparse
import os
import subprocess
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
SRC = os.path.join(ROOT, "src")


def run(cmd, cwd):
    """执行命令并返回 (退出码, 合并输出)。不抛异常，交给调用方决定语义。"""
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
        return 127, "未找到可执行文件：%s\n" % cmd[0]


def main():
    ap = argparse.ArgumentParser(description="圈复杂度 ≤10 且 NBNC ≤50 的逐函数门禁")
    ap.add_argument("--go", default="go", help="go 可执行文件（默认 PATH 里的 go）")
    ap.add_argument("--write", default="", help="把结果写入指定 Markdown 文件")
    ap.add_argument("--production-only", action="store_true", help="只看业务代码，跳过 _test.go")
    ap.add_argument("--top", type=int, default=10, help="附带各维度 Top N（0 关闭）")
    ap.add_argument("--allow-file", default="", help="豁免清单（path:func 每行一条）")
    args = ap.parse_args()

    argv = [
        args.go,
        "run",
        "./cmd/complexity",
        "-root",
        ".",
        "-top",
        str(args.top),
    ]
    if args.production_only:
        argv.append("-production-only")
    if args.allow_file:
        argv += ["-allow-file", os.path.abspath(args.allow_file)]

    code, out = run(argv, SRC)
    if code == 127:
        print(out, end="")
        print("复杂度门禁跳过：本机没有 go（环境跳过，不等于通过）")
        return 3

    print(out, end="")
    if args.write:
        os.makedirs(os.path.dirname(os.path.abspath(args.write)), exist_ok=True)
        header = (
            "# 函数规模报告（圈复杂度 / NBNC）\n\n"
            "> 本文件由 `python3 scripts/gates/check-complexity.py --write docs/reports/complexity.md` 生成，"
            "请勿手改。\n\n"
            "口径：圈复杂度 = 1 + if/for/range/非 default 分支/&&/||；"
            "NBNC = 函数体内非空、非纯注释行数（签名行不计）。\n\n"
            "```text\n"
        )
        with open(args.write, "w", encoding="utf-8", newline="\n") as fh:
            fh.write(header + out + "```\n")
    return code


if __name__ == "__main__":
    sys.exit(main())
