#!/usr/bin/env bash
set -euo pipefail
umask 077

DEFAULT_ORIGIN='http://127.0.0.1:7864'
ORIGIN="${CODEFREE2API_URL:-$DEFAULT_ORIGIN}"
ORIGIN="${ORIGIN%/}"
API_KEY="${CODEFREE2API_API_KEY:-${GATEWAY_API_KEY:-}}"
STATE_DIR="${CODEFREE2API_STATE_DIR:-$HOME/.codefree2api}"
CLAUDE_ENV_FILE="$STATE_DIR/claude-code.env"
CLAUDE_LAUNCHER="$HOME/.local/bin/claude-codefree"
OMO_DIR="${OMO_HOME:-$HOME/.omo}"
OMO_AGENT_DIR="$OMO_DIR/agent"
OMO_MODELS_JSON="$OMO_AGENT_DIR/models.json"
OMO_PLACEHOLDER_KEY="${CODEFREE2API_PLACEHOLDER_KEY:-codefree2api-local-no-auth}"

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/codefree2api-setup.XXXXXX")"
trap 'rm -rf "$TMP_DIR"' EXIT

say() { printf '%s\n' "$*"; }
warn() { printf '警告：%s\n' "$*" >&2; }
fail() { printf '错误：%s\n' "$*" >&2; exit 1; }

for required_command in curl python3; do
  command -v "$required_command" >/dev/null 2>&1 || fail "需要 ${required_command}；请安装后重试。"
done

CODEX_FOUND=0
CLAUDE_FOUND=0
OMO_FOUND=0
command -v codex >/dev/null 2>&1 && CODEX_FOUND=1
command -v claude >/dev/null 2>&1 && CLAUDE_FOUND=1
command -v omo >/dev/null 2>&1 && OMO_FOUND=1

if ! python3 -c 'import sys; raise SystemExit(0 if sys.version_info >= (3, 11) else 1)' >/dev/null 2>&1; then
  fail "需要 Python 3.11 或更高版本，以便安全合并 TOML 与模型目录。"
fi

load_gateway() {
  local health_status models_status
  health_status="$(curl -sS --connect-timeout 5 --max-time 20 \
    -o "$TMP_DIR/health.json" -w '%{http_code}' "$ORIGIN/healthz")" ||
    fail "无法连接网关 ${ORIGIN}。"
  case "$health_status" in
    200|503) ;;
    *) fail "健康检查返回 HTTP ${health_status}：$(cat "$TMP_DIR/health.json" 2>/dev/null || true)" ;;
  esac

  local auth_required
  auth_required="$(python3 - "$TMP_DIR/health.json" <<'PY'
import json, sys
try:
    with open(sys.argv[1], encoding="utf-8") as handle:
        value = json.load(handle)
except (FileNotFoundError, json.JSONDecodeError):
    value = {}
print("true" if value.get("gateway_auth_required") else "false")
PY
)"
  if [[ "$auth_required" == "true" && -z "$API_KEY" ]]; then
    if [[ -t 0 ]]; then
      printf '请输入网关 API key（输入不会回显）：' >&2
      IFS= read -r -s API_KEY
      printf '\n' >&2
    else
      fail "网关启用了鉴权。请设置 CODEFREE2API_API_KEY 或 GATEWAY_API_KEY。"
    fi
  fi
  [[ -n "$API_KEY" ]] || API_KEY="not-required"

  models_status="$(curl -sS --connect-timeout 5 --max-time 30 \
    -H "Authorization: Bearer $API_KEY" \
    -o "$TMP_DIR/models.json" -w '%{http_code}' "$ORIGIN/v1/models")"
  case "$models_status" in
    200) ;;
    401|403) fail "网关 API key 无效，或未授权访问 /v1/models。" ;;
    *) fail "/v1/models 返回 HTTP ${models_status}：$(cat "$TMP_DIR/models.json" 2>/dev/null || true)" ;;
  esac

  python3 - "$TMP_DIR/models.json" >"$TMP_DIR/model-ids.txt" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as handle:
    payload = json.load(handle)
