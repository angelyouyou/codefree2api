#!/usr/bin/env bash
# bundle.sh —— 把服务二进制打成 macOS 的 .app（可选再接一个 DMG）。
#
# 现状（必须说清楚）：
#   * 打包本身是完整可用的：双击 .app 会起服务、等 /healthz 就绪、再打开控制台；
#     退出用 Contents/MacOS/stop（或 launchctl）。
#   * 菜单栏外壳（形态 B）**已实现**：AppKit + CGO，代码在 src/cmd/server/desktop_darwin.m。
#     因此**打 .app 需要 Command Line Tools（clang）**：没有 C 编译器时链接会失败，
#     这不是可选依赖。拿不到编译器的机器可以用 `--binary` 复用别人编好的二进制。
#     自检：`Contents/MacOS/codefree2api-server -desktop-selftest`，退出码 3 = 环境不具备。
#   * 应用图标是接上的：`build/icons/Icon.icns` 打进 `Contents/Resources/AppIcon.icns`，
#     Info.plist 里写 `CFBundleIconFile=AppIcon`。Finder 里好不好看只能在 Mac 上看，
#     但"图标文件在包里、plist 指向它、字节与源文件一致"这三件事任何平台都能验
#     （`scripts/check-macos-bundle.py`，也是 CI 的一步）。
#   * `--no-sign` 是给"非 macOS 上离线组装 + 结构校验"用的：跳过 codesign 与 DMG，
#     产出的 .app 目录结构、Info.plist、图标、Mach-O、LaunchAgent 模板都是真的，
#     但**没有签名**，拷到 Mac 后要先 `codesign --force --deep --sign -` 或临时
#     `xattr -d com.apple.quarantine`（见《安装指南》§5）。
#
# 为什么用 launcher.sh 而不是直接把 binary 当 CFBundleExecutable：
# 没有菜单栏时，双击后用户看不到任何反馈；launcher 至少把控制台打开，
# 让"应用启动了"这件事可被观测。
#
# 用法：
#   bash build/macos/bundle.sh                      # 构建 + 打包 + 尝试出 DMG
#   bash build/macos/bundle.sh --version 1.2.3      # 指定版本号
#   bash build/macos/bundle.sh --binary path/to/bin # 复用已编译好的二进制
#   bash build/macos/bundle.sh --dry-run            # 只打印将要执行的步骤（任意平台可跑）
set -euo pipefail

VERSION="dev"
OUT="dist/release"
BINARY=""
DRY_RUN=0
MAKE_DMG=1
ASSEMBLE_ONLY=0

usage() {
    cat <<'USAGE'
用法：bash build/macos/bundle.sh [选项]

  --version <v>    版本号（默认 dev；写入 Info.plist 与文件名）
  --out <dir>      输出目录（默认 dist/release）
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
        --binary) BINARY="${2:?--binary 缺少取值}"; shift 2 ;;
        --no-dmg) MAKE_DMG=0; shift ;;
        --no-sign) ASSEMBLE_ONLY=1; MAKE_DMG=0; shift ;;
        --dry-run) DRY_RUN=1; shift ;;
        -h|--help) usage; exit 0 ;;
        *) echo "未知参数：$1" >&2; usage; exit 2 ;;
    esac
done

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
APP_NAME="CodeFree 2API.app"
APP_DIR="$ROOT/$OUT/$APP_NAME"
EXE_NAME="codefree2api-server"
BUNDLE_ID="com.codefree2api.app"
DMG_PATH="$ROOT/$OUT/codefree2api-$VERSION-macos.dmg"

# 应用图标：真源是 `scripts/gen-icons.py` 的产物 build/icons/Icon.icns（与 .ico、模板图同
# 一张源图）。这里保留 build/macos/AppIcon.icns 作为兼容路径，但**不再静默跳过**——
# 图标文件缺失时直接报错，因为"少一个 if 就不打包图标"正是上一版的问题。
ICON_NAME="AppIcon"
if [ -f "$ROOT/build/icons/Icon.icns" ]; then
    ICON_SRC="$ROOT/build/icons/Icon.icns"
elif [ -f "$ROOT/build/macos/AppIcon.icns" ]; then
    ICON_SRC="$ROOT/build/macos/AppIcon.icns"
else
    ICON_SRC=""
fi

# Info.plist：LSUIElement=1 表示"不出现在 Dock、没有菜单栏"，
# 这与当前形态一致（菜单栏未实现），不是随手抄来的默认值。
info_plist() {
    cat <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>CodeFree 2API</string>
  <key>CFBundleDisplayName</key><string>CodeFree 2API</string>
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
# 由 build/macos/bundle.sh 生成。启动服务 → 等待健康检查 → 打开控制台 → 等退出。
set -eu
DIR="$(cd "$(dirname "$0")" && pwd)"
"$DIR/codefree2api-server" "$@" &
pid=$!
trap 'kill -TERM "$pid" 2>/dev/null || true' INT TERM
# 最多等 10s（50 × 0.2s）；curl 不存在时直接打开浏览器，不阻塞启动。
i=0
while [ "$i" -lt 50 ]; do
    if command -v curl >/dev/null 2>&1 && curl -fsS http://127.0.0.1:7864/healthz >/dev/null 2>&1; then
        break
    fi
    sleep 0.2
    i=$((i + 1))
done
open http://127.0.0.1:7864/console/ >/dev/null 2>&1 || true
wait "$pid"
LAUNCHER
}

