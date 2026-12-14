// datadir_test.go 验证数据目录探测、目录创建权限与可执行文件目录解析。
//
// 只断言与平台无关的契约（绝对路径、目录名、0700、幂等），不硬编码 %APPDATA% 等
// 具体路径，这样同一份测试在 Windows/macOS 都能跑。

package platform

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// 平台默认数据目录必须可用，且落在应用专属子目录内。
func TestDataDir(t *testing.T) {
	dir, fallback, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir 失败: %v", err)
	}
	if dir == "" {
		t.Fatal("DataDir 返回空路径")
	}
	if !filepath.IsAbs(dir) {
		t.Fatalf("DataDir 应为绝对路径: %q", dir)
	}
	if !fallback && !strings.Contains(strings.ToLower(dir), "codefree2api") {
		t.Fatalf("默认数据目录应含应用名 codefree2api: %q", dir)
	}
	if fallback && filepath.Base(dir) != "data" {
		t.Fatalf("回退目录应为 .../data: %q", dir)
	}
}

// EnsureDir 创建目录并收敛到 0700（Windows 不校验 POSIX 位）。
func TestEnsureDir(t *testing.T) {
	target := filepath.Join(t.TempDir(), "nested", "data")
	if err := EnsureDir(target); err != nil {
		t.Fatalf("EnsureDir 失败: %v", err)
	}
	st, err := os.Stat(target)
	if err != nil || !st.IsDir() {
		t.Fatalf("目录未创建: %v", err)
	}
	if runtime.GOOS != "windows" {
		if perm := st.Mode().Perm(); perm != 0o700 {
			t.Fatalf("目录权限应为 0700，实际 %o", perm)
		}
	}
	// 幂等：重复调用不报错
	if err := EnsureDir(target); err != nil {
		t.Fatalf("EnsureDir 非幂等: %v", err)
	}
}

// 空路径必须显式失败（ErrNoDataDir），不能静默创建当前工作目录。
func TestEnsureDirEmpty(t *testing.T) {
	err := EnsureDir("")
	if !errors.Is(err, ErrNoDataDir) {
		t.Fatalf("空路径应返回 ErrNoDataDir，实际 %v", err)
	}
}

// ExecutableDir 必须指向真实存在的目录，且包含当前测试二进制。
func TestExecutableDir(t *testing.T) {
	dir, err := ExecutableDir()
	if err != nil {
		t.Fatalf("ExecutableDir 失败: %v", err)
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		t.Fatalf("可执行文件目录不存在: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读取目录失败: %v", err)
	}
	// go test 的二进制就在该目录；至少在 Windows/macOS 上应能找到含包名或 .test 的文件。
	found := false
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		if strings.Contains(name, "platform.test") || strings.Contains(name, ".test") || strings.Contains(name, "codefree2api") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("目录 %q 中未找到测试二进制，ExecutableDir 可能解析错误", dir)
	}
}

// TestPlatformSupportedOnlyDeliveredOS 钉住交付范围：只有 Windows 与 macOS 返回 true。
//
// 这条断言看着像废话，作用却是负向守卫（ADR-0005）：谁把 Linux 加回
// datadir_other.go 的 platformSupported，这条会立刻变红——而不是等到某天有人
// 在 Linux 上跑起来一堆没人验过的路径。
func TestPlatformSupportedOnlyDeliveredOS(t *testing.T) {
	switch runtime.GOOS {
	case "windows", "darwin":
		if !platformSupported() {
			t.Fatalf("%s 属于交付平台，platformSupported 应为 true", runtime.GOOS)
		}
	default:
		if platformSupported() {
			t.Fatalf("%s 不属于交付平台，platformSupported 应为 false", runtime.GOOS)
		}
	}
}

