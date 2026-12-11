//go:build windows

// singleton_windows.go 用命名互斥体实现单实例锁。
//
// 为什么不用锁文件：Windows 上文件锁在进程崩溃后可能残留（取决于打开方式），
// 用户会遇到"上次崩了，现在打不开"的经典死锁。命名互斥体由内核管理，
// 最后一个句柄关闭（含进程被强杀）时立即释放，天然没有残留问题。
//
// 互斥体名带 `Local\` 前缀：只在当前登录会话内生效，符合"桌面应用单实例"的语义，
// 也避免与同机其他用户的实例互相干扰（终端服务器场景）。

package platform

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// mutexSingleton 是 Windows 命名互斥体实现。
type mutexSingleton struct {
	name   string
	handle windows.Handle
}

// newSingleton 创建 Windows 单实例锁（尚未 Acquire）。
//
// dir 被忽略：命名互斥体按会话命名，与数据目录无关；保留参数只为与 unix 实现同签名。
func newSingleton(name, dir string) (Singleton, error) {
	_ = dir
	return &mutexSingleton{name: mutexName(name)}, nil
}

// mutexName 加 `Local\` 前缀，把作用域限制在当前会话。
func mutexName(name string) string { return `Local\` + name }

// Acquire 创建并持有互斥体；已存在同名互斥体说明另一实例在跑。
func (m *mutexSingleton) Acquire() error {
	if m.handle != 0 {
		return nil // 本实例已持有：重复 Acquire 幂等成功
	}
	namePtr, err := windows.UTF16PtrFromString(m.name)
	if err != nil {
		return fmt.Errorf("互斥体名称非法：%w", err)
	}
	handle, err := windows.CreateMutex(nil, false, namePtr)
	// 注意顺序：CreateMutex 在同名互斥体已存在时**同时**返回有效句柄和
	// ERROR_ALREADY_EXISTS，因此必须先判这个错误码，再判普通错误——
	// 反过来写会把"已在运行"误报成"创建互斥体失败"（本用例抓到过一次）。
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if handle != 0 {
			// 这个句柄是"打开已有互斥体"，必须关掉，否则多一个句柄泄漏。
			_ = windows.CloseHandle(handle)
		}
		return alreadyRunningErr(m.name)
	}
	if err != nil {
		return fmt.Errorf("创建单实例互斥体失败：%w", err)
	}
	m.handle = handle
	return nil
}

// Release 关闭句柄（幂等）。互斥体由内核在最后句柄关闭时释放。
func (m *mutexSingleton) Release() error {
	if m.handle == 0 {
		return nil
	}
	err := windows.CloseHandle(m.handle)
	m.handle = 0
	if err != nil {
		return fmt.Errorf("释放单实例互斥体失败：%w", err)
	}
	return nil
}
