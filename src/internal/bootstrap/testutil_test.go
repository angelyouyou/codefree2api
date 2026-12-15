// testutil_test.go 收拢 cmd/server 测试共用的两个小工具：写临时文件、占一个端口。
//
// 单独成文件是为了让用例文件只表达"验证什么"，不被准备代码打断。

package bootstrap

import (
	"net"
	"os"
	"testing"
)

// writeFile 写一个临时文件；失败即终止用例。
func writeFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0o600)
}

// occupiedAddr 返回一个"当前确实被占用"的地址：先监听，再保持不关闭，交给用例去撞。
//
// 用 t.Cleanup 释放，避免测试之间互相干扰（Windows 上端口释放有延迟，必须显式关）。
func occupiedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("无法占用测试端口: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln.Addr().String()
}
