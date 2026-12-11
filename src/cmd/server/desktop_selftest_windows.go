// desktop_selftest_windows.go 是 Windows 托盘的自检（`-desktop-selftest`）。
//
// 为什么需要它："托盘起来了"和"图标真的在通知区域里"是两件事。Run() 里 NIM_ADD 返回成功
// 只说明 Shell **接受了请求**，用户能不能看见、右键有没有菜单，过去只能靠人盯屏幕。
// 这里用 Win32 自己的查询接口，把它变成可判定的事实：
//
//  1. `Shell_NotifyIconGetRect`：只有 Shell 侧真的存在这个图标，它才返回 S_OK 并给出屏幕坐标；
//  2. `GetMenuItemCount` / `GetMenuStringW` / `GetMenuState`：把**真的 HMENU** 一条条读回来，
//     与 `desktop.BuildMenu` 的期望逐项比对（顺序、文案、置灰、勾选、分隔符）；
//  3. NIM_DELETE 之后再查一次必须查不到——负向对照，证明第 1 步不是"永远成功"；
//  4. 命令表在**菜单弹出之前**就已就绪（否则外部投递的 WM_COMMAND 会静默丢失）。
//
// 仍然不覆盖（留在《设计文档》§9.6 人工清单里，不许用本自检顶替）：
// 图标画得对不对、TrackPopupMenu 弹出来的观感、点"打开控制台"后浏览器是否真的到了前台、
// 以及注销重登后自启是否真触发。
//
//go:build desktop && windows

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"codefree2api/internal/desktop"
)

// notifyIconIdentifier 对应 NOTIFYICONIDENTIFIER（字段顺序与对齐必须与 Win32 一致）。
type notifyIconIdentifier struct {
	cbSize uint32
	hWnd   uintptr
	uID    uint32
	guid   [16]byte
}

// iconRect 对应 Win32 RECT（屏幕坐标）。
type iconRect struct {
	left, top, right, bottom int32
}

