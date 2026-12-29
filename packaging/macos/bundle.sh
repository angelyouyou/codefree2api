#!/usr/bin/env bash
# bundle.sh —— 把服务二进制打成 macOS 的 .app（可选再接一个 DMG）。
#
# 现状（必须说清楚）：
#   * 打包本身是完整可用的：双击 .app 会起服务、等它打印 console_url 再打开控制台；
#     退出用 Contents/MacOS/stop（或 launchctl）。
#   * 菜单栏外壳（形态 B）**已实现**：AppKit + CGO，代码在 src/internal/desktopapp/desktop_darwin.m。
#     因此**打 .app 需要 Command Line Tools（clang）**：没有 C 编译器时链接会失败，
#     这不是可选依赖。拿不到编译器的机器可以用 `--binary` 复用别人编好的二进制。
#     自检：`Contents/MacOS/codefree2api-server -desktop-selftest`，退出码 3 = 环境不具备。
#   * 应用图标是接上的：`packaging/icons/Icon.icns` 打进 `Contents/Resources/AppIcon.icns`，
#     Info.plist 里写 `CFBundleIconFile=AppIcon`。Finder 里好不好看只能在 Mac 上看，
#     但"图标文件在包里、plist 指向它、字节与源文件一致"这三件事任何平台都能验
#     （`scripts/gates/check-macos-bundle.py`，也是 CI 的一步）。
#   * `--no-sign` 是给"非 macOS 上离线组装 + 结构校验"用的：跳过 codesign 与 DMG，
#     产出的 .app 目录结构、Info.plist、图标、Mach-O、LaunchAgent 模板都是真的，
#     但**没有签名**，拷到 Mac 后要先 `codesign --force --deep --sign -` 或临时
#     `xattr -d com.apple.quarantine`（见《安装指南》§5）。
#
# 为什么用 launcher.sh 而不是直接把 binary 当 CFBundleExecutable：
# launcher 负责"起服务 → 读 console_url 行 → 首次打开控制台"；菜单栏图标由二进制
# 自身提供（desktop+CGO 的 NSStatusItem），双击后在状态栏出现。
#
# 用法：
#   bash packaging/macos/bundle.sh                      # 构建 + 打包 + 尝试出 DMG
#   bash packaging/macos/bundle.sh --version 1.2.3      # 指定版本号
#   bash packaging/macos/bundle.sh --binary path/to/bin # 复用已编译好的二进制
#   bash packaging/macos/bundle.sh --dry-run            # 只打印将要执行的步骤（任意平台可跑）
set -euo pipefail

VERSION=""
OUT="dist/release"
STAGE="dist/staging/macos"
ARCH=""
BINARY=""
DRY_RUN=0
MAKE_DMG=1
ASSEMBLE_ONLY=0

usage() {
    cat <<'USAGE'
用法：bash packaging/macos/bundle.sh [选项]

  --version <v>    版本号（默认读取根目录 VERSION；写入 Info.plist 与文件名）
  --out <dir>      可交付件目录（默认 dist/release；DMG 落这里）
  --stage <dir>    中间装配目录（默认 dist/staging/macos；未签名的 .app 落这里，不进交付目录）
  --arch <a>       覆盖 DMG 文件名里的架构标签（默认本机 go env GOARCH）
  --binary <path>  复用已编译的二进制，跳过 go build
  --no-dmg         只出 .app，不出 DMG
  --no-sign        跳过 codesign 与 DMG（任意平台可跑，产出未签名的 .app 目录 + 结构校验）
  --dry-run        只打印计划执行的命令与将要生成的文件内容
  -h, --help       显示本帮助

非 macOS 平台上只有 --no-sign 可用；真正的 DMG/签名/dyld 运行仍只能在 macOS 上验。
USAGE
}

while [ $# -gt 0 ]; do
    case "$1" in
        --version) VERSION="${2:?--version 缺少取值}"; shift 2 ;;
        --out) OUT="${2:?--out 缺少取值}"; shift 2 ;;
        --stage) STAGE="${2:?--stage 缺少取值}"; shift 2 ;;
        --arch) ARCH="${2:?--arch 缺少取值}"; shift 2 ;;
        --binary) BINARY="${2:?--binary 缺少取值}"; shift 2 ;;
        --no-dmg) MAKE_DMG=0; shift ;;
        --no-sign) ASSEMBLE_ONLY=1; MAKE_DMG=0; shift ;;
        --dry-run) DRY_RUN=1; shift ;;
        -h|--help) usage; exit 0 ;;
        *) echo "未知参数：$1" >&2; usage; exit 2 ;;
    esac
done

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
if [ -z "$VERSION" ]; then
    VERSION="$(tr -d ' \t\r\n' < "$ROOT/VERSION")"
