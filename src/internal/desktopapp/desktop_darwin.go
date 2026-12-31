// desktop_darwin.go 是 macOS 形态 B（菜单栏）的 Go 侧实现。
//
// 分工：AppKit 调用全部在 desktop_darwin.m 里，本文件只做三件事——
// 把菜单模型（internal/desktop.BuildMenu）画成 NSMenu、把点击翻译成动作 ID、
// 以及保证所有 AppKit 调用都发生在主线程上。
//
// 为什么必须 LockOSThread：AppKit 的事件循环与 NSStatusItem 都绑定进程主线程，
// 在别的线程上建图标会出现"图标不显示"或"点菜单没反应"（设计文档 §9.3 已知坑 1）。
//
// 本文件只在 `-tags desktop` + GOOS=darwin 且 CGO_ENABLED=1 时参与编译；
// 其余组合（CLI 版、Windows 托盘、CI 的纯交叉编译）仍然落到 desktop_stub.go，
// 因此 CLI 制品字节不受影响。
//
//go:build desktop && darwin

package desktopapp

/*
#cgo LDFLAGS: -framework Cocoa
#include <stdlib.h>
#include "desktop_darwin.h"
*/
import "C"

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"testing"
	"unsafe"

	"codefree2api/internal/desktop"
	"codefree2api/internal/product"
)

// desktopShellBuilt 表示这个二进制是否真的带 GUI 外壳（菜单栏/托盘）。
// 与 build tag 严格一致，是"桌面形态"的唯一判据。
const desktopShellBuilt = true

// macMenuBar 是 macOS 菜单栏外壳。字段读写都过 mutex：SetAuthStatus 来自服务 goroutine，
// 而 rebuild 在主线程执行，两者会并发。
type macMenuBar struct {
	cfg desktopConfig

	mu    sync.Mutex
	auth  string
	auto  bool
	menu  desktop.Menu
	item  unsafe.Pointer // NSStatusItem*
	cmenu unsafe.Pointer // NSMenu*
	quit  func()
}

// macBarInstance 保存当前外壳，供 //export 回调（C 侧调用，拿不到接收者）反查。
var (
	macBarMu       sync.Mutex
	macBarInstance *macMenuBar
)

// setMacBar 登记当前外壳实例。Objective-C 回调拿不到 Go 接收者，只能靠全局变量反查，
// 因此读写都要经过 macBarMu。
func setMacBar(b *macMenuBar) {
	macBarMu.Lock()
	macBarInstance = b
	macBarMu.Unlock()
}

// currentMacBar 返回当前外壳实例（可能为 nil，回调里需要判空）。
func currentMacBar() *macMenuBar {
	macBarMu.Lock()
	b := macBarInstance
	macBarMu.Unlock()
	return b
}

// newDesktop 在带 desktop 标签的 macOS 构建里返回真实现。
func newDesktop(cfg desktopConfig) desktopShell {
	b := &macMenuBar{
		cfg:  cfg,
		auth: cfg.AuthStatus,
		auto: cfg.Autostart,
	}
	b.menu = menuFor(cfg, cfg.AuthStatus, cfg.Autostart)
	return b
}

// Enabled 恒为 true：本构建带菜单栏。
func (b *macMenuBar) Enabled() bool { return true }

// SetAuthStatus 更新授权状态：菜单里那一行与悬停提示都要跟着变。
// 状态未变化时直接返回，轮询可以无条件调用而不必自己维护一份状态副本。
func (b *macMenuBar) SetAuthStatus(status string) {
	b.mu.Lock()
	if b.auth == status {
		b.mu.Unlock()
		return
	}
	b.auth = status
	b.menu = menuFor(b.cfg, status, b.auto)
	b.mu.Unlock()
	C.cf_macos_schedule_rebuild()
}

// SetAutostart 更新自启勾选状态。
func (b *macMenuBar) SetAutostart(on bool) {
	b.mu.Lock()
	b.auto = on
	b.menu = menuFor(b.cfg, b.auth, on)
	b.mu.Unlock()
	C.cf_macos_schedule_rebuild()
}

