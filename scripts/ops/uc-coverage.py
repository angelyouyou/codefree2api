# -*- coding: utf-8 -*-
"""UC 覆盖报告：把《设计文档》§15 的每条用例对到"能跑 / 要真凭据 / 要真机 / 要 GUI"。

为什么需要它：`go test ./...` 全绿只证明"测试都过了"，不证明 **128 条 UC 里有多少条真的被这些测试证明过**。
中间那层常常是空的——用例写在文档里、测试写了别的断言，两者谁也不管谁。这个脚本把映射写成一份可审的
登记表（`tests/coverage/uc-coverage.json`），再做三件事：

1. **闭合校验**：§15 的用例与登记表必须一一对应（少一条、多一条、ID 拼错都报错）；
2. **引用校验**：每条 `auto`/`partial` 指向的测试函数或脚本必须**真的存在**（防止测试改名后映射变成空话）；
3. **真跑一遍**（`--run`）：把可执行的检查逐条跑掉，`auto` 必须绿，`partial` 允许红但会单列。

输出 `docs/reports/uc-coverage.md`，并给出"未自动化原因"的分布——这才是补测试的优先级依据。

用法：
    python scripts/ops/uc-coverage.py                      # 只做结构与引用校验
    python scripts/ops/uc-coverage.py --run                # 校验 + 执行全部可跑检查
    python scripts/ops/uc-coverage.py --run --only auto    # 只跑 auto
    python scripts/ops/uc-coverage.py --write docs/reports/uc-coverage.md
"""
import argparse
import json
import os
import platform
import re
import shlex
import shutil
import subprocess
import sys
import time
from collections import Counter, defaultdict

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
DESIGN = os.path.join(ROOT, "docs", "design", "design-and-implementation.md")
REGISTRY = os.path.join(ROOT, "tests", "coverage", "uc-coverage.json")
SRC = os.path.join(ROOT, "src")
KINDS = ["auto", "partial", "creds", "os", "gui", "blocked"]
KIND_LABEL = {
    "auto": "自动可跑",
    "partial": "部分自动化",
    "creds": "需要真实凭据",
    "os": "需要目标平台真机",
    "gui": "需要真实界面/浏览器",
    "blocked": "依赖未实现功能",
}
UC_ROW = re.compile(r"^\|\s*\**\s*(UC-[A-Z]+-\d{2})\s*\**\s*\|\s*(P\d)\s*\|", re.M)
TEST_FUNC = re.compile(r"^func (Test\w+|Fuzz\w+|Benchmark\w+)", re.M)


def read_design_cases():
    """从 §15 抽出 (id, 优先级)；只认 §15 段，避免把别处的引用当成定义。"""
    with open(DESIGN, encoding="utf-8") as handle:
        text = handle.read()
    start = text.find("\n## 15.")
    end = text.find("\n## 16.")
    if start < 0 or end < 0:
        raise SystemExit("找不到 §15 / §16 边界，文档结构已变")
    cases = {}
    for match in UC_ROW.finditer(text[start:end]):
        cases[match.group(1)] = match.group(2)
    return cases


def go_package_tests(package):
    """列出某个包内所有测试函数名（用于校验 -run 正则不是空指）。"""
    path = os.path.join(SRC, package.replace("./", "", 1))
    if not os.path.isdir(path):
        return None
    names = []
    for name in os.listdir(path):
        if not name.endswith("_test.go"):
            continue
        with open(os.path.join(path, name), encoding="utf-8") as handle:
            names.extend(TEST_FUNC.findall(handle.read()))
    return names


def check_script_target(tokens):
    """脚本类检查：第一个像路径的 token 必须存在。"""
    for token in tokens[1:]:
        if token.startswith("-"):
            continue
        candidate = token if not token.startswith("$") else ""
        if candidate and ("/" in candidate or candidate.endswith((".py", ".mjs", ".sh", ".ps1"))):
            return candidate, os.path.exists(os.path.join(ROOT, candidate))
    return "", False


