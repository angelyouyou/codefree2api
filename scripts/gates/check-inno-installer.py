#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""校验 Windows 安装包（Inno Setup 7.1）：静态断言脚本语义，Windows 上再真装真卸一遍。

为什么不能只看"ISCC 编译成功"：编译通过只证明语法对，证明不了"装完在设置里能找到、
卸载能删干净、数据不被误删"。所以分两层：

  * **静态（任意平台）**：把 `installer.iss` 与 `build-installer.ps1` 里那些"一改就变味"
    的语义钉住——按用户装（不要管理员）、沿用旧安装的同一目录（升级/迁移不搬家）、卸载前关自启、
    自启默认不勾、版本/源目录由参数传入、编译期断言编译器 7.1+。`--self-test` 用四类坏样本
    证明这些断言真的会报错。
  * **端到端（仅 Windows）**：把 setup.exe 静默装到临时目录，逐项查文件/开始菜单/卸载项，
    再静默卸载并确认目录、快捷方式、注册表键都不在了，而 `%APPDATA%\\codefree2api`
    没被动过（卸载默认不删数据）。

用法：
    python scripts/gates/check-inno-installer.py --script      # 静态断言（任意平台）
    python scripts/gates/check-inno-installer.py               # Windows：装/卸 dist/release 里最新的 setup.exe
    python scripts/gates/check-inno-installer.py --exe dist/release/...-setup.exe --version 1.9.0

