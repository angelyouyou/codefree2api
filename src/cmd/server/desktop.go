// desktop.go 定义桌面外壳（托盘 / 菜单栏）的接口与运行参数。
//
// 形态 A（纯服务）与形态 B（桌面外壳）共用同一份业务代码，差别只在这层：
// 形态 B 会额外起一个 GUI 事件循环，退出、自启、打开控制台都从菜单触发。
// 因此接口刻意做得很小——GUI 代码最容易失控，能不管业务就不管业务。
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"

	"codefree2api/internal/desktop"
	"codefree2api/internal/platform"
)

// errDesktopUnavailable 表示当前构建不含桌面外壳，自启等 GUI 操作无法执行。
var errDesktopUnavailable = errors.New("当前构建不含桌面外壳（Windows 需 -tags desktop）")

// desktopConfig 是外壳的启动参数，全部由 run 在监听成功后填充。
type desktopConfig struct {
	// ConsoleURL 是控制台首页地址，菜单里"打开控制台"用它。
	ConsoleURL string
	// DataDir 是数据目录，"打开数据目录"与自启日志用它。
	DataDir string
	// LogPath 是日志文件路径；为空表示日志只输出到终端，菜单里的「打开日志」置灰。
	LogPath string
	// AuthStatus 是启动时的授权状态（authorized / missing / expired…）。
	AuthStatus string
	// Autostart 是启动时是否已注册开机自启。
	Autostart bool
	// Version 显示在提示文字里，便于用户确认跑的是哪个版本。
	Version string
}

// desktopShell 是桌面外壳的最小接口。
//
// Run 必须阻塞到 ctx 结束或用户选择退出；实现方不得在 Run 里做业务初始化，
// 也不得因为 GUI 失败而让整个进程退出——服务本身比图标重要。
type desktopShell interface {
	// Enabled 表示本构建是否真的带 GUI；false 时调用方既不启动也不打印提示。
	Enabled() bool
	// Run 运行 GUI 事件循环，用户选择退出时调用 quit。
	Run(ctx context.Context, quit func())
	// SetAuthStatus 更新授权状态展示（登录/登出后刷新）。
	SetAuthStatus(status string)
	// SetAutostart 更新自启状态展示（切换后刷新勾选）。
	SetAutostart(on bool)
}

// consoleURL 由监听地址拼出可点开的控制台地址。
//
// 监听在 0.0.0.0 时不能把 0.0.0.0 塞进浏览器（多数系统打不开），换成回环地址；
// 端口取实际监听值，避免 -listen-addr :0 时菜单里指向一个不存在的端口。
func consoleURL(listenAddr, advertised string) string {
	if advertised != "" {
		return advertised
	}
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return "http://" + listenAddr + "/console/"
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/console/"
}

// menuFor 把当前状态变成菜单数据；两端 GUI 实现都只调用它，保证内容一致。
func menuFor(cfg desktopConfig, authStatus string, autostart bool) desktop.Menu {
	return desktop.BuildMenu(cfg.ConsoleURL, cfg.LogPath, authStatus, autostart)
}

// 桌面外壳自检的退出码。单独定义在不带构建标签的文件里，是因为三个平台都要用：
// Windows 托盘返回 0/1，其他平台返回 3（不支持），调用方据此区分"通过/失败/跳过"。
//
// 3 必须独立于 1：环境本身不具备条件（服务/Session 0、无通知区域、非 Windows）时，
// 报"跳过"才是实话；混进"失败"会让 CI 在无头机器上永远红，进而被人为忽略。
const (
	desktopSelfTestOK          = 0
	desktopSelfTestFailed      = 1
	desktopSelfTestUnsupported = 3
)

// desktopModeRequested 判断用户是否显式要求桌面形态（`-desktop` / `--desktop`）。
//
// 用途只有一个：在**没有桌面外壳的构建**里给出明确提示。否则 macOS 用户双击 .app、
// 或有人带着 -desktop 跑无标签构建时，会以为"托盘在后台"，其实什么都没有。
func desktopModeRequested(args []string) bool {
	for _, arg := range args {
		switch arg {
		case "-desktop", "--desktop", "-desktop=true", "--desktop=true":
			return true
		}
	}
	return false
}

// maybeRunDesktopSelfTest 处理 `-desktop-selftest`：跑完就退出，不起服务、不读配置。
//
// 放在配置加载之前，理由和 `-print-autostart` 一样：自检的是外壳本身，
// 配置坏了也应该能自检。真正的自检逻辑按平台分流（desktop_selftest_{windows,stub}.go）。
func maybeRunDesktopSelfTest(args []string, stdout, stderr io.Writer) (bool, int) {
	for _, arg := range args {
		switch arg {
		case "-desktop-selftest", "--desktop-selftest":
			return true, runDesktopSelfTest(stdout, stderr)
		}
	}
	return false, 0
}