models = payload.get("data") if isinstance(payload, dict) else None
for item in models or []:
    if isinstance(item, dict) and isinstance(item.get("id"), str) and item["id"].strip():
        print(item["id"].strip())
PY
  [[ -s "$TMP_DIR/model-ids.txt" ]] || fail "网关没有返回可用模型。"
}

choose_model() {
  local requested="${CODEFREE2API_MODEL:-}"
  if [[ -n "$requested" ]]; then
    if ! python3 - "$TMP_DIR/model-ids.txt" "$requested" <<'PY'
import sys
ids = [line.strip() for line in open(sys.argv[1], encoding="utf-8") if line.strip()]
raise SystemExit(0 if sys.argv[2] in ids else 1)
PY
    then
      fail "模型不在网关目录中：$requested"
    fi
    printf '%s\n' "$requested"
    return
  fi
  if [[ -t 0 ]]; then
    local index=1 id
    say "可用模型：" >&2
    while IFS= read -r id; do
      printf '  %d) %s\n' "$index" "$id" >&2
      index=$((index + 1))
    done <"$TMP_DIR/model-ids.txt"
    printf '选择主模型编号 [1]：' >&2
    IFS= read -r choice
    choice="${choice:-1}"
    [[ "$choice" =~ ^[0-9]+$ ]] || fail "模型编号无效。"
    local model_count
    model_count="$(wc -l <"$TMP_DIR/model-ids.txt" | tr -d ' ')"
    (( choice >= 1 && choice <= model_count )) || fail "模型编号超出范围。"
    sed -n "${choice}p" "$TMP_DIR/model-ids.txt"
  else
    sed -n '1p' "$TMP_DIR/model-ids.txt"
  fi
}

manifest_path() {
  # 用普通文件存"当前清单路径"，而不是符号链接：
  # Windows 的 ln -s 会被模拟成复制，复制一份空清单等于把指针弄丢；
  # 普通文件在三平台行为一致，也照样能用 chmod 600 保护。
  [[ -f "$STATE_DIR/active-manifest" ]] || return 0
  local recorded
  recorded="$(cat "$STATE_DIR/active-manifest" 2>/dev/null || true)"
  [[ -n "$recorded" ]] && printf '%s\n' "$recorded"
  return 0
}

ensure_manifest() {
  mkdir -p "$STATE_DIR/backups"
  chmod 700 "$STATE_DIR" "$STATE_DIR/backups"
  local current
  current="$(manifest_path || true)"
  if [[ -n "$current" && -f "$current" ]]; then
    MANIFEST="$current"
    return
  fi
  local stamp
  stamp="$(date '+%Y%m%d-%H%M%S')-$$"
  MANIFEST="$STATE_DIR/backups/install-$stamp.tsv"
  : >"$MANIFEST"
  chmod 600 "$MANIFEST"
  printf '%s\n' "$MANIFEST" >"$STATE_DIR/active-manifest"
  chmod 600 "$STATE_DIR/active-manifest"
}

record_original() {
  local target="$1"
  ensure_manifest
  if awk -F '\t' -v target="$target" '$1 == target { found=1 } END { exit(found ? 0 : 1) }' "$MANIFEST"; then
    return
  fi
  local backup="-"
  if [[ -e "$target" ]]; then
    backup="$STATE_DIR/backups/$(date '+%Y%m%d-%H%M%S')-$(printf '%s' "$target" | cksum | awk '{print $1}').bak"
    cp -p "$target" "$backup"
    chmod 600 "$backup"
    printf '%s\texisted\t%s\n' "$target" "$backup" >>"$MANIFEST"
  else
    printf '%s\tabsent\t%s\n' "$target" "$backup" >>"$MANIFEST"
  fi
}

