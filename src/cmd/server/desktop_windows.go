//go:build desktop && windows

// desktop_windows.go 是 Windows 托盘实现（形态 B）。
//
// 为什么直接用 syscall 调 Win32 而不是引入第三方托盘库：托盘只需要
// Shell_NotifyIcon + 一个隐藏窗口 + 一个消息循环，全部是稳定的 Win32 API；
// 引一个库要多一份 CGO/依赖风险，而这里的体积只有几百行且能静态交叉编译。
//
// 线程约束（Win32 的硬要求）：创建窗口的线程必须自己跑消息循环，且不能被 Go 调度器
// 搬到别的线程上，因此 Run 里先 runtime.LockOSThread 再建窗口，退出前不解锁。
//
// 这个文件的代码只做到"编译通过 + 启动不崩 + 菜单可点"的静态保证；图标是否真的出现在
// 通知区域、点击是否真的打开浏览器，必须在 Windows 桌面上人工验收（TC-WIN-01）。
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows/registry"

	"codefree2api/internal/desktop"
)

// desktopShellBuilt 表示这个二进制是否真的带 GUI 外壳（菜单栏/托盘）。
// 与 build tag 严格一致，是"桌面形态"的唯一判据。
const desktopShellBuilt = true

// Win32 常量（只列本文件用到的）。
const (
	wmDestroy = 0x0002
	wmClose   = 0x0010
	wmCommand = 0x0111

	// trayWindowClass 是托盘宿主窗口的窗口类名。自检与发布包冒烟都靠它找窗口：
	// 找到之后才能往消息队列里投 WM_COMMAND，验证"菜单动作真的会被执行"，
	// 而不是只验证"菜单项长得对"。改这个名字会同时影响两处，所以提成常量。
	trayWindowClass = "CodeFree2APITray"
	wmRButtonUp     = 0x0205
	wmLButtonDbl    = 0x0203
	wmApp           = 0x8000
	trayCallbackID  = wmApp + 1
	// trayEventMask 取 lParam 的低 16 位托盘事件码（WM_* 消息的高 16 位是图标 ID）。
	trayEventMask = 0xffff
	// commandIDMask 取 wParam 的低 16 位命令 ID（高 16 位是通知码，菜单命令恒为 0）。
	commandIDMask = 0xffff

	// taskbarCreatedName 是 Explorer 在任务栏重建后广播的注册消息名。
	// 图标是 Shell 侧的登记项，任务栏一重建（explorer.exe 重启、会话解锁）就全没了；
	// 收到这个消息必须重新 Shell_NotifyIcon(NIM_ADD)，否则用户只能重启程序才找得回图标。
	taskbarCreatedName = "TaskbarCreated"

	nimAdd     = 0x00000000
	nimModify  = 0x00000001
	nimDelete  = 0x00000002
	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString     = 0x00000000
	mfChecked    = 0x00000008
	mfGrayed     = 0x00000001
	mfSeparator  = 0x00000800
	mfByPosition = 0x0400 // GetMenuString/GetMenuState 的"按位置"标志

	tpmRightButton = 0x0002
	tpmReturnCmd   = 0x0100
	tpmNoNotify    = 0x0080

	idiApplication = 32512

	// LoadImageW 相关常量：图标从 .ico 文件加载（IMAGE_ICON + LR_LOADFROMFILE），
	// 尺寸取系统的小图标度量，避免高 DPI 下被拉伸糊掉。
	imageIcon      = 1
	lrLoadFromFile = 0x00000010
	smCxSmIcon     = 49
	smCySmIcon     = 50
	swShowNormal   = 1

	// cpOEMCP 是控制台输出用的 OEM 代码页（中文 Windows = 936）。
	cpOEMCP = 1

	// Win32 菜单图标与位图常量。
	miimBitmap    = 0x00000080
	colorMenuText = 7
	colorGrayText = 17
	dibRGBColors  = 0
	biRGB         = 0
	bitsPerPixel  = 32
	colorMaskByte = 0xff
	shiftGreen    = 8
	shiftBlue     = 16

	// Win10+ 高 DPI 与暗色菜单常量：
	// -4 = DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2；
	// preferredAppModeAllowDark = 1（uxtheme #135 SetPreferredAppMode）。
	dpiAwarenessPerMonitorV2  = ^uintptr(3)
	preferredAppModeAllowDark = 1
)

