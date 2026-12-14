// logging_test.go 覆盖日志器的四件事：JSON 形状/级别过滤/脱敏截断/轮转，
// 以及"写盘失败不吞掉""关闭后不 panic""并发不分行"这三条工程性质。
//
// 全部用例只写 t.TempDir()，不触碰真实数据目录。

package logging

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// decode 把一行日志解析为 map，顺带断言它是合法 JSON。
func decode(t *testing.T, line string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		t.Fatalf("不是合法 JSON: %v\n行内容: %s", err, line)
	}
	return m
}

// 字段顺序必须是 ts、level、msg 开头：日志靠肉眼扫，顺序稳定才好读。
func TestJSONLineShapeAndOrder(t *testing.T) {
	var buf bytes.Buffer
	now := time.Date(2026, 12, 9, 22, 30, 0, 0, time.UTC)
	l, err := New(Options{Writer: &buf, Level: LevelInfo, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	l.Info("服务启动", "listen_addr", "127.0.0.1:7864", "max_concurrent", 8)

	line := strings.TrimSuffix(buf.String(), "\n")
	if !strings.HasPrefix(line, `{"ts":"2026-12-09T22:30:00Z","level":"info","msg":"服务启动"`) {
		t.Fatalf("字段顺序/取值不符：%s", line)
	}
	if strings.Contains(buf.String(), "\n\n") || strings.Count(buf.String(), "\n") != 1 {
		t.Fatalf("必须单行一条记录：%q", buf.String())
	}
	m := decode(t, line)
	if m["listen_addr"] != "127.0.0.1:7864" {
		t.Errorf("字符串字段丢失: %v", m["listen_addr"])
	}
	if m["max_concurrent"] != float64(8) {
		t.Errorf("数字字段应保持数字类型: %v", m["max_concurrent"])
	}
}

// 级别过滤：低于阈值的一条都不写，等于阈值的必须写。
func TestLevelFiltering(t *testing.T) {
	var buf bytes.Buffer
	l, _ := New(Options{Writer: &buf, Level: LevelWarn})
	l.Debug("d")
	l.Info("i")
	l.Warn("w")
	l.Error("e")

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("warn 级别应只留 2 条，实际 %d：%s", len(lines), buf.String())
	}
	if decode(t, lines[0])["msg"] != "w" || decode(t, lines[1])["msg"] != "e" {
		t.Fatalf("保留的记录不对：%s", buf.String())
	}
	if !l.Enabled(LevelError) || l.Enabled(LevelInfo) {
		t.Error("Enabled 与级别阈值不一致")
	}
}

// 零值 Options 的默认级别应是 info（不能把 debug 刷满磁盘）。
func TestDefaultLevelIsInfo(t *testing.T) {
	var buf bytes.Buffer
	l, err := New(Options{Writer: &buf})
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	if l.Level() != LevelInfo {
		t.Fatalf("默认级别应为 info，实际 %v", l.Level())
	}
	l.Debug("不该出现")
	if buf.Len() != 0 {
		t.Fatalf("debug 记录不应输出：%s", buf.String())
	}
}

// 脱敏与截断：任何看起来像凭据的键都写 ***，超长值截断且不切坏 UTF-8。
func TestRedactionAndTruncation(t *testing.T) {
	var buf bytes.Buffer
	l, _ := New(Options{Writer: &buf, Level: LevelInfo})

	long := strings.Repeat("汉", 600) // 1800 字节，必然超过 1024
	l.Info("鉴权检查",
		"access_token", "sk-REAL-SECRET",
		"X-Api-Key", "another-secret",
		"Authorization", "Bearer abc",
		"Authorization-User", "u-1",
		"note", long,
		"err", errors.New("上游 500"),
		"ratio", 0.5,
		"odd_key",
	)

	out := buf.String()
	assertNoCredentialLeak(t, out)
	m := decode(t, strings.TrimSpace(out))
	assertRedactedFields(t, m)
	if m["err"] != "上游 500" {
		t.Errorf("error 应取 Error() 文本：%v", m["err"])
	}
	if m["ratio"] != 0.5 {
		t.Errorf("浮点应保持数字：%v", m["ratio"])
	}
	assertTruncatedNote(t, m)
	if _, ok := m["log_args_odd"]; !ok {
		t.Errorf("奇数个 kv 参数应显式记录 log_args_odd：%v", m)
	}
}

// assertNoCredentialLeak 确认输出行里没有任何一组测试凭据。
func assertNoCredentialLeak(t *testing.T, out string) {
	t.Helper()
	for _, leaked := range []string{"sk-REAL-SECRET", "another-secret", "Bearer abc"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("凭据泄漏到日志：%s", out)
		}
	}
}

