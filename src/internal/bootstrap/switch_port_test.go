// switch_port_test.go 验证桌面端在线热切换监听端口（switchListenPort）的真实 TCP 生命周期：
// 1. 切换到新端口后，新端口立即可服务、桌面菜单地址同步更新；
// 2. 旧端口延迟优雅关闭，且关闭旧服务器不会误触发 awaitAndShutdown 退出进程；
// 3. 目标端口被占用时切换失败，旧端口保持正常服务。

package bootstrap

import (
	"context"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"codefree2api/internal/api"
	"codefree2api/internal/config"
	"codefree2api/internal/desktopapp"
	"codefree2api/internal/logging"
	"codefree2api/internal/settings"
)

type spyDesktopShell struct {
	mu         sync.Mutex
	consoleURL string
}

// Enabled 标记测试外壳已启用。
func (s *spyDesktopShell) Enabled() bool { return true }

// Run 空实现：测试不启动真实 GUI 事件循环。
func (s *spyDesktopShell) Run(_ context.Context, _ func()) {}

// SetAuthStatus 空实现：测试不关心授权状态刷新。
func (s *spyDesktopShell) SetAuthStatus(_ string) {}

// SetAutostart 空实现：测试不关心自启勾选。
func (s *spyDesktopShell) SetAutostart(_ bool) {}

// SetConsoleURL 记录热切换后的最新控制台地址。
func (s *spyDesktopShell) SetConsoleURL(u string) { s.mu.Lock(); s.consoleURL = u; s.mu.Unlock() }

// URL 返回最近记录的控制台地址。
func (s *spyDesktopShell) URL() string { s.mu.Lock(); defer s.mu.Unlock(); return s.consoleURL }

// TestSwitchListenPortRealTCP 用真实 TCP 回环端口验证在线热切换的完整生命周期。
func TestSwitchListenPortRealTCP(t *testing.T) {
	oldEnabled := desktopShellEnabled
	desktopShellEnabled = true
	defer func() { desktopShellEnabled = oldEnabled }()

	app, spy, addrA, cancel, exitCh := startTestSwitchApp(t)
	defer cancel()

	if code := mustGET(t, "http://"+addrA+"/healthz"); code != http.StatusOK {
		t.Fatalf("原端口 A /healthz = %d", code)
	}

	addrB, err := app.switchListenPort(settings.Settings{PortMode: settings.PortModeAuto})
	if err != nil {
		t.Fatalf("switchListenPort 失败: %v", err)
	}
	if addrB == addrA {
		t.Fatalf("新端口不应与旧端口相同: %s", addrB)
	}
	if code := mustGET(t, "http://"+addrB+"/healthz"); code != http.StatusOK {
		t.Fatalf("新端口 B /healthz = %d", code)
	}
	if wantURL := desktopapp.ConsoleURL(addrB, ""); spy.URL() != wantURL {
		t.Fatalf("菜单控制台地址 = %q，期望 %q", spy.URL(), wantURL)
	}

	// 等旧端口优雅关闭后，进程仍存活（exitCh 未收到退出码）。
	time.Sleep(250 * time.Millisecond)
	select {
	case code := <-exitCh:
		t.Fatalf("切换端口后服务不应退出，实际退出码 %d", code)
	default:
	}

	assertSwitchBusyPortFails(t, app, addrB)

	cancel()
	select {
	case code := <-exitCh:
		if code != exitOK {
			t.Fatalf("退出码 = %d，期望 %d", code, exitOK)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待服务退出超时")
	}
}

func startTestSwitchApp(t *testing.T) (*application, *spyDesktopShell, string, context.CancelFunc, <-chan int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	closedCh := func() <-chan struct{} {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen 失败: %v", err)
	}
	addrA := ln.Addr().String()
	lg, _ := logging.New(logging.Options{Writer: io.Discard})
	spy := &spyDesktopShell{consoleURL: desktopapp.ConsoleURL(addrA, "")}
	app := &application{
		cfg:         &config.Config{ListenAddr: addrA},
		lg:          lg,
		ctx:         ctx,
		stop:        cancel,
		stdout:      io.Discard,
		stderr:      io.Discard,
		listenAddr:  addrA,
		desk:        spy,
		serveErr:    make(chan error, 1),
		cleanupDone: closedCh(),
		catalogDone: closedCh(),
		quit:        make(chan struct{}),
	}
	srv, err := api.New(api.Options{
		Config:         app.cfg,
		DatabaseStatus: func(context.Context) string { return "ok" },
		ListenAddr:     app.currentListenAddr,
	})
	if err != nil {
		t.Fatalf("api.New 失败: %v", err)
	}
	app.apiSrv = srv
	app.server = newHTTPServer(srv)
	app.serveListener(app.server, ln)

	exitCh := make(chan int, 1)
	go func() { exitCh <- app.awaitAndShutdown() }()
	return app, spy, addrA, cancel, exitCh
}

func assertSwitchBusyPortFails(t *testing.T, app *application, keepAliveAddr string) {
	t.Helper()
	busyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("占用探测端口失败: %v", err)
	}
	defer busyLn.Close()
	_, busyPortStr, _ := net.SplitHostPort(busyLn.Addr().String())
	busyPort, _ := strconv.Atoi(busyPortStr)
	if _, err := app.switchListenPort(settings.Settings{PortMode: settings.PortModeFixed, Port: busyPort}); err == nil {
		t.Fatal("目标端口被占用时 switchListenPort 应返回错误")
	}
	if code := mustGET(t, "http://"+keepAliveAddr+"/healthz"); code != http.StatusOK {
		t.Fatalf("切换失败后端口 B 应仍可用，实际 = %d", code)
	}
}

func mustGET(t *testing.T, url string) int {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s 失败: %v", url, err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}