fi
PRODUCT_JSON="$ROOT/packaging/product.json"
product_field() {
    sed -n "s/.*\"$1\":[[:space:]]*\"\\([^\"]*\\)\".*/\\1/p" "$PRODUCT_JSON"
}
DISPLAY_NAME="$(product_field display_name)"
BINARY_NAME="$(product_field binary_name)"
DATA_DIR_NAME="$(product_field data_dir_name)"
BUNDLE_ID="$(product_field macos_bundle_id)"
AGENT_ID="$(product_field macos_agent_id)"
ARTIFACT_PREFIX="$(product_field artifact_prefix)"
DEFAULT_PORT="$(sed -n 's/.*"default_port":[[:space:]]*\([0-9]*\).*/\1/p' "$PRODUCT_JSON")"
APP_NAME="${DISPLAY_NAME}.app"

# 目录参数归一化为「相对 ROOT 的前缀」：本脚本内部一律用 "$ROOT/$VAR/..." 拼路径。
# 若调用方传绝对路径，直接拼会变成 "$ROOT//abs/path" 跑到错误位置（ci.py 第 20 步踩过）。
# 这里把绝对路径折成相对 ROOT；不在 ROOT 之下则直接报错，避免把产物写到仓库外。
# 注意：函数在 $(...) 子 shell 里 exit 只退出子 shell，所以调用处必须 `|| exit 2`。
normalize_dir() {
    local flag="$1" value="$2"
    case "$value" in
      /*)
        if [ "${value#"$ROOT"/}" = "$value" ]; then
          echo "错误：$flag 的绝对路径必须位于仓库根之下：$value" >&2
          exit 2
        fi
        value="${value#"$ROOT"/}"
        ;;
    esac
    printf '%s' "$value"
}
OUT="$(normalize_dir --out "$OUT")" || exit 2
STAGE="$(normalize_dir --stage "$STAGE")" || exit 2

# dmg_probe 用一条最小 DMG 探测"本机到底能不能建盘映像"。
#
# 建盘要 disk arbitration / 内核侧许可，容器、受限终端（含某些安全沙箱）里会直接报
# "操作不被允许"。这不是 .app 的问题：此时 .app 已装配并可选签名，只是没法封成
# DMG。判成失败会让人以为是打包脚本坏了，而它其实完成了能完成的部分。所以先探测，
# 探测不过就以退出码 3（仓库约定的"这台机器验不了"）结束，并明说 .app 在哪。
#
# macOS 26 起 hdiutil create/convert 被标记为 deprecated，改用
# `diskutil image create from`；旧系统的该子命令不支持 --volumeName，回退 hdiutil。
have_diskutil_image() {
    diskutil image create from --help 2>&1 | grep -q -- '--volumeName'
}

dmg_probe() {
    local probe_dir probe_dmg
    probe_dir="$(mktemp -d "${TMPDIR:-/tmp}/cf2api-dmgprobe.XXXXXX")" || return 1
    probe_dmg="$probe_dir/probe.dmg"
    if have_diskutil_image; then
        diskutil image create from "$probe_dir" "$probe_dmg" --format UDZO --volumeName probe >/dev/null 2>&1
    else
        hdiutil create -volname probe -srcfolder "$probe_dir" -ov -format UDZO "$probe_dmg" >/dev/null 2>&1
    fi
    if [ -s "$probe_dmg" ]; then
        rm -rf "$probe_dir"
        return 0
    fi
    rm -rf "$probe_dir"
    return 1
}

# 架构标签只用于文件名（DMG 里装的就是本机架构的 .app）：
# 交叉编译 cgo 需要目标平台工具链，这里不做假 universal。
if [ -z "$ARCH" ]; then
    ARCH="$(cd "$ROOT/src" && go env GOARCH)"
fi

APP_DIR="$ROOT/$STAGE/$APP_NAME"
EXE_NAME="$BINARY_NAME"
DMG_PATH="$ROOT/$OUT/${ARTIFACT_PREFIX}_${VERSION}_macos_${ARCH}.dmg"

# 应用图标：真源是 `scripts/build/gen-icons.py` 的产物 packaging/icons/Icon.icns（与 .ico、模板图同
# 一张源图）。这里保留 packaging/macos/AppIcon.icns 作为兼容路径，但**不再静默跳过**——
# 图标文件缺失时直接报错，因为"少一个 if 就不打包图标"正是上一版的问题。
ICON_NAME="AppIcon"
if [ -f "$ROOT/packaging/icons/Icon.icns" ]; then
    ICON_SRC="$ROOT/packaging/icons/Icon.icns"
elif [ -f "$ROOT/packaging/macos/AppIcon.icns" ]; then
    ICON_SRC="$ROOT/packaging/macos/AppIcon.icns"
else
    ICON_SRC=""
fi

# Info.plist：LSUIElement=1 让 app 不出现在 Dock、只在菜单栏显示一个状态图标
# （菜单栏外壳由 desktop_darwin.m 的 NSStatusItem 提供，已实现）；这是菜单栏应用的标配，
# 不是随手抄来的默认值。
info_plist() {
    cat <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>$DISPLAY_NAME</string>
  <key>CFBundleDisplayName</key><string>$DISPLAY_NAME</string>
  <key>CFBundleIdentifier</key><string>$BUNDLE_ID</string>
  <key>CFBundleExecutable</key><string>launcher.sh</string>
  <key>CFBundleIconFile</key><string>$ICON_NAME</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$VERSION</string>
  <key>CFBundleVersion</key><string>$VERSION</string>
  <key>LSMinimumSystemVersion</key><string>11.0</string>
  <key>LSUIElement</key><true/>
  <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
PLIST
}

# launcher.sh：起服务、等就绪、开控制台、等退出。SIGTERM 会转发给服务进程，
# 这样 `stop` 与 LaunchAgent 的 stop 都能让服务优雅关闭（服务自己处理 SIGTERM）。
launcher_script() {
    cat <<'LAUNCHER'
#!/bin/sh
# 由 packaging/macos/bundle.sh 生成。启动服务 → 等服务打印 console_url → 打开控制台 → 等退出。
set -eu
DIR="$(cd "$(dirname "$0")" && pwd)"
# -desktop 显式声明桌面形态：自启项、安装器快捷方式与这里保持同一个约定。
LOG="${TMPDIR:-/tmp}/codefree2api-launcher.log"
"$DIR/__BINARY_NAME__" -desktop "$@" >"$LOG" 2>&1 &
pid=$!
trap 'kill -TERM "$pid" 2>/dev/null || true' INT TERM
# 最多等 10s（50 × 0.2s）：服务启动后会打印一行 console_url=…，用它拿真实端口——
# 设置页可以把端口改成固定值或自动，写死 7864 会打开错地址。
i=0
URL=""
while [ "$i" -lt 50 ]; do
    URL="$(sed -n 's/^console_url=//p' "$LOG" 2>/dev/null | head -n 1)"
    if [ -n "$URL" ]; then
        break
    fi
    sleep 0.2
    i=$((i + 1))
done
[ -n "$URL" ] || URL="http://127.0.0.1:__DEFAULT_PORT__/console/"
open "$URL" >/dev/null 2>&1 || true
wait "$pid"
LAUNCHER
}

# stop：脚本化退出入口（菜单栏里也有「退出」）；无 GUI 会话时用它兜底。
stop_script() {
    cat <<'STOP'
#!/bin/sh
# 停止由 .app 启动的服务（也会顺带卸掉 LaunchAgent，若已安装）。
set -eu
launchctl remove __AGENT_ID__ >/dev/null 2>&1 || true
pkill -TERM -f '__APP_NAME__/Contents/MacOS/__BINARY_NAME__' >/dev/null 2>&1 || true
echo "已发送停止信号。"
STOP
}

quickstart_text() {
    cat <<TXT
${DISPLAY_NAME}（macOS，版本 ${VERSION}）

1. 双击 ${APP_NAME}：会启动服务，并在浏览器打开控制台。
2. 退出：在应用包内运行 Contents/MacOS/stop（或在终端 kill 对应进程）。
3. 开机自启：运行 deploy/macos/install-autostart.sh（写入 ~/Library/LaunchAgents）。

说明：真机出包的版本在菜单栏有一个图标，点开是「打开页面 / 打开数据目录 / 打开日志 / 系统设置… /
      授权状态 / 开机自动启动 / 退出」，平时不需要看这个文件。
      若你手上的是**离线组装的结构样本**（非 macOS 上 --no-sign 的产物，包内二进制
      CGO_ENABLED=0，不含 AppKit），则没有菜单栏，请按上面 1/2 的方式启动与退出。
数据与日志：~/Library/Application Support/$DATA_DIR_NAME
TXT
}

if [ "$DRY_RUN" -eq 1 ]; then
    echo "[dry-run] 目标应用包：$APP_DIR"
    if [ -n "$BINARY" ]; then
        echo "[dry-run] 复用二进制：$BINARY"
    else
    if [ "$(uname -s)" = "Darwin" ]; then
        echo "[dry-run] 构建命令（macOS 主机，CGO_ENABLED=1，含 AppKit）：cd $ROOT/src && CGO_ENABLED=1 GOOS=darwin go build -tags desktop -trimpath -ldflags '-s -w -X main.version=$VERSION' -o $APP_DIR/Contents/MacOS/$EXE_NAME ./cmd/server"
    else
        echo "[dry-run] 构建命令（非 macOS 主机，CGO_ENABLED=0，结构样本）：cd $ROOT/src && CGO_ENABLED=0 GOOS=darwin go build -tags desktop -trimpath -ldflags '-s -w -X main.version=$VERSION' -o $APP_DIR/Contents/MacOS/$EXE_NAME ./cmd/server"
    fi
    fi
    echo "[dry-run] 应用包结构："
    echo "  $APP_NAME/Contents/Info.plist"
    echo "  $APP_NAME/Contents/MacOS/launcher.sh"
    echo "  $APP_NAME/Contents/MacOS/$EXE_NAME"
    echo "  $APP_NAME/Contents/MacOS/stop"
    echo "  $APP_NAME/Contents/Resources/$ICON_NAME.icns"
    echo "  $APP_NAME/Contents/Resources/$AGENT_ID.plist"
    echo "  $APP_NAME/Contents/Resources/快速开始.txt"
    echo "  $APP_NAME/Contents/Resources/使用说明.txt"
    echo "  $APP_NAME/Contents/Resources/更新说明.txt"
    if [ -n "$ICON_SRC" ]; then
        echo "[dry-run] 图标来源：${ICON_SRC}（$(wc -c < "$ICON_SRC" | tr -d ' ') 字节）"
    else
        echo "[dry-run] 图标来源：❌ 找不到 packaging/icons/Icon.icns（真打包会报错）"
    fi
    echo "[dry-run] Info.plist 内容："
    info_plist | sed 's/^/    /'
    echo "[dry-run] launcher.sh 内容："
    launcher_script | sed -e "s|__BINARY_NAME__|$BINARY_NAME|g" -e "s|__DEFAULT_PORT__|$DEFAULT_PORT|g" | sed 's/^/    /'
    if [ "$MAKE_DMG" -eq 1 ]; then
        echo "[dry-run] DMG：diskutil image create from $APP_DIR $DMG_PATH --format UDZO --volumeName '$DISPLAY_NAME'"
    else
        echo "[dry-run] 交付目录：$ROOT/${OUT}（本次只装配，不产 DMG）"
    fi
    if [ "$ASSEMBLE_ONLY" -eq 1 ]; then
        echo "[dry-run] 签名：跳过（--no-sign；仅组装目录 + 结构校验）"
    else
        echo "[dry-run] 签名：codesign --force --deep --sign - ${APP_DIR}（ad-hoc，需 macOS）"
    fi
    echo "[dry-run] 完成（未写任何文件）。"
    exit 0
fi

if [ "$(uname -s)" != "Darwin" ] && [ "$ASSEMBLE_ONLY" -ne 1 ]; then
    echo "错误：真正的 .app 打包（签名 / DMG / dyld 运行）只能在 macOS 上执行。" >&2
    echo "      在其他平台请加 --no-sign 做离线组装 + 结构校验，或用 --dry-run 只看逻辑。" >&2
    exit 2
fi

if [ -z "$ICON_SRC" ]; then
    echo "错误：找不到应用图标（packaging/icons/Icon.icns）。" >&2
    echo "      图标由 python3 scripts/build/gen-icons.py 从同一张源图生成，先跑它再打包。" >&2
    exit 2
fi

if [ -z "$BINARY" ]; then
    # CGO 取值由**宿主平台**决定，不是由模式决定，原因：
    #
    #  * 在 macOS 上（无论是否 --no-sign）：CGO_ENABLED=1。darwin 的 `-tags desktop` 走 AppKit
    #    真实现（desktop_darwin.m），必须有 C 编译器（Command Line Tools）。曾经这里恒为 0，
    #    理由是"那时菜单栏还没实现、包里不需要 C 代码"——理由已失效：CGO=0 打出来的 .app
    #    会静默回落到 desktop_stub，用户双击后既没有菜单栏图标、也没人告诉他为什么。
    #    `--no-sign` 只跳过 codesign/DMG，**不该顺手也把菜单栏去掉**。
    #
    #  * 在非 macOS 上（只能 --no-sign）：CGO_ENABLED=0。交叉编译 cgo 需要目标平台工具链，
    #    这里本来就链不到 AppKit。产物是**结构样本**：用来验 Info.plist / 图标 /
    #    LaunchAgent 模板 / launcher.sh 的结构，不是发给用户的 .app。
    #    scripts/gates/check-macos-bundle.py 的 MAC-APP-04 会按宿主断言 CGO 的期望值。
    if [ "$(uname -s)" = "Darwin" ]; then
        CGO_VALUE=1
        echo "==> 构建（CGO_ENABLED=1，darwin/$(go env GOARCH)，含 AppKit 菜单栏）"
    else
        CGO_VALUE=0
        echo "==> 构建（CGO_ENABLED=0，非 macOS 主机：产出的是无菜单栏的结构样本）"
    fi
    BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    SIGNING_LDFLAG=""
    if [ -n "${CODEFREE_SIGNING_SECRET:-}" ]; then
        SIGNING_SECRET="$(printf '%s' "$CODEFREE_SIGNING_SECRET" | tr -d '\r\n')"
        SIGNING_LDFLAG=" -X codefree2api/internal/upstream.CompiledSigningSecret=$SIGNING_SECRET"
    fi
    ( cd "$ROOT/src" && CGO_ENABLED="$CGO_VALUE" GOOS=darwin go build -tags desktop -trimpath \
        -ldflags "-s -w -X main.version=$VERSION -X main.buildTime=$BUILD_TIME$SIGNING_LDFLAG" \
        -o "$APP_DIR/Contents/MacOS/$EXE_NAME" ./cmd/server )
else
    echo "==> 复用二进制：$BINARY"
    mkdir -p "$APP_DIR/Contents/MacOS"
    cp "$BINARY" "$APP_DIR/Contents/MacOS/$EXE_NAME"
fi

echo "==> 组装应用包 $APP_NAME"
mkdir -p "$APP_DIR/Contents/MacOS" "$APP_DIR/Contents/Resources"
chmod +x "$APP_DIR/Contents/MacOS/$EXE_NAME"
info_plist > "$APP_DIR/Contents/Info.plist"
launcher_script | sed -e "s|__BINARY_NAME__|$BINARY_NAME|g" -e "s|__DEFAULT_PORT__|$DEFAULT_PORT|g" > "$APP_DIR/Contents/MacOS/launcher.sh"
stop_script | sed -e "s|__AGENT_ID__|$AGENT_ID|g" -e "s|__APP_NAME__|$APP_NAME|g" -e "s|__BINARY_NAME__|$BINARY_NAME|g" > "$APP_DIR/Contents/MacOS/stop"
quickstart_text > "$APP_DIR/Contents/Resources/快速开始.txt"
for doc in "使用说明.txt" "更新说明.txt"; do
    doc_src="$ROOT/packaging/docs/$doc"
    if [ ! -s "$doc_src" ]; then
        echo "错误：缺少随包文档 $doc_src（先运行 make sync-docs）。" >&2
        exit 2
    fi
    cp "$doc_src" "$APP_DIR/Contents/Resources/$doc"
done
chmod +x "$APP_DIR/Contents/MacOS/launcher.sh" "$APP_DIR/Contents/MacOS/stop"

# LaunchAgent 模板由二进制自己生成：与菜单里"开机自动启动"用的是同一份逻辑，
# 脚本不再抄一遍 XML（抄一份就会漂移一份）。
# `-print-autostart` 是纯 Go 的 XML 生成，跨平台可用；但**不能执行 .app 里那个 darwin
# 二进制**（非 macOS 上跑不了 Mach-O），所以离线组装时临时编一个本机二进制来生成这一份。
PLIST_HELPER_DIR="$ROOT/$STAGE/.plist-helper"
if [ "$(uname -s)" = "Darwin" ]; then
    PLIST_BIN="$APP_DIR/Contents/MacOS/$EXE_NAME"
else
    PLIST_BIN="$PLIST_HELPER_DIR/$EXE_NAME"
    mkdir -p "$PLIST_HELPER_DIR"
    echo "==> 编译本机 plist 生成器（不能执行包内 darwin 二进制）"
    ( cd "$ROOT/src" && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$PLIST_BIN" ./cmd/server )
fi
# 先把模板写进临时文件，校验非空后再 cp 进包，原因有两条：
#   1. 某些 macOS（本机实测 26/27 + arm64）首次把 AppKit 二进制的 stdout 直接重定向到
#      `.app` 内的新文件时会丢失输出，得到一个 0 字节 plist，却退出码仍是 0——静默出坏包。
#      写临时文件再 cp 可以绕开这条"执行产物直连 .app 内路径"的怪癖。
#   2. `-print-autostart` 若因任何原因没有输出，这里必须报错退出，而不是留下空模板
#      等结构校验（另一步）去兜——打包脚本自己要对自己的产物负责。
PLIST_TMP="$(mktemp "${TMPDIR:-/tmp}/cf2api-agent.XXXXXX")"
"$PLIST_BIN" -print-autostart plist \
    -exe "$APP_DIR/Contents/MacOS/$EXE_NAME" \
    -data-dir "$HOME/Library/Application Support/$DATA_DIR_NAME" \
    > "$PLIST_TMP"
if [ ! -s "$PLIST_TMP" ]; then
    echo "错误：-print-autostart 未产出 LaunchAgent 模板（临时文件为空）。" >&2
    rm -f "$PLIST_TMP"
    exit 1
fi
cp "$PLIST_TMP" "$APP_DIR/Contents/Resources/$AGENT_ID.plist"
rm -f "$PLIST_TMP"
[ "$(uname -s)" = "Darwin" ] || rm -rf "$PLIST_HELPER_DIR"

echo "==> 打入图标（$ICON_NAME.icns，源：$(basename "$(dirname "$ICON_SRC")")/$(basename "$ICON_SRC")）"
cp "$ICON_SRC" "$APP_DIR/Contents/Resources/$ICON_NAME.icns"

if [ "$ASSEMBLE_ONLY" -eq 1 ]; then
    echo "==> 跳过签名（--no-sign）：.app 目录结构已就绪但未签名"
    echo "    拷到 macOS 后先执行：codesign --force --deep --sign - \"$APP_NAME\""
    echo "    或对下载物：xattr -d com.apple.quarantine \"$APP_NAME\"（见《安装指南》§5）"
else
    echo "==> 临时签名（ad-hoc）"
    codesign --force --deep --sign - "$APP_DIR"
    codesign --verify --strict "$APP_DIR"
fi

if [ "$MAKE_DMG" -eq 1 ]; then
    if ! dmg_probe; then
        echo "==> 跳过 DMG：本机无法创建盘映像（hdiutil/diskutil 被拒，常见于容器/受限终端）" >&2
        echo "    .app 已产出：${APP_DIR}（结构校验可单独跑 check-macos-bundle.py）" >&2
        exit 3
    fi
    echo "==> 生成 DMG（Applications 快捷方式 + 拖动布局）"
    mkdir -p "$(dirname "$DMG_PATH")"
    rm -f "$DMG_PATH"
    DMG_STAGE="$(mktemp -d "${TMPDIR:-/tmp}/cf2api-dmg.XXXXXX")"
    cp -R "$APP_DIR" "$DMG_STAGE/"
    ln -s /Applications "$DMG_STAGE/Applications"
    # 背景图（中间箭头 + 「拖到右侧应用程序文件夹」提示）随仓库提供，
    # 1200x800 像素 + 144 DPI = 600x400pt，Retina 上 1:1 绘制不模糊；
    # CI 无需装 ImageMagick；图缺失时仍能出 DMG，只是没有背景示意。
    DMG_BG_SRC="$ROOT/packaging/macos/dmg-background.png"
    if [ -f "$DMG_BG_SRC" ]; then
        mkdir -p "$DMG_STAGE/.background"
        cp "$DMG_BG_SRC" "$DMG_STAGE/.background/dmg-bg.png"
    fi
    DMG_RW="${DMG_STAGE}.rw.dmg"
    if have_diskutil_image; then
        diskutil image create from "$DMG_STAGE" "$DMG_RW" --format UDRW --volumeName "$DISPLAY_NAME" >/dev/null 2>&1
    else
        hdiutil create -volname "$DISPLAY_NAME" -srcfolder "$DMG_STAGE" -fs HFS+ -ov -format UDRW "$DMG_RW" >/dev/null
    fi
    # 建盘前先卸掉同名残留卷。Finder 的 `disk "<卷名>"` 是全局名字匹配：本机若已有同名卷，
    # 新盘会挂成 "CodeFree 2API 1"，AppleScript 把布局写进旧卷，新 DMG 悄悄退回默认视图
    # （无背景、图标堆在左上角）。2026-12-13 的交付物就是这样坏的，而 osascript 与脚本都
    # 返回 0，所以这里既清残留，也在下面改成"布局没落盘就失败"。
    stale_vols="$(mount | sed -n "s|.* on \(/Volumes/${DISPLAY_NAME}[^)]*\) (.*|\\1|p")"
    if [ -n "$stale_vols" ]; then
        while IFS= read -r stale; do
            [ -n "$stale" ] || continue
            echo "==> 卸载同名残留卷：$stale"
            hdiutil detach "$stale" -force >/dev/null 2>&1 || true
        done <<EOF
$stale_vols
EOF
    fi
    if mount | grep -q " on /Volumes/$DISPLAY_NAME"; then
        echo "错误：同名卷无法卸载，无法保证 DMG 布局写到正确卷上" >&2
        rm -rf "$DMG_STAGE"
        rm -f "$DMG_RW" "$DMG_PATH"
        exit 4
    fi
    # 必须挂到默认 /Volumes/<卷名>：Finder 用卷名访问，挂到自定义 mountpoint 时 Finder
    # 认不到卷，.DS_Store 就写不出来。-noautoopen 阻止 Finder 自动弹窗，由下面的 osascript
    # 自己 open 再布局。
    MNT="$(hdiutil attach "$DMG_RW" -noautoopen -readwrite 2>/dev/null | sed -n 's|.*\(/Volumes/.*\)|\1|p' | tail -n 1)"
    if [ -z "${MNT:-}" ] || [ ! -d "$MNT" ]; then
        echo "错误：读写盘挂载失败，无法布置 DMG 窗口" >&2
        rm -rf "$DMG_STAGE"
        rm -f "$DMG_RW" "$DMG_PATH"
        exit 4
    fi
    # 卷名从实际挂载点取，不写死：写死时挂成 "... 1" 也会把布局写到别的卷。
    VOLNAME="$(basename "$MNT")"
    if [ "$VOLNAME" != "$DISPLAY_NAME" ]; then
        echo "错误：卷名不是 ${DISPLAY_NAME}（实际 ${VOLNAME}），布局脚本会写错目标" >&2
        hdiutil detach "$MNT" -force >/dev/null 2>&1 || true
        rm -rf "$DMG_STAGE"
        rm -f "$DMG_RW" "$DMG_PATH"
        exit 4
    fi
    LAYOUT_SCRIPT="$(mktemp "${TMPDIR:-/tmp}/cf2api-layout.XXXXXX")"
    LAYOUT_LOG="$(mktemp "${TMPDIR:-/tmp}/cf2api-layout-log.XXXXXX")"
    cat > "$LAYOUT_SCRIPT" <<'APPLESCRIPT'
-- 布局脚本：卷名由 argv 传入，绝不写死。
-- 写死卷名时，本机若已有同名卷（或新盘挂成 "... 1"），Finder 会把布局写到别的卷上，
-- 而 osascript 依旧返回 0 —— 交付物少一个 .DS_Store，用户看到的是默认视图。
on run argv
    set volName to item 1 of argv
    tell application "Finder"
        set d to disk named volName
        -- 卷的 POSIX 路径必须在 tell 之外取：在 tell 内再写 disk "<name>" 会被解析成
        -- "disk of disk"，as alias 直接 -1700 抛错。
        set volPath to POSIX path of (d as alias)
        tell d
            open
            set current view of container window to icon view
            set toolbar visible of container window to false
            set statusbar visible of container window to false
            set the bounds of container window to {200, 100, 800, 522}
            set opts to the icon view options of container window
            set arrangement of opts to not arranged
            set icon size of opts to 96
            -- 背景必须用「卷内相对路径」(file ".background:...")，不能用 POSIX 绝对 alias：
            -- 后者存的是绝对 bookmark，UDRW→UDZO 换卷后 inode/UUID 变化会让它失效，
            -- Finder 于是退回纯白背景。
            set bgDone to false
            try
                set background picture of opts to file ".background:dmg-bg.png"
                set bgDone to true
            end try
            if not bgDone then
                try
                    set background picture of opts to (POSIX file (volPath & ".background/dmg-bg.png") as alias)
                end try
            end if
            -- 窗口内容 600x400pt（背景图 1200x800px/144DPI 正好铺满）；app {150,200} 与
            -- Applications {450,200} 关于窗口中点 x=300 左右对称、y=200 垂直居中。
            -- 背景图里的箭头横跨 x≈212→412，正好落在两图标之间的空档、指向右侧 Applications。
            set position of item "__APP_NAME__" of container window to {150, 200}
            set position of item "Applications" of container window to {450, 200}
            update without registering applications
            delay 2
            -- 最后必须关窗：Finder 在窗口关闭时把布局落进 .DS_Store，
            -- 窗口开着就 detach 会丢掉刚设的视图选项。
            close
        end tell
    end tell
end run
APPLESCRIPT
    sed "s|__APP_NAME__|$APP_NAME|g" "$LAYOUT_SCRIPT" > "$LAYOUT_SCRIPT.rendered"
    mv "$LAYOUT_SCRIPT.rendered" "$LAYOUT_SCRIPT"
    if ! osascript "$LAYOUT_SCRIPT" "$VOLNAME" >>"$LAYOUT_LOG" 2>&1; then
        echo "警告：Finder 布局脚本首次执行失败，稍后重试一次（详见下方日志）" >&2
    fi
    sleep 2
    if [ ! -s "$MNT/.DS_Store" ]; then
        osascript "$LAYOUT_SCRIPT" "$VOLNAME" >>"$LAYOUT_LOG" 2>&1 || true
        sleep 2
    fi
    # 卷图标：Finder 里 DMG 文件显示的是"卷图标"，默认是白色磁盘。把 .app 的同一张
    # Icon.icns 放到卷根 .VolumeIcon.icns，再给卷打上"自定义图标"位（SetFile 随 CLT 提供）。
    # 少了这一步，DMG 在 Finder 里就是一个空白磁盘，跟 .app 的图标对不上。
    if [ -n "${ICON_SRC:-}" ] && [ -f "$ICON_SRC" ]; then
        cp "$ICON_SRC" "$MNT/.VolumeIcon.icns"
        if command -v SetFile >/dev/null 2>&1; then
            if ! SetFile -a C "$MNT"; then
                echo "警告：SetFile -a C 失败，DMG 图标可能仍是默认磁盘" >&2
            fi
        else
            echo "警告：找不到 SetFile（Xcode CLT），DMG 卷图标可能不生效" >&2
        fi
    else
        echo "警告：缺应用图标源（packaging/icons/Icon.icns），DMG 沿用默认磁盘图标" >&2
    fi
    # .fseventsd 是 Finder 接触卷时留下的索引目录，没必要进镜像。
    rm -rf "$MNT/.fseventsd"
    sync
    if [ ! -s "$MNT/.DS_Store" ]; then
        echo "错误：Finder 没有写出 .DS_Store（卷 ${VOLNAME}），DMG 打开会是默认视图。" >&2
        echo "      需要可用的 Finder 会话（无头/纯 SSH 环境写不了布局）；只要 .app 请用 --no-dmg。" >&2
        sed 's/^/    /' "$LAYOUT_LOG" >&2 || true
        hdiutil detach "$MNT" -force >/dev/null 2>&1 || true
        rm -f "$LAYOUT_SCRIPT" "$LAYOUT_LOG"
        rm -rf "$DMG_STAGE"
        rm -f "$DMG_RW" "$DMG_PATH"
        exit 4
    fi
    rm -f "$LAYOUT_SCRIPT" "$LAYOUT_LOG"
    detached=0
    for _ in 1 2 3; do
        if hdiutil detach "$MNT" >/dev/null 2>&1; then
            detached=1
            break
        fi
        sleep 2
    done
    if [ "$detached" -ne 1 ]; then
        echo "错误：卷 ${VOLNAME} 无法卸载，转换会读到半写状态，放弃本次 DMG" >&2
        rm -rf "$DMG_STAGE"
        rm -f "$DMG_RW" "$DMG_PATH"
        exit 4
    fi
    # Finder 在卷卸载时会重写卷根的 FinderInfo，把上面设好的 C 位覆盖掉（真机复现：
    # 卸载前 GetFileInfo -a 有 C，成品 DMG 里没有）。所以卸载后重新以读写方式挂载
    # 一次（-noautoopen 不让 Finder 打开），再设一次卷图标位并回读确认，然后才转换。
    if [ -n "${ICON_SRC:-}" ] && [ -f "$ICON_SRC" ]; then
        REFRESH_MNT="$(hdiutil attach "$DMG_RW" -readwrite -noautoopen 2>/dev/null | sed -n 's|.*\(/Volumes/.*\)|\1|p' | tail -n 1)"
        if [ -n "${REFRESH_MNT:-}" ]; then
            cp "$ICON_SRC" "$REFRESH_MNT/.VolumeIcon.icns"
            if ! SetFile -a C "$REFRESH_MNT"; then
                echo "警告：重新挂载后 SetFile -a C 失败，DMG 图标可能仍是默认磁盘" >&2
            fi
            attrs="$(GetFileInfo -a "$REFRESH_MNT" 2>/dev/null || true)"
            case "$attrs" in
                *C*) : ;;
                *) echo "警告：卷自定义图标位没设上（GetFileInfo -a = ${attrs:-空}），DMG 图标可能仍是默认磁盘" >&2 ;;
            esac
            hdiutil detach "$REFRESH_MNT" >/dev/null 2>&1 || true
        else
            echo "警告：重新挂载 $DMG_RW 失败，无法确认 DMG 卷图标位" >&2
        fi
    fi
    if have_diskutil_image; then
        diskutil image create from "$DMG_RW" "$DMG_PATH" --format UDZO >/dev/null 2>&1
    else
        hdiutil convert "$DMG_RW" -format UDZO -ov -o "${DMG_PATH%.dmg}" >/dev/null
    fi
    # 转换后再确认一次：UDZO 里丢了 .DS_Store 时前面所有布局工作都白费，
    # 必须在交付前发现，而不是等用户打开 DMG 看见图标堆在左上角。
    FINAL_MNT="$(hdiutil attach "$DMG_PATH" -nobrowse -readonly -noautoopen 2>/dev/null | sed -n 's|.*\(/Volumes/.*\)|\1|p' | tail -n 1)"
    if [ -z "${FINAL_MNT:-}" ] || [ ! -s "$FINAL_MNT/.DS_Store" ]; then
        echo "错误：生成的 DMG 缺少 .DS_Store（窗口布局丢失）：$DMG_PATH" >&2
        [ -n "${FINAL_MNT:-}" ] && hdiutil detach "$FINAL_MNT" -force >/dev/null 2>&1 || true
        rm -rf "$DMG_STAGE"
        rm -f "$DMG_RW" "$DMG_PATH"
        exit 4
    fi
    hdiutil detach "$FINAL_MNT" -force >/dev/null 2>&1 || true
    rm -rf "$DMG_STAGE"
    rm -f "$DMG_RW"
    # DMG 文件本身的图标：卷图标只在挂载后生效，Finder 里那个"文件图标"还得单独设。
    # 用 NSWorkspace setIcon:forFile:options:（走 JXA 调 AppKit），它会写 ResourceFork +
    # FinderInfo 的 C 位；失败只告警——这是观感项，不该让整包构建失败。
    if [ -f "$ROOT/packaging/icons/Icon.icns" ]; then
        if ! DMG_ICON_SRC="$ROOT/packaging/icons/Icon.icns" DMG_TARGET="$(cd "$(dirname "$DMG_PATH")" && pwd)/$(basename "$DMG_PATH")" \
            osascript -l JavaScript -e '
ObjC.import("AppKit");
const env = $.NSProcessInfo.processInfo.environment;
const icon = $.NSImage.alloc.initWithContentsOfFile(env.objectForKey("DMG_ICON_SRC").js);
if (!icon || icon.isNil()) { "no-icon" } else {
  $.NSWorkspace.sharedWorkspace.setIconForFileOptions(icon, env.objectForKey("DMG_TARGET").js, 0).js;
}
' >/dev/null 2>&1; then
            echo "警告：给 DMG 设文件图标失败（NSWorkspace setIcon），Finder 里可能显示默认镜像图标" >&2
        fi
    fi
    ( cd "$(dirname "$DMG_PATH")" && shasum -a 256 "$(basename "$DMG_PATH")" > "$(basename "$DMG_PATH").sha256" )
fi

echo "==> 完成：$APP_DIR"
# 写成 if 而不是 `[ ... ] && echo`：后者在条件为假时整条语句返回 1，配上 set -e
# 会让 `--no-dmg`（以及新的 `--no-sign`）以失败码退出 —— 明明打包成功了。
if [ "$MAKE_DMG" -eq 1 ]; then
    echo "==> 完成：$DMG_PATH"
fi
