# -*- coding: utf-8 -*-
"""gofmt 守卫：有未格式化的 Go 文件就失败。

`gofmt -l` 即使有输出也返回 0，直接放进脚本链里等于没检查；`go fmt ./...` 又会
**改写**文件，不适合当"检查"用。这里把两者各取一半：只列不改，列出来就非零退出。

用法：`python3 scripts/gates/check-gofmt.py [--go go路径]`，退出码 0 表示全部已格式化。
"""
import argparse
import os
import shutil
import subprocess
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT


def main():
    parser = argparse.ArgumentParser(description="gofmt 守卫")
    parser.add_argument("--go", help="go 可执行文件路径（默认 PATH 里的 go）")
    args = parser.parse_args()

    go = args.go or shutil.which("go")
    if not go:
        print("找不到 go：请加进 PATH 或用 --go 指定")
        return 2
    # gofmt 与 go 同目录（SDK 布局固定）
    gofmt = os.path.join(os.path.dirname(go), "gofmt")
    if os.name == "nt":
        gofmt += ".exe"
    if not os.path.exists(gofmt):
        gofmt = shutil.which("gofmt") or gofmt

    proc = subprocess.run(
        [gofmt, "-l", "."],
        cwd=os.path.join(ROOT, "src"),
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    if proc.returncode != 0:
        print("gofmt 执行失败：\n%s" % proc.stdout)
        return 1
    unformatted = [line for line in proc.stdout.splitlines() if line.strip()]
    if unformatted:
        print("以下文件需要 gofmt -w：")
        for line in unformatted:
            print("  " + line.strip())
        return 1
    print("gofmt 通过：src 下没有未格式化的 Go 文件")
    return 0


if __name__ == "__main__":
    sys.exit(main())
