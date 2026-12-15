#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""生成托盘/应用图标（确定性绘制，不用设计稿，也不需要联网）。

为什么要脚本而不是直接提交二进制：图标尺寸/风格改一次就要重画四套（.ico / macOS
模板图 / .icns），手工作业必然漂移；脚本保证"三处制品是同一张图"。

制品（全部由本脚本生成，不要手改）：
    packaging/icons/tray.ico            Windows 托盘（16/24/32/48 多尺寸）
    packaging/icons/app.ico             Windows exe 文件图标（16~256，含大图标视图用的 256）
    packaging/icons/IconTemplate.png    macOS 菜单栏模板图（黑 + alpha，16pt）
    packaging/icons/IconTemplate@2x.png 同上 @2x（32pt）
    packaging/icons/Icon.icns           macOS 应用图标（32~512）
    src/internal/desktop/assets/tray.ico
                                    嵌入二进制用的副本（go:embed 只能引用包内文件）

图形：品牌蓝圆角方块 + 白色双向箭头（⇄），表示请求与响应的协议转换。
Windows 托盘版用更深的蓝、更粗更靠边的箭头，16px 下仍有完整轮廓；应用图标保留
亮色渐变与高光。macOS 菜单栏当前走 SF Symbol（见 desktop_darwin.m），模板 PNG
是切换自定义造型时的备用件。

