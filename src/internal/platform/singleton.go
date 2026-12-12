// singleton.go 定义单实例锁的公共契约。
//
// 为什么需要它：原版用命名互斥体保证"只有一个实例"。这不是洁癖——
// 两个实例会抢同一个监听端口（第二个启动失败但错误难懂）、同时写同一个
// SQLite 库（WAL 下虽不损坏，但留档会交错）、并互相覆盖日志文件。
//
// 实现分平台：
//   - Windows：命名互斥体（CreateMutexW），进程崩溃时内核自动释放，无残留。
//   - macOS/Linux：数据目录里的锁文件 + flock(LOCK_EX|LOCK_NB)，
//     进程退出（含 kill -9）时内核关闭 fd → 锁自动释放，同样没有"陈旧锁"问题。
//
// 关键设计：**Release 必须幂等**。cmd/server 会在正常退出、监听失败、
// 配置错误等多条路径上 defer 调用它，重复调用不能报错或 panic。

package platform

import (
	"errors"
	"fmt"
)

// ErrAlreadyRunning 表示同名的另一个实例已在运行。
//
// 用 Sentinel error 而不是字符串匹配：调用方要据此选择"提示并退出 0/2"
// 而不是当成未知故障打错误日志（用户重复双击是很常见的操作，不该刷错误）。
var ErrAlreadyRunning = errors.New("已有实例在运行")

// Singleton 是单实例锁。
type Singleton interface {
	// Acquire 尝试取得锁；已被占用时返回包装了 ErrAlreadyRunning 的错误。
	Acquire() error
	// Release 释放锁；未持有或已释放时返回 nil（幂等）。
	Release() error
}

// NewSingleton 创建单实例锁；name 用于区分不同用途的实例（如 "codefree2api"），
// dir 是数据目录——两个平台都把锁绑到这个目录上（macOS/Linux 是目录内的锁文件，
// Windows 是把目录摘要拼进互斥体名），因此"换 `-data-dir` 就能再起一个实例"在两个
// 平台都成立。
//
// 空 name 视为调用方编程错误：不同程序拿到同一个名字会互相"顶掉"，
// 这种问题在 macOS 上极难排查，因此直接拒绝。
//
// 为什么要把 dir 传进来（相对 §14.3 的 `NewSingleton(name)` 签名有扩展）：
// 锁必须跟着**数据目录**走。若固定在用户级目录，`-data-dir` 指定不同目录的
// 两个实例（做迁移验证时很常见）会被误判为"重复启动"，而这个限制无法通过文档
// 说清——把目录显式传进来，语义就没有歧义。
func NewSingleton(name, dir string) (Singleton, error) {
	if name == "" {
		return nil, errors.New("单实例锁名称不能为空")
	}
	return newSingleton(name, dir)
}

// alreadyRunningErr 统一构造"已在运行"的错误文案（含实例名，便于多实例排障）。
func alreadyRunningErr(name string) error {
	return fmt.Errorf("%w：%s（如需同时运行多个实例，请为其中一个指定不同的数据目录与端口）", ErrAlreadyRunning, name)
}
