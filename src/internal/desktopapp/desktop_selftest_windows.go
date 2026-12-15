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

package desktopapp

import (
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

// 自检用的 Win32 常量与等待参数。
const (
	// selfTestTipMaxUnits 是 NOTIFYICONDATA.szTip 的容量（128 个 UTF-16 单元，含结尾 0）；
	// 超出会被 Shell 静默截断，所以自检必须比较"是否超过"而不是"有没有提示"。
	selfTestTipMaxUnits = 128
	// iconRectTimeout 是等 Shell 异步处理 NIM_ADD / NIM_DELETE 的上限。
	iconRectTimeout = 2 * time.Second
	// iconPollInterval 是轮询图标位置的间隔；50ms 足够快，又不会把 CPU 打满。
	iconPollInterval = 50 * time.Millisecond
	// menuItemBuffer 是读回菜单文案的缓冲区大小（UTF-16 单元），256 远超任何菜单项。
	menuItemBuffer = 256
	// menuStateError 是 GetMenuState 的失败返回值（0xFFFFFFFF）。
	menuStateError = 0xFFFFFFFF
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

// selfTestTrayConfig 构造自检用的桌面配置：数据目录取临时目录，绝不碰用户数据。
func selfTestTrayConfig(version string) desktopConfig {
	return desktopConfig{
		ConsoleURL: selfTestConsoleURL,
		DataDir:    os.TempDir(),
		AuthStatus: selfTestAuthStatus,
		Version:    version,
	}
}

// runDesktopSelfTest 跑完自检并返回退出码；不会启动 HTTP 服务。
//
// 顺序是"先建窗口与图标 → 再查图标在不在 → 最后查菜单"，失败时尽量说明是环境不具备
// （无窗口站/无通知区域）还是实现有问题——两者的处置完全不同。
func runDesktopSelfTest(stdout, stderr io.Writer, version string) int {
	// 窗口必须在同一个线程上创建与销毁，否则 DestroyWindow 会失败并泄漏窗口类。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	rec := newSelfTestRecorder(stdout)
	t, ok := newSelfTestTray(stderr, version)
	if !ok {
		return desktopSelfTestUnsupported
	}
	defer func() { _, _, _ = procDestroyWindow.Call(t.hwnd) }()

	if err := t.addIcon(); err != nil {
		fmt.Fprintf(stderr, "自检跳过：无法添加托盘图标（%v）——当前会话没有通知区域。\n", err)
		return desktopSelfTestUnsupported
	}

	recordIconPresence(rec, t)
	recordCustomIcon(rec, t)
	recordTipLength(rec, t)

	menu, hMenu, actions, ok := createSelfTestMenu(rec, t)
	if !ok {
		return finishWindowsSelfTest(stdout, rec.checks, version)
	}
	defer func() { _, _, _ = procDestroyMenu.Call(hMenu) }()

	recordMenuMatches(rec, hMenu, menu)
	recordActionCoverage(rec, menu, actions)
	recordActionsReady(rec, actions, version)
	recordIconRemoval(rec, t)

	fmt.Fprintf(stderr, "说明：本自检证明图标被 Shell 注册、菜单结构与派发表正确；"+
		"图标外观、菜单弹出手感、点击后浏览器是否到前台，仍需人工验收（设计文档 §9.6）。\n")
	return finishWindowsSelfTest(stdout, rec.checks, version)
}

// newSelfTestTray 建托盘宿主窗口；没有窗口站（服务/Session 0）时属于"环境不具备"。
func newSelfTestTray(stderr io.Writer, version string) (*windowsTray, bool) {
	t := &windowsTray{
		cfg:     selfTestTrayConfig(version),
		auth:    selfTestAuthStatus,
		actions: map[uintptr]string{},
	}
	if err := t.createWindow(); err != nil {
		fmt.Fprintf(stderr, "自检跳过：无法创建窗口（%v）——当前进程没有可用的窗口站（例如以服务或 Session 0 运行）。\n", err)
		return nil, false
	}
	return t, true
}

// recordIconPresence 检查图标是否真的进了通知区域。Shell 可能异步处理 NIM_ADD，给它一点时间。
func recordIconPresence(rec *selfTestRecorder, t *windowsTray) {
	rect, found := waitIconRect(t.hwnd, true, iconRectTimeout)
	rec.record("托盘图标已在通知区域注册（Shell_NotifyIconGetRect）", found, rectDetail(rect, found))
}

// recordCustomIcon 检查用的是自带图标，而不是加载失败后悄悄退回的系统默认图标。
//
// 能查出来是因为 LoadImageW 成功拿到的句柄与系统默认图标（共享句柄）不同。
func recordCustomIcon(rec *selfTestRecorder, t *windowsTray) {
	icon := t.iconHandle()
	defaultIcon, _, _ := procLoadIcon.Call(0, uintptr(idiApplication))
	rec.record("托盘用的是自带 .ico（非系统默认图标）", icon != 0 && icon != defaultIcon,
		fmt.Sprintf("hIcon=%#x，默认=%#x", icon, defaultIcon))
}

// recordTipLength 检查悬停提示是否超出 szTip 容量（超了会被静默截断）。
func recordTipLength(rec *selfTestRecorder, t *windowsTray) {
	tip := t.tipText()
	tipUnits := len(syscall.StringToUTF16(tip))
	rec.record("悬停提示未超出 128 个 UTF-16 单元", tipUnits <= selfTestTipMaxUnits,
		fmt.Sprintf("%d/%d：%s", tipUnits, selfTestTipMaxUnits, tip))
}

// createSelfTestMenu 建出真的 HMENU 并返回菜单模型与命令表；失败时已记录一条 FAIL。
func createSelfTestMenu(rec *selfTestRecorder, t *windowsTray) (desktop.Menu, uintptr, map[uintptr]string, bool) {
	menu := menuFor(t.cfg, selfTestAuthStatus, false)
	hMenu, actions := buildHMENU(menu)
	ok := rec.record("CreatePopupMenu + AppendMenu 成功", hMenu != 0, fmt.Sprintf("%d 项", len(menu.Items)))
	return menu, hMenu, actions, ok
}

// recordMenuMatches 读回真的 HMENU，与菜单模型逐项比对。
func recordMenuMatches(rec *selfTestRecorder, hMenu uintptr, menu desktop.Menu) {
	count, _, _ := procGetMenuItemCount.Call(hMenu)
	got := int(int32(count))
	rec.record("菜单项数与模型一致", got == len(menu.Items),
		fmt.Sprintf("Win32=%d，模型=%d", int32(count), len(menu.Items)))
	if got != len(menu.Items) {
		return
	}
	mismatches := menuMismatches(hMenu, menu)
	detail := "顺序/文案/置灰/勾选/分隔符全一致"
	if len(mismatches) > 0 {
		detail = fmt.Sprintf("%d 处不一致：%v", len(mismatches), mismatches)
	}
	rec.record("菜单每一项的文案与状态与模型一致", len(mismatches) == 0, detail)
}

// menuMismatches 逐项收集差异；差异文案带下标与两侧取值，便于直接定位。
func menuMismatches(hMenu uintptr, menu desktop.Menu) []string {
	var out []string
	for pos, item := range menu.Items {
		out = append(out, menuItemMismatches(hMenu, pos, item)...)
	}
	return out
}

// menuItemMismatches 比对单个菜单项（分隔符只比类型，其余比文案/置灰/勾选）。
func menuItemMismatches(hMenu uintptr, pos int, item desktop.Item) []string {
	text, state := readMenuItem(hMenu, pos)
	if item.Separator {
		if state&mfSeparator == 0 {
			return []string{fmt.Sprintf("#%d 应为分隔符，实际是 %q", pos, text)}
		}
		return nil
	}
	var out []string
	if text != item.Label {
		out = append(out, fmt.Sprintf("#%d 文案 %q≠%q", pos, text, item.Label))
	}
	if got, want := state&mfGrayed != 0, item.Disabled; got != want {
		out = append(out, fmt.Sprintf("#%d 置灰 %v≠%v", pos, got, want))
	}
	if got, want := state&mfChecked != 0, item.Checked; got != want {
		out = append(out, fmt.Sprintf("#%d 勾选 %v≠%v", pos, got, want))
	}
	return out
}

// recordActionCoverage 检查命令 ID → 动作 的派发表覆盖所有可执行动作，否则点了没反应。
//
// 这里**从菜单模型推导**期望集合，而不是手抄一份动作名：手抄会在加菜单项时漏掉
// （v1.21 加「打开日志」时就差点写成"四个动作"的假通过）。只读项（授权状态）也要求
// 在表里——它虽不可点，但编号仍必须对齐，否则后面所有项的编号会整体错位。
func recordActionCoverage(rec *selfTestRecorder, menu desktop.Menu, actions map[uintptr]string) {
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
	rec.record(fmt.Sprintf("%d 个菜单动作都映射到了命令 ID（含只读项）", len(want)),
		len(missing) == 0, fmt.Sprintf("缺少：%v", missing))
}

// recordActionsReady 检查命令表在弹菜单之前就已就绪。
//
// 真实点击一定先弹菜单，但外部投递的 WM_COMMAND（自动化验收、辅助工具）不应该依赖
// 这个顺序；这里用一个全新实例模拟"从未弹过菜单"。
func recordActionsReady(rec *selfTestRecorder, actions map[uintptr]string, version string) {
	fresh := &windowsTray{
		cfg:     selfTestTrayConfig(version),
		auth:    selfTestAuthStatus,
		actions: map[uintptr]string{},
	}
	fresh.initActions()
	same := reflect.DeepEqual(fresh.actions, actions)
	rec.record("命令表在菜单弹出前就已就绪，且与弹菜单时那份完全一致", same,
		fmt.Sprintf("初始化 %d 条，弹菜单 %d 条", len(fresh.actions), len(actions)))
}

// recordIconRemoval 做负向对照：移除之后必须查不到，否则第 1 步的"找到"可能只是接口恒真。
func recordIconRemoval(rec *selfTestRecorder, t *windowsTray) {
	t.removeIcon()
	_, stillThere := waitIconRect(t.hwnd, false, iconRectTimeout)
	rec.record("NIM_DELETE 之后 Shell 侧已查不到该图标（负向对照）", !stillThere, "")
}

// finishWindowsSelfTest 拼出 Windows 专属字段（窗口类名与命令表）后走公共收尾。
func finishWindowsSelfTest(stdout io.Writer, checks []selfTestCheck, version string) int {
	failed := summarizeSelfTest(checks)
	payload := struct {
		Checks      []selfTestCheck    `json:"checks"`
		Failed      int                `json:"failed"`
		Passed      int                `json:"passed"`
		WindowClass string             `json:"window_class"`
		Actions     map[string]uintptr `json:"actions"`
	}{Checks: checks, Failed: failed, Passed: len(checks) - failed,
		WindowClass: trayWindowClass, Actions: commandIDs(version)}
	return finishSelfTest(stdout, payload, checks)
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
func commandIDs(version string) map[string]uintptr {
	menu := menuFor(selfTestTrayConfig(version), selfTestAuthStatus, false)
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
		time.Sleep(iconPollInterval)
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
	buf := make([]uint16, menuItemBuffer)
	n, _, _ := procGetMenuString.Call(hMenu, uintptr(pos), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), mfByPosition)
	text := syscall.UTF16ToString(buf[:n])
	state, _, _ := procGetMenuState.Call(hMenu, uintptr(pos), mfByPosition)
	if uint32(state) == menuStateError {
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
