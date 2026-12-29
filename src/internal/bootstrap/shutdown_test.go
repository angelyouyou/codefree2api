// shutdown_test.go 覆盖 awaitAndShutdown 的三条退出原因与桌面分支的收尾。
//
// 完整生命周期用例走真实 HTTP 服务，成本高且只覆盖"正常停止"；这里用最小
// application 直接喂 serveErr/ctx/quit，守住异常退出码与后台 goroutine 的等待顺序。

package bootstrap

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"codefree2api/internal/auth"
	"codefree2api/internal/desktopapp"
	"codefree2api/internal/logging"
)

// shutdownApp 构造只含收尾所需字段的 application。
func shutdownApp(t *testing.T) (*application, *bytes.Buffer) {
	t.Helper()
	lg, err := logging.New(logging.Options{Writer: io.Discard})
	if err != nil {
		t.Fatalf("构造日志器失败：%v", err)
	}
	cleanupDone := make(chan struct{})
	catalogDone := make(chan struct{})
	close(cleanupDone)
	close(catalogDone)
	out := &bytes.Buffer{}
	return &application{
		lg:          lg,
		stdout:      out,
		stderr:      io.Discard,
		ctx:         context.Background(),
		serveErr:    make(chan error, 1),
		cleanupDone: cleanupDone,
		catalogDone: catalogDone,
	}, out
}

// 服务自身报错时直接返回运行期错误，不进入 Shutdown 分支。
func TestAwaitAndShutdownServeError(t *testing.T) {
	app, out := shutdownApp(t)
	app.serveErr <- errors.New("accept failed")
	if code := app.awaitAndShutdown(); code != exitRuntime {
		t.Fatalf("退出码 = %d，期望 %d", code, exitRuntime)
	}
	if out.Len() != 0 {
		t.Fatalf("异常退出不应打印正常关闭文案：%q", out.String())
	}
}

// 收到信号后：打印关闭提示、等在途请求收尾、返回 0。
func TestAwaitAndShutdownContextCanceled(t *testing.T) {
	app, out := shutdownApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	app.ctx = ctx
	cancel()
	go func() {
		time.Sleep(10 * time.Millisecond)
		app.serveErr <- nil
	}()
	if code := app.awaitAndShutdown(); code != exitOK {
		t.Fatalf("退出码 = %d，期望 %d", code, exitOK)
	}
	if !bytes.Contains(out.Bytes(), []byte("收到退出信号")) {
		t.Fatalf("缺少退出原因文案：%q", out.String())
	}
}

// 桌面菜单退出要额外调用 stop()，并返回 0。
func TestAwaitAndShutdownDesktopQuit(t *testing.T) {
	app, out := shutdownApp(t)
	quit := make(chan struct{})
	close(quit)
	app.quit = quit
	stopped := false
	app.stop = func() { stopped = true }
	go func() {
		time.Sleep(10 * time.Millisecond)
		app.serveErr <- nil
	}()
	if code := app.awaitAndShutdown(); code != exitOK {
		t.Fatalf("退出码 = %d，期望 %d", code, exitOK)
	}
	if !stopped {
		t.Fatal("桌面退出应调用 stop() 取消后台任务")
	}
	if !bytes.Contains(out.Bytes(), []byte("从桌面菜单退出")) {
		t.Fatalf("缺少桌面退出文案：%q", out.String())
	}
}

// 无 GUI 构建里 runDesktopOrAwait 直接走服务收尾。
func TestRunDesktopOrAwaitWithoutGUI(t *testing.T) {
	app, out := shutdownApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	app.ctx = ctx
	cancel()
	go func() {
		time.Sleep(10 * time.Millisecond)
		app.serveErr <- nil
	}()
	desk := desktopapp.New(desktopapp.Config{})
	if code := runDesktopOrAwait(desk, app, func() {}, "http://127.0.0.1:7864/console/"); code != exitOK {
		t.Fatalf("退出码 = %d，期望 %d", code, exitOK)
	}
	if out.Len() == 0 {
		t.Fatal("应走一次 awaitAndShutdown")
	}
}

// 授权状态轮询在 ctx 取消后必须退出，不能留下永久 ticker。
func TestSyncDesktopAuthStatusStopsOnCancel(t *testing.T) {
	mgr, err := auth.NewManager(auth.Options{Path: filepath.Join(t.TempDir(), "auth.json")})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		syncDesktopAuthStatus(ctx, desktopapp.New(desktopapp.Config{}), mgr)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("取消后授权轮询未退出")
	}
}

// fakeDesktopShell 是桌面壳的测试替身：Run 阻塞到 release 关闭或 ctx 取消，
// 并记录 SetAuthStatus 收到的状态。
type fakeDesktopShell struct {
	mu       sync.Mutex
	statuses []string
	updated  chan string
	release  chan struct{}
}

func newFakeDesktopShell() *fakeDesktopShell {
	return &fakeDesktopShell{updated: make(chan string, 8), release: make(chan struct{})}
}

// Enabled 报告测试壳始终启用。
func (f *fakeDesktopShell) Enabled() bool { return true }

// Run 阻塞到 release 关闭或 ctx 取消。
func (f *fakeDesktopShell) Run(ctx context.Context, _ func()) {
	select {
	case <-f.release:
	case <-ctx.Done():
	}
}

// SetAuthStatus 记录收到的授权状态并通知测试。
func (f *fakeDesktopShell) SetAuthStatus(status string) {
	f.mu.Lock()
	f.statuses = append(f.statuses, status)
	f.mu.Unlock()
	select {
	case f.updated <- status:
	default:
	}
}

// SetAutostart 忽略自启状态更新。
func (f *fakeDesktopShell) SetAutostart(bool) {}

// SetConsoleURL 忽略控制台地址更新。
func (f *fakeDesktopShell) SetConsoleURL(string) {}

// macOS 主线程分支（needsMainThread=true）也必须启动授权状态轮询。
// 回归场景：轮询曾经只写在非主线程分支里，菜单永远停在启动时的状态。
func TestRunDesktopMainThreadStartsAuthSync(t *testing.T) {
	app, _ := shutdownApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app.ctx = ctx

	mgr, err := auth.NewManager(auth.Options{
		Path: filepath.Join(t.TempDir(), "auth.json"),
		Mode: auth.ModeEnvironment,
		Getenv: func(key string) string {
			if key == auth.EnvAccessToken {
				return "env-token"
			}
			return ""
		},
	})
	if err != nil {
		t.Fatalf("构造授权管理器失败：%v", err)
	}
	app.aud = authorization{manager: mgr}

	desk := newFakeDesktopShell()
	result := make(chan int, 1)
	go func() {
		result <- runDesktopWith(desk, app, func() {}, "http://127.0.0.1:7864/console/", true, time.Millisecond)
	}()

	select {
	case got := <-desk.updated:
		if got != string(auth.StatusEnvironment) {
			t.Fatalf("菜单授权状态 = %q，期望 %q", got, auth.StatusEnvironment)
		}
	case <-time.After(time.Second):
		t.Fatal("主线程桌面分支未启动授权状态轮询")
	}

	close(desk.release)
	app.serveErr <- nil
	select {
	case code := <-result:
		if code != exitOK {
			t.Fatalf("退出码 = %d，期望 %d", code, exitOK)
		}
	case <-time.After(time.Second):
		t.Fatal("runDesktopWith 未返回")
	}
}