# stop：没有菜单栏时，这是唯一"正常退出"的入口。
stop_script() {
    cat <<'STOP'
#!/bin/sh
# 停止由 .app 启动的服务（也会顺带卸掉 LaunchAgent，若已安装）。
set -eu
launchctl remove com.codefree2api.agent >/dev/null 2>&1 || true
pkill -TERM -f 'CodeFree 2API.app/Contents/MacOS/codefree2api-server' >/dev/null 2>&1 || true
echo "已发送停止信号。"
STOP
}

quickstart_text() {
    cat <<TXT
CodeFree 2API（macOS，版本 ${VERSION}）

1. 双击 CodeFree 2API.app：会启动服务，并在浏览器打开控制台。
2. 退出：在应用包内运行 Contents/MacOS/stop（或在终端 kill 对应进程）。
3. 开机自启：运行 deploy/macos/install-autostart.sh（写入 ~/Library/LaunchAgents）。

说明：真机出包的版本在菜单栏有一个图标，点开是「打开控制台 / 打开数据目录 / 打开日志 /
      授权状态 / 开机自动启动 / 退出」，平时不需要看这个文件。
      若你手上的是**离线组装的结构样本**（非 macOS 上 --no-sign 的产物，包内二进制
      CGO_ENABLED=0，不含 AppKit），则没有菜单栏，请按上面 1/2 的方式启动与退出。
数据与日志：~/Library/Application Support/codefree2api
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
    echo "  $APP_NAME/Contents/Resources/com.codefree2api.agent.plist"
    echo "  $APP_NAME/Contents/Resources/快速开始.txt"
    if [ -n "$ICON_SRC" ]; then
        echo "[dry-run] 图标来源：${ICON_SRC}（$(wc -c < "$ICON_SRC" | tr -d ' ') 字节）"
    else
        echo "[dry-run] 图标来源：❌ 找不到 build/icons/Icon.icns（真打包会报错）"
    fi
    echo "[dry-run] Info.plist 内容："
    info_plist | sed 's/^/    /'
    echo "[dry-run] launcher.sh 内容："
    launcher_script | sed 's/^/    /'
    if [ "$MAKE_DMG" -eq 1 ]; then
        echo "[dry-run] DMG：hdiutil create -volname 'CodeFree 2API' -srcfolder $APP_DIR -ov -format UDZO $DMG_PATH"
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
    echo "错误：找不到应用图标（build/icons/Icon.icns）。" >&2
    echo "      图标由 python3 scripts/gen-icons.py 从同一张源图生成，先跑它再打包。" >&2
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
    #    scripts/check-macos-bundle.py 的 MAC-APP-04 会按宿主断言 CGO 的期望值。
    if [ "$(uname -s)" = "Darwin" ]; then
        CGO_VALUE=1
        echo "==> 构建（CGO_ENABLED=1，darwin/$(go env GOARCH)，含 AppKit 菜单栏）"
    else
        CGO_VALUE=0
        echo "==> 构建（CGO_ENABLED=0，非 macOS 主机：产出的是无菜单栏的结构样本）"
    fi
    ( cd "$ROOT/src" && CGO_ENABLED="$CGO_VALUE" GOOS=darwin go build -tags desktop -trimpath \
        -ldflags "-s -w -X main.version=$VERSION" \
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
launcher_script > "$APP_DIR/Contents/MacOS/launcher.sh"
stop_script > "$APP_DIR/Contents/MacOS/stop"
quickstart_text > "$APP_DIR/Contents/Resources/快速开始.txt"
chmod +x "$APP_DIR/Contents/MacOS/launcher.sh" "$APP_DIR/Contents/MacOS/stop"

# LaunchAgent 模板由二进制自己生成：与菜单里"开机自动启动"用的是同一份逻辑，
# 脚本不再抄一遍 XML（抄一份就会漂移一份）。
# `-print-autostart` 是纯 Go 的 XML 生成，跨平台可用；但**不能执行 .app 里那个 darwin
# 二进制**（非 macOS 上跑不了 Mach-O），所以离线组装时临时编一个本机二进制来生成这一份。
PLIST_HELPER_DIR="$ROOT/$OUT/.plist-helper"
if [ "$(uname -s)" = "Darwin" ]; then
    PLIST_BIN="$APP_DIR/Contents/MacOS/$EXE_NAME"
else
    PLIST_BIN="$PLIST_HELPER_DIR/$EXE_NAME"
    mkdir -p "$PLIST_HELPER_DIR"
    echo "==> 编译本机 plist 生成器（不能执行包内 darwin 二进制）"
    ( cd "$ROOT/src" && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$PLIST_BIN" ./cmd/server )
fi
"$PLIST_BIN" -print-autostart plist \
    -exe "$APP_DIR/Contents/MacOS/$EXE_NAME" \
    -data-dir "$HOME/Library/Application Support/codefree2api" \
    > "$APP_DIR/Contents/Resources/com.codefree2api.agent.plist"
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
    echo "==> 生成 DMG"
    mkdir -p "$(dirname "$DMG_PATH")"
    rm -f "$DMG_PATH"
    hdiutil create -volname "CodeFree 2API" -srcfolder "$APP_DIR" -ov -format UDZO "$DMG_PATH" >/dev/null
    ( cd "$(dirname "$DMG_PATH")" && shasum -a 256 "$(basename "$DMG_PATH")" > "$(basename "$DMG_PATH").sha256" )
fi

echo "==> 完成：$APP_DIR"
# 写成 if 而不是 `[ ... ] && echo`：后者在条件为假时整条语句返回 1，配上 set -e
# 会让 `--no-dmg`（以及新的 `--no-sign`）以失败码退出 —— 明明打包成功了。
if [ "$MAKE_DMG" -eq 1 ]; then
    echo "==> 完成：$DMG_PATH"
fi
