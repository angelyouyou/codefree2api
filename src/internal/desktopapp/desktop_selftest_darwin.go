// desktop_selftest_darwin.go 是 macOS 菜单栏的 `-desktop-selftest` 实现。
//
// 存在的理由与 Windows 那份完全一样：把"菜单栏到底建没建起来"从人眼验收里抢出来。
// 这里能自动判定的是——状态栏确实注册了一项、用的是模板图（深浅色自动反相的前提）、
// 激活策略是不抢焦点的 Accessory、NSMenu 的项数/文案/置灰/勾选/分隔符与菜单模型逐项一致、
// 每个可点项都能翻译成已知动作，以及"移除之后确实查不到"这个负向对照。
//
// 仍然只能人眼看的：图标在状态栏里的观感、点击后浏览器是否到前台、深浅色切换的效果
// （设计文档 §9.3 验收清单里的人工三项）。
//
// 本文件只在 `-tags desktop` + GOOS=darwin 且 CGO_ENABLED=1 时参与编译；其余平台由
// desktop_selftest_stub.go 明确回答"本平台没有可自检的托盘"，退出码 3。
//
//go:build desktop && darwin

package desktopapp

/*
#include <stdlib.h>
#include "desktop_darwin.h"
*/
import "C"

import (
	"fmt"
	"io"
	"runtime"
	"unsafe"

	"codefree2api/internal/desktop"
	"codefree2api/internal/product"
)

// 自检用的固定输入与读回参数。
const (
	// selfTestDataDirDarwin 用 /tmp：自检只建菜单模型，不读写用户数据目录。
	selfTestDataDirDarwin = "/tmp"
	// selfTestTip 是状态栏项的悬停提示（自检时也要真的设上去）。
	selfTestTip = product.DisplayName + " selftest"
	// selfTestFallbackGlyph 是状态栏项创建失败时的兜底字符，与正式启动时一致。
	selfTestFallbackGlyph = "⌁"
	// macProbeBufferSize 是状态栏诊断文字的缓冲区大小。
	macProbeBufferSize = 256
	// macPumpSeconds 是 removeStatusItem: 之后转运行循环的时长：窗口收尾可能排在
	// 下一轮主线程事务里，紧接着读回会读到"还没收拾完"的中间态。
	macPumpSeconds = 0.5
	// macStatusItemVisible 是 cf_macos_status_item_state 的"可见"取值。
	macStatusItemVisible = 3
	// macActivationPolicyAccessory 对应 NSApplicationActivationPolicyAccessory：
	// LSUIElement 只去掉 Dock 图标，不设这个仍会抢焦点。
	macActivationPolicyAccessory = 1
)

// macStatusProbe 读回状态栏项的真实状态（0..3）并附上诊断文字。
//
// 单独抽出来是因为"自检失败时到底看见了什么"必须能打印出来：曾经这条负向对照只报
// "FAIL"，看不出是移除没生效还是读回写错了，白跑一轮 CI。
func macStatusProbe(item unsafe.Pointer) (int, string) {
	buf := make([]byte, macProbeBufferSize)
	C.cf_macos_status_item_probe(item, (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf)))
	return int(C.cf_macos_status_item_state(item)), C.GoString((*C.char)(unsafe.Pointer(&buf[0])))
}

// runDesktopSelfTest 跑完自检并返回退出码；不会启动 HTTP 服务、不读配置。
func runDesktopSelfTest(stdout, stderr io.Writer, version string) int {
	// 菜单栏与 NSApplication 都绑主线程，自检必须在同一线程上建好、删净。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	rec := newSelfTestRecorder(stdout)
	C.cf_macos_init()

	model := menuFor(desktopConfig{
		ConsoleURL: selfTestConsoleURL,
		DataDir:    selfTestDataDirDarwin,
		AuthStatus: selfTestAuthStatus,
		Version:    version,
	}, selfTestAuthStatus, false)

	item, ok := createMacStatusItem(stderr)
	if !ok {
		return desktopSelfTestUnsupported
	}
	defer C.cf_macos_status_item_release(item)

	state := macBasicChecks(rec, item)
	if state != macStatusItemVisible {
		fmt.Fprintln(stderr, "自检跳过：状态栏里看不到图标，后续菜单断言没有意义（无图形会话）。")
		return desktopSelfTestUnsupported
	}

	macMenuChecks(rec, item, model)
	fmt.Fprintln(stderr, "说明：本自检证明菜单栏项被系统注册、图标是模板图、菜单结构与动作映射正确；"+
		"图标观感、点击后浏览器是否到前台、深浅色反相效果仍需人工验收（设计文档 §9.3）。")
	return finishMacSelfTest(stdout, rec.checks)
}

