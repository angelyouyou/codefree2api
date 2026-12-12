//go:build windows

// singleton_windows.go 用命名互斥体实现单实例锁。
//
// 为什么不用锁文件：Windows 上文件锁在进程崩溃后可能残留（取决于打开方式），
// 用户会遇到"上次崩了，现在打不开"的经典死锁。命名互斥体由内核管理，
// 最后一个句柄关闭（含进程被强杀）时立即释放，天然没有残留问题。
//
// 互斥体名带 `Local\` 前缀：只在当前登录会话内生效，符合"桌面应用单实例"的语义，
// 也避免与同机其他用户的实例互相干扰（终端服务器场景）。名字里**再拼上数据目录的
// 摘要**，与 unix 的"锁文件放在数据目录里"保持同一语义——见 mutexName 的注释。

package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// mutexSingleton 是 Windows 命名互斥体实现。
type mutexSingleton struct {
	name   string
	handle windows.Handle
}

// newSingleton 创建 Windows 单实例锁（尚未 Acquire）。
//
// dir 参与互斥体命名，语义与 unix 的锁文件一致：**锁跟着数据目录走**。
func newSingleton(name, dir string) (Singleton, error) {
	return &mutexSingleton{name: mutexName(name, dir)}, nil
}

// mutexName 生成互斥体名：`Local\<name>-<数据目录摘要>`。
//
// 为什么名字必须含数据目录（这是修过的一个真缺陷，见用例
// TestSingletonDistinctDirsCoexist）：
//   - 固定成 `Local\codefree2api` 时，用 `-data-dir` 起第二个实例会被误判为"重复启动"，
//     而错误提示却让用户"换个数据目录"——Windows 上换目录根本没作用，提示是错的；
//   - 更实际的后果是**任何依赖它的自动化都跑不了**：本机正跑着网关（桌面版的常态），
//     冒烟脚本、生命周期用例里的 `run()` 会立刻以"已有实例"退出，看起来像"服务起不来"。
//
// 摘要而不是原路径：路径里的 `\` 会被 Windows 当成对象命名空间分隔符（`Local\a\b`
// 是非法名），且路径长度没有上限，摘要后名长固定、也不泄漏用户目录名。
// 用小写 + Clean 归一化，避免同一目录的两种写法（尾斜杠、大小写）生成两个锁。
func mutexName(name, dir string) string {
	normalized := strings.ToLower(filepath.Clean(dir))
	sum := sha256.Sum256([]byte(normalized))
	return `Local\` + name + `-` + hex.EncodeToString(sum[:8])
}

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
