#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""核对 Windows exe 里真的带上了图标资源，而且与 packaging/icons/app.ico 逐字节一致。

为什么要独立解析 PE 而不是"看一眼有没有图标"：`.syso` 里的资源目录是手拼的，最容易
出错的地方恰恰是"资源目录能解析、但数据项偏移错位"——资源管理器可能仍然显示图标
（拿的是第一张），也可能在"大图标"视图里变成乱码。所以这里既核对**结构**（资源树能走通、
RT_GROUP_ICON 与 RT_ICON 数量对得上），也核对**内容**（每张图的字节等于源 .ico 里的对应图）。

不依赖 pefile：只用标准库 struct 按 PE/COFF 规范走一遍，顺带证明我们自己的理解没跑偏
（如果这里和 Windows 的读法不一致，先怀疑这份解析）。

用法：
    python scripts/gates/check-exe-icon.py dist/bin/windows-amd64/codefree2api-server.exe
    python scripts/gates/check-exe-icon.py --arch amd64 --arch arm64   # 逐个构建并检查（慢）
"""

import argparse
import os
import struct
import subprocess
import sys
import tempfile

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
ICO = os.path.join(ROOT, "packaging", "icons", "app.ico")

RT_ICON = 3
RT_GROUP_ICON = 14


class BadFormat(Exception):
    """PE 结构不符合预期（不是"图标不对"，而是"这份文件根本读不通"）。"""


def rva_to_off(sections, rva):
    """把 RVA 映射成文件偏移；落在任何段之外就报错。"""
    for va, vsize, raw_ptr, raw_size, _name in sections:
        span = max(vsize, raw_size)
        if va <= rva < va + span:
            delta = rva - va
            if delta >= raw_size:
                raise BadFormat("RVA %#x 落在段的未初始化尾部（va=%#x raw=%d）" % (rva, va, raw_size))
            return raw_ptr + delta
    raise BadFormat("RVA %#x 不落在任何段内" % rva)


def parse_pe(path):
    """解析 PE 头，返回 (machine, sections, resource_rva, resource_size)。"""
    with open(path, "rb") as f:
        data = f.read()
    if data[:2] != b"MZ":
        raise BadFormat("不是 PE 文件（缺 MZ 头）")
    e_lfanew = struct.unpack_from("<I", data, 0x3C)[0]
    if data[e_lfanew : e_lfanew + 4] != b"PE\0\0":
        raise BadFormat("不是 PE 文件（缺 PE 签名）")
    coff = e_lfanew + 4
    machine, nsec, _, _, _, opt_size, _ = struct.unpack_from("<HHIIIHH", data, coff)
    opt = coff + 20
    magic = struct.unpack_from("<H", data, opt)[0]
    if magic == 0x20B:
        dir_off = opt + 112
    elif magic == 0x10B:
        dir_off = opt + 96
    else:
        raise BadFormat("未知的可选头 magic %#x" % magic)
    res_rva, res_size = struct.unpack_from("<II", data, dir_off + 2 * 8)
    sections = []
    sec = opt + opt_size
    for i in range(nsec):
        base = sec + 40 * i
        name = data[base : base + 8].rstrip(b"\0").decode("ascii", "replace")
        vsize, va, raw_size, raw_ptr = struct.unpack_from("<IIII", data, base + 8)
        sections.append((va, vsize, raw_ptr, raw_size, name))
    return machine, sections, res_rva, res_size, data


def walk_resources(sections, res_rva, data):
    """走一遍资源树，返回 {(type_id, name_id): bytes}（只处理用数值 ID 的项）。

    目录项的 Name 字段最高位是"指向子目录"标志，剩下 31 位是相对资源段首的偏移。
    """
    res_off = rva_to_off(sections, res_rva)
    out = {}

    def read_dir(base):
        # 目录头 16 字节：Characteristics/TimeDateStamp/Major/Minor/命名项数/ID 项数。
        _, _, _, _, named, ids = struct.unpack_from("<IIHHHH", data, base)
        entries = []
        start = base + 16
        for i in range(named + ids):
            name, offset = struct.unpack_from("<II", data, start + 8 * i)
            entries.append((name, offset))
        return named, entries

    def entry_id(name):
        if name & 0x80000000:
            raise BadFormat("资源用了字符串名字，本脚本只核对数值 ID")
        return name

    named, types = read_dir(res_off)
    if named:
        raise BadFormat("根目录出现字符串类型名，不符合预期")
    for type_name, type_off in types:
        type_id = entry_id(type_name)
        sub_named, names = read_dir(res_off + (type_off & 0x7FFFFFFF))
        if sub_named:
            raise BadFormat("类型 %d 下出现字符串名字资源" % type_id)
        for name_name, name_off in names:
            name_id = entry_id(name_name)
            leaf_named, leaves = read_dir(res_off + (name_off & 0x7FFFFFFF))
            if leaf_named or len(leaves) != 1:
                raise BadFormat("资源 %d/%d 的叶子目录应为 1 个语言项" % (type_id, name_id))
            _, data_off = leaves[0]
            if data_off & 0x80000000:
                raise BadFormat("资源 %d/%d 的叶子指向了子目录" % (type_id, name_id))
            ent = res_off + data_off
            data_rva, size, codepage, _ = struct.unpack_from("<IIII", data, ent)
            blob_off = rva_to_off(sections, data_rva)
            out[(type_id, name_id)] = data[blob_off : blob_off + size]
    return out


def parse_ico(path):
    """读源 .ico，返回 [(name_id, bytes)]（与 sys 里生成的 ID 顺序一致：1..n）。"""
    with open(path, "rb") as f:
        data = f.read()
    count = struct.unpack_from("<H", data, 4)[0]
    out = []
    for i in range(count):
        e = 6 + 16 * i
        size, offset = struct.unpack_from("<II", data, e + 8)
        out.append((i + 1, data[offset : offset + size]))
    return out


def describe(machine):
    return {0x8664: "amd64", 0xAA64: "arm64", 0x14C: "386"}.get(machine, "machine=%#x" % machine)


def check(path):
    """检查单个 exe，返回断言数（给调用方汇总）。"""
    machine, sections, res_rva, res_size, _ = parse_pe(path)
    print("[%s] %s（%s）" % (describe(machine), os.path.basename(path), "资源段 %d B" % res_size))
    if res_rva == 0 or res_size == 0:
        raise BadFormat("资源目录为空——.syso 没被链进去")

    res = walk_resources(sections, res_rva, open(path, "rb").read())
    icons = {k: v for k, v in res.items() if k[0] == RT_ICON}
    groups = {k: v for k, v in res.items() if k[0] == RT_GROUP_ICON}
    if len(groups) != 1:
        raise BadFormat("RT_GROUP_ICON 应有 1 个，实际 %d 个" % len(groups))
    group = list(groups.values())[0]
    reserved, gtype, gcount = struct.unpack_from("<HHH", group, 0)
    if (reserved, gtype) != (0, 1):
        raise BadFormat("GRPICONDIR 头不符（reserved=%d type=%d）" % (reserved, gtype))
    if gcount != len(icons):
        raise BadFormat("组图标说 %d 张，实际 RT_ICON %d 个" % (gcount, len(icons)))

    src = parse_ico(ICO)
    if gcount != len(src):
        raise BadFormat("源 .ico 有 %d 张，exe 里 %d 张" % (len(src), gcount))

    checks = 0
    for i in range(gcount):
        p = 6 + 14 * i
        width, height, colors, _, planes, bitcount, bytes_in_res, nid = struct.unpack_from("<BBBBHHIH", group, p)
        # 键是 (类型, ID) 二元组；这里只比 ID 会永远不命中，是个容易漏的死角。
        if (RT_ICON, nid) not in icons:
            raise BadFormat("组图标第 %d 项指向 RT_ICON %d，但资源里没有" % (i + 1, nid))
        blob = icons[(RT_ICON, nid)]
        if len(blob) != bytes_in_res:
            raise BadFormat("RT_ICON %d 长度 %d 与组图标声明的 %d 不符" % (nid, len(blob), bytes_in_res))
        src_id, src_blob = src[i]
        if blob != src_blob:
            raise BadFormat("RT_ICON %d 的字节与源 .ico 第 %d 张不同" % (nid, src_id))
        size_label = width or 256
        print("   %3d×%-3d planes=%d bit=%d bytes=%-6d ✓ 与源图一致" % (size_label, height or 256, planes, bitcount, len(blob)))
        checks += 4
    return checks


def build_and_check(arch, go):
    """按指定架构构建一个临时 exe 再检查（CI 里用来覆盖两个架构）。"""
    out = os.path.join(tempfile.mkdtemp(prefix="iconcheck-"), layout.server_name("windows"))
    env = dict(os.environ, GOOS="windows", GOARCH=arch, CGO_ENABLED="0")
    cmd = [go, "build", "-o", out, "./cmd/server"]
    proc = subprocess.run(cmd, cwd=os.path.join(ROOT, "src"), env=env, capture_output=True, text=True)
    if proc.returncode != 0:
        raise BadFormat("构建 %s 失败：%s" % (arch, proc.stderr.strip()[-400:]))
    return check(out)


def main():
    sys.stdout.reconfigure(encoding="utf-8")
    ap = argparse.ArgumentParser()
    ap.add_argument("exe", nargs="*", help="要检查的 exe（省略则按 --arch 现构建）")
    ap.add_argument("--arch", action="append", default=[], help="构建并检查的架构，如 amd64")
    ap.add_argument("--go", default=os.environ.get("GO", "go"), help="go 可执行文件")
    args = ap.parse_args()

    total = 0
    if args.exe:
        for p in args.exe:
            total += check(p)
    else:
        for arch in args.arch or ["amd64"]:
            total += build_and_check(arch, args.go)
    print("✓ 图标资源检查通过（%d 项断言）" % total)


if __name__ == "__main__":
    try:
        main()
    except BadFormat as exc:
        print("✗ 图标资源检查失败：%s" % exc, file=sys.stderr)
        sys.exit(1)
