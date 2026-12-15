// desktop_taskbar_windows_test.go 守住"任务栏重建后图标会自己回来"这条修复的两个前提：
// 广播消息编号确实注册成功，以及没有窗口时重加图标不会把窗口过程搞崩。
//
// 覆盖边界要说清：本用例证明的是"消息编号拿到了、reAddIcon 在无窗口时是空操作"。
// **Explorer 真的重启后图标是否回来**，本用例断不出来（那要杀掉 explorer.exe 再重建任务栏），
// 只能人工验收：任务管理器里结束 explorer.exe → 新任务启动 explorer.exe → 看托盘图标是否复活。
//
//go:build desktop && windows

package desktopapp

import (
	"testing"
)

// TestResolveTaskbarCreatedMessage_TC_WIN_01 断言：RegisterWindowMessageW("TaskbarCreated") 真的返回了
// 非零编号，且重复调用拿到同一个值（注册消息编号是系统分配的，写死常量会错）。
// 若这里拿到 0，任务栏重建的处理分支就是死代码——那正是修复前的状态。
func TestResolveTaskbarCreatedMessage_TC_WIN_01(t *testing.T) {
	first := resolveTaskbarCreatedMessage()
	if first == 0 {
		t.Fatal("RegisterWindowMessageW(\"TaskbarCreated\") 返回 0：任务栏重建后图标不会自动恢复")
	}
	if first < 0xC000 || first > 0xFFFF {
		t.Errorf("注册消息编号越界：0x%X（应在 0xC000–0xFFFF 区段）", first)
	}
	if second := resolveTaskbarCreatedMessage(); second != first {
		t.Errorf("重复调用编号漂移：0x%X ≠ 0x%X", second, first)
	}
}

// TestReAddIcon_NoWindowIsNoop_TC_WIN_01 断言：窗口还没建起来（hwnd==0）时 reAddIcon 直接返回，
// 不调 Shell_NotifyIcon、不 panic。窗口过程可能在 Run 建窗口前收到广播，这条路径必须安全。
func TestReAddIcon_NoWindowIsNoop_TC_WIN_01(t *testing.T) {
	tray := &windowsTray{cfg: desktopConfig{Version: version, AuthStatus: "test"}, auth: "test"}
	tray.reAddIcon() // 不该 panic；没有窗口就没有可登记的对象
}
