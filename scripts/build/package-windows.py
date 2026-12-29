# -*- coding: utf-8 -*-
"""Windows 桌面包（zip）—— 无 PowerShell 时的等价实现。

`packaging/windows/package.ps1` 是唯一权威实现：它做构建、PE 断言、组装、打包、回读校验，
在 Windows 上跑。但**打 Windows 包这件事本身不需要 Windows**——`-tags desktop` 的托盘代码
是纯 syscall（CGO_ENABLED=0），`-H windowsgui` 只是改 PE 头的一个字段，zip 也只是 zip。
所以 macOS/Linux 上想给用户一份带托盘的 exe 时，缺的只有 PowerShell 这个执行器。

本脚本补的就是这一格。它刻意**不复制**包内文本：`快速开始.txt` 与两个自启 .cmd 的内容
仍从 ps1 里提取（`$readme` / `$autostartOn` / `$autostartOff` 三个 here-string），
ps1 改了措辞这里跟着变；提取失败就报错退出，而不是打出一个内容不一致的包。

产物与 ps1 完全同名同结构：
    dist/release/codefree2api_<ver>_windows_<arch>_desktop.zip   （6 个条目）
    dist/release/codefree2api_<ver>_windows_<arch>_desktop.zip.sha256

用法：
    python3 scripts/build/package-windows.py --version dev
    python3 scripts/build/package-windows.py --version 1.34.0 --arch arm64
    python3 scripts/build/package-windows.py --version dev --arch all --skip-build

在 Windows 上请仍用 `make win-package`（pwsh）——它多一层 Inno 安装包所需的产物约定。
"""
import argparse
import hashlib
import os
import pathlib
import re
import shutil
import struct
import subprocess
import time
import subprocess
import sys
import zipfile

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout  # noqa: E402

ROOT = pathlib.Path(layout.ROOT)
PS1 = ROOT / "packaging/windows/package.ps1"
EXE_NAME = layout.server_name("windows")
REQUIRED = [EXE_NAME, "VERSION.txt", "快速开始.txt", "使用说明.txt", "更新说明.txt", "config.yaml.example"]
PACKAGE_DOCS = ["使用说明.txt", "更新说明.txt"]
# 固定时间戳：同一份源码打两次必须得到同一个 sha256，否则 checksums.txt 失去意义
FIXED_TIME = (2000, 1, 1, 0, 0, 0)


def die(msg):
    print(f"错误：{msg}", file=sys.stderr)
    sys.exit(1)


def extract_here_string(text, var):
    """从 ps1 里取 `$var = @" ... "@` 的内容。

    依赖 ps1 的书写形式；取不到就直接失败——静默打出一个模板不对的包比报错糟得多。
    """
    m = re.search(r"\$" + var + r"\s*=\s*@\"\r?\n(.*?)\r?\n\"@", text, re.S)
    if not m:
        die(f"无法从 {PS1} 提取 ${var} 的 here-string；ps1 结构变了，请同步本脚本")
    return m.group(1)


def pe_facts(exe):
    """读 PE 的 Machine / Subsystem / 是否有 .rsrc 节。

    Subsystem=2 是 `-H windowsgui` 生效的硬证据；`.rsrc` 存在说明 .syso 里的图标段进了链接。
    """
    data = exe.read_bytes()
    if data[:2] != b"MZ":
        die(f"{exe.name} 不是 PE（缺 MZ）")
    e_lfanew = struct.unpack_from("<I", data, 0x3C)[0]
    if data[e_lfanew : e_lfanew + 4] != b"PE\0\0":
        die(f"{exe.name} 缺 PE 签名")
    machine = struct.unpack_from("<H", data, e_lfanew + 4)[0]
    n_sections = struct.unpack_from("<H", data, e_lfanew + 6)[0]
    opt_size = struct.unpack_from("<H", data, e_lfanew + 20)[0]
    opt = e_lfanew + 24
    subsystem = struct.unpack_from("<H", data, opt + 68)[0]
    sec = opt + opt_size
    names = []
    for i in range(n_sections):
        off = sec + i * 40
        names.append(data[off : off + 8].rstrip(b"\0").decode("ascii", "replace"))
    return machine, subsystem, names


def build(arch, version, go):
    stage = pathlib.Path(layout.STAGE) / f"win-package-{arch}"
    if stage.exists():
        shutil.rmtree(stage)
    stage.mkdir(parents=True, exist_ok=True)
    exe = stage / EXE_NAME
    env = {**os.environ, "CGO_ENABLED": "0", "GOOS": "windows", "GOARCH": arch}
    build_time = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    cmd = [
        go, "build", "-tags", "desktop", "-trimpath",
        "-ldflags", f"-s -w -X main.version={version} -X main.buildTime={build_time} -H windowsgui",
        "-o", str(exe), "./cmd/server",
    ]
    print("构建：" + " ".join(cmd[1:3]) + f" GOARCH={arch}")
    subprocess.run(cmd, cwd=ROOT / "src", env=env, check=True)

    machine, subsystem, sections = pe_facts(exe)
    want = {"amd64": 0x8664, "arm64": 0xAA64}[arch]
    if machine != want:
        die(f"{arch} 的 PE Machine 应为 {hex(want)}，实际 {hex(machine)}")
    if subsystem != 2:
        die(f"PE Subsystem 应为 2（WINDOWS_GUI），实际 {subsystem}；检查 -H windowsgui 是否漏了")
    if ".rsrc" not in sections:
        die(f"PE 缺 .rsrc 节，exe 里没有图标资源；检查 rsrc_windows_{arch}.syso 是否在包内")
    print(f"  PE 断言通过：Machine={hex(machine)} Subsystem=2 节={','.join(sections)}")
    return stage


