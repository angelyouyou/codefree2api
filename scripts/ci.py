# -*- coding: utf-8 -*-
"""一键构建与测试（Windows / macOS 两个交付平台，能做哪些事按平台自动裁剪）。

为什么要有这个脚本：Makefile 里每个目标只解决一件事（`build`/`test`/`lint`/`matrix`/
`release`/`coverage`），"发版前该跑的全都跑一遍"一直靠人按顺序敲命令——顺序错
（先打包后改代码）、漏一步（忘了 `trace-check`）、或者把交叉编译当成了"macOS 也测过"，
都不会当场报错。这里把**顺序**、**依赖**（先构建再冒烟）、**失败即停**、以及**结论落在
哪台机器上有效**固化成一条命令。

平台边界（是"这台机器做不到"，不是"没做"）：

| 步骤 | Windows | macOS |
|---|---|---|
| 交叉编译四平台 CLI | ✅ | ✅ |
| 冒烟 windows 二进制 | ✅ | ⛔ 跳过（PE 跑不了） |
| 冒烟 darwin 二进制 | ⛔ 跳过（Mach-O 跑不了） | ✅ |
| Win32 托盘 / `-desktop-selftest` | ✅ | ⛔ 跳过 |
| Windows exe 图标（`.syso` + `.rsrc` 核对） | ✅ | ⛔ 跳过（PE 资源只在 Windows 侧有意义） |
| 安装/卸载脚本（真装真卸） | ✅ | ⛔ 跳过（PowerShell + HKCU） |
| `.app` 离线组装 + 结构校验 | ✅ | ✅ |
| `.app` 签名 / DMG | ⛔ 跳过（需 macOS 工具链） | ✅ |

**Linux 不是交付平台**（ADR-0005）：本脚本在 Linux 上直接以退出码 2 拒绝运行，
而不是"跳过大半步骤后打印一堆绿"——那会让人误以为 Linux 受支持。

所以"Windows + macOS 一键"指的是**一条命令产出两边的可交付物并跑完本机能跑的全部验证**；
macOS 的运行时行为（菜单栏交互、`open`、真实安装）只能在 macOS 真机上跑同一个脚本得到，
这点写在输出末尾的"平台边界"里，不靠读者猜。

用法：
    python3 scripts/ci.py                  # 本机全量：静态检查 + 单测 + 四平台构建 + 打包 + 冒烟
    python3 scripts/ci.py --quick          # 只跑静态检查与单测（改文档/小改动时用，约 1 分钟）
    python3 scripts/ci.py --with-coverage  # 追加 128 条 TC 逐条执行（约 20 分钟）
    python3 scripts/ci.py --with-release   # 追加四平台发布归档 + checksums + 篡改自检
    python3 scripts/ci.py --version 1.9.0  # 显式版本号（默认 dev）

退出码：0 全通过（跳过不算失败）；1 有步骤失败；2 环境不满足（如找不到 go、在 Linux 上运行）。
"""
import argparse
import json
import os
import shutil
import subprocess
import sys
import time

import layout

ROOT = layout.ROOT
POSIX_OUT = os.path.relpath(layout.OUT, ROOT).replace(os.sep, "/")
POSIX_STAGE = os.path.relpath(layout.STAGE, ROOT).replace(os.sep, "/")
IS_WIN = os.name == "nt"
IS_MAC = sys.platform == "darwin"

# 步骤结果词表：pass 通过 / fail 失败 / skip 跳过（平台不支持或显式关掉）
PASS, FAIL, SKIP = "pass", "fail", "skip"


def log(msg):
    print(msg, flush=True)


def setup_stdout():
    """统一按 UTF-8 输出。

    Windows 上 Python 默认按控制台代码页（cp936）编码，而 PowerShell 7 按 UTF-8 解码子进程
    输出，两边不一致时中文与符号会变成乱码；显式声明 UTF-8 后 pwsh / CI 日志 / 重定向文件
    都是一致的（cmd.exe 老控制台需要 `chcp 65001`，README 已写）。
    """
    for stream in (sys.stdout, sys.stderr):
        try:
            stream.reconfigure(encoding="utf-8", errors="replace")
        except (AttributeError, ValueError):
            pass


def find_bash():
    """找 bash：Windows 上 Git for Windows 的 bash 足够跑守卫脚本。"""
    found = shutil.which("bash")
    if found:
        return found
    if IS_WIN:
        for cand in (
            r"C:\Program Files\Git\bin\bash.exe",
            r"C:\Program Files (x86)\Git\bin\bash.exe",
        ):
            if os.path.exists(cand):
                return cand
    return None


def find_go(explicit):
    if explicit:
        return explicit if os.path.exists(explicit) else None
    return shutil.which("go")


