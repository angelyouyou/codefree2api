# -*- coding: utf-8 -*-
"""后端 Go 魔鬼数字与裸字符串门禁：防止未命名常量散落在业务函数体中。

默认检查本次控制台架构重点维护的 Go 文件（console.go / embed.go / theme_test.go），
传入 `--all` 可对 `src/` 全量 Go 源码进行审计。
"""

import argparse
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402

ROOT = layout.ROOT
DEFAULT_TARGETS = [
    os.path.join(ROOT, "src", "internal", "api", "console.go"),
    os.path.join(ROOT, "src", "web", "console", "embed.go"),
    os.path.join(ROOT, "src", "web", "console", "theme_test.go"),
]
ALLOWED_NUMS = {"0", "1", "0.0"}
MAGIC_NUM_RE = re.compile(r"\b\d+(?:\.\d+)?\b")
BARE_STR_RE = re.compile(r'"([^"\\]{2,})"')
ALLOWED_STRS = {
    "GET",
    "POST",
    "PUT",
    "DELETE",
    "/",
    "..",
    "assets/",
}


def scan_file(path):
    """扫描单个 Go 文件在 const/var 块之外的魔鬼数字与重复裸字符串。"""
    with open(path, "r", encoding="utf-8") as f:
        lines = f.readlines()

    issues = []
    in_const_or_import = False
    str_counts = {}
    for idx, raw in enumerate(lines, 1):
        line = raw.split("//", 1)[0].strip()
        if not line:
            continue
        if line.startswith(("const (", "import (", "var contentTypes =")):
            in_const_or_import = True
            continue
        if in_const_or_import:
            if line in (")", "}"):
                in_const_or_import = False
            continue
        if line.startswith(("const ", "import ", "package ")):
            continue
        for s in BARE_STR_RE.findall(line):
            if s not in ALLOWED_STRS and not s.startswith("%"):
                str_counts.setdefault(s, []).append(idx)
        code_only = BARE_STR_RE.sub('""', line)
        for num in MAGIC_NUM_RE.findall(code_only):
            if num not in ALLOWED_NUMS:
                issues.append(f"{os.path.relpath(path, ROOT)}:{idx}: 发现未提取为常量的数字 {num}")

    for s, locs in str_counts.items():
        if len(locs) >= 2:
            issues.append(f"{os.path.relpath(path, ROOT)}:{locs}: 重复裸字符串 {s!r} 出现 {len(locs)} 次，请提取为 const")
    return issues


def main():
    ap = argparse.ArgumentParser(description="检查 Go 代码中的魔鬼数字与重复裸字符串")
    ap.add_argument("files", nargs="*", help="指定待检查的 Go 文件")
    args = ap.parse_args()
    targets = [os.path.abspath(p) for p in args.files] if args.files else DEFAULT_TARGETS

    all_issues = []
    for t in targets:
        all_issues.extend(scan_file(t))

    if all_issues:
        for item in all_issues:
            print(item, file=sys.stderr)
        return 1
    print(f"✓ Go 魔鬼数字与裸字符串门禁通过（已检查 {len(targets)} 个文件）")
    return 0


if __name__ == "__main__":
    sys.exit(main())
