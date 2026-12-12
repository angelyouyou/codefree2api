//go:build !windows

// securefile_unix_test.go —— POSIX 侧只要模式位对就够，但也要断言，不能"以为 chmod 了"。
package platform

import (
	"os"
	"path/filepath"
	"testing"
)

// TestHardenFileUnixMode 验证文件被设成 0600、目录被设成 0700。
func TestHardenFileUnixMode(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("准备目录失败：%v", err)
	}
	if err := HardenDir(dir); err != nil {
		t.Fatalf("HardenDir 失败：%v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("Stat 目录失败：%v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("目录权限应为 0700，实际 %04o", perm)
	}

	path := filepath.Join(dir, "codefree-auth.json")
	if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
		t.Fatalf("准备文件失败：%v", err)
	}
	if err := HardenFile(path); err != nil {
		t.Fatalf("HardenFile 失败：%v", err)
	}
	info, err = os.Stat(path)
	if err != nil {
		t.Fatalf("Stat 文件失败：%v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("文件权限应为 0600，实际 %04o", perm)
	}
}