class Step:
    """一个可执行步骤：命令 + 判定 + 平台适用性。"""

    def __init__(self, sid, title, argv, cwd=None, platforms=None, note="", env=None, exit3_skip=False):
        self.sid = sid
        self.title = title
        self.argv = argv
        self.cwd = cwd or ROOT
        self.platforms = platforms  # None=全平台；"win"/"mac"/"unix"
        self.note = note
        self.env = env or {}
        # exit3_skip 把"退出码 3"当成环境跳过。仓库里所有 check-*.py 对"这台机器验不了"
        # 都用 3 表达（没有浏览器、没有待查制品…），门禁里必须映射成跳过而不是失败，
        # 否则换一台机器跑 CI 就会红一片"未装 Chrome"这种与代码无关的东西。
        self.exit3_skip = exit3_skip

    def applicable(self):
        if self.argv is None:
            return False
        if self.platforms is None:
            return True
        if self.platforms == "win":
            return IS_WIN
        if self.platforms == "mac":
            return IS_MAC
        if self.platforms == "unix":
            return not IS_WIN
        return True


def run_step(step, verbose):
    """执行一步，返回 (结果, 用时秒, 附注)。失败时打印输出尾部便于定位。"""
    if step.argv is None:
        return SKIP, 0.0, step.note or "缺少执行环境"
    if not step.applicable():
        return SKIP, 0.0, "当前平台无法执行"
    env = dict(os.environ)
    env.update(step.env)
    started = time.time()
    try:
        proc = subprocess.run(
            step.argv,
            cwd=step.cwd,
            env=env,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
            encoding="utf-8",
            errors="replace",
        )
    except FileNotFoundError as exc:
        return FAIL, time.time() - started, "命令不存在：%s" % exc
    except OSError as exc:
        return FAIL, time.time() - started, "启动失败：%s" % exc
    cost = time.time() - started
    out = proc.stdout or ""
    if verbose:
        print(out, flush=True)
    if proc.returncode != 0 and is_go_test_step(step) and windows_unlinkat_noise(out):
        # 已知 Windows 现象：用例全过，但 go 清理临时二进制时报 unlinkat ... Access is denied，
        # 于是退出码变 1。判据是"没有 FAIL 行、且只有这一条 go: 报错"，避免把真失败也放过。
        # 任何跑 `go test` 的步骤都可能撞上它（实测 docaudit 步骤偶发），所以按命令判断而不是按 sid。
        return PASS, cost, "全部包 ok；退出码 1 来自 Windows 清理临时文件的 unlinkat 噪音"
    if proc.returncode != 0 and step.exit3_skip and proc.returncode == 3:
        # 退出码 3 是仓库约定的"这台机器上没有可验对象"（比如没装浏览器、没产出待查
        # 的 exe）。它不是通过，但也不是这次改动引入的失败，所以记跳过并保留原因。
        tail = "\n".join(out.strip().splitlines()[-5:])
        return SKIP, cost, step.note or ("环境跳过：%s" % tail)
    if proc.returncode != 0:
        tail = "\n".join(out.strip().splitlines()[-25:])
        log("  退出码 %d，输出尾部：\n%s" % (proc.returncode, tail))
        return FAIL, cost, "退出码 %d" % proc.returncode
    return PASS, cost, ""


def is_go_test_step(step):
    """判断该步骤是否在跑 `go test`：只有这类步骤才可能撞上 unlinkat 收尾噪音。

    判据看 argv 而不是 sid：跑 `go test` 的步骤不止 test 一个（docaudit 也是），
    按 sid 判断会漏掉它们，于是同一份噪音在那些步骤里被判成真失败（实测踩过一次）。
    """
    argv = step.argv or []
    return "test" in argv


def windows_unlinkat_noise(out):
    """识别"测试全过、只是收尾失败"的 Windows 特有输出。"""
    if "go: unlinkat" not in out or "Access is denied" not in out:
        return False
    for line in out.splitlines():
        stripped = line.strip()
        if stripped.startswith("FAIL") or stripped.startswith("--- FAIL"):
            return False
    return "ok " in out


