# -*- coding: utf-8 -*-
"""后端 Go 语句覆盖率门禁：默认要求总语句覆盖率 >= 90%（过滤 node_modules 与 testutil）。

注：Go 标准工具链（`go test -coverprofile` / `go tool cover`）原生只统计语句覆盖率，
不提供分支覆盖率指标；前端 Vitest（v8）同时强制语句与分支覆盖率 >= 90%。
"""

import argparse
import os
import subprocess
import sys
import tempfile

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402

ROOT = layout.ROOT
SRC = os.path.join(ROOT, "src")


def main():
    ap = argparse.ArgumentParser(description="检查 Go 后端核心包总语句覆盖率")
    ap.add_argument("--min-stmts", type=float, default=90.0, help="最低语句覆盖率百分比")
    args = ap.parse_args()

    with tempfile.NamedTemporaryFile(suffix=".cov", delete=False) as tf:
        cov_path = tf.name
    try:
        pkgs = ["./internal/...", "./web/console/...", "./cmd/winres/..."]
        rc = subprocess.run(
            ["go", "test", f"-coverprofile={cov_path}", *pkgs],
            cwd=SRC,
            check=False,
        ).returncode
        if rc != 0:
            return rc
        out = subprocess.check_output(
            ["go", "tool", "cover", f"-func={cov_path}"],
            cwd=SRC,
            text=True,
        )
        total_line = [ln for ln in out.splitlines() if ln.startswith("total:")]
        if not total_line:
            print("未找到 total 覆盖率汇总行", file=sys.stderr)
            return 1
        pct_str = total_line[-1].split()[-1].rstrip("%")
        pct = float(pct_str)
        print(f"Go 核心后端语句覆盖率：{pct:.1f}%（门禁阈值 >= {args.min_stmts:.1f}%）")
        if pct < args.min_stmts:
            print(f"覆盖率不达标：{pct:.1f}% < {args.min_stmts:.1f}%", file=sys.stderr)
            return 1
        return 0
    finally:
        if os.path.exists(cov_path):
            os.remove(cov_path)


if __name__ == "__main__":
    sys.exit(main())
