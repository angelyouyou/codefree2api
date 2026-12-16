# -*- coding: utf-8 -*-
"""校验 macOS `.app` 包的结构（任意平台可跑，不需要 macOS 工具链）。

为什么需要它：`.app` 的"好不好看、点开能不能用"只能在 macOS 上看，但**结构与元数据**
是可以在 Windows 上验的——上一版恰恰是这里断了：`bundle.sh` 去 `packaging/macos/AppIcon.icns`
找图标，而真正的制品在 `packaging/icons/Icon.icns`，于是"图标没接上"这件事悄悄发生了
（`if [ -f ... ]` 静默跳过），Info.plist 里也根本没有 `CFBundleIconFile`。结构校验能抓住
这类"文件都在，但接错了/没接"的错误。

检查项（每条都有编号，文档里按编号引用）：

| 编号 | 断言 | 为什么容易错 |
|---|---|---|
| MAC-APP-01 | 包骨架：`Contents/{Info.plist,MacOS,Resources}` 都在 | 打包脚本早期版本先建目录后改名，容易漏 Resources |
| MAC-APP-02 | Info.plist 可解析且关键键齐全（Identifier/Executable/IconFile/LSUIElement/版本） | 缺 `CFBundleIconFile` 时 Finder 直接用通用图标，肉眼像"图标丢了" |
| MAC-APP-03 | `Resources/AppIcon.icns` 是合法 ICNS（魔数/length 自洽/含 ≥4 张图），字节与源文件逐字节一致 | 复制错路径时文件可能存在但内容不对 |
| MAC-APP-04 | 包内二进制是 Mach-O，且 `go version -m` 显示 `GOOS=darwin`；`CGO_ENABLED` 按**宿主**断言（macOS → 1 真机出包含 AppKit，非 macOS → 0 结构样本） | 用错制品（把 Windows exe 打进 .app）在 Mac 上表现为"双击没反应"；把 CGO 期望值写死会两头错 |
| MAC-APP-05 | LaunchAgent 模板可解析：Label、ProgramArguments 指向包内二进制、RunAtLoad、日志落在数据目录 | 模板由二进制生成，路径拼接错误极难在 Mac 之外发现 |
| MAC-APP-06 | `launcher.sh` 打开控制台前先确认就绪（等 `/healthz`，或读服务打印的 `console_url=` 行——它只在开始监听后才出现）；`stop` 会发 SIGTERM | 少了等待会"打开控制台是空白页"；端口可由设置页改成固定/自动，写死 7864 会打开错地址 |
| MAC-APP-07 | `快速开始.txt` 同时写明「真机出包有菜单栏」与「离线结构样本没有菜单栏」 | 两头都会撒谎：漏写前者让用户找不到图形入口，漏写后者就是把没有说成有 |

用法：
    python scripts/gates/check-macos-bundle.py --app "dist/staging/macos/CodeFree 2API.app"
    python scripts/gates/check-macos-bundle.py --app ... --version dev --go /path/to/go
    python scripts/gates/check-macos-bundle.py --app ... --self-test   # 追加负向对照（默认开）

退出码：0 全通过；1 有断言失败；2 参数/环境错误（例如找不到 app 目录）。
"""
import argparse
import hashlib
import os
import platform
import plistlib
import shutil
import struct
import subprocess
import sys
import tempfile

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
PRODUCT = layout.product_meta()
DISPLAY_NAME = PRODUCT["display_name"]
BINARY_NAME = PRODUCT["binary_name"]
BUNDLE_ID = PRODUCT["macos_bundle_id"]
AGENT_ID = PRODUCT["macos_agent_id"]
DATA_DIR_NAME = PRODUCT["data_dir_name"]

# 二进制魔数（Mach-O 32/64 位、两种字节序，以及 FAT/universal）
MACHO_MAGICS = {
    b"\xcf\xfa\xed\xfe",
    b"\xce\xfa\xed\xfe",
    b"\xfe\xed\xfa\xcf",
    b"\xfe\xed\xfa\xce",
    b"\xca\xfe\xba\xbe",
    b"\xbe\xba\xfe\xca",
}

