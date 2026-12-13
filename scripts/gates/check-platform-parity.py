# -*- coding: utf-8 -*-
"""双平台一致性对拍（IR-019 / SR-019-01,02 / TC-DIFF-06 / A-44）。

为什么需要这个脚本：IR-019 要求"同一条用例在 Windows 与 macOS 上各跑一次、结果一致"。
过去这条一直是 `❌`，理由写的是"没有 macOS 机器"——可真正卡住的不是机器，是没有
**把两台机器上的结果放到一起比对**的那一步：CI 里早就有 macOS runner，每个平台各跑各的，
谁也没把两份结果相减。

所以这里只做一件事：读两侧的快照，逐条相减，把"一致 / 未对拍 / 不一致"摆出来。

输入（放在同一目录，文件名决定平台标签）：

- `coverage-<平台>.json`：`scripts/ops/coverage.py --run --json` 产出的逐条执行结果；
- `probe-<平台>.json`：`scripts/ops/probe-platform.py` 产出的同一份黑盒请求矩阵的响应。

判定规则（对应 SR-019-02 的"差异项不得进白名单"）：

1. 只在两端都**物理存在**的检查才参与对拍——`platforms` 字段是检查的物理属性
   （例如必须调 powershell 执行 `package.ps1` 的断言），不是结果的差异白名单；
2. 两端都跑了同一条：通过/失败必须一致，一侧失败即判"不一致"；
3. 一侧因环境缺失（例如 runner 上没有 Chromium）没跑：记"未对拍"并写明原因，
   **不冒充一致**，也不判失败；
4. 黑盒响应按 §18.4 的口径归一化后比：状态码、媒体类型、响应体类别、JSON 键集合，
   以及 `error.type`/`error.code`/`object`/`type` 这几个稳定字段的取值。

退出码：0 全部一致；1 存在不一致；3 快照不足两份（本机单平台跑，属"这台机器验不了"）。
"""
import argparse
import glob
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
sys.path.insert(0, os.path.join(ROOT, "tests", "diff"))

import compare  # noqa: E402 - 复用同一套"契约比对"口径，避免两处实现漂移
# 脚本位于 scripts/<子目录>/，公共模块 layout.py 仍在 scripts/：把上一级加入 sys.path。
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout  # noqa: E402 - dist 分桶的唯一来源

# 跨平台必须一致的稳定字段。取值缺失时两边都是 _MISSING，因此不会误报。
PROBE_FIELDS = ["error.type", "error.code", "object", "type"]


def canonical_host(label):
    """把文件名里的平台标签归一到 registry 用的两个交付平台词。

    Linux 刻意**不再归一**：对拍只发生在两个交付平台之间（ADR-0005）。
    若哪天有人塞进一份 linux 快照，它落的标签就是原始字符串，不会与
    windows/macos 混为一谈，从而在报告里显形而不是被静默吸收。
    """
    low = label.lower()
    if "win" in low:
        return "windows"
    if "mac" in low or "darwin" in low:
        return "macos"
    return low


def load_dir(path, prefix):
    """读出 `prefix-*.json`，返回 {标签: 内容}。标签取自文件名中 prefix 之后的部分。"""
    items = {}
    for full in sorted(glob.glob(os.path.join(path, prefix + "-*.json"))):
        label = os.path.basename(full)[len(prefix) + 1:-len(".json")]
        with open(full, encoding="utf-8") as handle:
            items[label] = json.load(handle)
    return items


def describe_host(snapshot):
    host = snapshot.get("host") or {}
    return "%s/%s" % (host.get("system", "?"), host.get("machine", "?"))