write_models_catalog() {
  local catalog="$1" selected="$2"
  python3 - "$TMP_DIR/models.json" "$catalog" "$selected" <<'PY'
import json, os, sys, tempfile

def harden(fd):
    """把临时文件收紧到 0600。

    Windows 的 CPython 没有 os.fchmod（Unix-only），而 POSIX 侧 umask 077 已经
    保证权限，所以这里"有则用、无则跳过"，不让一处平台差异把整个流程打断。
    """
    try:
        os.fchmod(fd, 0o600)
    except (AttributeError, OSError):
        pass

source, target, selected = sys.argv[1:]
with open(source, encoding="utf-8") as handle:
    response = json.load(handle)
models = response.get("data", []) if isinstance(response, dict) else []
entries = []
seen_slugs = set()
for position, model in enumerate(models):
    if not isinstance(model, dict) or not isinstance(model.get("id"), str):
        continue
    model_id = model["id"]
    model_key = model_id.casefold()
    if not model_id or model_key in seen_slugs:
        continue
    seen_slugs.add(model_key)
    capabilities = model.get("capabilities") or {}
    context_window = int(model.get("context_window") or 128000)
    max_output = int(model.get("max_output_tokens") or min(context_window, 8192))
    entry = {
        "slug": model_id,
        "display_name": model_id,
        "description": model.get("owned_by", "CodeFree") + " model available through CodeFree2API.",
        "context_window": context_window,
        "max_context_window": context_window,
        "input_modalities": ["text"] + (["image"] if capabilities.get("image") else []),
        "supports_image_detail_original": bool(capabilities.get("image")),
        "default_reasoning_level": "medium",
        "supported_reasoning_levels": [
            {"effort": "low", "description": "Fast responses with lighter reasoning"},
            {"effort": "medium", "description": "Balanced reasoning depth"},
            {"effort": "high", "description": "Greater reasoning depth for complex problems"},
        ],
        "shell_type": "shell_command",
        "supports_parallel_tool_calls": bool(capabilities.get("tools")),
        "supported_in_api": True,
        "visibility": "list",
        "minimal_client_version": "0.144.0",
        "priority": position + 1,
        "availability_nux": None,
        "upgrade": None,
        "support_verbosity": False,
        "default_verbosity": None,
        "apply_patch_tool_type": None,
        "experimental_supported_tools": [],
        "model_messages": {
            "instructions_template": "You are a coding agent. Work directly in the user's workspace, verify your changes, and report concrete results.",
        },
        "truncation_policy": {"mode": "tokens", "limit": min(max_output, 10000)},
        "include_skills_usage_instructions": False,
        "include_plugin_usage_instructions": False,
        "include_apps_usage_instructions": False,
        "supports_reasoning_summary_parameter": False,
        "default_reasoning_summary": "none",
        "reasoning_summary_format": "experimental",
        "supports_search_tool": False,
        "web_search_tool_type": "text",
        "default_service_tier": None,
        "service_tiers": [],
        "additional_speed_tiers": [],
        "auto_compact_token_limit": None,
        "comp_hash": "3000",
        "prefer_websockets": False,
        "tool_mode": None,
        "multi_agent_version": "v2",
        "use_responses_lite": False,
        "auto_review_model_override": None,
        "effective_context_window_percent": 95,
    }
    entries.append(entry)
entries.sort(key=lambda item: (item["slug"] != selected, item["priority"]))
for position, entry in enumerate(entries):
    entry["priority"] = position + 1
directory = os.path.dirname(target) or "."
os.makedirs(directory, mode=0o700, exist_ok=True)
fd, temporary = tempfile.mkstemp(prefix=".codefree2api-models-", dir=directory)
try:
    harden(fd)
    with os.fdopen(fd, "w", encoding="utf-8") as handle:
        json.dump({"models": entries}, handle, ensure_ascii=False, indent=2)
        handle.write("\n")
    os.replace(temporary, target)
finally:
    # 清理失败不能盖住真正的错误（Windows 上 fd 未关闭时 unlink 会抛 WinError 32）。
    try:
        if os.path.exists(temporary):
            os.unlink(temporary)
    except OSError:
        pass
PY
}

