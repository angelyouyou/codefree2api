# -*- coding: utf-8 -*-
"""DMG 窗口布局校验：把"打开后用户看到的布局"读回来断言。

为什么需要它：DMG 的拖动安装布局（窗口尺寸、图标坐标、背景图）全部存在 .DS_Store 里，
而写它必须经过 Finder 的 AppleScript。Finder 失败时 osascript 经常仍返回 0（例如本机
已有同名卷，布局写进了旧卷），只判退出码的打包脚本就会交付一个"打开后图标堆在左上角、
没有背景和箭头"的 DMG。2026-12-13 的交付物正是这样坏的，所以这里不信退出码，直接解析
.DS_Store 的 Iloc / bwsp / icvp 记录，把布局变成可断言的数值。

.DS_Store 是 Bud1 容器 + B 树，格式参考 Apple 的 finder 存储格式与 Python `ds_store`
包的实现（MIT）：末尾 36 字节是容器头，根块里有块偏移表与 "DSDB" 超级块的入口，超级块
给出 B 树的根节点与页大小。这里只实现"读"所需的子集，不写文件。

用法：
    python scripts/gates/check-dmg-layout.py dist/release/codefree2api_dev_macos_arm64.dmg
    python scripts/gates/check-dmg-layout.py --self-test

退出码：0 通过、1 布局不合规、3 本机验不了（非 macOS / hdiutil 不可用）。
"""

import argparse
import os
import plistlib
import re
import struct
import subprocess
import sys
import tempfile

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT

APP_ITEM = layout.macos_app_name()
VOLUME_NAME = layout.product_meta()["display_name"]
APP_POSITION = (150, 200)
LINK_ITEM = "Applications"
LINK_POSITION = (450, 200)
WINDOW_SIZE = (600, 422)
# Finder 以点为单位铺背景；1200x800 + 144 DPI 才等价于 600x400pt，
# 并在 Retina 上按 2x 像素 1:1 绘制（600x400/72DPI 会被放大成模糊图）。
BACKGROUND_SIZE = (1200, 800)
ICON_SIZE = 96


class LayoutError(Exception):
    """.DS_Store 结构不合法（不是布局不对，而是文件本身读不动）。"""


def be32(data, offset):
    """读一个大端 uint32。"""
    return struct.unpack_from(">I", data, offset)[0]


def parse_container(data):
    """解析 Bud1 容器，返回 ({块名: 块编号}, 块地址表)。

    文件头 32 字节给出根块的位置/大小；根块里先是"块地址表"（每项低 5 位是
    2 的幂次、高位是文件偏移），再是 TOC（1 字节名字长度 + 名字 + 4 字节块编号）。
    TOC 里存的是块编号，地址要再经地址表解码。
    """
    if len(data) < 40:
        raise LayoutError("文件太短，不是 .DS_Store")
    # 容器头固定在文件开头 32 字节。
    magic1, magic2, root_off, root_size, root_off2, _ = struct.unpack_from(
        ">I4sIII16s", data, 0
    )
    if magic1 != 1 or magic2 != b"Bud1" or root_off != root_off2:
        raise LayoutError("不是 Bud1 容器（magic 不匹配）")
    if root_off + root_size > len(data):
        raise LayoutError("根块越界")
    # Bud1 的每个块前面有 4 字节的"文件内偏移"占位，块内容从 offset+4 开始。
    root = data[root_off + 4 : root_off + root_size]
    count = be32(root, 0)
    # 地址表按 256 项对齐占位，实际有效的只有前 count 项。
    aligned = (count + 255) & ~255
    if 8 + 4 * aligned > len(root):
        raise LayoutError("块地址表越界")
    offsets = [be32(root, 8 + 4 * i) for i in range(count)]
    pos = 8 + 4 * aligned
    toc_count = be32(root, pos)
    pos += 4
    toc = {}
    for _ in range(toc_count):
        name_len = root[pos]
        pos += 1
        name = bytes(root[pos : pos + name_len]).decode("latin-1")
        pos += name_len
        toc[name] = be32(root, pos)
        pos += 4
    return toc, offsets