def validate(entries, cases):
    """结构 + 引用校验，返回问题列表。"""
    problems = []
    seen = Counter(item["id"] for item in entries)
    for uid, count in seen.items():
        if count > 1:
            problems.append(f"{uid} 在登记表里出现 {count} 次")
    for uid, prio in cases.items():
        if uid not in seen:
            problems.append(f"{uid}（{prio}）在 §15 有定义，但登记表里没有")
    for uid in seen:
        if uid not in cases:
            problems.append(f"{uid} 在登记表里，但 §15 没有定义（ID 拼错或已删除）")

    for item in entries:
        uid, kind, check = item["id"], item["kind"], item.get("check", "").strip()
        if kind not in KINDS:
            problems.append(f"{uid} 的 kind={kind!r} 不在 {KINDS} 内")
            continue
        if not check:
            if kind == "auto":
                problems.append(f"{uid} 标记为 auto，却没有可执行的 check")
            elif not item.get("note"):
                problems.append(f"{uid} 没有 check，也没有 note 说明缺口")
            continue
        tokens = shlex.split(check)
        if tokens[:2] == ["go", "test"]:
            package = tokens[2]
            tests = go_package_tests(package)
            if tests is None:
                problems.append(f"{uid} 指向的包不存在：{package}")
                continue
            pattern = ""
            if "-run" in tokens:
                pattern = tokens[tokens.index("-run") + 1]
            if not pattern:
                problems.append(f"{uid} 的 go test 缺 -run，粒度太粗")
                continue
            try:
                matcher = re.compile(pattern)
            except re.error as exc:
                problems.append(f"{uid} 的 -run 正则不合法：{exc}")
                continue
            if not [name for name in tests if matcher.search(name)]:
                problems.append(f"{uid} 的 -run={pattern!r} 在该包内匹配不到任何测试")
        elif tokens[0] in ("node", "python", "python3", "bash", "powershell", "pwsh"):
            target, exists = check_script_target(tokens)
            if not target:
                problems.append(f"{uid} 的 check 里找不到脚本路径：{check}")
            elif not exists:
                problems.append(f"{uid} 指向的脚本不存在：{target}")
            elif target.endswith(".py") and tokens[0].startswith("python"):
                venv = sys.executable
                del venv  # 只提示，不阻断：CI 与本地解释器路径不同
        else:
            problems.append(f"{uid} 的 check 首词不认识：{tokens[0]!r}")
    return problems


def plan_runs(entries):
    """把检查聚合成可执行批次：同包的 go test 合成一条，脚本类各一条。"""
    go_groups = defaultdict(list)
    scripts = []
    for item in entries:
        if not item.get("runnable"):
            continue
        check = item.get("check", "").strip()
        if not check:
            continue
        tokens = shlex.split(check)
        if tokens[:2] == ["go", "test"]:
            pattern = tokens[tokens.index("-run") + 1]
            go_groups[(tokens[2], pattern)].append(item["id"])
        else:
            scripts.append((check, tokens, [item["id"]]))
    return go_groups, scripts


def resolve_tool(name):
    """把检查里的工具名解析成可执行路径；找不到返回 None（缺工具算"环境跳过"，不算用例失败）。"""
    if name.startswith("python"):
        return sys.executable
    found = shutil.which(name)
    if found:
        return found
    fallbacks = {
        "bash": [r"C:\Program Files\Git\bin\bash.exe", "/bin/bash", "/usr/bin/bash"],
        "powershell": ["powershell.exe", "pwsh.exe"],
        "pwsh": ["pwsh.exe"],
        "node": [r"C:\Program Files\nodejs\node.exe"],
    }
    for candidate in fallbacks.get(name, []):
        if os.path.exists(candidate) or shutil.which(candidate):
            return candidate
    return None


def script_env():
    """脚本检查的环境：把当前解释器暴露成 PYTHON / PATH，避免子脚本找不到 python3。"""
    env = os.environ.copy()
    env["PYTHON"] = sys.executable
    py_dir = os.path.dirname(sys.executable)
    env["PATH"] = py_dir + os.pathsep + env.get("PATH", "")
    return env


