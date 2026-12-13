#!/usr/bin/env python3
"""`setup.sh` 与 `setup.ps1` 的等价性对拍（跨脚本契约测试）。

两个安装器面向不同平台，**文件布局必须不同**（PowerShell 用 `.ps1` 启动器、
`$env:NAME = 'v'` 的环境文件），但"同样的动作得到同样结果"这一点必须一致：

- 同一网关 + 同一选择下，Codex `config.toml` 的语义字段相同；
- 模型目录 JSON 相同（含 priority 排序、窗口/输出上限、模态）；
- OmO `models.json` 相同；
- Claude 环境变量集合与其值相同；
- 备份清单格式相同（TSV 三列、`existed/absent` 语义），恢复后都能逐字节回到安装前；
- 失败分支的退出码非 0。

对拍方式是"双胞胎目录"：两个 HOME 用完全相同的种子文件，一个跑 sh、一个跑 ps1，
再把产物归一化（剥掉路径、剥掉平台专有语法）后逐项比较。

用法：
    python3 tests/setup/parity.py                 # Windows 上自动找 bash.exe / powershell.exe
    python3 tests/setup/parity.py --keep          # 保留临时目录
    python3 tests/setup/parity.py --bash /bin/bash --powershell pwsh
"""

import argparse
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
import tomllib
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent.parent
SETUP_SH = ROOT / "docs" / "assets" / "baseline" / "setup.sh"
SETUP_PS1 = ROOT / "docs" / "assets" / "baseline" / "setup.ps1"
MOCK = HERE / "mock_gateway.py"
MODEL = "GLM-5.3-TokenPlan"

SEED_CONFIG = (
    "# 用户自己的配置，安装器必须保留\n"
    'model = "gpt-4o"\n'
    'approval_policy = "on-request"\n'
    "\n"
    "[profiles.work]\n"
    'model = "gpt-5-codex"\n'
)

results = []


def check(name, ok, detail=""):
    results.append((name, ok, detail))
    mark = "ok  " if ok else "FAIL"
    print(f"  {mark} {name}" + (f"（{detail}）" if detail and not ok else ""))


