// Package testutil 给测试提供"按仓库根定位文件"的工具。
//
// 为什么需要：测试的工作目录是包目录，过去各测试写 ../../../deploy/... 这种向上
// 硬跳的相对路径——目录一改名（build/ → packaging/）就要逐个修，跳错一层时报错
// 也只有 "no such file"，看不出是路径假设坏了。这里统一向上找 go.mod（模块根
// src/）再取上一级，仓库布局变化时只改这一处。
package testutil

import (
	"os"
	"path/filepath"
	"testing"
)

// RepoRoot 返回仓库根目录（模块根 src/ 的上一级）。
func RepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("取工作目录：%v", err)
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
			return filepath.Dir(dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("从 %s 向上找不到 go.mod", dir)
		}
		dir = parent
	}
}

// RepoPath 把仓库内相对路径（用 / 分隔）解析成绝对路径。
func RepoPath(t *testing.T, rel string) string {
	t.Helper()
	return filepath.Join(RepoRoot(t), filepath.FromSlash(rel))
}
