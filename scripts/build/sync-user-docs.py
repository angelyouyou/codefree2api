#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""把用户手册与版本发布说明同步到控制台内嵌资源与发布包离线文本。

唯一源：
    * docs/guides/user-manual.md / docs/guides/user-manual.en-US.md
    * CHANGELOG.md / CHANGELOG.en.md（章节标题必须包含根目录 VERSION）

派生文件：
    * src/web/console-src/src/content/*.md（Vite ?raw 内嵌到控制台）
    * packaging/docs/使用说明.txt、packaging/docs/更新说明.txt（随包离线文本）

用法：
    python3 scripts/build/sync-user-docs.py
    python3 scripts/build/sync-user-docs.py --check
"""
import argparse
import os
import re
import sys
from pathlib import Path

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout  # noqa: E402

ROOT = Path(layout.ROOT)
CONTENT_DIR = "src/web/console-src/src/content"
PACKAGING_DOCS_DIR = "packaging/docs"
MANUAL_SOURCES = {
    "zh-CN": "docs/guides/user-manual.md",
    "en-US": "docs/guides/user-manual.en-US.md",
}
CHANGELOG_SOURCES = {
    "zh-CN": "CHANGELOG.md",
    "en-US": "CHANGELOG.en.md",
}
GENERATED_MARK = "<!-- 由 scripts/build/sync-user-docs.py 从 {source} 生成，请勿手工修改。 -->\n"


def read_text(rel):
    path = ROOT / rel
    if not path.is_file():
        raise SystemExit("缺少文档源：%s" % rel)
    return path.read_text(encoding="utf-8").replace("\r\n", "\n").replace("\r", "\n")


def version_heading_pattern(version):
    return re.compile(r"^##\s+\[?v?%s\]?(?:\s|$)" % re.escape(version), re.MULTILINE)


def extract_version_section(changelog, version, rel):
    heading = version_heading_pattern(version).search(changelog)
    if not heading:
        raise SystemExit("%s 缺少当前版本 %s 的章节标题（应形如 `## [%s] - YYYY-MM-DD`）" % (rel, version, version))
    start = heading.start()
    next_heading = re.search(r"^##\s+", changelog[heading.end():], re.MULTILINE)
    end = heading.end() + next_heading.start() if next_heading else len(changelog)
    section = changelog[start:end].strip()
    if not section:
        raise SystemExit("%s 的版本 %s 章节为空" % (rel, version))
    return section + "\n"


def markdown_to_text(markdown):
    lines = []
    for raw in markdown.split("\n"):
        line = raw.rstrip()
        if re.match(r"^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$", line):
            continue
        line = re.sub(r"^#{1,6}\s+", "", line)
        line = re.sub(r"\[([^\]]+)\]\(([^)]+)\)", r"\1（\2）", line)
        line = line.replace("**", "").replace("__", "").replace("`", "")
        if line.strip().startswith("|") and line.strip().endswith("|"):
            cells = [cell.strip() for cell in line.strip().strip("|").split("|")]
            line = " | ".join(cells)
        lines.append(line)
    text = "\n".join(lines)
    text = re.sub(r"\n{3,}", "\n\n", text)
    return text.strip() + "\n"


def build_outputs():
    version = layout.default_version()
    manuals = {lang: read_text(rel) for lang, rel in MANUAL_SOURCES.items()}
    changelogs = {lang: read_text(rel) for lang, rel in CHANGELOG_SOURCES.items()}
    sections = {
        lang: extract_version_section(changelogs[lang], version, CHANGELOG_SOURCES[lang])
        for lang in CHANGELOG_SOURCES
    }
    for lang, rel in MANUAL_SOURCES.items():
        if not manuals[lang].strip():
            raise SystemExit("%s 不能为空" % rel)

    outputs = {}
    for lang, source in MANUAL_SOURCES.items():
        outputs["%s/%s" % (CONTENT_DIR, os.path.basename(source))] = (
            GENERATED_MARK.format(source=source) + manuals[lang]
        )
    for lang, source in CHANGELOG_SOURCES.items():
        outputs["%s/%s" % (CONTENT_DIR, os.path.basename(source))] = (
            GENERATED_MARK.format(source=source) + changelogs[lang]
        )
    outputs["%s/使用说明.txt" % PACKAGING_DOCS_DIR] = markdown_to_text(manuals["zh-CN"])
    update_text = "CodeFree 2API 更新说明\n\n当前版本：%s\n\n%s" % (
        version,
        markdown_to_text(sections["zh-CN"]),
    )
    outputs["%s/更新说明.txt" % PACKAGING_DOCS_DIR] = update_text
    return outputs


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="只检查派生文件是否与文档源一致，不写文件")
    args = parser.parse_args()

    outputs = build_outputs()
    stale = []
    for rel, content in sorted(outputs.items()):
        path = ROOT / rel
        old = None
        if path.is_file():
            old = path.read_text(encoding="utf-8").replace("\r\n", "\n").replace("\r", "\n")
        if old == content:
            continue
        stale.append(rel)
        if args.check:
            continue
        path.parent.mkdir(parents=True, exist_ok=True)
        with open(path, "w", encoding="utf-8", newline="\n") as handle:
            handle.write(content)

    if args.check and stale:
        print("用户文档派生文件与文档源不一致：", file=sys.stderr)
        for rel in stale:
            print("  - %s" % rel, file=sys.stderr)
        print("运行 make sync-docs 自动同步。", file=sys.stderr)
        return 1
    if args.check:
        print("✓ 用户文档与发布包离线文本已同步（版本 %s）" % layout.default_version())
    elif stale:
        for rel in stale:
            print("已同步：%s" % rel)
    else:
        print("用户文档无需更新")
    return 0


if __name__ == "__main__":
    sys.exit(main())