def compare_uc(snapshots):
    """逐条比对 TC 执行结果，返回 (行, 计数)。行 = (用例, 状态, 说明)。"""
    rows = []
    counts = {"一致": 0, "未对拍": 0, "不一致": 0, "仅单平台": 0}
    labels = sorted(snapshots)
    hosts = {label: canonical_host(label) for label in labels}

    ids = set()
    for snapshot in snapshots.values():
        ids |= set((snapshot.get("entries") or {}).keys())

    for uid in sorted(ids):
        present = []
        for label in labels:
            entry = (snapshots[label].get("entries") or {}).get(uid)
            if entry is not None:
                present.append((label, entry))
        if len(present) < 2:
            continue
        kinds = {entry.get("kind") for _, entry in present}
        # 只有"自动可跑/部分自动化"才有可比性；其余四类本来就没有可执行检查。
        if not kinds & {"auto", "partial"}:
            continue
        scope = set()
        for _, entry in present:
            scope |= set(entry.get("platforms") or [])
        if scope and len(scope & set(hosts.values())) < 2:
            counts["仅单平台"] += 1
            continue

        statuses = {label: entry.get("ok") for label, entry in present}
        failed = [label for label, ok in statuses.items() if ok is False]
        skipped = [label for label, ok in statuses.items() if ok is None]
        if failed:
            counts["不一致"] += 1
            detail = "；".join(
                "%s 失败（%s）" % (label, ((snapshots[label]["entries"][uid].get("summary") or "")[:80]))
                for label in failed
            )
            rows.append((uid, "不一致", detail))
            continue
        if skipped:
            counts["未对拍"] += 1
            detail = "；".join(
                "%s 未执行（%s）" % (label, ((snapshots[label]["entries"][uid].get("summary") or "")[:80]))
                for label in skipped
            )
            rows.append((uid, "未对拍", detail))
            continue
        counts["一致"] += 1
    return rows, counts


def probe_cases(payload):
    """兼容两种形态：`probe-platform.py` 的包装（外层元数据 + cases）与 probe.py 的裸字典。"""
    if isinstance(payload, dict) and isinstance(payload.get("cases"), dict):
        return payload["cases"]
    return payload


def compare_probes(probes):
    """比黑盒响应：状态码 / 媒体类型 / 结构键集合 / 稳定字段取值。"""
    rows = []
    counts = {"一致": 0, "不一致": 0, "缺用例": 0}
    labels = sorted(probes)
    if len(labels) < 2:
        return rows, counts
    base_label = labels[0]
    base = probe_cases(probes[base_label])
    for other_label in labels[1:]:
        other = probe_cases(probes[other_label])
        for name in sorted(set(base) | set(other)):
            if name not in base or name not in other:
                counts["缺用例"] += 1
                rows.append((name, "不一致",
                             "%s 与 %s 的用例集合不同" % (base_label, other_label)))
                continue
            status, note = compare.compare_case(
                name, base[name], other[name], {"fields": PROBE_FIELDS})
            if status == "OK":
                counts["一致"] += 1
            else:
                counts["不一致"] += 1
                rows.append((name, "不一致", "[%s vs %s] %s" % (base_label, other_label, note)))
    return rows, counts