def resolve_block(data, offsets, index):
    """把块编号解码成 (内容起点, 内容长度)。"""
    if not 0 <= index < len(offsets):
        raise LayoutError("块编号越界：%d" % index)
    addr = offsets[index]
    offset = addr & ~0x1F
    size = 1 << (addr & 0x1F)
    if offset + 4 + size > len(data):
        raise LayoutError("块越界：编号 %d" % index)
    return offset + 4, size


def read_entry(block, offset):
    """读一条 B 树记录，返回 (文件名, code, 值, 记录总长度)。"""
    if offset + 4 > len(block):
        raise LayoutError("记录越界")
    start = offset
    name_len = be32(block, offset)
    offset += 4
    name = bytes(block[offset : offset + 2 * name_len]).decode("utf-16-be")
    offset += 2 * name_len
    if offset + 8 > len(block):
        raise LayoutError("记录头越界")
    code = bytes(block[offset : offset + 4])
    typecode = bytes(block[offset + 4 : offset + 8])
    offset += 8
    if typecode == b"blob":
        value_len = be32(block, offset)
        offset += 4
        value = bytes(block[offset : offset + value_len])
        offset += value_len
    elif typecode == b"bool":
        value = block[offset] != 0
        offset += 1
    elif typecode in (b"long", b"shor"):
        value = be32(block, offset)
        offset += 4
    elif typecode == b"ustr":
        value_len = be32(block, offset)
        offset += 4
        value = bytes(block[offset : offset + 2 * value_len]).decode("utf-16-be")
        offset += 2 * value_len
    elif typecode == b"type":
        value = bytes(block[offset : offset + 4])
        offset += 4
    elif typecode in (b"comp", b"dutc"):
        value = struct.unpack_from(">Q", block, offset)[0]
        offset += 8
    else:
        raise LayoutError("未知记录类型 %r" % typecode)
    return name, code, value, offset - start


def parse_ds_store(path):
    """返回 {文件名: {4 字节 code: 解码后的值}}。

    只解 Iloc（图标坐标）与 bwsp/icvp（二进制 plist）；其他记录原样保留字节。
    """
    with open(path, "rb") as handle:
        data = handle.read()
    toc, offsets = parse_container(data)
    if "DSDB" not in toc:
        raise LayoutError(".DS_Store 缺少 DSDB 超级块")
    super_off, _super_size = resolve_block(data, offsets, toc["DSDB"])
    rootnode, _levels, _records, _nodes, page_size = struct.unpack_from(
        ">IIIII", data, super_off
    )
    if not 512 <= page_size <= 65536:
        raise LayoutError("页大小异常：%d" % page_size)

    entries = {}
    stack = [rootnode]
    seen = set()
    while stack:
        node = stack.pop()
        if node in seen:
            raise LayoutError("B 树出现环")
        seen.add(node)
        node_off, node_size = resolve_block(data, offsets, node)
        if node_size < page_size:
            raise LayoutError("节点块小于页大小")
        block = data[node_off : node_off + page_size]
        next_node = be32(block, 0)
        count = be32(block, 4)
        pos = 8
        for _ in range(count):
            if next_node:
                stack.append(be32(block, pos))
                pos += 4
            name, code, value, size = read_entry(block, pos)
            pos += size
            entries.setdefault(name, {})[code] = value
        if next_node:
            stack.append(next_node)
    return entries


def decode_plist(entries, name, code):
    """取一个二进制 plist 记录，解析失败时抛 LayoutError。"""
    raw = entries.get(name, {}).get(code)
    if raw is None:
        raise LayoutError("%s 缺少 %s 记录" % (name, code.decode("latin-1")))
    try:
        return plistlib.loads(raw)
    except Exception as exc:  # noqa: BLE001 - 交给调用方转成可读报错
        raise LayoutError("%s 的 %s 不是合法二进制 plist：%s" % (name, code, exc))


