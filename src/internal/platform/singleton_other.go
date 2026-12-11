//go:build !linux && !darwin && !windows

// singleton_other.go 是未支持平台的占位实现。
//
// 存在的意义：`go build ./...` 在任意 GOOS 下都应通过（CI 只构建三平台，
// 但开发者在 FreeBSD/计划中的平台上跑测试时不该看到"文件缺失"这种噪音）。
// 这里明确报"不支持"，而不是静默放行——静默放行会导致同机多实例互踩数据目录。

package platform

import (
	"errors"
	"runtime"
)

// errSingletonUnsupported 表示当前平台没有单实例锁实现。
var errSingletonUnsupported = errors.New("当前平台不支持单实例锁")

// newSingleton 在未支持平台上一律失败，由 cmd/server 决定是否致命。
func newSingleton(name, dir string) (Singleton, error) {
	return nil, errSingletonUnsupported
}
