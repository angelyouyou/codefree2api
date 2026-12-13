"""hostbin.py —— 打印本机网关产物路径，给 bash 步骤用。

CI 与脚本里曾经这样找本机产物：

    bin="dist/host/codefree2api-server"
    [ -f "$bin.exe" ] && bin="$bin.exe"

`dist/host` 是一个"按角色"命名的目录，与构建矩阵按 `goos-goarch` 命名的产物不同步，
等于把同一个二进制存两遍。现在只有一种口径，来自 scripts/layout.py：

    bin=$(python scripts/hostbin.py)

用法：
    bin=$(python scripts/hostbin.py)
    python scripts/check-migration.py --bin "$bin"
"""

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import layout  # noqa: E402 - 必须先插 sys.path 才能导入同目录模块

if __name__ == "__main__":
    print(layout.host_bin())