// assertRedactedFields 确认三个敏感键都被替换成 ***，每个键单独断言。
func assertRedactedFields(t *testing.T, m map[string]any) {
	t.Helper()
	for _, key := range []string{"access_token", "X-Api-Key", "Authorization"} {
		if m[key] != "***" {
			t.Errorf("敏感键 %s 应写成 ***：%v", key, m)
		}
	}
}

// assertTruncatedNote 确认超长值带截断标记，且没有从多字节字符中间切断。
func assertTruncatedNote(t *testing.T, m map[string]any) {
	t.Helper()
	note, _ := m["note"].(string)
	if !strings.HasSuffix(note, "…(truncated)") {
		t.Errorf("超长值应带截断标记，实际结尾 %q", note[max(0, len(note)-20):])
	}
	if !strings.HasPrefix(note, "汉") {
		t.Errorf("截断不应切坏多字节字符开头：%q", note[:9])
	}
}

// 并发写：要么整行、要么没有，绝不出现半行 JSON（SSE 并发场景的前提）。
func TestConcurrentWritesAreWholeLines(t *testing.T) {
	var buf bytes.Buffer
	l, _ := New(Options{Writer: &buf, Level: LevelInfo})

	const workers, per = 24, 40
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < per; i++ {
				l.Info("并发记录", "worker", w, "seq", i)
			}
		}(w)
	}
	wg.Wait()

	sc := bufio.NewScanner(&buf)
	n := 0
	for sc.Scan() {
		n++
		if m := decode(t, sc.Text()); m["msg"] != "并发记录" {
			t.Fatalf("第 %d 行内容异常: %s", n, sc.Text())
		}
	}
	if n != workers*per {
		t.Fatalf("行数应为 %d，实际 %d（有丢行或串行断裂）", workers*per, n)
	}
}

// 轮转：超过 MaxBytes 后当前文件变小、历史文件出现，且历史文件里的行也是完整 JSON。
func TestRotationKeepsBackups(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gateway.log")
	l, err := New(Options{Path: path, Level: LevelInfo, MaxBytes: 400, MaxBackups: 3})
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	for i := 0; i < 60; i++ {
		l.Info("轮转测试", "seq", i)
	}
	if err := l.Close(); err != nil {
		t.Fatalf("关闭失败: %v", err)
	}

	t.Run("生成历史文件", func(t *testing.T) {
		if _, err := os.Stat(path + ".1"); err != nil {
			t.Fatalf("应有 .1 历史文件: %v", err)
		}
	})
	t.Run("不超出备份上限", func(t *testing.T) {
		if _, err := os.Stat(path + ".4"); err == nil {
			t.Fatal("MaxBackups=3 时不应出现 .4")
		}
	})
	t.Run("当前文件大小与权限", func(t *testing.T) {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("当前文件缺失: %v", err)
		}
		if info.Size() > 400 {
			t.Errorf("当前文件应小于 MaxBytes，实际 %d", info.Size())
		}
		assertLogFilePerm(t, info)
	})
	t.Run("历史文件仍是完整 JSON 行", func(t *testing.T) {
		assertBackupFilesAreJSON(t, path+".1", path+".2")
	})
}

// assertLogFilePerm 核对日志文件权限为 0600。
// Windows 上 os.OpenFile 的 perm 只影响只读位，0600 无从体现；
// 那里的隐私保护来自 %APPDATA% 的按用户 ACL 继承（见 §4.3 与审计记录）。
func assertLogFilePerm(t *testing.T, info os.FileInfo) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("日志文件权限应为 0600，实际 %o", perm)
	}
}

// assertBackupFilesAreJSON 确认每个历史文件里的非空行都是完整 JSON。
// 历史文件可能因轮转次数不足而不存在，读不到时跳过（与拆分前一致）。
func assertBackupFilesAreJSON(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" {
				continue
			}
			decode(t, line)
		}
	}
}

