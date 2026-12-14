// Package console 以 go:embed 方式内嵌控制台静态资源。
//
// 设计依据：《设计与实现文档》§16.7 —— 控制台前端源码位于 src/web/console-src/
// （React + TypeScript + Vite + Ant Design 6），构建输出至 dist/，
// 编译期由 go:embed all:dist 打进二进制，运行时由 internal/api 的 console.go 输出。
package console

import (
	"embed"
	"io/fs"
	"sort"
)

const embedDistDir = "dist"

//go:embed all:dist
var rawAssets embed.FS

var assets fs.FS = mustSubFS()

// mustSubFS 将 embed.FS 的 dist 子目录暴露为根目录，供 api 层直接按相对路径读取。
func mustSubFS() fs.FS {
	sub, err := fs.Sub(rawAssets, embedDistDir)
	if err != nil {
		panic(err)
	}
	return sub
}

// FS 返回控制台资源只读文件系统（根目录即 dist/）。
func FS() fs.FS { return assets }

// Asset 读取单个资源内容，供 api 层直接写出。
func Asset(name string) ([]byte, error) { return fs.ReadFile(assets, name) }

// Names 列出内嵌 dist/ 中的全部资源相对路径，供启动自检与 /healthz 的 console 字段使用。
func Names() []string {
	var out []string
	_ = fs.WalkDir(assets, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		out = append(out, p)
		return nil
	})
	sort.Strings(out)
	return out
}