// Win32 函数（LazyDLL：缺符号时报错而不是启动即崩）。
var (
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	uxtheme  = syscall.NewLazyDLL("uxtheme.dll")

	procRegisterClassEx     = user32.NewProc("RegisterClassExW")
	procCreateWindowEx      = user32.NewProc("CreateWindowExW")
	procDefWindowProc       = user32.NewProc("DefWindowProcW")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procGetMessage          = user32.NewProc("GetMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessage     = user32.NewProc("DispatchMessageW")
	procRegisterWindowMsg   = user32.NewProc("RegisterWindowMessageW")
	procPostQuitMessage     = user32.NewProc("PostQuitMessage")
	procPostMessage         = user32.NewProc("PostMessageW")
	procCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	procAppendMenu          = user32.NewProc("AppendMenuW")
	procTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	procDestroyMenu         = user32.NewProc("DestroyMenu")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procGetCursorPos        = user32.NewProc("GetCursorPos")
	procLoadIcon            = user32.NewProc("LoadIconW")
	procGetModuleHandle     = kernel32.NewProc("GetModuleHandleW")
	procShellNotifyIcon     = shell32.NewProc("Shell_NotifyIconW")
	procShellExecute        = shell32.NewProc("ShellExecuteW")
	procMultiByteToWideChar = kernel32.NewProc("MultiByteToWideChar")
	procMessageBox          = user32.NewProc("MessageBoxW")

	// 自检用的查询接口：能问出"Shell 侧到底有没有这个图标"和"菜单里到底有什么"。
	procLoadImage              = user32.NewProc("LoadImageW")
	procGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	procShellNotifyIconGetRect = shell32.NewProc("Shell_NotifyIconGetRect")
	procGetMenuItemCount       = user32.NewProc("GetMenuItemCount")
	procGetMenuString          = user32.NewProc("GetMenuStringW")
	procGetMenuState           = user32.NewProc("GetMenuState")
	procSetMenuItemInfo        = user32.NewProc("SetMenuItemInfoW")
	procGetSysColor            = user32.NewProc("GetSysColor")
	procCreateDIBSection          = gdi32.NewProc("CreateDIBSection")
	procDeleteObject              = gdi32.NewProc("DeleteObject")
	procSetProcessDpiAwarenessCtx = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware        = user32.NewProc("SetProcessDPIAware")
	procSetPreferredAppMode       = uxtheme.NewProc("#135")
	procFlushMenuThemes           = uxtheme.NewProc("#136")
)

// menuItemInfo 对应 Win32 MENUITEMINFOW（64 位布局）。
type menuItemInfo struct {
	cbSize        uint32
	fMask         uint32
	fType         uint32
	fState        uint32
	wID           uint32
	_             uint32
	hSubMenu      uintptr
	hbmpChecked   uintptr
	hbmpUnchecked uintptr
	dwItemData    uintptr
	dwTypeData    uintptr
	cch           uint32
	_             uint32
	hbmpItem      uintptr
}

// bitmapInfoHeader 对应 Win32 BITMAPINFOHEADER。
type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

// point 对应 Win32 POINT。
type point struct {
	x, y int32
}

// wndClassEx 对应 WNDCLASSEXW（字段顺序与对齐必须与 Win32 完全一致）。
type wndClassEx struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

// msg 对应 Win32 MSG。
type msg struct {
	hwnd     uintptr
	message  uint32
	wParam   uintptr
	lParam   uintptr
	time     uint32
	pt       point
	lPrivate uint32
}

// notifyIconData 对应 NOTIFYICONDATAW（cbSize 由 unsafe.Sizeof 填入）。
type notifyIconData struct {
	cbSize            uint32
	hWnd              uintptr
	uID               uint32
	uFlags            uint32
	uCallbackMessage  uint32
	hIcon             uintptr
	szTip             [128]uint16
	dwState           uint32
	dwStateMask       uint32
	szInfo            [256]uint16
	uTimeoutOrVersion uint32
	szInfoTitle       [64]uint16
	dwInfoFlags       uint32
	guidItem          [16]byte
	hBalloonIcon      uintptr
}

// windowsTray 是 Windows 托盘外壳。
type windowsTray struct {
	cfg  desktopConfig
	mu   sync.Mutex
	auth string
	auto bool

	hwnd uintptr
	// icon 缓存已加载的图标句柄：窗口类与托盘共用同一个，重复 LoadImage 没有意义。
	icon uintptr
	// quit 由 Run 注入，用户选择"退出"时调用，触发进程优雅关闭。
	quit func()
	// actions 把菜单 ID 映射到动作 ID（菜单每次重建时刷新）。
	actions map[uintptr]string
}

// trayInstance 供窗口过程回调访问当前实例（Win32 回调无法带上下文）；
// 单实例锁保证进程内只有一个托盘，因此用一个原子替换的指针是安全的。
var (
	trayInstance   *windowsTray
	trayInstanceMu sync.Mutex
)

// taskbarCreatedMsg 是 RegisterWindowMessageW("TaskbarCreated") 的返回值，0 表示没注册上。
// 注册消息的编号由系统分配（0xC000–0xFFFF 区段），所以必须运行期查，不能写死常量。
var taskbarCreatedMsg uint32

// resolveTaskbarCreatedMessage 取"任务栏已重建"广播消息的编号，取到后缓存。
//
// RegisterWindowMessageW 对同一个名字返回同一个编号且引用计数只增不减，重复调用无副作用；
// 拆成独立函数是为了让测试能验证"真的注册上了"（返回 0 就等于这个健壮性修复是空的）。
func resolveTaskbarCreatedMessage() uint32 {
	if taskbarCreatedMsg != 0 {
		return taskbarCreatedMsg
	}
	name, err := syscall.UTF16PtrFromString(taskbarCreatedName)
	if err != nil {
		return 0
	}
	id, _, _ := procRegisterWindowMsg.Call(uintptr(unsafe.Pointer(name)))
	if id == 0 {
		return 0
	}
	taskbarCreatedMsg = uint32(id)
	return taskbarCreatedMsg
}

// newDesktop 在带 desktop 标签的 Windows 构建里返回真实现。
func newDesktop(cfg desktopConfig) desktopShell {
	return &windowsTray{cfg: cfg, auth: cfg.AuthStatus, auto: cfg.Autostart, actions: map[uintptr]string{}}
}

// Enabled 恒为 true：本构建带托盘。
func (t *windowsTray) Enabled() bool { return true }

// SetAuthStatus 更新授权状态；若托盘已建立则同步刷新提示文字。
func (t *windowsTray) SetAuthStatus(status string) {
	t.mu.Lock()
	t.auth = status
	t.mu.Unlock()
	t.refreshTip()
}

// SetAutostart 更新自启勾选状态。
func (t *windowsTray) SetAutostart(on bool) {
	t.mu.Lock()
	t.auto = on
	t.mu.Unlock()
}

// SetConsoleURL 更新托盘菜单打开的控制台地址。
func (t *windowsTray) SetConsoleURL(url string) {
	t.mu.Lock()
	t.cfg.ConsoleURL = url
	t.mu.Unlock()
}

// Run 建立隐藏窗口与托盘图标，然后跑消息循环直到窗口销毁或 ctx 结束。
func (t *windowsTray) Run(ctx context.Context, quit func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	trayInstanceMu.Lock()
	trayInstance = t
	trayInstanceMu.Unlock()
	defer func() {
		trayInstanceMu.Lock()
		trayInstance = nil
		trayInstanceMu.Unlock()
	}()

	initWindowsUI()

	if err := t.createWindow(); err != nil {
		// 桌面端起不来托盘时退出服务，避免留下无图标、无法通过托盘管理的孤儿后台进程。
		fmt.Fprintf(os.Stderr, "错误：托盘创建失败（%v），退出桌面端。\n", err)
		if quit != nil {
			quit()
		}
		return
	}
	if err := t.addIcon(); err != nil {
		fmt.Fprintf(os.Stderr, "错误：托盘图标添加失败（%v），退出桌面端。\n", err)
		if t.hwnd != 0 {
			_, _, _ = procDestroyWindow.Call(t.hwnd)
			t.hwnd = 0
		}
		if quit != nil {
			quit()
		}
		return
	}

	// ctx 结束时投递 WM_CLOSE，让消息循环自然退出（不能直接 DestroyWindow 跨线程）。
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
		case <-done:
			return
		}
		if t.hwnd != 0 {
			_, _, _ = procPostMessage.Call(t.hwnd, wmClose, 0, 0)
		}
	}()

	t.initActions()
	t.quit = quit
	t.messageLoop()
}