// createMacStatusItem 建一个真的 NSStatusItem；建不出来说明当前会话没有可用状态栏。
func createMacStatusItem(stderr io.Writer) (unsafe.Pointer, bool) {
	tip := C.CString(selfTestTip)
	fallback := C.CString(selfTestFallbackGlyph)
	item := C.cf_macos_status_item_create(tip, fallback)
	C.free(unsafe.Pointer(tip))
	C.free(unsafe.Pointer(fallback))
	if item == nil {
		fmt.Fprintln(stderr, "自检跳过：无法创建 NSStatusItem——当前会话没有可用的状态栏（例如无图形会话的 SSH/CI 环境）。")
		return nil, false
	}
	return item, true
}

// macBasicChecks 跑前四条断言并返回状态栏读回的状态值（后续菜单检查要用它判断环境）。
func macBasicChecks(rec *selfTestRecorder, item unsafe.Pointer) int {
	// 1) 状态栏项建起来了，且 button 非 nil（没 button 的项点了不会有任何反应）。
	rec.record("NSStatusItem 已创建且 button 非 nil", C.cf_macos_status_item_valid(item) != 0, "")

	// 2) 用的是模板图：这是"深浅色自动反相"的唯一实现方式，自绘两套颜色必然错一半。
	rec.record("图标是模板图（setTemplate:YES，系统自动反相）",
		C.cf_macos_status_item_is_template(item) != 0, "")

	// 3) 系统状态栏真的把它放进去了（而不只是我们这边有个对象）。
	//
	// 判据是 button 的所属窗口可见（见 desktop_darwin.m 里 cf_macos_status_item_state 的注释：
	// [item isVisible] 是可写属性，移除后不翻转，不能当"在不在栏里"的读回）。
	state, detail := macStatusProbe(item)
	rec.record("图标已进入系统状态栏（所属窗口可见）", state == macStatusItemVisible, detail)

	// 4) 激活策略是 Accessory：LSUIElement 只去掉 Dock 图标，不设这个仍会抢焦点。
	policy := int(C.cf_macos_activation_policy())
	rec.record("激活策略为 Accessory（NSApplicationActivationPolicyAccessory）",
		policy == macActivationPolicyAccessory, fmt.Sprintf("activationPolicy=%d", policy))
	return state
}

// macMenuChecks 建出真的 NSMenu，做逐项比对、动作映射检查与负向对照。
func macMenuChecks(rec *selfTestRecorder, item unsafe.Pointer, model desktop.Menu) {
	menu := C.cf_macos_menu_create()
	defer C.cf_macos_menu_release(menu)
	C.cf_macos_status_item_attach_menu(item, menu)
	buildMacMenu(menu, model)

	// 5) 项数一致。
	count := int(C.cf_macos_menu_count(menu))
	rec.record("NSMenu 项数与菜单模型一致",
		count == len(model.Items), fmt.Sprintf("NSMenu=%d，模型=%d", count, len(model.Items)))

	// 6) 逐项比对文案 / 置灰 / 勾选 / 分隔符；项数不一致时逐项比对没有意义。
	if count == len(model.Items) {
		macMenuMatches(rec, menu, model)
	}

	// 7) 每个可点项都能翻译成已知动作；8) 负向对照。
	macMenuActionsCheck(rec, model)
	macRemovalCheck(rec, item)
}

// buildMacMenu 把菜单模型装进 NSMenu，元素顺序即模型顺序（自检靠下标读回）。
func buildMacMenu(menu unsafe.Pointer, model desktop.Menu) {
	for index, entry := range model.Items {
		if entry.Separator {
			C.cf_macos_menu_add(menu, nil, 0, 0, 1, C.ulong(index), nil)
			continue
		}
		title := C.CString(entry.Label)
		var symbol *C.char
		if entry.Symbol != "" {
			symbol = C.CString(entry.Symbol)
		}
		enabled := C.int(0)
		if !entry.Disabled {
			enabled = 1
		}
		checked := C.int(0)
		if entry.Checked {
			checked = 1
		}
		C.cf_macos_menu_add(menu, title, enabled, checked, 0, C.ulong(index), symbol)
		C.free(unsafe.Pointer(title))
		if symbol != nil {
			C.free(unsafe.Pointer(symbol))
		}
	}
}

// macMenuMatches 汇总逐项差异并记录一条结果。
func macMenuMatches(rec *selfTestRecorder, menu unsafe.Pointer, model desktop.Menu) {
	mismatches := macMenuMismatches(menu, model)
	detail := "顺序/文案/置灰/勾选/分隔符全一致"
	if len(mismatches) > 0 {
		detail = fmt.Sprintf("%d 处不一致：%v", len(mismatches), mismatches)
	}
	rec.record("菜单每一项的文案与状态与模型一致", len(mismatches) == 0, detail)
}

// macMenuMismatches 逐项收集差异；差异文案带下标与两侧取值，便于直接定位。
func macMenuMismatches(menu unsafe.Pointer, model desktop.Menu) []string {
	var out []string
	for index, entry := range model.Items {
		out = append(out, macItemMismatches(menu, index, entry)...)
	}
	return out
}