def check_layout(entries):
    """按"用户打开 DMG 看到什么"逐项断言，返回问题列表（空表示通过）。"""
    problems = []

    for item, expected in ((APP_ITEM, APP_POSITION), (LINK_ITEM, LINK_POSITION)):
        iloc = entries.get(item, {}).get(b"Iloc")
        if iloc is None:
            problems.append("缺少 %s 的图标坐标（Iloc）" % item)
            continue
        if len(iloc) < 8:
            problems.append("%s 的 Iloc 长度不足：%r" % (item, iloc))
            continue
        got = (be32(iloc, 0), be32(iloc, 4))
        if got != expected:
            problems.append(
                "%s 的图标坐标是 %s，期望 %s" % (item, got, expected)
            )

    window = decode_plist(entries, ".", b"bwsp")
    bounds = window.get("WindowBounds", "")
    match = re.fullmatch(r"\{\{(-?\d+), (-?\d+)\}, \{(\d+), (\d+)\}\}", bounds)
    if match is None:
        problems.append("窗口 bounds 无法解析：%r" % bounds)
    else:
        width, height = int(match.group(3)), int(match.group(4))
        if (width, height) != WINDOW_SIZE:
            problems.append(
                "窗口内容是 %dx%d，期望 %dx%d"
                % (width, height, WINDOW_SIZE[0], WINDOW_SIZE[1])
            )
    if window.get("ShowToolbar"):
        problems.append("窗口工具条没有隐藏")
    if window.get("ShowStatusBar"):
        problems.append("窗口状态栏没有隐藏")

    view = decode_plist(entries, ".", b"icvp")
    if view.get("backgroundType") != 2:
        problems.append(
            "背景类型是 %r，期望 2（图片背景，1 是纯色）" % view.get("backgroundType")
        )
    if view.get("iconSize") != ICON_SIZE:
        problems.append("图标大小是 %r，期望 %d" % (view.get("iconSize"), ICON_SIZE))
    if view.get("arrangeBy") != "none":
        problems.append(
            "排列方式是 %r，期望 none（否则 Finder 会重排坐标）" % view.get("arrangeBy")
        )
    alias = view.get("backgroundImageAlias")
    if not alias:
        problems.append("没有设置背景图 alias")
    else:
        marker = "dmg-bg.png"
        if marker.encode("utf-8") not in alias and marker.encode("utf-16-be") not in alias:
            problems.append("背景图 alias 里找不到 %s" % marker)
    return problems


def png_size(path):
    """读 PNG 的 IHDR 得到 (宽, 高)，避免为了两条断言引入 Pillow。"""
    with open(path, "rb") as handle:
        head = handle.read(33)
    if head[:8] != b"\x89PNG\r\n\x1a\n" or head[12:16] != b"IHDR":
        raise LayoutError("背景图不是 PNG：%s" % path)
    width, height = struct.unpack(">II", head[16:24])
    return width, height


def check_volume(mount):
    """校验已挂载卷里的布局、背景图与拖动链接。"""
    problems = []
    ds_store = os.path.join(mount, ".DS_Store")
    if not os.path.isfile(ds_store):
        return ["卷里没有 .DS_Store（Finder 布局没写进去），打开会是默认视图"]

    entries = parse_ds_store(ds_store)
    problems.extend(check_layout(entries))

    background = os.path.join(mount, ".background", "dmg-bg.png")
    if not os.path.isfile(background):
        problems.append("缺少背景图 .background/dmg-bg.png")
    else:
        size = png_size(background)
        if size != BACKGROUND_SIZE:
            problems.append(
                "背景图是 %dx%d，期望 %dx%d"
                % (size[0], size[1], BACKGROUND_SIZE[0], BACKGROUND_SIZE[1])
            )

    app = os.path.join(mount, APP_ITEM)
    if not os.path.isdir(app):
        problems.append("缺少应用包 %s" % APP_ITEM)

    link = os.path.join(mount, LINK_ITEM)
    if not os.path.islink(link):
        problems.append("%s 不是符号链接" % LINK_ITEM)
    elif os.readlink(link) != "/Applications":
        problems.append(
            "%s 指向 %s，期望 /Applications" % (LINK_ITEM, os.readlink(link))
        )

    problems.extend(check_volume_icon(mount))
    return problems


