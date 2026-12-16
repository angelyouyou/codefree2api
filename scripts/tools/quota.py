# -*- coding: utf-8 -*-
"""查询上游 SRD Cloud 的 token 额度（只读）。

分析见 docs/analysis/upstream-quota-billing.md：额度按 5 小时 + 7 天双窗口计，单位是 token，
且只在工作日 08:30–17:30（Asia/Shanghai）内生效；非工作时间返回 BYPASSED/OUTSIDE_WORK_TIME，
此时不拦也不计。

用法：
    python3 scripts/tools/quota.py            # 人类可读
    python3 scripts/tools/quota.py --json     # 原始 JSON（管道给 jq）
    python3 scripts/tools/quota.py --auth /path/to/codefree-auth.json

只发一个 GET，不改状态、不消耗额度。签名密钥与网关同一个，通过 .env 或环境变量
CODEFREE_SIGNING_SECRET 提供，禁止在脚本或配置里写默认密钥。
"""
import argparse
import base64
import hashlib
import hmac
import json
import os
import secrets
import sys
import time
import urllib.error
import urllib.request
from datetime import datetime
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import layout  # noqa: E402  scripts/layout.py 是版本与路径的唯一来源

DEFAULT_BASE = "https://www.srdcloud.cn"
QUOTA_PATH = "/api/aebackend/quota/v1/me"
CLIENT_VERSION = layout.client_version()


def _apply_env_file(path):
    """解析 .env 并补进 os.environ；真实环境变量优先。"""
    for raw in path.read_text(encoding="utf-8").splitlines():
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith("export "):
            line = line[7:].lstrip()
        key, sep, value = line.partition("=")
        key = key.strip()
        if not sep or not key or key[0].isdigit() or not all(c.isalnum() or c == "_" for c in key):
            continue
        value = value.strip()
        if len(value) >= 2 and value[0] == value[-1] and value[0] in "'\"":
            value = value[1:-1]
        elif "#" in value:
            value = value.split("#", 1)[0].strip()
        os.environ.setdefault(key, value)


def _running_in_ci():
    """CI 只用环境变量，不读取工作区 .env。"""
    for key in ("CI", "GITHUB_ACTIONS"):
        value = os.environ.get(key, "").strip().lower()
        if value and value not in ("0", "false", "no"):
            return True
    return False


def load_dotenv(extra_dirs=()):
    """加载第一个存在的 .env（本地开发；CI 下跳过）。"""
    if _running_in_ci():
        return
    candidates = []
    explicit = os.environ.get("CODEFREE_ENV_FILE")
    if explicit:
        candidates.append(Path(explicit))
    candidates.append(Path.cwd() / ".env")
    candidates.append(Path(__file__).resolve().parents[2] / ".env")
    candidates.extend(Path(d) / ".env" for d in extra_dirs)
    for path in candidates:
        if path.is_file():
            _apply_env_file(path)
            return


def default_auth_path():
    """按平台给出网关的凭据文件位置（与 internal/platform 的 datadir 一致）。"""
    if sys.platform == "darwin":
        return Path.home() / "Library/Application Support/codefree2api/codefree-auth.json"
    if sys.platform.startswith("win"):
        return Path(os.environ.get("APPDATA", Path.home())) / "codefree2api/codefree-auth.json"
    return Path(os.environ.get("XDG_CONFIG_HOME", Path.home() / ".config")) / "codefree2api/codefree-auth.json"


def sign(app_id, secret_b64, method, path):
    key = base64.b64decode(secret_b64)
    ts = str(int(time.time()))
    nonce = secrets.token_hex(16)
    msg = "\n".join([method.upper(), app_id, ts, nonce])
    sig = base64.b64encode(hmac.new(key, msg.encode(), hashlib.sha256).digest()).decode()
    return ts, nonce, sig


