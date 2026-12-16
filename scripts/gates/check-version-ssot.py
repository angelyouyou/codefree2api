# -*- coding: utf-8 -*-
"""版本号与产品元数据 SSOT 门禁：确保 VERSION 与 packaging/product.json 为唯一数据源。"""
import json
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402

ROOT = layout.ROOT
SEMVER_QUAD_RE = re.compile(r"^\d+\.\d+\.\d+(?:\.\d+)?$")
SEMVER3_RE = re.compile(r"^\d+\.\d+\.\d+$")


def read_text(rel_path):
    with open(os.path.join(ROOT, rel_path), encoding="utf-8") as f:
        return f.read()


def check_version_ssot(errors):
    if not os.path.exists(layout.VERSION_FILE):
        errors.append(f"缺少根目录版本文件 {layout.VERSION_FILE}")
        return ""

    version = layout.default_version()
    if not SEMVER_QUAD_RE.match(version):
        errors.append(f"VERSION 格式无效：{version!r}（期望 x.y.z 或 x.y.z.w）")

    mk = read_text("Makefile")
    if "< VERSION" not in mk:
        errors.append("Makefile 未从根目录 VERSION 文件读取默认版本")

    bundle_sh = read_text("packaging/macos/bundle.sh")
    if 'VERSION="dev"' in bundle_sh or '"$ROOT/VERSION"' not in bundle_sh:
        errors.append("packaging/macos/bundle.sh 未从根目录 VERSION 读取默认版本")

    for rel in (
        "scripts/build/package-windows.py",
        "scripts/build/build-matrix.py",
        "scripts/ci.py",
    ):
        if "layout.default_version()" not in read_text(rel):
            errors.append(f"{rel} 未使用 layout.default_version() 作为默认版本")

    for rel in (
        "packaging/windows/package.ps1",
        "packaging/windows/build-installer.ps1",
        "packaging/windows/build-msi.ps1",
    ):
        text = read_text(rel)
        if '[string]$Version = ""' not in text or 'Join-Path $Root "VERSION"' not in text:
            errors.append(f"{rel} 未将默认 -Version 指向根目录 VERSION")

    iss = read_text("packaging/windows/installer.iss")
    if f'#define AppVersion "{version}"' not in iss:
        errors.append(f"packaging/windows/installer.iss 的 #define AppVersion 兜底值不是 {version}")

    if f'defaultWinVersion = "{version}"' not in read_text("src/cmd/winres/version.go"):
        errors.append(f"src/cmd/winres/version.go 的 defaultWinVersion 不是 {version}")

    if f'version="{version}"' not in read_text("src/cmd/winres/app.manifest"):
        errors.append(f"src/cmd/winres/app.manifest 的 assemblyIdentity version 不是 {version}")

    semver3 = ".".join(version.split(".")[:3])
    pkg = json.loads(read_text("src/web/console-src/package.json"))
    if pkg.get("version") != semver3:
        errors.append(f"src/web/console-src/package.json version={pkg.get('version')!r}，应为 {semver3!r}")
    if "sync-version.mjs" not in pkg.get("scripts", {}).get("prebuild", ""):
        errors.append("src/web/console-src/package.json 缺少 prebuild: sync-version.mjs")

    lock = json.loads(read_text("src/web/console-src/package-lock.json"))
    if lock.get("version") != semver3:
        errors.append(f"src/web/console-src/package-lock.json version={lock.get('version')!r}，应为 {semver3!r}")
    root_pkg = lock.get("packages", {}).get("", {})
    if root_pkg.get("version") != semver3:
        errors.append(
            f"src/web/console-src/package-lock.json packages[''] version={root_pkg.get('version')!r}，应为 {semver3!r}"
        )

    if not os.path.exists(os.path.join(ROOT, "scripts", "build", "sync-version.py")):
        errors.append("缺少版本播种脚本 scripts/build/sync-version.py")

    return version


