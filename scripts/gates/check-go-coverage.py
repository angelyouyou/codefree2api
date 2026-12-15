# -*- coding: utf-8 -*-
"""后端 Go 语句覆盖率门禁：核心可单测包总语句覆盖率 >= 90%。

统计口径刻意排除两类"装配/外壳"包，它们仍会被 `go test ./...` 执行，但不参与
语句覆盖率分母：

* `internal/bootstrap`：进程装配、信号处理与 HTTP 服务生命周期，由 lifecycle
  用例与三平台冒烟覆盖；大量分支只在真实监听/退出路径触发，单测里重复搭建
  进程环境并不能提高对业务逻辑的判别力。
* `internal/desktopapp`：窗口、托盘、菜单栏与平台自启实现，依赖 GUI 会话；
  CI 只做 stub 构建，真实行为由 `scripts/ci/desktop-verify.sh` 与真机验收覆盖。

这样门禁度量的是协议、存储、鉴权、上游与配置等可独立单测的核心逻辑，而不是
用平台 stub 的覆盖率高低决定是否放行。阈值仍为 90%，没有下调。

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

# 不进入覆盖率分母的包（路径片段，便于同时匹配绝对/模块内路径）。
EXCLUDED_PACKAGE_MARKERS = (
    "/internal/bootstrap/",
    "/internal/desktopapp/",
)


def summarize_profile(cov_path):
    """按语句数汇总 profile，返回（已覆盖语句, 总语句, 被排除语句）。"""
    covered = 0
    total = 0
    excluded = 0
    with open(cov_path, encoding="utf-8") as fh:
        for line in fh:
            if not line or line.startswith("mode:"):
                continue
            location, stmts, count = line.rsplit(" ", 2)
            stmts = int(stmts)
            if any(marker in location for marker in EXCLUDED_PACKAGE_MARKERS):
                excluded += stmts
                continue
            total += stmts
            if int(count) > 0:
                covered += stmts
    return covered, total, excluded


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
        covered, total, excluded = summarize_profile(cov_path)
        if total == 0:
            print("覆盖率 profile 未包含核心包语句", file=sys.stderr)
            return 1
        pct = covered * 100.0 / total
        print(
            f"Go 核心后端语句覆盖率：{pct:.1f}%（{covered}/{total}，"
            f"已排除 bootstrap/desktopapp 外壳 {excluded} 条；"
            f"门禁阈值 >= {args.min_stmts:.1f}%）"
        )
        if pct < args.min_stmts:
            print(f"覆盖率不达标：{pct:.1f}% < {args.min_stmts:.1f}%", file=sys.stderr)
            return 1
        return 0
    finally:
        if os.path.exists(cov_path):
            os.remove(cov_path)


if __name__ == "__main__":
    sys.exit(main())
