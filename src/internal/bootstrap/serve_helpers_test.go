// serve_helpers_test.go 覆盖监听回退、地址读取与桌面外壳装配。
//
// 端口冲突是 OPS 最常见的启动失败；这里用真实本地监听制造冲突，验证
// "桌面端自动换端口、非桌面端给出可读失败"两条路径都不靠猜。

package bootstrap

import (
	"bytes"
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"codefree2api/internal/config"
	"codefree2api/internal/upstream"
)

// currentListenAddr 读的是热切换后的活动地址，而不是配置里的旧值。
func TestCurrentListenAddr(t *testing.T) {
	app := &application{listenAddr: "127.0.0.1:4321"}
	if got := app.currentListenAddr(); got != "127.0.0.1:4321" {
		t.Fatalf("地址 = %q", got)
	}
}

// 非桌面形态遇到端口冲突要失败并打印占用提示，不能静默换端口。
func TestListenForServiceConflictWithoutFallback(t *testing.T) {
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	cfg := &config.Config{ListenAddr: held.Addr().String()}
	var stderr bytes.Buffer
	ln, done, code := listenForService(cfg, newStartupLogger(t), &stderr, false)
	if ln != nil || !done || code == exitOK {
		t.Fatalf("冲突应失败，实际 ln=%v done=%v code=%d", ln, done, code)
	}
	if !strings.Contains(stderr.String(), "端口已被占用") {
		t.Fatalf("缺少占用提示：%q", stderr.String())
	}
}

// 桌面形态允许自动换到后续空闲端口，并把实际端口返回给调用方。
func TestListenForServiceFallback(t *testing.T) {
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// 释放原监听会留下一个"刚空出来"的端口，但 fallback 从 +1 开始，不影响断言。
	addr := held.Addr().String()
	defer held.Close()
	cfg := &config.Config{ListenAddr: addr}
	ln, done, code := listenForService(cfg, newStartupLogger(t), &bytes.Buffer{}, true)
	if ln == nil || done || code != exitOK {
		t.Fatalf("应回退成功，实际 ln=%v done=%v code=%d", ln, done, code)
	}
	defer ln.Close()
	if ln.Addr().String() == addr {
		t.Fatalf("应换到不同端口，实际仍是 %s", addr)
	}
}

// 非法地址与顶格端口都要有确定行为，不能 panic。
func TestListenFallbackPortEdges(t *testing.T) {
	if _, err := listenFallbackPort("not-an-address"); err == nil {
		t.Fatal("缺端口应报错")
	}
	ln, err := listenFallbackPort("127.0.0.1:65535")
	if err != nil {
		t.Fatalf("顶格端口应回退到系统分配：%v", err)
	}
	_ = ln.Close()
}

// 目录刷新协程在 ctx 取消后必须退出并关闭 done。
func TestStartCatalogRefreshStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := startCatalogRefresh(ctx, (*upstream.Client)(nil), nil, newStartupLogger(t))
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("取消后目录刷新协程未退出")
	}
}

// 无界面构建也要能创建外壳对象，quitFn 幂等关闭退出通道。
func TestNewDesktopShellStub(t *testing.T) {
	app := &application{
		cfg:    &config.Config{DataDir: t.TempDir()},
		stderr: &bytes.Buffer{},
	}
	desk, quit, quitFn, consoleAddr := newDesktopShell(app, "127.0.0.1:7864")
	if desk == nil || quit == nil || quitFn == nil || consoleAddr == "" {
		t.Fatalf("外壳装配不完整：desk=%v quit=%v console=%q", desk, quit, consoleAddr)
	}
	quitFn()
	quitFn()
	select {
	case <-quit:
	default:
		t.Fatal("quitFn 应关闭退出通道")
	}
}
