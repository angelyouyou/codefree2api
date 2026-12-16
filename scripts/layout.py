"""layout.py —— dist/ 分桶的唯一定义。scripts/ 下的 Python 工具都从这里取制品路径。

制品根只有一个 `dist/`，四桶按"轴"分，不再按调用者心情拼：

    dist/
    ├── bin/<goos>-<goarch>/   编译制品（codefree2api-server[.exe] 等）
    ├── staging/               中间物（macOS .app 装配、迁移快照、win-package 暂存）
    ├── reports/               机器可读结果（matrix / ci / parity / migration）
    └── release/               可交付件（zip / dmg / checksums / manifest）

为什么单独一个模块：这些路径原先散落在 15 个脚本里，`dist/host`、`dist/release`、
`dist/assemble`、`dist/parity` 各叫各的，改一次就漏一处。集中之后 Python 侧只有这一份；
bash / PowerShell 不能 import，它们的字面量由 `scripts/gates/check-layout.py` 扫描兜住。

布局说明见 docs/design/workspace-layout.md §2（唯一权威目录树）。
"""

import json
import os
import platform
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

DIST = os.path.join(ROOT, "dist")
BIN = os.path.join(DIST, "bin")
STAGE = os.path.join(DIST, "staging")
REPORT = os.path.join(DIST, "reports")
OUT = os.path.join(DIST, "release")

# module 名到 Go 风格的映射：制品目录名必须与 `go env GOOS/GOARCH` 一致，
# 否则 make 写的路径和脚本找的路径会各说各话。
_ARCH_ALIASES = {
    "x86_64": "amd64",
    "amd64": "amd64",
    "arm64": "arm64",
    "aarch64": "arm64",
    "i386": "386",
    "i686": "386",
}


def host_os():
    """本机 GOOS：windows / darwin / linux（Linux 不是交付平台，仅用于脚本自检）。"""
    if os.name == "nt":
        return "windows"
    if sys.platform == "darwin":
        return "darwin"
    return "linux"


def host_arch():
    """本机 GOARCH 风格的名字（arm64 / amd64），用于拼制品目录。"""
    return _ARCH_ALIASES.get(platform.machine().lower(), platform.machine().lower())


def bin_dir(goos=None, goarch=None):
    """dist/bin/<goos>-<goarch>；默认本机。"""
    return os.path.join(BIN, "%s-%s" % (goos or host_os(), goarch or host_arch()))


def server_name(goos=None):
    """跨平台 CLI 二进制文件名（Windows 带 .exe）。"""
    bin_name = product_meta()["binary_name"]
    return bin_name + (".exe" if (goos or host_os()) == "windows" else "")


def host_bin():
    """本机 CLI 制品路径（dist/bin/<本机平台>/codefree2api-server[.exe]）。"""
    return os.path.join(bin_dir(), server_name())


def parity_dir():
    """跨平台对拍快照目录：dist/reports/parity（机器结果，不是交付件）。"""
    return os.path.join(REPORT, "parity")


def migration_dir():
    """迁移夹具目录：dist/staging/migration（中间物）。"""
    return os.path.join(STAGE, "migration")


VERSION_FILE = os.path.join(ROOT, "VERSION")
CLIENT_VERSION_FILE = os.path.join(ROOT, "src", "internal", "config", "client_version.txt")
PRODUCT_FILE = os.path.join(ROOT, "packaging", "product.json")


def product_meta():
    """从 packaging/product.json 读取产品元数据（SSOT）。"""
    with open(PRODUCT_FILE, encoding="utf-8") as f:
        return json.load(f)


def product_field(key):
    """读取 product.json 的单个字段；缺字段直接报错，避免生成空文件名。"""
    value = str(product_meta().get(key, "")).strip()
    if not value:
        raise ValueError(f"packaging/product.json 缺少字段：{key}")
    return value


def artifact_prefix():
    """发布制品前缀：codefree2api。"""
    return product_field("artifact_prefix")


def desktop_zip_name(version, arch):
    """Windows 桌面 zip 文件名。"""
    return f"{artifact_prefix()}_{version}_windows_{arch}_desktop.zip"


def desktop_setup_name(version, arch):
    """Inno setup.exe 文件名。"""
    return f"{artifact_prefix()}_{version}_windows_{arch}_desktop_setup.exe"


def desktop_msi_name(version, arch):
    """MSI 文件名。"""
    return f"{artifact_prefix()}_{version}_windows_{arch}_desktop.msi"


def macos_dmg_name(version, arch):
    """macOS DMG 文件名。"""
    return f"{artifact_prefix()}_{version}_macos_{arch}.dmg"


def macos_app_name():
    """macOS .app 目录名（带 .app 后缀）。"""
    return product_field("display_name") + ".app"


def default_version():
    """从仓库根目录 VERSION 文件读取默认版本号（SSOT）。"""
    with open(VERSION_FILE, encoding="utf-8") as f:
        ver = f.read().strip()
    if not ver:
        raise ValueError(f"VERSION 文件为空: {VERSION_FILE}")
    return ver


def client_version():
    """上报给上游的客户端版本（与 Go embed 共用 src/internal/config/client_version.txt）。"""
    with open(CLIENT_VERSION_FILE, encoding="utf-8") as f:
        ver = f.read().strip()
    if not ver:
        raise ValueError(f"client_version 文件为空: {CLIENT_VERSION_FILE}")
    return ver


def release_dir():
    """可交付件目录：dist/release。"""
    return OUT
