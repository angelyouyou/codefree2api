#!/usr/bin/env bash
# 四平台发布打包：先并入两端桌面制品，再由 make-release.py 统一出 checksums/manifest。
# 桌面制品必须与 CLI 使用同一版本号，且要在 make-release.py 之前放进 dist/release，
# 否则 checksums.txt 覆盖不到 setup.exe / 桌面包 zip / DMG，manifest.json 也会漏项。
set -euo pipefail

ver="$(bash scripts/ci/release-version.sh)"
stage="$(python3 -c 'import sys; sys.path.insert(0, "scripts"); import layout; print(layout.STAGE)')"
release="$(python3 -c 'import sys; sys.path.insert(0, "scripts"); import layout; print(layout.OUT)')"
mkdir -p "$release"

# GitHub artifact 解包后保留上传时的相对路径，桌面制品位于 .../release/ 下。
shopt -s nullglob
desktop_win_zip=("$stage"/desktop-win/release/*_desktop.zip)
desktop_win_setup=("$stage"/desktop-win/release/*_desktop_setup.exe)
desktop_win_msi=("$stage"/desktop-win/release/*_desktop.msi)
desktop_mac_dmg=("$stage"/desktop-mac/release/*.dmg)

if (( ${#desktop_win_zip[@]} < 2 || ${#desktop_win_setup[@]} < 2 || ${#desktop_win_msi[@]} < 2 || ${#desktop_mac_dmg[@]} == 0 )); then
    echo "错误：发布缺少桌面制品（需要 amd64/arm64 两套 zip、setup.exe、MSI 和 macOS DMG）" >&2
    echo "  desktop-win zip: ${#desktop_win_zip[@]}，setup: ${#desktop_win_setup[@]}，msi: ${#desktop_win_msi[@]}，mac dmg: ${#desktop_mac_dmg[@]}" >&2
    exit 1
fi

for src in "${desktop_win_zip[@]}" "${desktop_win_setup[@]}" "${desktop_win_msi[@]}" "${desktop_mac_dmg[@]}"; do
    name="$(basename "$src")"
    case "$name" in
        *"_${ver}_"*) ;;
        *)
            echo "错误：桌面制品版本与发布版本不一致：${name}（期望版本 ${ver}）" >&2
            exit 1
            ;;
    esac
    cp "$src" "$release"/
done

python scripts/release/make-release.py --version "$ver"
prefix="$(python3 -c 'import sys; sys.path.insert(0, "scripts"); import layout; print(layout.artifact_prefix())')"
ls -lh "$release"/"${prefix}"_*
