// instance_notice_test.go 守住"桌面形态重复启动要弹提示，命令行形态只打印"这条行为契约。
//
// 背景：用户先起了一个无桌面外壳的实例（命令行构建），再双击 .app/.exe 时被单实例锁
// 拒绝，页面还能打开但菜单栏/托盘图标不见。.app/GUI 版没有控制台可看，所以桌面形态
// 必须弹提示说明原因；CLI 形态保持静默退出 0，避免测试与脚本被打断。

package bootstrap

import (
	"bytes"
	"strings"
	"testing"

	"codefree2api/internal/config"
	"codefree2api/internal/logging"
)

// captureNotice 临时替换桌面提示钩子并记录最近一次弹窗内容。
func captureNotice(t *testing.T) *[]string {
	t.Helper()
	original := notifyAlreadyRunning
	var got []string
	notifyAlreadyRunning = func(title, message string) { got = append(got, title, message) }
	t.Cleanup(func() { notifyAlreadyRunning = original })
	return &got
}

// useDesktopShape 在测试里切换桌面形态开关；用例结束恢复。
func useDesktopShape(t *testing.T, enabled bool) {
	t.Helper()
	prev := desktopShellEnabled
	desktopShellEnabled = enabled
	t.Cleanup(func() { desktopShellEnabled = prev })
}

// acquireTestLock 用假锁占住一个实例，再尝试第二次获取并返回其退出码与 stdout。
func acquireTestLock(t *testing.T, desktop bool) (code int, stdout string) {
	t.Helper()
	useFakeSingleton(t)
	useDesktopShape(t, desktop)
	lg, err := logging.New(logging.Options{Writer: &bytes.Buffer{}})
	if err != nil {
		t.Fatalf("构造日志器失败：%v", err)
	}
	cfg := &config.Config{DataDir: t.TempDir(), ListenAddr: "127.0.0.1:7864"}
	release, done, code := acquireInstanceLock(cfg, &bytes.Buffer{}, &bytes.Buffer{}, lg)
	if done {
		t.Fatalf("第一个实例不应被拒绝，code=%d", code)
	}
	t.Cleanup(release)

	var out, errOut bytes.Buffer
	_, done, code = acquireInstanceLock(cfg, &out, &errOut, lg)
	if !done {
		t.Fatal("第二个实例应被拒绝")
	}
	return code, out.String()
}

// 桌面形态重复启动：退出码仍为 0，但要弹出提示，且文案解释菜单栏/托盘图标缺失的原因。
func TestAlreadyRunningDesktopShowsNotice(t *testing.T) {
	got := captureNotice(t)
	code, stdout := acquireTestLock(t, true)
	if code != exitOK {
		t.Fatalf("重复启动退出码 = %d，期望 %d", code, exitOK)
	}
	if !strings.Contains(stdout, "已有实例在运行") {
		t.Fatalf("stdout 应包含已有实例提示：%q", stdout)
	}
	if len(*got) != 2 {
		t.Fatalf("桌面形态应弹提示框，实际调用 %d 次", len(*got)/2)
	}
	if !strings.Contains((*got)[0], "已在运行") {
		t.Errorf("提示标题缺少关键词：%q", (*got)[0])
	}
	message := (*got)[1]
	for _, want := range []string{"已有实例正在运行", "菜单栏/托盘没有图标", "结束该进程", "http://127.0.0.1:7864/console/"} {
		if !strings.Contains(message, want) {
			t.Errorf("提示文案缺少 %q：\n%s", want, message)
		}
	}
}

// 命令行形态重复启动：不弹窗（保持可脚本化、不污染测试环境）。
func TestAlreadyRunningCLINoNotice(t *testing.T) {
	got := captureNotice(t)
	code, stdout := acquireTestLock(t, false)
	if code != exitOK {
		t.Fatalf("重复启动退出码 = %d，期望 %d", code, exitOK)
	}
	if !strings.Contains(stdout, "已有实例在运行") {
		t.Fatalf("stdout 应包含已有实例提示：%q", stdout)
	}
	if len(*got) != 0 {
		t.Fatalf("命令行形态不应弹提示框：%v", *got)
	}
}