configure_codex() {
  local selected="$1"
  local codex_home="${CODEX_HOME:-$HOME/.codex}"
  local config="$codex_home/config.toml"
  local catalog="$codex_home/codefree2api-models.json"
  if [[ ! -d "$codex_home" ]]; then
    mkdir -p "$codex_home"
    chmod 700 "$codex_home"
  fi
  record_original "$config"
  record_original "$catalog"
  write_models_catalog "$catalog" "$selected"

  CF2A_CONFIG="$config" CF2A_MODEL="$selected" CF2A_BASE_URL="$ORIGIN/v1" \
    CF2A_API_KEY="$API_KEY" CF2A_CATALOG="$catalog" python3 - <<'PY'
import json, os, re, tempfile, tomllib

def harden(fd):
    """把临时文件收紧到 0600。

    Windows 的 CPython 没有 os.fchmod（Unix-only），而 POSIX 侧 umask 077 已经
    保证权限，所以这里"有则用、无则跳过"，不让一处平台差异把整个流程打断。
    """
    try:
        os.fchmod(fd, 0o600)
    except (AttributeError, OSError):
        pass

path = os.environ["CF2A_CONFIG"]
try:
    with open(path, encoding="utf-8") as handle:
        source = handle.read()
except FileNotFoundError:
    source = ""

managed_root = {"model", "model_provider", "model_catalog_json"}
provider_header = re.compile(r"^\s*\[\s*model_providers\.codefree2api(?:\.[^\]]+)?\s*\]\s*(?:#.*)?$")
header = re.compile(r"^\s*\[")
root_key = re.compile(r"^\s*([A-Za-z0-9_-]+)\s*=")
kept = []
skip_provider = False
for line in source.splitlines(keepends=True):
    if header.match(line):
        skip_provider = bool(provider_header.match(line))
        if skip_provider:
            continue
    if skip_provider:
        continue
    if not any(header.match(item) for item in kept):
        match = root_key.match(line)
        if match and match.group(1) in managed_root:
            continue
    kept.append(line)

body = "".join(kept).strip("\n")
quote = lambda value: json.dumps(value, ensure_ascii=False)
managed_root_text = "\n".join([
    f"model = {quote(os.environ['CF2A_MODEL'])}",
    f"model_provider = {quote('codefree2api')}",
    f"model_catalog_json = {quote(os.environ['CF2A_CATALOG'])}",
])
provider_text = "\n".join([
    "[model_providers.codefree2api]",
    f"name = {quote('CodeFree2API')}",
    f"base_url = {quote(os.environ['CF2A_BASE_URL'])}",
    f"wire_api = {quote('responses')}",
    f"experimental_bearer_token = {quote(os.environ['CF2A_API_KEY'])}",
])
sections = [managed_root_text]
if body:
    sections.append(body)
sections.append(provider_text)
merged = "\n\n".join(sections) + "\n"
try:
    tomllib.loads(merged)
except tomllib.TOMLDecodeError as error:
    raise SystemExit(f"合并后的 config.toml 无效：{error}")
directory = os.path.dirname(path) or "."
fd, temporary = tempfile.mkstemp(prefix=".config-", dir=directory)
try:
    harden(fd)
    with os.fdopen(fd, "w", encoding="utf-8") as handle:
        handle.write(merged)
    os.replace(temporary, path)
finally:
    # 清理失败不能盖住真正的错误（Windows 上 fd 未关闭时 unlink 会抛 WinError 32）。
    try:
        if os.path.exists(temporary):
            os.unlink(temporary)
    except OSError:
        pass
PY
  say "Codex 已配置：$config"
  say "Codex 模型目录：$catalog"
  restart_codex_daemon
}

restart_codex_daemon() {
  local codex_home="${CODEX_HOME:-$HOME/.codex}"
  local daemon_dir="$codex_home/app-server-daemon"
  local pid_file="$daemon_dir/app-server.pid"
  local updater_pid_file="$daemon_dir/app-server-updater.pid"
  local killed=0 pid

  for file in "$pid_file" "$updater_pid_file"; do
    [[ -f "$file" ]] || continue
    pid="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1])).get("pid",""))' "$file" 2>/dev/null || true)"
    [[ -n "$pid" ]] || continue
    if kill -0 "$pid" 2>/dev/null; then
      kill "$pid" 2>/dev/null || true
      killed=$((killed + 1))
    fi
  done

  if [[ "$killed" -eq 0 ]]; then
    pkill -f "codex app-server" 2>/dev/null || true
  fi

  sleep 0.5
  pkill -9 -f "codex app-server" 2>/dev/null || true

  if [[ "$killed" -gt 0 ]]; then
    say "已重启 Codex app-server 守护进程（旧进程在内存中持有过期的模型目录，必须重启才能加载新配置）。"
  fi
}

