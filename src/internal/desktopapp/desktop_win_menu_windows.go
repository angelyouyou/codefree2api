//go:build desktop && windows

// desktop_win_menu_windows.go 负责 Windows 托盘弹出菜单构建、16×16 图标挂载、高 DPI 与暗色菜单初始化。
package desktopapp

import (
	"syscall"
	"unsafe"

	"codefree2api/internal/desktop"
)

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