def check_client_version_ssot(errors):
    """client_version 只能有一个源：src/internal/config/client_version.txt。"""
    if not os.path.exists(layout.CLIENT_VERSION_FILE):
        errors.append(f"缺少客户端版本源文件 {layout.CLIENT_VERSION_FILE}")
        return

    ver = layout.client_version()
    if not SEMVER3_RE.match(ver):
        errors.append(f"client_version 格式无效：{ver!r}（期望 x.y.z）")

    config_go = read_text("src/internal/config/config.go")
    if "//go:embed client_version.txt" not in config_go:
        errors.append("config.go 未通过 go:embed 读取 client_version.txt")
    if "DefaultClientVersion = strings.TrimSpace(clientVersionFile)" not in config_go:
        errors.append("DefaultClientVersion 未从嵌入的 client_version.txt 派生")
    if re.search(r'DefaultClientVersion\s*=\s*"', config_go):
        errors.append("config.go 仍保留 DefaultClientVersion 字面量")

    quota = read_text("scripts/tools/quota.py")
    if "layout.client_version()" not in quota:
        errors.append("scripts/tools/quota.py 未使用 layout.client_version()")
    if re.search(r'^CLIENT_VERSION\s*=\s*"', quota, re.MULTILINE):
        errors.append("scripts/tools/quota.py 仍保留 CLIENT_VERSION 字面量")

    for line in read_text("deploy/windows/config.yaml.example").splitlines():
        if line.strip().startswith("client_version:"):
            errors.append("config.yaml.example 不应硬编码 client_version；默认值来自 client_version.txt")
            break

    if '"client_version 默认值", cfg.ClientVersion, "' in read_text("src/internal/config/config_test.go"):
        errors.append("config_test.go 仍硬编码 client_version 期望值")