verify_codex_catalog() {
  # 没有 Codex CLI 时必须 return 0：裸 return 会把 command -v 的 1 当成函数返回值，
  # 在 set -e 下直接终止脚本，导致 Claude Code / OmO 的配置整段被跳过。
  command -v codex >/dev/null 2>&1 || return 0
  local model_list
  if ! model_list="$(codex debug models 2>/dev/null)"; then
    warn "Codex CLI 未返回模型目录。请退出当前 Codex 会话后重新启动；Windows 桌面版应使用 ${CODEX_HOME:-$HOME/.codex}/config.toml。"
    return
  fi
  printf '%s' "$model_list" >"$TMP_DIR/codex-models.json"
  if ! python3 - "$TMP_DIR/codex-models.json" "$TMP_DIR/model-ids.txt" <<'PY'
import json, sys
payload = json.load(open(sys.argv[1], encoding="utf-8"))
actual = [item.get("slug", "") for item in payload.get("models", []) if isinstance(item, dict)]
expected = [line.strip() for line in open(sys.argv[2], encoding="utf-8") if line.strip()]
actual_keys = {model.casefold() for model in actual}
missing = [model for model in expected if model.casefold() not in actual_keys]
print("Codex 模型选择器已加载：" + ", ".join(model for model in actual if model))
raise SystemExit(1 if missing else 0)
PY
  then
    warn "Codex CLI 未加载全部网关模型。请退出当前 Codex 会话后重新启动；Windows 桌面版应使用 ${CODEX_HOME:-$HOME/.codex}/config.toml。"
  fi
}

