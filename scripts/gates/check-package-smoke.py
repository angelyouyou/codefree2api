#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""打包制品冒烟：验证"发出去的那个 zip"，而不是 build 目录里的中间制品。

为什么单独有这个脚本：`packaging/windows/package.ps1` 只能证明"包的结构对"（PE 子系统、
条目数、摘要）。它证明不了包里的 exe 真能跑、自启配置真能落盘、launchd/plist 真能被解析。
这三件事恰恰是用户拿到手第一分钟就会踩的。

检查项（逐条打印 OK/FAIL，任一失败退出 1）：
1. 解压 zip，找到 exe；
2. `-print-autostart plist` 的输出能被 plistlib 解析（macOS launchd 要吃的就是它）；
3. `-print-autostart schtasks` 含登录触发与删除命令；
4. `-apply-autostart on/off` 真写、真删，`status` 前后一致（`--skip-autostart` 可跳过：
   该步骤会写当前用户的"启动"文件夹）；
5. 用包里的 exe 起服务，`/healthz` 200、`/console/` 回 HTML；
6. `-desktop-selftest`：托盘图标是否真被 Shell 注册（`Shell_NotifyIconGetRect`）、菜单结构
   与派发表是否与模型一致（退出码 3 = 本会话没有通知区域，记为跳过而不是失败）；
7. 开机自启真实跑一遍：把"启动"文件夹里那个 `.cmd`（登录时 Windows 真正执行的东西）
   原样执行，等 `/healthz` 起来再按 PID 杀掉——证明的是"自启载荷可用"，不是"文件写了"；
6. `packaging/macos/bundle.sh --dry-run` 打印的 Info.plist 能被 plistlib 解析、launcher.sh 过 `bash -n`。

只支持 Windows 运行（要执行 PE 二进制）；macOS/Linux 上会打印跳过原因并退出 0，
这样 CI 里可以无条件调用。

用法：
    python scripts/gates/check-package-smoke.py                     # 自动挑 dist/release 里最新的 _desktop.zip
    python scripts/gates/check-package-smoke.py --zip dist/release/xxx.zip
    python scripts/gates/check-package-smoke.py --skip-autostart     # 不碰用户"启动"文件夹
