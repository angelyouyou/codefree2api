// settings_edge_test.go 覆盖设置文件的 I/O 失败路径。
//
// 设置损坏不能让程序起不来，但保存失败必须把原因交给调用方；这里用目录/文件
// 占位制造 read/write/rename 三类失败，避免只测 happy path。

package settings

import (
	"os"
	"path/filepath"
	"testing"
)

// 数据目录已是文件时 Save 在建目录阶段失败；设置文件本身是目录时 Load 报 I/O 错误。
// 不能拿"路径中有一段是文件"测 Load：Windows 会把它归为 NotExist，按设计回默认值。
func TestSettingsIOErrors(t *testing.T) {
	base := t.TempDir()
	asFile := filepath.Join(base, "not-a-dir")
	if err := os.WriteFile(asFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveSettings(asFile, DefaultSettings()); err == nil {
		t.Fatal("数据目录是文件时 Save 应报错")
	}

	dataDir := filepath.Join(base, "data")
	if err := os.MkdirAll(SettingsPath(dataDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadSettingsFile(dataDir); err == nil {
		t.Fatal("设置文件是目录时 Load 应报错")
	}
}

// 临时文件被目录占用时写入失败；目标被目录占用时 rename 失败。
func TestSaveSettingsWriteAndRenameErrors(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(SettingsPath(dir)+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SaveSettings(dir, DefaultSettings()); err == nil {
		t.Fatal("临时路径是目录时写入应失败")
	}
	if err := os.Remove(SettingsPath(dir) + ".tmp"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(SettingsPath(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SaveSettings(dir, DefaultSettings()); err == nil {
		t.Fatal("目标路径是目录时 rename 应失败")
	}
}
