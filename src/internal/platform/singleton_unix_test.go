//go:build linux || darwin

// singleton_unix_test.go 覆盖 macOS/Linux 特有的锁文件行为：
// 锁文件位置、文件名由实例名派生、名字里的路径分隔符不会把锁写到目录外。

package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 锁文件应落在数据目录内，且关闭后仍保留（flock 锁 inode，不依赖文件存在性）。
func TestLockFileLivesInDataDir(t *testing.T) {
	dir := t.TempDir()
	s, err := NewSingleton("codefree2api", dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Acquire(); err != nil {
		t.Fatal(err)
	}
	fs, ok := s.(*fileSingleton)
	if !ok {
		t.Fatalf("unix 实现应为 *fileSingleton，实际 %T", s)
	}
	if got := filepath.Dir(fs.path); got != filepath.Clean(dir) {
		t.Fatalf("锁文件应在数据目录内，实际 %s", fs.path)
	}
	if _, err := os.Stat(fs.path); err != nil {
		t.Fatalf("锁文件应存在: %v", err)
	}
	// pid 内容便于排障（不作为判定依据）。
	data, err := os.ReadFile(fs.path)
	if err != nil || len(data) == 0 {
		t.Fatalf("锁文件应写入 pid: %v %q", err, data)
	}
	if err := s.Release(); err != nil {
		t.Fatal(err)
	}
}

// 实例名里的路径分隔符必须被替换，锁文件不能跑到数据目录外。
func TestLockFileNameSanitized(t *testing.T) {
	dir := t.TempDir()
	s, err := NewSingleton("../../evil/name", dir)
	if err != nil {
		t.Fatal(err)
	}
	fs := s.(*fileSingleton)
	if strings.ContainsAny(filepath.Base(fs.path), "/\\") {
		t.Fatalf("锁文件名不应含路径分隔符: %s", fs.path)
	}
	if filepath.Dir(fs.path) != filepath.Clean(dir) {
		t.Fatalf("锁文件逃出了数据目录: %s", fs.path)
	}
}
