#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""按 Git 提交生成 GitHub Release 的完整修订记录。

GitHub 的 `generate_release_notes` 只会给出一条 `Full Changelog` 链接，读者仍然要自己翻提交。
本脚本把标签区间内的提交按 conventional commit 类型分类成中文小标题，附上安装制品表、
校验方法与对比链接，直接作为 Release 正文发布；以后每个版本都不再是空壳。

用法：
    python3 scripts/release/render-notes.py --tag v0.0.1.18
    python3 scripts/release/render-notes.py --tag v0.0.1.18 --previous v0.0.1.17 \
        --out dist/release/release-notes.md

约定：
    * 只读取 `--previous..--tag`（首个版本读全部历史）的提交，合并提交不参与；
    * 发布版本号的 chore(release) 提交会被过滤，避免"升级版本至 x.y.z"占一条；
    * 没有 conventional 前缀的旧提交归入"其他变更"，不丢弃。
"""
import argparse
import os
import re
import subprocess
import sys

# 脚本位于 scripts/<子目录>/，公共模块 layout.py 仍在 scripts/：把上一级加入 sys.path。
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT

CONVENTIONAL = re.compile(
    r"^(?P<type>[A-Za-z]+)(?:\((?P<scope>[^)]*)\))?(?P<breaking>!)?\s*[:：]\s*(?P<subject>.+)$"
)
CHINESE_PREFIX = re.compile(r"^(?P<prefix>[^:：]{1,6})\s*[:：]\s*(?P<subject>.+)$")

CHINESE_TYPE = {
    "新增": "feat",
    "新功能": "feat",
    "功能": "feat",
    "支持": "feat",
    "修复": "fix",
    "修正": "fix",
    "修掉": "fix",
    "修": "fix",
    "优化": "refactor",
    "重构": "refactor",
    "改进": "refactor",
    "精简": "refactor",
    "收敛": "refactor",
    "整理": "refactor",
    "统一": "refactor",
    "拆分": "refactor",
    "命名": "refactor",
    "清理": "refactor",
    "文档": "docs",
    "测试": "test",
    "用例": "test",
    "构建": "build",
    "打包": "build",
    "发布": "build",
    "交付": "build",
    "脚本": "build",
    "门禁": "ci",
    "CI": "ci",
    "杂项": "chore",
}

CHINESE_SCOPE = {
    "控制台": "控制台",
    "网关": "网关",
    "桌面": "桌面端",
    "桌面端": "桌面端",
    "模型": "模型",
    "安全": "安全",
    "发布": "发布",
    "构建": "构建",
    "文档": "文档",
    "测试": "测试",
    "门禁": "门禁",
    "脚本": "脚本",
    "交付": "交付",
    "应用": "应用",
    "图标": "图标",
    "命名": "命名",
    "术语": "术语",
    "端口设置": "端口设置",
}

FEATURE_SECTION = "新功能"
FIX_SECTION = "问题修复"
IMPROVE_SECTION = "优化与改进"
INTERNAL_SECTION = "文档、测试与构建"
OTHER_SECTION = "其他变更"

TYPE_SECTION = {
    "feat": FEATURE_SECTION,
    "fix": FIX_SECTION,
    "perf": IMPROVE_SECTION,
    "refactor": IMPROVE_SECTION,
    "style": IMPROVE_SECTION,
    "docs": INTERNAL_SECTION,
    "test": INTERNAL_SECTION,
    "ci": INTERNAL_SECTION,
    "build": INTERNAL_SECTION,
    "chore": INTERNAL_SECTION,
}

SECTION_ORDER = [FEATURE_SECTION, FIX_SECTION, IMPROVE_SECTION, OTHER_SECTION, INTERNAL_SECTION]

SCOPE_CN = {
    "api": "接口",
    "auth": "认证",
    "bootstrap": "启动编排",
    "build": "构建",
    "ci": "CI",
    "console": "控制台",
    "deps": "依赖",
    "desktop": "桌面端",
    "desktopapp": "桌面端",
    "docs": "文档",
    "frontend": "控制台",
    "gate": "门禁",
    "gates": "门禁",
    "guard": "门禁",
    "hostbin": "构建",
    "icons": "图标",
    "layout": "目录结构",
    "macos": "macOS",
    "packaging": "打包",
    "release": "发布",
    "security": "安全",
    "smoke": "冒烟测试",
    "ssot": "单一数据源",
    "store": "存储",
    "upstream": "上游",
    "web": "控制台",
    "windows": "Windows",
    "winres": "构建",
    "frontend,ssot": "控制台",
    "auth,console": "认证与控制台",
    "auth,api": "认证与接口",
    "console,api,upstream": "控制台、接口与上游",
    "winres,build": "构建",
    "version,ci": "版本与 CI",
    "windows,desktop": "Windows 桌面端",
    "icons,ci": "图标与 CI",
    "macos,desktop": "macOS 桌面端",
}


def git(*args):
    result = subprocess.run(
        ["git", *args], cwd=ROOT, check=True, text=True,
        stdout=subprocess.PIPE, stderr=subprocess.PIPE,
    )
    return result.stdout.strip()


def repo_slug():
    url = git("remote", "get-url", "origin")
    match = re.search(r"github\.com[:/](?P<owner>[^/]+)/(?P<repo>[^/.]+)", url)
    if not match:
        raise SystemExit(f"无法从 origin 解析 GitHub 仓库：{url}")
    return f"{match.group('owner')}/{match.group('repo')}"


def previous_tag(tag):
    try:
        return git("describe", "--tags", "--abbrev=0", "--match", "v*", f"{tag}^")
    except subprocess.CalledProcessError:
        return ""


def collect_subjects(tag, previous):
    span = f"{previous}..{tag}" if previous else tag
    output = git("log", "--no-merges", "--format=%s", span)
    subjects = []
    seen = set()
    for line in output.splitlines():
        subject = line.strip()
        if not subject or subject in seen:
            continue
        seen.add(subject)
        subjects.append(subject)
    return subjects


def parse(subject):
    match = CONVENTIONAL.match(subject)
    if match:
        return {
            "type": match.group("type").lower(),
            "scope": match.group("scope") or "",
            "breaking": bool(match.group("breaking")),
            "subject": match.group("subject").strip(),
        }

    match = CHINESE_PREFIX.match(subject)
    if match:
        prefix = match.group("prefix").strip()
        body = match.group("subject").strip()
        if prefix in CHINESE_TYPE:
            return {"type": CHINESE_TYPE[prefix], "scope": "", "breaking": False, "subject": body}
        if prefix in CHINESE_SCOPE:
            return {"type": "", "scope": CHINESE_SCOPE[prefix], "breaking": False, "subject": body}

    if re.search(r"修复|修掉|修好|修回|修正", subject):
        return {"type": "fix", "scope": "", "breaking": False, "subject": subject}
    if re.search(r"^README|^文档|^§|^报告|^设计|^术语|^命名", subject):
        return {"type": "docs", "scope": "", "breaking": False, "subject": subject}
    if re.search(r"\bCI\b|Actions|runner|工作流|门禁", subject):
        return {"type": "ci", "scope": "", "breaking": False, "subject": subject}
    if re.search(r"测试|用例|TC-|单测|覆盖率", subject):
        return {"type": "test", "scope": "", "breaking": False, "subject": subject}
    if re.search(r"打包|安装包|安装器|DMG|MSI|Inno|构建|发布包", subject):
        return {"type": "build", "scope": "", "breaking": False, "subject": subject}
    if re.search(r"^新增|^补充|升级|统一", subject):
        return {"type": "feat", "scope": "", "breaking": False, "subject": subject}
    return None


def is_release_commit(parsed):
    return parsed and parsed["type"] == "chore" and parsed["scope"] == "release"


def scope_label(scope):
    if not scope:
        return ""
    return SCOPE_CN.get(scope.lower(), scope)


def bullet(parsed, raw):
    if not parsed:
        return f"- {raw}"
    prefix = "**不兼容变更** " if parsed["breaking"] else ""
    scope = scope_label(parsed["scope"])
    body = parsed["subject"]
    if scope:
        return f"- {prefix}**{scope}**：{body}"
    return f"- {prefix}{body}"


def render_entries(tag, previous):
    sections = {name: [] for name in SECTION_ORDER}
    total = 0
    for raw in collect_subjects(tag, previous):
        if re.match(r"^(升级版本至|发布版本|初始提交|Full Changelog)", raw):
            continue
        parsed = parse(raw)
        if is_release_commit(parsed):
            continue
        total += 1
        section = TYPE_SECTION.get(parsed["type"], OTHER_SECTION) if parsed else OTHER_SECTION
        sections[section].append(bullet(parsed, raw))
    return total, sections


def render_overview(total, sections):
    parts = []
    for name in (FEATURE_SECTION, FIX_SECTION, IMPROVE_SECTION):
        if sections[name]:
            parts.append(f"{name} {len(sections[name])} 项")
    summary = "、".join(parts) if parts else "均为内部调整"
    return f"## 版本概览\n\n本版本包含 **{total}** 项变更：{summary}。"


def render_section(name, entries):
    if not entries:
        return ""
    return f"### {name}\n\n" + "\n".join(entries)


def render_internal(entries):
    if not entries:
        return ""
    return (
        "<details>\n"
        f"<summary>{INTERNAL_SECTION}（{len(entries)} 项）</summary>\n\n"
        + "\n".join(entries)
        + "\n\n</details>"
    )


def render_downloads(tag):
    return f"""## 下载与安装