# ICNS 里"应用图标"会用到的类型：ic07=128, ic08=256, ic09=512, ic10=1024, ic11..ic14=@2x 变体
ICNS_TYPES_KEEP = {"ic07", "ic08", "ic09", "ic10", "ic11", "ic12", "ic13", "ic14"}


def log(msg=""):
    print(msg, flush=True)


def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def read_icns(path):
    """解析 ICNS，返回 (declared_length, [types])；结构不自洽时抛 ValueError。"""
    with open(path, "rb") as fh:
        data = fh.read()
    if len(data) < 8 or data[:4] != b"icns":
        raise ValueError("不是 ICNS（前 4 字节应为 'icns'）")
    declared = struct.unpack(">I", data[4:8])[0]
    if declared != len(data):
        raise ValueError("头部声明长度 %d ≠ 实际 %d" % (declared, len(data)))
    pos, types = 8, []
    while pos < len(data):
        if pos + 8 > len(data):
            raise ValueError("块头被截断（偏移 %d）" % pos)
        kind = data[pos:pos + 4]
        size = struct.unpack(">I", data[pos + 4:pos + 8])[0]
        if size < 8 or pos + size > len(data):
            raise ValueError("块 %r 长度 %d 越界（偏移 %d）" % (kind, size, pos))
        types.append(kind.decode("latin-1"))
        pos += size
    return declared, types