def check_product_ssot(errors):
    if not os.path.exists(layout.PRODUCT_FILE):
        errors.append(f"缺少产品元数据文件 {layout.PRODUCT_FILE}")
        return None

    meta = layout.product_meta()
    for key in (
        "display_name",
        "product_id",
        "binary_name",
        "artifact_prefix",
        "install_dir_name",
        "start_menu_name",
        "data_dir_name",
        "macos_bundle_id",
        "macos_agent_id",
        "macos_firewall_anchor",
        "windows_install_registry_key",
        "windows_autostart_value",
        "default_port",
        "homepage",
        "copyright_year",
        "license",
    ):
        if not str(meta.get(key, "")).strip():
            errors.append(f"packaging/product.json 缺少字段：{key}")

    display_name = meta["display_name"]
    product_id = meta["product_id"]
    binary_name = meta["binary_name"]
    license_name = meta["license"]
    artifact_prefix = meta["artifact_prefix"]
    install_dir_name = meta["install_dir_name"]
    start_menu_name = meta["start_menu_name"]
    data_dir_name = meta["data_dir_name"]
    bundle_id = meta["macos_bundle_id"]
    agent_id = meta["macos_agent_id"]

    if "product_meta()" not in read_text("scripts/layout.py"):
        errors.append("scripts/layout.py 未使用 product_meta() 派生 binary_name")

    if "packaging/product.json" not in read_text("Makefile"):
        errors.append("Makefile 未从 packaging/product.json 读取 BIN_NAME")

    if "packaging/product.json" not in read_text("packaging/macos/bundle.sh"):
        errors.append("packaging/macos/bundle.sh 未从 packaging/product.json 读取 display_name")

    if r"packaging\product.json" not in read_text("packaging/windows/package.ps1"):
        errors.append("packaging/windows/package.ps1 未从 packaging/product.json 读取 binary_name")

    if not os.path.exists(os.path.join(ROOT, "scripts", "build", "sync-product.py")):
        errors.append("缺少产品播种脚本 scripts/build/sync-product.py")
    if "sync-product.py --check" not in read_text("Makefile"):
        errors.append("make lint 未执行 sync-product.py --check")
    if "sync-product.py --check" not in read_text("scripts/ci/guard.sh"):
        errors.append("scripts/ci/guard.sh 未执行 sync-product.py --check")

    inno_product = read_text("packaging/windows/product.iss")
    for macro, value in (
        ("ProductName", display_name),
        ("ProductPublisher", product_id),
        ("ArtifactPrefix", artifact_prefix),
        ("BinaryName", binary_name),
        ("InstallDirName", install_dir_name),
        ("StartMenuName", start_menu_name),
    ):
        expected = f'#define {macro} "{value}"'
        if expected not in inno_product:
            errors.append(f"packaging/windows/product.iss 缺少：{expected}")

    iss = read_text("packaging/windows/installer.iss")
    for expected in (
        '#include "product.iss"',
        "AppName={#ProductName}",
        "AppPublisher={#ProductPublisher}",
        "DefaultDirName={localappdata}\\Programs\\{#InstallDirName}",
        "{#BinaryName}.exe",
        "Name: \"{autoprograms}\\{#StartMenuName}\"",
    ):
        if expected not in iss:
            errors.append(f"packaging/windows/installer.iss 缺少 product.iss 派生声明：{expected}")

    wix_product = read_text("packaging/windows/product.wxi")
    for macro, value in (
        ("ProductName", display_name),
        ("ProductPublisher", product_id),
        ("ArtifactPrefix", artifact_prefix),
        ("BinaryName", binary_name),
        ("InstallDirName", install_dir_name),
        ("StartMenuName", start_menu_name),
    ):
        expected = f'<?define {macro}="{value}" ?>'
        if expected not in wix_product:
            errors.append(f"packaging/windows/product.wxi 缺少：{expected}")

    wxs = read_text("packaging/windows/installer.wxs")
    for expected in (
        "<?include product.wxi ?>",
        'Name="$(var.ProductName)"',
        'Manufacturer="$(var.ProductPublisher)"',
        'Name="$(var.InstallDirName)"',
        '$(var.BinaryName).exe',
    ):
        if expected not in wxs:
            errors.append(f"packaging/windows/installer.wxs 缺少 product.wxi 派生声明：{expected}")

    go_product = read_text("src/internal/product/product.go")
    for const, value in (
        ("DisplayName", display_name),
        ("ProductID", product_id),
        ("BinaryName", binary_name),
        ("ArtifactPrefix", artifact_prefix),
        ("InstallDirName", install_dir_name),
        ("StartMenuName", start_menu_name),
        ("DataDirName", data_dir_name),
        ("MacOSBundleID", bundle_id),
        ("MacOSAgentID", agent_id),
    ):
        if f'{const}' not in go_product or f'"{value}"' not in go_product:
            errors.append(f"src/internal/product/product.go 的 {const} 与 product.json 不一致")

    winres_ver = read_text("src/cmd/winres/version.go")
    if "loadProductMeta" not in winres_ver or "internal/product" not in winres_ver:
        errors.append("src/cmd/winres/version.go 未接入 packaging/product.json / internal/product")

    for locale in ("zh-CN", "en-US"):
        loc_text = read_text(f"src/web/console-src/src/i18n/locales/{locale}/common.json")
        if display_name not in loc_text or f"{license_name} License" not in loc_text:
            errors.append(f"前端 i18n ({locale}/common.json) 与 packaging/product.json 不一致")

    desktop_windows = read_text("src/internal/desktopapp/desktop_windows.go")
    if display_name not in desktop_windows and "product.DisplayName" not in desktop_windows:
        errors.append("src/internal/desktopapp/desktop_windows.go 托盘文案未与 display_name 一致")
    for rel, needle in (
        ("src/internal/config/config.go", "product.DefaultPort"),
        ("src/internal/config/config.go", "product.DataDirName"),
        ("src/internal/settings/settings.go", "product.DefaultPort"),
        ("src/internal/platform/datadir_windows.go", "product.DataDirName"),
        ("src/internal/platform/datadir_darwin.go", "product.DataDirName"),
        ("src/internal/platform/firewall.go", "product.DisplayName"),
        ("src/internal/autostart/config.go", "product.ArtifactPrefix"),
        ("src/internal/autostart/launchd.go", "product.MacOSAgentID"),
        ("src/internal/bootstrap/firewall.go", "product.DefaultPort"),
        ("src/internal/setup/setup.go", "product.DefaultPort"),
        ("packaging/macos/bundle.sh", "product_field binary_name"),
        ("packaging/windows/build-installer.ps1", "packaging\\product.json"),
        ("packaging/windows/build-msi.ps1", "packaging\\product.json"),
        ("scripts/ci/test-msi.ps1", "packaging\\product.json"),
        ("scripts/ci/package-windows.ps1", "packaging\\product.json"),
    ):
        if needle not in read_text(rel):
            errors.append(f"{rel} 未接入产品 SSOT：{needle}")

    desktop_darwin_m = read_text("src/internal/desktopapp/desktop_darwin.m")
    if display_name not in desktop_darwin_m and "CODEFREE_PRODUCT_NAME" not in desktop_darwin_m:
        errors.append("src/internal/desktopapp/desktop_darwin.m 菜单栏名称未与 product.json 一致")

    return meta