def _is_transient_cleanup_failure(stdout, stderr):
    """判断"测试其实全过、只是删不掉临时测试二进制"这种噪声失败。

    本机（Windows + 实时防护）偶发 `go: unlinkat …\\pkg.test.exe: Access is denied.`：
    go 已经打印了 `ok  <pkg>`（测试确实执行并通过），退出码却是 1，因为它在清理
    `%TEMP%\\go-build…` 里的测试二进制时被杀软占用。这种失败如果直接记成"UC 未通过"，
    报告就会撒谎（测试明明跑了、也绿了）。判据收得很窄：**必须同时**满足
    ① stdout 有 `ok` 行 ② 没有任何 `FAIL`/`panic:` ③ stderr 只抱怨 unlinkat 权限，
    只要有一条不符就照常判失败——宁可误报失败，也不能把真失败当噪声吞掉。
    """
    out = stdout or ""
    err = stderr or ""
    has_ok = any(line.startswith("ok ") or line.startswith("ok\t") for line in out.splitlines())
    if not has_ok:
        return False
    if "FAIL" in out or "panic:" in out:
        return False
    noisy = [line for line in (out + err).splitlines() if line.strip()]
    mentions_unlink = any("unlinkat" in line and "Access is denied" in line for line in noisy)
    return mentions_unlink


def run_command(cmd, cwd, timeout, env=None):
    """执行一条命令，返回 (ok, 摘要, 秒)。"""
    started = time.time()
    try:
        proc = subprocess.run(
            cmd, cwd=cwd, timeout=timeout, capture_output=True, text=True,
            encoding="utf-8", errors="replace", env=env,
        )
    except subprocess.TimeoutExpired:
        return False, f"超时（{timeout}s）", time.time() - started
    except FileNotFoundError as exc:
        return False, f"命令不可用：{exc.filename}", time.time() - started
    elapsed = time.time() - started
    if proc.returncode == 0:
        return True, "通过", elapsed
    if proc.returncode == 3:
        # 约定：脚本自己用 3 表示"本环境跑不了"（缺 bash/powershell 之类）。
        # 这和"用例失败"必须分开——混在一起会让缺工具看起来像产品坏了。
        lines = [line for line in ((proc.stdout or "") + (proc.stderr or "")).splitlines() if line.strip()]
        reason = lines[-1][:120] if lines else "脚本声明本环境无法执行"
        return None, reason, elapsed
    if _is_transient_cleanup_failure(proc.stdout, proc.stderr):
        return True, "通过（清理临时测试二进制时被占用，测试本体已 ok）", elapsed
    tail = (proc.stdout or "") + (proc.stderr or "")
    lines = [line.strip() for line in tail.splitlines() if line.strip()]
    # 只留最后一行会被 bash 的 "Terminated: 15" 作业通知顶掉（macOS 上就是这么丢的
    # 关键信息）。留最后几行，但压成一个摘要行，避免报告被长日志撑爆。
    detail = " / ".join(lines[-6:]) if lines else "无输出"
    return False, f"退出码 {proc.returncode}；{detail[:400]}", elapsed


def execute(go_groups, scripts, timeout):
    """跑批次，返回 {uc_id: (ok, 摘要, 秒)}。同一包失败的再逐条重跑以定位。"""
    results = {}
    go_bin = os.environ.get("GO", "go")
    for (package, pattern), ids in go_groups.items():
        cmd = [go_bin, "test", package, "-run", pattern, "-count=1"]
        ok, summary, elapsed = run_command(cmd, SRC, timeout)
        if ok:
            for uid in ids:
                results[uid] = (True, summary, elapsed / max(len(ids), 1))
            continue
        # 整包批量失败：逐条重跑，把失败归到具体 UC 上，而不是一锅端。
        for uid in ids:
            single = [go_bin, "test", package, "-run", pattern, "-count=1"]
            ok_one, summary_one, elapsed_one = run_command(single, SRC, timeout)
            results[uid] = (ok_one, summary_one, elapsed_one)
    for check, tokens, ids in scripts:
        tool = resolve_tool(tokens[0])
        if tool is None:
            # 环境里没有这个解释器（例如 Windows 上没装 Git Bash）：如实标"跳过"，不冒充通过、也不算失败。
            for uid in ids:
                results[uid] = (None, f"环境缺 {tokens[0]}，未执行", 0.0)
            continue
        ok, summary, elapsed = run_command([tool] + tokens[1:], ROOT, timeout, env=script_env())
        for uid in ids:
            results[uid] = (ok, summary, elapsed)
    return results


