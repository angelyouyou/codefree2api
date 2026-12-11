// desktop_stub.go 是"没有 GUI 的构建"里的桌面外壳实现（空实现）。
//
// 之所以要这个文件而不是在每个调用点写 nil 判断：形态 A（`CGO_ENABLED=0` 交叉编译、
// 无桌面环境、CI、容器）是**一等公民**，它必须能完整编译、完整跑通，只是菜单不出现。
// 把这个事实集中在一个 stub 里，调用点就永远只有一种写法，也不会出现"某些平台忘了实现"。
//
// 构建约束 `!(desktop && windows)` 的含义：只有带 `-tags desktop` 的 Windows 构建
// 才换成真实现（desktop_windows.go）；其余组合——包括 macOS 加 `-tags desktop`——
// 都落到这里。macOS 菜单栏需要 AppKit，只能在 macOS 本机开发（见《设计文档》R-12），
// 所以宁可显式降级，也不塞一份没人编译过的 CGO 代码。
//
// 自启不在此文件：它不需要 AppKit。macOS 的真实现见 autostart_darwin.go（plist +
// launchctl），其余无桌面外壳的构建见 autostart_unavailable.go。
//
//go:build !(desktop && windows)

package main

import "context"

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

// openInBrowser 在无 GUI 构建里是空实现（形态 A 没有菜单可点）。
func openInBrowser(_ string) {}
