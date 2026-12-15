// desktop_selftest_stub.go 是"没有 Windows 托盘"的构建里的自检占位。
//
// 存在的意义不是"实现个假的"，而是让 `-desktop-selftest` 在任何平台都有明确答复：
// 非交付平台（含 Linux）、以及 macOS 上没开 CGO 的构建里，它不是"静默成功"，而是明确说
// "本构建没有可自检的托盘"，退出码 3。
// 静默返回 0 会让 CI 与打包脚本把一个根本没测过的平台记成"通过"。
//
//go:build !((desktop && windows) || (desktop && darwin && cgo))

package desktopapp

import (
	"fmt"
	"io"
	"runtime"
)

// runDesktopSelfTest 在没有桌面端的构建里只报告"不支持"，退出码 3（跳过）。
func runDesktopSelfTest(stdout, stderr io.Writer, version string) int {
	fmt.Fprintln(stderr, "本构建没有桌面端可自检，因此退出码 3（跳过），不是通过：")
	fmt.Fprintln(stderr, "  · Windows 托盘：需要 -tags desktop 且 GOOS=windows；")
	fmt.Fprintln(stderr, "  · macOS 菜单栏：需要 -tags desktop 且 GOOS=darwin 且 CGO_ENABLED=1（AppKit 要 C 编译器）。")
	fmt.Fprintf(stderr, "当前构建是 %s 的无 GUI 回退实现（desktop_stub）。\n", runtime.GOOS)
	fmt.Fprintln(stdout, "SELFTEST_JSON: {\"checks\":[],\"failed\":0,\"passed\":0,\"skipped\":true}")
	return desktopSelfTestUnsupported
}
