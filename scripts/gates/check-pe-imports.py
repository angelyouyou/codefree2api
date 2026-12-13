#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""PE 导入表检查：证明「解压即用」不依赖 VC 运行库。

为什么值得单独一个脚本：`packaging/windows/package.ps1` 能证明包结构对、`check-exe-icon.py`
能证明图标进去了，但都证明不了「这台干净机器上能不能跑」——Go 静态链接理论上不依赖
MSVC 运行库，可一旦有人加了 cgo、或用 `-linkmode=external` 链接了带 CRT 的库，
制品就会在没装 VC++ Redistributable 的机器上直接报「缺少 VCRUNTIME140.dll」。
那种失败只在**用户机器**上出现，CI 里不会有任何人发现，所以这里按 PE 规范把导入表读出来。

检查规则：
1. 导入表必须能解析（解析不了就是坏 PE，直接失败）；
2. 每个导入 DLL 都要在系统 DLL 白名单里（`kernel32`/`user32`/`advapi32`/`ws2_32`…）；
3. **不得出现** MSVC/UCRT 相关 DLL（`vcruntime*`、`msvcp*`、`ucrtbase`、`api-ms-win-crt-*`）。

用法：
    python scripts/gates/check-pe-imports.py                       # 查 dist/bin/windows-{amd64,arm64}
    python scripts/gates/check-pe-imports.py --exe path/to.exe
    python scripts/gates/check-pe-imports.py --negative-control <某个确实依赖 CRT 的 PE>

