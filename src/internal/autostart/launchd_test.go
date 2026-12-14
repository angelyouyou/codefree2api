// launchd_test.go 在 Windows/Linux 上验证 macOS 自启的全部逻辑分支。
//
// 这个文件本身不带构建标签是刻意的：它的存在就是为了证明
// "macOS 自启不需要 Mac 也能测"——真机只差 launchctl 认不认那份 plist。
package autostart

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// recorder 记录被调用过的命令，并可按需让某条命令失败。
type recorder struct {
	calls  [][]string
	failOn string
}

// run 记录一次外部命令调用并返回预设结果。
func (r *recorder) run(name string, args ...string) error {
	r.calls = append(r.calls, append([]string{name}, args...))
	if r.failOn != "" && len(args) > 0 && args[0] == r.failOn {
		return errors.New("模拟失败")
	}
	return nil
}

// joined 把已记录的命令拼成一行，便于断言顺序与参数。
func (r *recorder) joined() string {
	parts := make([]string, 0, len(r.calls))
	for _, c := range r.calls {
		parts = append(parts, strings.Join(c, " "))
	}
	return strings.Join(parts, " | ")
}

// TestInstall_WritesPlistAndLoads 覆盖开启自启的正常路径。
func TestInstall_WritesPlistAndLoads(t *testing.T) {
	home := t.TempDir()
	rec := &recorder{}
	path, err := Install(home, "/usr/local/bin/codefree2api-server", "/Users/u/Library/Application Support/codefree2api", rec.run)
	if err != nil {
		t.Fatalf("Install 失败：%v", err)
	}
	if want := PListPath(home); path != want {
		t.Fatalf("返回路径 = %q，期望 %q", path, want)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 plist 失败：%v", err)
	}
	body := string(raw)
	for _, want := range []string{
		"<string>" + Label + "</string>",
		"<string>/usr/local/bin/codefree2api-server</string>",
		"<key>RunAtLoad</key>",
		"launchd.out.log",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("plist 缺少 %q；实际内容：\n%s", want, body)
		}
	}
	// 顺序必须是先 unload 后 load -w：反过来在"已注册"时会直接失败。
	want := "launchctl unload " + path + " | launchctl load -w " + path
	if got := rec.joined(); got != want {
		t.Fatalf("命令序列 = %q，期望 %q", got, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat 失败：%v", err)
	}
	// 权限位只在 Unix 上有意义：Windows 的 os.WriteFile 不落 0644，Stat 恒定报 0666。
	// 这条断言是为了防"改成 0666/0777"的回归，所以在 mac/Linux CI 上必须生效。
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o644 {
			t.Errorf("plist 权限 = %o，期望 644", perm)
		}
	}
}

// TestInstall_LoadFailureKeepsPlist 覆盖"写成功但加载失败"：必须报错并带上路径。
func TestInstall_LoadFailureKeepsPlist(t *testing.T) {
	home := t.TempDir()
	rec := &recorder{failOn: "load"}
	path, err := Install(home, "/opt/codefree2api-server", "/tmp/data", rec.run)
	if err == nil {
		t.Fatal("launchctl load 失败时必须返回错误，否则用户以为已开启")
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("错误信息应包含 plist 路径 %q，实际：%v", path, err)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Errorf("加载失败时 plist 应保留（便于排查），实际：%v", statErr)
	}
}

// TestInstall_RejectsIncompleteSpec 覆盖参数校验：缺路径时不该写出半份配置。
func TestInstall_RejectsIncompleteSpec(t *testing.T) {
	rec := &recorder{}
	if _, err := Install(t.TempDir(), "", "/tmp/data", rec.run); err == nil {
		t.Fatal("缺少程序路径时应报错")
	}
	if len(rec.calls) != 0 {
		t.Errorf("参数非法时不该调用 launchctl，实际：%v", rec.calls)
	}
}

// TestInstall_NilRunner 覆盖没注入执行器的情况（编程错误，必须显式报错）。
func TestInstall_NilRunner(t *testing.T) {
	if _, err := Install(t.TempDir(), "/bin/x", "/tmp/data", nil); err == nil {
		t.Fatal("run 为 nil 时应报错")
	}
}