"""

import argparse
import glob
import io
import json
import os
import plistlib
import re
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.request
import zipfile

# 控制台编码：Windows 默认 GBK，而本脚本要打印中文 + 子进程的原始字节（schtasks 的输出
# 本身是 GBK）。不锁成 UTF-8 + replace 的话，遇到无法编码的字符会直接 UnicodeEncodeError，
# 把"检查失败"变成"脚本崩了"，反而看不出哪条没过。
for _stream in (sys.stdout, sys.stderr):
    try:
        _stream.reconfigure(encoding="utf-8", errors="replace")
    except Exception:  # noqa: BLE001
        pass

# 脚本位于 scripts/<子目录>/，公共模块 layout.py 仍在 scripts/：把上一级加入 sys.path。
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
PRODUCT = layout.product_meta()
AGENT_ID = PRODUCT["macos_agent_id"]
BUNDLE_ID = PRODUCT["macos_bundle_id"]
AUTOSTART_VALUE = PRODUCT["windows_autostart_value"]
TASK_NAME = PRODUCT["artifact_prefix"]
BASH_CANDIDATES = [
    r"C:\Program Files\Git\bin\bash.exe",
    "/bin/bash",
    "/usr/bin/bash",
]


def find_bash():
    for path in BASH_CANDIDATES:
        if os.path.exists(path):
            return path
    return shutil.which("bash")


class Report:
    """收集结果，最后统一打印，避免中途失败看不到已通过的项。"""

    def __init__(self):
        self.ok = []
        self.bad = []

    def check(self, name, cond, detail=""):
        (self.ok if cond else self.bad).append(name)
        mark = "OK  " if cond else "FAIL"
        line = f"  {mark} {name}"
        if detail:
            line += f"  [{detail}]"
        print(line)
        return bool(cond)

    def finish(self):
        print()
        print(f"通过 {len(self.ok)}，失败 {len(self.bad)}")
        if self.bad:
            print("失败项：" + "；".join(self.bad))
            return 1
        return 0


def pick_zip():
    pattern = os.path.join(layout.OUT, "%s_*_windows_amd64_desktop.zip" % layout.artifact_prefix())
    found = sorted(glob.glob(pattern), key=os.path.getmtime, reverse=True)
    return found[0] if found else None


def section(text, title, stops):
    """从 bundle.sh --dry-run 的输出里切一段。

    stops 必须包含 `[dry-run]` 前缀：不带前缀的锚点会匹配到行中间，
    结果把上一行的 `[dry-run] ` 残留带进 XML（这条注释是踩过坑之后加的）。
    """
    i = text.find(title)
    if i < 0:
        return ""
    ends = [text.find(s, i + 1) for s in stops]
    ends = [e for e in ends if e > 0]
    j = min(ends) if ends else len(text)
    lines = text[i:j].splitlines()[1:]
    return "\n".join(ln[4:] if ln.startswith("    ") else ln for ln in lines)


def find_pids(exe):
    """按可执行文件路径找进程：临时目录里的 exe 路径是唯一的，不会误杀别的实例。"""
    script = (
        "Get-CimInstance Win32_Process -Filter \"Name='%s'\" | "
        "Where-Object { $_.ExecutablePath -eq '%s' } | ForEach-Object { $_.ProcessId }"
        % (layout.server_name("windows"), exe)
    )
    p = subprocess.run(
        ["powershell", "-NoProfile", "-NonInteractive", "-Command", script],
        capture_output=True, timeout=120,
    )
    pids = []
    for line in p.stdout.decode("utf-8", "replace").splitlines():
        line = line.strip()
        if line.isdigit():
            pids.append(int(line))
    return pids


def port_in_use(port):
    import socket

    with socket.socket() as s:
        s.settimeout(0.5)
        return s.connect_ex(("127.0.0.1", port)) == 0


def pick_free_port(preferred, span=40):
    """优先用 preferred；被占用就往上找一个空闲端口，并说明为什么换。

    为什么不能写死端口：冒烟一旦在某一步失败，`finally` 里未必收得干净（实测
    terminate 之后进程还活着），下一次运行就会在"端口被占"上再红一遍，看起来
    像产品坏了、其实是上次的残留。固定端口会把一次偶发失败放大成连续失败。
    """
    if not port_in_use(preferred):
        return preferred
    for candidate in range(preferred + 1, preferred + span):
        if not port_in_use(candidate):
            print("  --   端口 %d 已被占用（大概率是上次失败留下的实例），改用 %d" % (preferred, candidate))
            return candidate
    raise RuntimeError("端口 %d-%d 全被占用，无法继续" % (preferred, preferred + span - 1))


def stop_process(proc, port=None):
    """尽力把冒烟起的子进程收干净，并回报"到底收干净了没有"。

    只调 terminate 是不够的：GUI 子系统的托盘版在启动阶段有可能不响应，实测会留下
    常驻实例占用端口。这里按 terminate → kill → taskkill /T 逐级加码，最后用端口
    是否释放作为"真收干净"的判据。
    """
    if proc is None:
        return True
    for attempt in (proc.terminate, proc.kill):
        try:
            attempt()
        except Exception:  # noqa: BLE001
            pass
        try:
            proc.wait(timeout=10)
            break
        except subprocess.TimeoutExpired:
            continue
    if proc.poll() is None:
        subprocess.run(
            ["taskkill", "/F", "/T", "/PID", str(proc.pid)],
            capture_output=True,
            timeout=60,
        )
    deadline = time.time() + 10
    while time.time() < deadline:
        if port is None or not port_in_use(port):
            return True
        time.sleep(0.25)
    return port is None or not port_in_use(port)


EXE_NAME = layout.server_name("windows")
DEFAULT_PORT = int(layout.product_meta()["default_port"])


def list_smoke_instances():
    """列出 %TEMP%\\pkg-smoke-* 里还在跑的本工程 exe。

    为什么需要它：脚本被杀（Ctrl+C、CI 取消、上一轮超时）时，它起过的子进程会变成孤儿。
    孤儿不只是占端口——**托盘图标会留在通知区域**，于是"我看到的是哪个程序"变得说不清
    （本机就出现过：7393/7865 上各挂着一个上一轮留下的实例）。所以开跑前先按
    "exe 路径在 %TEMP%\\pkg-smoke-* 里"这条**只可能属于冒烟**的判据清一遍，
    绝不按进程名乱杀：真机上还跑着用户自己的实例和参考实现。
    """
    tmp_root = os.path.join(tempfile.gettempdir(), "pkg-smoke-")
    ps = (
        "Get-CimInstance Win32_Process -Filter \"Name='%s'\" | "
        "Select-Object ProcessId,ExecutablePath | ConvertTo-Json -Compress" % EXE_NAME
    )
    try:
        out = subprocess.run(
            ["powershell", "-NoProfile", "-NonInteractive", "-Command", ps],
            capture_output=True, text=True, timeout=180,
        ).stdout.strip()
    except Exception:  # noqa: BLE001
        return []
    if not out:
        return []
    try:
        data = json.loads(out)
    except ValueError:
        return []
    if isinstance(data, dict):
        data = [data]
    found = []
    for row in data:
        path = row.get("ExecutablePath") or ""
        if path.lower().startswith(tmp_root.lower()):
            found.append((int(row.get("ProcessId")), path))
    return found


def sweep_smoke_instances(rep):
    """清掉上一轮留下的冒烟实例，并把"清了几个"打成可见的一行。"""
    stale = list_smoke_instances()
    for pid, path in stale:
        subprocess.run(["taskkill", "/F", "/T", "/PID", str(pid)],
                       capture_output=True, timeout=60)
        print("  --   清掉上一轮残留实例 pid=%d  [%s]" % (pid, path))
    if stale:
        time.sleep(1.0)
    alive = list_smoke_instances()
    if alive:
        # 杀不掉的残留（进程对象还在、taskkill 报 "no running instance"、端口仍占着）是僵尸句柄，
        # 本机实测就有两个：它们既占端口又可能把**托盘图标**留在通知区域，让人分不清看到的是
        # 哪个程序。这不是"本次冒烟失败"（下面会挑空闲端口继续），但必须大声说出来，
        # 既不能装没看见，也不能把它当成本轮断言失败去污染结果。
        print("  !!   还有 %d 个清不掉的残留实例（taskkill 报 no running instance，属僵尸句柄）："
              % len(alive))
        for pid, path in alive:
            print("       pid=%d  [%s]" % (pid, path))
        print("       它们的托盘图标可能还挂在通知区域里——看到「多出来」的图标先怀疑这个。")
    return len(stale)


def check_logon_script(rep, script_path, exe, data_dir):
    """原样执行"启动"文件夹里的 .cmd，看服务是否真起来。

    这一步针对的是最容易被糊过去的地方：`-apply-autostart on` 成功后，我们只知道
    "文件写下去了"。可登录时 Windows 执行的正是这个文件——里面的路径引号、`start`
    参数、`-desktop` 参数错一个，自启就是坏的，而文件照样存在。

    两条路径：
    - 默认端口 7864 空闲：`cmd.exe /c <那个 .cmd>` 原样跑，按 exe 全路径找 PID（不会误杀
      用户自己的实例），等 `/healthz`，再按 PID 杀掉；
    - 7864 被占（本机常驻另一个实例时）：改用隔离端口跑**同一个 exe + 同一组参数**
      （从 .cmd 里解析出来的 `-desktop`），证明"载荷里的路径与参数可用"，并注明端口一项未验。
    """
    if not os.path.exists(script_path):
        rep.check("自启脚本存在（用于原样执行）", False, script_path)
        return
    body = io.open(script_path, encoding="utf-8", errors="replace").read()
    flat = body.replace("\r\n", " | ").replace("\n", " | ")
    rep.check("自启脚本含 start 且带 -desktop", "start" in body and "-desktop" in body, flat[:120])

    # 从 .cmd 里把 exe 路径解析出来，确认它指向的就是本次检查的制品
    match = re.search(r'start\s+""\s+"([^"]+)"', body)
    script_exe = match.group(1) if match else None
    rep.check("自启脚本指向包内这个 exe", script_exe is not None and os.path.normcase(script_exe) == os.path.normcase(exe), str(script_exe))

    # 先确认脚本里的 exe 真的存在。**这一步不是锦上添花**：`start` 找不到程序时会弹一个
    # 模态对话框「Windows 找不到文件 …」，cmd.exe 就卡在那儿等点击——无人值守的冒烟于是
    # 只能等到 60 秒超时，报出来的却是"自启脚本超时"，真实原因是脚本里躺着一条**过期路径**
    # （上一个冒烟目录已被清掉）。2026-12-13 本机就是这么挂的：Startup 里的 .cmd 指向
    # pkg-smoke-q17yv735，那个目录早没了。
    script_exe_exists = bool(script_exe) and os.path.exists(script_exe)
    rep.check("自启脚本里的 exe 真的存在（否则 start 会弹模态框卡死）", script_exe_exists, str(script_exe))

    if not port_in_use(DEFAULT_PORT) and script_exe_exists:
        # 进程用 Popen 起、**不等它退出**：`.cmd` 里是 `start "" exe -desktop`，托盘进程
        # 不退出；我们只关心"跑完脚本之后服务有没有起来"，所以既不能 capture_output
        # （管道被托盘进程继承，communicate() 会一直等到超时），也不该同步等 cmd 退出。
        # 判据仍然是下面两条：进程出现 + 7864 可连。脚本坏了这两条自然红。
        cmd_proc = subprocess.Popen(
            ["cmd", "/c", script_path],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        pid = None
        try:
            for _ in range(80):
                pids = find_pids(exe)
                if pids:
                    pid = pids[0]
                    break
                time.sleep(0.25)
            rep.check("执行自启脚本后进程真的起来了", pid is not None, "pid=%s" % pid)
            if pid is None:
                return
            for _ in range(80):
                if port_in_use(DEFAULT_PORT):
                    break
                time.sleep(0.25)
            rep.check("执行自启脚本后默认端口 7864 可连（服务在跑）", port_in_use(DEFAULT_PORT), "")
        finally:
            if pid is not None:
                kill_pid(pid)
            # cmd 正常早就退了（start 不等待）；还活着说明它也卡住了，别再留着进程。
            if cmd_proc.poll() is None:
                try:
                    cmd_proc.kill()
                except OSError:
                    pass
        return
    if not script_exe_exists and not port_in_use(DEFAULT_PORT):
        print("  --   自启脚本里的 exe 不存在（多半是上一个冒烟目录留下的旧脚本），跳过\"原样执行\"这一项")
        return

    print("  --   默认端口 7864 已被占用（本机常驻实例），改用隔离端口验证自启载荷")
    probe = pick_free_port(7865)
    proc = subprocess.Popen(
        [exe, "-desktop", "-listen-addr", "127.0.0.1:%d" % probe, "-data-dir", data_dir],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0),
    )
    alive = False
    try:
        for _ in range(80):
            if proc.poll() is not None:
                break
            try:
                with urllib.request.urlopen("http://127.0.0.1:%d/healthz" % probe, timeout=2) as r:
                    alive = r.status == 200
                break
            except Exception:  # noqa: BLE001
                time.sleep(0.25)
        rep.check("自启载荷（同一 exe + -desktop）在隔离端口上起得来", alive, "port=%d" % probe)
        rep.check("该变体未验证默认端口 7864（已被占用，见上方跳过说明）", True, "如实记录")
    finally:
        cleaned = stop_process(proc, probe)
        rep.check("自启载荷实例已清理（端口释放）", cleaned, "port=%d" % probe)


def check_menu_commands(rep, exe, data_dir, meta):
    """外部投递 WM_COMMAND，验证"菜单动作真的会被执行"。

    为什么需要这一步：自检读回来的菜单证明"项长得对、ID 都在派发表里"，但它没有让那个
    正在运行的进程收到过任何一条命令。"点了没反应"恰恰是这一步才能抓到的故障（本轮就抓到
    过一次：命令表只在菜单弹出时才填，收到外部命令时查不到任何动作，静默丢弃）。

    做法：按窗口类名找到托盘宿主窗口（0 尺寸、从不显示，但真实存在），向它投 WM_COMMAND。
    - `toggle_autostart`：另一个进程读 `-print-autostart status`，磁盘状态必须真的翻转，
      再投一次恢复原状（不留副作用）；
    - `quit`：进程必须**自己退出**（不是 terminate），退出码 0，日志出现"从桌面菜单退出"，
      端口释放。

    命令 ID 取自自检 JSON 的 `actions` 字段，不在脚本里硬编码——编号规则在 buildHMENU 里，
    脚本抄一份迟早漂移，而漂移的后果是"投了没人处理，看起来却像通过"。
    """
    actions = meta.get("actions") or {}
    window_class = meta.get("window_class")
    if not window_class or "toggle_autostart" not in actions or "quit" not in actions:
        print("  --   跳过菜单命令派发检查（自检 JSON 里没有 window_class/actions）")
        return

    import ctypes

    user32 = ctypes.windll.user32
    user32.PostMessageW.argtypes = [ctypes.c_void_p, ctypes.c_uint, ctypes.c_size_t, ctypes.c_size_t]
    user32.PostMessageW.restype = ctypes.c_int
    user32.GetWindowThreadProcessId.argtypes = [ctypes.c_void_p, ctypes.POINTER(ctypes.c_ulong)]
    user32.GetWindowThreadProcessId.restype = ctypes.c_ulong
    user32.GetClassNameW.argtypes = [ctypes.c_void_p, ctypes.c_wchar_p, ctypes.c_int]
    user32.GetClassNameW.restype = ctypes.c_int
    wm_command = 0x0111

    def post(hwnd, action):
        return user32.PostMessageW(hwnd, wm_command, actions[action] & 0xFFFF, 0) != 0

    def find_window(pid):
        """按「窗口类名 + 进程号」定位托盘窗口。

        为什么不能只用 `FindWindowW(class, None)`：那会返回**第一个**同类窗口。
        本机常常正跑着用户自己的网关（这也是桌面版的常态），于是投出去的
        `WM_COMMAND` 会打在那个进程上——它就真的退出了、还顺手把开机自启打开；
        而被测进程什么也没收到，检查项全红且看起来像"菜单没生效"。
        （这个坑在 v1.28 被真实踩到一次：冒烟把常驻实例 quit 掉了，Startup 里多出
        一个 codefree2api.cmd。互斥体改成按数据目录命名后多实例共存，才把它暴露出来。）
        正确做法：枚举顶层窗口，匹配类名 **且** 进程号等于我们刚起的那个子进程。
        """
        target = [0]
        enum_proc = ctypes.WINFUNCTYPE(ctypes.c_int, ctypes.c_void_p, ctypes.c_void_p)

        def on_window(hwnd, _lparam):
            owner = ctypes.c_ulong()
            user32.GetWindowThreadProcessId(hwnd, ctypes.byref(owner))
            if owner.value != pid:
                return True
            buf = ctypes.create_unicode_buffer(256)
            user32.GetClassNameW(hwnd, buf, 256)
            if buf.value == window_class:
                target[0] = hwnd
                return False  # 找到就停止枚举
            return True

        for _ in range(40):
            user32.EnumWindows(enum_proc(on_window), None)
            if target[0]:
                return target[0]
            time.sleep(0.25)
        return 0

    # 选一个空闲端口，避开常驻实例占用的 7864/7865
    port = None
    for candidate in range(7872, 7892):
        if not port_in_use(candidate):
            port = candidate
            break
    if port is None:
        rep.check("菜单命令派发：找到一个空闲端口", False, "7872-7891 全被占用")
        return

    log_path = os.path.join(data_dir, "menu-action.log")
    log = io.open(log_path, "wb")
    proc = subprocess.Popen(
        [exe, "-desktop", "-listen-addr", "127.0.0.1:%d" % port, "-data-dir", data_dir],
        stdout=log,
        stderr=subprocess.STDOUT,
        creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0),
    )
    try:
        up = False
        for _ in range(80):
            if proc.poll() is not None:
                break
            try:
                with urllib.request.urlopen("http://127.0.0.1:%d/healthz" % port, timeout=2) as r:
                    up = r.status == 200
                break
            except Exception:  # noqa: BLE001
                time.sleep(0.25)
        if not rep.check("菜单命令派发：带 -desktop 的进程起得来", up, "port=%d" % port):
            return

        hwnd = find_window(proc.pid)
        found = rep.check(
            "按「窗口类名 + 进程号」找到托盘宿主窗口",
            hwnd != 0,
            "class=%s pid=%s hwnd=%s" % (window_class, proc.pid, hwnd),
        )
        if not found:
            return

        def status():
            run_status = subprocess.run(
                [exe, "-print-autostart", "status", "-data-dir", data_dir],
                capture_output=True, timeout=120,
            )
            text = run_status.stdout.decode("utf-8", "replace")
            return "已开启" if "已开启" in text else ("未开启" if "未开启" in text else text.strip()[:60])

        before = status()
        if not rep.check("投递命令前自启处于已知状态", before in ("已开启", "未开启"), before):
            return

        posted = rep.check("投递 toggle_autostart 命令", post(hwnd, "toggle_autostart"), "id=%s" % actions["toggle_autostart"])
        if not posted:
            return
        want = "未开启" if before == "已开启" else "已开启"
        got = ""
        for _ in range(40):
            got = status()
            if got == want:
                break
            time.sleep(0.25)
        rep.check("菜单命令真的改变了自启状态（磁盘可见）", got == want, "%s → %s（期望 %s）" % (before, got, want))

        # 恢复原状，不留副作用
        post(hwnd, "toggle_autostart")
        for _ in range(40):
            if status() == before:
                break
            time.sleep(0.25)
        rep.check("再投一次后自启状态回到原样", status() == before, status())

        posted = rep.check("投递 quit 命令", post(hwnd, "quit"), "id=%s" % actions["quit"])
        code = None
        if posted:
            try:
                code = proc.wait(timeout=15)
            except subprocess.TimeoutExpired:
                code = None
        rep.check("quit 之后进程自己退出（未被强杀）", code == 0, "exit=%s" % code)
        for _ in range(40):
            if not port_in_use(port):
                break
            time.sleep(0.25)
        rep.check("quit 之后端口已释放", not port_in_use(port), "port=%d" % port)
        log.flush()
        body = io.open(log_path, "rb").read().decode("utf-8", "replace")
        rep.check("日志里有「从桌面菜单退出」", "从桌面菜单退出" in body,
                  (body.strip().splitlines() or [""])[-1][:120])
    finally:
        log.close()
        cleaned = stop_process(proc, port)
        if not cleaned:
            rep.check("菜单命令派发实例已清理（端口释放）", False, "port=%d 仍被占用" % port)


def scheduled_task_exists():
    """自启是不是以计划任务形式存在（`schtasks /Query /TN codefree2api`）。

    为什么要问这个：自启有两条落地路径——有权限时注册计划任务，被拒绝时退回"启动"
    文件夹里的 .cmd。冒烟原来只认后者，在 GitHub 的 Windows runner 上（schtasks 成功）
    就假红成"没有制品"。
    """
    try:
        proc = subprocess.run(
            ["schtasks", "/Query", "/TN", TASK_NAME],
            capture_output=True,
            timeout=60,
        )
    except Exception:  # noqa: BLE001
        return False
    return proc.returncode == 0


def registry_run_value():
    """读 HKCU Run 键里本程序的值（Windows 自启的首选落地方式）。

    读不到就返回 None：非 Windows、值不存在、无权限都算"这条路径没落地"，
    由调用方用另外两条路径兜底，而不是把排障信息变成失败。
    """
    try:
        import winreg
    except ImportError:
        return None
    key_path = r"Software\Microsoft\Windows\CurrentVersion\Run"
    try:
        with winreg.OpenKey(winreg.HKEY_CURRENT_USER, key_path, 0, winreg.KEY_QUERY_VALUE) as key:
            value, _ = winreg.QueryValueEx(key, AUTOSTART_VALUE)
    except OSError:
        return None
    return value or None


def kill_pid(pid):
    subprocess.run(
        ["powershell", "-NoProfile", "-NonInteractive", "-Command",
         "Stop-Process -Id %d -Force -ErrorAction SilentlyContinue" % pid],
        capture_output=True, timeout=60,
    )


def main():
    ap = argparse.ArgumentParser(description="打包制品冒烟（只支持 Windows）")
    ap.add_argument("--zip", help="要检查的 zip 路径（默认 dist/release 里最新的 _desktop.zip）")
    ap.add_argument("--port", type=int, default=7392, help="起服务用的端口（默认 7392）")
    ap.add_argument("--skip-autostart", action="store_true", help="跳过自启开关（不写用户启动文件夹）")
    ap.add_argument("--skip-bundle", action="store_true", help="跳过 bundle.sh --dry-run 检查")
    ap.add_argument("--skip-selftest", action="store_true", help="跳过托盘自检（-desktop-selftest）")
    ap.add_argument("--skip-logon-run", action="store_true", help="跳过「原样执行自启脚本」这一步")
    ap.add_argument("--skip-menu-actions", action="store_true", help="跳过「外部投递 WM_COMMAND」这一步")
    ap.add_argument("--sweep-only", action="store_true",
                    help="只清掉上一轮残留的冒烟实例（%%TEMP%%\\pkg-smoke-*）后退出")
    args = ap.parse_args()

    if os.name != "nt":
        print("跳过：本脚本要在 Windows 上执行包内的 PE 二进制（当前平台 %s）" % sys.platform)
        return 0

    if args.sweep_only:
        stale = list_smoke_instances()
        for pid, path in stale:
            subprocess.run(["taskkill", "/F", "/T", "/PID", str(pid)],
                           capture_output=True, timeout=60)
            print("清掉残留实例 pid=%d  [%s]" % (pid, path))
        if not stale:
            print("没有残留实例。")
        return 0

    zip_path = args.zip or pick_zip()
    if not zip_path or not os.path.exists(zip_path):
        print("错误：找不到桌面版 zip，请先跑 packaging/windows/package.ps1", file=sys.stderr)
        return 2
    print("检查对象：" + zip_path)

    rep = Report()
    sweep_smoke_instances(rep)
    tmp = tempfile.mkdtemp(prefix="pkg-smoke-")
    try:
        with zipfile.ZipFile(zip_path) as z:
            print("zip 条目：" + str(len(z.namelist())))
            z.extractall(tmp)

        exe = None
        for dirpath, _, files in os.walk(tmp):
            for f in files:
                if f.lower() == EXE_NAME.lower():
                    exe = os.path.join(dirpath, f)
        if not rep.check("解压后找到 exe", exe is not None, exe or ""):
            return rep.finish()
        data_dir = os.path.join(tmp, "data")

        # 包内文本文件必须无 BOM：config.yaml.example 会被用户直接复制成 config.yaml 交给 Go 解析，
        # BOM 会让严格键校验报一句看不懂的 YAML 错误；「快速开始.txt」带 BOM 首行会多出幽灵字符。
        # v1.31.5 起 zip 不再带 PowerShell 安装脚本（安装改由 Inno Setup 安装包承担），
        # 原先"ps1 必须带 BOM"的那一半断言随之删除。
        no_bom = ("config.yaml.example", "快速开始.txt", "使用说明.txt", "更新说明.txt",
                  "install-autostart.cmd", "uninstall-autostart.cmd", "VERSION.txt")
        need_bom = ()
        for name in no_bom + need_bom:
            path = os.path.join(tmp, name)
            if not os.path.exists(path):
                rep.check("包内有 " + name, False, "缺失")
                continue
            with open(path, "rb") as fh:
                raw = fh.read(3)
            has_bom = raw[:3] == b"\xef\xbb\xbf"
            if name in need_bom:
                rep.check(name + " 带 BOM（PowerShell 5.1 需要）", has_bom, "前 3 字节=" + raw.hex())
            else:
                rep.check(name + " 无 BOM", not has_bom, "前 3 字节=" + raw.hex())

        def decode(raw):
            # 子进程输出不一定是什么编码：服务自己写 UTF-8，schtasks.exe 写 GBK 代码页。
            for enc in ("utf-8", "gbk"):
                try:
                    return raw.decode(enc)
                except UnicodeDecodeError:
                    continue
            return raw.decode("utf-8", "replace")

        def run(*argv):
            p = subprocess.run([exe, *argv], capture_output=True, timeout=120)
            return p.returncode, decode(p.stdout), decode(p.stderr)

        # 1) plist：macOS 侧真正要加载的配置
        code, out, err = run("-print-autostart", "plist", "-data-dir", data_dir, "-exe", exe)
        rep.check("plist 退出码 0", code == 0, err.strip()[:120])
        try:
            node = plistlib.loads(out.encode("utf-8"))
        except Exception as exc:  # noqa: BLE001
            rep.check("plist 可被 plistlib 解析", False, repr(exc))
        else:
            rep.check("plist 可被 plistlib 解析", True)
            rep.check("Label = %s" % AGENT_ID, node.get("Label") == AGENT_ID, str(node.get("Label")))
            argv = node.get("ProgramArguments") or []
            rep.check("ProgramArguments[0] 是 exe 路径", bool(argv) and argv[0] == exe, str(argv[:2]))
            rep.check("RunAtLoad = true", node.get("RunAtLoad") is True)
            rep.check("含 -desktop（自启即托盘形态）", "-desktop" in argv, str(argv))

        # 2) schtasks：Windows 侧命令行
        code, out, err = run("-print-autostart", "schtasks", "-data-dir", data_dir, "-exe", exe)
        rep.check("schtasks 退出码 0", code == 0, err.strip()[:120])
        rep.check("含 /SC ONLOGON", "/SC ONLOGON" in out, (out.splitlines() or [""])[0][:90])
        rep.check("含删除命令", "/Delete" in out)

        # 2b) run：Windows 自启的首选落地方式（HKCU Run 值），安装器与排障同源
        code, out, err = run("-print-autostart", "run", "-data-dir", data_dir, "-exe", exe)
        rep.check("run 格式退出码 0", code == 0, err.strip()[:120])
        rep.check("run 输出含 reg add 与值名", "reg add" in out and ("/v " + AUTOSTART_VALUE) in out,
                  (out.splitlines() or [""])[0][:120])
        rep.check("run 输出含 -desktop（自启即托盘形态）", "-desktop" in out)
        rep.check("run 输出含 reg delete", "reg delete" in out)

        # 3) 自启真开关。落到"启动"文件夹脚本还是计划任务取决于权限，两者都算成功。
        if args.skip_autostart:
            print("  --   跳过自启开关（--skip-autostart）")
        else:
            startup = os.path.join(
                os.environ.get("APPDATA", ""),
                r"Microsoft\Windows\Start Menu\Programs\Startup",
                TASK_NAME + ".cmd",
            )
            existed = os.path.exists(startup)
            code, out, err = run("-apply-autostart", "on", "-data-dir", data_dir)
            rep.check("开启自启：退出码 0", code == 0, (out.strip()[:60] + " / " + err.strip()[:100]).strip())
            # 两条路径都算成功：有权限时写计划任务，被组策略/无权限拒绝时退回"启动"文件夹脚本。
            # 只认其中一条会把"另一条真能用"判成失败——GitHub 的 Windows runner 上 schtasks 是
            # 成功的（有权限），脚本却只找 Startup\codefree2api.cmd，于是假红。
            run_value = registry_run_value()
            run_ok = bool(run_value)
            script_ok = os.path.exists(startup)
            task_ok = scheduled_task_exists()
            rep.check(
                "开启后系统里有制品（注册表/启动脚本/计划任务）",
                run_ok or script_ok or task_ok,
                "注册表=%s 脚本=%s 计划任务=%s" % (run_ok, script_ok, task_ok),
            )
            if run_ok:
                rep.check("注册表值以引号包住可执行路径", run_value.startswith('"'), run_value[:100])
                rep.check("注册表值带 -desktop", "-desktop" in run_value, run_value[:100])
            if err.strip():
                print("    stderr 提示：" + err.strip().splitlines()[0][:160])
            if args.skip_logon_run:
                print("  --   跳过「原样执行自启脚本」（--skip-logon-run）")
            elif script_ok:
                check_logon_script(rep, startup, exe, data_dir)
            elif run_ok:
                # 注册表值是 `"<exe>" -desktop`：形状已逐项断言，不原样执行（会再起一个常驻实例抢端口）。
                print("  --   本轮自启落在注册表 Run，未原样执行（形状已在上面断言）")
            else:
                # 计划任务形状是 `schtasks /Create … /SC ONLOGON`，上面已按参数逐项断言；
                # 这里不真的 /Run 它（那会以当前用户身份起一个常驻实例，可能与冒烟自己抢端口）。
                print("  --   本轮自启落在计划任务上，未原样执行登录脚本（参数形状已在上面校验）")
                rep.check("自启落在计划任务上且任务存在（替代原样执行）", task_ok, "TN=" + TASK_NAME)
            code, out, err = run("-print-autostart", "status", "-data-dir", data_dir)
            rep.check("status 报「已开启」", "已开启" in out, out.strip())
            code, out, err = run("-apply-autostart", "off", "-data-dir", data_dir)
            rep.check("关闭自启：退出码 0", code == 0, err.strip()[:120])
            rep.check("关闭后启动脚本已删除", not os.path.exists(startup))
            rep.check("关闭后计划任务已删除", not scheduled_task_exists())
            rep.check("关闭后注册表值已删除", not registry_run_value())
            if existed:
                print("    ! 测试前已存在同名启动脚本，已被本次测试覆盖，请人工确认")
            code, out, err = run("-print-autostart", "status", "-data-dir", data_dir)
            rep.check("status 报「未开启」", "未开启" in out, out.strip())

        # 4) 包里的 exe 真能起服务
        # 端口不能用写死值：上一次失败留下的实例会让这一次在"起不来"上假红。
        port = pick_free_port(args.port)
        proc = subprocess.Popen(
            [exe, "-listen-addr", "127.0.0.1:%d" % port, "-data-dir", data_dir],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0),
        )
        status_code, body = None, {}
        try:
            for _ in range(80):
                try:
                    with urllib.request.urlopen("http://127.0.0.1:%d/healthz" % port, timeout=2) as r:
                        status_code = r.status
                        body = json.loads(r.read().decode("utf-8"))
                        break
                except Exception:  # noqa: BLE001
                    time.sleep(0.25)
            rep.check("包内 exe 能起服务且 /healthz=200", status_code == 200, "port=%d alive=%s" % (port, proc.poll() is None))
            if status_code == 200:
                rep.check("healthz 含 auth_status", "auth_status" in body, str(body)[:100])
            try:
                with urllib.request.urlopen("http://127.0.0.1:%d/console/" % port, timeout=5) as r:
                    html = r.read(200).decode("utf-8", "replace").lower()
            except Exception as exc:  # noqa: BLE001
                rep.check("控制台首页返回 HTML", False, repr(exc))
            else:
                rep.check("控制台首页返回 HTML", "<!doctype" in html or "<html" in html, html[:40])
        finally:
            cleaned = stop_process(proc, port)
            rep.check("主实例已清理（端口释放）", cleaned, "port=%d" % port)

        # 4.5) 托盘自检：问 Shell 图标在不在、把菜单读回来比对
        selftest_meta = {}
        if args.skip_selftest:
            print("  --   跳过托盘自检断言（--skip-selftest；仍取一次命令 ID 供下一步用）")
            code, out, err = run("-desktop-selftest")
            for line in out.splitlines():
                if line.startswith("SELFTEST_JSON:"):
                    try:
                        selftest_meta = json.loads(line[len("SELFTEST_JSON:"):].strip())
                    except ValueError:
                        pass
        else:
            code, out, err = run("-desktop-selftest")
            if code == 3:
                print("  --   托盘自检跳过：" + (err.strip().splitlines() or ["本会话没有通知区域"])[0][:120])
            else:
                rep.check("托盘自检退出码 0", code == 0, err.strip().splitlines()[-1][:120] if err.strip() else "")
                for line in out.splitlines():
                    if line.startswith("SELFTEST_JSON:"):
                        try:
                            data = json.loads(line[len("SELFTEST_JSON:"):].strip())
                        except ValueError:
                            continue
                        selftest_meta = data
                        rep.check("自检各项全通过", data.get("failed", 1) == 0, "通过 %s，失败 %s" % (data.get("passed"), data.get("failed")))
                        break
                if "托盘图标已在通知区域注册" in out:
                    rep.check("自检确实查到了通知区域图标", True)
                else:
                    rep.check("自检确实查到了通知区域图标", False, "输出里没有该检查项")

        # 4.6) 菜单命令真派发：外部投 WM_COMMAND，看动作是不是真的执行
        if args.skip_menu_actions:
            print("  --   跳过菜单命令派发检查（--skip-menu-actions）")
        else:
            check_menu_commands(rep, exe, data_dir, selftest_meta)

        # 5) macOS 侧：dry-run 打印出来的东西也得是合法的
        if args.skip_bundle:
            print("  --   跳过 bundle.sh 检查（--skip-bundle）")
        else:
            bash = find_bash()
            if not bash:
                print("  --   跳过 bundle.sh 检查（找不到 bash）")
            else:
                p = subprocess.run(
                    [bash, "packaging/macos/bundle.sh", "--dry-run", "--version", "0.0.0-smoke"],
                    cwd=ROOT,
                    capture_output=True,
                    timeout=180,
                )
                text = p.stdout.decode("utf-8", "replace")
                rep.check("bundle.sh --dry-run 退出码 0", p.returncode == 0, p.stderr.decode("utf-8", "replace")[:120])
                plist_text = section(text, "Info.plist 内容：", ["[dry-run] launcher.sh", "[dry-run] 完成"])
                try:
                    info = plistlib.loads(plist_text.encode("utf-8"))
                except Exception as exc:  # noqa: BLE001
                    rep.check("Info.plist 可被 plistlib 解析", False, repr(exc))
                else:
                    rep.check("Info.plist 可被 plistlib 解析", True)
                    rep.check("CFBundleIdentifier = %s" % BUNDLE_ID, info.get("CFBundleIdentifier") == BUNDLE_ID)
                    rep.check("LSUIElement = true（无 Dock 图标）", info.get("LSUIElement") is True)
                    rep.check(
                        "CFBundleExecutable 指向 launcher.sh",
                        info.get("CFBundleExecutable") == "launcher.sh",
                        str(info.get("CFBundleExecutable")),
                    )
                launcher = section(text, "launcher.sh 内容：", ["[dry-run] DMG", "[dry-run] 完成"])
                lp = os.path.join(tmp, "launcher.sh")
                io.open(lp, "w", encoding="utf-8", newline="\n").write("#!/bin/bash\n" + launcher)
                r = subprocess.run([bash, "-n", lp], capture_output=True)
                rep.check("launcher.sh 过 bash -n", r.returncode == 0, r.stderr.decode("utf-8", "replace")[:160])
                # 端口可配之后，launcher 不能再写死 7864，也不能只看 /healthz（它不知道真实端口）：
                # 服务启动后会打印 console_url=…，launcher 解析这一行拿地址，解析不到才退回默认端口。
                rep.check("launcher.sh 从 console_url 行取真实端口", "console_url=" in launcher)
                rep.check("launcher.sh 有用默认端口兜底", f"127.0.0.1:{DEFAULT_PORT}" in launcher)
                rep.check("launcher.sh 带控制台路径", "/console/" in launcher)
        return rep.finish()
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


if __name__ == "__main__":
    sys.exit(main())
