// desktop_selftest_stub_test.go 守住"没有托盘时自检必须明确说跳过"。
//
// 为什么要专门测这个：`-desktop-selftest` 在没有托盘的构建里如果静默返回 0，
// CI 与打包脚本就会把"根本没测"记成"通过"——这正是 R-12 那类问题的来源。
// 所以这里断言的是退出码 3（跳过）与"handled=true"（确实认领了这个参数）。
//
// 真外壳的自检（Windows 托盘 7 项 / macOS 菜单栏 8 项）需要窗口系统，只能在对应平台真机上跑
// （`scripts/gates/check-package-smoke.py` 会调它，环境不支持时按跳过处理），
// 因此不在带标签的构建里做单元断言——那会让 CI 变成"看机器心情"。
//
//go:build !((desktop && windows) || (desktop && darwin && cgo))

package desktopapp

import (
	"bytes"
	"strings"
	"testing"
)

// TestMaybeRunDesktopSelfTest_StubReportsSkip 验证非 Windows 托盘构建里的自检答复。
func TestMaybeRunDesktopSelfTest_StubReportsSkip(t *testing.T) {
	var out, errOut bytes.Buffer
	handled, code := maybeRunDesktopSelfTest([]string{"-desktop-selftest"}, &out, &errOut, "test")

	if !handled {
		t.Fatal("应认领 -desktop-selftest 参数")
	}
	if code != desktopSelfTestUnsupported {
		t.Fatalf("退出码应为跳过的 %d，实际 %d（静默返回 0 会把「没测」记成「通过」）", desktopSelfTestUnsupported, code)
	}
	// 两个平台都要说清：只说 Windows 会让 macOS 用户以为自己装错了版本。
	for _, want := range []string{"Windows", "macOS"} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("stderr 应说明 %s 需要什么构建，实际：%q", want, errOut.String())
		}
	}
	if !strings.Contains(out.String(), "SELFTEST_JSON:") {
		t.Errorf("stdout 应输出机器可读的 SELFTEST_JSON，实际：%q", out.String())
	}
}

// TestMaybeRunDesktopSelfTest_Ignored 验证不带该参数时不认领（不能吃掉正常启动）。
func TestMaybeRunDesktopSelfTest_Ignored(t *testing.T) {
	var out, errOut bytes.Buffer
	if handled, _ := maybeRunDesktopSelfTest([]string{"-listen-addr", "127.0.0.1:0"}, &out, &errOut, "test"); handled {
		t.Fatal("没有 -desktop-selftest 时不应认领参数")
	}
	if out.Len() != 0 || errOut.Len() != 0 {
		t.Errorf("不应有输出，实际 stdout=%q stderr=%q", out.String(), errOut.String())
	}
}

// TestDesktopModeRequested 覆盖 `-desktop` 的各种写法。
//
// 它决定"没有桌面端的构建要不要提示用户"，写错会静默——正是本轮修掉的
// "自启命令带 -desktop 但参数不存在" 那类问题的邻居。
func TestDesktopModeRequested(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"-desktop"}, true},
		{[]string{"--desktop"}, true},
		{[]string{"-desktop=true"}, true},
		{[]string{"-listen-addr", "127.0.0.1:0"}, false},
		{[]string{"-desktop-selftest"}, false},
		{nil, false},
	}
	for _, tc := range cases {
		if got := desktopModeRequested(tc.args); got != tc.want {
			t.Errorf("desktopModeRequested(%v)=%v，期望 %v", tc.args, got, tc.want)
		}
	}
}
