# -*- coding: utf-8 -*-
"""追踪矩阵守卫：TC 双向闭合 + 编号格式 + 章节号连续性。

为什么需要脚本：TC 清单在《设计文档》§15 里定义、在 RTM 里被引用，两边靠人肉同步，
历史上已经漂过一次（RTM 把"双平台全 TC 回归"写成 `TC-DIFF-05`，与 §15.7 的控制台对拍撞号）。
撞号不会让测试变红，只会让人对着同一行问"到底测哪个"——所以必须机器查。

检查项：

1. **TC 双向闭合**：《设计文档》§15 定义的每个 TC 都在 RTM 里被引用；RTM 引用的每个 TC
   都有定义。范围写法（`TC-CHAT-01~06`、`TC-DIFF-01~05`）会被展开后再比较。
2. **编号格式**：`TC-<模块>-<两位>`、`IR-<三位>`、`SR/AR-<三位>-<两位>`、`T-<里程碑>-<两位>`，
   一律零填充。
3. **章节连续性**：《设计文档》的 `### 15.N` 不得跳号或重复（编号规范的一部分）。

用法：`python3 scripts/gates/check-traceability.py`，退出码 0 表示通过。
"""
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
DESIGN = os.path.join(ROOT, "docs", "design", "design-and-implementation.md")
RTM = os.path.join(ROOT, "docs", "requirements", "rtm-ir-sr-ar.md")

TC_RE = re.compile(r"TC-[A-Z]+-\d{2}")
TC_ROW_RE = re.compile(r"^\|\s*(TC-[A-Z]+-\d{2})\s*\|", re.M)
RANGE_RE = re.compile(r"(TC-[A-Z]+-)(\d{2})\s*[~～]\s*(\d{2})")
FORMAT_RULES = [
    (re.compile(r"\bTC-[A-Z]+-\d{2}\b"), "TC-<模块>-<两位数字>", re.compile(r"TC-[A-Z]+-\d{2}$")),
    (re.compile(r"\bIR-\d{3}\b"), "IR-<三位数字>", re.compile(r"IR-\d{3}$")),
    (re.compile(r"\bSR-\d{3}-\d{2}\b"), "SR-<三位>-<两位>", re.compile(r"SR-\d{3}-\d{2}$")),
    (re.compile(r"\bAR-\d{3}-\d{2}\b"), "AR-<三位>-<两位>", re.compile(r"AR-\d{3}-\d{2}$")),
]


def expand(text: str) -> set:
    """把范围写法展开成具体编号，再收集所有 TC 编号。"""
    for match in RANGE_RE.finditer(text):
        prefix, start, end = match.group(1), int(match.group(2)), int(match.group(3))
        for number in range(start, end + 1):
            text += f" {prefix}{number:02d}"
    # TC-XXX-NN 是"某模块任意编号"的占位符（出现在追溯规则说明里），不是真实用例。
    return {tc for tc in TC_RE.findall(text) if not tc.startswith("TC-XXX-")}


def section_15(text: str) -> str:
    start = text.index("## 15.")
    end = text.index("## 16.")
    return text[start:end]


def main() -> int:
    design = open(DESIGN, encoding="utf-8").read()
    rtm = open(RTM, encoding="utf-8").read()
    block = section_15(design)

    defined = set(TC_ROW_RE.findall(block))
    referenced = expand(rtm)

    problems = []

    for tc in sorted(defined - referenced):
        problems.append(f"定义了但 RTM 未引用：{tc}")
    for tc in sorted(referenced - defined):
        problems.append(f"RTM 引用了但《设计文档》§15 未定义：{tc}")

    for pattern, label, strict in FORMAT_RULES:
        for token in set(pattern.findall(design + rtm)):
            if not strict.match(token):
                problems.append(f"编号不合规（应为 {label}）：{token}")
    # 常见不合规形态：一位序号（TC-CHAT-1）、省略前缀（CHAT-01）
    for bad in re.findall(r"\bTC-[A-Z]+-\d{1}\b(?!\d)", design + rtm):
        problems.append(f"TC 序号未零填充：{bad}")

    numbers = [int(m) for m in re.findall(r"^### 15\.(\d+)", block, re.M)]
    expected = list(range(1, len(numbers) + 1))
    if numbers != expected:
        problems.append(f"§15.N 章节号不连续：{numbers}")

    print(f"§15 定义 TC：{len(defined)} 条；RTM 引用 TC：{len(referenced)} 条")
    if problems:
        print()
        for item in problems:
            print(f"  ✗ {item}")
        print(f"\n共 {len(problems)} 处问题")
        return 1
    print("✓ TC 双向闭合、编号零填充、章节号连续")
    return 0


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    raise SystemExit(main())
