#!/usr/bin/env python3
"""检查 MSI 构建、安装验证与发布链路没有漏接。"""
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def read(path):
    return (ROOT / path).read_text(encoding="utf-8")


def main():
    problems = []
    package = read("scripts/ci/package-windows.ps1")
    for token in ("build-msi.ps1", '@("amd64", "arm64")', "PROCESSOR_ARCHITECTURE", "$LASTEXITCODE"):
        if token not in package:
            problems.append(f"package-windows.ps1 缺少 {token}")

    release = read("scripts/ci/release.sh")
    for token in ("desktop_win_msi", "_desktop.msi"):
        if token not in release:
            problems.append(f"release.sh 缺少 {token}")

    workflow = read(".github/workflows/reusable-windows.yml")
    for token in ("windows-11-arm", "test-msi.ps1", "MSI 安装验证"):
        if token not in workflow:
            problems.append(f"reusable-windows.yml 缺少 {token}")

    installer = read("packaging/windows/installer.wxs")
    for token in ('Scope="perUser"', "MajorUpgrade", "MediaTemplate", "使用说明.txt", "更新说明.txt"):
        if token not in installer:
            problems.append(f"installer.wxs 缺少 {token}")

    product_wxi = read("packaging/windows/product.wxi")
    for token in ("<Include>", "</Include>"):
        if token not in product_wxi:
            problems.append(f"product.wxi 缺少 {token}（WiX v6 WIX0104）")

    wix = read("scripts/ci/install-wix.ps1")
    if '"6.0.2"' not in wix:
        problems.append("install-wix.ps1 未固定 WiX 6.0.2")
    if "eula accept" in wix:
        problems.append("install-wix.ps1 不应依赖 WiX 7 的 OSMF EULA")

    if problems:
        print("✗ MSI 流水线检查失败：")
        for problem in problems:
            print(f"  - {problem}")
        return 1
    print("✓ MSI 构建、安装验证与发布链路完整")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