configure_omo() {
  local selected="$1"
  mkdir -p "$OMO_AGENT_DIR"
  chmod 700 "$OMO_DIR" "$OMO_AGENT_DIR" 2>/dev/null || true
  record_original "$OMO_MODELS_JSON"

  python3 - "$TMP_DIR/models.json" "$OMO_MODELS_JSON" "$ORIGIN" <<'PY'
import json, os, sys, tempfile

def harden(fd):
    """把临时文件收紧到 0600。

    Windows 的 CPython 没有 os.fchmod（Unix-only），而 POSIX 侧 umask 077 已经
    保证权限，所以这里"有则用、无则跳过"，不让一处平台差异把整个流程打断。
    """
    try:
        os.fchmod(fd, 0o600)
    except (AttributeError, OSError):
        pass

source, target, origin = sys.argv[1], sys.argv[2], sys.argv[3]
with open(source, encoding="utf-8") as handle:
    response = json.load(handle)
models = response.get("data", []) if isinstance(response, dict) else []

entries = []
whitelist = []
seen = set()
for model in models:
    if not isinstance(model, dict) or not isinstance(model.get("id"), str):
        continue
    model_id = model["id"]
    if not model_id or model_id in seen:
        continue
    seen.add(model_id)
    capabilities = model.get("capabilities") or {}
    context_window = int(model.get("context_window") or 128000)
    max_output = int(model.get("max_output_tokens") or min(context_window, 8192))
    input_modalities = ["text"]
    if capabilities.get("image"):
        input_modalities.append("image")
    whitelist.append(model_id)
    entries.append({
        "id": model_id,
        "name": model_id,
        "reasoning": bool(capabilities.get("reasoning")),
        "input": input_modalities,
        "contextWindow": context_window,
        "maxTokens": max_output,
        "cost": {"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0},
    })

if not entries:
    raise SystemExit("网关没有返回可用模型。")

config = {
    "providers": {
        "openai": {
            "baseUrl": origin.rstrip("/") + "/v1",
            "api": "openai-completions",
            "whitelist": whitelist,
            "models": entries,
        }
    }
}

directory = os.path.dirname(target) or "."
os.makedirs(directory, mode=0o700, exist_ok=True)
fd, temporary = tempfile.mkstemp(prefix=".codefree2api-omo-", dir=directory)
try:
    harden(fd)
    with os.fdopen(fd, "w", encoding="utf-8") as handle:
        json.dump(config, handle, ensure_ascii=False, indent=2)
        handle.write("\n")
    os.replace(temporary, target)
finally:
    # 清理失败不能盖住真正的错误（Windows 上 fd 未关闭时 unlink 会抛 WinError 32）。
    try:
        if os.path.exists(temporary):
            os.unlink(temporary)
    except OSError:
        pass
print("\n".join(whitelist))
PY
  say "OmO 已配置：$OMO_MODELS_JSON"
  ensure_omo_env_key
  verify_omo "$selected"
}

ensure_omo_env_key() {
  if [[ -n "${OPENAI_API_KEY:-}" ]]; then
    say "检测到 OPENAI_API_KEY 已设置，跳过环境变量配置。"
    return
  fi
  local rc_file=""
  for candidate in "$HOME/.bashrc" "$HOME/.zshrc"; do
    if [[ -f "$candidate" ]]; then
      rc_file="$candidate"
      break
    fi
  done
  local marker="# codefree2api-omo: placeholder OPENAI_API_KEY (gateway requires no auth)"
  if [[ -n "$rc_file" ]] && ! grep -qF "$marker" "$rc_file" 2>/dev/null; then
    {
      printf '\n%s\n' "$marker"
      printf 'export OPENAI_API_KEY="%s"\n' "$OMO_PLACEHOLDER_KEY"
    } >>"$rc_file"
    say "已在 $rc_file 追加占位 OPENAI_API_KEY（重新打开终端或 source 后生效）。"
  else
    say "请在当前 shell 设置：export OPENAI_API_KEY=\"$OMO_PLACEHOLDER_KEY\""
  fi
}

remove_omo_env_key() {
  # 恢复安装前状态时，把追加到 rc 文件里的占位 OPENAI_API_KEY 一并撤掉。
  # 只删自己写的那两行（标记行 + 紧随其后的 export），其余内容原样保留。
  local marker="# codefree2api-omo: placeholder OPENAI_API_KEY (gateway requires no auth)"
  local rc
  for rc in "$HOME/.bashrc" "$HOME/.zshrc"; do
    [[ -f "$rc" ]] || continue
    grep -qF "$marker" "$rc" 2>/dev/null || continue
    python3 - "$rc" "$marker" <<'PY'
import sys

path, marker = sys.argv[1], sys.argv[2]
with open(path, encoding="utf-8", errors="surrogateescape") as handle:
    lines = handle.read().splitlines(True)
kept = []
drop_next = False
for line in lines:
    if line.rstrip("\r\n") == marker:
        drop_next = True
        # 标记前是安装器插入的空行，一起删掉，才能逐字节回到安装前。
        while kept and not kept[-1].strip():
            kept.pop()
        continue
    if drop_next and "OPENAI_API_KEY" in line:
        drop_next = False
        continue
    drop_next = False
    kept.append(line)
with open(path, "w", encoding="utf-8", errors="surrogateescape", newline="") as handle:
    handle.write("".join(kept))
PY
    say "已移除 $rc 中的占位 OPENAI_API_KEY。"
  done
  return 0
}

verify_omo() {
  command -v omo >/dev/null 2>&1 || { warn "未检测到 omo 命令。配置文件已生成，安装 OmO 后即可使用。"; return 0; }
  say "检测到 omo，运行验证…"
  OPENAI_API_KEY="$OMO_PLACEHOLDER_KEY" omo auth check --provider openai 2>&1 || warn "omo auth check 未返回 ready。"
  say "试调模型 $1 …"
  OPENAI_API_KEY="$OMO_PLACEHOLDER_KEY" timeout 60 omo --print --provider openai --model "$1" --no-tools "reply pong" 2>&1 | tail -n3 || warn "试调未返回预期结果（可能是上游模型兼容问题，不影响配置）。"
}

shell_quote() {
  printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\"'\"'/g")"
}