// messageLoop 跑标准 Win32 消息循环，直到收到 WM_QUIT。
func (t *windowsTray) messageLoop() {
	var m msg
	for {
		ret, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 { // 0 = WM_QUIT，-1 = 错误
			return
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// createWindow 注册窗口类并创建一个从不显示的窗口（托盘回调的宿主）。
func (t *windowsTray) createWindow() error {
	hInst, _, _ := procGetModuleHandle.Call(0)
	className, err := syscall.UTF16PtrFromString(trayWindowClass)
	if err != nil {
		return err
	}
	icon := t.iconHandle()
	wc := wndClassEx{
		style:         0,
		lpfnWndProc:   syscall.NewCallback(trayWndProc),
		hInstance:     hInst,
		hIcon:         icon,
		lpszClassName: className,
		hIconSm:       icon,
	}
	wc.cbSize = uint32(unsafe.Sizeof(wc))
	if ret, _, callErr := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); ret == 0 {
		return fmt.Errorf("RegisterClassEx 失败：%v", callErr)
	}
	hwnd, _, callErr := procCreateWindowEx.Call(
		0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(className)),
		0, 0, 0, 0, 0, 0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowEx 失败：%v", callErr)
	}
	t.hwnd = hwnd
	// 注册"任务栏已重建"的广播消息编号：失败不影响托盘，只是 Explorer 重启后图标不回来。
	_ = resolveTaskbarCreatedMessage()
	return nil
}

// iconHandle 返回托盘/窗口图标句柄：优先用内嵌的 .ico，失败才退回系统默认图标。
//
// 写临时文件是刻意的取舍：Win32 要从内存造 HICON 得走 CreateIconFromResourceEx 再自己
// 解析位图与掩码，而 `LoadImageW(..., LR_LOADFROMFILE)` 直接吃 .ico。文件落在数据目录、
// 每次启动覆盖写，退出不清理也没有副作用（下次覆盖）。
//
// 失败一律静默退回默认图标：图标不显示是小事，为它让托盘起不来是大事。
func (t *windowsTray) iconHandle() uintptr {
	if t.icon != 0 {
		return t.icon
	}
	if raw := desktop.TrayICO(); len(raw) > 0 && t.cfg.DataDir != "" {
		if err := os.MkdirAll(t.cfg.DataDir, 0o755); err == nil {
			path := filepath.Join(t.cfg.DataDir, "tray.ico")
			if err := os.WriteFile(path, raw, 0o644); err == nil {
				if p, err := syscall.UTF16PtrFromString(path); err == nil {
					cx, _, _ := procGetSystemMetrics.Call(smCxSmIcon)
					cy, _, _ := procGetSystemMetrics.Call(smCySmIcon)
					icon, _, _ := procLoadImage.Call(0, uintptr(unsafe.Pointer(p)), imageIcon, cx, cy, lrLoadFromFile)
					if icon != 0 {
						t.icon = icon
						return icon
					}
				}
			}
		}
	}
	fallback, _, _ := procLoadIcon.Call(0, uintptr(idiApplication))
	t.icon = fallback
	return fallback
}

// addIcon 把图标放进通知区域，并设置提示文字。
func (t *windowsTray) addIcon() error {
	icon := t.iconHandle()
	data := t.iconData()
	data.uFlags = nifMessage | nifIcon | nifTip
	data.hIcon = icon
	copy(data.szTip[:], syscall.StringToUTF16(t.tipText()))
	if ret, _, callErr := procShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&data))); ret == 0 {
		return callErr
	}
	return nil
}

