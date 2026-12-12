// desktop_selftest_stub.go 是"没有 Windows 托盘"的构建里的自检占位。
//
// 存在的意义不是"实现个假的"，而是让 `-desktop-selftest` 在任何平台都有明确答复：
// Linux 上、以及 macOS 上没开 CGO 的构建里，它不是"静默成功"，而是明确说
// "本构建没有可自检的托盘"，退出码 3。
// 静默返回 0 会让 CI 与打包脚本把一个根本没测过的平台记成"通过"。
//
//go:build !((desktop && windows) || (desktop && darwin && cgo))

package main

import (
	"fmt"
	"io"
)

// runDesktopSelfTest 在非 Windows 托盘构建里只报告"不支持"，退出码 3（跳过）。
func runDesktopSelfTest(stdout, stderr io.Writer) int {
	fmt.Fprintln(stderr, "桌面外壳自检只支持 Windows 托盘构建（-tags desktop 且 GOOS=windows）。")
	fmt.Fprintln(stderr, "macOS 菜单栏尚未实现（设计文档 R-12），因此这里没有可自检的对象。")
	fmt.Fprintln(stdout, "SELFTEST_JSON: {\"checks\":[],\"failed\":0,\"passed\":0,\"skipped\":true}")
	return desktopSelfTestUnsupported
}