用法：python scripts/build/gen-icons.py
"""

import io
import math
import os
import struct
import sys

try:
    from PIL import Image, ImageChops, ImageDraw, ImageFilter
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


def _squircle_mask(size, box, n=5.0, steps=900):
    """画超椭圆（squircle）遮罩：macOS 图标外形不是普通圆角矩形。

    n=5 是逼近 Apple 连续曲率的经验值（2 是椭圆、∞ 是方块）；用超采样多边形，
    缩小后边缘足够干净，不需要真做贝塞尔。
    """
    img = Image.new("L", (size, size), 0)
    d = ImageDraw.Draw(img)
    x0, y0, x1, y1 = box
    cx, cy = (x0 + x1) / 2.0, (y0 + y1) / 2.0
    a, b = (x1 - x0) / 2.0, (y1 - y0) / 2.0
    pts = []
    for i in range(steps):
        t = 2.0 * math.pi * i / steps
        ct, st = math.cos(t), math.sin(t)
        pts.append((
            cx + a * math.copysign(abs(ct) ** (2.0 / n), ct),
            cy + b * math.copysign(abs(st) ** (2.0 / n), st),
        ))
    d.polygon(pts, fill=255)
    return img


def _vertical_gradient(size, top, bottom):
    """竖直线性渐变（1 像素宽拉伸，比逐行画线快）。"""
    strip = Image.new("RGBA", (1, size))
    d = ImageDraw.Draw(strip)
    for y in range(size):
        t = y / float(size - 1)
        d.point((0, y), tuple(int(top[i] + (bottom[i] - top[i]) * t) for i in range(4)))
    return strip.resize((size, size), Image.NEAREST)


def draw(size, template=False, app_icon=False, margin_ratio=0.0, rounded_clip=False, tray=False):
    """画出指定边长的图标。

    template=True 时输出 macOS 模板图：纯黑 + alpha，系统会自己按明暗反色，
    不能带彩色（否则深色菜单栏下看不清）。

    app_icon=True 时按 macOS 应用图标风格画：超椭圆 + 渐变 + 顶部高光，
    并留 margin_ratio 的透明边距；托盘/Windows exe 图标用 False（满铺纯色），
    否则任务栏里那张图会明显偏小。
    """
    scale = 8  # 先放大再缩小，得到平滑边缘
    s = size * scale
    img = Image.new("RGBA", (s, s), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)

    m = int(round(s * margin_ratio))
    x0, y0, x1, y1 = m, m, s - m, s - m
    w, h = x1 - x0, y1 - y0

    bg = (0, 0, 0, 255) if template else BG
    fg = (0, 0, 0, 255) if template else FG

    # 底色
    if not template:
        if app_icon and tray:
            # 托盘图标比应用图标更强调 16px 下的对比度：浅蓝渐变在 Windows 托盘里
            # 会和白箭头糊成一片，改成更深的品牌蓝，并把箭头画得更粗、更靠边。
            img.paste(_vertical_gradient(s, (37, 99, 235, 255), (23, 63, 180, 255)), (0, 0))
            gx0, gy0, gw, gh = x0, y0, w, h
        elif app_icon:
            # macOS 26（Tahoe）会把图标内容放进系统圆角底板里再显示，我们自己再画
            # 一层深色外框 + 内块，屏幕上就是"三层圆角叠在一起"，看起来永远差一圈。
            # 所以这里只铺一层满画布的亮蓝渐变，图形直接画在上面。
            img.paste(_vertical_gradient(s, (114, 178, 255, 255), (40, 104, 246, 255)), (0, 0))
            # 顶部柔光：让平面渐变有一点体积感
            glow = Image.new("RGBA", (s, s), (255, 255, 255, 0))
            gd = ImageDraw.Draw(glow)
            gd.ellipse([-w * 0.35, -h * 0.75, w * 1.35, h * 0.85], fill=(255, 255, 255, 46))
            glow = glow.filter(ImageFilter.GaussianBlur(s * 0.10))
            img = Image.alpha_composite(img, glow)

            # 玻璃感：顶部一条白色柔光带、底部压暗，形成"上亮下暗"的球面感。
            # 不要画整圈描边——白描边混到蓝里会变成一圈灰边，反而像"少了一圈"。
            face = _squircle_mask(s, (0, 0, s, s))
            sheen = Image.new("RGBA", (s, s), (255, 255, 255, 0))
            sd = ImageDraw.Draw(sheen)
            band = int(s * 0.62)
            for y in range(band):
                a = int(56 * (1.0 - y / float(band)) ** 1.5)
                sd.line([(0, y), (s, y)], fill=(255, 255, 255, a))
            sheen.putalpha(ImageChops.multiply(sheen.getchannel("A"), face))
            img = Image.alpha_composite(img, sheen)

            shade = Image.new("RGBA", (s, s), (0, 0, 0, 0))
            hd = ImageDraw.Draw(shade)
            band2 = int(s * 0.45)
            for y in range(band2):
                a = int(44 * (1.0 - y / float(band2)) ** 1.6)
                hd.line([(0, s - 1 - y), (s, s - 1 - y)], fill=(10, 35, 105, a))
            shade.putalpha(ImageChops.multiply(shade.getchannel("A"), face))
            img = Image.alpha_composite(img, shade)

            if rounded_clip:
                clip = _squircle_mask(s, (x0, y0, x1 - 1, y1 - 1))
                img.putalpha(ImageChops.multiply(img.getchannel("A"), clip))

            gx0, gy0, gw, gh = x0, y0, w, h
        else:
            d = ImageDraw.Draw(img)
            d.rounded_rectangle([x0, y0, x1 - 1, y1 - 1], radius=int(w * 0.22), fill=BG)
            gx0, gy0, gw, gh = x0, y0, w, h
    else:
        gx0, gy0, gw, gh = x0, y0, w, h

    d = ImageDraw.Draw(img)

    # 图形符号。应用图标用「一进一出」两个反向箭头（⇄）：CodeFree 的请求进来、
    # OpenAI 兼容的响应出去，一眼能读出"转换/中转"；单箭头只是"转发"，太简单。
    arrow = fg
    # 双箭头无条件绘制：应用图标、Windows 托盘/exe、macOS 菜单栏模板图共用同一个
    # 符号，四处看起来才是一个产品。
    # 小尺寸（16/32）按比例缩会细到看不清，单独放大杆宽、箭尖和上下间距。
    small = size <= 32
    if tray:
        # 16px 是主战场：杆 3px、箭尖 5px 高，左右只留 2px 蓝边。
        # 24px 以上按同一比例放大，避免托盘在不同 DPI 下换一副骨架。
        stem = max(3, int(gw * (0.16 if size <= 24 else 0.13)))
        head_l = max(4, int(gw * (0.28 if size <= 24 else 0.22)))
        head_v = max(5, int(gh * (0.34 if size <= 24 else 0.29)))
        top_y = gy0 + int(gh * (0.31 if size <= 24 else 0.33))
        bot_y = gy0 + int(gh * (0.69 if size <= 24 else 0.67))
    else:
        stem = max(2, int(gw * (0.128 if small else 0.082)))
        head_l = max(3, int(gw * (0.205 if small else 0.15)))
        head_v = max(5, int(gh * (0.30 if small else 0.175)))
        top_y = gy0 + int(gh * (0.355 if small else 0.385))
        bot_y = gy0 + int(gh * (0.645 if small else 0.615))

    # 两条箭头共用同一对端点，保证左右两端严格对齐（尖正好落在端点）。
    left_x = gx0 + int(gw * ((0.12 if size <= 24 else 0.16) if tray else 0.195))
    right_x = gx0 + int(gw * ((0.88 if size <= 24 else 0.84) if tray else 0.805))
    head_back = stem // 2

    # 上：从左指向右
    t_tail, t_neck = left_x, right_x - head_l + head_back
    # 下：从右指向左
    b_tail, b_neck = right_x, left_x + head_l - head_back

    if app_icon and not template and not tray:
        sh = Image.new("RGBA", (s, s), (0, 0, 0, 0))
        sd = ImageDraw.Draw(sh)
        dy = int(gh * 0.011)
        sd.rounded_rectangle([t_tail, top_y - stem // 2 + dy, t_neck, top_y + stem // 2 + dy],
                             radius=stem // 2, fill=(20, 40, 90, 90))
        sd.polygon([(t_neck - head_back, top_y - head_v // 2 + dy),
                    (t_neck - head_back, top_y + head_v // 2 + dy),
                    (right_x, top_y + dy)], fill=(20, 40, 90, 90))
        sd.rounded_rectangle([b_neck, bot_y - stem // 2 + dy, b_tail, bot_y + stem // 2 + dy],
                             radius=stem // 2, fill=(20, 40, 90, 90))
        sd.polygon([(b_neck + head_back, bot_y - head_v // 2 + dy),
                    (b_neck + head_back, bot_y + head_v // 2 + dy),
                    (left_x, bot_y + dy)], fill=(20, 40, 90, 90))
        sh = sh.filter(ImageFilter.GaussianBlur(s * 0.007))
        img = Image.alpha_composite(img, sh)
        d = ImageDraw.Draw(img)

    d.rounded_rectangle([t_tail, top_y - stem // 2, t_neck, top_y + stem // 2],
                        radius=stem // 2, fill=arrow)
    d.polygon([(t_neck - head_back, top_y - head_v // 2),
               (t_neck - head_back, top_y + head_v // 2),
               (right_x, top_y)], fill=arrow)

    d.rounded_rectangle([b_neck, bot_y - stem // 2, b_tail, bot_y + stem // 2],
                        radius=stem // 2, fill=arrow)
    d.polygon([(b_neck + head_back, bot_y - head_v // 2),
               (b_neck + head_back, bot_y + head_v // 2),
               (left_x, bot_y)], fill=arrow)

    if app_icon:
        # 实测：macOS 26 不会替第三方 icns 自动套圆角——Finder 的快速查看/信息面板里
        # 就是一张直角方图。所以自己裁成系统超椭圆（四角透明），与 Icon Composer 的
        # 产出一致；Dock/Launchpad 再把这张圆角图放进同一形状的底板上，不会多出一层。
        img.putalpha(ImageChops.multiply(img.getchannel("A"),
                                         _squircle_mask(s, (0, 0, s, s))))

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
    imgs = [draw(n, app_icon=True, rounded_clip=True, tray=True) for n in sizes]
    # 以最大的那张为基底：Pillow 的 ICO 写入只对「不大于基底」的 sizes 生效，
    # 用 16px 当基底时 24/32/48 会被静默丢掉，托盘就只剩一个尺寸。
    imgs[-1].save(ico_path, format="ICO", sizes=[(n, n) for n in sizes])
    print("写入 %s（%d 个尺寸）" % (ico_path, len(sizes)))

    # Windows exe 文件图标：比托盘多出 64/128/256，Explorer 的"大图标/超大图标"视图与
    # Alt+Tab 会用它们；只放 16~48 的话切到大图标会由 48 放大，糊得明显。
    app_ico = os.path.join(OUT, "app.ico")
    app_sizes = [16, 24, 32, 48, 64, 128, 256]
    app_imgs = [draw(n, app_icon=True, rounded_clip=True) for n in app_sizes]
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
    # macOS 应用图标：macOS 26（Tahoe）会给图标再套一层系统圆角，留 0.0977 那种大
    # 边距会变成"双层圆角 + 一圈透明缝"，看起来就是"没铺满"。这里只留 2% 余量，
    # 图形基本铺满画布；补 ic10=1024 后系统不再拿 512 放大。
    pngs = [
        (b"ic11", draw(32, app_icon=True, margin_ratio=0.02)),    # 16@2x
        (b"ic12", draw(64, app_icon=True, margin_ratio=0.02)),    # 32@2x
        (b"ic07", draw(128, app_icon=True, margin_ratio=0.02)),
        (b"ic13", draw(256, app_icon=True, margin_ratio=0.02)),   # 128@2x
        (b"ic08", draw(256, app_icon=True, margin_ratio=0.02)),
        (b"ic14", draw(512, app_icon=True, margin_ratio=0.02)),   # 256@2x
        (b"ic09", draw(512, app_icon=True, margin_ratio=0.02)),
        (b"ic10", draw(1024, app_icon=True, margin_ratio=0.02)),  # 512@2x
    ]
    with open(icns_path, "wb") as f:
        f.write(icns_bytes(pngs))
    print("写入 %s（%d 个区块）" % (icns_path, len(pngs)))

    # 预览图：给人看，也给"图标是不是又画歪了"留个可 diff 的参照
    preview = os.path.join(OUT, "preview-128.png")
    with open(preview, "wb") as f:
        f.write(png_bytes(draw(128, app_icon=True, margin_ratio=0.02)))
    print("写入 %s（预览）" % preview)

    # 嵌入二进制用的副本
    embed_path = os.path.join(EMBED, "tray.ico")
    with open(embed_path, "wb") as f:
        f.write(open(ico_path, "rb").read())
    print("写入 %s（go:embed 副本）" % embed_path)


if __name__ == "__main__":
    main()