// TestRemove_DeletesPlist 覆盖关闭自启：先 unload 再删文件，最后兜底 remove。
func TestRemove_DeletesPlist(t *testing.T) {
	home := t.TempDir()
	rec := &recorder{}
	if _, err := Install(home, "/bin/codefree2api-server", "/tmp/data", rec.run); err != nil {
		t.Fatalf("准备失败：%v", err)
	}
	rec.calls = nil
	if err := Remove(home, rec.run); err != nil {
		t.Fatalf("Remove 失败：%v", err)
	}
	if _, err := os.Stat(PListPath(home)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("plist 应已删除，Stat 结果：%v", err)
	}
	want := "launchctl unload " + PListPath(home) + " | launchctl remove " + Label
	if got := rec.joined(); got != want {
		t.Fatalf("命令序列 = %q，期望 %q", got, want)
	}
}

// TestRemove_IdempotentWhenAbsent 覆盖"关一个本来没开的自启"：不报错，也不乱删。
func TestRemove_IdempotentWhenAbsent(t *testing.T) {
	home := t.TempDir()
	rec := &recorder{}
	if err := Remove(home, rec.run); err != nil {
		t.Fatalf("plist 不存在时 Remove 不应报错：%v", err)
	}
	// 只应有一条兜底 remove，不该出现 unload（没有文件可卸）。
	if got := rec.joined(); got != "launchctl remove "+Label {
		t.Fatalf("命令序列 = %q，期望只做兜底 remove", got)
	}
}

// TestEnabled_RequiresFileAndLaunched 覆盖状态判定：文件 + launchd 双重确认。
func TestEnabled_RequiresFileAndLaunched(t *testing.T) {
	home := t.TempDir()
	rec := &recorder{}
	if Enabled(home, rec.run) {
		t.Fatal("没有 plist 时不应判定为已开启")
	}

	if _, err := Install(home, "/bin/codefree2api-server", "/tmp/data", rec.run); err != nil {
		t.Fatalf("准备失败：%v", err)
	}
	if !Enabled(home, rec.run) {
		t.Fatal("plist 存在且 launchctl list 成功时应判定为已开启")
	}
	if got := rec.calls[len(rec.calls)-1]; strings.Join(got, " ") != "launchctl list "+Label {
		t.Fatalf("最后一次调用应为 launchctl list %s，实际：%v", Label, got)
	}

	// launchctl 不认识它（例如上次 load 没成功）：不算开启。
	if Enabled(home, (&recorder{failOn: "list"}).run) {
		t.Fatal("launchctl list 失败时应判定为未开启")
	}

	// 文件被手工删掉：不算开启，且不该去问 launchctl。
	if err := os.Remove(PListPath(home)); err != nil {
		t.Fatalf("删除失败：%v", err)
	}
	silent := &recorder{}
	if Enabled(home, silent.run) {
		t.Fatal("plist 不存在时应判定为未开启")
	}
	if len(silent.calls) != 0 {
		t.Errorf("plist 不存在时不该调用 launchctl，实际：%v", silent.calls)
	}
}

// TestAgentDir 覆盖路径拼装（LaunchAgents 是约定位置，写错了就等于没生效）。
func TestAgentDir(t *testing.T) {
	if got, want := AgentDir("/Users/u"), filepath.Join("/Users/u", "Library", "LaunchAgents"); got != want {
		t.Fatalf("AgentDir = %q，期望 %q", got, want)
	}
	if got, want := PListPath("/Users/u"), filepath.Join("/Users/u", "Library", "LaunchAgents", "com.codefree2api.agent.plist"); got != want {
		t.Fatalf("PListPath = %q，期望 %q", got, want)
	}
}

// TestInstallRemoveValidationErrors 覆盖空参数校验及禁用缺失 plist 的幂等性。
func TestInstallRemoveValidationErrors(t *testing.T) {
	if _, err := Install("", "/bin/app", "/tmp", nil); err == nil {
		t.Fatal("空 home 应报错")
	}
	if _, err := Install(t.TempDir(), "", "/tmp", nil); err == nil {
		t.Fatal("空 program 应报错")
	}
	if err := Remove(t.TempDir(), nil); err != nil {
		t.Fatalf("Remove 缺失 plist 应幂等成功: %v", err)
	}
}
