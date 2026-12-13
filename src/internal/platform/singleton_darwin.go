//go:build darwin

// singleton_darwin.go 用 flock 锁文件实现单实例锁（macOS 实现）。
//
// 为什么用 flock 而不是"写 pid 文件再检查进程是否存在"：
//   - pid 会被复用，误判会拒绝合法启动；
//   - 进程被 kill -9 时 pid 文件残留，用户必须手动删（最糟的用户体验）。
//
// flock 由内核维护：fd 关闭（含进程被杀）即释放，不存在陈旧锁。
//
// 锁文件放在**数据目录**里，而不是固定路径：不同数据目录的实例本就服务不同配置，
// 应当允许并存；这也是错误信息里"指定不同的数据目录"能生效的原因。
//
// Linux 上这段代码同样成立，但 Linux 已不在交付范围（ADR-0005）：那里的
// newSingleton 走 singleton_other.go 的"明确不支持"分支。

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// fileSingleton 是 flock 实现。
type fileSingleton struct {
	name string
	path string
	file *os.File
}

// newSingleton 创建基于锁文件的单实例锁；dir 为空时退回用户级数据目录。
func newSingleton(name, dir string) (Singleton, error) {
	if dir == "" {
		d, _, err := DataDir()
		if err != nil {
			return nil, fmt.Errorf("无法确定单实例锁目录：%w", err)
		}
		dir = d
	}
	if err := EnsureDir(dir); err != nil {
		return nil, fmt.Errorf("无法创建单实例锁目录 %s：%w", dir, err)
	}
	return &fileSingleton{name: name, path: filepath.Join(dir, lockFileName(name))}, nil
}

// lockFileName 由实例名派生锁文件名（放在数据目录内）。
//
// 带上名字而不是用固定 `gateway.lock`：同名锁才能表达"同一逻辑实例"，
// 否则同目录下两个不同用途的锁会互相顶掉（例如将来再加一个索引器）。
// 名字里的路径分隔符替换成 `_`，避免 `../x` 之类的名字把锁写到目录外。
func lockFileName(name string) string {
	safe := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "..", "_").Replace(name)
	return safe + ".lock"
}

// Acquire 以非阻塞方式加独占锁；已被占用说明另一实例在跑。
func (s *fileSingleton) Acquire() error {
	if s.file != nil {
		return nil // 已持有：重复 Acquire 视为成功，保持幂等
	}
	// 0600：锁文件不承载任何数据，但没必要让同机其他用户能创建同名文件来干扰。
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("无法创建单实例锁文件 %s：%w", s.path, err)
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return alreadyRunningErr(s.name)
		}
		return fmt.Errorf("加单实例锁失败（%s）：%w", s.path, err)
	}
	// 写入 pid 便于排障（flock 才是判定依据，pid 只是给人看的）。
	_ = f.Truncate(0)
	if _, err := f.WriteAt([]byte(fmt.Sprintf("%d\n", os.Getpid())), 0); err != nil {
		// 写 pid 失败不影响互斥语义，不阻断启动。
		_ = err
	}
	s.file = f
	return nil
}

// Release 关闭 fd 即释放锁（幂等）。
func (s *fileSingleton) Release() error {
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	if err != nil {
		return fmt.Errorf("释放单实例锁失败：%w", err)
	}
	// 不删除锁文件：删除与"另一个进程刚打开同一个 inode"之间存在竞态，
	// 保留空文件是安全且标准做法（flock 的语义就是锁 inode，不是锁路径）。
	return nil
}