// removeIcon 幂等移除图标（重复移除无害）。
func (t *windowsTray) removeIcon() {
	if t.hwnd == 0 {
		return
	}
	data := t.iconData()
	_, _, _ = procShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&data)))
}

// reAddIcon 在任务栏重建后重新登记图标并补回提示文字。
//
// 为什么先删再加：Explorer 重启后 Shell 侧未必留下干净状态，NIM_DELETE 对不存在的登记
// 返回失败但无害，先删能保证后面的 NIM_ADD 不会撞 uID 冲突（同一 hWnd+uID 重复添加会失败）。
// 失败一律静默：图标不显示是体验问题，不值得为它在窗口过程里弹错误。
func (t *windowsTray) reAddIcon() {
	if t.hwnd == 0 {
		return
	}
	t.removeIcon()
	if err := t.addIcon(); err != nil {
		return
	}
	t.refreshTip()
}

// iconData 拼出托盘数据结构（每次修改都要重新填，Win32 不保存引用）。
func (t *windowsTray) iconData() notifyIconData {
	var data notifyIconData
	data.cbSize = uint32(unsafe.Sizeof(data))
	data.hWnd = t.hwnd
	data.uID = 1
	data.uCallbackMessage = trayCallbackID
	return data
}

// tipText 是鼠标悬停提示：版本 + 授权状态，用户不必打开控制台就能看出是否已登录。
func (t *windowsTray) tipText() string {
	t.mu.Lock()
	auth := t.auth
	t.mu.Unlock()
	return fmt.Sprintf("CodeFree 2API %s（授权：%s）", t.cfg.Version, desktop.FormatAuthStatus(auth))
}

// refreshTip 把新的提示文字推给通知区域。
func (t *windowsTray) refreshTip() {
	if t.hwnd == 0 {
		return
	}
	data := t.iconData()
	data.uFlags = nifTip
	copy(data.szTip[:], syscall.StringToUTF16(t.tipText()))
	_, _, _ = procShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&data)))
}

// buildHMENU 把菜单模型变成真的 Win32 菜单，并返回"命令 ID → 动作 ID"的映射。
//
// 单独拆出来是为了让 `-desktop-selftest` 能拿同一个 HMENU 去读回来比对：
// 如果自检另写一份构造逻辑，那它证明的只是"另一份代码能跑"，不是"菜单真的是这个样"。
func buildHMENU(menu desktop.Menu) (uintptr, map[uintptr]string) {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return 0, nil
	}
	actions := map[uintptr]string{}
	var id uintptr = 1
	for _, item := range menu.Items {
		if item.Separator {
			_, _, _ = procAppendMenu.Call(hMenu, mfSeparator, 0, 0)
			continue
		}
		flags := uintptr(mfString)
		if item.Disabled {
			flags |= mfGrayed
		}
		if item.Checked {
			flags |= mfChecked
		}
		label, err := syscall.UTF16PtrFromString(item.Label)
		if err != nil {
			continue
		}
		_, _, _ = procAppendMenu.Call(hMenu, flags, id, uintptr(unsafe.Pointer(label)))
		actions[id] = item.ID
		id++
	}
	return hMenu, actions
}

