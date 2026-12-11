// datadir_other.go 是其他操作系统的兜底实现，统一用 os.UserConfigDir()。
//
// 目的是让平台包在任意 GOOS 下都能编译（形态 A 支持交叉编译的前提）。

//go:build !windows && !darwin && !linux

package platform

import (
	"os"
	"path/filepath"
)

const appDirName = "codefree2api"

// platformDataDir 兜底：用操作系统的用户配置目录。
func platformDataDir() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		return ""
	}
	return filepath.Join(base, appDirName)
}