退出码：0 全部通过；1 有失败；3 找不到待查文件（记为环境跳过，不算失败）。
"""

import argparse
import os
import struct
import sys

for _stream in (sys.stdout, sys.stderr):
    try:
        _stream.reconfigure(encoding="utf-8", errors="replace")
    except Exception:  # noqa: BLE001
        pass

# 脚本位于 scripts/<子目录>/，公共模块 layout.py 仍在 scripts/：把上一级加入 sys.path。
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
DEFAULT_EXES = [
    os.path.join(layout.bin_dir("windows", "amd64"), "codefree2api-server.exe"),
    os.path.join(layout.bin_dir("windows", "arm64"), "codefree2api-server.exe"),
]

# 系统 DLL 白名单：这些在 Windows 10/11 上一定存在，不需要额外安装任何运行库。
SYSTEM_DLLS = {
    "kernel32.dll",
    "kernelbase.dll",
    "user32.dll",
    "gdi32.dll",
    "advapi32.dll",
    "shell32.dll",
    "shlwapi.dll",
    "ole32.dll",
    "oleaut32.dll",
    "comctl32.dll",
    "comdlg32.dll",
    "ws2_32.dll",
    "iphlpapi.dll",
    "powrprof.dll",
    "bcrypt.dll",
    "crypt32.dll",
    "ntdll.dll",
    "secur32.dll",
    "winmm.dll",
    "version.dll",
    "msvcrt.dll",
}

CRT_PREFIXES = ("vcruntime", "msvcp", "ucrtbase", "api-ms-win-crt", "concrt", "vccorlib")


class PEFormatError(Exception):
    """PE 结构不合法：拿到的不是能解析的 PE 文件。"""


def _u16(data, off):
    return struct.unpack_from("<H", data, off)[0]


def _u32(data, off):
    return struct.unpack_from("<I", data, off)[0]


def read_imports(path):
    """返回 (机器类型, [导入 DLL 名])；结构不合法时抛 PEFormatError。"""
    with open(path, "rb") as handle:
        data = handle.read()
    if len(data) < 0x40 or data[:2] != b"MZ":
        raise PEFormatError("没有 MZ 头")
    pe_off = _u32(data, 0x3C)
    if data[pe_off : pe_off + 4] != b"PE\0\0":
        raise PEFormatError("e_lfanew 指向的不是 PE 签名")
    coff = pe_off + 4
    machine = _u16(data, coff)
    nsec = _u16(data, coff + 2)
    opt_size = _u16(data, coff + 16)
    opt = coff + 20
    magic = _u16(data, opt)
    if magic == 0x20B:  # PE32+
        dd_off = opt + 112
    elif magic == 0x10B:  # PE32
        dd_off = opt + 96
    else:
        raise PEFormatError("未知的可选头 magic：0x%x" % magic)
    import_rva = _u32(data, dd_off + 8)  # 数据目录第 1 项 = 导入表
    import_size = _u32(data, dd_off + 12)
    if import_rva == 0 or import_size == 0:
        return machine, []

    sections = []
    sec_off = opt + opt_size
    for i in range(nsec):
        base = sec_off + i * 40
        vsize = _u32(data, base + 8)
        vaddr = _u32(data, base + 12)
        raw_size = _u32(data, base + 16)
        raw_ptr = _u32(data, base + 20)
        sections.append((vaddr, max(vsize, raw_size), raw_ptr))

    def rva_to_off(rva):
        for vaddr, size, raw_ptr in sections:
            if vaddr <= rva < vaddr + size:
                return raw_ptr + (rva - vaddr)
        raise PEFormatError("RVA 0x%x 不在任何节里" % rva)

    names = []
    desc = rva_to_off(import_rva)
    for _ in range(4096):  # 防御性上限，正常十几项
        if desc + 20 > len(data):
            raise PEFormatError("导入描述符越界")
        name_rva = _u32(data, desc + 12)
        if name_rva == 0:
            break
        off = rva_to_off(name_rva)
        end = data.find(b"\0", off, off + 256)
        if end < 0:
            raise PEFormatError("DLL 名没有终止符")
        names.append(data[off:end].decode("ascii", "replace").lower())
        desc += 20
    return machine, names


def classify(names):
    """把导入名分成 (系统白名单, 未知, CRT 嫌疑)。"""
    system, unknown, crt = [], [], []
    for name in names:
        if name.startswith(CRT_PREFIXES):
            crt.append(name)
        elif name in SYSTEM_DLLS:
            system.append(name)
        else:
            unknown.append(name)
    return system, unknown, crt


def check_one(path, report):
    label = os.path.relpath(path, ROOT) if path.startswith(ROOT) else path
    try:
        machine, names = read_imports(path)
    except (PEFormatError, OSError) as exc:
        report.bad.append(label)
        print("  FAIL %s  解析失败：%s" % (label, exc))
        return False
    arch = {0x8664: "amd64", 0xAA64: "arm64", 0x014C: "386"}.get(machine, "0x%x" % machine)
    print("  %s（%s，导入 %d 个 DLL）" % (label, arch, len(names)))
    for name in names:
        print("        - %s" % name)
    system, unknown, crt = classify(names)
    ok = True
    ok &= report.check("  无 MSVC/UCRT 运行库依赖", not crt, "；".join(crt))
    ok &= report.check(
        "  只导入系统 DLL",
        not unknown,
        "；".join(unknown) if unknown else "全部在系统白名单",
    )
    ok &= report.check("  导入表非空", bool(names), "空导入表说明这不是正常的 Windows 可执行文件")
    return ok


class Report:
    """收集结果，最后统一打印；与其它 check-*.py 保持同样的输出习惯。"""

    def __init__(self):
        self.ok = []
        self.bad = []

    def check(self, name, cond, detail=""):
        (self.ok if cond else self.bad).append(name.strip())
        mark = "OK  " if cond else "FAIL"
        line = "  %s %s" % (mark, name)
        if detail:
            line += "  [%s]" % detail
        print(line)
        return bool(cond)

    def finish(self):
        print()
        print("通过 %d，失败 %d" % (len(self.ok), len(self.bad)))
        if self.bad:
            print("失败项：" + "；".join(self.bad))
            return 1
        return 0


def main(argv=None):
    ap = argparse.ArgumentParser(description="检查 Windows 制品的 PE 导入表")
    ap.add_argument("--exe", action="append", default=[], help="要检查的 PE（可重复）")
    ap.add_argument(
        "--negative-control",
        default=None,
        help="负向对照：给一个确实依赖 CRT 的 PE，本脚本必须判它失败",
    )
    args = ap.parse_args(argv)

    report = Report()
    if args.negative_control:
        path = args.negative_control
        if not os.path.exists(path):
            print("负向对照文件不存在：%s（跳过）" % path)
            return 3
        print("负向对照（期望检出 CRT 依赖）：%s" % path)
        _, names = read_imports(path)
        _, _, crt = classify(names)
        caught = bool(crt)
        report.check("负向对照被检出", caught, "检出：" + "；".join(crt) if crt else "未检出，说明规则失效")
        return report.finish()

    targets = args.exe or [p for p in DEFAULT_EXES if os.path.exists(p)]
    if not targets:
        print("找不到要检查的 exe（先跑构建矩阵，或传 --exe）")
        for path in args.exe or DEFAULT_EXES:
            print("  缺失：%s" % path)
        return 3
    for path in targets:
        check_one(path, report)
    return report.finish()


if __name__ == "__main__":
    sys.exit(main())