// showMenu 在鼠标位置弹出菜单，并把用户的点击派发出去。
func (t *windowsTray) showMenu() {
	t.mu.Lock()
	menu := menuFor(t.cfg, t.auth, t.auto)
	t.mu.Unlock()

	hMenu, actions := buildHMENU(menu)
	if hMenu == 0 {
		return
	}
	defer func() { _, _, _ = procDestroyMenu.Call(hMenu) }()
	bitmaps := attachMenuIcons(hMenu, menu)
	defer destroyMenuBitmaps(bitmaps)

	t.actions = actions

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// 弹出菜单前必须把窗口置前，否则点击菜单外部时菜单不会消失（Win32 的经典坑）。
	_, _, _ = procSetForegroundWindow.Call(t.hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(hMenu,
		tpmRightButton|tpmReturnCmd|tpmNoNotify,
		uintptr(pt.x), uintptr(pt.y), 0, t.hwnd, 0)
	if cmd != 0 {
		t.dispatch(cmd)
	}
}

// sysColorRGB 读取 Win32 系统颜色并拆出 RGB 分量。
func sysColorRGB(index uintptr) (uint8, uint8, uint8) {
	c, _, _ := procGetSysColor.Call(index)
	return uint8(c & colorMaskByte), uint8((c >> shiftGreen) & colorMaskByte), uint8((c >> shiftBlue) & colorMaskByte)
}

// createMenuBitmap 为指定符号创建 16×16 预乘 BGRA 的 Win32 HBITMAP。
func createMenuBitmap(symbol string, disabled bool) uintptr {
	colorIdx := uintptr(colorMenuText)
	if disabled {
		colorIdx = uintptr(colorGrayText)
	}
	r, g, b := sysColorRGB(colorIdx)
	buf := desktop.RenderMenuIconBGRA(symbol, r, g, b)
	if len(buf) == 0 {
		return 0
	}
	bmi := bitmapInfoHeader{
		biSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		biWidth:       desktop.MenuIconSize,
		biHeight:      -desktop.MenuIconSize,
		biPlanes:      1,
		biBitCount:    bitsPerPixel,
		biCompression: biRGB,
	}
	var bitsPtr unsafe.Pointer
	hBmp, _, _ := procCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&bmi)), dibRGBColors, uintptr(unsafe.Pointer(&bitsPtr)), 0, 0)
	if hBmp == 0 || bitsPtr == nil {
		return 0
	}
	dst := unsafe.Slice((*byte)(bitsPtr), len(buf))
	copy(dst, buf)
	return hBmp
}

// attachMenuIcons 为非勾选菜单项挂载 16×16 透明位图图标，并返回待释放的 HBITMAP 列表。
func attachMenuIcons(hMenu uintptr, menu desktop.Menu) []uintptr {
	var bitmaps []uintptr
	for pos, item := range menu.Items {
		if item.Separator || item.Checked {
			continue
		}
		hBmp := createMenuBitmap(item.Symbol, item.Disabled)
		if hBmp == 0 {
			continue
		}
		mii := menuItemInfo{
			cbSize:   uint32(unsafe.Sizeof(menuItemInfo{})),
			fMask:    miimBitmap,
			hbmpItem: hBmp,
		}
		_, _, _ = procSetMenuItemInfo.Call(hMenu, uintptr(pos), 1, uintptr(unsafe.Pointer(&mii)))
		bitmaps = append(bitmaps, hBmp)
	}
	return bitmaps
}

// destroyMenuBitmaps 释放弹出菜单关闭后不再使用的 GDI HBITMAP 句柄。
func destroyMenuBitmaps(bitmaps []uintptr) {
	for _, hBmp := range bitmaps {
		if hBmp != 0 {
			_, _, _ = procDeleteObject.Call(hBmp)
		}
	}
}

// initWindowsUI 在创建托盘窗口前启用 PerMonitorV2 高 DPI 缩放与 Win10+ 暗色弹出菜单支持。
func initWindowsUI() {
	if procSetProcessDpiAwarenessCtx.Find() == nil {
		_, _, _ = procSetProcessDpiAwarenessCtx.Call(dpiAwarenessPerMonitorV2)
	} else if procSetProcessDPIAware.Find() == nil {
		_, _, _ = procSetProcessDPIAware.Call()
	}
	if procSetPreferredAppMode.Find() == nil {
		_, _, _ = procSetPreferredAppMode.Call(preferredAppModeAllowDark)
	}
	if procFlushMenuThemes.Find() == nil {
		_, _, _ = procFlushMenuThemes.Call()
	}
}