// macItemMismatches 比对单个菜单项（分隔符只比类型，其余比文案/置灰/勾选）。
func macItemMismatches(menu unsafe.Pointer, index int, entry desktop.Item) []string {
	if entry.Separator {
		if C.cf_macos_menu_is_separator(menu, C.int(index)) != 0 {
			return nil
		}
		return []string{fmt.Sprintf("#%d 应为分隔符", index)}
	}
	var out []string
	if title := macMenuTitle(menu, index); title != entry.Label {
		out = append(out, fmt.Sprintf("#%d 文案 %q≠%q", index, title, entry.Label))
	}
	if got, want := C.cf_macos_menu_enabled(menu, C.int(index)) != 0, !entry.Disabled; got != want {
		out = append(out, fmt.Sprintf("#%d 置灰 %v≠%v", index, got, want))
	}
	if got, want := C.cf_macos_menu_checked(menu, C.int(index)) != 0, entry.Checked; got != want {
		out = append(out, fmt.Sprintf("#%d 勾选 %v≠%v", index, got, want))
	}
	// 只查 image != nil 不够：SF Symbol 的 size 是 {0,0} 时菜单照样不画图标，
	// 用户看到的就是"菜单里没有图标"。所以有 symbol 的项必须量到可排版的宽度。
	if got, want := C.cf_macos_menu_has_image(menu, C.int(index)) != 0, entry.Symbol != ""; got != want {
		out = append(out, fmt.Sprintf("#%d 图标 %v≠%v（symbol=%q）", index, got, want, entry.Symbol))
	} else if entry.Symbol != "" {
		if width := int(C.cf_macos_menu_image_width(menu, C.int(index))); width < 12 {
			out = append(out, fmt.Sprintf("#%d 图标宽度只有 %dpt（symbol=%q 画不出来）", index, width, entry.Symbol))
		}
	}
	return out
}

// macMenuTitle 读回某个位置的标题；C 侧返回的字符串由我们负责释放。
func macMenuTitle(menu unsafe.Pointer, index int) string {
	ptr := C.cf_macos_menu_title(menu, C.int(index))
	if ptr == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(ptr))
	return C.GoString(ptr)
}

// macMenuActionsCheck 检查每个可点项都能翻译成已知动作。
//
// 菜单项点击后传回的是"模型下标"，动作 ID 再从模型里取（见 dispatch），
// 所以这里要防的是"模型里出现了 perform 不认识的动作 ID"——那会变成点了没反应。
func macMenuActionsCheck(rec *selfTestRecorder, model desktop.Menu) {
	var unknown []string
	actions := 0
	for _, entry := range model.Items {
		if entry.Separator || entry.ID == "" {
			continue
		}
		actions++
		if !isKnownMacAction(entry.ID) {
			unknown = append(unknown, entry.ID)
		}
	}
	rec.record(fmt.Sprintf("%d 个菜单动作都有实现（含只读项）", actions),
		len(unknown) == 0, fmt.Sprintf("未实现：%v", unknown))
}

// macRemovalCheck 做负向对照：移除之后必须查不到，否则第 3 步的"可见"可能只是接口恒真。
func macRemovalCheck(rec *selfTestRecorder, item unsafe.Pointer) {
	C.cf_macos_status_item_remove(item)
	C.cf_macos_pump(macPumpSeconds)
	stateAfter, detailAfter := macStatusProbe(item)
	rec.record("removeStatusItem 之后状态栏里查不到该项（负向对照）", stateAfter != macStatusItemVisible, detailAfter)
}

// isKnownMacAction 判断动作 ID 是否有实现。
//
// 刻意手写而不是反射 perform：手写这份清单的唯一风险是漏——所以自检里的期望集合
// 是从菜单模型推导的（见 macMenuActionsCheck），漏掉一个动作 ID 立刻报红。
func isKnownMacAction(id string) bool {
	switch id {
	case desktop.ActionOpenConsole,
		desktop.ActionPortSettings,
		desktop.ActionOpenDataDir,
		desktop.ActionOpenLog,
		desktop.ActionToggleAutostart,
		desktop.ActionQuit,
		desktop.IDStatus,
		desktop.IDVersion:
		return true
	}
	return false
}

// finishMacSelfTest 拼出 macOS 专属字段（后端名）后走公共收尾。
func finishMacSelfTest(stdout io.Writer, checks []selfTestCheck) int {
	failed := summarizeSelfTest(checks)
	payload := struct {
		Checks  []selfTestCheck `json:"checks"`
		Failed  int             `json:"failed"`
		Passed  int             `json:"passed"`
		Backend string          `json:"backend"`
	}{Checks: checks, Failed: failed, Passed: len(checks) - failed, Backend: "appkit-nsstatusitem"}
	return finishSelfTest(stdout, payload, checks)
}