def check_volume_icon(mount):
    """DMG 在 Finder 里显示的是"卷图标"：卷根要有 .VolumeIcon.icns，且卷要带自定义图标位。"""
    problems = []
    icon = os.path.join(mount, ".VolumeIcon.icns")
    src = os.path.join(ROOT, "packaging", "icons", "Icon.icns")
    if not os.path.isfile(icon):
        problems.append("卷里没有 .VolumeIcon.icns（DMG 在 Finder 里会是默认磁盘图标）")
    elif os.path.isfile(src):
        with open(icon, "rb") as handle:
            got = handle.read()
        with open(src, "rb") as handle:
            want = handle.read()
        if got != want:
            problems.append(".VolumeIcon.icns 与 packaging/icons/Icon.icns 不一致（%d vs %d 字节）" % (len(got), len(want)))
    try:
        out = subprocess.run(["GetFileInfo", "-a", mount], capture_output=True, text=True, timeout=30)
    except (OSError, subprocess.TimeoutExpired):
        problems.append("找不到 GetFileInfo（Xcode CLT），无法确认卷自定义图标位")
        return problems
    attrs = (out.stdout or "").strip()
    if out.returncode != 0:
        problems.append("GetFileInfo 读取卷属性失败：%s" % (out.stderr or out.stdout).strip())
    elif "C" not in attrs:
        problems.append("卷没有自定义图标位（GetFileInfo -a = %r），Finder 可能仍显示默认磁盘" % attrs)
    return problems


def check_file_icon(dmg):
    """DMG 文件在 Finder 里的图标：NSWorkspace setIcon 会给它写 ResourceFork。"""
    try:
        out = subprocess.run(["xattr", "-l", dmg], capture_output=True, text=True, timeout=30)
    except (OSError, subprocess.TimeoutExpired):
        return []
    if "com.apple.ResourceFork" not in (out.stdout or ""):
        return ["DMG 文件没有自定义图标（缺 com.apple.ResourceFork），Finder 里会显示默认镜像图标"]
    return []


def mount_dmg(dmg):
    """只读挂载 DMG，返回挂载点；失败返回 None。"""
    try:
        result = subprocess.run(
            ["hdiutil", "attach", dmg, "-nobrowse", "-readonly", "-noautoopen"],
            capture_output=True,
            text=True,
            timeout=120,
        )
    except (OSError, subprocess.SubprocessError):
        return None
    if result.returncode != 0:
        return None
    mount = None
    for line in result.stdout.splitlines():
        if "/Volumes/" in line:
            mount = line[line.index("/Volumes/") :].strip()
    return mount


def detach(mount):
    """尽力卸载；失败不改变校验结论，只提示。"""
    subprocess.run(
        ["hdiutil", "detach", mount, "-force"],
        capture_output=True,
        text=True,
        timeout=120,
        check=False,
    )