// initActions 在菜单第一次弹出之前就把"命令 ID → 动作"准备好。
//
// 为什么需要：命令表过去只在 showMenu 里填，于是"从未弹出过菜单"的进程收到
// WM_COMMAND 时 dispatch 查不到任何东西——点了没反应，还不报错。真实点击虽然
// 一定先弹菜单，但外部投递的命令（自动化验收、辅助工具）不该依赖这个顺序。
func (t *windowsTray) initActions() {
	menu := menuFor(t.cfg, t.auth, t.auto)
	if hMenu, actions := buildHMENU(menu); hMenu != 0 {
		_, _, _ = procDestroyMenu.Call(hMenu)
		t.actions = actions
	}
}

// dispatch 执行菜单动作。
func (t *windowsTray) dispatch(id uintptr) {
	action, ok := t.actions[id]
	if !ok {
		return
	}
	switch action {
	case desktop.ActionOpenConsole:
		openTarget(t.cfg.ConsoleURL)
	case desktop.ActionPortSettings:
		// 直达控制台「设置」页：菜单是最短路径，不必让用户自己找导航。
		openTarget(t.cfg.ConsoleURL + "#settings")
	case desktop.ActionOpenDataDir:
		openTarget(t.cfg.DataDir)
	case desktop.ActionOpenLog:
		// 与原版托盘的「打开日志」对齐：直接打开日志文件本身，而不是再用资源管理器
		// 定位一次——用户点这一项要的是"看日志内容"，不是"找文件在哪"。
		openTarget(t.cfg.LogPath)
	case desktop.ActionToggleAutostart:
		next := !t.autostartOn()
		if err := setAutostart(t.cfg, next); err != nil {
			fmt.Fprintf(os.Stderr, "警告：设置开机自启失败：%v\n", err)
			return
		}
		t.SetAutostart(next)
	case desktop.ActionQuit:
		_, _, _ = procPostMessage.Call(t.hwnd, wmClose, 0, 0)
		if t.quit != nil {
			t.quit()
		}
	}
}

// autostartOn 读取当前勾选状态。
func (t *windowsTray) autostartOn() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.auto
}

// currentTray 返回当前托盘实例；Win32 回调无法携带上下文，只能读全局。
func currentTray() *windowsTray {
	trayInstanceMu.Lock()
	defer trayInstanceMu.Unlock()
	return trayInstance
}

// isTaskbarCreated 判断消息是否为"任务栏已重建"。
//
// 编号是 RegisterWindowMessageW 在运行期分配的，不能用 case 常量匹配，只能先比对。
func isTaskbarCreated(message uintptr) bool {
	return taskbarCreatedMsg != 0 && uint32(message) == taskbarCreatedMsg
}

// trayWndProc 是隐藏窗口的窗口过程：托盘事件与菜单命令都在这里分发。
func trayWndProc(hwnd, message, wParam, lParam uintptr) uintptr {
	t := currentTray()

	// 这一条必须在 switch 之前：否则它会落到 DefWindowProc，图标就再也不回来了。
	if isTaskbarCreated(message) {
		if t != nil {
			t.reAddIcon()
		}
		return 0
	}

	if handled, ret := handleTrayMessage(t, hwnd, message, wParam, lParam); handled {
		return ret
	}
	ret, _, _ := procDefWindowProc.Call(hwnd, message, wParam, lParam)
	return ret
}

// handleTrayMessage 分发托盘回调、菜单命令与窗口销毁；未识别的消息交给调用方兜底。
func handleTrayMessage(t *windowsTray, hwnd, message, wParam, lParam uintptr) (handled bool, ret uintptr) {
	switch uint32(message) {
	case trayCallbackID:
		if t == nil {
			return true, 0
		}
		handleTrayCallback(t, lParam)
		return true, 0
	case wmCommand:
		if t != nil {
			t.dispatch(wParam & commandIDMask)
		}
		return true, 0
	case wmClose:
		// 外部关闭（系统注销、安装器 taskkill、任务管理器）也要走正常收尾：
		// 只 DestroyWindow 的话消息循环退了、托盘图标没了，但服务进程还在跑——
		// 卸载时就会出现"exe 被占用删不掉"的残目录（真机手工卸载踩过）。
		if t != nil && t.quit != nil {
			t.quit()
		}
		_, _, _ = procDestroyWindow.Call(hwnd)
		return true, 0
	case wmDestroy:
		if t != nil {
			t.removeIcon()
		}
		_, _, _ = procPostQuitMessage.Call(0)
		return true, 0
	}
	return false, 0
}

