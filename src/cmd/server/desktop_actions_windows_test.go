// desktop_actions_windows_test.go 守住 initActions 的契约：不弹菜单也能拿到命令表，
// 且编号与真正构造 HMENU 时完全一致。
//
// 覆盖边界要说清：本用例直接调用 initActions，证明的是"这个函数做的事对"；
// **Run 是否真的调用它**，本用例断不出来（那要跑消息循环），由发布包冒烟里的
// "外部投递 WM_COMMAND" 覆盖——那一条做过负向对照：摘掉 Run 里的本次调用后，
// 它确实报出 4 项失败（自启状态不变、进程不退出、端口不释放、日志无退出行）。
//
//go:build desktop && windows

package main

import (
	"reflect"
	"testing"

	"codefree2api/internal/desktop"
)

// TestInitActions_UC_WIN_01 断言：不弹菜单也能拿到覆盖全部可执行动作（含只读的授权状态行）的命令表，且编号与
// 真正构造 HMENU 时完全一致（两份编号若漂移，投递的命令 ID 就会落到空档上）。
// 注意：这里只压 initActions 本身；"Run 真的调用了它"由冒烟脚本覆盖，见文件头。
func TestInitActions_UC_WIN_01(t *testing.T) {
	cfg := desktopConfig{
		ConsoleURL: "http://127.0.0.1:7864/console/",
		DataDir:    t.TempDir(),
		AuthStatus: "test",
		Version:    version,
	}
	tray := &windowsTray{cfg: cfg, auth: "test", actions: map[uintptr]string{}}
	tray.initActions()

	if len(tray.actions) == 0 {
		t.Fatal("initActions 之后命令表仍为空：外部投递的 WM_COMMAND 会被静默丢弃")
	}
	seen := map[string]bool{}
	for _, action := range tray.actions {
		seen[action] = true
	}
	for _, want := range []string{
		desktop.ActionOpenConsole,
		desktop.ActionOpenDataDir,
		desktop.ActionOpenLog,
		desktop.ActionToggleAutostart,
		desktop.ActionQuit,
	} {
		if !seen[want] {
			t.Errorf("命令表缺少动作 %q（菜单上会有这一项，点了却不会有反应）", want)
		}
	}

	hMenu, fromMenu := buildHMENU(menuFor(cfg, "test", false))
	if hMenu == 0 {
		t.Fatal("buildHMENU 失败，无法比较两份命令表")
	}
	defer func() { _, _, _ = procDestroyMenu.Call(hMenu) }()
	if !reflect.DeepEqual(tray.actions, fromMenu) {
		t.Errorf("两份命令表不一致：初始化 %v，弹菜单 %v", tray.actions, fromMenu)
	}
}