def render(snapshots, probes, tc_rows, tc_counts, probe_rows, probe_counts):
    lines = ["# 双平台一致性对拍（IR-019）\n"]
    lines.append(
        "> 由 `scripts/gates/check-platform-parity.py` 生成。输入是各平台各自的"
        " `coverage.py --run --json` 快照与 `probe-platform.py` 黑盒响应，"
        "**不解析中文报告文本**，只比机器可读的结果。\n"
    )
    lines.append("## 1. 参与对拍的机器\n")
    lines.append("| 标签 | 平台 | 生成时间 |")
    lines.append("|---|---|---|")
    for label in sorted(snapshots):
        lines.append("| `%s` | %s | %s |" % (
            label, describe_host(snapshots[label]), snapshots[label].get("generated_at", "?")))
    for label in sorted(probes):
        host = probes[label].get("_host") or {}
        if host:
            lines.append("| `%s`（黑盒） | %s/%s | %s |" % (
                label, host.get("system", "?"), host.get("machine", "?"),
                probes[label].get("_generated_at", "?")))
    lines.append("")

    lines.append("## 2. TC 逐条对拍\n")
    lines.append("| 结论 | 条数 |")
    lines.append("|---|---|")
    for key in ("一致", "未对拍", "不一致", "仅单平台"):
        lines.append("| %s | %d |" % (key, tc_counts[key]))
    lines.append("")
    if tc_rows:
        lines.append("### 2.1 未一致明细\n")
        lines.append("| TC | 结论 | 说明 |")
        lines.append("|---|---|---|")
        for uid, status, note in tc_rows:
            lines.append("| %s | %s | %s |" % (uid, status, note.replace("|", "\\|")))
        lines.append("")
    else:
        lines.append("两端都执行的用例**逐条一致**，没有需要列出的差异。\n")

    lines.append("## 3. 黑盒响应对拍（同一份请求矩阵）\n")
    lines.append("| 结论 | 用例数 |")
    lines.append("|---|---|")
    for key in ("一致", "不一致", "缺用例"):
        lines.append("| %s | %d |" % (key, probe_counts[key]))
    lines.append("")
    if probe_rows:
        lines.append("| 用例 | 结论 | 说明 |")
        lines.append("|---|---|---|")
        for name, status, note in probe_rows:
            lines.append("| %s | %s | %s |" % (name, status, note.replace("|", "\\|")))
        lines.append("")

    lines.append("## 4. 口径与边界\n")
    lines.append(
        "- **比较的是契约，不是字节**：状态码、媒体类型、响应体类别、JSON 键集合与"
        " `error.type`/`error.code`/`object`/`type` 取值必须一致；时间戳、`id`、耗时、"
        "数据目录路径等易变字段按 §18.4 归一化后不参与比较。\n"
        "- **未对拍 ≠ 一致**：一侧因环境缺失（无图形会话、无 Chromium、无 powershell）"
        "没跑起来的用例单独计数并写明原因，不给\"已通过\"的表述。\n"
        "- **仅单平台**的检查（`platforms` 声明）不参与对拍：它们物理上只存在于一个平台"
        "（例如必须调 powershell 跑 `package.ps1` 的打包断言、必须拿 Windows 原版 exe 的"
        "对拍），这与\"结果差异\"是两回事。\n"
    )
    return "\n".join(lines) + "\n"


def main():
    parser = argparse.ArgumentParser(description="双平台一致性对拍（IR-019）")
    parser.add_argument("--dir", default=layout.parity_dir(),
                        help="快照目录（含 coverage-*.json 与 probe-*.json）")
    parser.add_argument("--write", help="把 Markdown 报告写到该路径")
    args = parser.parse_args()

    snapshots = load_dir(args.dir, "coverage")
    probes = load_dir(args.dir, "probe")
    print(f"读到 {len(snapshots)} 份 TC 快照、{len(probes)} 份黑盒探测："
          f"{', '.join(sorted(snapshots)) or '（无）'} / {', '.join(sorted(probes)) or '（无）'}")

    if len(snapshots) < 2:
        print("本机只有一份（或没有）TC 快照，跨平台对拍需要至少两个平台的产物——"
              "这是\"这台机器验不了\"，不是失败。")
        return 3

    tc_rows, tc_counts = compare_uc(snapshots)
    probe_rows, probe_counts = compare_probes(probes)
    # 缺用例是硬错误：同一份请求矩阵在两端跑，集合必须相同。
    hard = tc_counts["不一致"] + probe_counts["不一致"] + probe_counts["缺用例"]

    report = render(snapshots, probes, tc_rows, tc_counts, probe_rows, probe_counts)
    if args.write:
        os.makedirs(os.path.dirname(os.path.abspath(args.write)) or ".", exist_ok=True)
        with open(args.write, "w", encoding="utf-8", newline="\n") as handle:
            handle.write(report)
        print(f"  报告已写入 {os.path.relpath(args.write, ROOT)}")

    print("  TC：%d 一致 / %d 未对拍 / %d 不一致 / %d 仅单平台" % (
        tc_counts["一致"], tc_counts["未对拍"], tc_counts["不一致"], tc_counts["仅单平台"]))
    if probes:
        print("  黑盒：%d 一致 / %d 不一致" % (probe_counts["一致"], probe_counts["不一致"]))
    if tc_rows:
        for uid, status, note in tc_rows[:20]:
            print(f"   [{status}] {uid} {note}")
    if hard:
        print(f"共 {hard} 处不一致")
        return 1
    print("✓ 双平台一致性对拍通过")
    return 0


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    raise SystemExit(main())
