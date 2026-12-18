#!/usr/bin/env bash
# 本次 CI 发布的统一版本号：桌面作业与 release.sh 必须共用，避免同一次运行出现
# `ci-<run_number>` 和 `ci-<sha>` 两套版本，导致标签发布时 CLI 用标签名、安装包却用运行号。
#
# 规则：
#   * 手动发布入口指定 RELEASE_VERSION：必须与根目录 VERSION 一致；
#   * `v*` 标签：必须与根目录 VERSION 一致（如 VERSION=1.2.3 时只接受 v1.2.3）；
#   * 分支 / PR / 手动触发且未指定版本：`ci-<commit 前 7 位>`。
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
version_file="${VERSION_FILE:-$root/VERSION}"

if [[ "${1:-}" == "--self-test" ]]; then
    script="$0"
    tmp="$(mktemp -d)"
    trap 'rm -rf "$tmp"' EXIT
    printf '1.2.3\n' > "$tmp/VERSION"
    check() {
        local want="$1"
        shift
        local got
        got="$(env VERSION_FILE="$tmp/VERSION" "$@" "$script")"
        if [[ "$got" != "$want" ]]; then
            echo "FAIL：期望 '$want'，实际 '$got'（$*）" >&2
            return 1
        fi
        echo "ok：$want"
    }
    check "v1.2.3" GITHUB_REF=refs/tags/v1.2.3 GITHUB_REF_NAME=v1.2.3 GITHUB_SHA=0123456789abcdef
    check "ci-0123456" GITHUB_REF=refs/heads/main GITHUB_REF_NAME=main GITHUB_SHA=0123456789abcdef
    check "ci-0123456" GITHUB_REF=refs/pull/7/merge GITHUB_REF_NAME=7/merge GITHUB_SHA=0123456789abcdef
    check "v1.2.3" RELEASE_VERSION=v1.2.3 GITHUB_REF=refs/heads/main GITHUB_SHA=0123456789abcdef
    if env VERSION_FILE="$tmp/VERSION" GITHUB_REF=refs/tags/v9.9.9 GITHUB_REF_NAME=v9.9.9 GITHUB_SHA=0123456789abcdef "$script" >/dev/null 2>&1; then
        echo "FAIL：标签与 VERSION 不一致时仍返回成功" >&2
        exit 1
    fi
    echo "ok：拒绝与 VERSION 不一致的标签"
    if env VERSION_FILE="$tmp/VERSION" RELEASE_VERSION=v9.9.9 GITHUB_REF=refs/heads/main GITHUB_SHA=0123456789abcdef "$script" >/dev/null 2>&1; then
        echo "FAIL：手动版本与 VERSION 不一致时仍返回成功" >&2
        exit 1
    fi
    echo "ok：拒绝与 VERSION 不一致的手动版本"
    exit 0
fi

read_version() {
    if [[ ! -f "$version_file" ]]; then
        echo "错误：找不到版本源文件 ${version_file}" >&2
        exit 1
    fi
    local value
    value="$(tr -d ' \t\r\n' < "$version_file")"
    printf '%s\n' "${value#v}"
}

if [[ -n "${RELEASE_VERSION:-}" ]]; then
    if [[ ! "$RELEASE_VERSION" =~ ^v[0-9]+(\.[0-9]+){2,3}$ ]]; then
        echo "错误：RELEASE_VERSION 格式无效：${RELEASE_VERSION}（期望 vX.Y.Z 或 vX.Y.Z.W）" >&2
        exit 1
    fi
    expected_version="$(read_version)"
    if [[ "$RELEASE_VERSION" != "v$expected_version" ]]; then
        echo "错误：手动发布版本 $RELEASE_VERSION 与 VERSION（v${expected_version}）不一致" >&2
        exit 1
    fi
    printf '%s\n' "$RELEASE_VERSION"
    exit 0
fi

if [[ "${GITHUB_REF:-}" == refs/tags/* ]]; then
    if [[ -z "${GITHUB_REF_NAME:-}" ]]; then
        echo "错误：标签构建缺少 GITHUB_REF_NAME，无法生成发布版本号" >&2
        exit 1
    fi
    expected_version="$(read_version)"
    if [[ "$GITHUB_REF_NAME" != "v$expected_version" ]]; then
        echo "错误：发布标签 $GITHUB_REF_NAME 与 VERSION（v${expected_version}）不一致" >&2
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
