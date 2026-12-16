// datadir_windows.go 给出 Windows 的用户级数据目录（%APPDATA%\codefree2api）。
//
// 依据：《设计与实现文档》§4.3（数据目录三级探测）与 §9.1（Windows 安装布局）。

//go:build windows

package platform

import (
	"os"
	"path/filepath"

	"codefree2api/internal/product"
)

const appDirName = product.DataDirName

// platformSupported 表示本平台在交付范围内（Windows 是）。
func platformSupported() bool { return true }

// platformDataDir 返回 %APPDATA%\codefree2api。
// 与原版（exe 同目录 data/）兼容，但默认放用户级目录，避免 Program Files 只读。
func platformDataDir() string {
	base := os.Getenv("APPDATA")
	if base == "" {
		if d, err := os.UserConfigDir(); err == nil {
			base = d
		}
	}
	if base == "" {
		return ""
	}
	return filepath.Join(base, appDirName)
}