class Checker:
    def __init__(self, app, version=None, go="go"):
        self.app = os.path.abspath(app)
        self.version = version
        self.go = go
        self.failures = []
        self.passed = []

    # —— 单项断言 ——
    def expect(self, cid, ok, detail):
        if ok:
            self.passed.append((cid, detail))
        else:
            self.failures.append((cid, detail))

    def contents(self):
        return os.path.join(self.app, "Contents")

    def run_all(self):
        self.check_skeleton()
        self.check_info_plist()
        self.check_icon()
        self.check_binary()
        self.check_launchagent()
        self.check_scripts()
        self.check_quickstart()
        return not self.failures

    def check_skeleton(self):
        c = self.contents()
        missing = [p for p in ("Info.plist", "MacOS", "Resources") if not os.path.exists(os.path.join(c, p))]
        self.expect("MAC-APP-01", not missing, "包骨架齐全" if not missing else "缺少：%s" % ", ".join(missing))

    def check_info_plist(self):
        path = os.path.join(self.contents(), "Info.plist")
        if not os.path.exists(path):
            self.expect("MAC-APP-02", False, "Info.plist 不存在")
            return
        try:
            with open(path, "rb") as fh:
                pl = plistlib.load(fh)
        except Exception as exc:  # noqa: BLE001 —— 解析失败就是失败，不区分异常类型
            self.expect("MAC-APP-02", False, "Info.plist 解析失败：%s" % exc)
            return
        problems = []
        want = {
            "CFBundleIdentifier": BUNDLE_ID,
            "CFBundleExecutable": "launcher.sh",
            "CFBundleIconFile": "AppIcon",
            "CFBundlePackageType": "APPL",
        }
        for key, value in want.items():
            if pl.get(key) != value:
                problems.append("%s=%r（应为 %r）" % (key, pl.get(key), value))
        if pl.get("LSUIElement") is not True:
            problems.append("LSUIElement 不是 true（会出现在 Dock 里，与当前形态不符）")
        if self.version is not None and pl.get("CFBundleShortVersionString") != self.version:
            problems.append("CFBundleShortVersionString=%r（应为 %r）" % (pl.get("CFBundleShortVersionString"), self.version))
        self.expect("MAC-APP-02", not problems, "Info.plist 关键键正确" if not problems else "；".join(problems))

    def check_icon(self):
        icon = os.path.join(self.contents(), "Resources", "AppIcon.icns")
        if not os.path.exists(icon):
            self.expect("MAC-APP-03", False, "Resources/AppIcon.icns 不存在（CFBundleIconFile 指向它）")
            return
        try:
            declared, types = read_icns(icon)
        except ValueError as exc:
            self.expect("MAC-APP-03", False, "ICNS 结构不合法：%s" % exc)
            return
        keep = sorted(t for t in types if t in ICNS_TYPES_KEEP)
        problems = []
        if len(types) < 4:
            problems.append("只有 %d 张图，应用图标至少要 4 张（16~512）" % len(types))
        if not keep:
            problems.append("没有任何 ic07~ic14 类型的块")
        src = os.path.join(ROOT, "packaging", "icons", "Icon.icns")
        if os.path.exists(src):
            if sha256_file(src) != sha256_file(icon):
                problems.append("与源文件 packaging/icons/Icon.icns 字节不一致")
        else:
            problems.append("源文件 packaging/icons/Icon.icns 不存在，无法比对")
        self.expect("MAC-APP-03", not problems,
                    "ICNS 合法（%d 张图，含 %s，%d 字节）" % (len(types), "/".join(keep), declared)
                    if not problems else "；".join(problems))

    def check_binary(self):
        exe = os.path.join(self.contents(), "MacOS", BINARY_NAME)
        if not os.path.exists(exe):
            self.expect("MAC-APP-04", False, "Contents/MacOS/%s 不存在" % BINARY_NAME)
            return
        with open(exe, "rb") as fh:
            magic = fh.read(4)
        problems = []
        if magic not in MACHO_MAGICS:
            problems.append("不是 Mach-O（前 4 字节 %r）" % magic)
        else:
            try:
                out = subprocess.run([self.go, "version", "-m", exe], capture_output=True, text=True, timeout=60)
            except Exception as exc:  # noqa: BLE001
                problems.append("跑不了 go version -m：%s" % exc)
                out = None
            if out is not None:
                if out.returncode != 0:
                    problems.append("go version -m 退出码 %d：%s" % (out.returncode, out.stderr.strip()[:200]))
                else:
                    settings = {}
                    for line in out.stdout.splitlines():
                        if line.startswith("\tbuild\t") and "=" in line:
                            k, v = line.split("=", 1)
                            settings[k.split("\t")[-1]] = v
                    if settings.get("GOOS") != "darwin":
                        problems.append("GOOS=%r（应为 darwin）" % settings.get("GOOS"))
                    # CGO 的期望值取决于**宿主**，不是取决于"我们想要什么"：
                    #   macOS 主机 → 1（bundle.sh 用 AppKit 真实现，菜单栏在里面）；
                    #   非 macOS 主机 → 0（交叉编译链不到 AppKit，制品是结构样本）。
                    # 写成恒定期望值就会两头错：写死 0 会让真机包红，写死 1 会让离线样本红。
                    want_cgo = "1" if platform.system() == "Darwin" else "0"
                    if settings.get("CGO_ENABLED") != want_cgo:
                        problems.append("CGO_ENABLED=%r（%s 主机上应为 %s）"
                                        % (settings.get("CGO_ENABLED"), platform.system(), want_cgo))
                    if settings.get("GOARCH") not in ("amd64", "arm64"):
                        problems.append("GOARCH=%r 不是 amd64/arm64" % settings.get("GOARCH"))
        want_cgo_desc = "CGO_ENABLED=1（AppKit）" if platform.system() == "Darwin" else "CGO_ENABLED=0（结构样本）"
        self.expect("MAC-APP-04", not problems,
                    "Mach-O 且 GOOS=darwin / " + want_cgo_desc if not problems else "；".join(problems))

    def check_launchagent(self):
        path = os.path.join(self.contents(), "Resources", AGENT_ID + ".plist")
        if not os.path.exists(path):
            self.expect("MAC-APP-05", False, "LaunchAgent 模板不存在")
            return
        try:
            with open(path, "rb") as fh:
                pl = plistlib.load(fh)
        except Exception as exc:  # noqa: BLE001
            self.expect("MAC-APP-05", False, "模板解析失败：%s" % exc)
            return
        problems = []
        if pl.get("Label") != AGENT_ID:
            problems.append("Label=%r" % pl.get("Label"))
        args = pl.get("ProgramArguments") or []
        exe = os.path.join(self.contents(), "MacOS", BINARY_NAME)
        if not args:
            problems.append("ProgramArguments 为空")
        else:
            # 模板由二进制按传入的 -exe 原样写出，这里做"归一化后相等"的比较
            norm = lambda p: p.replace("\\", "/").rstrip("/")  # noqa: E731
            if norm(args[0]) != norm(exe):
                problems.append("ProgramArguments[0]=%r，应为包内二进制 %r" % (args[0], exe))
            if "-desktop" not in args:
                problems.append("ProgramArguments 缺 -desktop")
        if pl.get("RunAtLoad") is not True:
            problems.append("RunAtLoad 不是 true（登录不会自启）")
        out_path = pl.get("StandardOutPath") or ""
        if DATA_DIR_NAME not in out_path or not out_path.endswith("launchd.out.log"):
            problems.append("StandardOutPath=%r 不像数据目录里的日志" % out_path)
        self.expect("MAC-APP-05", not problems, "LaunchAgent 模板正确" if not problems else "；".join(problems))

    def check_scripts(self):
        problems = []
        launcher = os.path.join(self.contents(), "MacOS", "launcher.sh")
        stop = os.path.join(self.contents(), "MacOS", "stop")
        for path in (launcher, stop):
            if not os.path.exists(path):
                problems.append("%s 不存在" % os.path.basename(path))
        if os.path.exists(launcher):
            body = open(launcher, encoding="utf-8").read()
            # 就绪有两种等价实现：探 /healthz，或读服务在监听成功后打印的
            # console_url= 行（自动端口时只有这条能拿到真实端口）。
            ready = "/healthz" in body or ("console_url=" in body and "sed -n" in body)
            if not ready:
                problems.append("launcher.sh 没有等就绪（/healthz 或 console_url= 行）")
            if "console/" not in body:
                problems.append("launcher.sh 没有打开控制台")
            if "-TERM" not in body:
                problems.append("launcher.sh 没有转发 SIGTERM")
        if os.path.exists(stop):
            body = open(stop, encoding="utf-8").read()
            if "pkill" not in body or "-TERM" not in body:
                problems.append("stop 没有用 SIGTERM 结束服务")
        self.expect("MAC-APP-06", not problems, "launcher/stop 行为脚本正确" if not problems else "；".join(problems))

    def check_quickstart(self):
        path = os.path.join(self.contents(), "Resources", "快速开始.txt")
        if not os.path.exists(path):
            self.expect("MAC-APP-07", False, "快速开始.txt 不存在")
            return
        body = open(path, encoding="utf-8").read()
        problems = []
        # 两个事实都必须写：真机出包有菜单栏（图形入口），非 macOS 组装的结构样本没有。
        # 只写其中一半就会撒谎，方向相反：漏前者让用户找不到入口，漏后者是把没有说成有。
        if "菜单栏" not in body:
            problems.append("没提菜单栏——真机出包是有菜单栏的，漏写会让用户找不到唯一的图形入口")
        if "结构样本" not in body:
            problems.append("没说明「离线组装的结构样本没有菜单栏」——不许把没有说成有")
        if "stop" not in body:
            problems.append("没有写清退出方式")
        self.expect("MAC-APP-07", not problems, "快速开始.txt 诚实且可用" if not problems else "；".join(problems))


