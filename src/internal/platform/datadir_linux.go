// datadir_linux.go 给出 Linux 的用户级数据目录（ 或 ~/.local/share）。
//
// Linux 不承诺验收（§17.4），此实现服务于 CI 与开发机，并保证与平台包接口一致。

//go:build linux

package platform

import (
	"os"
	"path/filepath"
)

const appDirName = "codefree2api"

// platformDataDir 返回 $XDG_DATA_HOME/codefree2api 或 ~/.local/share/codefree2api。
// Linux 不承诺验收（见 §17.4），但保持可用，便于 CI 与开发机。
func platformDataDir() string {
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, appDirName)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "share", appDirName)
}
