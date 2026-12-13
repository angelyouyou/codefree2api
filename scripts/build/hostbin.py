r"""hostbin.py —— 打印本机网关产物路径，给 bash 步骤用。

CI 与脚本里曾经这样找本机产物：

    bin="dist/host/codefree2api-server"
    [ -f "$bin.exe" ] && bin="$bin.exe"

`dist/host` 是一个"按角色"命名的目录，与构建矩阵按 `goos-goarch` 命名的产物不同步，
等于把同一个二进制存两遍。现在只有一种口径，来自 scripts/layout.py：

    bin=$(python scripts/build/hostbin.py)

**Windows 上输出正斜杠**：这些路径的第一落点是 bash 的 `test -f`（Git Bash 的内建命令，
不做 MSYS 路径转换），反斜杠形式 `C:\...\x.exe` 在它眼里不是可解析的路径，会稳定报
"矩阵步骤没有产出 ..."。正斜杠形式 `C:/.../x.exe` 对 bash、Python、PowerShell 都成立。

用法：
    bin=$(python scripts/build/hostbin.py)
    python scripts/gates/check-migration.py --bin "$bin"
"""

import os
import sys

# 脚本位于 scripts/build/，公共模块 layout.py 仍在 scripts/：把上一级加入 sys.path。
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout  # noqa: E402 - 必须先插 sys.path 才能导入同目录模块

if __name__ == "__main__":
    path = layout.host_bin()
    if os.name == "nt":
        path = path.replace("\\", "/")
    print(path)