// fakeEnv 用临时目录替换三个探测输入，返回还原函数。
func fakeEnv(t *testing.T, userDir, executableDir string) {
	t.Helper()
	origUser, origExe, origIsDir := userDataDir, exeDirOf, isDir
	userDataDir = func() string { return userDir }
	exeDirOf = func() (string, error) { return executableDir, nil }
	isDir = func(p string) bool {
		st, statErr := os.Stat(p)
		return statErr == nil && st.IsDir()
	}
	t.Cleanup(func() { userDataDir, exeDirOf, isDir = origUser, origExe, origIsDir })
}

// TestDataDirPrefersExistingUserDir：用户级目录已存在时，绝不能被 exe 同目录的 data/ 抢走。
func TestDataDirPrefersExistingUserDir(t *testing.T) {
	root := t.TempDir()
	userDir := filepath.Join(root, "appdata", "codefree2api")
	legacy := filepath.Join(root, "exe", "data")
	for _, d := range []string{userDir, legacy} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("建目录失败：%v", err)
		}
	}
	fakeEnv(t, userDir, filepath.Join(root, "exe"))

	dir, fallback, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir 失败：%v", err)
	}
	if dir != userDir || fallback {
		t.Fatalf("应选用户级目录 %q（fallback=false），实际 %q fallback=%v", userDir, dir, fallback)
	}
}

// TestDataDirUsesExeDataWhenUserDirAbsent：从原版升级的典型形态——沿用 exe 同目录 data/。
func TestDataDirUsesExeDataWhenUserDirAbsent(t *testing.T) {
	root := t.TempDir()
	exeDir := filepath.Join(root, "exe")
	legacy := filepath.Join(exeDir, "data")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatalf("建目录失败：%v", err)
	}
	fakeEnv(t, filepath.Join(root, "appdata", "codefree2api"), exeDir)

	dir, fallback, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir 失败：%v", err)
	}
	if dir != legacy || !fallback {
		t.Fatalf("应回退到 %q（fallback=true），实际 %q fallback=%v", legacy, dir, fallback)
	}
}

// TestDataDirDefaultsToUserDirOnFreshInstall：两者都没有时，返回用户级目录（首次启动由调用方创建）。
func TestDataDirDefaultsToUserDirOnFreshInstall(t *testing.T) {
	root := t.TempDir()
	userDir := filepath.Join(root, "appdata", "codefree2api")
	fakeEnv(t, userDir, filepath.Join(root, "exe"))

	dir, fallback, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir 失败：%v", err)
	}
	if dir != userDir || fallback {
		t.Fatalf("全新安装应返回用户级目录 %q（fallback=false），实际 %q fallback=%v", userDir, dir, fallback)
	}
}

// TestDataDirExeDirErrorWhenNoUserDir：两条路都拿不到时返回 ErrNoDataDir。
func TestDataDirExeDirErrorWhenNoUserDir(t *testing.T) {
	origUser, origExe, origIsDir := userDataDir, exeDirOf, isDir
	userDataDir = func() string { return "" }
	exeDirOf = func() (string, error) { return "", errors.New("拿不到可执行文件") }
	isDir = func(string) bool { return false }
	t.Cleanup(func() { userDataDir, exeDirOf, isDir = origUser, origExe, origIsDir })

	if _, _, err := DataDir(); !errors.Is(err, ErrNoDataDir) {
		t.Fatalf("应返回 ErrNoDataDir，实际 %v", err)
	}
}

// TestEnsureDirAndExecutableDir 覆盖 EnsureDir 成败路径与 ExecutableDir。
func TestEnsureDirAndExecutableDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sub", "dir")
	if err := EnsureDir(dir); err != nil {
		t.Fatalf("EnsureDir 创建失败: %v", err)
	}
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EnsureDir(filepath.Join(blocker, "child")); err == nil {
		t.Fatal("父路径是普通文件时 EnsureDir 应报错")
	}
	if exeDir, err := ExecutableDir(); err != nil || exeDir == "" {
		t.Fatalf("ExecutableDir 失败: dir=%q err=%v", exeDir, err)
	}
}
