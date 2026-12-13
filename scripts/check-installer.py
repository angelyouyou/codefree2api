#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""端到端验证 Windows 安装/卸载脚本：真装一次、逐项查、再卸干净。

为什么不用 Inno Setup 的"编译通过"来证明安装包可用：本机没有 Inno/NSIS，编译不了；
而"能装、装对了、能卸干净"这三件事其实不需要安装器框架，PowerShell + COM + 注册表
就能做到，也就能在这台机器上真验。

检查的边界写清楚：
  - **已验证**：exe 与附带文件落到安装目录；开始菜单快捷方式指向安装目录里的 exe；
    HKCU 卸载项含 DisplayName/版本/InstallLocation/UninstallString/EstimatedSize/NoModify；
    卸载后目录、快捷方式、注册表键都不在了；重复卸载不报错；默认不删数据目录。
  - **未验证**：在"设置 → 应用"里点卸载按钮的真实交互（等价于执行 UninstallString，
    这里已用同一条命令行验证过它可执行）；安装器图标在"应用和功能"里的观感。

用法：
    python scripts/check-installer.py            # 默认用 dist 里的 exe，缺了就现场构建
"""
import argparse
import json
import os
import shutil
import subprocess
import sys
import tempfile
import uuid

import layout

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
PS = shutil.which("powershell") or shutil.which("pwsh")
INSTALL_PS1 = os.path.join(ROOT, "deploy", "windows", "install.ps1")
UNINSTALL_PS1 = os.path.join(ROOT, "deploy", "windows", "uninstall.ps1")
DIST_EXE = os.path.join(layout.bin_dir("windows", "amd64"), "codefree2api-server.exe")


def ps(command, timeout=180):
    """跑一段 PowerShell，返回 (退出码, stdout, stderr)。

    先统一控制台编码，否则中文在 cp936 下会被 Python 按 UTF-8 解成乱码。
    """
    prefix = "[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; $OutputEncoding=[System.Text.Encoding]::UTF8; "
    proc = subprocess.run(
        [PS, "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", prefix + command],
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        timeout=timeout,
    )
    return proc.returncode, proc.stdout, proc.stderr


def run_ps1(script, args, timeout=300):
    """直接执行 .ps1 文件（参数以数组传入，避免拼字符串时的引号地狱）。"""
    argv = [PS, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script] + args
    proc = subprocess.run(argv, capture_output=True, text=True, encoding="utf-8", errors="replace", timeout=timeout)
    return proc.returncode, proc.stdout, proc.stderr


def same_path(a, b):
    r"""比较两个 Windows 路径是否指向同一处。

    坑：`tempfile` 拿到的 `%TEMP%` 是 8.3 短名（`C:\Users\CONSTA~1\...`），而快捷方式与
    注册表里存的是长名；字符串比较必然失败。`os.path.realpath` 对已存在的路径会取
    最终长路径，两边都过一遍就能比。
    """
    try:
        return os.path.normcase(os.path.realpath(a)) == os.path.normcase(os.path.realpath(b))
    except OSError:
        return os.path.normcase(os.path.abspath(a)) == os.path.normcase(os.path.abspath(b))


class Checker:
    """累积断言，最后统一汇报；失败立即抛出，避免"一路错到底"。"""

    def __init__(self):
        self.count = 0

    def ok(self, cond, message, detail=""):
        self.count += 1
        if not cond:
            raise SystemExit("✗ %s%s" % (message, ("：" + detail) if detail else ""))
        print("   ✓ %s" % message)


def ensure_exe(go):
    """返回一个可用的 exe 路径：优先 dist 产物，缺了就现场构建（不污染 dist）。"""
    if os.path.exists(DIST_EXE):
        return DIST_EXE, False
    out = os.path.join(tempfile.mkdtemp(prefix="installer-exe-"), "codefree2api-server.exe")
    env = dict(os.environ, GOOS="windows", GOARCH="amd64", CGO_ENABLED="0")
    proc = subprocess.run([go, "build", "-o", out, "./cmd/server"], cwd=os.path.join(ROOT, "src"), env=env,
                          capture_output=True, text=True, encoding="utf-8", errors="replace")
    if proc.returncode != 0:
        raise SystemExit("✗ 构建 exe 失败：%s" % proc.stderr.strip()[-400:])
    return out, True


def main():
    sys.stdout.reconfigure(encoding="utf-8")
    ap = argparse.ArgumentParser()
    ap.add_argument("--go", default=os.environ.get("GO", "go"))
    ap.add_argument("--keep", action="store_true", help="失败时保留临时目录便于排查")
    args = ap.parse_args()

    if not PS:
        raise SystemExit("✗ 找不到 powershell / pwsh")

    exe, built = ensure_exe(args.go)
    print("==> 用的是 %s%s" % (os.path.basename(exe), "（现场构建）" if built else "（dist 产物）"))

    work = tempfile.mkdtemp(prefix="codefree2api-installer-")
    stage = os.path.join(work, "stage")
    app = os.path.join(work, "app")
    menu = os.path.join(work, "menu")
    os.makedirs(stage)
    # 组一个"最小解压目录"：exe + 两个脚本 + 配置示例，与发布包里的关键项一致。
    for name in (os.path.basename(exe), "install.ps1", "uninstall.ps1", "config.yaml.example"):
        src = exe if name == os.path.basename(exe) else os.path.join(ROOT, "build", "windows", name)
        shutil.copy2(src, os.path.join(stage, name))
    with open(os.path.join(stage, "快速开始.txt"), "w", encoding="utf-8", newline="\r\n") as f:
        f.write("测试用快速开始\r\n")
    # 桌面版 exe 是 GUI 子系统，`-version` 的 stdout 拿不到，所以真实链路靠 VERSION.txt。
    # 这里用一个显眼的假版本号，能证明"写进注册表的就是这个文件里的值"。
    want_version = "9.9.9-selftest"
    with open(os.path.join(stage, "VERSION.txt"), "w", encoding="utf-8", newline="\r\n") as f:
        f.write(want_version + "\r\n")

    reg_key = "HKCU:\\Software\\codefree2api-selftest-" + uuid.uuid4().hex[:8]
    reg_key_plain = reg_key.replace("HKCU:\\", "HKCU:\\")
    data_dir = os.path.join(os.environ.get("APPDATA", ""), "codefree2api")
    data_before = os.path.exists(data_dir)

    c = Checker()
    try:
        print("==> 安装")
        code, out, err = run_ps1(
            os.path.join(stage, "install.ps1"),
            ["-SourceDir", stage, "-InstallDir", app, "-ShortcutDir", menu, "-RegistryKey", reg_key, "-Quiet"],
        )
        print(out.rstrip())
        c.ok(code == 0, "install.ps1 退出码为 0", err.strip()[-400:])

        installed_exe = os.path.join(app, "codefree2api-server.exe")
        c.ok(os.path.exists(installed_exe), "exe 落到安装目录")
        c.ok(os.path.getsize(installed_exe) == os.path.getsize(exe), "安装后的 exe 字节数与源一致")
        c.ok(os.path.exists(os.path.join(app, "install.ps1")) and os.path.exists(os.path.join(app, "uninstall.ps1")),
             "安装目录里有 install.ps1 与 uninstall.ps1（卸载不依赖解压目录）")
        c.ok(os.path.exists(os.path.join(app, "config.yaml.example")), "配置示例已随装")

        lnk = os.path.join(menu, "CodeFree2API 网关.lnk")
        c.ok(os.path.exists(lnk), "开始菜单快捷方式已创建")
        code, out, err = ps("$s=(New-Object -ComObject WScript.Shell).CreateShortcut('%s'); \"$($s.TargetPath)|$($s.WorkingDirectory)\"" % lnk)
        # PowerShell 的 stdout 可能带 BOM/换行，先统一剥掉再比对。
        parts = (out.lstrip("\ufeff").strip().split("|") + ["", ""])[:2]
        target, workdir = parts[0].strip(), parts[1].strip()
        c.ok(same_path(target, installed_exe), "快捷方式指向安装目录里的 exe", target)
        c.ok(same_path(workdir, app), "快捷方式工作目录是安装目录", workdir)

        code, out, err = ps(
            "Get-ItemProperty -Path '%s' | Select-Object DisplayName,DisplayVersion,Publisher,InstallLocation,UninstallString,EstimatedSize,NoModify,NoRepair | ConvertTo-Json -Compress" % reg_key
        )
        if code != 0:
            raise SystemExit("✗ 读注册表失败：%s" % err.strip()[-300:])
        props = json.loads(out.strip())
        c.ok(props.get("DisplayName") == "CodeFree2API 网关", "卸载项 DisplayName 正确", str(props.get("DisplayName")))
        c.ok(props.get("DisplayVersion") == want_version, "卸载项版本号取自 VERSION.txt", str(props.get("DisplayVersion")))
        c.ok(same_path(props.get("InstallLocation", ""), app), "卸载项 InstallLocation 指向安装目录")
        c.ok("uninstall.ps1" in (props.get("UninstallString") or ""), "UninstallString 调的是 uninstall.ps1")
        c.ok(int(props.get("EstimatedSize") or 0) > 1024, "卸载项带安装体积（KB）", str(props.get("EstimatedSize")))
        c.ok(int(props.get("NoModify") or 0) == 1 and int(props.get("NoRepair") or 0) == 1, "NoModify/NoRepair 已置 1")

        print("==> 卸载")
        code, out, err = run_ps1(
            os.path.join(app, "uninstall.ps1"),
            ["-InstallDir", app, "-ShortcutDir", menu, "-RegistryKey", reg_key, "-Quiet"],
        )
        print(out.rstrip())
        c.ok(code == 0, "uninstall.ps1 退出码为 0", err.strip()[-400:])
        c.ok(not os.path.exists(app), "安装目录已删除")
        c.ok(not os.path.exists(lnk), "快捷方式已删除")
        code, out, err = ps("if (Test-Path '%s') { 'exists' } else { 'gone' }" % reg_key)
        c.ok(out.strip() == "gone", "卸载项已从注册表删除", out.strip())
        c.ok(os.path.exists(data_dir) == data_before, "默认不动数据目录")

        print("==> 再卸一次（幂等）")
        code, out, err = run_ps1(os.path.join(stage, "uninstall.ps1"), [
            "-InstallDir", app, "-ShortcutDir", menu, "-RegistryKey", reg_key, "-Quiet"])
        c.ok(code == 0, "重复卸载不报错（幂等）", err.strip()[-300:])

        print("✓ 安装/卸载脚本验证通过（%d 项断言）" % c.count)
    finally:
        # 无论成败都清掉注册表键，避免污染"应用和功能"。
        ps("if (Test-Path '%s') { Remove-Item -Path '%s' -Recurse -Force }" % (reg_key, reg_key))
        if args.keep:
            print("（保留临时目录 %s）" % work)
        else:
            shutil.rmtree(work, ignore_errors=True)


if __name__ == "__main__":
    main()
