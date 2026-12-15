// menu.go 定义与平台无关的桌面端模型：菜单项、自启配置与两平台的自启描述。
//
// 为什么把菜单"数据化"：Windows 托盘用 Win32 菜单 API、macOS 菜单栏用 NSMenu，
// 两套 GUI 代码没法共用，但**菜单内容与顺序**必须一致（否则同一个产品在两个平台
// 长得不一样）。把菜单抽成 []Item 后，两端只需实现"把这组数据画出来"，
// 内容本身可以在任何平台上用单元测试锁死——这也是 CI 能覆盖到的部分。
package desktop

import (
	"encoding/xml"
	"errors"
	"fmt"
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

// TaskName 是 Windows 计划任务名，也是 macOS launchd 的 Label 后缀来源。
const TaskName = "codefree2api"

// Windows 开机自启走注册表"登录时运行"标准键：HKCU 下普通用户可写，
// 不依赖管理员权限，卸载时删值即可；PlanTask（schtasks）留作策略禁写时的退路。
const (
	// RegistryRunKey 是 Run 键的相对路径（HKCU 下）。
	RegistryRunKey = `Software\Microsoft\Windows\CurrentVersion\Run`
	// RegistryRunValueName 是本程序在 Run 键里的值名。
	RegistryRunValueName = "CodeFree2API"
)

// RegistryRunValue 生成 Run 键的数据：带引号的可执行路径 + 额外参数。
//
// 引号不能省：路径含空格（如 C:\Program Files\...）时，Windows 会把空格前的
// 片段当命令、后面的当参数。这里不用 strconv.Quote——它会把反斜杠转义成 \\，
// 写进注册表就成了非法路径。
func RegistryRunValue(exe string, extraArgs ...string) string {
	parts := make([]string, 0, len(extraArgs)+1)
	parts = append(parts, `"`+exe+`"`)
	parts = append(parts, extraArgs...)
	return strings.Join(parts, " ")
}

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
	case "authorized":
		return "已授权"
	case "missing":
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
// 顺序固定为：打开 CodeFree 2API 页面 → 系统设置… → 打开数据目录 → 打开日志 → 分隔线 → 授权状态（置灰）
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
		{ID: ActionOpenConsole, Label: "打开CodeFree 2API页面", Symbol: "globe"},
		{ID: ActionPortSettings, Label: "系统设置…", Symbol: "gearshape"},
		{ID: ActionOpenDataDir, Label: "打开数据目录", Symbol: "folder"},
		{ID: ActionOpenLog, Label: "打开日志", Symbol: "doc.text", Disabled: strings.TrimSpace(logPath) == ""},
		{Separator: true},
		{ID: IDStatus, Label: "授权状态：" + status, Symbol: "person.crop.circle", Disabled: true},
		{ID: IDVersion, Label: "版本：" + ver, Symbol: "info.circle", Disabled: true},
		{ID: ActionToggleAutostart, Label: "开机自动启动", Symbol: "arrow.clockwise.circle", Checked: autostart},
		{Separator: true},
		{ID: ActionQuit, Label: "退出", Symbol: "xmark.circle"},
	}}
}

// AutostartSpec 是"把本程序注册成登录自启"所需的最小信息。
type AutostartSpec struct {
	// ProgramPath 是可执行文件的绝对路径（调用方负责解析符号链接）。
	ProgramPath string
	// DataDir 用于放 launchd 的 stdout/stderr 日志。
	DataDir string
	// ExtraArgs 是附加命令行参数（桌面形态应带 -desktop）。
	ExtraArgs []string
}

// validate 检查必填项；错误信息直接给用户看，所以写清"该填什么"。
func (s AutostartSpec) validate() error {
	if strings.TrimSpace(s.ProgramPath) == "" {
		return errors.New("自启配置缺少可执行文件路径（ProgramPath 不能为空）")
	}
	if strings.TrimSpace(s.DataDir) == "" {
		return errors.New("自启配置缺少数据目录（DataDir 不能为空）")
	}
	return nil
}

// LaunchdPlist 生成 macOS 的 launchd 属性列表（LaunchAgent）。
//
// 选 LaunchAgent（~/Library/LaunchAgents）而不是 LaunchDaemon：网关是当前用户的程序，
// 数据目录与授权文件都在用户目录下，跑成系统守护进程会直接读不到凭据。
// KeepAlive 用 SuccessfulExit=false 而不是 true：正常退出（用户在托盘选"退出"）不该被
// launchd 立刻拉起——那会变成"点了退出又自己回来"的灵异现象。
func LaunchdPlist(spec AutostartSpec) (string, error) {
	if err := spec.validate(); err != nil {
		return "", err
	}
	args := append([]string{spec.ProgramPath}, spec.ExtraArgs...)
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString("<plist version=\"1.0\">\n<dict>\n")
	fmt.Fprintf(&b, "  <key>Label</key>\n  <string>%s</string>\n", escape("com."+TaskName+".agent"))
	b.WriteString("  <key>ProgramArguments</key>\n  <array>\n")
	for _, arg := range args {
		fmt.Fprintf(&b, "    <string>%s</string>\n", escape(arg))
	}
	b.WriteString("  </array>\n")
	b.WriteString("  <key>RunAtLoad</key>\n  <true/>\n")
	b.WriteString("  <key>KeepAlive</key>\n  <dict>\n    <key>SuccessfulExit</key>\n    <false/>\n  </dict>\n")
	fmt.Fprintf(&b, "  <key>StandardOutPath</key>\n  <string>%s</string>\n", escape(spec.DataDir+"/launchd.out.log"))
	fmt.Fprintf(&b, "  <key>StandardErrorPath</key>\n  <string>%s</string>\n", escape(spec.DataDir+"/launchd.err.log"))
	b.WriteString("</dict>\n</plist>\n")
	return b.String(), nil
}

// ScheduledTaskArgs 生成 Windows `schtasks.exe` 的参数（不含 schtasks 自身）。
//
// 用 ONLOGON + 当前用户：与 macOS 的 LaunchAgent 语义对齐，都不需要管理员权限，
// 也都只在用户登录后启动。TR 里必须自己带引号——schtasks 不会替我们加，
// 路径含空格时（Program Files）不加会直接失败。
func ScheduledTaskArgs(spec AutostartSpec) ([]string, error) {
	if err := spec.validate(); err != nil {
		return nil, err
	}
	command := quoteWindows(append([]string{spec.ProgramPath}, spec.ExtraArgs...))
	return []string{"/Create", "/TN", TaskName, "/TR", command, "/SC", "ONLOGON", "/RL", "LIMITED", "/F"}, nil
}

// ScheduledTaskDeleteArgs 生成删除计划任务的参数。
func ScheduledTaskDeleteArgs() []string {
	return []string{"/Delete", "/TN", TaskName, "/F"}
}

// ScheduledTaskQueryArgs 生成查询计划任务的参数（用于判断"是否已开启自启"）。
func ScheduledTaskQueryArgs() []string {
	return []string{"/Query", "/TN", TaskName}
}

// quoteWindows 拼出一条带引号的命令行：整体加引号，内部引号转义。
func quoteWindows(parts []string) string {
	quoted := make([]string, 0, len(parts))
	for _, part := range parts {
		quoted = append(quoted, `"`+strings.ReplaceAll(part, `"`, `\"`)+`"`)
	}
	return strings.Join(quoted, " ")
}

// escape 用 XML 实体转义，避免路径里的 & < > 破坏 plist。
func escape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
