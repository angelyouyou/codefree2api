// export.go 是桌面壳对进程层（cmd/bootstrap）的唯一入口面。
//
// 平台实现（AppKit / Win32 / stub）仍留在本包内，cmd 只依赖这里的 Shell 接口与
// 少量纯函数；这样 GUI 代码、构建标签与自启实现不会继续堆在入口包里。
package desktopapp

import "io"

// Config 是外壳的启动参数，由 cmd 在监听成功后填充。
type Config = desktopConfig

// Shell 是桌面端的最小接口。
type Shell = desktopShell

// Built 表示这个二进制是否真的带 GUI 外壳（菜单栏/托盘）。
const Built = desktopShellBuilt

// NeedsMainThread 表示 GUI 事件循环是否必须跑在进程主线程。
const NeedsMainThread = desktopNeedsMainThread

// ErrUnavailable 表示当前构建不含桌面端。
var ErrUnavailable = errDesktopUnavailable

// New 按构建标签返回平台实现或 stub。
func New(cfg Config) Shell { return newDesktop(cfg) }

// ModeRequested 判断用户是否显式要求桌面形态。
func ModeRequested(args []string) bool { return desktopModeRequested(args) }

// ConsoleURL 由监听地址拼出可点开的控制台地址。
func ConsoleURL(listenAddr, advertised string) string { return consoleURL(listenAddr, advertised) }

// AutostartEnabled 查询当前用户是否已注册开机自启。
func AutostartEnabled(dataDir string) bool { return autostartEnabled(dataDir) }

// SetAutostart 注册或取消开机自启。
func SetAutostart(cfg Config, on bool) error { return setAutostart(cfg, on) }

// ShowStartupError 在桌面形态下弹出启动失败对话框；无 GUI 构建为空操作。
func ShowStartupError(title, message string) { showDesktopStartupError(title, message) }

// ShowNotice 在桌面形态下弹出信息提示框；无 GUI 构建为空操作。
func ShowNotice(title, message string) { showDesktopNotice(title, message) }

// PrintAutostartIfRequested 处理 -print-autostart / -apply-autostart 早退分支。
func PrintAutostartIfRequested(args []string, stdout, stderr io.Writer) (bool, int) {
	return printAutostartIfRequested(args, stdout, stderr)
}

// MaybeRunSelfTest 处理 -desktop-selftest 早退分支。
func MaybeRunSelfTest(args []string, stdout, stderr io.Writer, version string) (bool, int) {
	return maybeRunDesktopSelfTest(args, stdout, stderr, version)
}
