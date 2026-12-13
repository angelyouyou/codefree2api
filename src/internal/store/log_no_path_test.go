// log_no_path_test.go 钉住"日志里不写绝对路径"这条约定。
//
// 为什么值得单独一条用例：日志文件（gateway.log）就在数据目录里，会跟着目录一起被
// 拷到新机器。里面若留着旧机器的绝对路径，跨机器迁移检查（scripts/gates/check-migration.py）
// 会把它读成"数据绑定了旧路径"。这个泄漏曾经只在 Linux/macOS 的 CI 上是红的：
// Windows 上进程把临时目录解析成 8.3 短名（CONSTA~1），按长路径做字节扫描扫不到，
// 于是同一处泄漏在 Windows 上一直是绿的。修法是产品侧不留路径，而不是让检查闭嘴。

package store

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"codefree2api/internal/logging"
)

// 打开留档库时写下的日志不含数据目录的绝对路径。
func TestOpenLogsNoAbsolutePath(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	lg, err := logging.New(logging.Options{Writer: &buf})
	if err != nil {
		t.Fatalf("构造日志器失败：%v", err)
	}
	s, err := Open(filepath.Join(dir, "codefree2api.db"), lg)
	if err != nil {
		t.Fatalf("打开留档库失败：%v", err)
	}
	defer func() { _ = s.Close() }()

	if !strings.Contains(buf.String(), "留档库已就绪") {
		t.Fatalf("应记下「留档库已就绪」，实际日志：%s", buf.String())
	}
	if strings.Contains(buf.String(), dir) {
		t.Fatalf("日志里出现了数据目录的绝对路径 %q；日志会跟着数据目录搬走，只该记文件名。实际日志：\n%s", dir, buf.String())
	}
}