// SetConsoleURL 更新菜单打开的控制台地址。
func (b *macMenuBar) SetConsoleURL(url string) {
	b.mu.Lock()
	b.cfg.ConsoleURL = url
	b.menu = menuFor(b.cfg, b.auth, b.auto)
	b.mu.Unlock()
	C.cf_macos_schedule_rebuild()
}

// Run 建立菜单栏图标并跑 AppKit 事件循环，直到用户选「退出」或 ctx 结束。
func (b *macMenuBar) Run(ctx context.Context, quit func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// AppKit 的一切（NSApplication、NSStatusItem、事件循环）都只能在**进程主线程**上用。
	// LockOSThread 只保证"这条 goroutine 一直待在同一根线程"，而那根线程不一定是主线程。
	//
	// 生产路径上 run() 的 darwin 分支会把主 goroutine 让给这里，所以这个检查永远成立；
	// 它挡的是"别人从普通 goroutine 调 run()"——最典型的是 `go test -tags desktop` 在 macOS 上
	// 编出真 AppKit 后，lifecycle_test 里那几处 `go func(){ run(...) }()`：AppKit 在非主线程上
	// 会 NSException / abort（CI 实测 "signal arrived during cgo execution" + 整段寄存器转储，
	// 看起来像段错误，实际是"用错了线程"）。
	//
	// 降级而不是崩：打印一句、立即返回，服务继续跑（run() 此时在等 result，二者互不影响）。
	if C.cf_macos_is_main_thread() == 0 {
		fmt.Fprintln(os.Stderr, "警告：AppKit 只能在进程主线程上使用，当前不在主线程——菜单栏图标已跳过，服务继续以无界面方式运行。")
		return
	}

	setMacBar(b)
	defer setMacBar(nil)

	C.cf_macos_init()

	tip := C.CString(b.tipText())
	fallback := C.CString("⌁")
	item := C.cf_macos_status_item_create(tip, fallback)
	C.free(unsafe.Pointer(tip))
	C.free(unsafe.Pointer(fallback))
	if item == nil {
		// GUI 起不来不能拖垮服务：与服务端 Windows 托盘同样的降级策略。
		fmt.Fprintln(os.Stderr, "警告：菜单栏图标创建失败，继续以无界面方式运行。")
		return
	}

	menu := C.cf_macos_menu_create()
	b.mu.Lock()
	b.item = item
	b.cmenu = menu
	b.quit = quit
	b.mu.Unlock()

	C.cf_macos_status_item_attach_menu(item, menu)
	// 已经在主线程上，直接建菜单，不必绕 schedule。
	b.rebuildMenu()

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
		case <-done:
			return
		}
		C.cf_macos_terminate()
	}()

	C.cf_macos_run()

	C.cf_macos_status_item_remove(item)
	C.cf_macos_status_item_release(item)
	C.cf_macos_menu_release(menu)
	b.mu.Lock()
	b.item = nil
	b.cmenu = nil
	b.mu.Unlock()
}

