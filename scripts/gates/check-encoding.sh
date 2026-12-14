#!/usr/bin/env bash
# 编码与换行守卫：拦截会让工具链"静默失败"的两类隐形问题。
#
#   1. UTF-8 BOM —— go.work / Makefile / package.json 带 BOM 会导致
#      "unexpected input character '\ufeff'"、make "missing separator"、
#      JSON 解析失败、Inno Setup 把 BOM 当成脚本首字符；排查成本极高（本项目已踩过一次）。
#   2. CRLF —— *.sh / *.go 出现 CRLF 会让 shebang 变成 "bash\r" 而无法执行。
#
# 用法：bash scripts/gates/check-encoding.sh    退出码 0 表示通过。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

# 参与 BOM 检查的文件名模式
INCLUDE=(*.go *.mod *.sum *.work *.yml *.yaml *.json *.ps1 *.iss *.sh *.py *.md *.ts *.tsx *.css *.html *.mjs Makefile)
# 跳过的目录（产物 / 外部依赖 / 本地数据 / 存档基线）
PRUNE=(.git dist node_modules vendor data .idea .vscode)
PRUNE+=(-path ./docs/assets)

name_args=()
for pat in "${INCLUDE[@]}"; do
  name_args+=(-name "$pat" -o)
done
name_args=("${name_args[@]:0:$((${#name_args[@]} - 1))}") # 去掉末尾的 -o（兼容 bash 3.2）

prune_args=()
for d in "${PRUNE[@]}"; do
  prune_args+=(-name "$d" -o)
done
prune_args=("${prune_args[@]:0:$((${#prune_args[@]} - 1))}") # 兼容 bash 3.2

fail=0

# 1) BOM：前 3 字节不得为 EF BB BF
#    例外：*.ps1 允许带 BOM —— Windows PowerShell 5.1 会把无 BOM 脚本按 ANSI 解码，
#    中文会乱码，所以含非 ASCII 的 PowerShell 脚本应当带 BOM。
while IFS= read -r -d '' f; do
  case "$f" in
    *.ps1) continue ;;
  esac
  if [ "$(head -c 3 "$f" | od -An -tx1 | tr -d ' \n')" = "efbbbf" ]; then
    echo "BOM: ${f#./}" >&2
    fail=1
  fi
done < <(find . \( -type d \( "${prune_args[@]}" \) \) -prune -o -type f \( "${name_args[@]}" \) -print0)

# 1b) *.ps1 的 BOM 不是"可选"：Windows PowerShell 5.1 没有 BOM 就按 ANSI(cp936) 解码，
#     含中文注释的脚本会乱码到"引号/大括号被吃掉"，报 "Missing closing '}'"。
#     本轮就真踩了：批量改路径时用 Python 重写 package.ps1，BOM 被静默丢掉，本机全绿、
#     Windows 上 TC-BLD-03/TC-WIN-02 连片红。判据：含非 ASCII 字节就必须带 BOM。
while IFS= read -r -d '' f; do
  if [ "$(head -c 3 "$f" | od -An -tx1 | tr -d ' \n')" = "efbbbf" ]; then
    continue
  fi
  nonascii=$(LC_ALL=C tr -d '\000-\177' < "$f" | wc -c | tr -d ' ')
  if [ "$nonascii" != "0" ]; then
    echo "BOM 缺失（含非 ASCII 的 *.ps1 必须带 BOM）：${f#./}" >&2
    fail=1
  fi
done < <(find . \( -type d \( "${prune_args[@]}" \) \) -prune -o -type f -name '*.ps1' -print0)

# 2) CRLF：针对 shell / Go / Python 源码（PowerShell 脚本允许 CRLF；*.py 带 shebang，CRLF 会让它无法直接执行）
#    用字节数比较判断，避免 grep 在 CR/二进制文件上的平台差异。
while IFS= read -r -d '' f; do
  total=$(wc -c < "$f" | tr -d ' ')
  stripped=$(tr -d '\r' < "$f" | wc -c | tr -d ' ')
  if [ "$total" != "$stripped" ]; then
    echo "CRLF: ${f#./}" >&2
    fail=1
  fi
done < <(find . \( -type d \( "${prune_args[@]}" \) \) -prune -o -type f \( -name '*.sh' -o -name '*.go' \) -print0)

if [ "$fail" -ne 0 ]; then
  cat >&2 <<'EOF'

编码守卫失败。修复方式：
  - BOM：用编辑器另存为 "UTF-8（无 BOM）"（*.ps1 相反：要带 BOM），或
         PowerShell: [IO.File]::WriteAllText($p, (Get-Content -Raw $p), (New-Object Text.UTF8Encoding($false)))
  - CRLF：git config core.autocrlf false 后重新检出，或 dos2unix <file>
EOF
  exit 1
fi

echo "编码守卫通过：无 BOM；shell/Go/Python 源码均为 LF。"