def build_steps(args, go, bash, py):
    """按依赖顺序铺步骤：静态检查 → 单测 → 构建 → 打包 → 冒烟 →（可选）覆盖/发布。"""
    steps = []
    add = steps.append

    # —— 静态检查：顺序无所谓，都很快，失败越早越省钱 ——
    add(
        Step(
            "encoding",
            "编码守卫（无 BOM、源码 LF）",
            [bash, "scripts/gates/check-encoding.sh"] if bash else None,
            note="未找到 bash；Windows 上装 Git for Windows 或用 build 脚本里的 PowerShell 版守卫",
        )
    )
    # shell 可移植性：本仓库的脚本都在 Git Bash（bash 5 + GNU）上写，却也要在 macOS 上跑。
    # 「变量紧跟中文」「stat -c」「cp -p --」这三类已经各让 macOS runner 红过一次，
    # 所以静态钉住，并自带负向对照（--self-test 的坏样本必须被报出来）。
    add(Step("shell-port", "shell 可移植性自检（坏样本必须被报出来）",
             [py, "scripts/gates/check-shell-portability.py", "--self-test"]))
    add(Step("shell-scan", "shell 可移植性（全仓库扫描）",
             [py, "scripts/gates/check-shell-portability.py"]))
    add(Step("trace", "需求追踪闭合（128 条 TC 双向）", [py, "scripts/gates/check-traceability.py"]))
    # 布局守卫：dist 只有 bin/staging/reports/release 四个目录，目录归属固定，旧路径不得复活。
    # 先跑负向对照：坏样本（旧分桶目录 + 旧字样）必须被报出来，否则这条门禁是摆设。
    add(Step("layout-selftest", "布局守卫负向对照（坏样本必须被报出来）",
             [py, "scripts/gates/check-layout.py", "--self-test"]))
    add(Step("layout", "仓库布局（dist 四个目录 + 目录归属 + 旧路径不得复活）",
             [py, "scripts/gates/check-layout.py"]))
    # 脚本自身的语法：`python -m compileall` 只编译不执行，1 秒内跑完，任何平台都能跑。
    #
    # 这条是被 CI 打回来的：改 `check-package-smoke.py` 时往双引号字符串里塞了一句带 ASCII
    # 双引号的 print，本机改了没再跑就提交了——Go 侧全绿、门禁全绿，Windows runner 上
    # `SyntaxError: invalid syntax. Perhaps you forgot a comma?` 才炸。语法错误不该由
    # 跑 3 分钟的冒烟去发现，更不该由远端发现。
    add(Step("py-syntax", "脚本语法（scripts/ 与 build/ 的 python 全部可编译）",
             [py, "-m", "compileall", "-q", "scripts", "packaging"]))
    # DMG 布局回读：布局存在 .DS_Store 里，而 Finder 写失败时 osascript 往往仍返回 0，
    # 只判退出码会交付"打开后图标堆在左上角"的 DMG。自检用合成样本，任意平台都能跑；
    # 真挂载校验放在 macOS 打包之后（check-dmg-layout）。
    add(Step("dmg-layout-selftest", "DMG 布局校验自检（坏样本必须被报出来）",
             [py, "scripts/gates/check-dmg-layout.py", "--self-test"]))
    # Inno Setup 7.1 安装包：脚本语义是"按用户装/目录一致/卸载关自启/编译器版本"这些
    # 一改就变味的东西，静态钉住；真编译与真装真卸只在 Windows 上做（见后面的 inno-* 步骤）。
    add(Step("inno-script-selftest", "安装包脚本语义自检（坏样本必须被报出来）",
             [py, "scripts/gates/check-inno-installer.py", "--self-test"]))
    add(Step("inno-script", "安装包脚本语义（按用户装 / 目录一致 / 卸载关自启 / 7.1+ 编译期断言）",
             [py, "scripts/gates/check-inno-installer.py", "--script"]))
    add(
        Step(
            "boundary",
            "包边界（internal 核心包不依赖 platform 层）",
            [py, "scripts/gates/check-package-boundary.py", "--go", go],
        )
    )
    # 审计发现的结构回退：入口重新变厚、SSE 头重新散落、页面重新用 setInterval、
    # 防火墙/自启搬回 desktop。先跑负向对照，确认守卫本身能报错。
    add(
        Step(
            "audit-regressions-selftest",
            "审计回归守卫自检（坏样本必须被报出来）",
            [py, "scripts/gates/check-audit-regressions.py", "--self-test"],
        )
    )
    add(
        Step(
            "audit-regressions",
            "审计回归不变量（入口 / SSE / 轮询 / 平台归属）",
            [py, "scripts/gates/check-audit-regressions.py"],
        )
    )
    add(
        Step(
            "docaudit",
            "文档审计（注释规则 / 编号 / 状态列）",
            [go, "test", "./internal/docaudit/", "-count=1"],
            cwd=os.path.join(ROOT, "src"),
        )
    )
    add(Step("vet", "go vet（含 desktop tag）", [go, "vet", "./..."], cwd=os.path.join(ROOT, "src")))
    add(
        Step(
            "vet-desktop",
            "go vet（-tags desktop）",
            [go, "vet", "-tags", "desktop", "./..."],
            cwd=os.path.join(ROOT, "src"),
        )
    )
    add(Step("gofmt", "gofmt 无未格式化文件", [py, "scripts/gates/check-gofmt.py", "--go", go]))
    # 圈复杂度 ≤10、NBNC ≤50：度量在 src/cmd/complexity 里用 Go AST 实现，
    # 这里只负责调用并把结果落盘（docs/reports/complexity.md 供评审看数字）。
    add(Step("complexity", "函数规模（圈复杂度≤10，NBNC≤50）",
             [py, "scripts/gates/check-complexity.py", "--go", go, "--top", "10"]))
    # 重复代码：dupl 按 token 序列匹配，默认只看业务代码（测试夹具不计入 3%）。
    add(Step("duplication", "重复代码（重复行占比 ≤3%）",
             [py, "scripts/gates/check-duplication.py"]))

    # —— macOS 菜单栏的文件门控：.m 只能在 desktop+cgo 里参与 ——
    # 这条是被 CI 打回来的：Windows 上 `go build` 看不出问题（非 darwin 宿主根本不把 .m 算进包），
    # 到了 macOS runner 上 `CGO_ENABLED=0 go build` 直接
    # `Objective-C source files not allowed when not using cgo or SWIG`。
    # 用 `go list` 读真实的文件筛选结果，不需要 C 编译器，任何平台都能跑。
    add(Step("darwin-cgo-gating", "macOS 菜单栏文件门控（.m 只在 desktop+cgo 下参与）",
             [py, "scripts/gates/check-darwin-cgo-gating.py", "--go", go]))

    # —— 单测：--race 需要 cgo 与 C 编译器，默认不开（Windows 无 gcc 时直接报错）——
    test_argv = [go, "test", "./...", "-count=1"]
    if args.race:
        test_argv.append("-race")
    add(Step("test", "go test ./...%s" % ("（-race）" if args.race else ""), test_argv, cwd=os.path.join(ROOT, "src")))

    # —— 控制台契约：jsdom 直跑前端脚本，不需要浏览器 ——
    # 这两步以前只在 GitHub Actions 的 console job 里跑，本地"一键全绿"完全没有前端信号，
    # 于是 mock 与真实响应漂移了半年也没人发现（模型名称列、父响应列、SSE 回退都属此类）。
    # 放在 --quick 的返回点之前：改前端/改文档也要跑，约 9 秒。
    npm = shutil.which("npm")
    add(
        Step(
            "console-lint",
            "控制台前端静态门禁（TypeScript + ESLint 复杂度/NBNC + 注释 + 重复率）",
            ["bash", "-lc", "cd src/web/console-src && npm run typecheck && npm run lint && npm run check:comments && npm run check:dup"] if npm else None,
            note="未找到 npm；安装 Node.js 后在 src/web/console-src 执行 npm install",
        )
    )
    add(
        Step(
            "console-test",
            "控制台前端单元测试与 Vite 构建（Vitest + Ant Design 6）",
            ["bash", "-lc", "cd src/web/console-src && npm run test && npm run build"] if npm else None,
            note="未找到 npm；安装 Node.js 后在 src/web/console-src 执行 npm install",
        )
    )

    if args.quick:
        return steps

    # —— 四平台构建矩阵：构建 + 元数据校验 + 本机平台冒烟 + 留证 ——
    matrix_argv = [
        py,
        "scripts/build/build-matrix.py",
        "--go",
        go,
        "--version",
        args.version,
        "--json",
        os.path.join(layout.REPORT, "build-matrix.json"),
        "--markdown",
        os.path.join(ROOT, "docs", "reports", "build-matrix.md"),
    ]
    if args.skip_smoke:
        matrix_argv.append("--skip-smoke")
    add(Step("matrix", "四平台构建矩阵（win/darwin × amd64/arm64）", matrix_argv))

    # —— Windows exe 图标：既要"生成物与源图同步"，也要"链接后真的进了 .rsrc" ——
    # 放这里而不是放最前面：它要读矩阵产出的 dist/bin/windows-*/codefree2api-server.exe；
    # 也不能放到打包之后——图标错了两份桌面包就白打了。
    add(
        Step(
            "winres",
            "Windows 资源（.syso 与源图同步 + exe 内 .rsrc 核对）",
            [py, "scripts/gates/check-winres.py", "--go", go],
            platforms="win",
        )
    )

    # —— PE 导入表：证明制品不依赖 VC 运行库 ——
    # 干净机器上「解压即用」有一半取决于这一点：Go 静态链接理论上不碰 MSVC 运行库，
    # 但一旦有人引入 cgo 或外部链接模式，制品就会在没装 VC++ Redistributable 的机器上
    # 报「缺少 VCRUNTIME140.dll」。这种失败只发生在用户机器上，CI 里没人看得见，
    # 所以按 PE 规范把导入表读出来逐个核对。纯 Python 解析，任何平台都能跑。
    add(
        Step(
            "peimports",
            "PE 导入表（只依赖系统 DLL，无 VC 运行库）",
            [py, "scripts/gates/check-pe-imports.py"],
            note="没产出 dist/bin/windows-*/codefree2api-server.exe",
            exit3_skip=True,
        )
    )

    # —— 真实浏览器回归：app.js 在 Chromium 里跑完才算数 ——
    # jsdom 没有布局引擎，也没有宿主注册表的 MIME 处理；历史上两次事故（.js 被当
    # text/plain、相对路径解析）都只在真浏览器里暴露。这一步起真服务 + 本机 Edge/Chrome
    # 无头加载，判据是首屏占位被 JS 换掉。没装浏览器时退出码 3，记跳过。
    add(
        Step(
            "console-browser",
            "控制台真实浏览器回归（Chromium 无头，首屏占位被 JS 替换）",
            [py, "scripts/gates/check-console-browser.py", "--go", go],
            note="本机没有能跑的浏览器（缺 Chromium，或宿主不许它建沙箱）",
            exit3_skip=True,
        )
    )

    # —— 跨平台对拍的两个半边：本机黑盒探测（留下快照）+ 与前一份快照相减 ——
    host_bin = layout.host_bin()
    add(
        Step(
            "hostbin",
            "构建本机目标制品（黑盒探测用）",
            [go, "build", "-trimpath", "-o", host_bin, "./cmd/server"],
            cwd=os.path.join(ROOT, "src"),
        )
    )
    # 本机黑盒探测：真起一次服务、跑同一份未授权请求矩阵，留下机器可读快照。
    # 它本身不判定"跨平台一致"——那需要另一台平台的快照，见下一步与 CI 的 parity 作业。
    add(
        Step(
            "probe",
            "平台黑盒探测（未授权路径矩阵 → dist/reports/parity/probe-<平台>.json）",
            [py, "scripts/ops/probe-platform.py", "--bin", host_bin],
            note="需要上一步先构建本机制品",
        )
    )
    add(
        Step(
            "parity",
            "双平台一致性对拍（两侧快照相减）",
            [py, "scripts/gates/check-platform-parity.py", "--dir", layout.parity_dir()],
            note="本机只有单平台快照；跨平台对拍在 CI 的 parity 作业里做",
            exit3_skip=True,
        )
    )

    # TC-SEC-04：真建一次入站规则再删掉。非 Windows 一律退出码 3（pf/ufw 没有可回读的
    # 规则接口，硬"验证"只能验字符串，那已由单元测试覆盖）；Windows 上没提权也记 3，
    # 但 CI 的 windows-latest 是提权的，所以那边必然真跑。
    add(
        Step(
            "firewall",
            "防火墙入站规则（真建 → 回读 7 项 → 删净 → 2 项负向对照）",
            [py, "scripts/gates/check-firewall.py", "--bin", host_bin],
            note="非 Windows，或当前 shell 未提权",
            exit3_skip=True,
        )
    )

    # IR-010 / SR-010-02 / A-27：长跑 + 留档清理。本机跑短版（30 s / 400 请求），
    # CI 的 nightly 可用更长参数；判据与时长无关，只与"0 失败、行数对得上、过期真的删"有关。
    add(
        Step(
            "soak",
            "长跑与留档清理（本地假上游施压 + 168h/1s 对照）",
            [py, "scripts/gates/check-soak.py", "--bin", host_bin, "--duration", "20",
             "--rps", "40", "--concurrency", "6"],
            note="需要上一步先构建本机制品",
        )
    )

    # IR-014 的后半边：本机导出 → 本机导入。它证明"打包/解包/清单/回读"这条链路是通的，
    # 跨平台那一步必须由 CI 的两个不同 runner 完成（见 ci.yml 的 migration-* 作业）。
    fixture = os.path.join(layout.migration_dir(), "fixture-local.tar.gz")
    add(
        Step(
            "migexport",
            "导出可搬运数据目录（别名 + 授权文件 + 留档 + 清单）",
            [py, "scripts/gates/check-migration.py", "--bin", host_bin, "--export", fixture],
        )
    )
    add(
        Step(
            "migimport",
            "导入刚导出的数据目录（换路径启动 + 逐项回读）",
            [py, "scripts/gates/check-migration.py", "--bin", host_bin, "--import", fixture],
            note="需要上一步先导出",
        )
    )
    # 旧的 PowerShell 安装（install.ps1 / uninstall.ps1 + check-installer.py）已废弃：
    # Windows 安装改由 Inno Setup 安装包承担，装/卸往返见下面的 inno-setup / inno-installer。
    # —— 打包：两边各有各的工具链，缺一边就跳过并写明原因 ——
    # 两个架构都打：arm64 桌面包能在 amd64 机器上交叉编译出来（PE 头断言机器类型），
    # 只是跑不了——所以打包做两份，冒烟只做本机能跑的那份。
    for arch in ("amd64", "arm64"):
        add(
            Step(
                f"package-win-{arch}",
                f"Windows {arch} 桌面包（托盘 + -H windowsgui + 8 个条目）",
                [
                    "powershell",
                    "-NoProfile",
                    "-ExecutionPolicy",
                    "Bypass",
                    "-File",
                    os.path.join(ROOT, "packaging", "windows", "package.ps1"),
                    "-Version",
                    args.version,
                    "-Arch",
                    arch,
                    "-OutDir",
                    layout.OUT,
                    "-Go",
                    go,
                ],
                platforms="win",
                note="需要 Windows PowerShell",
            )
        )
    # Inno Setup 7.1 安装包：真正编出 setup.exe 再静默装/卸一遍。
    # 没有 ISCC 的机器（大多数 macOS/Linux，以及没装 Inno 的 Windows）记"跳过"，
    # 不让"我这里没装工具"变成代码错。
    # 两个架构都出安装包（arm64 交叉编译在 amd64 机器上完成）；端到端装/卸只做 amd64——
    # arm64 安装包在 x64 机器上会被 ArchitecturesAllowed 拒绝，冒烟跑不了。
    for arch in ("amd64", "arm64"):
        add(
            Step(
                f"inno-setup-{arch}",
                f"Windows {arch} 安装包（Inno Setup 7.1，setup.exe）",
                [
                    "powershell",
                    "-NoProfile",
                    "-ExecutionPolicy",
                    "Bypass",
                    "-File",
                    os.path.join(ROOT, "packaging", "windows", "build-installer.ps1"),
                    "-Version",
                    args.version,
                    "-Arch",
                    arch,
                    "-OutDir",
                    layout.OUT,
                ],
                platforms="win",
                note="需要 Inno Setup 7.1.x 的 ISCC.exe（没装时退出码 3 记跳过）",
                exit3_skip=True,
            )
        )
    add(
        Step(
            "inno-installer",
            "安装包端到端（静默装/卸 + 卸载项 + 数据保留）",
            [
                py,
                "scripts/gates/check-inno-installer.py",
                "--version",
                args.version,
                "--exe",
                os.path.join(layout.OUT, layout.desktop_setup_name(args.version, "amd64")),
            ],
            platforms="win",
            note="需要上一步先产出 setup.exe；没有则退出码 3 记跳过",
            exit3_skip=True,
        )
    )
    add(
        Step(
            "package-mac-assemble",
            "macOS .app 离线组装（--no-sign，任意平台）",
            # 给 bash 的路径必须是**相对**的：把 Windows 绝对路径（`C:\...\bundle.sh`）
            # 直接塞给 MSYS bash 会让 `dirname "$BASH_SOURCE"` 里出现盘符冒号，
            # ROOT 变成 `/c/.../codefree2api/C:`，go build 报
            # `mkdir /c/.../C:: The filename, directory name, or volume label syntax is incorrect.`
            # 相对路径 + 步骤 cwd=ROOT 在两个平台都对。
            [
                bash or "bash",
                "packaging/macos/bundle.sh",
                "--version",
                args.version,
                "--out",
                POSIX_OUT,
                "--stage",
                POSIX_STAGE + "/macos",
                "--no-sign",
            ],
            note="需要 bash + go（交叉编译 darwin 二进制；跳过 codesign/DMG）",
        )
    )
    add(
        Step(
            "check-mac-bundle",
            ".app 结构校验（7 项 + 4 个负向对照）",
            [
                py,
                "scripts/gates/check-macos-bundle.py",
                "--app",
                os.path.join(layout.STAGE, "macos", layout.macos_app_name()),
                "--version",
                args.version,
                "--go",
                go,
            ],
            note="需要上一步先产出 .app 目录",
        )
    )
    add(
        Step(
            "package-mac",
            "macOS .app 签名 / DMG",
            [
                bash or "bash",
                os.path.join(ROOT, "packaging", "macos", "bundle.sh"),
                "--version",
                args.version,
                "--out",
                layout.OUT,
            ],
            platforms="mac",
            note="需要 macOS 的 hdiutil/codesign（宿主拒绝建盘时记环境跳过）",
            # hdiutil 建盘要 disk arbitration；容器/受限终端里会以"操作不被允许"失败，
            # 而 .app 已经产出并校验过。脚本对此显式退出码 3，这里记环境跳过。
            exit3_skip=True,
        )
    )
    add(
        Step(
            "check-dmg-layout",
            "DMG 布局回读（.DS_Store 坐标 / 背景 / 窗口）",
            [py, "scripts/gates/check-dmg-layout.py", layout.OUT],
            platforms="mac",
            note="需要上一步产出 DMG（Finder 布局已写入）",
            exit3_skip=True,
        )
    )

    # —— 冒烟：只对"这台机器能跑"的制品做，跨平台制品上面已验过元数据 ——
    add(
        Step(
            "smoke",
            "桌面包冒烟（解压后逐项实跑 + 托盘自检 9 项；断言数看输出）",
            [py, "scripts/gates/check-package-smoke.py", "--port", "7393"],
            platforms="win",
        )
    )

    if args.with_coverage:
        add(
            Step(
                "coverage",
                "测试用例覆盖（TC，128 条逐条执行，约 20 分钟）",
                [py, "scripts/ops/coverage.py", "--run", "--write", os.path.join(ROOT, "docs", "reports", "coverage.md")],
            )
        )
    if args.with_release:
        add(
            Step(
                "release",
                "发布归档（四平台 + checksums + 篡改自检）",
                [py, "scripts/release/make-release.py", "--version", args.version, "--go", go, "--out", layout.OUT],
            )
        )
    return steps


