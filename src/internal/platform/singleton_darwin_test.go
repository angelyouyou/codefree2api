//go:build darwin

// singleton_darwin_test.go 覆盖 macOS 特有的锁文件行为：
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
		t.Fatalf("macOS 实现应为 *fileSingleton，实际 %T", s)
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

// TestSingletonAcquireConflictAndIdempotentRelease 覆盖空名校验、重复加锁冲突与重复释放幂等。
func TestSingletonAcquireConflictAndIdempotentRelease(t *testing.T) {
	if _, err := NewSingleton("", t.TempDir()); err == nil {
		t.Fatal("空实例名应报错")
	}
	dir := t.TempDir()
	s1, err := NewSingleton("app", dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s1.Acquire(); err != nil {
		t.Fatal(err)
	}
	s2, err := NewSingleton("app", dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.Acquire(); err == nil {
		t.Fatal("同目录同实例名二次 Acquire 应报冲突")
	}
	if err := s1.Release(); err != nil {
		t.Fatal(err)
	}
	if err := s1.Release(); err != nil {
		t.Fatalf("重复 Release 应幂等成功: %v", err)
	}
}
