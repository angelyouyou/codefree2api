// desktop_shell_open_windows_test.go 验证"点了'打开控制台'/'打开数据目录'之后，
// 送到 Shell 的目标字符串到底对不对"。
//
// 为什么需要它：这两个动作过去只有三种证据——菜单项读回一致、动作在派发表里、
// 控制台 URL 自己可访问。三者都不回答"点下去送出去的是什么"。真实调用 ShellExecuteW
// 会弹出浏览器/资源管理器，打断正在用机器的人，也不能进 CI。所以把出口做成可替换的
// `openTarget`，测试替换成记账函数，断言目标字符串逐字正确。
//
// 覆盖边界：这里证明"目标拼得对、dispatch 真的会调它"，证明不了"窗口真的到前台"——
// 后者留在《设计文档》§9.6 人工清单第 4、5 条。
//
//go:build desktop && windows

package desktopapp

import (
	"path/filepath"
	"testing"

	"codefree2api/internal/desktop"
)

// recordOpen 把 openTarget 换成记账函数，返回收集到的目标切片；用例结束时恢复。
func recordOpen(t *testing.T) *[]string {
	t.Helper()
	original := openTarget
	var got []string
	openTarget = func(target string) { got = append(got, target) }
	t.Cleanup(func() { openTarget = original })
	return &got
}

// testTray 造一个只填了"打开"类动作所需的托盘实例。
func testTray(dataDir string, actions map[uintptr]string) *windowsTray {
	return &windowsTray{
		cfg: desktopConfig{
			ConsoleURL: "http://127.0.0.1:7864/console/",
			DataDir:    dataDir,
			LogPath:    filepath.Join(dataDir, "日志 文件 with space.log"),
			AuthStatus: "test",
			Version:    version,
		},
		auth:    "test",
		actions: actions,
	}
}

// TestDispatchOpenActions_SendExactTargets 断言：命令 ID 派发到"打开控制台"、
// "打开数据目录"、"打开日志"时，送到 Shell 的正是配置里的 URL、数据目录与日志文件
// （含空格与中文也原样传递）。
func TestDispatchOpenActions_SendExactTargets(t *testing.T) {
	got := recordOpen(t)
	dataDir := filepath.Join(t.TempDir(), "数据 目录 with space")
	tray := testTray(dataDir, map[uintptr]string{
		1: desktop.ActionOpenConsole,
		2: desktop.ActionPortSettings,
		3: desktop.ActionOpenDataDir,
		4: desktop.ActionOpenLog,
	})
	tray.dispatch(1)
	tray.dispatch(2)
	tray.dispatch(3)
	tray.dispatch(4)

	if len(*got) != 4 {
		t.Fatalf("期望 4 次 Shell 调用，实际 %d 次：%v", len(*got), *got)
	}
	if (*got)[0] != tray.cfg.ConsoleURL {
		t.Errorf("控制台目标错误：%q ≠ %q", (*got)[0], tray.cfg.ConsoleURL)
	}
	// 「系统设置…」必须直达设置页：只开首页会让用户自己找导航，菜单的快捷意义就没了。
	if want := tray.cfg.ConsoleURL + "#settings"; (*got)[1] != want {
		t.Errorf("系统设置目标错误：%q ≠ %q", (*got)[1], want)
	}
	if (*got)[2] != dataDir {
		t.Errorf("数据目录目标错误：%q ≠ %q", (*got)[2], dataDir)
	}
	// 「打开日志」打开的是**文件本身**（与原版托盘一致），不是再用资源管理器定位一次。
	if (*got)[3] != tray.cfg.LogPath {
		t.Errorf("日志目标错误：%q ≠ %q", (*got)[3], tray.cfg.LogPath)
	}
}

// TestDispatchNonOpenActions_DoNotOpenShell 是负向对照：不认识的命令 ID，以及
// "授权状态"这种只显示、不该触发任何打开动作的项，都不能调用 Shell。
//
// 这里**故意不投**"开机自启"：它会真的去写用户"启动"文件夹里的脚本，属于有副作用的
// 动作，不能放进单测（冒烟脚本里那条投递实验负责它，并在结束时恢复原状）。
func TestDispatchNonOpenActions_DoNotOpenShell(t *testing.T) {
	got := recordOpen(t)
	tray := testTray(t.TempDir(), map[uintptr]string{
		3: desktop.IDStatus,
	})
	tray.dispatch(3)  // 授权状态：只显示，不该打开任何东西
	tray.dispatch(99) // 不存在的命令 ID
	if len(*got) != 0 {
		t.Errorf("不该有 Shell 调用，实际 %d 次：%v", len(*got), *got)
	}
}
