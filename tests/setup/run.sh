#!/usr/bin/env bash
# run.sh —— 在隔离的 HOME 里跑安装器，验证备份/恢复、权限、幂等与错误分支。
#
# 为什么用隔离 HOME：安装器会写 ~/.codex、~/.codefree2api、~/.local/bin、~/.omo 和
# ~/.bashrc。直接在开发机上跑等于把测试者的真实客户端配置改掉。
#
# 依赖：bash、curl、python3 ≥ 3.11（用 PYTHON 指定本机解释器）。
# 用法：bash tests/setup/run.sh [--keep]
#   PYTHON=C:/path/to/python.exe bash tests/setup/run.sh
set -uo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$HERE/../.." && pwd)"
SETUP_SH="${SETUP_SH:-$REPO/docs/assets/baseline/setup.sh}"
KEEP=0
[[ "${1:-}" == "--keep" ]] && KEEP=1

PYTHON="${PYTHON:-$(command -v python3 || true)}"
if [[ -z "$PYTHON" || ! -x "$PYTHON" ]]; then
  echo "需要 python3（可用 PYTHON=/path/to/python 指定）" >&2
  exit 2
fi
[[ -f "$SETUP_SH" ]] || { echo "找不到安装器：$SETUP_SH" >&2; exit 2; }

WORK="$(mktemp -d "${TMPDIR:-/tmp}/cf2api-setup-test.XXXXXX")"
# 转成 Windows 混合路径（C:/...）：Git Bash 认这种写法，原生 Windows Python 也认；
# 若保持 /tmp/...，Python 会把它解释成 C:\tmp\...，与 bash 看到的不是同一目录。
WORK="$(cygpath -m "$WORK" 2>/dev/null || printf '%s' "$WORK")"
cleanup() {
  if [[ -n "${GW_PID:-}" ]]; then kill "$GW_PID" 2>/dev/null || true; fi
  if [[ "$KEEP" == "1" ]]; then
    echo "现场保留：$WORK"
  else
    rm -rf "$WORK"
  fi
}
trap cleanup EXIT

PASS=0
FAIL=0
ok() { PASS=$((PASS + 1)); printf '  ok    %s\n' "$1"; }
bad() { FAIL=$((FAIL + 1)); printf '  FAIL  %s\n' "$1"; }
section() { printf '\n== %s\n' "$1"; }

expect_file() { [[ -f "$1" ]] && ok "$2" || bad "$2（文件不存在：$1）"; }
expect_absent() { [[ ! -e "$1" ]] && ok "$2" || bad "$2（仍存在：$1）"; }
expect_contains() {
  if grep -qF -- "$2" "$1" 2>/dev/null; then ok "$3"; else bad "$3（$1 中未找到：$2）"; fi
}
expect_not_contains() {
  if grep -qF -- "$2" "$1" 2>/dev/null; then bad "$3（$1 中不应出现：$2）"; else ok "$3"; fi
}
expect_eq() { [[ "$1" == "$2" ]] && ok "$3" || bad "$3（期望 $2，实际 $1）"; }
expect_mode() {
  local actual
  # GNU: stat -c %a；BSD/macOS: stat -f %Lp。只用 GNU 写法会让 macOS 上所有权限断言
  # 读成 "missing" 而假红——这条就是这么被 macOS runner 抓出来的。
  actual="$(stat -c '%a' "$1" 2>/dev/null || stat -f '%Lp' "$1" 2>/dev/null || echo missing)"  # noqa: shell-portability（这就是回退写法）
  expect_eq "$actual" "$2" "$3"
}
# Windows 不实现 POSIX 权限位：MSYS 下 stat 一律回报 644，chmod 只影响只读属性。
# 权限断言在真实目标平台（macOS）上必须成立，这里明确跳过而不是放宽期望。
# Linux 不在交付范围（ADR-0005），不再作为复核环境。
IS_WINDOWS=0
case "$(uname -s)" in MINGW*|MSYS*|CYGWIN*) IS_WINDOWS=1 ;; esac
expect_mode_posix() {
  if [[ "$IS_WINDOWS" == "1" ]]; then
    printf '  skip  %s（Windows 无 POSIX 权限位，改由 macOS 验证）\n' "$3"
    return
  fi
  expect_mode "$1" "$2" "$3"
}
expect_count() {
  local actual
  actual="$(grep -cF -- "$2" "$1" 2>/dev/null || true)"
  expect_eq "${actual:-0}" "$3" "$4"
}

