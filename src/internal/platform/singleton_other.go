//go:build !windows && !darwin

// singleton_other.go 是交付范围之外的平台（含 Linux）的占位实现。
//
// 存在的意义：`go build ./...` 在任意 GOOS 下都应通过（交叉编译与依赖图检查会
// 遍历所有平台，缺实现会变成与代码无关的"文件缺失"噪音）。
// 这里明确报"不支持"，而不是静默放行——静默放行会导致同机多实例互踩数据目录。
// 实际上非交付平台在 `platform.DataDir` 那一步就已经拒绝了启动（ADR-0005）。

package platform

import "errors"

// errSingletonUnsupported 表示当前平台没有单实例锁实现。
var errSingletonUnsupported = errors.New("当前平台不支持单实例锁")

// newSingleton 在未支持平台上一律失败，由 cmd/server 决定是否致命。
func newSingleton(name, dir string) (Singleton, error) {
	return nil, errSingletonUnsupported
}
