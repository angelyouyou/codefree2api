//go:build desktop && windows

// desktop_win_ffi_windows.go 集中声明 Windows 托盘所需的 Win32 DLL、过程句柄、常量与结构体。
package desktopapp

import (
	"syscall"

	"codefree2api/internal/product"
)

// Win32 消息、托盘、菜单与高 DPI / 暗色模式常量。
const (
	wmDestroy = 0x0002
	wmClose   = 0x0010
	wmCommand = 0x0111

	// trayWindowClass 是托盘宿主窗口的窗口类名（自检与冒烟共用）。
	trayWindowClass = product.ProductID + "Tray"
	wmRButtonUp     = 0x0205
	wmLButtonDbl    = 0x0203
	wmApp           = 0x8000
	trayCallbackID  = wmApp + 1
	trayEventMask   = 0xffff
	commandIDMask   = 0xffff

	// taskbarCreatedName 是 Explorer 在任务栏重建后广播的注册消息名。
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
	mfByPosition = 0x0400

	tpmRightButton = 0x0002
	tpmReturnCmd   = 0x0100
	tpmNoNotify    = 0x0080

	idiApplication = 32512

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

	procLoadImage                 = user32.NewProc("LoadImageW")
	procGetSystemMetrics          = user32.NewProc("GetSystemMetrics")
	procShellNotifyIconGetRect    = shell32.NewProc("Shell_NotifyIconGetRect")
	procGetMenuItemCount          = user32.NewProc("GetMenuItemCount")
	procGetMenuString             = user32.NewProc("GetMenuStringW")
	procGetMenuState              = user32.NewProc("GetMenuState")
	procSetMenuItemInfo           = user32.NewProc("SetMenuItemInfoW")
	procGetSysColor               = user32.NewProc("GetSysColor")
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