def digest(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def snapshot(home, exclude=()):
    """把目录变成 {相对路径: sha256}，用于"恢复后逐字节一致"的断言。

    `exclude` 用来跳过备份目录：备份本体是排障用的证据，恢复后仍保留是设计意图，
    计入比较会让"恢复到安装前"这条断言永远为假。
    """
    tree = {}
    for path in sorted(Path(home).rglob("*")):
        if not path.is_file():
            continue
        relative = str(path.relative_to(home)).replace(os.sep, "/")
        if any(relative.startswith(prefix) for prefix in exclude):
            continue
        tree[relative] = digest(path)
    return tree


def start_gateway(work):
    port_file = work / "gateway.port"
    process = subprocess.Popen([sys.executable, str(MOCK), "--port-file", str(port_file)])
    for _ in range(200):
        if port_file.exists():
            port = port_file.read_text(encoding="utf-8").strip()
            if port:
                return process, f"http://127.0.0.1:{port}"
        time.sleep(0.05)
    process.kill()
    raise SystemExit("mock 网关未能启动")


def make_shim(work, bash):
    """sh 侧需要 python3 与 curl：造一个 shim 目录，运行时不依赖开发机 PATH。

    返回 POSIX 形式的路径：MSYS 的 bash 只认 `/c/...` 这种写法，把 `C:/...`
    直接塞进 PATH 会让 `command -v python3` 找不到 shim。
    """
    shim = work / "shim"
    shim.mkdir()


    def write_shim(name, target):
        path = shim / name
        # Windows 路径（C:\...）在 MSYS 里不能直接 exec，运行时用 cygpath 转换一次。
        path.write_text(
            "#!/bin/sh\n"
            f"target='{target}'\n"
            "if command -v cygpath >/dev/null 2>&1; then target=\"$(cygpath -u \"$target\")\"; fi\n"
            'exec "$target" "$@"\n',
            encoding="utf-8",
            newline="\n",
        )
        path.chmod(0o755)


    write_shim("python3", sys.executable)
    curl = shutil.which("curl")
    if curl:
        write_shim("curl", curl)
    if os.name != "nt":
        return str(shim)
    converted = subprocess.run(
        [bash, "-lc", f'printf %s "$(cygpath -u \'{shim}\')"'],
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    return converted.stdout.strip() or str(shim)


def seed(home, variant):
    """两个 HOME 的种子必须语义相同：同名内容相同，平台专有文件名各按自己的路径。"""
    (home / ".codex").mkdir(parents=True)
    (home / ".codex" / "config.toml").write_text(SEED_CONFIG, encoding="utf-8", newline="\n")
    (home / ".codefree2api").mkdir()
    (home / ".local" / "bin").mkdir(parents=True)
    if variant == "sh":
        env_file = home / ".codefree2api" / "claude-code.env"
        launcher = home / ".local" / "bin" / "claude-codefree"
        (home / ".bashrc").write_text("# user rc\n", encoding="utf-8", newline="\n")
    else:
        env_file = home / ".codefree2api" / "claude-code.env.ps1"
        launcher = home / ".local" / "bin" / "claude-codefree.ps1"
        (home / "profile.ps1").write_text("# user rc\n", encoding="utf-8", newline="\n")
    env_file.write_text("OLD_ENV=1\n", encoding="utf-8", newline="\n")
    launcher.write_text("old launcher\n", encoding="utf-8", newline="\n")


def run_sh(bash, home, origin, shim, action="4", model=MODEL):
    """在 bash 内部拼 PATH：父进程的 PATH 由 MSYS 启动时转成 POSIX 形式，可靠。"""
    (home / "tmp").mkdir(exist_ok=True)
    env = dict(os.environ)
    env.update(
        {
            "HOME": str(home),
            "CODEFREE2API_URL": origin,
            "CODEFREE2API_STATE_DIR": str(home / ".codefree2api"),
            "CODEFREE2API_ACTION": action,
            "CODEFREE2API_MODEL": model,
            "PYTHONUTF8": "1",
            "PYTHONIOENCODING": "utf-8",
            "TMPDIR": str(home / "tmp"),
        }
    )
    env.pop("CODEFREE2API_API_KEY", None)
    for name in ("GATEWAY_API_KEY", "OPENAI_API_KEY"):
        env.pop(name, None)
    command = f'export PATH="{shim}:$PATH"; exec bash "{SETUP_SH}"'
    return subprocess.run(
        [bash, "-c", command],
        env=env,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
    )


def run_ps1(powershell, home, origin, action="4", model=MODEL):
    env = dict(os.environ)
    env.update(
        {
            "HOME": str(home),
            "USERPROFILE": str(home),
            "CODEFREE2API_URL": origin,
            "CODEFREE2API_STATE_DIR": str(home / ".codefree2api"),
            "CODEFREE2API_PROFILE": str(home / "profile.ps1"),
            "CODEFREE2API_MODEL": model,
        }
    )
    for name in ("CODEFREE2API_ACTION", "CODEFREE2API_API_KEY", "GATEWAY_API_KEY", "CODEX_HOME", "OMO_HOME"):
        env.pop(name, None)
    return subprocess.run(
        [
            powershell,
            "-NoProfile",
            "-ExecutionPolicy",
            "Bypass",
            "-File",
            str(SETUP_PS1),
            "-Action",
            action,
        ],
        env=env,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
    )


def read_toml(path):
    with open(path, "rb") as handle:
        return tomllib.load(handle)


def normalize_codex(home):
    config = read_toml(home / ".codex" / "config.toml")
    if "model_catalog_json" in config:
        config["model_catalog_json"] = "<CATALOG>"
    return config


def normalize_catalog(home):
    return json.loads((home / ".codex" / "codefree2api-models.json").read_text(encoding="utf-8"))


def normalize_omo(home):
    return json.loads((home / ".omo" / "agent" / "models.json").read_text(encoding="utf-8"))


def parse_env_file(path):
    """把 sh 的 `export K=V` 与 ps1 的 `$env:K = 'V'` 归一成同一个字典。"""
    values = {}
    for line in Path(path).read_text(encoding="utf-8").splitlines():
        line = line.strip()
        match = re.match(r"^\$env:([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.+)$", line)
        if not match:
            match = re.match(r"^(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)=(.*)$", line)
        if not match:
            continue
        key, raw = match.group(1), match.group(2).strip()
        if len(raw) >= 2 and raw[0] == raw[-1] and raw[0] in "'\"":
            raw = raw[1:-1]
        values[key] = raw
    return values


def posix_to_windows(value, home_posix, home):
    if not home_posix or not value.startswith(home_posix):
        return value
    tail = value[len(home_posix):].lstrip("/")
    return str(Path(home) / tail.replace("/", os.sep)) if tail else str(home)


def manifest_rows(home, home_posix=None):
    # sh 写 active-manifest，ps1 写 active-manifest.txt：两边的"指针文件名"允许不同，
    # 但对拍的部分是清单本体（三列 TSV）的语义。
    state = home / ".codefree2api"
    pointer = next(
        (candidate for candidate in (state / "active-manifest.txt", state / "active-manifest") if candidate.exists()),
        None,
    )
    if pointer is None:
        raise AssertionError("找不到备份清单指针")
    path = Path(pointer.read_text(encoding="utf-8").strip())
    rows = []
    for line in path.read_text(encoding="utf-8").splitlines():
        if not line.strip():
            continue
        parts = line.split("\t")
        if len(parts) != 3:
            raise AssertionError(f"清单行不是三列：{line!r}")
        target, state, backup = parts
        # sh 的清单里记的是 MSYS 的 POSIX 路径（/tmp/...），需要折算回同一个 HOME。
        target_win = posix_to_windows(target, home_posix, home)
        backup_win = posix_to_windows(backup, home_posix, home)
        target_path = Path(target_win)
        relative = target_path.relative_to(home).as_posix() if target_path.is_relative_to(home) else target
        rows.append((relative, state, backup_win))
    return rows


def main():
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8", errors="replace")
    parser = argparse.ArgumentParser()
    parser.add_argument("--keep", action="store_true")
    parser.add_argument("--bash", default=None)
    parser.add_argument("--powershell", default=None)
    args = parser.parse_args()

    bash = args.bash or shutil.which("bash") or shutil.which("bash.exe") or r"C:\Program Files\Git\bin\bash.exe"
    # PowerShell 三个候选：Windows 上是 powershell.exe；Linux/macOS 的 runner 只有 pwsh（PowerShell 7）。
    # 只探测一个名字会在 Linux 上把"工具没装"变成"用例失败"——那两件事的结论完全不同。
    powershell = args.powershell
    if powershell is None:
        for candidate in ("powershell", "pwsh", "powershell.exe"):
            found = shutil.which(candidate)
            if found:
                powershell = found
                break
    if powershell is None:
        powershell = ""
    missing = []
    if not Path(bash).exists() and shutil.which(bash) is None:
        missing.append("bash")
    if not powershell or (shutil.which(powershell) is None and not Path(powershell).exists()):
        missing.append("powershell/pwsh")
    if missing:
        # 退出码 3 = "本环境跑不了"，与 check-package-smoke.py 同一约定；
        # uc-coverage.py 会把 3 记成"环境跳过"而不是失败。
        print("跳过：本环境缺少 " + "、".join(missing) + "，无法做 sh/ps1 对等验证")
        raise SystemExit(3)

    if os.name != "nt":
        # sh/ps1 对拍的前提是两个安装器**都**面向当前系统。ps1 是给 Windows 的
        # （`$env:USERPROFILE`、`-Action` 参数、PowerShell 启动器），在 macOS 上跑它
        # 得到的差异全是平台差异，不是"两个安装器不一致"。所以本机跑不了，如实退 3。
        print("跳过：sh/ps1 对等只在 Windows 上有意义，当前系统 %s 无 ps1 目标环境" % sys.platform)
        raise SystemExit(3)

    work = Path(tempfile.mkdtemp(prefix="cf2api-parity-"))
    gateway, origin = start_gateway(work)
    print(f"mock 网关：{origin}")
    print(f"临时目录：{work}")
    try:
        home_sh = work / "sh"
        home_ps1 = work / "ps1"
        seed(home_sh, "sh")
        seed(home_ps1, "ps1")
        before_sh = snapshot(home_sh, exclude=(".codefree2api/backups/",))
        before_ps1 = snapshot(home_ps1, exclude=(".codefree2api/backups/",))
        shim = make_shim(work, bash)
        sh_posix_home = subprocess.run(
            [bash, "-c", f'printf %s "$(cygpath -u \'{home_sh}\')"'],
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
        ).stdout.strip()

        print("\n== A 安装（sh ACTION=4 / ps1 -Action 4）")
        sh_result = run_sh(bash, home_sh, origin, shim)
        ps1_result = run_ps1(powershell, home_ps1, origin)
        check("A1 sh 退出码 0", sh_result.returncode == 0, sh_result.stderr[-400:])
        check("A2 ps1 退出码 0", ps1_result.returncode == 0, (ps1_result.stderr or ps1_result.stdout)[-400:])

        print("\n== B Codex 配置语义")
        codex_sh = normalize_codex(home_sh)
        codex_ps1 = normalize_codex(home_ps1)
        check("B1 根键（model/provider/catalog）一致", codex_sh == codex_ps1, f"{codex_sh} vs {codex_ps1}")
        provider_sh = codex_sh.get("model_providers", {}).get("codefree2api", {})
        provider_ps1 = codex_ps1.get("model_providers", {}).get("codefree2api", {})
        check("B2 provider 表一致", provider_sh == provider_ps1, f"{provider_sh} vs {provider_ps1}")
        check(
            "B3 wire_api 均为 responses",
            provider_sh.get("wire_api") == "responses" == provider_ps1.get("wire_api"),
        )
        check(
            "B4 base_url 均为 <网关>/v1",
            provider_sh.get("base_url") == f"{origin}/v1" == provider_ps1.get("base_url"),
            f"{provider_sh.get('base_url')} / {provider_ps1.get('base_url')}",
        )
        check(
            "B5 用户自定义表被保留",
            codex_sh.get("profiles", {}).get("work", {}).get("model") == "gpt-5-codex"
            and codex_ps1.get("profiles", {}).get("work", {}).get("model") == "gpt-5-codex",
        )
        check("B6 用户根键被保留", codex_sh.get("approval_policy") == "on-request" == codex_ps1.get("approval_policy"))

        print("\n== C 模型目录 JSON")
        catalog_sh = normalize_catalog(home_sh)
        catalog_ps1 = normalize_catalog(home_ps1)
        check("C1 目录条目数一致", len(catalog_sh["models"]) == len(catalog_ps1["models"]) == 2)
        check("C2 目录内容逐字段一致", catalog_sh == catalog_ps1, "首个差异字段见 --keep 现场")
        check(
            "C3 选中模型排第一且 priority=1",
            catalog_sh["models"][0]["slug"] == MODEL == catalog_ps1["models"][0]["slug"]
            and catalog_sh["models"][0]["priority"] == 1 == catalog_ps1["models"][0]["priority"],
        )

        print("\n== D OmO 配置")
        omo_sh = normalize_omo(home_sh)
        omo_ps1 = normalize_omo(home_ps1)
        check("D1 OmO models.json 完全一致", omo_sh == omo_ps1)
        check(
            "D2 baseUrl 指向网关",
            omo_sh["providers"]["openai"]["baseUrl"] == f"{origin}/v1" == omo_ps1["providers"]["openai"]["baseUrl"],
        )
        check(
            "D3 白名单与模型条目数一致",
            omo_sh["providers"]["openai"]["whitelist"] == omo_ps1["providers"]["openai"]["whitelist"],
        )

        print("\n== E Claude 环境变量")
        env_sh = parse_env_file(home_sh / ".codefree2api" / "claude-code.env")
        env_ps1 = parse_env_file(home_ps1 / ".codefree2api" / "claude-code.env.ps1")
        check("E1 变量集合一致", sorted(env_sh) == sorted(env_ps1), f"{sorted(env_sh)} vs {sorted(env_ps1)}")
        differing = {key: (env_sh.get(key), env_ps1.get(key)) for key in env_sh if env_sh.get(key) != env_ps1.get(key)}
        check("E2 变量值一致", not differing, str(differing))
        check("E3 上下文上限取上游值", env_sh.get("CLAUDE_CODE_MAX_CONTEXT_TOKENS") == "131072" == env_ps1.get("CLAUDE_CODE_MAX_CONTEXT_TOKENS"))

        print("\n== F 备份清单格式")
        rows_sh = manifest_rows(home_sh, sh_posix_home)
        rows_ps1 = manifest_rows(home_ps1)
        check("F1 sh 清单可解析为三列", all(len(row) == 3 for row in rows_sh))
        check("F2 ps1 清单可解析为三列", all(len(row) == 3 for row in rows_ps1))
        common_sh = {row[0]: row[1] for row in rows_sh if row[0].startswith((".codex/", ".omo/"))}
        common_ps1 = {row[0]: row[1] for row in rows_ps1 if row[0].startswith((".codex/", ".omo/"))}
        check(
            "F3 共同目标的记录一致（codex/omo）",
            common_sh == common_ps1,
            f"{common_sh} vs {common_ps1}",
        )
        check(
            "F4 安装前已存在的目标记为 existed、新增的记为 absent",
            common_sh.get(".codex/config.toml") == "existed"
            and common_ps1.get(".codex/config.toml") == "existed"
            and common_sh.get(".codex/codefree2api-models.json") == "absent"
            and common_ps1.get(".codex/codefree2api-models.json") == "absent",
            f"{common_sh} vs {common_ps1}",
        )
        check(
            "F5 备份副本与安装前逐字节一致",
            all(digest(Path(row[2])) == before_sh[row[0]] for row in rows_sh if row[1] == "existed" and row[0] in before_sh)
            and all(digest(Path(row[2])) == before_ps1[row[0]] for row in rows_ps1 if row[1] == "existed" and row[0] in before_ps1),
        )

        print("\n== G 恢复（sh ACTION=9 / ps1 -Action 9）")
        sh_restore = run_sh(bash, home_sh, origin, shim, action="9")
        ps1_restore = run_ps1(powershell, home_ps1, origin, action="9")
        check("G1 sh 恢复退出码 0", sh_restore.returncode == 0, sh_restore.stderr[-300:])
        check("G2 ps1 恢复退出码 0", ps1_restore.returncode == 0, (ps1_restore.stderr or ps1_restore.stdout)[-300:])
        after_sh = snapshot(home_sh, exclude=(".codefree2api/backups/",))
        after_ps1 = snapshot(home_ps1, exclude=(".codefree2api/backups/",))
        check("G3 sh 恢复到安装前状态（逐字节）", after_sh == before_sh, str(set(after_sh.items()) ^ set(before_sh.items()))[:400])
        check("G4 ps1 恢复到安装前状态（逐字节）", after_ps1 == before_ps1, str(set(after_ps1.items()) ^ set(before_ps1.items()))[:400])
        check("G5 sh 不留安装产物", "codefree2api-models.json" not in "".join(after_sh))
        check("G6 ps1 不留安装产物", "codefree2api-models.json" not in "".join(after_ps1))

        print("\n== H 失败分支一致")
        home_bad_sh = work / "bad-sh"
        home_bad_ps1 = work / "bad-ps1"
        seed(home_bad_sh, "sh")
        seed(home_bad_ps1, "ps1")
        bad_sh = run_sh(bash, home_bad_sh, origin, shim, model="no-such-model")
        bad_ps1 = run_ps1(powershell, home_bad_ps1, origin, model="no-such-model")
        check("H1 未知模型两边都非 0", bad_sh.returncode != 0 and bad_ps1.returncode != 0)
        check(
            "H2 未知模型两边都提示模型不在目录中",
            "模型不在网关目录中" in (bad_sh.stdout + bad_sh.stderr)
            and "模型不在网关目录中" in (bad_ps1.stdout + bad_ps1.stderr),
            (bad_sh.stdout + bad_sh.stderr)[-200:] + " | " + (bad_ps1.stdout + bad_ps1.stderr)[-200:],
        )
        check(
            "H3 失败不覆盖用户配置",
            (home_bad_sh / ".codex" / "config.toml").read_text(encoding="utf-8") == SEED_CONFIG
            and (home_bad_ps1 / ".codex" / "config.toml").read_text(encoding="utf-8") == SEED_CONFIG,
        )
    finally:
        gateway.kill()
        if args.keep:
            print(f"\n保留临时目录：{work}")
        else:
            shutil.rmtree(work, ignore_errors=True)

    failed = [name for name, ok, _ in results if not ok]
    print(f"\n通过 {len(results) - len(failed)} 项，失败 {len(failed)} 项")
    if failed:
        print("失败项：" + "、".join(failed))
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