def fetch_quota(auth_path, base, secret_b64, timeout):
    cred = json.loads(Path(auth_path).read_text(encoding="utf-8"))
    app_id = cred["client_id"]
    ts, nonce, sig = sign(app_id, secret_b64, "GET", QUOTA_PATH)
    req = urllib.request.Request(base + QUOTA_PATH, method="GET")
    headers = {
        "Accept": "application/json",
        "User-Agent": "codefree-o/1.0.0",
        "Clienttype": "codefree-o",
        "Clientversion": CLIENT_VERSION,
        "userId": str(cred.get("user_id", "")),
        "projectId": "0",
        "X-Trace-Id": secrets.token_hex(8),
        "X-Cf-AppId": app_id,
        "X-Cf-Timestamp": ts,
        "X-Cf-Nonce": nonce,
        "X-Cf-Signature": sig,
        "X-Cf-Token": cred["cf_token"],
    }
    # 额度接口与 chat 不同，必须带 Bearer；只带 X-Cf-Token 会 406。
    if cred.get("access_token"):
        headers["Authorization"] = "Bearer " + cred["access_token"]
    for k, v in headers.items():
        req.add_header(k, v)
    # 环境里的系统代理可能挡路（macOS 上 urllib 会读系统代理设置），这里强制直连。
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    try:
        with opener.open(req, timeout=timeout) as resp:
            return json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as e:
        body = e.read().decode("utf-8", "replace")
        raise SystemExit(f"上游返回 {e.code}：{body[:400]}\n"
                         f"（406 通常是凭据过期，重新登录网关后再试；401 检查 access_token）")


def fmt_int(n):
    if not isinstance(n, (int, float)):
        return "—"
    if n >= 100_000_000:
        return f"{n / 100_000_000:.2f} 亿"
    if n >= 10_000:
        return f"{n / 10_000:.1f} 万"
    return str(n)


def fmt_time(s):
    if not s:
        return "—"
    try:
        dt = datetime.fromisoformat(s.replace("Z", "+00:00"))
    except ValueError:
        return s
    return dt.astimezone().strftime("%m-%d %H:%M")


def window_line(name, w):
    if not w:
        return f"  {name:<4} —"
    status = w.get("status", "—")
    used, limit = w.get("used"), w.get("limit")
    pct = w.get("usagePercent")
    pct_s = f"{pct}%" if pct is not None else "—"
    extra = ""
    if status == "NOT_STARTED":
        extra = "（本窗口从发送第一条消息开始计时）"
    elif w.get("resetAt"):
        extra = f"，重置于 {fmt_time(w['resetAt'])}"
    return (f"  {name:<4} {status:<12} {fmt_int(used):>10} / {fmt_int(limit):<10} "
            f"已用 {pct_s:>4}{extra}")


def render(q):
    level = (q.get("level") or {}).get("displayName") or (q.get("level") or {}).get("level") or "—"
    status, reason = q.get("quotaStatus", "—"), q.get("statusReason")
    work = q.get("quotaWorkTime") or {}
    lines = [
        f"等级 {level}" + ("（VIP）" if q.get("vip") else ""),
        f"状态 {status}" + (f" / {reason}" if reason else ""),
    ]
    if status == "BYPASSED" and reason == "OUTSIDE_WORK_TIME":
        lines.append("     → 当前不在工作时间内：额度不生效，也不计入")
    elif status == "BYPASSED" and reason == "VIP":
        lines.append("     → VIP：不限量")
    elif status == "DEGRADED":
        lines.append("     → 额度服务降级，暂不可读")
    if work:
        lines.append(f"工作时间 {work.get('startTime', '—')}–{work.get('endTime', '—')} "
                     f"({work.get('timeZone', '—')})，仅工作日生效")
    lines.append(window_line("5H", q.get("fiveHour")))
    lines.append(window_line("7D", q.get("sevenDay")))
    if q.get("canUpgrade"):
        nxt = (q.get("nextLevel") or {}).get("displayName") or q.get("nextLevel")
        lines.append(f"可升级 → {nxt or '更高等级'}")
    if q.get("gradingPending"):
        lines.append("等级评定中")
    return "\n".join(lines)


def main():
    ap = argparse.ArgumentParser(description="查询上游 token 额度（只读）")
    ap.add_argument("--auth", default=str(default_auth_path()), help="codefree-auth.json 路径")
    ap.add_argument("--base", default=DEFAULT_BASE, help="上游根地址")
    ap.add_argument("--json", action="store_true", help="原样输出 JSON")
    ap.add_argument("--timeout", type=float, default=20.0)
    args = ap.parse_args()

    load_dotenv([Path(args.auth).parent])
    secret = os.environ.get("CODEFREE_SIGNING_SECRET")
    if not secret:
        raise SystemExit("缺少 CODEFREE_SIGNING_SECRET：请写入 .env 或设置环境变量（须与网关一致）")
    if not Path(args.auth).is_file():
        raise SystemExit(f"找不到凭据文件：{args.auth}\n（先启动网关并登录一次，或用 --auth 指定）")
    quota = fetch_quota(args.auth, args.base.rstrip("/"), secret, args.timeout)
    print(json.dumps(quota, ensure_ascii=False, indent=2) if args.json else render(quota))


if __name__ == "__main__":
    main()
