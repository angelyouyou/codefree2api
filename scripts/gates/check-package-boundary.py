#!/usr/bin/env python3
"""包边界门禁：internal 核心包不得依赖 internal/platform，也不得越过端口
直接依赖具体实现层（api/model → store、api → desktop）。

为什么需要它：`internal/platform` 是操作系统差异的唯一出口（数据目录、单实例锁、
凭据权限、托盘）。核心包一旦直接依赖它，同一份逻辑就无法在没有对应 OS 实现的地方
编译/测试，"平台无关"只是口号。

判据只认 `go list` 的真实依赖图，不认文件名或注释：
- platform 用 `-deps` 检查，间接依赖（A → B → platform）同样报红；
- store/desktop 检查直接 import，端口接口应使用 internal/contract 的记录类型，
  由 bootstrap 在装配层接具体实现。

用法：
    python scripts/gates/check-package-boundary.py [--go <go 可执行文件>] [--module-dir src]

退出码：0 通过；1 发现违例；2 环境问题（go 不可用 / 包列不出来）。
"""

import argparse
import os
import subprocess
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
PLATFORM_SUFFIX = "/internal/platform"
# 组合根与桌面壳不是业务核心：bootstrap 负责把 platform 能力注入各核心包，
# desktopapp 是带构建标签的平台外壳。它们在语义上属于可执行层，但因为要被 cmd
# 与 bootstrap 共享而放在 internal/；作为例外单独列出，避免把"核心包"判据稀释成"所有包"。
EXEMPT_SUFFIXES = (
    PLATFORM_SUFFIX,
    "/internal/bootstrap",
    "/internal/desktopapp",
)

# 具体实现层只能出现在组合根。api 与 model 通过 contract 记录/端口接口通信，
# 不能为了少写一个类型就 import store；否则 HTTP/领域层会被 SQLite 拖住。
FORBIDDEN_DIRECT = {
    "/internal/api": ("/internal/desktop", "/internal/store"),
    "/internal/model": ("/internal/store",),
}


def run_go(go, args, module_dir):
    proc = subprocess.run(
        [go] + args,
        cwd=module_dir,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    return proc.returncode, proc.stdout, proc.stderr


def main():
    parser = argparse.ArgumentParser(description="internal 核心包与 platform 层解耦检查")
    parser.add_argument("--go", default=os.environ.get("GO", "go"), help="go 可执行文件")
    parser.add_argument("--module-dir", default=os.path.join(ROOT, "src"), help="go.mod 所在目录")
    args = parser.parse_args()

    module_dir = args.module_dir
    if not os.path.isdir(module_dir):
        print("环境错误：找不到模块目录 %s" % module_dir)
        return 2

    rc, out, err = run_go(args.go, ["list", "./internal/..."], module_dir)
    if rc != 0:
        print("环境错误：`go list ./internal/...` 失败（退出码 %d）\n%s" % (rc, err.strip()))
        return 2

    packages = [line.strip() for line in out.splitlines() if line.strip()]
    core = [p for p in packages if not p.endswith(EXEMPT_SUFFIXES)]
    if not core:
        print("尚无 internal 核心包，跳过。")
        return 0

    print("检查 %d 个核心包（已排除 platform / bootstrap / desktopapp）：" % len(core))
    violations = []
    direct_violations = []
    for pkg in core:
        rc, deps_out, deps_err = run_go(args.go, ["list", "-deps", pkg], module_dir)
        if rc != 0:
            print("环境错误：`go list -deps %s` 失败（退出码 %d）\n%s" % (pkg, rc, deps_err.strip()))
            return 2
        hits = [d.strip() for d in deps_out.splitlines() if d.strip().endswith(PLATFORM_SUFFIX)]
        if hits:
            violations.append((pkg, hits))
            print("  [!!] %s" % pkg)
        else:
            print("  [ok] %s" % pkg)

        forbidden = []
        for suffix, bad_suffixes in FORBIDDEN_DIRECT.items():
            if not pkg.endswith(suffix):
                continue
            rc, imports_out, imports_err = run_go(args.go, ["list", "-f", "{{join .Imports \"\\n\"}}", pkg], module_dir)
            if rc != 0:
                print("环境错误：`go list -f Imports %s` 失败（退出码 %d）\n%s" % (pkg, rc, imports_err.strip()))
                return 2
            imports = {line.strip() for line in imports_out.splitlines() if line.strip()}
            for dep in imports:
                if dep.endswith(bad_suffixes):
                    forbidden.append(dep)
        if forbidden:
            direct_violations.append((pkg, sorted(forbidden)))

    if violations:
        print("")
        print("以下核心包直接或间接依赖了 platform 层，请改为接口/函数注入后在 cmd 层接线：")
        for pkg, hits in violations:
            print("  %s -> %s" % (pkg, ", ".join(hits)))
        return 1

    if direct_violations:
        print("")
        print("以下核心包越过了端口接口，直接 import 了具体实现层：")
        for pkg, deps in direct_violations:
            print("  %s -> %s" % (pkg, ", ".join(deps)))
        return 1

    print("")
    print("边界检查通过：%d 个核心包均与 platform/具体实现层解耦。" % len(core))
    return 0


if __name__ == "__main__":
    sys.exit(main())
