# -*- coding: utf-8 -*-
"""在一个已构建好的本机制品上跑固定的黑盒请求矩阵，产出可跨平台对拍的快照。

为什么要单独一层：`tests/diff/probe.py` 只会"对着某个地址取事实"，它不知道
怎么起服务、怎么挑端口、怎么等 `/healthz`。跨平台对拍需要**同一份矩阵、同一个流程**
在三台 runner 上各跑一遍，否则比出来的差异分不清是产品差异还是流程差异。

产出的 JSON 是 `{"_host": {...}, "_generated_at": "...", "cases": {用例: 响应}}`：
外层元数据说明"这是哪台机器跑的"，内层 `cases` 与 `probe.py` 的原始输出逐字一致。

用法：
    python scripts/ops/probe-platform.py --bin dist/bin/darwin-arm64/codefree2api-server
    python scripts/ops/probe-platform.py --bin dist/bin/windows-amd64/codefree2api-server.exe \
        --out dist/reports/parity/probe-windows.json
"""
import argparse
import json
import os
import platform
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request

# 脚本位于 scripts/<子目录>/，公共模块 layout.py 仍在 scripts/：把上一级加入 sys.path。
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import layout

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import layout  # noqa: E402  scripts/layout.py 是路径唯一来源，各脚本不再自己拼 ROOT

ROOT = layout.ROOT
PROBE = os.path.join(ROOT, "tests", "diff", "probe.py")


def free_port():
    """让内核挑一个空闲端口：三个 runner 同时跑也不会撞车。"""
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def fetch(url, timeout=2.0):
    with urllib.request.urlopen(url, timeout=timeout) as response:
        return response.status, response.read()


def wait_ready(base, proc, deadline=45.0):
    """等服务真的可连；进程提前退出时立刻失败（否则会白等 45 秒才报超时）。"""
    end = time.time() + deadline
    while time.time() < end:
        if proc.poll() is not None:
            return False, "进程提前退出（exit=%s）" % proc.returncode
        try:
            status, _ = fetch(base + "/healthz")
            if status == 200:
                return True, ""
        except OSError:
            pass
        time.sleep(0.2)
    return False, "等待 /healthz 超时（%.0fs）" % deadline


def list_models(base):
    """取内置目录：三平台上是同一份，用它确定 {model} 占位符并核对 /v1/models 条数。"""
    status, body = fetch(base + "/v1/models")
    payload = json.loads(body.decode("utf-8"))
    models = payload.get("data") or []
    if status != 200 or not models:
        raise SystemExit("/v1/models 返回 %s、%d 条，无法继续" % (status, len(models)))
    return models


def main():
    parser = argparse.ArgumentParser(description="跨平台黑盒探测快照")
    parser.add_argument("--bin", required=True, help="本机构建出的 server 制品路径")
    parser.add_argument("--out", help="输出 JSON；缺省 dist/reports/parity/probe-<system>.json")
    parser.add_argument("--python", default=sys.executable, help="运行 probe.py 的解释器")
    args = parser.parse_args()

    binary = os.path.abspath(args.bin)
    if not os.path.exists(binary):
        print("找不到制品：%s（先构建本机目标）" % binary)
        return 3
    label = platform.system().lower()
    out = args.out or os.path.join(layout.parity_dir(), "probe-%s.json" % label)
    os.makedirs(os.path.dirname(os.path.abspath(out)) or ".", exist_ok=True)

    port = free_port()
    base = "http://127.0.0.1:%d" % port
    workdir = tempfile.mkdtemp(prefix="parity-")
    # 数据目录与授权文件都指到临时目录：**绝不能读到开发机上的真实登录态**，
    # 否则这台机器会带着真令牌去打上游（probe 里刻意保留了未授权 502 的用例）。
    cmd = [
        binary,
        "--listen-addr", "127.0.0.1:%d" % port,
        "--data-dir", workdir,
        "--auth-file", os.path.join(workdir, "auth.json"),
        "--sqlite-path", os.path.join(workdir, "cf.db"),
    ]
    env = dict(os.environ)
    env["CODEFREE_O_STORE"] = os.path.join(workdir, "absent.json")
    proc = subprocess.Popen(cmd, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, env=env)
    raw = os.path.join(workdir, "probe.json")
    try:
        ok, reason = wait_ready(base, proc)
        if not ok:
            print("起服务失败：%s" % reason)
            return 1
        model = list_models(base)[0]["id"]
        print("已就绪：%s（目录首项 %s）" % (base, model))
        probe = subprocess.run(
            [args.python, PROBE, "--base", base, "--model", model, "--out", raw],
            capture_output=True, text=True, timeout=180,
        )
        if probe.returncode != 0:
            print("探测失败：%s" % (probe.stderr or probe.stdout)[-800:])
            return 1
        with open(raw, encoding="utf-8") as handle:
            cases = json.load(handle)
        runtime = {"healthz_status": 200, "models_count": len(list_models(base))}
    finally:
        proc.terminate()
        exit_code = None
        try:
            exit_code = proc.wait(timeout=15)
        except subprocess.TimeoutExpired:
            proc.kill()
            exit_code = proc.wait(timeout=10)
    # 优雅退出是 SR-013-01 的一部分：Windows 上 terminate 等于强杀、退出码不可断言，
    # POSIX 上 SIGTERM 必须回 0——回不去就说明信号处理没接好，制品在这台机器上"跑得起来
    # 但停不下来"。
    runtime["exit_code"] = exit_code
    if os.name == "nt":
        runtime["shutdown"] = "terminate（Windows 无法投递 SIGTERM，退出码不断言）"
    else:
        runtime["shutdown"] = "SIGTERM"
        if exit_code != 0:
            print("优雅退出失败：SIGTERM 后退出码 %r（期望 0）" % exit_code)
            return 1

    payload = {
        "_host": {
            "system": platform.system(),
            "machine": platform.machine(),
            "release": platform.release(),
        },
        "_generated_at": time.strftime("%Y-%m-%d %H:%M"),
        "_runtime": runtime,
        "cases": cases,
    }
    with open(out, "w", encoding="utf-8", newline="\n") as handle:
        json.dump(payload, handle, ensure_ascii=False, indent=2, sort_keys=True)
        handle.write("\n")
    print("  %d 个用例的快照已写入 %s" % (len(cases), os.path.relpath(out, ROOT)))
    return 0


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    raise SystemExit(main())