# ── 测试替身 ────────────────────────────────────────────────────────────────
# python3 / codex / claude / omo 全部放进私有 bin 目录，绝不碰系统命令。
SHIM="$WORK/bin"
mkdir -p "$SHIM"
cat >"$SHIM/python3" <<EOF
#!/usr/bin/env bash
exec "$PYTHON" "\$@"
EOF
# 受限 PATH 里没有 curl（Git Bash 的 curl 在 /mingw64/bin），先解析真实路径再做替身。
REAL_CURL="$(command -v curl || true)"
[[ -n "$REAL_CURL" ]] || { echo "需要 curl" >&2; exit 2; }
cat >"$SHIM/curl" <<EOF
#!/usr/bin/env bash
exec "$REAL_CURL" "\$@"
EOF
cat >"$SHIM/codex" <<'EOF'
#!/usr/bin/env bash
# 只实现 setup.sh 用到的 `codex debug models`。
if [[ "${1:-}" == "debug" && "${2:-}" == "models" ]]; then
  printf '%s' '{"models":[{"slug":"GLM-5.3-TokenPlan"},{"slug":"DeepSeek-V4.1-Flash-1017-TokenPlan"}]}'
  exit 0
fi
echo "codex stub: $*"
EOF
cat >"$SHIM/claude" <<'EOF'
#!/usr/bin/env bash
echo "claude stub: $*"
EOF
# 供启动器验证用：打印注入后的 ANTHROPIC_MODEL，证明 env 文件被 source。
cat >"$SHIM/claude-echo" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "${ANTHROPIC_MODEL:-<unset>}"
EOF
cat >"$SHIM/omo" <<'EOF'
#!/usr/bin/env bash
if [[ "${1:-}" == "auth" ]]; then echo '{"status":"ready"}'; exit 0; fi
echo "pong"
EOF
chmod 755 "$SHIM"/*
# PATH 里必须用 POSIX 形式：bash 解析 PATH 时不会做 Windows 路径转换。
SHIM_PATH="$(cygpath -u "$SHIM" 2>/dev/null || printf '%s' "$SHIM")"

export PATH="$SHIM_PATH:$PATH"

# ── 网关 mock ───────────────────────────────────────────────────────────────
start_gateway() { # $1=额外参数
  local port_file="$WORK/port-$RANDOM"
  # shellcheck disable=SC2086
  "$PYTHON" "$HERE/mock_gateway.py" --port-file "$port_file" $1 >"$WORK/gw.log" 2>&1 &
  GW_PID=$!
  for _ in $(seq 1 200); do
    [[ -s "$port_file" ]] && break
    sleep 0.05
  done
  if [[ ! -s "$port_file" ]]; then
    echo "mock 网关未启动（port-file=${port_file}）——下面是它的完整日志：" >&2
    cat "$WORK/gw.log" >&2 2>/dev/null || echo "（gw.log 不存在）" >&2
    exit 2
  fi
  GW_PORT="$(cat "$port_file")"
  GW_URL="http://127.0.0.1:$GW_PORT"
}
stop_gateway() {
  [[ -n "${GW_PID:-}" ]] || return 0
  kill "$GW_PID" 2>/dev/null || true
  wait "$GW_PID" 2>/dev/null || true
  GW_PID=""
}

# run_setup <home> <action> [env...]：在指定 HOME 下执行安装器。
run_setup() {
  local home="$1" action="$2"
  shift 2
  env -i \
    HOME="$home" \
    PATH="$SHIM_PATH:/usr/bin:/bin" \
    TMPDIR="$WORK/tmp" \
    PYTHONUTF8=1 \
    PYTHONIOENCODING=utf-8 \
    CODEFREE2API_URL="${GW_URL:-}" \
    CODEFREE2API_STATE_DIR="$home/.codefree2api" \
    CODEFREE2API_ACTION="$action" \
    "$@" \
    bash "$SETUP_SH" </dev/null
}

mkdir -p "$WORK/tmp"

# ══ 用例 A：全新安装（动作 4 = 配置三者） ══════════════════════════════════
section "A 全新安装（ACTION=4）"
HOME_A="$WORK/home-a"
mkdir -p "$HOME_A/.codex"
printf '# 用户原有配置\nexport PATH="$HOME/bin:$PATH"\n' >"$HOME_A/.bashrc"
start_gateway ""
if run_setup "$HOME_A" 4 CODEFREE2API_MODEL=GLM-5.3-TokenPlan >"$WORK/a.log" 2>&1; then
  ok "安装退出码 0"
else
  bad "安装退出码非 0：$(tail -n 5 "$WORK/a.log")"
fi

CODEX_CFG="$HOME_A/.codex/config.toml"
CODEX_CATALOG="$HOME_A/.codex/codefree2api-models.json"
CLAUDE_ENV="$HOME_A/.codefree2api/claude-code.env"
CLAUDE_BIN="$HOME_A/.local/bin/claude-codefree"
OMO_JSON="$HOME_A/.omo/agent/models.json"

expect_file "$CODEX_CFG" "生成 ~/.codex/config.toml"
expect_contains "$CODEX_CFG" 'model = "GLM-5.3-TokenPlan"' "config.toml 写入所选模型"
expect_contains "$CODEX_CFG" 'model_provider = "codefree2api"' "config.toml 写入 provider"
expect_contains "$CODEX_CFG" "[model_providers.codefree2api]" "config.toml 含 provider 节"
expect_contains "$CODEX_CFG" "base_url = \"$GW_URL/v1\"" "config.toml 指向网关 /v1"
expect_contains "$CODEX_CFG" 'wire_api = "responses"' "config.toml 使用 Responses 协议"
expect_contains "$CODEX_CFG" 'model_catalog_json = ' "config.toml 引用本地模型目录"
expect_mode_posix "$CODEX_CFG" 600 "config.toml 权限 600"
expect_not_contains "$CODEX_CFG" 'model = "old-x"' "config.toml 未残留旧模型"

expect_file "$CODEX_CATALOG" "生成 Codex 模型目录"
if "$PYTHON" - "$CODEX_CATALOG" <<'PY'
import json, sys
payload = json.load(open(sys.argv[1], encoding="utf-8"))
models = payload["models"]
assert len(models) == 2, models
first = models[0]
assert first["slug"] == "GLM-5.3-TokenPlan", first["slug"]
assert first["truncation_policy"]["limit"] == 8192, first["truncation_policy"]
assert first["context_window"] == 131072
assert first["multi_agent_version"] == "v2"
assert first["minimal_client_version"] == "0.144.0"
assert models[1]["input_modalities"] == ["text"], models[1]["input_modalities"]
PY
then ok "模型目录结构正确（所选模型置顶、截断上限、能力映射）"; else bad "模型目录结构不符"; fi

expect_file "$CLAUDE_ENV" "生成 claude-code.env"
expect_mode_posix "$CLAUDE_ENV" 600 "claude-code.env 权限 600"
expect_contains "$CLAUDE_ENV" "export ANTHROPIC_BASE_URL='$GW_URL'" "env 写入 BASE_URL"
expect_contains "$CLAUDE_ENV" "export ANTHROPIC_MODEL='GLM-5.3-TokenPlan'" "env 写入模型"
expect_contains "$CLAUDE_ENV" "export CLAUDE_CODE_MAX_CONTEXT_TOKENS='131072'" "env 写入上下文窗口"
expect_contains "$CLAUDE_ENV" "unset ANTHROPIC_API_KEY" "env 先清空官方 key"
expect_contains "$CLAUDE_ENV" "export DISABLE_TELEMETRY=1" "env 关闭遥测"

expect_file "$CLAUDE_BIN" "生成 claude-codefree 启动器"
expect_mode_posix "$CLAUDE_BIN" 755 "启动器权限 755"
launcher_out="$(env HOME="$HOME_A" CODEFREE2API_STATE_DIR="$HOME_A/.codefree2api" \
  CLAUDE_BIN="$SHIM/claude-echo" "$CLAUDE_BIN" 2>&1 || true)"
expect_eq "$launcher_out" "GLM-5.3-TokenPlan" "启动器 source env 后注入模型（CLAUDE_BIN 覆盖生效）"

expect_file "$OMO_JSON" "生成 OmO 配置"
if "$PYTHON" - "$OMO_JSON" "$GW_URL" <<'PY'
import json, sys
config = json.load(open(sys.argv[1], encoding="utf-8"))["providers"]["openai"]
assert config["baseUrl"] == sys.argv[2] + "/v1", config["baseUrl"]
assert config["api"] == "openai-completions", config["api"]
assert config["whitelist"] == ["GLM-5.3-TokenPlan", "DeepSeek-V4.1-Flash-1017-TokenPlan"], config["whitelist"]
assert config["models"][0]["input"] == ["text", "image"], config["models"][0]["input"]
assert config["models"][0]["reasoning"] is True
PY
then ok "OmO 配置结构正确（baseUrl/白名单/能力）"; else bad "OmO 配置结构不符"; fi

expect_count "$HOME_A/.bashrc" "# codefree2api-omo:" 1 "shell rc 追加占位 key（一次）"
expect_contains "$HOME_A/.bashrc" 'export OPENAI_API_KEY="codefree2api-local-no-auth"' "rc 写入占位 key"
expect_eq "$(head -n 1 "$HOME_A/.bashrc")" "# 用户原有配置" "rc 原有内容保留在文件头"

POINTER_A="$HOME_A/.codefree2api/active-manifest"
expect_file "$POINTER_A" "生成清单指针文件"
MANIFEST_A="$(cat "$POINTER_A" 2>/dev/null || true)"
expect_file "$MANIFEST_A" "指针指向真实清单"
manifest_lines="$(wc -l <"$MANIFEST_A" | tr -d ' ')"
expect_eq "$manifest_lines" 5 "清单记录 5 个目标文件"
absent_count="$(awk -F '\t' '$2=="absent"' "$MANIFEST_A" | wc -l | tr -d ' ')"
expect_eq "$absent_count" 5 "全新安装全部记为 absent（恢复时需删除）"
expect_eq "$(ls "$HOME_A/.codefree2api/backups"/*.tsv 2>/dev/null | wc -l | tr -d ' ')" 1 "只生成一个清单文件"

# ══ 用例 B：重复安装必须幂等 ════════════════════════════════════════════════
section "B 重复安装（同 HOME 再跑一次 ACTION=4）"
if run_setup "$HOME_A" 4 CODEFREE2API_MODEL=GLM-5.3-TokenPlan >"$WORK/b.log" 2>&1; then
  ok "第二次安装退出码 0"
else
  bad "第二次安装失败：$(tail -n 5 "$WORK/b.log")"
fi
expect_count "$HOME_A/.bashrc" "# codefree2api-omo:" 1 "占位 key 未重复追加"
expect_count "$CODEX_CFG" "[model_providers.codefree2api]" 1 "provider 节未重复"
expect_eq "$(wc -l <"$MANIFEST_A" | tr -d ' ')" 5 "清单未因二次安装变长（目标去重）"
expect_eq "$(ls "$HOME_A/.codefree2api/backups"/*.tsv 2>/dev/null | wc -l | tr -d ' ')" 1 "沿用同一份清单"
expect_eq "$(cat "$POINTER_A")" "$(ls "$HOME_A/.codefree2api/backups"/*.tsv | head -n 1)" "active-manifest 指向同一清单"
expect_mode_posix "$POINTER_A" 600 "active-manifest 权限 600（内含清单路径）"

# ══ 用例 C：备份 → 恢复（动作 1 只动 Codex，动作 9 全量回滚） ═══════════════
section "C 备份与恢复（ACTION=1 → ACTION=9）"
HOME_C="$WORK/home-c"
mkdir -p "$HOME_C/.codex" "$HOME_C/.omo/agent"
cat >"$HOME_C/.codex/config.toml" <<'EOF'
# 我自己的配置，恢复后必须逐字节回来
model = "old-x"
approval_policy = "never"

[model_providers.other]
name = "Other"
base_url = "https://example.invalid/v1"
EOF
cat >"$HOME_C/.omo/agent/models.json" <<'EOF'
{"providers":{"mine":{"baseUrl":"http://127.0.0.1:1/v1"}}}
EOF
BEFORE_CFG="$WORK/before-config.toml"
BEFORE_OMO="$WORK/before-omo.json"
cp "$HOME_C/.codex/config.toml" "$BEFORE_CFG"
cp "$HOME_C/.omo/agent/models.json" "$BEFORE_OMO"

if run_setup "$HOME_C" 1 CODEFREE2API_MODEL=DeepSeek-V4.1-Flash-1017-TokenPlan >"$WORK/c1.log" 2>&1; then
  ok "ACTION=1 退出码 0"
else
  bad "ACTION=1 失败：$(tail -n 5 "$WORK/c1.log")"
fi
expect_contains "$HOME_C/.codex/config.toml" 'model = "DeepSeek-V4.1-Flash-1017-TokenPlan"' "ACTION=1 改写 Codex 模型"
expect_contains "$HOME_C/.codex/config.toml" "[model_providers.other]" "ACTION=1 保留用户自己的 provider 节"
expect_contains "$HOME_C/.codex/config.toml" 'approval_policy = "never"' "ACTION=1 保留用户其他根键"
expect_file "$HOME_C/.codefree2api/active-manifest" "ACTION=1 也建立清单"
MANIFEST_C="$(cat "$HOME_C/.codefree2api/active-manifest")"
expect_file "$MANIFEST_C" "清单指针可用"
expect_eq "$(grep -c 'existed' "$MANIFEST_C")" 1 "原有 config.toml 记为 existed"
expect_eq "$(grep -c 'absent' "$MANIFEST_C")" 1 "新建的模型目录记为 absent"
backup_file="$(awk -F '\t' '$2=="existed"{print $3}' "$MANIFEST_C")"
if cmp -s "$backup_file" "$BEFORE_CFG"; then ok "备份副本与安装前逐字节一致"; else bad "备份副本与安装前不一致"; fi

if run_setup "$HOME_C" 9 >"$WORK/c9.log" 2>&1; then
  ok "ACTION=9 恢复退出码 0"
else
  bad "ACTION=9 失败：$(tail -n 5 "$WORK/c9.log")"
fi
if cmp -s "$HOME_C/.codex/config.toml" "$BEFORE_CFG"; then ok "config.toml 逐字节恢复"; else bad "config.toml 未逐字节恢复"; fi
expect_absent "$HOME_C/.codex/codefree2api-models.json" "安装时新建的模型目录被删除"
if cmp -s "$HOME_C/.omo/agent/models.json" "$BEFORE_OMO"; then ok "未涉及的 OmO 配置未被改动"; else bad "OmO 配置被误改"; fi
expect_absent "$HOME_C/.codefree2api/active-manifest" "恢复后清除 active-manifest"
expect_file "$(ls "$HOME_C/.codefree2api/backups"/*.tsv | head -n 1)" "备份文件保留以便追查"
if run_setup "$HOME_C" 9 >"$WORK/c9again.log" 2>&1; then
  bad "无清单时再次恢复应报错"
else
  ok "无清单时恢复给出错误而不是静默成功"
fi

# ══ 用例 D：参数与连接错误分支 ═════════════════════════════════════════════
section "D 错误分支"
HOME_D="$WORK/home-d"
mkdir -p "$HOME_D"
if run_setup "$HOME_D" 1 CODEFREE2API_MODEL=不存在的模型 >"$WORK/d1.log" 2>&1; then
  bad "未知模型应失败"
else
  ok "未知模型报错退出"
fi
expect_contains "$WORK/d1.log" "模型不在网关目录中" "未知模型给出中文提示"

if env -i HOME="$HOME_D" PATH="$SHIM_PATH:/usr/bin:/bin" TMPDIR="$WORK/tmp" PYTHONUTF8=1 PYTHONIOENCODING=utf-8 \
  CODEFREE2API_URL="http://127.0.0.1:9" CODEFREE2API_STATE_DIR="$HOME_D/.codefree2api" \
  CODEFREE2API_ACTION=1 CODEFREE2API_MODEL=GLM-5.3-TokenPlan bash "$SETUP_SH" </dev/null >"$WORK/d2.log" 2>&1; then
  bad "网关不可达应失败"
else
  ok "网关不可达报错退出"
fi
expect_contains "$WORK/d2.log" "无法连接网关" "网关不可达给出中文提示"
expect_absent "$HOME_D/.codex/config.toml" "失败时不留半成品配置"

if run_setup "$HOME_D" 0 >"$WORK/d3.log" 2>&1; then ok "ACTION=0 正常退出"; else bad "ACTION=0 应正常退出"; fi
if run_setup "$HOME_D" 42 >"$WORK/d4.log" 2>&1; then bad "无效动作应失败"; else ok "无效动作报错退出"; fi
expect_contains "$WORK/d4.log" "无效操作" "无效动作给出中文提示"

# ══ 用例 E：信息展示 ═══════════════════════════════════════════════════════
section "E 信息展示（ACTION=5）"
if run_setup "$HOME_A" 5 >"$WORK/e.log" 2>&1; then ok "ACTION=5 退出码 0"; else bad "ACTION=5 失败"; fi
expect_contains "$WORK/e.log" "网关：$GW_URL" "展示网关地址"
expect_contains "$WORK/e.log" "GLM-5.3-TokenPlan" "展示模型列表"
expect_contains "$WORK/e.log" "Codex 模型选择器已加载" "展示 Codex 目录校验结果"

# ══ 用例 F：网关要求鉴权 ════════════════════════════════════════════════════
section "F 网关鉴权（gateway_auth_required=true）"
stop_gateway
start_gateway "--auth-required --api-key s3cret"
HOME_F="$WORK/home-f"
mkdir -p "$HOME_F"
if run_setup "$HOME_F" 4 CODEFREE2API_MODEL=GLM-5.3-TokenPlan >"$WORK/f1.log" 2>&1; then
  bad "未给 key 且需鉴权时应失败"
else
  ok "未给 key 时报错退出"
fi
expect_contains "$WORK/f1.log" "网关启用了鉴权" "提示需要 API key"
if run_setup "$HOME_F" 4 CODEFREE2API_MODEL=GLM-5.3-TokenPlan CODEFREE2API_API_KEY=s3cret >"$WORK/f2.log" 2>&1; then
  ok "给出正确 key 后安装成功"
else
  bad "正确 key 仍失败：$(tail -n 5 "$WORK/f2.log")"
fi
expect_contains "$HOME_F/.codex/config.toml" 'experimental_bearer_token = "s3cret"' "provider 写入网关 key"
expect_contains "$HOME_F/.codefree2api/claude-code.env" "export ANTHROPIC_AUTH_TOKEN='s3cret'" "Claude env 写入网关 key"
if run_setup "$HOME_F" 4 CODEFREE2API_MODEL=GLM-5.3-TokenPlan CODEFREE2API_API_KEY=wrong >"$WORK/f3.log" 2>&1; then
  bad "错误 key 应失败"
else
  ok "错误 key 被拒绝"
fi
expect_contains "$WORK/f3.log" "网关 API key 无效" "错误 key 给出中文提示"
stop_gateway

# ══ 用例 G：一个客户端都没装 ══════════════════════════════════════════════
# 回归用例：verify_codex_catalog 早先用裸 `return` 退出，会把 command -v 的 1
# 当成函数返回值，在 set -e 下让脚本静默中断——Codex 配好了，Claude/OmO 整段跳过。
section "G 客户端未安装（PATH 里没有 codex/claude/omo）"
MIN="$WORK/bin-min"
mkdir -p "$MIN"
cp "$SHIM/python3" "$SHIM/curl" "$MIN"/
chmod 755 "$MIN"/*
MIN_PATH="$(cygpath -u "$MIN" 2>/dev/null || printf '%s' "$MIN")"
HOME_G="$WORK/home-g"
mkdir -p "$HOME_G/.codex"
start_gateway ""
if env -i \
  HOME="$HOME_G" \
  PATH="$MIN_PATH:/usr/bin:/bin" \
  TMPDIR="$WORK/tmp" \
  PYTHONUTF8=1 \
  PYTHONIOENCODING=utf-8 \
  CODEFREE2API_URL="${GW_URL:-}" \
  CODEFREE2API_STATE_DIR="$HOME_G/.codefree2api" \
  CODEFREE2API_ACTION=4 \
  CODEFREE2API_MODEL=GLM-5.3-TokenPlan \
  bash "$SETUP_SH" </dev/null >"$WORK/g.log" 2>&1; then
  ok "缺客户端时安装仍以 0 退出"
else
  bad "缺客户端时安装被中断：$(tail -n 5 "$WORK/g.log")"
fi
expect_contains "$HOME_G/.codex/config.toml" 'model = "GLM-5.3-TokenPlan"' "Codex 配置仍写入"
expect_contains "$HOME_G/.codefree2api/claude-code.env" "ANTHROPIC_MODEL=" "Claude 配置仍写入"
expect_contains "$HOME_G/.omo/agent/models.json" "GLM-5.3-TokenPlan" "OmO 配置仍写入"
expect_contains "$WORK/g.log" "未检测到 codex" "提示未安装 codex"
stop_gateway

printf '\n通过 %d 项，失败 %d 项\n' "$PASS" "$FAIL"
[[ "$FAIL" -eq 0 ]]