// handleTrayCallback 处理托盘图标的鼠标事件（低 16 位是事件码，高 16 位是图标 ID）。
func handleTrayCallback(t *windowsTray, lParam uintptr) {
	switch uint32(lParam) & trayEventMask {
	case wmRButtonUp:
		t.showMenu()
	case wmLButtonDbl:
		openTarget(t.cfg.ConsoleURL)
	}
}

// openTarget 用系统默认程序打开 URL 或目录（"打开控制台"与"打开数据目录"的唯一出口）。
//
// 为什么是变量：这样测试可以把它换成一个"记账"的函数，断言 dispatch 确实把**正确的目标**
// 送到了 Shell——这一步过去是空的（菜单项读回来对、命令表也在，但没人证明点下去之后
// 送出去的是哪个字符串）。换成记账函数还避免了两件副作用：不打断正在用机器的人，
// 也不会让 CI 里凭空多出浏览器窗口。
var openTarget = shellExecuteOpen

// shellExecuteOpen 真正调用 ShellExecuteW(verb="open", target)。
//
// 参数用 SW_SHOWNORMAL：目标是 URL 时由默认浏览器接管，是目录时由资源管理器接管。
// 返回的错误被忽略是有意的——ShellExecuteW 的返回值语义按动词与目标而变（>32 才算成功），
// 失败时通常等于"系统里没有关联程序"，此处无法补救，只能不阻断服务。
func shellExecuteOpen(target string) {
	if target == "" {
		return
	}
	verb, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return
	}
	file, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return
	}
	_, _, _ = procShellExecute.Call(0, uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)), 0, 0, swShowNormal)
}

// startupScriptPath 返回"启动"文件夹中自启脚本的路径。
//
// 为什么还需要这条路：`schtasks /Create /SC ONLOGON` 在受管机器上可能返回
// "Access is denied"（实测本机普通用户即为如此）。而把脚本放进当前用户的
// "启动"文件夹**不需要任何权限**，是最稳的兜底。
func startupScriptPath() (string, error) {
	base, err := os.UserConfigDir() // Windows 上就是 %APPDATA%
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "Microsoft", "Windows", "Start Menu", "Programs", "Startup", "codefree2api.cmd"), nil
}

// startupScriptContent 生成 .cmd 内容：用 start 拉起 GUI 程序，避免留下控制台窗口。
func startupScriptContent(exe string) string {
	return "@echo off" + "\r\n" +
		"rem 由 CodeFree 2API 的托盘菜单生成；删除本文件即可关闭开机自启。" + "\r\n" +
		`start "" "` + exe + `" -desktop` + "\r\n"
}

// fileExists 判断路径是否为已存在的普通文件。
func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// autostartEnabled 在注册表 Run 值、计划任务、启动脚本任一处存在时视为已开启。
func autostartEnabled(_ string) bool {
	if on, _ := registryAutostartOn(); on {
		return true
	}
	if exec.Command("schtasks.exe", desktop.ScheduledTaskQueryArgs()...).Run() == nil {
		return true
	}
	path, err := startupScriptPath()
	return err == nil && fileExists(path)
}

// setAutostart 优先写注册表 Run 键；写不了再退计划任务，最后退"启动"文件夹脚本。
//
// 顺序：注册表 > 计划任务 > 启动文件夹。理由：
//   - HKCU\...\Run 是 Windows 的登录自启标准位，普通用户可写、卸载删值即清理，
//     不依赖管理员权限；
//   - 受管机器可能用组策略禁写 Run，这时 schtasks 仍可能可用（反之亦然），所以两条都留；
//   - 启动文件夹不需要任何权限，是最后兜底。
//
// 每一次降级都往 stderr 写一行，免得用户以为"勾了自启但其实没生效"。
func setAutostart(cfg desktopConfig, on bool) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("无法确定自身路径：%w", err)
	}
	if on {
		if err := setRegistryAutostart(exe); err == nil {
			return nil
		} else {
			fmt.Fprintf(os.Stderr, "提示：注册表 Run 键写入被拒绝（%v），改用计划任务。\n", err)
		}
		if err := createTask(exe, cfg.DataDir); err == nil {
			return nil
		} else {
			fmt.Fprintf(os.Stderr, "提示：计划任务创建被拒绝（%v），改用"+"\u201c"+"启动"+"\u201d"+`文件夹脚本。`+"\n", err)
		}
		return writeStartupScript(exe)
	}
	runErr := clearRegistryAutostart()
	taskErr := deleteTask()
	scriptErr := removeStartupScript()
	if runErr == nil || taskErr == nil || scriptErr == nil {
		return nil
	}
	return fmt.Errorf("关闭开机自启失败：注册表：%v；计划任务：%v；启动脚本：%v", runErr, taskErr, scriptErr)
}