def run_negative_controls(app, go):
    """负向对照：把真实包里三处关键接线逐一破坏，校验器必须报红。

    这条是为了防"校验器只会打印通过"。每个变体都从真实包复制一份到临时目录再破坏——
    不改动交付物本身。
    """
    log()
    log("== 负向对照（每个变体都必须报红，否则等于校验器在假通过）")
    mutants = [
        ("砍掉 CFBundleIconFile", lambda root: _drop_plist_key(os.path.join(root, "Contents", "Info.plist"), "CFBundleIconFile"), "MAC-APP-02"),
        ("图标换成 1 张图", lambda root: _shrink_icns(os.path.join(root, "Contents", "Resources", "AppIcon.icns")), "MAC-APP-03"),
        ("二进制换成文本文件", lambda root: open(os.path.join(root, "Contents", "MacOS", BINARY_NAME), "wb").write(b"not a mach-o"), "MAC-APP-04"),
        ("快速开始删掉菜单栏说明", lambda root: open(os.path.join(root, "Contents", "Resources", "快速开始.txt"), "w", encoding="utf-8").write("1. 双击启动。\n2. 退出：stop。\n"), "MAC-APP-07"),
    ]
    all_ok = True
    for name, mutate, want_cid in mutants:
        tmp = tempfile.mkdtemp(prefix="bundle-neg-")
        try:
            dst = os.path.join(tmp, os.path.basename(app))
            shutil.copytree(app, dst, symlinks=True)
            mutate(dst)
            checker = Checker(dst, version=None, go=go)
            checker.run_all()
            cids = {cid for cid, _ in checker.failures}
            ok = want_cid in cids
            all_ok = all_ok and ok
            detail = next((d for c, d in checker.failures if c == want_cid), "没有报错")
            log("  %s %-22s → %s %s" % ("✅" if ok else "❌", name, want_cid, detail[:110]))
        finally:
            shutil.rmtree(tmp, ignore_errors=True)
    return all_ok