// rebuildMenu 把当前菜单模型画成 NSMenu；**只能在主线程调用**。
func (b *macMenuBar) rebuildMenu() {
	b.mu.Lock()
	menu := b.menu
	item := b.item
	cmenu := b.cmenu
	b.mu.Unlock()
	if cmenu == nil {
		return
	}

	C.cf_macos_menu_clear(cmenu)
	for index, entry := range menu.Items {
		if entry.Separator {
			C.cf_macos_menu_add(cmenu, nil, 0, 0, 1, C.ulong(index), nil)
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
		C.cf_macos_menu_add(cmenu, title, enabled, checked, 0, C.ulong(index), symbol)
		C.free(unsafe.Pointer(title))
		if symbol != nil {
			C.free(unsafe.Pointer(symbol))
		}
	}

	if item != nil {
		tip := C.CString(b.tipText())
		C.cf_macos_status_item_set_tooltip(item, tip)
		C.free(unsafe.Pointer(tip))
	}
}

// dispatch 处理一次菜单点击。tag 是菜单模型下标，动作 ID 从模型里取——
// 与 Windows 侧"命令 ID → 动作名"的派发表等价，但不需要另存一份映射。
func (b *macMenuBar) dispatch(index int) {
	b.mu.Lock()
	menu := b.menu
	quit := b.quit
	b.mu.Unlock()
	if index < 0 || index >= len(menu.Items) {
		return
	}
	entry := menu.Items[index]
	if entry.ID == "" || entry.Disabled {
		return
	}
	// 动作可能起子进程（open/launchctl），绝不能占着 AppKit 主线程。
	go b.perform(entry.ID, quit)
}

// perform 执行一个菜单动作。
func (b *macMenuBar) perform(id string, quit func()) {
	switch id {
	case desktop.ActionOpenConsole:
		openWithSystem(b.cfg.ConsoleURL)
	case desktop.ActionPortSettings:
		// 直达控制台「设置」页：菜单是最短路径，不必让用户自己找导航。
		openWithSystem(b.cfg.ConsoleURL + "#settings")
	case desktop.ActionOpenDataDir:
		openWithSystem(b.cfg.DataDir)
	case desktop.ActionOpenLog:
		if b.cfg.LogPath != "" {
			openWithSystem(b.cfg.LogPath)
		}
	case desktop.ActionToggleAutostart:
		b.mu.Lock()
		next := !b.auto
		b.mu.Unlock()
		if err := setAutostart(b.cfg, next); err != nil {
			fmt.Fprintf(os.Stderr, "设置开机自启失败：%v\n", err)
			return
		}
		b.SetAutostart(next)
	case desktop.ActionQuit:
		if quit != nil {
			quit()
		}
	}
}

// openWithSystem 用系统默认程序打开 URL 或路径（macOS 上是 open(1)）。
func openWithSystem(target string) {
	if err := exec.Command("/usr/bin/open", target).Run(); err != nil {
		fmt.Fprintf(os.Stderr, "打开 %s 失败：%v\n", target, err)
	}
}

// tipText 与 Windows 托盘保持同一句话：版本 + 授权状态。
func (b *macMenuBar) tipText() string {
	b.mu.Lock()
	auth := b.auth
	b.mu.Unlock()
	return fmt.Sprintf("%s %s（授权：%s）", product.DisplayName, b.cfg.Version, desktop.FormatAuthStatus(auth))
}

// cfMacAction 由 AppKit 在主线程调用，转给 Go 侧派发。
//
//export cfMacAction
func cfMacAction(tag C.ulong) {
	b := currentMacBar()
	if b == nil {
		return
	}
	b.dispatch(int(tag))
}

// cfMacRebuildMenu 由 cf_macos_schedule_rebuild 转到主线程后调用。
//
//export cfMacRebuildMenu
func cfMacRebuildMenu() {
	if b := currentMacBar(); b != nil {
		b.rebuildMenu()
	}
}

// showDesktopStartupError 在 macOS 上弹出启动失败提示框；测试环境跳过阻塞弹窗。
func showDesktopStartupError(title, message string) { showMacAlert(title, message, true) }

// showDesktopNotice 在 macOS 上弹出信息提示框；测试环境跳过阻塞弹窗。
func showDesktopNotice(title, message string) { showMacAlert(title, message, false) }

// showMacAlert 调用 AppKit 弹出阻塞式提示框（仅主线程；无 GUI 会话时 C 侧会降级）。
func showMacAlert(title, message string, isError bool) {
	if testing.Testing() {
		return
	}
	tPtr := C.CString(title)
	mPtr := C.CString(message)
	defer C.free(unsafe.Pointer(tPtr))
	defer C.free(unsafe.Pointer(mPtr))
	C.cf_macos_show_alert(tPtr, mPtr, C.int(boolToInt(isError)))
}

// boolToInt 把 Go bool 转成 C 侧的 0/1 标记。
func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// desktopNeedsMainThread 说明桌面端是否**必须**在进程主线程上跑。
// AppKit 只能用在主线程；`runtime.LockOSThread` 只能"钉住当前线程"，从 goroutine 里钉住的
// 并不是主线程——第一次真跑就是这样崩的（NSException → SIGABRT，栈里是
// cf_macos_status_item_create 从 run() 的 goroutine 里被调用）。
// 因此 run() 看到这个常量就把主 goroutine 让给事件循环，服务侧的收尾搬到另一个 goroutine。
const desktopNeedsMainThread = true
