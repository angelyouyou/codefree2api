# -*- coding: utf-8 -*-
"""UC-SEC-04：在 Windows 上真建一次入站规则、逐项回读、再删干净。

为什么值得真建一次：关于防火墙的一句话最容易变成"文档里写了、实际跑不通"。
`New-NetFirewallRule` 的参数名、枚举取值、以及"普通用户会被拒绝"这三件事，只有真的
执行一次才知道。所以这里把二进制 `-print-firewall-command` 打印出来的**那一行原样执行**——
验证的不是"我心里想的命令"，而是"用户会复制的那一行"。

判据（缺一条都不算过）：

1. 打印的命令必须含限制性参数（`-RemoteAddress LocalSubnet`、`-Profile Private`），
   绝不允许出现对全部来源放行；
2. 建规则**之前**用 `Get-NetFirewallRule` 查不到同名规则（负向对照：证明后面的"查到了"
   不是残留）；
3. 执行后回读：Direction=Inbound、Action=Allow、Protocol=TCP、LocalPort 正确、
   RemoteAddress=LocalSubnet、Profile=Private；
4. 用 `Remove-NetFirewallRule` 删掉后**查不到**（负向对照：证明清理真的生效，
   不给 runner 留下污染）。

退出码：0 通过；1 失败；3 这台机器验不了（非 Windows、或没有管理员权限）。
"""
import argparse
import json
import os
import shutil
import subprocess
import sys

# 脚本位于 scripts/<子目录>/，公共模块 layout.py 仍在 scripts/：把上一级加入 sys.path。
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
DEFAULT_PORT = 7864


def run(cmd, timeout=120):
    """固定 UTF-8 解码并容错。

    pwsh 7 默认输出 UTF-8，而 `text=True` 会按 Windows 本地代码页(GBK)解码——中文错误信息
    直接抛 UnicodeDecodeError，把"本机没提权"误判成"功能失败"。宁可出现替换字符，也不要崩。
    """
    return subprocess.run(cmd, capture_output=True, text=True, encoding="utf-8",
                          errors="replace", timeout=timeout)


def powershell(script):
    """跑一段 PowerShell 并返回 (返回码, 输出)。优先 pwsh，退回系统 powershell。"""
    exe = shutil.which("pwsh") or shutil.which("powershell")
    if not exe:
        return 127, "未找到 powershell/pwsh"
    # 先统一控制台输出编码，避免不同 PowerShell 版本按本地代码页写字节。
    prefix = "$OutputEncoding=[Console]::OutputEncoding=[Text.Encoding]::UTF8;"
    proc = run([exe, "-NoProfile", "-NonInteractive", "-Command", prefix + script])
    return proc.returncode, (proc.stdout or "") + (proc.stderr or "")


def rule_snapshot(display_name):
    """回读规则的五项属性；不存在时返回 None（并把这当成"查不到"的正规表达）。"""
    script = (
        "$ErrorActionPreference='Stop';"
        "try {"
        "  $r = Get-NetFirewallRule -DisplayName '%s';"
        "  $p = $r | Get-NetFirewallPortFilter;"
        "  $a = $r | Get-NetFirewallAddressFilter;"
        "  [pscustomobject]@{"
        "    DisplayName = $r.DisplayName;"
        "    Direction = [string]$r.Direction;"
        "    Action = [string]$r.Action;"
        "    Enabled = [string]$r.Enabled;"
        "    Profile = [string]$r.Profile;"
        "    Protocol = [string]$p.Protocol;"
        "    LocalPort = ($p.LocalPort -join ',');"
        "    RemoteAddress = ($a.RemoteAddress -join ',')"
        "  } | ConvertTo-Json -Compress"
        "} catch { Write-Output '__MISSING__' }"
    ) % display_name.replace("'", "''")
    code, out = powershell(script)
    out = out.strip()
    if code != 0:
        return None, out
    if "__MISSING__" in out or not out.startswith("{"):
        return None, out
    return json.loads(out.splitlines()[-1]), out