// registryAutostartOn 读 HKCU Run 键，判断本程序的值是否存在。
func registryAutostartOn() (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, desktop.RegistryRunKey, registry.QUERY_VALUE)
	if err != nil {
		return false, err
	}
	defer key.Close()
	data, _, err := key.GetStringValue(desktop.RegistryRunValueName)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(data) != "", nil
}

// setRegistryAutostart 写入 Run 值；路径含空格时靠 RegistryRunValue 的引号保命。
func setRegistryAutostart(exe string) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, desktop.RegistryRunKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue(desktop.RegistryRunValueName,
		desktop.RegistryRunValue(exe, autostartLaunchArg))
}

// clearRegistryAutostart 删除 Run 值；值本不存在不算错误。
func clearRegistryAutostart() error {
	key, err := registry.OpenKey(registry.CURRENT_USER, desktop.RegistryRunKey, registry.SET_VALUE)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer key.Close()
	if err := key.DeleteValue(desktop.RegistryRunValueName); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// createTask 创建登录自启计划任务。
func createTask(exe, dataDir string) error {
	args, err := desktop.ScheduledTaskArgs(desktop.AutostartSpec{
		ProgramPath: exe,
		DataDir:     dataDir,
		ExtraArgs:   []string{"-desktop"},
	})
	if err != nil {
		return err
	}
	out, err := exec.Command("schtasks.exe", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("schtasks /Create 失败：%v（输出：%s）", err, trimOutput(out))
	}
	return nil
}

// deleteTask 删除计划任务；任务本不存在不算错误。
func deleteTask() error {
	out, err := exec.Command("schtasks.exe", desktop.ScheduledTaskDeleteArgs()...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("schtasks /Delete 失败：%v（输出：%s）", err, trimOutput(out))
	}
	return nil
}

// writeStartupScript 把自启脚本写进当前用户的"启动"文件夹。
func writeStartupScript(exe string) error {
	path, err := startupScriptPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("创建启动文件夹失败：%w", err)
	}
	if err := os.WriteFile(path, []byte(startupScriptContent(exe)), 0o644); err != nil {
		return fmt.Errorf("写入启动脚本失败：%w", err)
	}
	return nil
}

// removeStartupScript 删除启动脚本；不存在不算错误。
func removeStartupScript() error {
	path, err := startupScriptPath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// trimOutput 把 schtasks 输出压成一行，避免警告里出现多行乱码。
func trimOutput(out []byte) string {
	text := decodeConsole(out)
	if len(text) > 200 {
		text = text[:200] + "…"
	}
	text = strings.ReplaceAll(text, "\r", " ")
	return strings.ReplaceAll(text, "\n", " ")
}

// decodeConsole 把子进程输出从控制台代码页转成 UTF-8。
//
// schtasks.exe 的输出是当前代码页编码（中文 Windows 是 CP936），直接当 UTF-8 打印会得到
// "����: �ܾ����ʡ�"。用户看到的正是这条提示——自启被组策略拒绝时，它得能读懂。
//
// 已经合法的 UTF-8 原样返回，避免把 Go 自己拼的 UTF-8 文本再转一遍。
func decodeConsole(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	if utf8.Valid(raw) {
		return string(raw)
	}
	n, _, _ := procMultiByteToWideChar.Call(
		uintptr(cpOEMCP), 0,
		uintptr(unsafe.Pointer(&raw[0])), uintptr(len(raw)),
		0, 0,
	)
	if n == 0 {
		return string(raw)
	}
	buf := make([]uint16, n)
	if r, _, _ := procMultiByteToWideChar.Call(
		uintptr(cpOEMCP), 0,
		uintptr(unsafe.Pointer(&raw[0])), uintptr(len(raw)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(n),
	); r == 0 {
		return string(raw)
	}
	return string(utf16.Decode(buf))
}

// showDesktopStartupError 在无控制台的 Windows 桌面端弹窗提示致命启动错误。
func showDesktopStartupError(title, message string) {
	const mbOKIconError = 0x00000000 | 0x00000010
	tPtr, err1 := syscall.UTF16PtrFromString(title)
	mPtr, err2 := syscall.UTF16PtrFromString(message)
	if err1 != nil || err2 != nil {
		return
	}
	_, _, _ = procMessageBox.Call(0, uintptr(unsafe.Pointer(mPtr)), uintptr(unsafe.Pointer(tPtr)), mbOKIconError)
}

// desktopNeedsMainThread 说明桌面端是否**必须**在进程主线程上跑。
// Windows 的窗口消息循环可以在任意 OS 线程上运行（Run 里自己 LockOSThread 即可），
// 所以这里是 false，run() 照旧用 goroutine 起托盘。
const desktopNeedsMainThread = false
