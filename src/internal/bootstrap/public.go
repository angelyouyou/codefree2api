// public.go 是 internal/bootstrap 对 cmd/server 的唯一入口。
//
// main 只保留构建信息注入与 OS 退出；参数解析、装配、服务循环、桌面壳编排都在本包，
// 这样 cmd/server 不再随功能增长变成第二个 internal 包。
package bootstrap

import "io"

// 构建信息默认值；由 cmd/server 通过 Run 显式传入 -ldflags 注入的值。
var (
	version   = "v1.0.0-dev"
	buildTime = "unknown"
)

// Run 是进程主流程的可测试入口。
func Run(args []string, stdout, stderr io.Writer, buildVersion, builtAt string) int {
	version = buildVersion
	buildTime = builtAt
	return run(args, stdout, stderr)
}
