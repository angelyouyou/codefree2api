// perms_test.go —— 钩子本身的语义：默认实现、注入、恢复、只覆盖一部分。
//
// 这里不碰 platform：Windows 的 DACL 保证由 store_acl_windows_test.go 端到端验证，
// 本文件只保证"注入这套机制"是对的（否则 SaveFile 拿到的可能是一个空函数）。
package auth

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestDefaultHardenerIsPosixChmod 锁住默认实现的行为：非 Windows 上 0600/0700。
//
// Windows 上默认实现只翻只读位，所以这里显式跳过——真正的 Windows 保证来自
// platform.HardenFile，由 cmd/server 注入（见 store_acl_windows_test.go）。
func TestDefaultHardenerIsPosixChmod(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 上默认实现不构成 DACL 收紧，改由注入的 platform.HardenFile 保证")
	}
	dir := t.TempDir()
	sub := filepath.Join(dir, "data")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatalf("准备目录失败：%v", err)
	}
	file := filepath.Join(dir, "codefree-auth.json")
	if err := os.WriteFile(file, []byte("{}"), 0o644); err != nil {
		t.Fatalf("准备文件失败：%v", err)
	}
	if err := hardener.Dir(sub); err != nil {
		t.Fatalf("默认 Dir 失败：%v", err)
	}
	if err := hardener.File(file); err != nil {
		t.Fatalf("默认 File 失败：%v", err)
	}
	if info, err := os.Stat(sub); err != nil {
		t.Fatalf("stat 目录失败：%v", err)
	} else if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("目录权限应为 0700，实际 %04o", perm)
	}
	if info, err := os.Stat(file); err != nil {
		t.Fatalf("stat 文件失败：%v", err)
	} else if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("文件权限应为 0600，实际 %04o", perm)
	}
}

// TestSetHardenerOverridesAndRestores 验证注入与恢复：门禁之外还要保证用例之间不串味。
func TestSetHardenerOverridesAndRestores(t *testing.T) {
	if HardenerInjected() {
		t.Fatalf("初始状态不应是「已注入」")
	}
	marker := errors.New("injected")
	var fileCalls, dirCalls int
	restore := SetHardener(Hardener{
		File: func(string) error { fileCalls++; return marker },
		Dir:  func(string) error { dirCalls++; return marker },
	})
	if !HardenerInjected() {
		t.Fatalf("SetHardener 之后 HardenerInjected() 应为 true")
	}
	if err := hardener.File("x"); !errors.Is(err, marker) {
		t.Errorf("注入的 File 应被调用并返回哨兵错误，实际 %v", err)
	}
	if err := hardener.Dir("x"); !errors.Is(err, marker) {
		t.Errorf("注入的 Dir 应被调用并返回哨兵错误，实际 %v", err)
	}
	if fileCalls != 1 || dirCalls != 1 {
		t.Errorf("注入实现各应被调用 1 次，实际 file=%d dir=%d", fileCalls, dirCalls)
	}

	restore()
	if HardenerInjected() {
		t.Errorf("restore 之后 HardenerInjected() 应回到 false")
	}
	if err := hardener.File("x"); errors.Is(err, marker) {
		t.Errorf("restore 之后不应再调用注入实现")
	}
}

// TestSetHardenerNilFieldsKeepCurrent 验证"只覆盖一部分"的语义（只注入 File 时 Dir 不变）。
func TestSetHardenerNilFieldsKeepCurrent(t *testing.T) {
	restore := SetHardener(Hardener{File: func(string) error { return nil }})
	if hardener.Dir == nil {
		t.Fatalf("只注入 File 时 Dir 不应变空")
	}
	// 函数值不可比较，用"行为"确认仍是同一个：默认 Dir 会把 0777 目录改成 0700。
	if runtime.GOOS != "windows" {
		dir := t.TempDir()
		sub := filepath.Join(dir, "d")
		if err := os.Mkdir(sub, 0o777); err != nil {
			t.Fatalf("准备目录失败：%v", err)
		}
		if err := hardener.Dir(sub); err != nil {
			t.Fatalf("Dir 失败：%v", err)
		}
		if info, err := os.Stat(sub); err != nil {
			t.Fatalf("stat 失败：%v", err)
		} else if perm := info.Mode().Perm(); perm != 0o700 {
			t.Errorf("Dir 应仍是默认实现（0700），实际 %04o", perm)
		}
	}
	restore()
}