| 平台 | 推荐制品 | 适用场景 |
|---|---|---|
| Windows 10/11（amd64 / arm64） | `codefree2api_{tag}_windows_<arch>_desktop_setup.exe` | Inno 安装包，按用户安装、开始菜单与卸载项齐全 |
| Windows 10/11（amd64 / arm64） | `codefree2api_{tag}_windows_<arch>_desktop.msi` | MSI 安装包，适合批量分发 |
| Windows（免安装） | `codefree2api_{tag}_windows_<arch>_desktop.zip` | 托盘桌面版绿色包 |
| Windows（命令行） | `codefree2api_{tag}_windows_<arch>.zip` | 服务器、脚本或无桌面环境 |
| macOS 13+（Apple Silicon） | `codefree2api_{tag}_macos_arm64.dmg` | 菜单栏桌面版，拖拽安装 |
| macOS 13+（命令行） | `codefree2api_{tag}_macos_<arch>.tar.gz` | 终端运行，支持 arm64 / amd64 |

> Windows 安装包未签名，SmartScreen 可能提示“未知发布者”；macOS 从浏览器下载可能带 quarantine 标记，
> 确认来源后按系统提示放行，或执行 `xattr -d com.apple.quarantine ./codefree2api-server`。
> 程序只监听 `127.0.0.1`，首次启动后访问 `http://127.0.0.1:7864/` 进入控制台。"""


def render_checksums():
    return """## 完整性校验