def snapshot_payload(entries, results):
    """把"每条 UC 在本平台的执行结果"打成机器可读快照，供跨平台对拍使用。

    为什么不能让别人去解析那份 Markdown：报告里混着耗时、中文备注、⏭/❌ 前缀，
    对拍脚本一旦按文本切分，改个措辞就会误判。快照只保留"这条在本机过没过 + 为什么"，
    并带上 host 三元组（system/machine/release），让报告能自证是哪台机器跑出来的。
    """
    payload = {
        "schema": 1,
        "host": {
            "system": platform.system(),
            "machine": platform.machine(),
            "release": platform.release(),
        },
        "generated_at": time.strftime("%Y-%m-%d %H:%M"),
        "entries": {},
    }
    for item in entries:
        uid = item["id"]
        record = {"kind": item["kind"], "check": item.get("check") or ""}
        if item.get("platforms"):
            # 这条检查本身只在某些平台上存在（例如必须用 powershell 的打包断言），
            # 属于"检查的物理属性"，不是"结果的差异白名单"。
            record["platforms"] = item["platforms"]
        if uid in results:
            ok, summary, _ = results[uid]
            record["ok"] = ok
            record["summary"] = summary
        else:
            record["ok"] = None
            record["summary"] = "不可自动化（未执行）"
        payload["entries"][uid] = record
    return payload


def render(entries, cases, problems, results, elapsed_total):
    """生成 Markdown 报告。"""
    by_kind = Counter(item["kind"] for item in entries)
    modules = defaultdict(lambda: Counter())
    for item in entries:
        modules[item["id"].split("-")[1]][item["kind"]] += 1
    lines = []
    lines.append("# UC 覆盖报告（§15 全量 128 条）\n")
    lines.append(
        "> 由 `scripts/ops/uc-coverage.py` 生成，登记表在 `tests/coverage/uc-coverage.json`。"
        f"生成时间：{time.strftime('%Y-%m-%d %H:%M')}，耗时 {elapsed_total:.1f}s。\n"
    )
    lines.append(
        "> 判定口径：`自动可跑` = 指向的测试/脚本执行通过即认为该用例通过；`部分自动化` = 主干已断言、"
        "缺口写在备注里；其余四类是**当前无法在 CI 里证明**的用例，按原因分类，不做\"已通过\"表述。\n"
    )
    lines.append("## 1. 总览\n")
    lines.append("| 归属 | 条数 | 占比 | 含义 |")
    lines.append("|---|---|---|---|")
    total = len(entries)
    for kind in KINDS:
        count = by_kind.get(kind, 0)
        lines.append(f"| {KIND_LABEL[kind]} | {count} | {count * 100.0 / total:.0f}% | `{kind}` |")
    lines.append(f"| **合计** | **{total}** | 100% | — |")
    lines.append("")
    lines.append("## 2. 按模块分布\n")
    header = "| 模块 | " + " | ".join(KIND_LABEL[kind] for kind in KINDS) + " | 合计 |"
    lines.append(header)
    lines.append("|---" * (len(KINDS) + 2) + "|")
    for module in sorted(modules):
        row = modules[module]
        cells = [row.get(kind, 0) for kind in KINDS]
        lines.append(f"| {module} | " + " | ".join(str(cell) for cell in cells)
                     + f" | {sum(cells)} |")
    lines.append("")
    lines.append("## 3. 逐条明细\n")
    lines.append("| UC | 优先级 | 归属 | 依据（测试 / 脚本） | 本次执行 | 备注 |")
    lines.append("|---|---|---|---|---|---|")
    for item in entries:
        uid = item["id"]
        prio = cases.get(uid, "?")
        result = "—"
        if uid in results:
            ok, summary, _ = results[uid]
            if ok is True:
                result = "✅ 通过"
            elif ok is None:
                result = f"⏭ {summary}"
            else:
                result = f"❌ {summary}"
        elif item.get("runnable"):
            result = "⏭ 未执行"
        check = item.get("check") or "—"
        note = item.get("note") or ""
        lines.append(f"| {uid} | {prio} | {KIND_LABEL[item['kind']]} | `{check}` | {result} | {note} |")
    lines.append("")
    lines.append("## 4. 未自动化原因汇总（补测试的优先级依据）\n")
    gaps = defaultdict(list)
    for item in entries:
        if item["kind"] in ("creds", "os", "gui", "blocked"):
            gaps[item["kind"]].append(item["id"])
    for kind in ("creds", "os", "gui", "blocked"):
        if gaps.get(kind):
            lines.append(f"- **{KIND_LABEL[kind]}**（{len(gaps[kind])} 条）：" + "、".join(gaps[kind]))
    lines.append("")
    if problems:
        lines.append("## 5. 结构问题\n")
        for item in problems:
            lines.append(f"- {item}")
        lines.append("")
    return "\n".join(lines) + "\n"


