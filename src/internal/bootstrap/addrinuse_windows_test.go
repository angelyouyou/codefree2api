//go:build windows

// addrinuse_windows_test.go 用"自己开一个监听，再回头看它是谁"验证 PID 查询。
//
// 不用桩、不 mock iphlpapi：这条用例的价值就在于证明真实的系统调用表结构与
// 我们声明的 MIB_TCPROW_OWNER_PID 字段顺序一致——mock 掉就什么也证明不了。

package bootstrap

import (
	"net"
	"os"
	"strconv"
	"testing"
)

// TestListenerPID_FindsSelf 断言：本进程监听的端口，查出来的 PID 就是本进程。
func TestListenerPID_FindsSelf(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("准备监听失败：%v", err)
	}
	defer ln.Close()

	pid, err := listenerPID(ln.Addr().String())
	if err != nil {
		t.Fatalf("查询 PID 失败：%v", err)
	}
	if want := os.Getpid(); pid != want {
		t.Fatalf("PID = %d，期望本进程 %d", pid, want)
	}
}

// TestListenerPID_WildcardAddr 覆盖用户写成 ":端口" 的情况（绑定全部网卡）。
func TestListenerPID_WildcardAddr(t *testing.T) {
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Skipf("无法绑定全部网卡：%v", err)
	}
	defer ln.Close()

	_, portStr, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("解析地址失败：%v", err)
	}
	pid, err := listenerPID(":" + portStr)
	if err != nil {
		t.Fatalf("查询 PID 失败：%v", err)
	}
	if want := os.Getpid(); pid != want {
		t.Fatalf("PID = %d，期望本进程 %d", pid, want)
	}
}

// TestListenerPID_NoListener 覆盖"查不到"：端口上没有监听时应返回错误而不是 0。
func TestListenerPID_NoListener(t *testing.T) {
	// 拿一个已关闭的端口：绑定后立刻释放，端口通常不会马上被复用。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("准备监听失败：%v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("关闭监听失败：%v", err)
	}
	if pid, err := listenerPID(addr); err == nil {
		t.Fatalf("端口已无监听，不应返回 PID %d", pid)
	}
}

// TestListenerPID_RejectsBadAddr 覆盖非法输入：不能 panic，也不能返回假 PID。
func TestListenerPID_RejectsBadAddr(t *testing.T) {
	for _, addr := range []string{"", "127.0.0.1", "127.0.0.1:abc", "127.0.0.1:0", "127.0.0.1:70000"} {
		if pid, err := listenerPID(addr); err == nil {
			t.Fatalf("地址 %q 应报错，却返回 PID %d", addr, pid)
		}
	}
}

// TestNTOHS 覆盖字节序转换（写错会得到 0 或 65535 之类的错误端口，且很难一眼看出）。
func TestNTOHS(t *testing.T) {
	cases := []struct{ in, want uint16 }{{0x1F90, 0x901F}, {0x0001, 0x0100}, {0x0000, 0x0000}}
	for _, c := range cases {
		if got := ntohs(c.in); got != c.want {
			t.Fatalf("ntohs(%#04x) = %#04x，期望 %#04x", c.in, got, c.want)
		}
	}
	if v := ntohs(0x1F90); strconv.Itoa(int(v)) != "36895" {
		t.Fatalf("0x1F90 反序后应为 36895，实际 %d", v)
	}
}
