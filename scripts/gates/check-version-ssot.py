# -*- coding: utf-8 -*-
"""版本号 SSOT 门禁：确保根目录 VERSION 为唯一版本数据源，各脚本与资源不偏离。"""
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402

ROOT = layout.ROOT
SEMVER_QUAD_RE = re.compile(r"^\d+\.\d+\.\d+(?:\.\d+)?$")


def read_text(rel_path):
    with open(os.path.join(ROOT, rel_path), encoding="utf-8") as f:
        return f.read()


def main():
    errors = []

    if not os.path.exists(layout.VERSION_FILE):
        print(f"错误：缺少根目录版本文件 {layout.VERSION_FILE}", file=sys.stderr)
        return 1

    version = layout.default_version()
    if not SEMVER_QUAD_RE.match(version):
        errors.append(f"VERSION 格式无效：{version!r}（期望 x.y.z 或 x.y.z.w）")

    # 1) Makefile 不再硬编码回退字面量
    mk = read_text("Makefile")
    if "< VERSION" not in mk:
        errors.append("Makefile 未从根目录 VERSION 文件读取默认版本")

    # 2) macOS bundle.sh 默认读取 VERSION
    bundle_sh = read_text("packaging/macos/bundle.sh")
    if 'VERSION="dev"' in bundle_sh or '"$ROOT/VERSION"' not in bundle_sh:
        errors.append("packaging/macos/bundle.sh 未从根目录 VERSION 读取默认版本")

    # 3) Python 构建与 CI 脚本统一使用 layout.default_version()
    for rel in (
        "scripts/build/package-windows.py",
        "scripts/build/build-matrix.py",
        "scripts/ci.py",
    ):
        text = read_text(rel)
        if "layout.default_version()" not in text:
            errors.append(f"{rel} 未使用 layout.default_version() 作为默认版本")

    # 4) Windows PowerShell 打包脚本默认读取 VERSION
    for rel in (
        "packaging/windows/package.ps1",
        "packaging/windows/build-installer.ps1",
        "packaging/windows/build-msi.ps1",
    ):
        text = read_text(rel)
        if '[string]$Version = ""' not in text or 'Join-Path $Root "VERSION"' not in text:
            errors.append(f"{rel} 未将默认 -Version 指向根目录 VERSION")

    # 5) installer.iss 兜底值、winres 默认值与 app.manifest 须与 VERSION 一致
    iss = read_text("packaging/windows/installer.iss")
    if f'#define AppVersion "{version}"' not in iss:
        errors.append(f"packaging/windows/installer.iss 的 #define AppVersion 兜底值不是 {version}")

    winres_ver = read_text("src/cmd/winres/version.go")
    if f'defaultWinVersion = "{version}"' not in winres_ver:
        errors.append(f"src/cmd/winres/version.go 的 defaultWinVersion 不是 {version}")

    manifest = read_text("src/cmd/winres/app.manifest")
    if f'version="{version}"' not in manifest:
        errors.append(f"src/cmd/winres/app.manifest 的 assemblyIdentity version 不是 {version}")

    if errors:
        print("版本号 SSOT 门禁失败：", file=sys.stderr)
        for err in errors:
            print(f"  - {err}", file=sys.stderr)
        return 1

    print(f"✓ 版本号 SSOT 门禁通过（VERSION={version}，所有构建/打包/winres 入口一致）")
    return 0


if __name__ == "__main__":
    sys.exit(main())