def assemble(stage, arch, version, ps1_text):
    # 与 ps1 里 $archNote 的两段文案保持一致；只有这两种取值
    arch_note = (
        "注意：本包是 ARM64 架构，只能在 ARM 版 Windows（如骁龙 X 机型）上运行；\n"
        "      在 x64 机器上双击会提示\"不是有效的 Win32 应用程序\"，请改下 amd64 包。\n\n"
        if arch == "arm64"
        else ""
    )
    readme = (
        extract_here_string(ps1_text, "readme")
        .replace("$($archNote)", arch_note)
        .replace("$Version", version)
        .replace("$Arch", arch)
    )
    (stage / "快速开始.txt").write_text(readme, encoding="utf-8", newline="\r\n")

    cfg = ROOT / "deploy/windows/config.yaml.example"
    if not cfg.is_file():
        die(f"缺少配置示例：{cfg}")
    (stage / "config.yaml.example").write_bytes(cfg.read_bytes())

    for name, var in (("install-autostart.cmd", "autostartOn"), ("uninstall-autostart.cmd", "autostartOff")):
        body = extract_here_string(ps1_text, var).replace("\n", "\r\n")
        # ps1 用 ASCII 落盘（中文注释会变成 ?），这里用无 BOM 的 UTF-8：cmd 对 rem 行编码不敏感，
        # 用户拿记事本打开至少能看懂注释。
        (stage / name).write_text(body, encoding="utf-8", newline="")

    (stage / "VERSION.txt").write_text(version + "\n", encoding="ascii")

    docs_dir = ROOT / "packaging/docs"
    for name in PACKAGE_DOCS:
        source = docs_dir / name
        if not source.is_file() or not source.read_text(encoding="utf-8").strip():
            die(f"缺少随包文档：{source}（先运行 make sync-docs）")
        shutil.copyfile(source, stage / name)


def pack(stage, arch, version, out_dir):
    out = pathlib.Path(out_dir)
    out.mkdir(parents=True, exist_ok=True)
    name = f"{layout.artifact_prefix()}_{version}_windows_{arch}_desktop"
    zp = out / f"{name}.zip"
    if zp.exists():
        zp.unlink()
    with zipfile.ZipFile(zp, "w", zipfile.ZIP_DEFLATED) as z:
        for f in sorted(stage.iterdir(), key=lambda p: p.name):
            zi = zipfile.ZipInfo(f.name, date_time=FIXED_TIME)
            zi.compress_type = zipfile.ZIP_DEFLATED
            zi.external_attr = 0o644 << 16
            z.writestr(zi, f.read_bytes())
    # 回读：条目数、必备项、exe 大小非零（"打出来是空的"是这类脚本最常见的错）
    with zipfile.ZipFile(zp) as z:
        infos = z.infolist()
    names = [i.filename for i in infos]
    missing = [n for n in REQUIRED if n not in names]
    if missing:
        die(f"zip 缺条目：{missing}；实际：{names}")
    exe_info = next(i for i in infos if i.filename == EXE_NAME)
    if exe_info.file_size < 4 * 1024 * 1024:
        die(f"zip 里的 {EXE_NAME} 只有 {exe_info.file_size} B，疑似空壳")
    sha = hashlib.sha256(zp.read_bytes()).hexdigest()
    (out / f"{name}.zip.sha256").write_text(f"{sha}  {name}.zip\n", encoding="ascii")
    print(f"✓ {name}.zip  {zp.stat().st_size} B  {len(names)} 项  sha256={sha}")


def main():
    ap = argparse.ArgumentParser(description="Windows 桌面包（zip），本机无 PowerShell 时的等价实现")
    ap.add_argument("--version", default=layout.default_version())
    ap.add_argument("--arch", default="amd64", choices=["amd64", "arm64", "all"])
    ap.add_argument("--out", default=layout.OUT, help="输出目录（默认 dist/release）")
    ap.add_argument("--go", default="go", help="go 可执行文件（默认取 PATH）")
    ap.add_argument("--skip-build", action="store_true", help="复用 dist/staging 里已有的 exe")
    args = ap.parse_args()

    if not PS1.is_file():
        die(f"找不到权威实现 {PS1}")
    ps1_text = PS1.read_text(encoding="utf-8-sig")
    arches = ["amd64", "arm64"] if args.arch == "all" else [args.arch]
    for arch in arches:
        stage = pathlib.Path(layout.STAGE) / f"win-package-{arch}"
        if args.skip_build:
            if not (stage / EXE_NAME).is_file():
                die(f"--skip-build 但 {stage / EXE_NAME} 不存在")
        else:
            stage = build(arch, args.version, args.go)
        assemble(stage, arch, args.version, ps1_text)
        pack(stage, arch, args.version, args.out)


if __name__ == "__main__":
    main()
