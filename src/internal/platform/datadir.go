// Package platform 收敛两个交付平台的差异：数据目录、可执行文件目录、私有文件权限、
// 单实例锁与开机自启。
//
// 本文件只放与平台无关的公共逻辑；平台分支在同目录的 datadir_<goos>.go 中用构建标签实现。
// 设计依据：《设计与实现文档》§4.3、§9.4。
package platform

import (
	"errors"
	"os"
	"path/filepath"
)

// ErrNoDataDir 表示既拿不到用户级数据目录，也拿不到可执行文件目录。
var ErrNoDataDir = errors.New("无法确定数据目录")

// ErrUnsupportedPlatform 表示当前操作系统不在交付范围内。
//
// 交付范围只有 Windows 与 macOS（ADR-0005）：Linux 既没有打包产物、没有桌面外壳，
// 也不进 CI。这里**显式拒绝启动**而不是"凑合跑起来"——一个能跑但没人验过的
// Linux 构建，比一个明确说"不支持"的构建更容易让人踩坑。
var ErrUnsupportedPlatform = errors.New(
	"当前操作系统不在交付范围内：本项目只交付 Windows 与 macOS（见 docs/adr/0005-drop-linux-support.md）")

// 以下三个变量只为可测：生产里就是真实环境，测试里换成临时目录再断言选择顺序。
var (
	userDataDir = platformDataDir
	exeDirOf    = ExecutableDir
	isDir       = func(p string) bool {
		st, statErr := os.Stat(p)
		return statErr == nil && st.IsDir()
	}
)

// DataDir 返回数据目录（不含创建动作）。
//
// 三级探测（§4.3）：
//  1. 用户级目录（`%APPDATA%\codefree2api` 等）**已存在** → 用它；
//  2. 用户级目录不存在，但可执行文件同目录已有 `data/` → 用它（fallback=true）。
//     这条专门为"把原版的 exe 换成本程序"准备：原版把授权、留档库、日志都放在
//     `data/`，如果新程序默默改用 `%APPDATA%`，用户看到的就是"授权没了、历史记录没了"；
//  3. 两者都没有 → 返回用户级目录（首次启动，由调用方创建）。
//
// 返回的 fallback 为 true 表示走的是第 2 条，调用方应打印提示说明来源。
func DataDir() (dir string, fallback bool, err error) {
	if !platformSupported() {
		return "", false, ErrUnsupportedPlatform
	}
	userPath := userDataDir()
	exePath, exeErr := exeDirOf()

	if userPath != "" && isDir(userPath) {
		return filepath.Clean(userPath), false, nil
	}
	if exeErr == nil {
		legacy := filepath.Join(exePath, "data")
		if isDir(legacy) {
			return filepath.Clean(legacy), true, nil
		}
	}
	if userPath != "" {
		return filepath.Clean(userPath), false, nil
	}
	if exeErr != nil {
		return "", false, ErrNoDataDir
	}
	return filepath.Join(exePath, "data"), true, nil
}

// ExecutableDir 返回真实可执行文件所在目录（解析符号链接，便于 macOS .app 内定位）。
func ExecutableDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, lerr := filepath.EvalSymlinks(exe); lerr == nil {
		exe = resolved
	}
	return filepath.Dir(exe), nil
}

// EnsureDir 以 0700 创建目录（含父级），并在两个平台上**真正**收紧权限。
//
// 为什么是 0700 而不是 0755：同目录下会放 codefree-auth.json（内含 access/refresh
// token）。目录若对其他用户可读，等于把上游凭据交给同机所有账号。
// POSIX 上 0700 直接生效；Windows 上 0700 只影响只读位，真正的收紧由 HardenDir
// 写 DACL 完成（SE_DACL_PROTECTED + 仅 SYSTEM/管理员/当前用户）。失败会**返回错误**
// 而不是静默降级——"以为收紧了其实没收紧"比"登录失败"更糟。
func EnsureDir(dir string) error {
	if dir == "" {
		return ErrNoDataDir
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return HardenDir(dir)
}
