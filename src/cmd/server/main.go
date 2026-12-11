// main.go 是进程入口，只做三件事：把参数交给 run、把 run 的返回码交给操作系统、
// 保证 main 里没有任何业务逻辑（便于 run 在测试中被直接调用）。
//
// 单独成文件的原因：-ldflags "-X main.version=..." 只能注入 main 包的变量，
// 把 version 放在这里可以让 Makefile / CI 的注入路径保持稳定。

package main

import "os"

// version 是构建版本号，由 `-ldflags "-X main.version=$(VERSION)"` 注入；
// 未注入时为 "dev"（本地 go build / go run 的常见情形）。
var version = "dev"

// main 把进程参数、标准输出、标准错误显式传给 run，然后以 run 的返回码退出。
//
// 退出码约定（便于脚本判断）：0 正常退出（含 -h/-version 与服务被信号停止）；
// 2 配置或监听失败；1 运行期错误。
func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
