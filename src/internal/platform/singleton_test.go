// singleton_test.go 覆盖单实例锁：重复获取被拒、释放后可再次获取、
// Release 幂等、空名称拒绝、不同名称互不干扰。
//
// 这些用例在两个平台上跑同一份代码：Windows 走命名互斥体，macOS/Linux 走 flock。
// 跨进程语义由 cmd/server 的 TestSecondInstanceRejected 用真实二进制验证
// （同进程内的两次 Acquire 只能证明"同一进程第二次被拒"）。

package platform

import (
	"errors"
	"strings"
	"testing"
)

// 第二次 Acquire 必须返回 ErrAlreadyRunning（而不是别的错误或静默成功）。
func TestSingletonRejectsSecondAcquire(t *testing.T) {
	dir := t.TempDir()
	first, err := NewSingleton("codefree2api-test", dir)
	if err != nil {
		t.Fatalf("创建锁失败: %v", err)
	}
	if err := first.Acquire(); err != nil {
		t.Fatalf("首次获取应成功: %v", err)
	}
	t.Cleanup(func() { _ = first.Release() })

	second, err := NewSingleton("codefree2api-test", dir)
	if err != nil {
		t.Fatalf("创建第二个锁失败: %v", err)
	}
	err = second.Acquire()
	if !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("应为 ErrAlreadyRunning，实际 %v", err)
	}
	// 错误文案要能指导用户（UC-OPS-07 要求"可读中文原因"）。
	for _, want := range []string{"实例", "数据目录"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("错误文案缺少 %q：%v", want, err)
		}
	}

	// 释放后必须能再次获取（用户关掉再打开的常见路径）。
	if err := first.Release(); err != nil {
		t.Fatalf("释放失败: %v", err)
	}
	if err := second.Acquire(); err != nil {
		t.Fatalf("释放后应可获取: %v", err)
	}
	_ = second.Release()
}

// Release 幂等：未获取、重复释放都返回 nil。
func TestSingletonReleaseIsIdempotent(t *testing.T) {
	s, err := NewSingleton("idem", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Release(); err != nil {
		t.Fatalf("未获取时释放应返回 nil: %v", err)
	}
	if err := s.Acquire(); err != nil {
		t.Fatalf("获取失败: %v", err)
	}
	if err := s.Acquire(); err != nil {
		t.Fatalf("同实例重复获取应成功（幂等）: %v", err)
	}
	for i := 0; i < 3; i++ {
		if err := s.Release(); err != nil {
			t.Fatalf("第 %d 次释放失败: %v", i+1, err)
		}
	}
}

// 空名称是编程错误，直接拒绝。
func TestNewSingletonRejectsEmptyName(t *testing.T) {
	if _, err := NewSingleton("", t.TempDir()); err == nil {
		t.Fatal("空名称应被拒绝")
	}
}

// 不同实例名在同一目录下互不干扰（各自的锁文件/互斥体）。
func TestSingletonDistinctNamesCoexist(t *testing.T) {
	dir := t.TempDir()
	a, err := NewSingleton("alpha", dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewSingleton("beta", dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Acquire(); err != nil {
		t.Fatalf("alpha 获取失败: %v", err)
	}
	defer func() { _ = a.Release() }()
	if err := b.Acquire(); err != nil {
		t.Fatalf("beta 不应被 alpha 阻塞: %v", err)
	}
	_ = b.Release()
}

// 锁跟着**数据目录**走：两个不同目录的实例必须能共存（《设计文档》§9.4）。
//
// 这条用例在 Windows 上曾经失败：互斥体名固定为 `Local\codefree2api`，与目录无关，
// 于是 `-data-dir` 起第二个实例被误判成"重复启动"，而错误提示还让用户"换个数据目录"——
// 换了也没用。更糟的是它让 CI 无法在"本机正跑着网关"时通过：任何 run() 都立刻以
// "已有实例"退出，docker/冒烟/生命周期用例全被这条锁挡住。
func TestSingletonDistinctDirsCoexist(t *testing.T) {
	a, err := NewSingleton("codefree2api-test", t.TempDir())
	if err != nil {
		t.Fatalf("创建第一个锁失败: %v", err)
	}
	if err := a.Acquire(); err != nil {
		t.Fatalf("第一个目录的锁应可获取: %v", err)
	}
	defer func() { _ = a.Release() }()

	b, err := NewSingleton("codefree2api-test", t.TempDir())
	if err != nil {
		t.Fatalf("创建第二个锁失败: %v", err)
	}
	if err := b.Acquire(); err != nil {
		t.Fatalf("不同数据目录的第二个实例不该被拒: %v", err)
	}
	_ = b.Release()
}
