//go:build !windows

// securefile_unix.go —— POSIX 侧"私有权限"的实现：就是 chmod。
//
// 与 Windows 的差别值得写清楚：POSIX 上 `0600` 是**真的**生效的（内核按 mode 位判权），
// 所以这里只要把模式位设对；Windows 上同一个 0600 几乎不生效，得走 DACL
// （见 securefile_windows.go）。两个平台的调用方是同一份代码（auth.SaveFile /
// platform.EnsureDir），这样"收紧权限"不会在某个平台上被悄悄跳过。
package platform

import "os"

// HardenFile 把文件设成 0600（仅属主可读写）。幂等；对已存在的文件也生效。
func HardenFile(path string) error { return os.Chmod(path, 0o600) }

// HardenDir 把目录设成 0700（仅属主可进入/读写），并移除组与其他人的位。
//
// 注意：chmod 不会自动作用到目录里已存在的条目——调用方应在创建凭据文件**之前**
// 调用（auth.SaveFile 就是这么做的）。
func HardenDir(dir string) error { return os.Chmod(dir, 0o700) }
