// datadir_darwin.go 给出 macOS 的用户级数据目录（~/Library/Application Support/codefree2api）。
//
// 依据：《设计与实现文档》§4.3 与 §9.2（macOS Bundle 布局）。

//go:build darwin

package platform

import (
	"os"
	"path/filepath"

	"codefree2api/internal/product"
)

const appDirName = product.DataDirName

// platformSupported 表示本平台在交付范围内（macOS 是）。
func platformSupported() bool { return true }

// platformDataDir 返回 ~/Library/Application Support/codefree2api。
// macOS 惯例：Application Support 用于非用户可见的应用数据。
func platformDataDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, "Library", "Application Support", appDirName)
}