def check_ci_release_version(errors):
    """CI 桌面作业与发布脚本必须共用同一版本号，且发布附件要包含两端桌面制品。"""
    win = read_text(".github/workflows/reusable-windows.yml")
    mac = read_text(".github/workflows/reusable-macos.yml")
    release_sh = read_text("scripts/ci/release.sh")
    release_wf = read_text(".github/workflows/reusable-release.yml")

    for rel, text in (
        (".github/workflows/reusable-windows.yml", win),
        (".github/workflows/reusable-macos.yml", mac),
        ("scripts/ci/release.sh", release_sh),
    ):
        if "release-version.sh" not in text:
            errors.append(f"{rel} 未使用 scripts/ci/release-version.sh 生成统一版本号")
        if "run_number" in text:
            errors.append(f"{rel} 仍在使用 github.run_number，会与发布版本号不一致")

    copy_pos = release_sh.find('cp "$src" "$release"/')
    make_pos = release_sh.find("python scripts/release/make-release.py")
    if copy_pos < 0 or make_pos < 0 or copy_pos > make_pos:
        errors.append("scripts/ci/release.sh 必须在 make-release.py 之前并入桌面制品，"
                      "否则 checksums/manifest 覆盖不到它们")
    if "sha256sum *_desktop_setup.exe" in release_sh:
        errors.append("scripts/ci/release.sh 仍在手工追加 setup.exe 摘要；应让 make-release.py 统一登记")

    for artifact in ("desktop-windows-latest", "desktop-macos-latest"):
        if f"name: {artifact}" not in release_wf:
            errors.append(f"发布工作流没有下载 {artifact}，发布附件会缺少对应桌面制品")

    bap = read_text("scripts/ci/build-and-probe.sh")
    if "release-version.sh" not in bap:
        errors.append("scripts/ci/build-and-probe.sh 未将默认版本统一到 release-version.sh")
    for rel, text in (
        (".github/workflows/reusable-windows.yml", win),
        (".github/workflows/reusable-macos.yml", mac),
    ):
        for line in text.splitlines():
            if "build-and-probe.sh" in line and "release-version.sh" not in line:
                errors.append(f"{rel} 的 build-and-probe 调用未使用 release-version.sh")
        if "ci-${{ github.sha }}" in text:
            errors.append(f"{rel} 仍直接使用完整 github.sha 生成版本号")


def main():
    errors = []
    version = check_version_ssot(errors)
    meta = check_product_ssot(errors)
    check_client_version_ssot(errors)
    check_ci_release_version(errors)

    if errors:
        print("SSOT 门禁失败：", file=sys.stderr)
        for err in errors:
            print(f"  - {err}", file=sys.stderr)
        print("提示：修改 VERSION 后运行 make sync-version 自动同步派生文件。", file=sys.stderr)
        return 1

    print(
        f"✓ SSOT 门禁通过（VERSION={version}，product={meta['display_name']} / {meta['binary_name']}）"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
