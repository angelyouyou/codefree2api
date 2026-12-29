#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""用户文档与版本发布说明门禁。

检查三类问题：
1. 当前 VERSION 在 CHANGELOG.md / CHANGELOG.en.md 中都有章节，派生文件与文档源一致；
2. 控制台内嵌发布说明与随包离线文本非空，且更新说明指向当前版本；
3. Windows（zip / Inno / MSI）、macOS 应用包与 CLI 发布归档都登记了《使用说明.txt》
   与《更新说明.txt》，避免"文档生成了但没进包"。

用法：
    python3 scripts/gates/check-user-docs.py
"""
import os
import subprocess
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout  # noqa: E402

ROOT = layout.ROOT
DOC_NAMES = ("使用说明.txt", "更新说明.txt")
CHANNEL_FILES = (
    "packaging/windows/package.ps1",
    "scripts/build/package-windows.py",
    "packaging/windows/build-installer.ps1",
    "packaging/windows/build-msi.ps1",
    "scripts/ci/test-msi.ps1",
    "packaging/windows/installer.iss",
    "packaging/windows/installer.wxs",
    "packaging/macos/bundle.sh",
    "scripts/release/make-release.py",
)


def read(rel):
    with open(os.path.join(ROOT, rel), encoding="utf-8") as handle:
        return handle.read()


def main():
    version = layout.default_version()
    errors = []

    sync = subprocess.run(
        [sys.executable, os.path.join(ROOT, "scripts", "build", "sync-user-docs.py"), "--check"],
        cwd=ROOT,
        text=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
    )
    if sync.returncode != 0:
        detail = (sync.stderr or sync.stdout).strip()
        errors.append("文档同步检查失败：\n%s" % detail)

    update_text = read("packaging/docs/更新说明.txt")
    if "当前版本：%s" % version not in update_text:
        errors.append("packaging/docs/更新说明.txt 未标注当前版本 %s" % version)
    if read("packaging/docs/使用说明.txt").strip() == "":
        errors.append("packaging/docs/使用说明.txt 为空")
    for name in ("CHANGELOG.md", "CHANGELOG.en.md"):
        if read("src/web/console-src/src/content/%s" % name).strip() == "":
            errors.append("控制台内嵌发布说明 src/content/%s 为空" % name)
    for name in ("user-manual.md", "user-manual.en-US.md"):
        if os.path.exists(os.path.join(ROOT, "src/web/console-src/src/content", name)):
            errors.append("控制台不应再内嵌用户手册 src/content/%s" % name)

    for rel in CHANNEL_FILES:
        text = read(rel)
        for name in DOC_NAMES:
            if name not in text:
                errors.append("%s 未登记随包文档 %s" % (rel, name))

    if errors:
        for error in errors:
            print("✗ " + error, file=sys.stderr)
        return 1
    print("✓ 用户手册与版本发布说明门禁通过（版本 %s，%d 个打包通道）" % (version, len(CHANNEL_FILES)))
    return 0


if __name__ == "__main__":
    sys.exit(main())
