#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""生成托盘/应用图标（确定性绘制，不用设计稿，也不需要联网）。

为什么要脚本而不是直接提交二进制：图标尺寸/风格改一次就要重画四套（.ico / macOS
模板图 / .icns），手工作业必然漂移；脚本保证"三处产物是同一张图"。

产物（全部由本脚本生成，不要手改）：
    packaging/icons/tray.ico            Windows 托盘（16/24/32/48 多尺寸）
    packaging/icons/app.ico             Windows exe 文件图标（16~256，含大图标视图用的 256）
    packaging/icons/IconTemplate.png    macOS 菜单栏模板图（黑 + alpha，16pt）
    packaging/icons/IconTemplate@2x.png 同上 @2x（32pt）
    packaging/icons/Icon.icns           macOS 应用图标（32~512）
    src/internal/desktop/assets/tray.ico
                                    嵌入二进制用的副本（go:embed 只能引用包内文件）

图形：深色圆角方块 + 白色"穿越"箭头（请求从左边进来、从右上出去），中间一个节点圆点。
16px 下仍能看出"方块 + 亮箭头"，不需要细节。

用法：python scripts/build/gen-icons.py
"""

import io
import os
import struct
import sys

try:
    from PIL import Image, ImageDraw
except ImportError:  # pragma: no cover - 仅用于给出可读提示
    print("需要 Pillow：pip install pillow", file=sys.stderr)
    raise

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
OUT = os.path.join(ROOT, "packaging", "icons")
EMBED = os.path.join(ROOT, "src", "internal", "desktop", "assets")

BG = (37, 99, 235, 255)     # 品牌蓝，与控制台 --brand (#2563eb) 同一值
FG = (255, 255, 255, 255)   # 箭头白
ACCENT = (94, 234, 212, 255)  # 节点圆点（青绿，深浅背景都显眼）


def draw(size, template=False):
    """画出指定边长的图标。

    template=True 时输出 macOS 模板图：纯黑 + alpha，系统会自己按明暗反色，
    不能带彩色（否则深色菜单栏下看不清）。
    """
    scale = 8  # 先放大再缩小，得到平滑边缘
    s = size * scale
    img = Image.new("RGBA", (s, s), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)

    bg = (0, 0, 0, 255) if template else BG
    fg = (0, 0, 0, 255) if template else FG
    accent = (0, 0, 0, 255) if template else ACCENT

    # 圆角方块（模板图不画底色，只保留图形轮廓，避免菜单栏出现黑块）
    if not template:
        radius = int(s * 0.22)
        d.rounded_rectangle([0, 0, s - 1, s - 1], radius=radius, fill=bg)

    # 箭头：从左中进入，折向右上，箭尖在右上角。
    # 三段分开画（横杆 / 竖杆 / 三角尖），三角尖必须比杆宽，否则 16px 下看着像个"十字"。
    stem_w = int(s * 0.13)
    cy = int(s * 0.66)
    x0 = int(s * 0.18)
    x1 = int(s * 0.62)
    d.rounded_rectangle([x0, cy - stem_w // 2, x1, cy + stem_w // 2], radius=stem_w // 2, fill=fg)

    head_h = int(s * 0.26)          # 箭尖高度
    head_w = int(s * 0.34)          # 箭尖底宽（明显宽于杆）
    vy1 = int(s * 0.30) + head_h    # 竖杆下缘 = 横杆中心
    d.rounded_rectangle(
        [x1 - stem_w // 2, vy1, x1 + stem_w // 2, cy],
        radius=stem_w // 2, fill=fg,
    )
    d.polygon(
        [
            (x1 - head_w // 2, vy1),
            (x1 + head_w // 2, vy1),
            (x1, vy1 - head_h),
        ],
        fill=fg,
    )
    # 入口节点
    r = int(s * 0.09)
    d.ellipse([x0 - r, cy - r, x0 + r, cy + r], fill=accent)

    return img.resize((size, size), Image.LANCZOS)


def png_bytes(img):
    buf = io.BytesIO()
    img.save(buf, format="PNG", optimize=True)
    return buf.getvalue()


def icns_bytes(pngs):
    """手写 ICNS 容器（ICNS 就是 'icns' + 总长 + 若干 类型/长度/PNG 块）。

    不用 Pillow 的 ICNS 写入：它在非 macOS 平台上支持不完整，而容器格式本身极简。
    """
    body = b""
    for kind, img in pngs:
        payload = png_bytes(img)
        chunk = kind + struct.pack(">I", len(payload) + 8) + payload
        body += chunk
    return b"icns" + struct.pack(">I", len(body) + 8) + body


def main():
    os.makedirs(OUT, exist_ok=True)
    os.makedirs(EMBED, exist_ok=True)

    # Windows 托盘 .ico：多尺寸放进同一个文件，系统按 DPI 自己挑
    ico_path = os.path.join(OUT, "tray.ico")
    sizes = [16, 24, 32, 48]
    imgs = [draw(n) for n in sizes]
    imgs[0].save(ico_path, format="ICO", sizes=[(n, n) for n in sizes])
    print("写入 %s（%d 个尺寸）" % (ico_path, len(sizes)))

    # Windows exe 文件图标：比托盘多出 64/128/256，Explorer 的"大图标/超大图标"视图与
    # Alt+Tab 会用它们；只放 16~48 的话切到大图标会由 48 放大，糊得明显。
    app_ico = os.path.join(OUT, "app.ico")
    app_sizes = [16, 24, 32, 48, 64, 128, 256]
    app_imgs = [draw(n) for n in app_sizes]
    app_imgs[-1].save(app_ico, format="ICO", sizes=[(n, n) for n in app_sizes])
    print("写入 %s（%d 个尺寸，最大 256）" % (app_ico, len(app_sizes)))

    # macOS 菜单栏模板图（16pt + @2x）
    for name, n in (("IconTemplate.png", 16), ("IconTemplate@2x.png", 32)):
        path = os.path.join(OUT, name)
        with open(path, "wb") as f:
            f.write(png_bytes(draw(n, template=True)))
        print("写入 %s" % path)

    # macOS 应用图标 .icns
    icns_path = os.path.join(OUT, "Icon.icns")
    pngs = [
        (b"ic11", draw(32)),    # 16@2x
        (b"ic12", draw(64)),    # 32@2x
        (b"ic07", draw(128)),
        (b"ic08", draw(256)),
        (b"ic09", draw(512)),
    ]
    with open(icns_path, "wb") as f:
        f.write(icns_bytes(pngs))
    print("写入 %s（%d 个区块）" % (icns_path, len(pngs)))

    # 预览图：给人看，也给"图标是不是又画歪了"留个可 diff 的参照
    preview = os.path.join(OUT, "preview-128.png")
    with open(preview, "wb") as f:
        f.write(png_bytes(draw(128)))
    print("写入 %s（预览）" % preview)

    # 嵌入二进制用的副本
    embed_path = os.path.join(EMBED, "tray.ico")
    with open(embed_path, "wb") as f:
        f.write(open(ico_path, "rb").read())
    print("写入 %s（go:embed 副本）" % embed_path)


if __name__ == "__main__":
    main()
