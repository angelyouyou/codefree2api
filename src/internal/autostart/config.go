// config.go 生成两平台的开机自启配置：Windows 的 Run 值/计划任务参数，
// macOS 的 LaunchAgent plist。
//
// 这里只生产"可被机器验证"的文本与参数，不执行注册/卸载；真正的落盘与
// launchctl/schtasks 调用分别在 launchd.go 与 desktopapp 的平台壳里。
package autostart

import (
	"encoding/xml"
	"errors"
	"fmt"
	"strings"

	"codefree2api/internal/product"
)

// TaskName 是 Windows 计划任务名；macOS 的 Label 独立由 MacOSAgentID 定义。
const TaskName = product.ArtifactPrefix

// Windows 开机自启走注册表"登录时运行"标准键：HKCU 下普通用户可写，
// 不依赖管理员权限，卸载时删值即可；PlanTask（schtasks）留作策略禁写时的退路。
const (
	// RegistryRunKey 是 Run 键的相对路径（HKCU 下）。
	RegistryRunKey = `Software\Microsoft\Windows\CurrentVersion\Run`
	// RegistryRunValueName 是本程序在 Run 键里的值名。
	RegistryRunValueName = product.WindowsAutostartValue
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
	fmt.Fprintf(&b, "  <key>Label</key>\n  <string>%s</string>\n", escape(Label))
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