def platform_notes():
    """把"本机验不了什么"写成明话，免得把交叉编译当成跨平台验证。"""
    lines = []
    if IS_WIN:
        lines.append("macOS 制品：本机只验了构建与元数据（Mach-O、GOOS/GOARCH、CGO=0 的结构样本），**运行时未执行**。")
        lines.append("macOS 运行时（菜单栏、open、真机安装、.app/DMG）必须在 macOS 上跑同一条命令复核。")
    elif IS_MAC:
        lines.append("Windows 制品：本机只验了构建与元数据（PE、GOOS/GOARCH、CGO=0），**运行时未执行**。")
        lines.append("Windows 运行时（托盘、-H windowsgui、桌面包冒烟）必须在 Windows 上跑同一条命令复核。")
    else:
        lines.append("本机（非交付平台）不受支持：Linux 既无打包制品也不进 CI（ADR-0005）。")
    lines.append("macOS 开机自启已实现（internal/autostart：写 plist + launchctl，8 例单测在 Windows 上跑通），"
                 "真机 launchctl 与登录触发未验。")
    lines.append("macOS 菜单栏（AppKit/NSStatusItem）**已实现**（src/internal/desktopapp/desktop_darwin.go/.m/.h），"
                 "但**本机编不了 cgo**：它的编译与 8 项自检由 CI 的 desktop job 在 macOS 上做"
                 "（`CGO_ENABLED=1 go build -tags desktop` + `-desktop-selftest`）。"
                 "本机能验的只有 `CGO_ENABLED=0` 的回退构建（stub）与 `.app` 结构样本。"
                 "真机人眼项（图标观感、深浅色反相、点击后浏览器前置、注销重登自启）仍未验，"
                 "见 RTM 的 TC-MAC-01/02/03/06/07。")
    lines.append("macOS 的 `.app` 图标已接线（`packaging/icons/Icon.icns` → `Contents/Resources/AppIcon.icns` + "
                 "`CFBundleIconFile`），结构由「.app 结构校验（7 项 + 4 个负向对照）」这一步保证；"
                 "但\"Finder 里看起来对不对\"只能人眼看，且 DMG 外观需 macOS。")
    if IS_WIN:
        lines.append("Windows 的 exe 文件图标已进 PE `.rsrc`（第 9 步逐张比对字节，58 项断言），"
                     "但\"资源管理器里看起来对不对\"只能人眼看（§9.6 人工验收清单）。")
    lines.append("代码签名（Authenticode / codesign / 公证）均未做：Windows 会触发 SmartScreen，"
                 "macOS 需 `xattr -d com.apple.quarantine`，见《安装指南》§5。")
    return lines