// selfTestCheck 是一条自检结果，既打印给人看，也汇成 JSON 给脚本解析。
type selfTestCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// runDesktopSelfTest 跑完自检并返回退出码；不会启动 HTTP 服务。
func runDesktopSelfTest(stdout, stderr io.Writer) int {
	// 窗口必须在同一个线程上创建与销毁，否则 DestroyWindow 会失败并泄漏窗口类。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var checks []selfTestCheck
	record := func(name string, ok bool, detail string) bool {
		checks = append(checks, selfTestCheck{Name: name, OK: ok, Detail: detail})
		mark := "OK  "
		if !ok {
			mark = "FAIL"
		}
		line := "  " + mark + " " + name
		if detail != "" {
			line += "  [" + detail + "]"
		}
		fmt.Fprintln(stdout, line)
		return ok
	}

	t := &windowsTray{
		cfg: desktopConfig{
			ConsoleURL: "http://127.0.0.1:7864/console/",
			DataDir:    os.TempDir(),
			AuthStatus: "selftest",
			Version:    version,
		},
		auth:    "selftest",
		actions: map[uintptr]string{},
	}

	// 先建窗口：没有窗口站（服务/Session 0）时这里就会失败，属于"环境不具备"。
	if err := t.createWindow(); err != nil {
		fmt.Fprintf(stderr, "自检跳过：无法创建窗口（%v）——当前进程没有可用的窗口站（例如以服务或 Session 0 运行）。\n", err)
		return desktopSelfTestUnsupported
	}
	defer func() { _, _, _ = procDestroyWindow.Call(t.hwnd) }()

	if err := t.addIcon(); err != nil {
		fmt.Fprintf(stderr, "自检跳过：无法添加托盘图标（%v）——当前会话没有通知区域。\n", err)
		return desktopSelfTestUnsupported
	}

	// 1) 图标是否真的进了通知区域。Shell 可能异步处理 NIM_ADD，给它一点时间。
	rect, found := waitIconRect(t.hwnd, true, 2*time.Second)
	record("托盘图标已在通知区域注册（Shell_NotifyIconGetRect）", found, rectDetail(rect, found))

	// 2) 用的是自带图标，而不是加载失败后悄悄退回的系统默认图标。
	//    能查出来是因为 LoadImageW 成功拿到的句柄与系统默认图标（共享句柄）不同。
	icon := t.iconHandle()
	defaultIcon, _, _ := procLoadIcon.Call(0, uintptr(idiApplication))
	record("托盘用的是自带 .ico（非系统默认图标）", icon != 0 && icon != defaultIcon,
		fmt.Sprintf("hIcon=%#x，默认=%#x", icon, defaultIcon))

	// 3) 悬停提示不能超过 szTip 的 128 个 UTF-16 单元（含结尾 0），超了会被静默截断。
	tip := t.tipText()
	tipUnits := len(syscall.StringToUTF16(tip))
	record("悬停提示未超出 128 个 UTF-16 单元", tipUnits <= 128, fmt.Sprintf("%d/128：%s", tipUnits, tip))

	// 4) 菜单：读回真的 HMENU，与菜单模型逐项比对。
	menu := menuFor(t.cfg, "selftest", false)
	hMenu, actions := buildHMENU(menu)
	if !record("CreatePopupMenu + AppendMenu 成功", hMenu != 0, fmt.Sprintf("%d 项", len(menu.Items))) {
		return finishSelfTest(stdout, checks)
	}
	defer func() { _, _, _ = procDestroyMenu.Call(hMenu) }()

	count, _, _ := procGetMenuItemCount.Call(hMenu)
	record("菜单项数与模型一致", int(int32(count)) == len(menu.Items), fmt.Sprintf("Win32=%d，模型=%d", int32(count), len(menu.Items)))

	if int(int32(count)) == len(menu.Items) {
		var mismatches []string
		for pos, item := range menu.Items {
			text, state := readMenuItem(hMenu, pos)
			if item.Separator {
				if state&mfSeparator == 0 {
					mismatches = append(mismatches, fmt.Sprintf("#%d 应为分隔符，实际是 %q", pos, text))
				}
				continue
			}
			if text != item.Label {
				mismatches = append(mismatches, fmt.Sprintf("#%d 文案 %q≠%q", pos, text, item.Label))
			}
			if got, want := state&mfGrayed != 0, item.Disabled; got != want {
				mismatches = append(mismatches, fmt.Sprintf("#%d 置灰 %v≠%v", pos, got, want))
			}
			if got, want := state&mfChecked != 0, item.Checked; got != want {
				mismatches = append(mismatches, fmt.Sprintf("#%d 勾选 %v≠%v", pos, got, want))
			}
		}
		detail := "顺序/文案/置灰/勾选/分隔符全一致"
		if len(mismatches) > 0 {
			detail = fmt.Sprintf("%d 处不一致：%v", len(mismatches), mismatches)
		}
		record("菜单每一项的文案与状态与模型一致", len(mismatches) == 0, detail)
	}

	// 5) 命令 ID → 动作 的派发表必须覆盖所有可执行动作，否则点了没反应（且不会报错）。
	//    这里**从菜单模型推导**期望集合，而不是手抄一份动作名：手抄会在加菜单项时漏掉
	//    （v1.21 加「打开日志」时就差点写成"四个动作"的假通过）。只读项（授权状态）也要求
	//    在表里——它虽不可点，但编号仍必须对齐，否则后面所有项的编号会整体错位。
	want := map[string]bool{}
	for _, item := range menu.Items {
		if item.Separator || item.ID == "" {
			continue
		}
		want[item.ID] = false
	}
	for _, id := range actions {
		if _, ok := want[id]; ok {
			want[id] = true
		}
	}
	var missing []string
	for action, hit := range want {
		if !hit {
			missing = append(missing, action)
		}
	}
	record(fmt.Sprintf("%d 个菜单动作都映射到了命令 ID（含只读项）", len(want)), len(missing) == 0, fmt.Sprintf("缺少：%v", missing))

	// 6) 命令表必须在弹菜单之前就绪：真实点击一定先弹菜单，但外部投递的 WM_COMMAND
	//    （自动化验收、辅助工具）不应该依赖这个顺序。这里用一个全新实例模拟"从未弹过菜单"。
	fresh := &windowsTray{
		cfg: desktopConfig{
			ConsoleURL: "http://127.0.0.1:7864/console/",
			DataDir:    os.TempDir(),
			AuthStatus: "selftest",
			Version:    version,
		},
		auth:    "selftest",
		actions: map[uintptr]string{},
	}
	fresh.initActions()
	same := reflect.DeepEqual(fresh.actions, actions)
	record("命令表在菜单弹出前就已就绪，且与弹菜单时那份完全一致", same,
		fmt.Sprintf("初始化 %d 条，弹菜单 %d 条", len(fresh.actions), len(actions)))

	// 7) 负向对照：移除之后必须查不到。否则第 1 步的"找到"可能只是接口恒真。
	t.removeIcon()
	_, stillThere := waitIconRect(t.hwnd, false, 2*time.Second)
	record("NIM_DELETE 之后 Shell 侧已查不到该图标（负向对照）", !stillThere, "")

	fmt.Fprintf(stderr, "说明：本自检证明图标被 Shell 注册、菜单结构与派发表正确；"+
		"图标外观、菜单弹出手感、点击后浏览器是否到前台，仍需人工验收（设计文档 §9.6）。\n")
	return finishSelfTest(stdout, checks)
}