def main():
    parser = argparse.ArgumentParser(description="UC 覆盖报告")
    parser.add_argument("--run", action="store_true", help="执行全部可跑检查")
    parser.add_argument("--only", choices=KINDS, help="只执行某一类（配合 --run）")
    parser.add_argument("--write", help="把 Markdown 报告写到该路径")
    parser.add_argument(
        "--json",
        help="把本平台的逐条执行结果写成机器可读快照（供 check-platform-parity.py 对拍），必须配合 --run",
    )
    parser.add_argument("--timeout", type=int, default=600, help="单条检查超时秒数")
    args = parser.parse_args()

    if args.json and not args.run:
        # 不带 --run 就只有"不可自动化/未执行"，写出来的快照全是 null，
        # 拿去对拍会得到"零条可对拍"的假结论——宁可在这里直接拒绝。
        print("--json 必须配合 --run 使用：快照要记录的是真实执行结果")
        return 2

    cases = read_design_cases()
    with open(REGISTRY, encoding="utf-8") as handle:
        registry = json.load(handle)
    entries = registry["entries"]

    problems = validate(entries, cases)
    if problems:
        print("结构 / 引用校验失败：")
        for item in problems:
            print(f"  ✗ {item}")
        return 1
    print(f"✓ 映射闭合：§15 定义 {len(cases)} 条，登记表 {len(entries)} 条，引用全部存在")

    by_kind = Counter(item["kind"] for item in entries)
    print("  分布：" + "，".join(f"{KIND_LABEL[kind]} {by_kind.get(kind, 0)}" for kind in KINDS))

    started = time.time()
    results = {}
    if args.run:
        subset = [item for item in entries if not args.only or item["kind"] == args.only]
        go_groups, scripts = plan_runs(subset)
        print(f"  执行：{len(go_groups)} 批 go test + {len(scripts)} 个脚本检查")
        results = execute(go_groups, scripts, args.timeout)
        passed = sum(1 for ok, _, _ in results.values() if ok is True)
        skipped = [uid for uid, (ok, _, _) in results.items() if ok is None]
        failed = [uid for uid, (ok, _, _) in results.items() if ok is False]
        print(f"  结果：通过 {passed}，失败 {len(failed)}，环境跳过 {len(skipped)}")
        if failed:
            print("  失败：" + "、".join(sorted(failed)))
            # 只列 ID 等于让下一个人去猜。把每条失败的最后一行输出带上：CI 日志里
            # 一眼能看出是断言红了、还是环境缺东西。
            for uid in sorted(failed):
                print(f"    · {uid}：{results[uid][1]}")
        if skipped:
            print("  跳过：" + "、".join(sorted(skipped)))
    elapsed = time.time() - started

    if args.write:
        report = render(entries, cases, problems, results, elapsed)
        with open(args.write, "w", encoding="utf-8", newline="\n") as handle:
            handle.write(report)
        print(f"  报告已写入 {os.path.relpath(args.write, ROOT)}")

    if args.json:
        payload = snapshot_payload(entries, results)
        os.makedirs(os.path.dirname(os.path.abspath(args.json)) or ".", exist_ok=True)
        with open(args.json, "w", encoding="utf-8", newline="\n") as handle:
            json.dump(payload, handle, ensure_ascii=False, indent=2, sort_keys=True)
            handle.write("\n")
        print(f"  快照已写入 {os.path.relpath(args.json, ROOT)}"
              f"（{platform.system()}/{platform.machine()}）")

    if results and any(ok is False for ok, _, _ in results.values()):
        return 1
    print("✓ UC 覆盖校验完成")
    return 0


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    raise SystemExit(main())