def _drop_plist_key(path, key):
    with open(path, "rb") as fh:
        pl = plistlib.load(fh)
    pl.pop(key, None)
    with open(path, "wb") as fh:
        plistlib.dump(pl, fh)


def _shrink_icns(path):
    with open(path, "rb") as fh:
        data = fh.read()
    # 只留第一个块，并同步改头部长——这样"结构合法但图太少"这条断言会被触发
    pos, kept = 8, []
    kind = data[pos:pos + 4]
    size = struct.unpack(">I", data[pos + 4:pos + 8])[0]
    kept.append(data[pos:pos + size])
    body = b"".join(kept)
    with open(path, "wb") as fh:
        fh.write(b"icns" + struct.pack(">I", len(body) + 8) + body)


def main(argv=None):
    ap = argparse.ArgumentParser(description="校验 macOS .app 结构（任意平台可跑）")
    ap.add_argument("--app", required=True, help=".app 目录路径")
    ap.add_argument("--version", default=None, help="期望的 CFBundleShortVersionString（不给则不比）")
    ap.add_argument("--go", default="go", help="go 可执行文件（用于 go version -m）")
    ap.add_argument("--self-test", dest="self_test", action="store_true", default=True,
                    help="追加负向对照（默认开）")
    ap.add_argument("--no-self-test", dest="self_test", action="store_false")
    args = ap.parse_args(argv)

    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8", errors="replace")

    if not os.path.isdir(args.app):
        log("错误：找不到 .app 目录：%s" % args.app)
        log("      先跑：bash packaging/macos/bundle.sh --no-sign --stage dist/staging/macos --out dist/release")
        return 2

    log("== 校验 macOS 应用包：%s" % args.app)
    checker = Checker(args.app, version=args.version, go=args.go)
    ok = checker.run_all()
    for cid, detail in checker.passed:
        log("  ✅ %s %s" % (cid, detail))
    for cid, detail in checker.failures:
        log("  ❌ %s %s" % (cid, detail))
    log()
    log("小结：%d 项通过，%d 项失败" % (len(checker.passed), len(checker.failures)))

    if ok and args.self_test:
        if not run_negative_controls(args.app, args.go):
            ok = False
            log()
            log("负向对照未全部报红：校验器可能已经失效")

    if not ok:
        log()
        log("结论：不通过")
        return 1
    log()
    log("结论：通过（结构/元数据层面；Finder 里的图标观感、双击启动、菜单栏仍需 macOS 真机，见《设计文档》§9.6）")
    return 0


if __name__ == "__main__":
    sys.exit(main())
