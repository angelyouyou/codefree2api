// main.go 是进程入口，只做三件事：把参数交给 run、把 run 的返回码交给操作系统、
// 保证 main 里没有任何业务逻辑（便于 run 在测试中被直接调用）。
//
// 单独成文件的原因：-ldflags "-X main.version=..." 只能注入 main 包的变量，
// 把 version 放在这里可以让 Makefile / CI 的注入路径保持稳定。

package main

import (
	"os"
	"runtime"
)

// version 是构建版本号，由 `-ldflags "-X main.version=$(VERSION)"` 注入；
// 未注入时为 "dev"（本地 go build / go run 的常见情形）。
var version = "v1.0.0-dev"

// buildTime 是构建时间（UTC RFC3339），由 `-ldflags "-X main.buildTime=..."` 注入。
var buildTime = "unknown"

// main 把进程参数、标准输出、标准错误显式传给 run，然后以 run 的返回码退出。
//
// 退出码约定（便于脚本判断）：0 正常退出（含 -h/-version 与服务被信号停止）；
// 2 配置或监听失败；1 运行期错误。
func main() {
	// macOS 菜单栏（AppKit/NSStatusItem）只能在**进程主线程**上运行。Go 的 main goroutine
	// 启动时在主线程，但调度器可能在 run() 走到 desk.Run 之前把它迁到别的 OS 线程，于是
	// `cf_macos_is_main_thread()` 返回 0，菜单栏静默降级为无界面；双击 .app 时 stderr 被
	// LaunchServices 丢弃，用户只会看到「网页打开了但没有菜单栏图标」。
	// 在入口就钉住主线程，保证后续 desk.Run 仍在主线程；对其他平台无副作用。
	runtime.LockOSThread()
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
