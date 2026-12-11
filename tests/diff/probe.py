# -*- coding: utf-8 -*-
"""对着一个已启动的网关跑固定请求矩阵，把结果打成 JSON。

只做"取事实"这一件事：每个用例记录状态码、内容类型、归一化后的响应体，
后续由 ``compare.py`` 负责判断"该相等的地方是否相等"。
"""
import argparse
import json
import sys
import urllib.error
import urllib.request

TIMEOUT = 30


def normalize_body(raw: bytes) -> dict:
    """把响应体压成便于比较的形态：JSON 保留结构，其它只留长度前缀与首行。"""
    text = raw.decode("utf-8", "replace")
    stripped = text.strip()
    if stripped.startswith("{") or stripped.startswith("["):
        try:
            return {"kind": "json", "value": json.loads(stripped)}
        except ValueError:
            pass
    if stripped.startswith("<"):
        return {"kind": "html", "length": len(raw)}
    return {"kind": "text", "text": text[:400]}


def call(base: str, method: str, path: str, body=None, headers=None) -> dict:
    data = None
    request_headers = {"Accept": "*/*"}
    if body is not None:
        data = json.dumps(body).encode("utf-8") if not isinstance(body, bytes) else body
        request_headers["Content-Type"] = "application/json"
    request_headers.update(headers or {})
    request = urllib.request.Request(base + path, data=data, headers=request_headers, method=method)
    try:
        with urllib.request.urlopen(request, timeout=TIMEOUT) as response:
            return {
                "status": response.status,
                "content_type": response.headers.get("Content-Type", ""),
                "body": normalize_body(response.read()),
            }
    except urllib.error.HTTPError as error:
        return {
            "status": error.code,
            "content_type": error.headers.get("Content-Type", "") if error.headers else "",
            "body": normalize_body(error.read()),
        }
    except Exception as error:  # noqa: BLE001 - 网络层错误也要如实记录
        return {"status": None, "error": f"{type(error).__name__}: {error}"}


CASES = [
    ("healthz", "GET", "/healthz", None),
    ("models", "GET", "/v1/models", None),
    ("models_query", "GET", "/v1/models?limit=1", None),
    ("chat_bad_json", "POST", "/v1/chat/completions", b"{not json"),
    ("chat_unknown_model", "POST", "/v1/chat/completions", {
        "model": "definitely-not-a-model",
        "messages": [{"role": "user", "content": "hi"}],
    }),
    ("chat_missing_model", "POST", "/v1/chat/completions", {
        "messages": [{"role": "user", "content": "hi"}],
    }),
    ("chat_missing_messages", "POST", "/v1/chat/completions", {"model": "{model}"}),
    ("messages_missing_model", "POST", "/v1/messages", {
        "max_tokens": 8,
        "messages": [{"role": "user", "content": "hi"}],
    }),
    ("responses_missing_model", "POST", "/v1/responses", {"input": "hi"}),
    # 未授权时的 502：两边都应给 upstream_auth_required（不触发真实上游调用）。
    ("chat_no_auth", "POST", "/v1/chat/completions", {
        "model": "{model}",
        "messages": [{"role": "user", "content": "hi"}],
    }),
    ("messages_no_auth", "POST", "/v1/messages", {
        "model": "{model}",
        "max_tokens": 8,
        "messages": [{"role": "user", "content": "hi"}],
    }),
    ("chat_wrong_method", "GET", "/v1/chat/completions", None),
    ("messages_bad_json", "POST", "/v1/messages", b"{"),
    ("responses_bad_json", "POST", "/v1/responses", b"{"),
    ("responses_get_missing", "GET", "/v1/responses/resp_does_not_exist", None),
    ("responses_delete_missing", "DELETE", "/v1/responses/resp_does_not_exist", None),
    ("console_index", "GET", "/console", None),
    ("console_deeplink", "GET", "/console/models", None),
    ("console_app_js", "GET", "/console/app.js", None),
    ("console_aliases", "GET", "/console/api/aliases", None),
    ("console_aliases_unknown_target", "PUT", "/console/api/aliases", {
        "aliases": {"x": "no-such-model"},
    }),
    ("console_aliases_empty_target", "PUT", "/console/api/aliases", {
        "aliases": {"x": ""},
    }),
    ("console_model", "GET", "/console/api/model", None),
    ("console_responses", "GET", "/console/api/responses", None),
    ("console_request", "GET", "/console/api/request", None),
    ("console_refresh", "POST", "/console/api/models/refresh", None),
    ("console_api_unknown_post", "POST", "/console/api/nope", None),
    ("unknown_path", "GET", "/nope", None),
    ("setup_sh", "GET", "/setup.sh", None),
    ("setup_ps1", "GET", "/setup.ps1", None),
    ("setup_sh_foreign_host", "GET", "/setup.sh", None, {"Host": "evil.example"}),
    ("options_chat", "OPTIONS", "/v1/chat/completions", None),
]


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base", required=True, help="网关根地址，如 http://127.0.0.1:17990")
    parser.add_argument("--out", help="结果写入的 JSON 文件；缺省打印到 stdout")
    parser.add_argument("--only", help="只跑名字里包含该子串的用例")
    parser.add_argument(
        "--model",
        default="GLM-5.3",
        help="{model} 占位符的取值；两边内置目录不同，各自传自己的 canonical ID",
    )
    args = parser.parse_args()

    results = {}
    for case in CASES:
        name, method, path, body = case[0], case[1], case[2], case[3]
        headers = case[4] if len(case) > 4 else None
        if args.only and args.only not in name:
            continue
        if isinstance(body, dict):
            body = json.loads(json.dumps(body).replace("{model}", args.model))
        results[name] = call(args.base, method, path, body, headers)

    payload = json.dumps(results, ensure_ascii=False, indent=2, sort_keys=True)
    if args.out:
        with open(args.out, "w", encoding="utf-8", newline="\n") as handle:
            handle.write(payload + "\n")
    else:
        print(payload)
    return 0


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    raise SystemExit(main())
