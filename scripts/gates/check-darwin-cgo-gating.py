# -*- coding: utf-8 -*-
"""校验 macOS 菜单栏的 C/ObjC 源文件只在「desktop + cgo」这一种构建里参与。

为什么需要它：`internal/desktopapp` 目录里同时有 `desktop_darwin.m`（AppKit）与 `desktop_stub.go`
（无 GUI 回退）。Go 有一条容易被忽略的硬规则——**目标平台上出现了 .m 而本次构建没开 cgo，
整个包就不合法**：

    package codefree2api/internal/desktopapp: Objective-C source files not allowed when not using cgo
    or SWIG: desktop_darwin.m

它不是编译错误，是包装载阶段就被拒，所以连 `GOOS=darwin CGO_ENABLED=0 go build -tags desktop`
这条**我们有意保留的降级路径**（没有 clang 的机器仍要能编出能跑的服务）都会被挡住，
`go test -race`（cgo 必开、但没带 desktop 标签）同样会被挡住。

更麻烦的是：**在 Windows 上写这段代码时看不出来**——同一个 `go build` 在非 darwin 宿主上
根本不把 .m 算进包，于是"本机四种组合全绿"是假绿。这条检查用 `go list` 读取**真实的文件筛选
结果**（不需要 C 编译器，任何平台都能跑），把"哪种构建该看到哪个实现"钉死。

四条断言（两个方向都要，否则检查会退化成恒真/恒假）：

| 构建 | .m 参与？ | 用哪个 Go 实现 |
|---|---|---|
| darwin, CGO=0, 无标签 | 否 | `desktop_stub.go` |
| darwin, CGO=0, `-tags desktop` | 否 | `desktop_stub.go`（有意保留的降级） |
| darwin, CGO=1, 无标签 | 否 | `desktop_stub.go`（所以 `go test -race` 能过） |
| darwin, CGO=1, `-tags desktop` | **是** | `desktop_darwin.go`（真菜单栏） |

用法：
    python scripts/gates/check-darwin-cgo-gating.py            # 用 PATH 里的 go
    python scripts/gates/check-darwin-cgo-gating.py --go /path/to/go

退出码：0 全通过；1 有断言失败；2 参数/环境错误（找不到 go、go list 执行失败）。
"""
import argparse
import os
import shutil
import subprocess
import sys

# 输出里的 ✅/❌ 在 Windows 控制台（cp936）上编不出来，会把"检查通过"变成
# UnicodeEncodeError + 退出码 1——这正是这条检查第一次进 ci.py 时的假失败。
# 统一按 UTF-8 输出（ci.py 用 encoding="utf-8" 读子进程输出，两边对齐）。
for _stream in (sys.stdout, sys.stderr):
    if hasattr(_stream, "reconfigure"):
        _stream.reconfigure(encoding="utf-8", errors="replace")

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
SRC = os.path.join(ROOT, "src")

CASES = [
    # (说明, CGO_ENABLED, tags, 期望 .m 参与, 期望的 Go 实现文件)
    ("darwin/CGO=0/无标签", "0", [], False, "desktop_stub.go"),
    ("darwin/CGO=0/-tags desktop", "0", ["desktop"], False, "desktop_stub.go"),
    ("darwin/CGO=1/无标签（-race 走这条）", "1", [], False, "desktop_stub.go"),
    ("darwin/CGO=1/-tags desktop", "1", ["desktop"], True, "desktop_darwin.go"),
]

GO_FMT = ("{{join .MFiles \",\"}}|{{join .GoFiles \",\"}}|{{join .CgoFiles \",\"}}")


def run_list(go, cgo, tags):
    env = dict(os.environ)
    env.update({
        "GOOS": "darwin",
        "GOARCH": "arm64",
        "CGO_ENABLED": cgo,
        "GOFLAGS": "",
        "GOWORK": "off",
    })
    cmd = [go, "list", "-f", GO_FMT]
    if tags:
        cmd += ["-tags", ",".join(tags)]
    cmd += ["./internal/desktopapp"]
    proc = subprocess.run(cmd, cwd=SRC, env=env, capture_output=True, text=True, timeout=180)
    if proc.returncode != 0:
        raise RuntimeError("go list 失败（CGO=%s tags=%s）：%s"
                           % (cgo, tags, (proc.stderr or proc.stdout).strip()[:400]))
    out = proc.stdout.strip().splitlines()
    if not out:
        raise RuntimeError("go list 没有输出（CGO=%s tags=%s）" % (cgo, tags))
    # cgo 文件（`import "C"` 的那些）不出现在 .GoFiles 里，而是在 .CgoFiles 里——
    # desktop_darwin.go 正是这一类。只看 GoFiles 会把"真实现已参与"误判成"没参与"。
    mfiles, gofiles, cgofiles = out[-1].split("|", 2)
    impl = [x for x in (gofiles + "," + cgofiles).split(",") if x]
    return [x for x in mfiles.split(",") if x], impl


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--go", default=None, help="go 可执行文件（默认取 PATH）")
    args = ap.parse_args()

    go = args.go or shutil.which("go")
    if not go:
        print("错误：找不到 go，用 --go 指定", file=sys.stderr)
        return 2

    failures = []
    print("== macOS 菜单栏文件门控（.m 只该在 desktop+cgo 里参与）")
    for label, cgo, tags, want_m, want_impl in CASES:
        try:
            mfiles, gofiles = run_list(go, cgo, tags)
        except Exception as exc:  # noqa: BLE001
            print("  ❌ %-38s %s" % (label, exc))
            failures.append(label)
            continue
        has_m = "desktop_darwin.m" in mfiles
        impl_ok = want_impl in gofiles
        stub_present = "desktop_stub.go" in gofiles
        ok = (has_m == want_m) and impl_ok and (not stub_present if want_m else stub_present)
        print("  %s %-38s .m=%-5s 实现=%-22s stub=%s"
              % ("✅" if ok else "❌", label, has_m, want_impl, stub_present))
        if not ok:
            failures.append(label)

    if failures:
        print("\n失败：%s" % "、".join(failures))
        print("提示：`desktop_darwin.m` 顶部必须有 `//go:build desktop && cgo`；"
              "`desktop_stub.go` 的约束必须是 `!((desktop && windows) || (desktop && darwin && cgo))`。")
        return 1
    print("\n结论：通过（4 种构建各自拿到正确的实现，且 .m 不会漏进 cgo 关闭的构建）")
    return 0


if __name__ == "__main__":
    sys.exit(main())