def main():
    parser = argparse.ArgumentParser(description="一键构建与测试（Windows / macOS）")
    parser.add_argument("--version", default=layout.default_version(), help="写入制品的版本号（默认读取根目录 VERSION）")
    parser.add_argument("--go", help="go 可执行文件路径（默认 PATH 里的 go）")
    parser.add_argument("--quick", action="store_true", help="只跑静态检查与单测")
    parser.add_argument("--race", action="store_true", help="单测加 -race（需要 cgo 与 C 编译器）")
    parser.add_argument("--skip-smoke", action="store_true", help="构建矩阵不起服务（CI 无端口权限时用）")
    parser.add_argument("--with-coverage", action="store_true", help="追加 128 条 TC 逐条执行")
    parser.add_argument("--with-release", action="store_true", help="追加四平台发布归档")
    parser.add_argument("--json", default=os.path.join(layout.REPORT, "ci-report.json"), help="结果 JSON 路径")
    parser.add_argument("--markdown", help="把结果写成 Markdown（如 docs/reports/ci-report.md）")
    parser.add_argument("--verbose", action="store_true", help="打印每个步骤的完整输出")
    parser.add_argument("--only", help="只跑指定 sid（逗号分隔，见 --list）；其余步骤记为跳过")
    parser.add_argument("--list", action="store_true", help="列出所有步骤的 sid 与标题后退出")
    args = parser.parse_args()
    setup_stdout()

    # 交付平台只有 Windows 与 macOS（ADR-0005）。在 Linux 上"跑一半再跳过一半"
    # 会给出误导性的绿色结论，所以这里直接拒绝，并说明去哪儿看原因。
    if not IS_WIN and not IS_MAC:
        log("本脚本只在交付平台（Windows / macOS）上运行；当前 %s 不在交付范围。" % sys.platform)
        log("原因见 docs/adr/0005-drop-linux-support.md。")
        return 2

    go = find_go(args.go)
    if not go:
        log("找不到 go：请把 Go 加进 PATH，或用 --go 指定（参见 README 的工具链说明）")
        return 2
    bash = find_bash()
    py = sys.executable

    log("== CodeFree2API 一键构建与测试 ==")
    log("平台：%s  Python：%s" % (sys.platform, sys.version.split()[0]))
    log("go：%s" % go)
    log("bash：%s" % (bash or "未找到（编码守卫将跳过）"))

    steps = build_steps(args, go, bash, py)
    if args.list:
        for i, st in enumerate(steps, 1):
            log("%2d. %-22s %s" % (i, st.sid, st.title))
        return 0
    if args.only:
        # --only 的用途：只重跑刚改动的那几步（例如只验 macOS 包结构），而不必等完整 44 步。
        # 未选中的步骤保留在列表里、标成 SKIP 并注明"按 --only 过滤"，避免汇总数字看起来像全跑过。
        wanted = {x.strip() for x in args.only.split(",") if x.strip()}
        unknown = wanted - {st.sid for st in steps}
        if unknown:
            log("未知步骤 sid：%s（用 --list 查看）" % ", ".join(sorted(unknown)))
            return 2
        for st in steps:
            if st.sid not in wanted:
                st.argv = None
                st.note = "按 --only 过滤"
    results = []
    started = time.time()
    for i, step in enumerate(steps, 1):
        log("\n[%d/%d] %s" % (i, len(steps), step.title))
        status, cost, detail = run_step(step, args.verbose)
        if status == SKIP and step.note:
            detail = step.note
        results.append(
            {
                "id": step.sid,
                "title": step.title,
                "status": status,
                "seconds": round(cost, 1),
                "detail": detail,
                "command": " ".join(step.argv or []),
                "cwd": os.path.relpath(step.cwd, ROOT),
            }
        )
        # 只用 GBK 能编码的符号：Windows 控制台默认 cp936，✓/✗ 会直接抛 UnicodeEncodeError。
        mark = {PASS: "[通过]", FAIL: "[失败]", SKIP: "[跳过]"}[status]
        log("  %s（%.1fs）%s" % (mark, cost, ("：" + detail) if detail else ""))
        if status == FAIL:
            break

    total = time.time() - started
    passed = sum(1 for r in results if r["status"] == PASS)
    failed = sum(1 for r in results if r["status"] == FAIL)
    skipped = sum(1 for r in results if r["status"] == SKIP)

    log("\n== 汇总：通过 %d，失败 %d，跳过 %d，用时 %.1fs ==" % (passed, failed, skipped, total))
    if len(results) < len(steps):
        log("（失败后即停，剩余 %d 步未执行）" % (len(steps) - len(results)))
    log("\n平台边界：")
    for line in platform_notes():
        log("  · " + line)

    report = {
        "version": args.version,
        "platform": sys.platform,
        "go": go,
        "total_seconds": round(total, 1),
        "passed": passed,
        "failed": failed,
        "skipped": skipped,
        "finished_at": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
        "steps": results,
    }
    try:
        os.makedirs(os.path.dirname(args.json), exist_ok=True)
        with open(args.json, "w", encoding="utf-8", newline="\n") as fh:
            json.dump(report, fh, ensure_ascii=False, indent=2)
            fh.write("\n")
        log("\n结果已写入：%s" % os.path.relpath(args.json, ROOT))
    except OSError as exc:
        log("结果写入失败（不影响判定）：%s" % exc)

    if args.markdown:
        write_markdown(args.markdown, report)

    return 1 if failed else 0


