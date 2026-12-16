#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Windows 资源（exe 图标）的双向核对，CI 里一步跑完。

两件事，缺一不可：
  1. **生成物与源图同步**：`go run ./cmd/winres -check` 重新生成一遍 .syso，与仓库里提交的
     逐字节比对。人改了 `packaging/icons/app.ico` 却忘了重新生成时，这里立刻失败——否则要等到
     用户看见旧图标才发现。
  2. **链接后真的进去了**：拿构建矩阵产出的 exe，按 PE 规范走一遍资源目录，把每张 RT_ICON
     的字节与源 .ico 对比。`.syso` 里布局对、但链接器把段放错位置这类问题只有这一步能抓到。

exe 不存在时（比如只跑了 `--quick`）会现场构建一份临时制品，慢一点但结论一致。

用法：
    python scripts/gates/check-winres.py                    # 默认查 dist/bin/windows-{amd64,arm64}
    python scripts/gates/check-winres.py --exe path/to.exe  # 指定文件
"""
import argparse
import importlib.util
import os
import subprocess
import sys

# 脚本位于 scripts/<子目录>/，公共模块 layout.py 仍在 scripts/：把上一级加入 sys.path。
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
DEFAULT_EXES = [
    os.path.join(layout.bin_dir("windows", "amd64"), layout.server_name("windows")),
    os.path.join(layout.bin_dir("windows", "arm64"), layout.server_name("windows")),
]


def load_checker():
    """按路径加载 check-exe-icon.py（同目录下的独立脚本，非包，只能这样导入）。"""
    path = os.path.join(os.path.dirname(os.path.abspath(__file__)), "check-exe-icon.py")
    spec = importlib.util.spec_from_file_location("check_exe_icon", path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def check_syso(go):
    """重新生成 .syso 并与已提交的比对；返回断言数（用于汇总）。"""
    print("==> .syso 与源图标是否同步")
    proc = subprocess.run(
        [go, "run", "./cmd/winres", "-check"],
        cwd=os.path.join(ROOT, "src"),
        capture_output=True,
        text=True,
        # 中文 Windows 的默认解码是 cp936，而 go 的输出是 UTF-8：不显式指定就会在
        # 读取线程里抛 UnicodeDecodeError（症状是 stdout 变成 None）。
        encoding="utf-8",
        errors="replace",
    )
    sys.stdout.write(proc.stdout)
    if proc.returncode != 0:
        sys.stderr.write(proc.stderr)
        raise SystemExit("✗ .syso 与 packaging/icons/app.ico 不同步：请运行 make sync-version（或 go run ./cmd/winres）")
    return 2  # 两个架构各一条


def main():
    sys.stdout.reconfigure(encoding="utf-8")
    ap = argparse.ArgumentParser()
    ap.add_argument("--go", default=os.environ.get("GO", "go"))
    ap.add_argument("--exe", action="append", default=[], help="要检查的 exe（默认取 dist 制品）")
    args = ap.parse_args()

    checker = load_checker()
    total = check_syso(args.go)

    print("==> 链接后的 exe 里图标字节是否一致")
    exes = args.exe or DEFAULT_EXES
    missing = [p for p in exes if not os.path.exists(p)]
    if missing:
        console_index = os.path.join(ROOT, "src", "web", "console", "dist", "index.html")
        if not os.path.exists(console_index):
            print("   跳过链接检查：缺少前端 dist（先构建控制台或下载 console-dist）")
            print("✓ .syso 同步检查通过（%d 项）" % total)
            return
        arch = [os.path.basename(os.path.dirname(p)).split("-")[-1] for p in missing]
        print("   未找到 %d 个 dist 制品，改为现场构建：%s" % (len(missing), ", ".join(arch)))
        for a in arch:
            total += checker.build_and_check(a, args.go)
    else:
        for p in exes:
            total += checker.check(p)
    print("✓ Windows 资源核对通过（%d 项断言）" % total)


if __name__ == "__main__":
    main()
