// perms.go —— 凭据文件/目录的"权限收紧"钩子（由 cmd/server 注入平台实现）。
//
// 存在理由见 §14.2 的分层约束：internal 核心包不得依赖 internal/platform，
// 而 auth 确实需要"把落盘文件收紧到仅当前用户"这一个动作。于是这里只保留
// 两个函数指针 + 默认实现，平台差异留在 platform 包里。
package auth

import "os"

// Hardener 把"把文件/目录权限收紧到仅当前用户"这件事抽成两个函数，由外层注入。
//
// 为什么不直接 import internal/platform：§4.2 的分层约束要求核心包不依赖平台实现，
// 且这条约束有门禁（CI 的「平台无关包边界检查」跑 `go list -deps` 逐个核心包验证）。
// auth 需要的只是"收紧权限"这一个动作，不需要 platform 的其余能力，所以注入两个函数
// 就够了——而不是把整个平台层拉进来。
//
// 默认实现是 POSIX 语义的 `os.Chmod`：它在 macOS/Linux 上就是最终答案；但在 Windows 上
// **只翻转只读位**，等于没收紧。所以 `cmd/server` 启动时必须注入
// `platform.HardenFile` / `platform.HardenDir`（写受保护 DACL）。`HardenerInjected()`
// 用来给这一步加断言，免得"忘了注入"变成静默的安全降级。
type Hardener struct {
	// File 收紧单个文件的权限（POSIX 0600 / Windows 受保护 DACL）。
	File func(path string) error
	// Dir 收紧目录的权限（POSIX 0700 / Windows 受保护 DACL）。
	Dir func(dir string) error
}

// defaultHardener 返回 POSIX 语义的默认实现（见 Hardener 的说明：Windows 上不足）。
func defaultHardener() Hardener {
	return Hardener{
		File: func(path string) error { return os.Chmod(path, 0o600) },
		Dir:  func(dir string) error { return os.Chmod(dir, 0o700) },
	}
}

var (
	hardener         = defaultHardener()
	hardenerInjected bool
)

// SetHardener 覆盖权限收紧实现；结构体里为 nil 的字段保持当前实现不变。
//
// 返回的函数把实现恢复成调用前的样子，供测试清理用（避免用例之间互相污染）。
// 这不是并发安全的热路径：只在进程启动时与测试里调用。
func SetHardener(h Hardener) (restore func()) {
	prev, prevInjected := hardener, hardenerInjected
	if h.File != nil {
		hardener.File = h.File
	}
	if h.Dir != nil {
		hardener.Dir = h.Dir
	}
	hardenerInjected = true
	return func() {
		hardener, hardenerInjected = prev, prevInjected
	}
}

// HardenerInjected 报告是否已注入平台实现。
//
// 意义：默认的 `os.Chmod` 在 Windows 上不构成"仅当前用户可读"，所以启动流程应当
// 断言这一步真的做过；未注入时 Windows 上应视为配置错误（而非默默继续）。
func HardenerInjected() bool {
	return hardenerInjected
}
