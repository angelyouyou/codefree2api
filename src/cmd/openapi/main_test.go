// main_test.go 验证 cmd/openapi 导出命令的成功写入与错误路径。

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRunExportsValidOpenAPIJSON 验证 run 能创建目录并写出合法 OpenAPI JSON。
func TestRunExportsValidOpenAPIJSON(t *testing.T) {
	out := filepath.Join(t.TempDir(), "nested", "openapi.json")
	if err := run(out, "v1.0.129"); err != nil {
		t.Fatalf("run 导出失败: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(raw), `"openapi": "3.0.3"`) {
		t.Fatalf("导出文件内容异常: err=%v len=%d", err, len(raw))
	}
}

// TestRunFailsOnBlockedDirectory 验证父路径为普通文件时返回可读错误。
func TestRunFailsOnBlockedDirectory(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(filepath.Join(blocker, "openapi.json"), ""); err == nil {
		t.Fatal("父路径不可建目录时应报错")
	}
}
