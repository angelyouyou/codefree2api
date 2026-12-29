// menu.go 定义与平台无关的桌面端菜单模型。
//
// 为什么把菜单"数据化"：Windows 托盘用 Win32 菜单 API、macOS 菜单栏用 NSMenu，
// 两套 GUI 代码没法共用，但**菜单内容与顺序**必须一致（否则同一个产品在两个平台
// 长得不一样）。把菜单抽成 []Item 后，两端只需实现"把这组数据画出来"，
// 内容本身可以在任何平台上用单元测试锁死——这也是 CI 能覆盖到的部分。
package desktop

import (
	"strings"
)

// 菜单动作 ID。GUI 层只认这些字符串，不认具体控件，便于两端实现与测试断言。
const (
	// ActionOpenConsole 打开控制台首页。
	ActionOpenConsole = "open_console"
	// ActionPortSettings 打开控制台的「设置」页（桌面端端口自动/手动）。
	ActionPortSettings = "port_settings"
	// ActionOpenDataDir 打开数据目录（日志与留档库所在处）。
	ActionOpenDataDir = "open_data_dir"
	// ActionOpenLog 直接用系统默认程序打开日志文件（与原版托盘的「打开日志」对齐）。
	ActionOpenLog = "open_log"
	// ActionToggleAutostart 切换开机自启。
	ActionToggleAutostart = "toggle_autostart"
	// ActionQuit 退出程序。
	ActionQuit = "quit"
	// IDStatus 是"授权状态"那一行的只读 ID。
	IDStatus = "status"
	// IDVersion 是"版本"那一行的只读 ID。
	IDVersion = "version"
)

// Item 是一个菜单项；Separator 为真时其余字段被忽略。
type Item struct {
	// ID 是动作 ID（见 Action* 常量）；只读项用 IDStatus。
	ID string
	// Label 是显示文案（简体中文）。
	Label string
	// Symbol 是图标的平台无关标识：macOS 侧直接当 SF Symbol 名用（系统符号不可用时
	// 静默不画图标），Windows 侧忽略（Win32 原生菜单没有图标位，加图标要另做位图资源）。
	//
	// 不用"绑定具体图片"的原因：图标是表现层资源，换一套图标不该动菜单模型与测试。
	Symbol string
	// Disabled 为真时该项置灰不可点。
	Disabled bool
	// Checked 为真时显示勾选（仅"开机自启"使用）。
	Checked bool
	// Separator 为真时表示一条分隔线。
	Separator bool
}

// Menu 是一份完整菜单，顺序即显示顺序。
type Menu struct {
	// Items 按显示顺序排列。
	Items []Item
}

// FormatAuthStatus 将内部授权状态枚举格式化为菜单与悬停提示使用的中文文案。
func FormatAuthStatus(authStatus string) string {
	switch strings.ToLower(strings.TrimSpace(authStatus)) {
	case "authorized", "environment":
		return "已授权"
	case "missing", "unauthenticated":
		return "未授权"
	case "expired":
		return "已过期"
	case "", "unknown":
		return "未知"
	default:
		return strings.TrimSpace(authStatus)
	}
}

// BuildMenu 按当前运行状态生成菜单。
//
// 顺序固定为：打开页面 → 打开数据目录 → 打开日志 → 系统设置… → 分隔线 → 授权状态（置灰）
// → 版本（置灰）→ 开机自启（可勾选）→ 分隔线 → 退出。
func BuildMenu(consoleURL, logPath, authStatus string, autostart bool, version ...string) Menu {
	status := FormatAuthStatus(authStatus)
	ver := "dev"
	if len(version) > 0 && strings.TrimSpace(version[0]) != "" {
		ver = strings.TrimSpace(version[0])
	}
	// consoleURL 仍保留在签名里：调用方不必为了"菜单不显示地址"而改装配代码，
	// 将来若要做"复制地址"菜单项也能直接复用。
	return Menu{Items: []Item{
		{ID: ActionOpenConsole, Label: "打开页面", Symbol: "globe"},
		{ID: ActionOpenDataDir, Label: "打开数据目录", Symbol: "folder"},
		{ID: ActionOpenLog, Label: "打开日志", Symbol: "doc.text", Disabled: strings.TrimSpace(logPath) == ""},
		{ID: ActionPortSettings, Label: "系统设置…", Symbol: "gearshape"},
		{Separator: true},
		{ID: IDStatus, Label: "授权状态：" + status, Symbol: "person.crop.circle", Disabled: true},
		{ID: IDVersion, Label: "版本：" + ver, Symbol: "info.circle", Disabled: true},
		{ID: ActionToggleAutostart, Label: "开机自动启动", Symbol: "arrow.clockwise.circle", Checked: autostart},
		{Separator: true},
		{ID: ActionQuit, Label: "退出", Symbol: "xmark.circle"},
	}}
}