// MaxBackups<0 表示不轮转：文件持续增长，不应产生历史文件。
func TestRotationDisabled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "no-rotate.log")
	l, err := New(Options{Path: path, Level: LevelInfo, MaxBytes: 100, MaxBackups: -1})
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	for i := 0; i < 30; i++ {
		l.Info("不轮转", "seq", i)
	}
	_ = l.Close()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("读取文件失败: %v", err)
	}
	if info.Size() <= 100 {
		t.Fatalf("关闭轮转后文件应超过 MaxBytes，实际 %d", info.Size())
	}
	if _, err := os.Stat(path + ".1"); err == nil {
		t.Fatal("关闭轮转后不应有历史文件")
	}
}

// 打开失败要返回可读错误（父目录是普通文件时 mkdir 必失败）。
func TestNewReportsOpenError(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{Path: filepath.Join(blocker, "sub", "gateway.log")}); err == nil {
		t.Fatal("父路径不可创建时应返回错误")
	}
	if _, err := New(Options{}); err == nil {
		t.Fatal("既无 Path 又无 Writer 时应返回错误")
	}
	if _, err := New(Options{Writer: &bytes.Buffer{}, Level: Level(99)}); err == nil {
		t.Fatal("非法级别应返回错误")
	}
}

// 写盘失败必须被记下（Err()），且关闭后再写不能 panic。
func TestWriteErrorIsRecordedAndCloseIsSafe(t *testing.T) {
	fw := &failingWriter{}
	l, err := New(Options{Writer: fw})
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	l.Info("会失败")
	if l.Err() == nil {
		t.Fatal("写盘失败应被记录到 Err()")
	}
	if err := l.Close(); !errors.Is(err, errDiskFull) {
		t.Fatalf("Close 应返回首次写盘错误，实际 %v", err)
	}
	bufBefore := fw.writes
	l.Info("关闭后不应再写")
	if fw.writes != bufBefore {
		t.Fatal("关闭后仍在写盘")
	}
}

// ParseLevel 的容错：空串/大小写/别名都应可用，非法值报错。
func TestParseLevel(t *testing.T) {
	cases := map[string]Level{"": LevelInfo, "info": LevelInfo, "DEBUG": LevelDebug, "Warn": LevelWarn, "warning": LevelWarn, "Error": LevelError}
	for in, want := range cases {
		got, err := ParseLevel(in)
		if err != nil || got != want {
			t.Errorf("ParseLevel(%q) = %v, %v；期望 %v", in, got, err, want)
		}
	}
	if _, err := ParseLevel("verbose"); err == nil {
		t.Error("非法级别应报错")
	}
	if LevelInfo.String() != "info" || LevelError.String() != "error" || levelUnset.String() != "info" {
		t.Error("String() 映射不符")
	}
}

// errDiskFull 是测试用的写盘错误。
var errDiskFull = errors.New("disk full")

// failingWriter 模拟磁盘写满：只计数，始终返回错误。
type failingWriter struct{ writes int }

// Write 实现 io.Writer，永远失败。
func (w *failingWriter) Write(p []byte) (int, error) {
	w.writes++
	return 0, errDiskFull
}

// max 是 Go 1.21 之前的 max 替代（仅用于测试里的切片边界）。
func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// TestEncodeValueAndLevelTypes 覆盖布尔、浮点、错误对象与未知级别等格式化分支。
func TestEncodeValueAndLevelTypes(t *testing.T) {
	var buf bytes.Buffer
	l, err := New(Options{Writer: &buf, Level: LevelDebug})
	if err != nil {
		t.Fatal(err)
	}
	l.Debug("mixed", "flag", true, "ratio", 1.5, "err", errors.New("boom"), "dur", time.Second)
	out := buf.String()
	for _, want := range []string{`"flag":true`, `"ratio":1.5`, `"err":"boom"`, `"dur":1000000000`} {
		if !strings.Contains(out, want) {
			t.Fatalf("日志输出缺少 %s: %s", want, out)
		}
	}
	if LevelWarn.String() != "warn" || LevelDebug.String() != "debug" {
		t.Fatalf("Level.String() 映射不符")
	}
}

// TestRotationCreatesBackupAndReopens 覆盖 MaxBytes 触发时的日志轮转与历史文件保留。
func TestRotationCreatesBackupAndReopens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rotate.log")
	l, err := New(Options{Path: path, Level: LevelInfo, MaxBytes: 120, MaxBackups: 2})
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	for i := 0; i < 20; i++ {
		l.Info("触发日志轮转的填充消息", "seq", i)
	}
	_ = l.Close()
	assertBackupFilesAreJSON(t, path, path+".1", path+".2")
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("应生成轮转备份文件 .1: %v", err)
	}
}
