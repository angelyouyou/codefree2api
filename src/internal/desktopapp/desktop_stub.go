// desktop_stub.go 是"没有 GUI 的构建"里的桌面端实现（空实现）。
//
// 之所以要这个文件而不是在每个调用点写 nil 判断：形态 A（`CGO_ENABLED=0` 交叉编译、
// 无桌面环境、CI、容器）是**一等公民**，它必须能完整编译、完整跑通，只是菜单不出现。
// 把这个事实集中在一个 stub 里，调用点就永远只有一种写法，也不会出现"某些平台忘了实现"。
//
// 构建约束的含义：只有「带 `-tags desktop` 的 Windows 构建」与「带 `-tags desktop`、
// 在 macOS 上且开了 CGO 的构建」才换成真实现（desktop_windows.go / desktop_darwin.go）；
// 其余组合都落到这里，包括 macOS 上 `CGO_ENABLED=0` 的交叉编译——那条路上没有 AppKit，
// 显式降级比给一个"编不过"的构建更有用。
//
// 自启不在此文件：它不需要 AppKit。macOS 的真实现见 autostart_darwin.go（plist +
// launchctl），其余无桌面端的构建见 autostart_unavailable.go。
//
//go:build !((desktop && windows) || (desktop && darwin && cgo))

package desktopapp

import "context"

// desktopShellBuilt 表示这个二进制是否真的带 GUI 外壳（菜单栏/托盘）。
// 与上面的 build tag 严格一致，是"桌面形态"的唯一判据。
const desktopShellBuilt = false

// stubDesktop 是空实现：不建窗口、不占线程、不打印任何东西。
type stubDesktop struct {
	cfg desktopConfig
}

// newDesktop 在无 GUI 构建里永远返回空实现。
func newDesktop(cfg desktopConfig) desktopShell {
	return &stubDesktop{cfg: cfg}
}

// Enabled 恒为 false：调用方据此跳过启动与提示。
func (s *stubDesktop) Enabled() bool { return false }

// Run 立即返回，不占用 goroutine。
func (s *stubDesktop) Run(_ context.Context, _ func()) {}

// SetAuthStatus 空实现：没有菜单可刷新。
func (s *stubDesktop) SetAuthStatus(_ string) {}

// SetAutostart 空实现：没有菜单可刷新。
func (s *stubDesktop) SetAutostart(_ bool) {}

// SetConsoleURL 空实现：没有菜单可刷新。
func (s *stubDesktop) SetConsoleURL(_ string) {}

// showDesktopStartupError 在无 GUI 构建里为空操作（命令行端已有 stderr 输出）。
func showDesktopStartupError(_, _ string) {}

// showDesktopNotice 在无 GUI 构建里为空操作（命令行端已有 stdout 输出）。
func showDesktopNotice(_, _ string) {}

// desktopNeedsMainThread 说明桌面端是否**必须**在进程主线程上跑。
// 无 GUI 的构建里没有窗口系统，Run 立刻返回，主线程归属无所谓。
const desktopNeedsMainThread = false
