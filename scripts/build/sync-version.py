# -*- coding: utf-8 -*-
"""把根目录 VERSION 同步到所有需要版本号的派生文件。

根目录 VERSION 是唯一源；本脚本只负责“播种”，不参与构建决策。`--check` 只读检查，
适合门禁；默认模式直接写回，适合发版前执行 `make sync-version`。
"""
import argparse
import json
import os
import re
import sys
from pathlib import Path

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout  # noqa: E402

ROOT = Path(layout.ROOT)


def read_text(path):
    with open(path, encoding="utf-8", newline="") as f:
        return f.read()


def write_text(path, text):
    with open(path, "w", encoding="utf-8", newline="") as f:
        f.write(text)


def replace_once(text, pattern, replacement, rel, changes):
    new_text, count = re.subn(pattern, replacement, text, count=1, flags=re.MULTILINE)
    if count != 1:
        raise SystemExit(f"同步失败：{rel} 未匹配到 {pattern}")
    if new_text != text:
        changes.append(rel)
    return new_text


def sync_go_version(version, changes):
    rel = "src/cmd/winres/version.go"
    path = ROOT / rel
    text = replace_once(
        read_text(path),
        r'^(\s*defaultWinVersion\s*=\s*")[^"]*(")',
        rf"\g<1>{version}\g<2>",
        rel,
        changes,
    )
    return {rel: text}


def sync_manifest(version, changes):
    rel = "src/cmd/winres/app.manifest"
    path = ROOT / rel
    text = replace_once(
        read_text(path),
        r'(<assemblyIdentity\s+version=")[^"]*(")',
        rf"\g<1>{version}\g<2>",
        rel,
        changes,
    )
    return {rel: text}


def sync_inno_fallback(version, changes):
    rel = "packaging/windows/installer.iss"
    path = ROOT / rel
    text = replace_once(
        read_text(path),
        r'^(\s*#define\s+AppVersion\s+")[^"]*(")',
        rf"\g<1>{version}\g<2>",
        rel,
        changes,
    )
    return {rel: text}


def sync_console_versions(semver3, changes):
    outputs = {}
    for rel in ("src/web/console-src/package.json", "src/web/console-src/package-lock.json"):
        path = ROOT / rel
        data = json.loads(read_text(path))
        before = json.dumps(data, ensure_ascii=False, indent=2) + "\n"
        data["version"] = semver3
        if rel.endswith("package-lock.json") and isinstance(data.get("packages"), dict):
            root_pkg = data["packages"].get("")
            if isinstance(root_pkg, dict):
                root_pkg["version"] = semver3
        text = json.dumps(data, ensure_ascii=False, indent=2) + "\n"
        if text != before:
            changes.append(rel)
        outputs[rel] = text
    return outputs


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="只检查是否一致，不写文件")
    args = parser.parse_args()

    version = layout.default_version()
    semver3 = ".".join(version.split(".")[:3])
    if not re.match(r"^\d+\.\d+\.\d+$", semver3):
        raise SystemExit(f"VERSION 无法派生三段版本号：{version!r}")

    changes = []
    outputs = {}
    outputs.update(sync_go_version(version, changes))
    outputs.update(sync_manifest(version, changes))
    outputs.update(sync_inno_fallback(version, changes))
    outputs.update(sync_console_versions(semver3, changes))

    if changes and args.check:
        print("版本派生文件与 VERSION 不一致：", file=sys.stderr)
        for rel in changes:
            print(f"  - {rel}", file=sys.stderr)
        print("运行 make sync-version 自动同步。", file=sys.stderr)
        return 1

    for rel, text in outputs.items():
        if rel in changes:
            write_text(ROOT / rel, text)

    if changes:
        print(f"✓ 已从 VERSION={version} 同步：{', '.join(changes)}")
    else:
        print(f"✓ 版本派生文件已与 VERSION={version} 一致")
    return 0


if __name__ == "__main__":
    sys.exit(main())