退出码：0 通过；1 有失败；3 当前平台无法执行（非 Windows，或还没编译出 setup.exe）。
"""
import argparse
import json
import os
import shutil
import struct
import subprocess
import sys
import tempfile


def _use_utf8_stdio():
    """Windows 控制台默认 cp1252，打印中文/箭头会 UnicodeEncodeError（CI 上真踩过）。"""
    for stream in (sys.stdout, sys.stderr):
        if hasattr(stream, "reconfigure"):
            stream.reconfigure(encoding="utf-8", errors="replace")


_use_utf8_stdio()

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
ISS = os.path.join(ROOT, "packaging", "windows", "installer.iss")
BUILD_PS1 = os.path.join(ROOT, "packaging", "windows", "build-installer.ps1")
OUT_DIR = layout.OUT
PRODUCT = layout.product_meta()
DISPLAY_NAME = PRODUCT["display_name"]
BINARY_NAME = layout.server_name("windows")
DATA_DIR_NAME = PRODUCT["data_dir_name"]
ARTIFACT_PREFIX = PRODUCT["artifact_prefix"]
PS = shutil.which("powershell") or shutil.which("pwsh")

# 静态断言：坏样本自检时把这些替换掉，必须每条都能被报出来。
SCRIPT_RULES = [
    ("INNO-01", "AppId 固定（升级识别键）", "AppId={{", "AppId 里没有固定的 GUID"),
    ("INNO-02", "按当前用户安装（不要管理员）", "PrivilegesRequired=lowest", "PrivilegesRequired 不是 lowest"),
    ("INNO-03", "安装目录沿用旧安装（升级不搬家）", "DefaultDirName={localappdata}\\Programs\\{#InstallDirName}", "安装目录没有使用 product.iss 的 InstallDirName"),
    ("INNO-04", "带桌面版 exe", "{#SourceDir}\\{#BinaryName}.exe", "[Files] 里没有 {#BinaryName}.exe"),
    ("INNO-05", "带快速开始", "{#SourceDir}\\快速开始.txt", "[Files] 里没有 快速开始.txt"),
    ("INNO-06", "带配置示例", "{#SourceDir}\\config.yaml.example", "[Files] 里没有 config.yaml.example"),
    ("INNO-07", "带版本文件", "{#SourceDir}\\VERSION.txt", "[Files] 里没有 VERSION.txt"),
    ("INNO-25", "带离线使用说明", "{#SourceDir}\\使用说明.txt", "[Files] 里没有 使用说明.txt"),
    ("INNO-26", "带离线更新说明", "{#SourceDir}\\更新说明.txt", "[Files] 里没有 更新说明.txt"),
    ("INNO-08", "开始菜单快捷方式", '{autoprograms}\\{#StartMenuName}', "[Icons] 里没有开始菜单快捷方式"),
    ("INNO-09", "卸载前关自启", 'Parameters: "-apply-autostart off"', "[UninstallRun] 没有 -apply-autostart off"),
    ("INNO-10", "安装器不提供开机自启选项", 'Name: "autostart"', "[Tasks] 里不应该再有开机自启选项"),
    ("INNO-11", "制品名可识别", "OutputBaseFilename={#ArtifactPrefix}_{#AppVersion}_windows_{#Arch}_desktop_setup", "OutputBaseFilename 没有使用 ArtifactPrefix"),
    ("INNO-12", "卸载项图标", "UninstallDisplayIcon={app}\\{#BinaryName}.exe", "UninstallDisplayIcon 没指向 exe"),
    ("INNO-20", "编译器版本守卫（7.1+）", "#if Ver < EncodeVer(7, 1, 0)", "installer.iss 没有 7.1+ 的编译期版本守卫"),
    ("INNO-21", "卸载前关闭运行中的实例", "taskkill /IM {#BinaryName}.exe", "installer.iss 卸载前没有先关闭运行中的实例（exe 被占用会留残目录）"),
]

PS1_RULES = [
    ("INNO-21", "版本由参数传入", "/DAppVersion=$Version", "没有把版本传给 ISCC"),
    ("INNO-22", "源目录由参数传入", "/DSourceDir=$SourceDir", "没有把源目录传给 ISCC"),
    ("INNO-23", "回读制品 PE 头", "0x4D", "没有回读 setup.exe 的 MZ 头"),
    ("INNO-24", "产品名比较前去掉尾部空格", '"$($info.ProductName)".Trim()', "没有对 setup.exe 的 ProductName 去空格"),
]


def read(path):
    with open(path, encoding="utf-8") as handle:
        return handle.read()


def check_script(iss_text, ps1_text):
    """返回失败列表；空列表 = 静态语义齐全。"""
    fails = []
    for rule_id, desc, needle, message in SCRIPT_RULES:
        if rule_id == "INNO-10":
            if needle in iss_text or "-apply-autostart on" in iss_text:
                fails.append((rule_id, desc, message))
            continue
        if needle not in iss_text:
            fails.append((rule_id, desc, message))
    for rule_id, desc, needle, message in PS1_RULES:
        if needle not in ps1_text:
            fails.append((rule_id, desc, message))
    # 不检查 WizardStyle：7 仍支持该指令（7.0 还新增了 stellar 风格），钉具体风格只会随
    # 版本变化；installer.iss 不写它，用默认 modern。
    return fails


def self_test(iss_text, ps1_text):
    """负向对照：三类坏样本必须被报出来，否则断言是摆设。"""
    cases = [
        ("把管理员要求打开", iss_text.replace("PrivilegesRequired=lowest", "PrivilegesRequired=admin"), ps1_text, "INNO-02"),
        ("卸载前不关自启", iss_text.replace('Parameters: "-apply-autostart off"', 'Parameters: "-apply-autostart on"'), ps1_text, "INNO-09"),
        ("安装器带回开机自启选项", iss_text + '\nName: "autostart"', ps1_text, "INNO-10"),
        ("编译器版本不钉", iss_text.replace("#if Ver < EncodeVer(7, 1, 0)", "#if Ver < EncodeVer(6, 3, 0)"), ps1_text, "INNO-20"),
    ]
    bad = []
    for name, bad_iss, bad_ps1, want_id in cases:
        hits = {rule_id for rule_id, _, _ in check_script(bad_iss, bad_ps1)}
        if want_id not in hits:
            bad.append((name, want_id, sorted(hits)))
    if bad:
        print("✗ 负向对照失败（坏样本没被报出来）：")
        for name, want, got in bad:
            print("  %s：期望报 %s，实际 %s" % (name, want, got or "一条都没报"))
        return 1
    print("✓ 静态断言通过（%d 条规则），负向对照 4/4 被报出来" % (len(SCRIPT_RULES) + len(PS1_RULES)))
    return 0


def ps(command, timeout=300):
    """跑 PowerShell 并返回 (退出码, stdout, stderr)，统一按 UTF-8 解码。

    走"带 BOM 的临时 .ps1 + -File"而不是 -Command：CI 上真踩过 `CreateShortcut` 读中文
    快捷方式返回空 TargetPath，换成脚本文件（并且 Windows PowerShell 5.1 加 -Sta）后稳定。
    """
    prefix = "[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; $OutputEncoding=[System.Text.Encoding]::UTF8; "
    fd, script = tempfile.mkstemp(suffix=".ps1")
    try:
        with os.fdopen(fd, "w", encoding="utf-8-sig", newline="\r\n") as handle:
            handle.write(prefix + "\r\n" + command + "\r\n")
        argv = [PS, "-NoProfile", "-ExecutionPolicy", "Bypass"]
        if os.path.basename(PS).lower().startswith("powershell"):
            argv.insert(1, "-Sta")
        proc = subprocess.run(
            argv + ["-File", script],
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=timeout,
        )
        return proc.returncode, proc.stdout, proc.stderr
    finally:
        try:
            os.unlink(script)
        except OSError:
            pass


def find_setup(exe):
    if exe:
        return exe if os.path.isfile(exe) else None
    if not os.path.isdir(OUT_DIR):
        return None
    candidates = [os.path.join(OUT_DIR, n) for n in os.listdir(OUT_DIR) if n.endswith("_desktop_setup.exe")]
    if not candidates:
        return None
    return max(candidates, key=os.path.getmtime)


def uninstall_entries(name):
    """读 HKCU 卸载项，返回 DisplayName 匹配的条目（不依赖 Inno 的键名拼接规则）。"""
    script = (
        "$items = @(); "
        "Get-ChildItem 'HKCU:\\Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall' -ErrorAction SilentlyContinue | "
        "ForEach-Object { $p = $_.PSPath; "
        "$n = (Get-ItemProperty -Path $p -ErrorAction SilentlyContinue).DisplayName; "
        "if ($n -eq '%s') { $items += [pscustomobject]@{ Key = $_.PSChildName; "
        "DisplayName = $n; DisplayVersion = (Get-ItemProperty -Path $p).DisplayVersion; "
        "InstallLocation = (Get-ItemProperty -Path $p).InstallLocation; "
        "UninstallString = (Get-ItemProperty -Path $p).UninstallString } } }; "
        "$items | ConvertTo-Json -Compress" % name
    )
    code, out, err = ps(script)
    if code != 0:
        raise RuntimeError("读卸载项失败：%s" % (err or out))
    raw = (out or "").strip()
    if not raw:
        return []
    data = json.loads(raw)
    return data if isinstance(data, list) else [data]


def run_installer(setup, target, log_path):
    argv = [
        setup,
        "/VERYSILENT",
        "/SUPPRESSMSGBOXES",
        "/NORESTART",
        "/SP-",
        "/DIR=%s" % target,
        "/LOG=%s" % log_path,
    ]
    proc = subprocess.run(argv, capture_output=True, text=True, encoding="utf-8", errors="replace", timeout=600)
    return proc.returncode, (proc.stdout or "") + (proc.stderr or "")


def wait_for(predicate, timeout=30.0):
    import time

    deadline = time.time() + timeout
    while time.time() < deadline:
        if predicate():
            return True
        time.sleep(0.2)
    return predicate()


def link_points_to(lnk, exe, install_dir):
    """判断开始菜单快捷方式是否指向本次安装出来的 exe。

    先让 PowerShell 读 TargetPath（Windows PowerShell 5.1 在 -Sta 下可靠）；读不到时
    退化为扫 .lnk 二进制——LinkInfo/StringData 的目标路径以 UTF-16LE 存着，足以证明
    它指向本次安装目录里的 codefree2api-server.exe，短名（RUNNER~1）与长名的差异也不影响。
    """
    script = (
        "$ws = New-Object -ComObject WScript.Shell; "
        "$s = $ws.CreateShortcut('%s'); Write-Output $s.TargetPath" % lnk.replace("'", "''")
    )
    code, out, _ = ps(script)
    got = (out or "").strip().strip('"')
    if code == 0 and got:
        if os.path.normcase(got) == os.path.normcase(exe):
            return True
        if os.path.normcase(os.path.basename(got)) == os.path.normcase(os.path.basename(exe)) and os.path.isdir(os.path.dirname(got)):
            return True
    try:
        with open(lnk, "rb") as handle:
            raw = handle.read().lower()
    except OSError:
        return False

    def has(text):
        return text.encode("utf-16-le").lower() in raw

    return has(os.path.basename(exe)) and has(os.path.basename(install_dir.rstrip("\\/")))


def check_e2e(setup, version):
    """静默装到临时目录，逐项断言，再静默卸载。返回失败列表。"""
    fails = []
    target = tempfile.mkdtemp(prefix="inno-install-")
    # 先把 mkdtemp 建的空目录删掉，让 Inno 自己创建：卸载只删"安装时自己建的目录"，
    # 预先存在的空目录会留下来（CI 上真踩过 INNO-E13 假红）。
    os.rmdir(target)
    # 日志必须放在安装目录之外：Inno 卸载只删"自己装的文件"，目录里多一个 install.log
    # 就会留下空壳目录（CI 上真踩过 INNO-E13 假红）。
    log_dir = tempfile.mkdtemp(prefix="inno-log-")
    log_path = os.path.join(log_dir, "install.log")
    data_dir = os.path.join(os.environ.get("APPDATA", ""), DATA_DIR_NAME)
    created_marker = False
    if not os.path.isdir(data_dir):
        os.makedirs(data_dir, exist_ok=True)
        with open(os.path.join(data_dir, ".inno-check-marker"), "w", encoding="utf-8") as handle:
            handle.write("keep me")
        created_marker = True

    try:
        code, output = run_installer(setup, target, log_path)
        if code != 0:
            fails.append(("INNO-E01", "静默安装退出码 0（实际 %d）" % code, output[-800:]))
            return fails

        exe = os.path.join(target, BINARY_NAME)
        for name in (BINARY_NAME, "快速开始.txt", "使用说明.txt", "更新说明.txt", "config.yaml.example", "VERSION.txt"):
            if not os.path.isfile(os.path.join(target, name)):
                fails.append(("INNO-E02", "安装目录缺少 %s" % name, target))
        if os.path.isfile(exe):
            with open(exe, "rb") as handle:
                head = handle.read(0x100)
            if len(head) < 0x40 or head[0:2] != b"MZ":
                fails.append(("INNO-E03", "安装出来的 exe 不是 PE", exe))
        if os.path.isfile(exe):
            try:
                with open(exe, "rb") as handle:
                    pe_raw = handle.read()
                pe_off = struct.unpack_from("<I", pe_raw, 0x3C)[0]
                sections = struct.unpack_from("<H", pe_raw, pe_off + 6)[0]
                section_base = pe_off + 24 + struct.unpack_from("<H", pe_raw, pe_off + 20)[0]
                names = [pe_raw[section_base + i * 40: section_base + i * 40 + 8].rstrip(b"\0").decode("latin1") for i in range(sections)]
            except (struct.error, IndexError, ValueError):
                names = []
            if ".rsrc" not in names:
                fails.append(("INNO-E17", "装出来的 exe 没有 .rsrc 节（图标没嵌进去）", ",".join(names) or "解析失败"))

        version_file = os.path.join(target, "VERSION.txt")
        if os.path.isfile(version_file) and version:
            content = read(version_file).strip()
            if content != version:
                fails.append(("INNO-E04", "VERSION.txt 是 %r，期望 %r" % (content, version), version_file))

        lnk = os.path.join(
            os.environ.get("APPDATA", ""),
            "Microsoft", "Windows", "Start Menu", "Programs", "%s.lnk" % DISPLAY_NAME,
        )
        if not os.path.isfile(lnk):
            fails.append(("INNO-E05", "开始菜单快捷方式不存在", lnk))
        else:
            if not link_points_to(lnk, exe, target):
                fails.append(("INNO-E06", "快捷方式没指向 %r" % exe, lnk))

        entries = uninstall_entries(DISPLAY_NAME)
        if not entries:
            fails.append(("INNO-E07", "HKCU 里没有「%s」卸载项" % DISPLAY_NAME, ""))
        else:
            entry = entries[0]
            location = (entry.get("InstallLocation") or "").rstrip("\\/")
            if location and os.path.normcase(location) != os.path.normcase(target.rstrip("\\/")):
                fails.append(("INNO-E08", "卸载项 InstallLocation=%r，期望 %r" % (entry["InstallLocation"], target), entry.get("Key")))
            if version and entry.get("DisplayVersion") and entry["DisplayVersion"] != version:
                fails.append(("INNO-E09", "卸载项 DisplayVersion=%r，期望 %r" % (entry["DisplayVersion"], version), entry.get("Key")))

        if os.path.isfile(log_path):
            # Inno 日志只在真失败时写 "Fatal"；不匹配中文统计行，避免误报。
            if "Fatal" in read(log_path):
                fails.append(("INNO-E10", "安装日志里有 Fatal", log_path))

        uninstaller = os.path.join(target, "unins000.exe")
        if not os.path.isfile(uninstaller):
            fails.append(("INNO-E11", "安装目录里没有 unins000.exe", target))
        else:
            proc = subprocess.run(
                [uninstaller, "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART"],
                capture_output=True, text=True, encoding="utf-8", errors="replace", timeout=600,
            )
            if proc.returncode != 0:
                fails.append(("INNO-E12", "静默卸载退出码 %d" % proc.returncode, (proc.stderr or "")[-400:]))
            if not wait_for(lambda: not os.path.isdir(target), 30):
                leftover = []
                for root, _, names in os.walk(target):
                    for name in names:
                        leftover.append(os.path.relpath(os.path.join(root, name), target))
                fails.append(("INNO-E13", "卸载后安装目录还在", "%s 残留 %r" % (target, leftover[:20])))
            if not wait_for(lambda: not os.path.isfile(lnk), 30):
                fails.append(("INNO-E14", "卸载后开始菜单快捷方式还在", lnk))
            if not wait_for(lambda: not uninstall_entries(DISPLAY_NAME), 30):
                fails.append(("INNO-E15", "卸载后 HKCU 卸载项还在", DISPLAY_NAME))

        if created_marker:
            marker = os.path.join(data_dir, ".inno-check-marker")
            if not os.path.isfile(marker):
                fails.append(("INNO-E16", "卸载把数据目录删了（默认应保留）", data_dir))
    finally:
        if created_marker:
            shutil.rmtree(data_dir, ignore_errors=True)
        shutil.rmtree(target, ignore_errors=True)
        shutil.rmtree(log_dir, ignore_errors=True)
    return fails


def main():
    parser = argparse.ArgumentParser(description="校验 Inno Setup 7.1 安装包")
    parser.add_argument("--script", action="store_true", help="只做静态断言（任意平台）")
    parser.add_argument("--self-test", action="store_true", help="静态断言的负向对照")
    parser.add_argument("--exe", default="", help="setup.exe 路径（默认取 dist/release 里最新的）")
    parser.add_argument("--version", default="", help="期望版本（校验 VERSION.txt 与卸载项）")
    args = parser.parse_args()

    iss_text, ps1_text = read(ISS), read(BUILD_PS1)
    if args.self_test:
        return self_test(iss_text, ps1_text)
    if args.script:
        fails = check_script(iss_text, ps1_text)
        if fails:
            print("✗ 安装包脚本语义不完整：")
            for rule_id, desc, message in fails:
                print("  [%s] %s：%s" % (rule_id, desc, message))
            return 1
        print("✓ 安装包脚本语义通过（%d 条规则：按用户装、目录一致、卸载关自启、自启默认不勾、版本/路径参数化、7.1+ 编译期断言）"
              % (len(SCRIPT_RULES) + len(PS1_RULES)))
        return 0

    if os.name != "nt":
        print("跳过：端到端安装/卸载只能在 Windows 上跑（静态断言用 --script）", file=sys.stderr)
        return 3
    setup = find_setup(args.exe)
    if not setup:
        print("跳过：dist/release 里没有 *_desktop_setup.exe（先跑 packaging/windows/build-installer.ps1）", file=sys.stderr)
        return 3

    print("→ 安装包：%s" % setup)
    fails = check_e2e(setup, args.version)
    if fails:
        print("✗ 安装包端到端校验失败 %d 项：" % len(fails))
        for rule_id, message, detail in fails:
            print("  [%s] %s" % (rule_id, message))
            if detail:
                print("        %s" % detail)
        return 1
    print("✓ 安装包端到端通过：静默装/卸、文件、开始菜单、卸载项、数据保留")
    return 0


if __name__ == "__main__":
    sys.exit(main())
