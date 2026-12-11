# -*- coding: utf-8 -*-
"""一键对拍：起两个网关 → 跑同一份请求矩阵 → 按白名单比较 → 非零码退出。

为什么要"起真进程"而不是在 Go 里调 handler：入站契约里有一半差异来自**路由层**
（mux 的 404/405、SPA 回退、Content-Type），这些在单测里是被我们自己的断言定义的，
只有真跑一遍原版才能确认"原版到底怎么回"。

用法（在仓库根）：

    python tests/diff/run.py --ref C:/path/to/codefree2api-server.exe

- 原版必须用**全新**的 `--auth-file`（不指向真实登录态），否则它会带着真 token 去打上游，
  结果不可复现；脚本默认就在临时目录里造新的。
- 两边端口自动挑空闲的，临时目录跑完即删，不污染仓库。
- ``{model}`` 占位符各传各的：两边内置模型目录不同（这是已知差异，见 §18.3）。
"""
import argparse
import json
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
DEFAULT_OURS = os.path.join(ROOT, "dist", "windows-amd64", "codefree2api-server.exe")


def free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def wait_ready(base: str, timeout: float = 30.0) -> bool:
    """等到端口能回 HTTP（任何状态码都算就绪：未授权时原版回 503）。"""
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(base + "/healthz", timeout=2):
                return True
        except urllib.error.HTTPError:
            return True
        except Exception:  # noqa: BLE001 - 进程还没起来
            time.sleep(0.2)
    return False


def first_model(base: str, fallback: str) -> str:
    """取该网关自己的第一个 canonical 模型 ID（目录不可用时退回 fallback）。"""
    try:
        with urllib.request.urlopen(base + "/v1/models", timeout=5) as response:
            payload = json.loads(response.read().decode("utf-8"))
        data = payload.get("data") or []
        if data:
            return data[0]["id"]
    except Exception:  # noqa: BLE001 - 目录 503 是原版常态
        pass
    return fallback


def run_probe(python: str, base: str, model: str, out: str) -> None:
    subprocess.run(
        [python, os.path.join(HERE, "probe.py"), "--base", base, "--model", model, "--out", out],
        check=True,
    )


def start(binary: str, args: list, env: dict) -> subprocess.Popen:
    return subprocess.Popen(
        [binary] + args,
        env=env,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        cwd=os.path.dirname(os.path.abspath(binary)) or ROOT,
    )


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--ref", required=True, help="原版可执行文件路径")
    parser.add_argument("--ours", default=DEFAULT_OURS, help="重写版可执行文件路径")
    parser.add_argument("--python", default=sys.executable, help="运行 probe/compare 的解释器")
    parser.add_argument("--expected", default=os.path.join(HERE, "expected.json"))
    parser.add_argument("--keep", action="store_true", help="保留临时目录与两边结果，便于排查")
    parser.add_argument("--ref-model", default="GLM-5.3", help="原版的 canonical 模型名")
    parser.add_argument("--ours-model", default="", help="重写版的 canonical 模型名；缺省取其目录首项")
    args = parser.parse_args()

    if not os.path.isfile(args.ref):
        print(f"原版可执行文件不存在：{args.ref}", file=sys.stderr)
        return 2
    if not os.path.isfile(args.ours):
        print(f"重写版可执行文件不存在：{args.ours}（先跑 make build）", file=sys.stderr)
        return 2

    work = tempfile.mkdtemp(prefix="codefree2api-diff-")
    ref_dir = os.path.join(work, "ref")
    ours_dir = os.path.join(work, "ours")
    os.makedirs(ref_dir)
    os.makedirs(ours_dir)

    ref_port, ours_port = free_port(), free_port()
    ref_base = f"http://127.0.0.1:{ref_port}"
    ours_base = f"http://127.0.0.1:{ours_port}"

    ref_env = dict(os.environ)
    ref_env["LOG_FILE"] = os.path.join(ref_dir, "gateway.log")
    # 原版把日志写到 LOG_FILE；不设它会在自己的目录里生成文件。
    ref_proc = start(
        args.ref,
        [
            "--listen-addr", f"127.0.0.1:{ref_port}",
            "--auth-file", os.path.join(ref_dir, "auth.json"),
            "--sqlite-path", os.path.join(ref_dir, "cf.db"),
        ],
        ref_env,
    )
    ours_proc = start(
        args.ours,
        ["-listen-addr", f"127.0.0.1:{ours_port}", "-data-dir", ours_dir],
        dict(os.environ),
    )

    try:
        if not wait_ready(ref_base):
            print("原版没有在 30s 内起来（看 LOG_FILE 指向的日志）", file=sys.stderr)
            return 2
        if not wait_ready(ours_base):
            print("重写版没有在 30s 内起来", file=sys.stderr)
            return 2

        ref_model = first_model(ref_base, args.ref_model)
        ours_model = args.ours_model or first_model(ours_base, args.ref_model)
        print(f"原版模型：{ref_model}；重写版模型：{ours_model}")

        ref_json = os.path.join(work, "ref.json")
        ours_json = os.path.join(work, "ours.json")
        run_probe(args.python, ref_base, ref_model, ref_json)
        run_probe(args.python, ours_base, ours_model, ours_json)

        return subprocess.run(
            [args.python, os.path.join(HERE, "compare.py"), ref_json, ours_json,
             "--expected", args.expected],
            check=False,
        ).returncode
    finally:
        for proc in (ref_proc, ours_proc):
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    proc.kill()
        if args.keep:
            print(f"临时目录保留在：{work}")
        else:
            shutil.rmtree(work, ignore_errors=True)


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    raise SystemExit(main())