// finishSelfTest 汇总结果、打印机器可解析的一行 JSON，并给出退出码。
func finishSelfTest(stdout io.Writer, checks []selfTestCheck) int {
	failed := 0
	for _, c := range checks {
		if !c.OK {
			failed++
		}
	}
	payload := struct {
		Checks      []selfTestCheck    `json:"checks"`
		Failed      int                `json:"failed"`
		Passed      int                `json:"passed"`
		WindowClass string             `json:"window_class"`
		Actions     map[string]uintptr `json:"actions"`
	}{Checks: checks, Failed: failed, Passed: len(checks) - failed,
		WindowClass: trayWindowClass, Actions: commandIDs()}
	if raw, err := json.Marshal(payload); err == nil {
		fmt.Fprintf(stdout, "SELFTEST_JSON: %s\n", raw)
	}
	fmt.Fprintf(stdout, "\n通过 %d，失败 %d\n", len(checks)-failed, failed)
	if failed > 0 {
		return desktopSelfTestFailed
	}
	return desktopSelfTestOK
}

// menuActions 把菜单模型映射成"命令 ID → 动作"，编号规则与 buildHMENU 一致（只数可点击项）。
func menuActions(menu desktop.Menu) map[uintptr]string {
	out := map[uintptr]string{}
	var id uintptr = 1
	for _, item := range menu.Items {
		if item.Separator {
			continue
		}
		out[id] = item.ID
		id++
	}
	return out
}

// commandIDs 返回"动作 → 命令 ID"，给脚本投递 WM_COMMAND 用（自检 JSON 里的 actions 字段）。
//
// 为什么由程序给出而不是脚本里写死：编号规则在 buildHMENU 里，脚本抄一份迟早会漂移，
// 而这类漂移的后果是"投了 WM_COMMAND 但没人处理"——看起来像通过，其实什么都没测到。
func commandIDs() map[string]uintptr {
	menu := menuFor(desktopConfig{
		ConsoleURL: "http://127.0.0.1:7864/console/",
		DataDir:    os.TempDir(),
		AuthStatus: "selftest",
		Version:    version,
	}, "selftest", false)
	out := map[string]uintptr{}
	for id, action := range menuActions(menu) {
		out[action] = id
	}
	return out
}

// waitIconRect 轮询图标位置；want=true 等它出现，want=false 等它消失。
func waitIconRect(hwnd uintptr, want bool, timeout time.Duration) (iconRect, bool) {
	deadline := time.Now().Add(timeout)
	var last iconRect
	for {
		rect, ok := queryIconRect(hwnd)
		last = rect
		if ok == want {
			return rect, ok
		}
		if time.Now().After(deadline) {
			return last, ok
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// queryIconRect 向 Shell 询问托盘图标的位置；S_OK 才说明图标真的存在。
func queryIconRect(hwnd uintptr) (iconRect, bool) {
	id := notifyIconIdentifier{cbSize: uint32(unsafe.Sizeof(notifyIconIdentifier{})), hWnd: hwnd, uID: 1}
	var rect iconRect
	res, _, _ := procShellNotifyIconGetRect.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&rect)))
	if int32(res) != 0 {
		return rect, false
	}
	// 坐标全零说明 Shell 只回了个空壳（图标被隐藏且未计算位置），不算"看得见"。
	if rect.right == 0 && rect.bottom == 0 && rect.left == 0 && rect.top == 0 {
		return rect, false
	}
	return rect, true
}

// readMenuItem 读回某个位置的菜单项文案与状态位。
func readMenuItem(hMenu uintptr, pos int) (string, uintptr) {
	buf := make([]uint16, 256)
	n, _, _ := procGetMenuString.Call(hMenu, uintptr(pos), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), mfByPosition)
	text := syscall.UTF16ToString(buf[:n])
	state, _, _ := procGetMenuState.Call(hMenu, uintptr(pos), mfByPosition)
	if uint32(state) == 0xFFFFFFFF {
		return text, 0
	}
	return text, state
}

// rectDetail 把图标矩形转成"左上/右下"的可见描述，方便日志里直接看出位置。
func rectDetail(rect iconRect, ok bool) string {
	if !ok {
		return "查不到（图标未注册或会话无通知区域）"
	}
	return fmt.Sprintf("屏幕坐标 (%d,%d)-(%d,%d)", rect.left, rect.top, rect.right, rect.bottom)
}
