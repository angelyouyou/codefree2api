// run_serve_port_test.go 覆盖端口被占用时桌面端自动分配空闲端口、命令行端直接报错退出的行为。

package main

import (
	"bytes"
	"net"
	"testing"

	"codefree2api/internal/config"
	"codefree2api/internal/logging"
)

// TestListenForService_PortFallback 验证端口被占用时桌面端自动回退空闲端口、命令行端报冲突退出的行为。
func TestListenForService_PortFallback(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("预占测试端口失败：%v", err)
	}
	defer occupied.Close()

	cfg := &config.Config{ListenAddr: occupied.Addr().String()}
	lg, err := logging.New(logging.Options{Writer: &bytes.Buffer{}})
	if err != nil {
		t.Fatalf("初始化日志失败：%v", err)
	}

	// 未开启自动回退（如命令行形态或显式指定 -listen-addr）：应报端口冲突并退出。
	var cliErr bytes.Buffer
	if ln, done, code := listenForService(cfg, lg, &cliErr, false); !done || code != exitConfig || ln != nil {
		if ln != nil {
			_ = ln.Close()
		}
		t.Fatalf("期望关闭回退时返回 exitConfig，实际 done=%v code=%d ln=%v", done, code, ln)
	}

	// 开启自动回退（桌面端默认端口冲突）：应自动分配其他空闲端口并成功监听。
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