configure_claude() {
  local selected="$1"
  local context_window
  context_window="$(python3 - "$TMP_DIR/models.json" "$selected" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as handle:
    models = json.load(handle).get("data", [])
for model in models:
    if model.get("id") == sys.argv[2]:
        print(int(model.get("context_window") or 200000))
        break
else:
    print(200000)
PY
)"
  ensure_manifest
  record_original "$CLAUDE_ENV_FILE"
  record_original "$CLAUDE_LAUNCHER"
  mkdir -p "$STATE_DIR" "$(dirname "$CLAUDE_LAUNCHER")"
  chmod 700 "$STATE_DIR"

  {
    printf '# Generated by CodeFree2API. Contains a gateway secret; keep private.\n'
    printf 'unset ANTHROPIC_API_KEY\n'
    printf 'export ANTHROPIC_BASE_URL=%s\n' "$(shell_quote "$ORIGIN")"
    printf 'export ANTHROPIC_AUTH_TOKEN=%s\n' "$(shell_quote "$API_KEY")"
    printf 'export ANTHROPIC_MODEL=%s\n' "$(shell_quote "$selected")"
    printf 'export ANTHROPIC_DEFAULT_OPUS_MODEL=%s\n' "$(shell_quote "$selected")"
    printf 'export ANTHROPIC_DEFAULT_SONNET_MODEL=%s\n' "$(shell_quote "$selected")"
    printf 'export ANTHROPIC_DEFAULT_HAIKU_MODEL=%s\n' "$(shell_quote "$selected")"
    printf 'export ANTHROPIC_SMALL_FAST_MODEL=%s\n' "$(shell_quote "$selected")"
    printf 'export CLAUDE_CODE_SUBAGENT_MODEL=%s\n' "$(shell_quote "$selected")"
    printf 'export CLAUDE_CODE_MAX_CONTEXT_TOKENS=%s\n' "$(shell_quote "$context_window")"
    printf 'export CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT=1\n'
    printf 'export CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1\n'
    printf 'export DISABLE_TELEMETRY=1\n'
    printf 'export DISABLE_ERROR_REPORTING=1\n'
  } >"$CLAUDE_ENV_FILE"
  chmod 600 "$CLAUDE_ENV_FILE"

  local launcher_tmp="$TMP_DIR/claude-codefree"
  # shellcheck disable=SC2016 # The launcher expands these expressions at runtime.
  {
    printf '%s\n' '#!/usr/bin/env bash'
    printf '%s\n' 'set -euo pipefail'
    printf '%s\n' 'env_file="${CODEFREE2API_CLAUDE_ENV:-${CODEFREE2API_STATE_DIR:-$HOME/.codefree2api}/claude-code.env}"'
    printf '%s\n' 'if [[ ! -r "$env_file" ]]; then'
    printf '%s\n' '  printf "Claude Code 环境文件不存在：%s\n" "$env_file" >&2'
    printf '%s\n' '  exit 1'
    printf '%s\n' 'fi'
    printf '%s\n' 'set -a'
    printf '%s\n' '. "$env_file"'
    printf '%s\n' 'set +a'
    printf '%s\n' 'exec "${CLAUDE_BIN:-claude}" "$@"'
  } >"$launcher_tmp"
  chmod 755 "$launcher_tmp"
  mv -f "$launcher_tmp" "$CLAUDE_LAUNCHER"
  chmod 755 "$CLAUDE_LAUNCHER"
  say "Claude Code 启动器：$CLAUDE_LAUNCHER"
  say "运行：claude-codefree"
}

display_info() {
  local current
  current="$(manifest_path || true)"
  printf '网关：%s\n' "$ORIGIN"
  printf '鉴权：%s\n' "$([[ "$API_KEY" == "not-required" ]] && echo 未启用 || echo 已配置)"
  printf '模型：\n'
  sed 's/^/  - /' "$TMP_DIR/model-ids.txt"
  printf 'Codex CLI：%s\n' "$([[ "$CODEX_FOUND" == 1 ]] && echo 已检测 || echo 未安装)"
  printf 'Claude Code：%s\n' "$([[ "$CLAUDE_FOUND" == 1 ]] && echo 已检测 || echo 未安装)"
  printf 'OmO：%s\n' "$([[ "$OMO_FOUND" == 1 ]] && echo 已检测 || echo 未安装)"
  [[ -f "${CODEX_HOME:-$HOME/.codex}/config.toml" ]] && printf 'Codex 配置：%s\n' "${CODEX_HOME:-$HOME/.codex}/config.toml"
  verify_codex_catalog
  [[ -f "$CLAUDE_ENV_FILE" ]] && printf 'Claude Code 环境：%s\n' "$CLAUDE_ENV_FILE"
  [[ -f "$CLAUDE_LAUNCHER" ]] && printf 'Claude Code 启动器：%s\n' "$CLAUDE_LAUNCHER"
  [[ -f "$OMO_MODELS_JSON" ]] && printf 'OmO 配置：%s\n' "$OMO_MODELS_JSON"
  [[ -n "$current" ]] && printf '安装备份清单：%s\n' "$current"
}

