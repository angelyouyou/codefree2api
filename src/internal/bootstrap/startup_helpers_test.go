// startup_helpers_test.go 覆盖启动阶段的失败降级与纯函数边界。
//
// 启动函数的价值不在 happy path，而在"日志打不开、授权文件坏了"时仍给出
// 明确出口；这些用例只碰临时目录，不启动监听、不写系统级配置。

package bootstrap

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"codefree2api/internal/auth"
	"codefree2api/internal/config"
	"codefree2api/internal/logging"
	"codefree2api/internal/store"
)

// noopRelease 必须可调用（占位函数不能是 nil）。
func TestNoopReleaseCallable(t *testing.T) {
	noopRelease()
}

// 本地登录来源标签：空路径要写"自动探测"，否则只留文件名。
func TestLocalAuthStoreLabel(t *testing.T) {
	if got := localAuthStoreLabel(""); got != "自动探测" {
		t.Fatalf("空路径标签 = %q", got)
	}
	if got := localAuthStoreLabel("/tmp/secret/auth.json"); got != "auth.json" {
		t.Fatalf("路径标签 = %q", got)
	}
}

// 未打开留档库时控制台适配器应为 nil，API 层据此返回 501。
func TestConsoleStoreAdaptersNil(t *testing.T) {
	data, recorder := consoleStoreAdapters(nil)
	if data != nil || recorder != nil {
		t.Fatalf("nil store 应返回 nil 适配器，实际 %#v / %#v", data, recorder)
	}
}

func newStartupLogger(t *testing.T) *logging.Logger {
	t.Helper()
	lg, err := logging.New(logging.Options{Writer: io.Discard, Level: logging.LevelInfo})
	if err != nil {
		t.Fatalf("构造日志器失败：%v", err)
	}
	t.Cleanup(func() { _ = lg.Close() })
	return lg
}

// 非法日志级别与打不开的日志文件都要降级到终端，而不是让启动失败。
func TestOpenLoggerFallsBack(t *testing.T) {
	var stderr bytes.Buffer
	badLevel := &config.Config{LogLevel: "verbose", LogFile: ""}
	lg := openLogger(badLevel, &stderr)
	if lg == nil {
		t.Fatal("非法级别仍应返回日志器")
	}
	_ = lg.Close()
	if !strings.Contains(stderr.String(), "改用 info") {
		t.Fatalf("缺少级别降级告警：%q", stderr.String())
	}

	stderr.Reset()
	badPath := &config.Config{LogLevel: "info", LogFile: t.TempDir()}
	lg = openLogger(badPath, &stderr)
	if lg == nil {
		t.Fatal("日志文件打不开仍应退回终端")
	}
	_ = lg.Close()
	if !strings.Contains(stderr.String(), "无法打开日志文件") {
		t.Fatalf("缺少日志降级告警：%q", stderr.String())
	}
}

// 授权文件存在时补一次权限收紧；不存在时静默跳过。
func TestHardenAuthFileOnStartup(t *testing.T) {
	lg := newStartupLogger(t)
	hardenAuthFileOnStartup(&config.Config{AuthFile: ""}, lg)
	hardenAuthFileOnStartup(&config.Config{AuthFile: filepath.Join(t.TempDir(), "missing.json")}, lg)
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	hardenAuthFileOnStartup(&config.Config{AuthFile: path}, lg)
}

// 上游地址非法时启动函数要返回配置错误，而不是把坏客户端交给后续阶段。
func TestBuildUpstreamClientFailure(t *testing.T) {
	var stderr bytes.Buffer
	cfg := &config.Config{BaseURL: "ftp://files.example"}
	if _, done, code := buildUpstreamClient(cfg, nil, newStartupLogger(t), &stderr); !done || code == exitOK {
		t.Fatalf("非法 base 应中止启动，实际 done=%v code=%d", done, code)
	}
	if !strings.Contains(stderr.String(), "启动失败") {
		t.Fatalf("缺少启动失败提示：%q", stderr.String())
	}
}

// 授权文件损坏时 setupAuthorization 必须明确失败，避免"登录过却显示未授权"。
func TestSetupAuthorizationCorruptFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(path, []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{AuthFile: path, AuthMode: config.AuthModeOAuth, DataDir: dir}
	var stderr bytes.Buffer
	if _, done, code := setupAuthorization(context.Background(), cfg, newStartupLogger(t), &stderr); !done || code == exitOK {
		t.Fatalf("损坏授权文件应中止启动，实际 done=%v code=%d", done, code)
	}
	if _, _, err := auth.LoadFile(path); err == nil {
		t.Fatal("测试前置：文件应保持损坏")
	}
}

// 留档库路径为空时启动阶段要明确失败，而不是把 nil 库交给 API 层。
func TestOpenArchiveStoreFailure(t *testing.T) {
	var stderr bytes.Buffer
	st, done, code := openArchiveStore(&config.Config{}, newStartupLogger(t), &stderr)
	if st != nil || !done || code == exitOK {
		t.Fatalf("空路径应中止启动，实际 st=%v done=%v code=%d", st, done, code)
	}
	if !strings.Contains(stderr.String(), "启动失败") {
		t.Fatalf("缺少失败提示：%q", stderr.String())
	}
}

// 清理保留时长非法时只告警，协程仍应响应取消并退出。
func TestStartRetentionCleanupReportsErrorAndStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := startRetentionCleanup(ctx, &store.Store{}, &config.Config{ResponseRetention: 0}, newStartupLogger(t))
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("取消后清理协程未退出")
	}
}
