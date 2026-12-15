// version_test.go 给跨平台桌面壳测试提供固定构建版本；生产路径由 cmd 显式传入。
//
//go:build desktop && windows

package desktopapp

// version 供跨平台桌面壳测试构造菜单；生产路径由 cmd 显式传入构建版本。
const version = "v1.0.0-test"