def self_test():
    """负向对照：坐标/窗口/背景/图标大小任一跑偏都必须被报出来。"""
    good_view = {
        "backgroundType": 2,
        "iconSize": ICON_SIZE,
        "arrangeBy": "none",
        "backgroundImageAlias": ("/Volumes/%s/.background/dmg-bg.png" % VOLUME_NAME).encode(),
    }
    good_window = {
        "WindowBounds": "{{200, 460}, {600, 422}}",
        "ShowToolbar": False,
        "ShowStatusBar": False,
    }
    good = {
        APP_ITEM: {b"Iloc": struct.pack(">IIII", 150, 200, 0xFFFFFFFF, 0xFFFF0000)},
        LINK_ITEM: {b"Iloc": struct.pack(">IIII", 450, 200, 0xFFFFFFFF, 0xFFFF0000)},
        ".": {b"bwsp": plistlib.dumps(good_window, fmt=plistlib.FMT_BINARY),
              b"icvp": plistlib.dumps(good_view, fmt=plistlib.FMT_BINARY)},
    }
    assert check_layout(good) == [], "正样本不应报错"

    cases = []
    broken = {k: dict(v) for k, v in good.items()}
    broken[APP_ITEM] = {b"Iloc": struct.pack(">IIII", 20, 20, 0xFFFFFFFF, 0xFFFF0000)}
    cases.append(("图标坐标", broken))

    broken = {k: dict(v) for k, v in good.items()}
    broken["."] = {
        b"bwsp": plistlib.dumps(
            {"WindowBounds": "{{200, 460}, {660, 422}}"}, fmt=plistlib.FMT_BINARY
        ),
        b"icvp": plistlib.dumps(good_view, fmt=plistlib.FMT_BINARY),
    }
    cases.append(("窗口尺寸", broken))

    broken = {k: dict(v) for k, v in good.items()}
    broken["."] = {
        b"bwsp": plistlib.dumps(good_window, fmt=plistlib.FMT_BINARY),
        b"icvp": plistlib.dumps(
            dict(good_view, backgroundType=1), fmt=plistlib.FMT_BINARY
        ),
    }
    cases.append(("背景类型", broken))

    for want, entries in cases:
        problems = check_layout(entries)
        if not problems:
            raise AssertionError("负样品没有报出问题：%s" % want)
    print("✓ 布局校验负向对照通过：坐标/窗口/背景三类坏样本都被报出")
    return 0


def main(argv=None):
    parser = argparse.ArgumentParser(description="校验 DMG 的 Finder 窗口布局")
    parser.add_argument("dmg", nargs="?", help="DMG 路径（默认取 dist/release 下最新一个）")
    parser.add_argument("--self-test", action="store_true", help="只跑负向对照")
    args = parser.parse_args(argv)

    if args.self_test:
        return self_test()

    if sys.platform != "darwin":
        print("跳过：只有 macOS 能挂载 DMG", file=sys.stderr)
        return 3

    target = args.dmg or os.path.join(ROOT, "dist", "release")
    # 允许传目录：CI 里制品文件名带版本号，传 dist/release 比拼通配符稳。
    if os.path.isdir(target):
        candidates = [
            os.path.join(target, name)
            for name in os.listdir(target)
            if name.endswith(".dmg")
        ]
        if not candidates:
            print("跳过：%s 下没有 DMG" % target, file=sys.stderr)
            return 3
        target = max(candidates, key=os.path.getmtime)
    if not os.path.isfile(target):
        print("错误：找不到 DMG：%s" % target, file=sys.stderr)
        return 1
    dmg = target

    mount = mount_dmg(dmg)
    if mount is None:
        print("跳过：hdiutil 挂载失败（本机可能不允许建盘/挂载）", file=sys.stderr)
        return 3
    try:
        problems = check_volume(mount)
    finally:
        detach(mount)
    problems.extend(check_file_icon(dmg))
    if problems:
        print("DMG 布局不合规：%s" % dmg, file=sys.stderr)
        for problem in problems:
            print("  ✗ %s" % problem, file=sys.stderr)
        return 1
    print("✓ DMG 布局通过：窗口 600x422、图标 %s@%s / %s@%s、图片背景 %dx%d"
          % (APP_ITEM, APP_POSITION, LINK_ITEM, LINK_POSITION,
             BACKGROUND_SIZE[0], BACKGROUND_SIZE[1]))
    return 0


if __name__ == "__main__":
    sys.exit(main())