下载 `checksums.txt` 后，在制品所在目录执行：

```bash
shasum -a 256 -c checksums.txt    # macOS
sha256sum -c checksums.txt        # Linux / Git Bash
```

PowerShell 可用 `Get-FileHash -Algorithm SHA256 <文件>` 与 `checksums.txt` 逐条比对；
`manifest.json` 提供每个归档内二进制的摘要与目标平台，便于二次校验。"""


def render_full_changelog(repo, tag, previous):
    if previous:
        return (
            "## 完整变更\n\n"
            f"[`{previous}...{tag}`](https://github.com/{repo}/compare/{previous}...{tag})"
        )
    return "## 完整变更\n\n" + f"[`{tag}`](https://github.com/{repo}/commits/{tag})"


def render(tag, previous, repo):
    total, sections = render_entries(tag, previous)
    blocks = [
        render_overview(total, sections),
        render_section(FEATURE_SECTION, sections[FEATURE_SECTION]),
        render_section(FIX_SECTION, sections[FIX_SECTION]),
        render_section(IMPROVE_SECTION, sections[IMPROVE_SECTION]),
        render_section(OTHER_SECTION, sections[OTHER_SECTION]),
        render_internal(sections[INTERNAL_SECTION]),
        render_downloads(tag),
        render_checksums(),
        render_full_changelog(repo, tag, previous),
    ]
    return "\n\n".join(block for block in blocks if block).rstrip() + "\n"


def main():
    parser = argparse.ArgumentParser(description="生成 GitHub Release 修订记录")
    parser.add_argument("--tag", required=True, help="要生成的标签，例如 v0.0.1.18")
    parser.add_argument("--previous", default="", help="上一个标签；缺省自动查找")
    parser.add_argument("--repo", default="", help="owner/repo；缺省从 origin 解析")
    parser.add_argument("--out", default="", help="输出文件；缺省写入标准输出")
    args = parser.parse_args()

    previous = args.previous or previous_tag(args.tag)
    repo = args.repo or repo_slug()
    notes = render(args.tag, previous, repo)

    if args.out:
        os.makedirs(os.path.dirname(os.path.abspath(args.out)), exist_ok=True)
        with open(args.out, "w", encoding="utf-8", newline="\n") as handle:
            handle.write(notes)
        print(f"已写入 {args.out}", file=sys.stderr)
    else:
        sys.stdout.write(notes)


if __name__ == "__main__":
    main()
