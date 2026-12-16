#!/usr/bin/env bash
# 本次 CI 发布的统一版本号：桌面作业与 release.sh 必须共用，避免同一次运行出现
# `ci-<run_number>` 和 `ci-<sha>` 两套版本，导致标签发布时 CLI 用标签名、安装包却用运行号。
#
# 规则：
#   * `v*` 标签：原样使用标签名（含 v），与 GitHub Release 一致；
#   * 分支 / PR / 手动触发：`ci-<commit 前 7 位>`。
set -euo pipefail

if [[ "${1:-}" == "--self-test" ]]; then
    script="$0"
    check() {
        local want="$1"
        shift
        local got
        got="$(env "$@" "$script")"
        if [[ "$got" != "$want" ]]; then
            echo "FAIL：期望 '$want'，实际 '$got'（$*）" >&2
            return 1
        fi
        echo "ok：$want"
    }
    check "v1.2.3" GITHUB_REF=refs/tags/v1.2.3 GITHUB_REF_NAME=v1.2.3 GITHUB_SHA=0123456789abcdef
    check "ci-0123456" GITHUB_REF=refs/heads/main GITHUB_REF_NAME=main GITHUB_SHA=0123456789abcdef
    check "ci-0123456" GITHUB_REF=refs/pull/7/merge GITHUB_REF_NAME=7/merge GITHUB_SHA=0123456789abcdef
    exit 0
fi

if [[ "${GITHUB_REF:-}" == refs/tags/* ]]; then
    if [[ -z "${GITHUB_REF_NAME:-}" ]]; then
        echo "错误：标签构建缺少 GITHUB_REF_NAME，无法生成发布版本号" >&2
        exit 1
    fi
    printf '%s\n' "$GITHUB_REF_NAME"
    exit 0
fi

sha="${GITHUB_SHA:-}"
if (( ${#sha} < 7 )); then
    echo "错误：GITHUB_SHA 缺失或短于 7 位，无法生成 CI 版本号" >&2
    exit 1
fi
printf 'ci-%s\n' "${sha:0:7}"
