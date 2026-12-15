// run_serve_port_test.go 覆盖端口被占用时桌面端自动分配空闲端口、命令行端直接报错退出的行为。

package bootstrap

import (
	"bytes"
	"net"
	"testing"

	"codefree2api/internal/config"
	"codefree2api/internal/logging"
)

// setupOccupiedPortTest 预占一个随机本地端口并返回对应的配置与测试日志器。
func setupOccupiedPortTest(t *testing.T) (net.Listener, *config.Config, *logging.Logger) {
	t.Helper()
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("预占测试端口失败：%v", err)
	}
	lg, err := logging.New(logging.Options{Writer: &bytes.Buffer{}})
	if err != nil {
		_ = occupied.Close()
		t.Fatalf("初始化日志失败：%v", err)
	}
	return occupied, &config.Config{ListenAddr: occupied.Addr().String()}, lg
}

// TestListenForService_PortConflictExit 验证未开启自动回退时端口冲突应直接报错退出。
func TestListenForService_PortConflictExit(t *testing.T) {
	occupied, cfg, lg := setupOccupiedPortTest(t)
	defer occupied.Close()

	var cliErr bytes.Buffer
	ln, done, code := listenForService(cfg, lg, &cliErr, false)
	if !done || code != exitConfig || ln != nil {
		if ln != nil {
			_ = ln.Close()
		}
		t.Fatalf("期望关闭回退时返回 exitConfig，实际 done=%v code=%d ln=%v", done, code, ln)
	}
}

// TestListenForService_PortFallback 验证开启自动回退时端口被占用能自动分配空闲端口。
func TestListenForService_PortFallback(t *testing.T) {
	occupied, cfg, lg := setupOccupiedPortTest(t)
	defer occupied.Close()

	var deskErr bytes.Buffer
	ln, done, code := listenForService(cfg, lg, &deskErr, true)
	if done || code != exitOK || ln == nil {
		t.Fatalf("期望开启回退时自动分配端口成功，实际 done=%v code=%d ln=%v stderr=%s", done, code, ln, deskErr.String())
	}
	defer ln.Close()

	if ln.Addr().String() == occupied.Addr().String() {
		t.Fatalf("回退端口不应等于已占用端口 %s", occupied.Addr().String())
	}
}
