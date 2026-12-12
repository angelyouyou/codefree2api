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

package main

/*
#include <stdlib.h>
#include "desktop_darwin.h"
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"io"
	"runtime"
	"unsafe"

	"codefree2api/internal/desktop"
)

// macSelfTestCheck 是一条自检结果；JSON 字段与 Windows 那份保持一致，
// 这样脚本解析两端输出用的是同一套键名。
type macSelfTestCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// macStatusProbe 读回状态栏项的真实状态（0..3）并附上诊断文字。
//
// 单独抽出来是因为"自检失败时到底看见了什么"必须能打印出来：曾经这条负向对照只报
// "FAIL"，看不出是移除没生效还是读回写错了，白跑一轮 CI。
func macStatusProbe(item unsafe.Pointer) (int, string) {
	buf := make([]byte, 256)
	C.cf_macos_status_item_probe(item, (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf)))
	return int(C.cf_macos_status_item_state(item)), C.GoString((*C.char)(unsafe.Pointer(&buf[0])))
}

// runDesktopSelfTest 跑完自检并返回退出码；不会启动 HTTP 服务、不读配置。
func runDesktopSelfTest(stdout, stderr io.Writer) int {
	// 菜单栏与 NSApplication 都绑主线程，自检必须在同一线程上建好、删净。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var checks []macSelfTestCheck
	record := func(name string, ok bool, detail string) bool {
		checks = append(checks, macSelfTestCheck{Name: name, OK: ok, Detail: detail})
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

	C.cf_macos_init()

	cfg := desktopConfig{
		ConsoleURL: "http://127.0.0.1:7864/console/",
		DataDir:    "/tmp",
		AuthStatus: "selftest",
		Version:    version,
	}
	model := menuFor(cfg, "selftest", false)

	tip := C.CString("CodeFree 2API selftest")
	fallback := C.CString("⌁")
	item := C.cf_macos_status_item_create(tip, fallback)
	C.free(unsafe.Pointer(tip))
	C.free(unsafe.Pointer(fallback))
	if item == nil {
		fmt.Fprintln(stderr, "自检跳过：无法创建 NSStatusItem——当前会话没有可用的状态栏（例如无图形会话的 SSH/CI 环境）。")
		return desktopSelfTestUnsupported
	}
	defer C.cf_macos_status_item_release(item)

	// 1) 状态栏项建起来了，且 button 非 nil（没 button 的项点了不会有任何反应）。
	record("NSStatusItem 已创建且 button 非 nil", C.cf_macos_status_item_valid(item) != 0, "")

	// 2) 用的是模板图：这是"深浅色自动反相"的唯一实现方式，自绘两套颜色必然错一半。
	record("图标是模板图（setTemplate:YES，系统自动反相）",
		C.cf_macos_status_item_is_template(item) != 0, "")

	// 3) 系统状态栏真的把它放进去了（而不只是我们这边有个对象）。
	//
	// 判据是 button 的所属窗口可见（见 desktop_darwin.m 里 cf_macos_status_item_state 的注释：
	// [item isVisible] 是可写属性，移除后不翻转，不能当"在不在栏里"的读回）。
	state, detail := macStatusProbe(item)
	record("图标已进入系统状态栏（所属窗口可见）", state == 3, detail)

	// 4) 激活策略是 Accessory：LSUIElement 只去掉 Dock 图标，不设这个仍会抢焦点。
	policy := int(C.cf_macos_activation_policy())
	record("激活策略为 Accessory（NSApplicationActivationPolicyAccessory）",
		policy == 1, fmt.Sprintf("activationPolicy=%d", policy))

	if state != 3 {
		fmt.Fprintln(stderr, "自检跳过：状态栏里看不到图标，后续菜单断言没有意义（无图形会话）。")
		return desktopSelfTestUnsupported
	}

	menu := C.cf_macos_menu_create()
	defer C.cf_macos_menu_release(menu)
	C.cf_macos_status_item_attach_menu(item, menu)
	for index, entry := range model.Items {
		if entry.Separator {
			C.cf_macos_menu_add(menu, nil, 0, 0, 1, C.ulong(index))
			continue
		}
		title := C.CString(entry.Label)
		enabled := C.int(0)
		if !entry.Disabled {
			enabled = 1
		}
		checked := C.int(0)
		if entry.Checked {
			checked = 1
		}
		C.cf_macos_menu_add(menu, title, enabled, checked, 0, C.ulong(index))
		C.free(unsafe.Pointer(title))
	}

	// 5) 项数一致。
	count := int(C.cf_macos_menu_count(menu))
	record("NSMenu 项数与菜单模型一致",
		count == len(model.Items), fmt.Sprintf("NSMenu=%d，模型=%d", count, len(model.Items)))

	// 6) 逐项比对文案 / 置灰 / 勾选 / 分隔符。
	if count == len(model.Items) {
		var mismatches []string
		for index, entry := range model.Items {
			isSep := C.cf_macos_menu_is_separator(menu, C.int(index)) != 0
			if entry.Separator {
				if !isSep {
					mismatches = append(mismatches, fmt.Sprintf("#%d 应为分隔符", index))
				}
				continue
			}
			titlePtr := C.cf_macos_menu_title(menu, C.int(index))
			title := ""
			if titlePtr != nil {
				title = C.GoString(titlePtr)
				C.free(unsafe.Pointer(titlePtr))
			}
			if title != entry.Label {
				mismatches = append(mismatches, fmt.Sprintf("#%d 文案 %q≠%q", index, title, entry.Label))
			}
			if got, want := C.cf_macos_menu_enabled(menu, C.int(index)) != 0, !entry.Disabled; got != want {
				mismatches = append(mismatches, fmt.Sprintf("#%d 置灰 %v≠%v", index, got, want))
			}
			if got, want := C.cf_macos_menu_checked(menu, C.int(index)) != 0, entry.Checked; got != want {
				mismatches = append(mismatches, fmt.Sprintf("#%d 勾选 %v≠%v", index, got, want))
			}
		}
		detail := "顺序/文案/置灰/勾选/分隔符全一致"
		if len(mismatches) > 0 {
			detail = fmt.Sprintf("%d 处不一致：%v", len(mismatches), mismatches)
		}
		record("菜单每一项的文案与状态与模型一致", len(mismatches) == 0, detail)
	}

	// 7) 每个可点项都能翻译成已知动作。
	//
	// 菜单项点击后传回的是"模型下标"，动作 ID 再从模型里取（见 dispatch），
	// 所以这里要防的是"模型里出现了 perform 不认识的动作 ID"——那会变成点了没反应。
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
	record(fmt.Sprintf("%d 个菜单动作都有实现（含只读项）", actions),
		len(unknown) == 0, fmt.Sprintf("未实现：%v", unknown))

	// 8) 负向对照：移除之后必须查不到。否则第 3 步的"可见"可能只是接口恒真。
	//
	// 先转半秒运行循环：removeStatusItem: 之后窗口的收尾可能排在下一轮主线程事务里，
	// 紧接着读回会读到"还没收拾完"的中间态，把时序问题误记成功能问题。
	C.cf_macos_status_item_remove(item)
	C.cf_macos_pump(0.5)
	stateAfter, detailAfter := macStatusProbe(item)
	record("removeStatusItem 之后状态栏里查不到该项（负向对照）", stateAfter != 3, detailAfter)

	fmt.Fprintln(stderr, "说明：本自检证明菜单栏项被系统注册、图标是模板图、菜单结构与动作映射正确；"+
		"图标观感、点击后浏览器是否到前台、深浅色反相效果仍需人工验收（设计文档 §9.3）。")
	return finishMacSelfTest(stdout, checks)
}

// isKnownMacAction 判断动作 ID 是否有实现。
//
// 刻意手写而不是反射 perform：手写这份清单的唯一风险是漏——所以自检里的期望集合
// 是从菜单模型推导的（见第 7 步），漏掉一个动作 ID 立刻报红。
func isKnownMacAction(id string) bool {
	switch id {
	case desktop.ActionOpenConsole,
		desktop.ActionOpenDataDir,
		desktop.ActionOpenLog,
		desktop.ActionToggleAutostart,
		desktop.ActionQuit,
		desktop.IDStatus:
		return true
	}
	return false
}

// finishMacSelfTest 汇总结果、打印机器可解析的一行 JSON，并给出退出码。
func finishMacSelfTest(stdout io.Writer, checks []macSelfTestCheck) int {
	failed := 0
	for _, c := range checks {
		if !c.OK {
			failed++
		}
	}
	payload := struct {
		Checks  []macSelfTestCheck `json:"checks"`
		Failed  int                `json:"failed"`
		Passed  int                `json:"passed"`
		Backend string             `json:"backend"`
	}{Checks: checks, Failed: failed, Passed: len(checks) - failed, Backend: "appkit-nsstatusitem"}
	if raw, err := json.Marshal(payload); err == nil {
		fmt.Fprintf(stdout, "SELFTEST_JSON: %s\n", raw)
	}
	fmt.Fprintf(stdout, "\n通过 %d，失败 %d\n", len(checks)-failed, failed)
	if failed > 0 {
		return desktopSelfTestFailed
	}
	return desktopSelfTestOK
}