restore() {
  local current
  current="$(manifest_path || true)"
  [[ -n "$current" && -f "$current" ]] || fail "没有找到 CodeFree2API 安装备份清单。"
  while IFS=$'\t' read -r target state backup; do
    [[ -n "$target" ]] || continue
    if [[ "$state" == "existed" ]]; then
      [[ -f "$backup" ]] || fail "备份缺失：$backup"
      mkdir -p "$(dirname "$target")"
      cp -p "$backup" "$target"
      say "已恢复：$target"
    elif [[ "$state" == "absent" ]]; then
      rm -f -- "$target"
      say "已删除安装时新增的文件：$target"
    else
      fail "备份清单格式无效：$current"
    fi
  done <"$current"
  remove_omo_env_key
  rm -f -- "$STATE_DIR/active-manifest"
  say "恢复完成。备份仍保留在 $STATE_DIR/backups。"
}

ask_yes() {
  [[ ! -t 0 ]] && return 0
  local answer
  printf '%s [y/N] ' "$1" >&2
  IFS= read -r answer
  [[ "$answer" =~ ^[Yy]$ ]]
}

load_gateway

action="${CODEFREE2API_ACTION:-}"
if [[ -z "$action" ]]; then
  cat <<EOF
CodeFree2API 一键配置
网关：$ORIGIN
Codex CLI：$([[ "$CODEX_FOUND" == 1 ]] && echo 已检测 || echo 未检测)
Claude Code：$([[ "$CLAUDE_FOUND" == 1 ]] && echo 已检测 || echo 未检测)
OmO：$([[ "$OMO_FOUND" == 1 ]] && echo 已检测 || echo 未检测)

  1) 配置 Codex
  2) 配置 Claude Code
  3) 配置 OmO
  4) 同时配置三者
  5) 显示当前接入信息
  9) 恢复安装前配置
  0) 退出
EOF
  printf '选择操作 [4]：' >&2
  IFS= read -r action
  action="${action:-4}"
fi

case "$action" in
  1)
    selected="$(choose_model)"
    configure_codex "$selected"
    verify_codex_catalog
    [[ "$CODEX_FOUND" == 1 ]] || warn "未检测到 codex 命令。配置文件已生成，安装 Codex 后即可使用。"
    ;;
  2)
    selected="$(choose_model)"
    configure_claude "$selected"
    [[ "$CLAUDE_FOUND" == 1 ]] || warn "未检测到 claude 命令。请在安装 Claude Code 后运行 claude-codefree。"
    ;;
  3)
    selected="$(choose_model)"
    configure_omo "$selected"
    ;;
  4)
    selected="$(choose_model)"
    configure_codex "$selected"
    verify_codex_catalog
    configure_claude "$selected"
    configure_omo "$selected"
    [[ "$CODEX_FOUND" == 1 ]] || warn "未检测到 codex 命令。"
    [[ "$CLAUDE_FOUND" == 1 ]] || warn "未检测到 claude 命令。"
    ;;
  5)
    display_info
    ;;
  9)
    if ask_yes "确认恢复安装前配置？安装期间修改的文件会被覆盖。"; then
      restore
    else
      say "已取消。"
    fi
    ;;
  0)
    ;;
  *)
    fail "无效操作：$action"
    ;;
esac

if [[ "$action" == "1" || "$action" == "2" || "$action" == "3" || "$action" == "4" ]] && [[ -t 0 ]]; then
  say ""
  say "配置完成。重新打开 Codex/Claude Code/OmO 后生效。"
fi