def main():
    parser = argparse.ArgumentParser(description="UC-SEC-04 防火墙入站规则机器验证")
    parser.add_argument("--bin", help="网关产物路径（缺省 dist/bin/<本机平台> 下的产物）")
    parser.add_argument("--port", type=int, default=DEFAULT_PORT, help="监听端口")
    args = parser.parse_args()

    if os.name != "nt":
        print("本检查只在 Windows 上成立：其它平台的防火墙命令没有 netfilters 这种可回读的接口")
        return 3

    binary = args.bin or layout.host_bin()
    if not os.path.exists(binary):
        print("找不到产物：%s（先构建本机目标）" % binary)
        return 3

    proc = run([binary, "-print-firewall-command", "-listen-addr", "0.0.0.0:%d" % args.port])
    if proc.returncode != 0:
        print("取命令失败（exit=%d）：%s" % (proc.returncode, (proc.stderr or proc.stdout)[-400:]))
        return 1
    lines = [line.strip() for line in (proc.stdout or "").splitlines()]
    command = next((line for line in lines if line.startswith("New-NetFirewallRule")), "")
    if not command:
        print("输出里没有 New-NetFirewallRule 行：\n%s" % proc.stdout)
        return 1

    display_name = ""
    marker = '-DisplayName "'
    if marker in command:
        display_name = command.split(marker, 1)[1].split('"', 1)[0]
    if not display_name:
        print("命令里读不到 -DisplayName，无法回读校验：%s" % command)
        return 1
    print("待执行命令：%s" % command)

    checks = 0
    problems = []

    def check(ok, message):
        nonlocal checks
        checks += 1
        if not ok:
            problems.append(message)

    # 判据 1：限制性参数必须在，且不能出现"全放行"写法。
    check("-RemoteAddress LocalSubnet" in command, "命令缺少 -RemoteAddress LocalSubnet（会放开全部来源）")
    check("-Profile Private" in command, "命令缺少 -Profile Private（公用网络也会被放行）")
    check("-Protocol TCP" in command, "命令缺少 -Protocol TCP")
    check("-Direction Inbound" in command, "命令缺少 -Direction Inbound")
    check("-LocalPort %d" % args.port in command, "命令缺少 -LocalPort %d" % args.port)
    for bad in ("-RemoteAddress Any", "-Protocol Any", "-Profile Any"):
        check(bad not in command, "命令里出现了全放行写法 %s" % bad)

    # 判据 2：建之前必须查不到（负向对照，排除"上一次没删干净"造成的假通过）。
    before, raw_before = rule_snapshot(display_name)
    check(before is None, "建规则前已存在同名规则 %r（上次没清理？）：%s" % (display_name, raw_before))

    try:
        code, out = powershell(command)
        if code != 0:
            low = out.lower()
            if "access is denied" in low or "拒绝访问" in out or "administrator" in low or "elevation" in low:
                print("当前进程没有管理员权限，无法真建规则——这台机器验不了：%s" % out.strip()[-300:])
                return 3
            print("执行命令失败（exit=%d）：%s" % (code, out.strip()[-500:]))
            return 1

        # 判据 3：逐项回读。
        after, raw_after = rule_snapshot(display_name)
        if after is None:
            print("规则建完却查不到（%s），命令与回读口径不一致：%s" % (display_name, raw_after))
            return 1
        check(after.get("Direction") == "Inbound", "回读 Direction=%r，期望 Inbound" % after.get("Direction"))
        check(after.get("Action") == "Allow", "回读 Action=%r，期望 Allow" % after.get("Action"))
        check(after.get("Enabled") == "True", "回读 Enabled=%r，期望 True" % after.get("Enabled"))
        check(after.get("Protocol") == "TCP", "回读 Protocol=%r，期望 TCP" % after.get("Protocol"))
        check(str(after.get("LocalPort")) == str(args.port), "回读 LocalPort=%r，期望 %d" % (after.get("LocalPort"), args.port))
        check(after.get("RemoteAddress") == "LocalSubnet", "回读 RemoteAddress=%r，期望 LocalSubnet" % after.get("RemoteAddress"))
        check(after.get("Profile") == "Private", "回读 Profile=%r，期望 Private" % after.get("Profile"))
    finally:
        # 判据 4：不管前面成没成，都要删掉并确认删除生效。
        powershell("Remove-NetFirewallRule -DisplayName '%s' -ErrorAction SilentlyContinue" %
                   display_name.replace("'", "''"))
        leftover, raw_left = rule_snapshot(display_name)
        check(leftover is None, "删除后仍能查到规则 %r：%s" % (display_name, raw_left))

    if problems:
        print("✗ UC-SEC-04 未通过：")
        for item in problems:
            print("   · %s" % item)
        return 1
    print("✓ UC-SEC-04 通过：%d 项断言（真建规则 → 逐项回读 → 删干净，含 2 项负向对照）" % checks)
    return 0


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    raise SystemExit(main())