// printAutostartIfRequested 处理 `-print-autostart plist|schtasks`。
//
// 支持 plist / schtasks / status 三种输出。
//
// 存在的理由：自启配置有两个使用方——程序内菜单（点击后调 schtasks/launchctl）与
// 打包/部署脚本（.app 里的 LaunchAgent、安装包里的计划任务）。如果脚本自己拼一份，
// 两份必然漂移（改个参数只改一边）。让脚本向二进制要配置，只有一个真相来源。
func printAutostartIfRequested(args []string, stdout, stderr io.Writer) (bool, int) {
	format := ""
	dataDir := ""
	exePath := ""
	apply := ""
	for i := 0; i < len(args); i++ {
		arg := args[i]
		value := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch {
		case arg == "-print-autostart" || arg == "--print-autostart":
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				format = value()
			} else {
				format = "plist"
			}
		case strings.HasPrefix(arg, "-print-autostart=") || strings.HasPrefix(arg, "--print-autostart="):
			_, after, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			format = after
		case arg == "-data-dir" || arg == "--data-dir":
			dataDir = value()
		case strings.HasPrefix(arg, "-data-dir=") || strings.HasPrefix(arg, "--data-dir="):
			_, after, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			dataDir = after
		case arg == "-apply-autostart" || arg == "--apply-autostart":
			apply = value()
		case strings.HasPrefix(arg, "-apply-autostart=") || strings.HasPrefix(arg, "--apply-autostart="):
			_, after, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			apply = after
		case arg == "-exe" || arg == "--exe":
			exePath = value()
		case strings.HasPrefix(arg, "-exe=") || strings.HasPrefix(arg, "--exe="):
			_, after, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			exePath = after
		}
	}
	if format == "" && apply == "" {
		return false, 0
	}
	if apply != "" {
		if dataDir == "" {
			if dir, _, err := platform.DataDir(); err == nil {
				dataDir = dir
			}
		}
		on := apply == "on" || apply == "true" || apply == "1"
		if !on && apply != "off" && apply != "false" && apply != "0" {
			fmt.Fprintf(stderr, "参数无效：-apply-autostart 只接受 on / off，收到 %q\n", apply)
			return true, 2
		}
		if err := applyAutostart(dataDir, on); err != nil {
			fmt.Fprintf(stderr, "设置开机自启失败：%v\n", err)
			return true, 2
		}
		fmt.Fprintf(stdout, "开机自启已%s\n", map[bool]string{true: "开启", false: "关闭"}[on])
		return true, 0
	}
	if exePath == "" {
		resolved, err := os.Executable()
		if err != nil {
			fmt.Fprintf(stderr, "无法确定自身路径：%v\n", err)
			return true, 2
		}
		exePath = resolved
	}
	if dataDir == "" {
		if dir, _, err := platform.DataDir(); err == nil {
			dataDir = dir
		}
	}
	spec := desktop.AutostartSpec{ProgramPath: exePath, DataDir: dataDir, ExtraArgs: []string{"-desktop"}}
	switch format {
	case "plist":
		text, err := desktop.LaunchdPlist(spec)
		if err != nil {
			fmt.Fprintf(stderr, "生成 launchd 配置失败：%v\n", err)
			return true, 2
		}
		fmt.Fprint(stdout, text)
	case "status":
		state := "未开启"
		if autostartEnabled(dataDir) {
			state = "已开启"
		}
		fmt.Fprintf(stdout, "开机自启：%s\n", state)
	case "schtasks":
		items, err := desktop.ScheduledTaskArgs(spec)
		if err != nil {
			fmt.Fprintf(stderr, "生成计划任务参数失败：%v\n", err)
			return true, 2
		}
		fmt.Fprintf(stdout, "schtasks.exe %s\n", strings.Join(items, " "))
		fmt.Fprintf(stdout, "schtasks.exe %s\n", strings.Join(desktop.ScheduledTaskDeleteArgs(), " "))
	default:
		fmt.Fprintf(stderr, "未知格式 %q：只支持 plist / schtasks / status\n", format)
		return true, 2
	}
	return true, 0
}

// applyAutostart 供命令行与菜单共用：把"开启/关闭自启"落到平台实现上。
func applyAutostart(dataDir string, on bool) error {
	if strings.TrimSpace(dataDir) == "" {
		return errors.New("缺少数据目录，无法设置自启（用 -data-dir 指定）")
	}
	return setAutostart(desktopConfig{DataDir: dataDir}, on)
}