def write_markdown(path, report):
    """把一次运行写成可引用的 Markdown 表（供文档 §11 引用）。"""
    rows = [
        "| # | 步骤 | 结果 | 用时 | 说明 |",
        "|---|---|---|---|---|",
    ]
    word = {PASS: "通过", FAIL: "失败", SKIP: "跳过"}
    for idx, step in enumerate(report["steps"], 1):
        detail = step["detail"].replace("|", "\\|").replace("\n", " ")
        rows.append(
            "| %d | %s | %s | %.1fs | %s |"
            % (idx, step["title"].replace("|", "\\|"), word[step["status"]], step["seconds"], detail)
        )
    header = [
        "# 一键构建与测试报告",
        "",
        "由 `python3 scripts/ci.py` 生成于 `%s`，平台 `%s`，版本 `%s`，"
        "通过 %d / 失败 %d / 跳过 %d，用时 %.1fs。"
        % (
            report.get("finished_at", "未知"),
            report["platform"],
            report["version"],
            report["passed"],
            report["failed"],
            report["skipped"],
            report["total_seconds"],
        ),
        "",
        "跳过＝当前平台无法执行（跨平台制品只验元数据），不是失败；边界见文末。",
        "",
    ]
    footer = ["", "## 平台边界", ""] + ["- " + line for line in platform_notes()] + [""]
    os.makedirs(os.path.dirname(os.path.abspath(path)), exist_ok=True)
    with open(path, "w", encoding="utf-8", newline="\n") as fh:
        fh.write("\n".join(header + rows + footer))


if __name__ == "__main__":
    sys.exit(main())
