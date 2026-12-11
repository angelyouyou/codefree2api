// Package console 以 go:embed 方式内嵌控制台静态资源。
//
// 设计依据：《设计与实现文档》§16.7 —— 前端不引入任何构建链，
// index.html / app.css / app.js / favicon.svg 源文件即运行文件，
// 编译期由 go:embed 打进二进制，运行时由 internal/api 的 serveConsoleAsset 输出。
package console

import (
	"embed"
	"io/fs"
)

//go:embed index.html app.css app.js favicon.svg
var assets embed.FS

// FS 返回控制台资源只读文件系统（根目录即本包目录）。
func FS() fs.FS { return assets }

// Asset 读取单个资源内容，供 api 层直接写出。
func Asset(name string) ([]byte, error) { return assets.ReadFile(name) }

// Names 列出内嵌资源名，供启动自检与 /healthz 的 console 字段使用。
//
// 必须与上面的 //go:embed 指令保持一致；embed_test.go 的 TestNames 会比对两者，
// 漏加文件时测试直接失败（前端没有构建链，忘加就只在运行时 404）。
func Names() []string { return []string{"index.html", "app.css", "app.js", "favicon.svg"} }
