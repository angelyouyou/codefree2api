// desktop.go 定义桌面端（托盘 / 菜单栏）的接口与运行参数。
//
// 形态 A（纯服务）与形态 B（桌面端）共用同一份业务代码，差别只在这层：
// 形态 B 会额外起一个 GUI 事件循环，退出、自启、打开控制台都从菜单触发。
// 因此接口刻意做得很小——GUI 代码最容易失控，能不管业务就不管业务。
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"

	"codefree2api/internal/desktop"
	"codefree2api/internal/platform"
)

// errDesktopUnavailable 表示当前构建不含桌面端，自启等 GUI 操作无法执行。
var errDesktopUnavailable = errors.New("当前构建不含桌面端（Windows 需 -tags desktop）")

// desktopShellEnabled 决定这次运行是否按桌面形态接管端口与设置页。
//
// 默认值来自 build tags（desktopShellBuilt），与"菜单栏/托盘是否真的存在"同一个判据；
// 不能改用 -desktop 参数判断——双击 .app、安装器创建的快捷方式里该参数一旦漏写，
// 菜单还在、设置页却说"不是桌面形态"，想改端口的人会直接卡住。
//
// 测试构建（不带 desktop 标签）把它临时置 true，覆盖纯逻辑分支，见 desk_settings_test.go。
var desktopShellEnabled = desktopShellBuilt

// desktopConfig 是外壳的启动参数，全部由 run 在监听成功后填充。
type desktopConfig struct {
	// ConsoleURL 是控制台首页地址，菜单里"打开 CodeFree 2API 页面"用它。
	ConsoleURL string
	// DataDir 是数据目录，"打开数据目录"与自启日志用它。
	DataDir string
	// LogPath 是日志文件路径；为空表示日志只输出到终端，菜单里的「打开日志」置灰。
	LogPath string
	// AuthStatus 是启动时的授权状态（authorized / missing / expired…）。
	AuthStatus string
	// Autostart 是启动时是否已注册开机自启。
	Autostart bool
	// Version 显示在提示文字里，便于用户确认跑的是哪个版本。
	Version string
}

// desktopShell 是桌面端的最小接口。
//
// Run 必须阻塞到 ctx 结束或用户选择退出；实现方不得在 Run 里做业务初始化，
// 也不得因为 GUI 失败而让整个进程退出——服务本身比图标重要。
type desktopShell interface {
	// Enabled 表示本构建是否真的带 GUI；false 时调用方既不启动也不打印提示。
	Enabled() bool
	// Run 运行 GUI 事件循环，用户选择退出时调用 quit。
	Run(ctx context.Context, quit func())
	// SetAuthStatus 更新授权状态展示（登录/登出后刷新）。
	SetAuthStatus(status string)
	// SetAutostart 更新自启状态展示（切换后刷新勾选）。
	SetAutostart(on bool)
	// SetConsoleURL 在热切换端口后更新菜单打开的控制台地址。
	SetConsoleURL(url string)
}

// consoleURL 由监听地址拼出可点开的控制台地址。
//
// 监听在 0.0.0.0 时不能把 0.0.0.0 塞进浏览器（多数系统打不开），换成回环地址；
// 端口取实际监听值，避免 -listen-addr :0 时菜单里指向一个不存在的端口。
func consoleURL(listenAddr, advertised string) string {
	if advertised != "" {
		return advertised
	}
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return "http://" + listenAddr + "/console/"
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/console/"
}

// menuFor 把当前状态变成菜单数据；两端 GUI 实现都只调用它，保证内容一致。
func menuFor(cfg desktopConfig, authStatus string, autostart bool) desktop.Menu {
	return desktop.BuildMenu(cfg.ConsoleURL, cfg.LogPath, authStatus, autostart, cfg.Version)
}

// 桌面端自检的退出码。单独定义在不带构建标签的文件里，是因为三个平台都要用：
// Windows 托盘返回 0/1，其他平台返回 3（不支持），调用方据此区分"通过/失败/跳过"。
//
// 3 必须独立于 1：环境本身不具备条件（服务/Session 0、无通知区域、非 Windows）时，
// 报"跳过"才是实话；混进"失败"会让 CI 在无头机器上永远红，进而被人为忽略。
const (
	desktopSelfTestOK          = 0
	desktopSelfTestFailed      = 1
	desktopSelfTestUnsupported = 3
)

// -print-autostart 支持的输出格式。
//
// 提成常量而不是散落的字符串字面量：格式名同时出现在参数解析、switch 分发与错误提示里，
// 拼错一处就会得到"未知格式"——而这条路径正是部署脚本依赖的。
const (
	autostartFormatPlist    = "plist"
	autostartFormatSchtasks = "schtasks"
	autostartFormatRun      = "run"
	autostartFormatStatus   = "status"
)

// autostartLaunchArg 是写入自启配置的"以桌面形态启动"参数。
//
// 自启的意义是让用户看到托盘/菜单栏，所以必须带 -desktop；打包脚本导出的配置
// 与程序内菜单写下的配置因此完全一致。
const autostartLaunchArg = "-desktop"

// desktopModeRequested 判断用户是否显式要求桌面形态（`-desktop` / `--desktop`）。
//
// 用途只有一个：在**没有桌面端的构建**里给出明确提示。否则 macOS 用户双击 .app、
// 或有人带着 -desktop 跑无标签构建时，会以为"托盘在后台"，其实什么都没有。
func desktopModeRequested(args []string) bool {
	for _, arg := range args {
		switch arg {
		case "-desktop", "--desktop", "-desktop=true", "--desktop=true":
			return true
		}
	}
	return false
}

// maybeRunDesktopSelfTest 处理 `-desktop-selftest`：跑完就退出，不起服务、不读配置。
//
// 放在配置加载之前，理由和 `-print-autostart` 一样：自检的是外壳本身，
// 配置坏了也应该能自检。真正的自检逻辑按平台分流（desktop_selftest_{windows,stub}.go）。
func maybeRunDesktopSelfTest(args []string, stdout, stderr io.Writer) (bool, int) {
	for _, arg := range args {
		switch arg {
		case "-desktop-selftest", "--desktop-selftest":
			return true, runDesktopSelfTest(stdout, stderr)
		}
	}
	return false, 0
}

// autostartOptions 是 `-print-autostart` 家族参数的解析结果。
type autostartOptions struct {
	// format 是输出格式（plist / schtasks / status）；空表示没请求导出。
	format string
	// dataDir 是自启配置里要写入的数据目录。
	dataDir string
	// apply 是 `-apply-autostart on|off` 的取值；空表示不执行写法。
	apply string
	// exePath 是自启配置里的可执行文件路径；空表示取当前进程。
	exePath string
}

// parseAutostartOptions 扫描参数，规则与旧实现逐字一致。
//
// 这里唯一的特例是 `-print-autostart` 本身：它后面可以跟格式，也可以直接跟别的开关，
// 因此"下一个参数以 - 开头时不消费它，格式回落到 plist"。其余带值开关照旧无条件
// 消费下一个参数（即使它长得像开关）——那是历史行为，改掉会让现有脚本语义变化。
func parseAutostartOptions(args []string) autostartOptions {
	var opts autostartOptions
	valueFlags := []struct {
		name string
		dst  *string
	}{
		{"data-dir", &opts.dataDir},
		{"apply-autostart", &opts.apply},
		{"exe", &opts.exePath},
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if value, hasValue, ok := matchFlag(arg, "print-autostart"); ok {
			if !hasValue {
				// 单独出现：只有下一个参数不是选项时才把它当格式，否则按默认 plist。
				if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
					value, i = consumeNext(args, i)
				} else {
					value = autostartFormatPlist
				}
			}
			opts.format = value
			continue
		}
		for _, slot := range valueFlags {
			value, hasValue, ok := matchFlag(arg, slot.name)
			if !ok {
				continue
			}
			if !hasValue {
				value, i = consumeNext(args, i)
			}
			*slot.dst = value
			break
		}
	}
	return opts
}

// printAutostartIfRequested 处理 `-print-autostart plist|schtasks`。
//
// 支持 plist / schtasks / status 三种输出。
//
// 存在的理由：自启配置有两个使用方——程序内菜单（点击后调 schtasks/launchctl）与
// 打包/部署脚本（.app 里的 LaunchAgent、安装包里的计划任务）。如果脚本自己拼一份，
// 两份必然漂移（改个参数只改一边）。让脚本向二进制要配置，只有一个真相来源。
func printAutostartIfRequested(args []string, stdout, stderr io.Writer) (bool, int) {
	opts := parseAutostartOptions(args)
	if opts.format == "" && opts.apply == "" {
		return false, exitOK
	}
	if opts.apply != "" {
		return true, runAutostartApply(opts, stdout, stderr)
	}
	return true, printAutostartConfig(opts, stdout, stderr)
}

// runAutostartApply 执行 `-apply-autostart on|off`，返回退出码。
func runAutostartApply(opts autostartOptions, stdout, stderr io.Writer) int {
	// 数据目录先于取值校验解析：保持旧实现的副作用顺序（DataDir 可能触达文件系统）。
	dataDir := opts.dataDir
	if dataDir == "" {
		dataDir = defaultDataDir()
	}
	on, valid := parseAutostartToggle(opts.apply)
	if !valid {
		fmt.Fprintf(stderr, "参数无效：-apply-autostart 只接受 on / off，收到 %q\n", opts.apply)
		return exitConfig
	}
	if err := applyAutostart(dataDir, on); err != nil {
		fmt.Fprintf(stderr, "设置开机自启失败：%v\n", err)
		return exitConfig
	}
	fmt.Fprintf(stdout, "开机自启已%s\n", autostartStateLabel(on))
	return exitOK
}

// parseAutostartToggle 把命令行里的 on/off 写法归一成 bool。
//
// 接受 on/true/1 与 off/false/0 两组写法：脚本作者习惯用 on/off，
// 而环境变量与配置文件那边习惯用 true/false，两者都认可以减少"照抄文档却报参数无效"。
func parseAutostartToggle(value string) (on, valid bool) {
	switch value {
	case "on", "true", "1":
		return true, true
	case "off", "false", "0":
		return false, true
	}
	return false, false
}

// autostartStateLabel 返回写给人看的结果文案。
func autostartStateLabel(on bool) string {
	if on {
		return "开启"
	}
	return "关闭"
}

// defaultDataDir 取平台默认数据目录；取不到时返回空串，由 applyAutostart 给出可读错误。
func defaultDataDir() string {
	if dir, _, err := platform.DataDir(); err == nil {
		return dir
	}
	return ""
}

// printAutostartConfig 输出指定格式的自启配置（plist / schtasks / status）。
func printAutostartConfig(opts autostartOptions, stdout, stderr io.Writer) int {
	dataDir, exePath, ok := resolveAutostartTargets(opts.dataDir, opts.exePath, stderr)
	if !ok {
		return exitConfig
	}
	spec := desktop.AutostartSpec{
		ProgramPath: exePath,
		DataDir:     dataDir,
		ExtraArgs:   []string{autostartLaunchArg},
	}
	switch opts.format {
	case autostartFormatPlist:
		return printLaunchdPlist(spec, stdout, stderr)
	case autostartFormatStatus:
		printAutostartStatus(dataDir, stdout)
		return exitOK
	case autostartFormatSchtasks:
		return printScheduledTask(spec, stdout, stderr)
	case autostartFormatRun:
		printRegistryRun(spec, stdout)
		return exitOK
	default:
		fmt.Fprintf(stderr, "未知格式 %q：只支持 plist / schtasks / run / status\n", opts.format)
		return exitConfig
	}
}

// resolveAutostartTargets 补齐可执行路径与数据目录。
//
// 顺序与旧实现一致：先确定自身路径（失败直接报错），再回退数据目录。
// 自身路径取不到时不猜：写进自启配置的路径错了，开机只会静默不启动。
func resolveAutostartTargets(dataDir, exePath string, stderr io.Writer) (string, string, bool) {
	if exePath == "" {
		resolved, err := os.Executable()
		if err != nil {
			fmt.Fprintf(stderr, "无法确定自身路径：%v\n", err)
			return "", "", false
		}
		exePath = resolved
	}
	if dataDir == "" {
		dataDir = defaultDataDir()
	}
	return dataDir, exePath, true
}

// printLaunchdPlist 输出 macOS LaunchAgent 的 plist 文本。
func printLaunchdPlist(spec desktop.AutostartSpec, stdout, stderr io.Writer) int {
	text, err := desktop.LaunchdPlist(spec)
	if err != nil {
		fmt.Fprintf(stderr, "生成 launchd 配置失败：%v\n", err)
		return exitConfig
	}
	fmt.Fprint(stdout, text)
	return exitOK
}

// printAutostartStatus 输出当前自启状态（只读查询）。
func printAutostartStatus(dataDir string, stdout io.Writer) {
	state := "未开启"
	if autostartEnabled(dataDir) {
		state = "已开启"
	}
	fmt.Fprintf(stdout, "开机自启：%s\n", state)
}

// printScheduledTask 输出 Windows 计划任务的创建与删除命令。
func printScheduledTask(spec desktop.AutostartSpec, stdout, stderr io.Writer) int {
	items, err := desktop.ScheduledTaskArgs(spec)
	if err != nil {
		fmt.Fprintf(stderr, "生成计划任务参数失败：%v\n", err)
		return exitConfig
	}
	fmt.Fprintf(stdout, "schtasks.exe %s\n", strings.Join(items, " "))
	fmt.Fprintf(stdout, "schtasks.exe %s\n", strings.Join(desktop.ScheduledTaskDeleteArgs(), " "))
	return exitOK
}

// printRegistryRun 输出 Windows 注册表 Run 键的写入/删除命令。
//
// 为什么单列一个格式：安装器（Inno Setup）与运维脚本可以不经程序直接核对
// "注册表里到底会写什么"，也方便排障时手工复现；值与程序内 setAutostart 同源。
func printRegistryRun(spec desktop.AutostartSpec, stdout io.Writer) {
	data := desktop.RegistryRunValue(spec.ProgramPath, spec.ExtraArgs...)
	escaped := strings.ReplaceAll(data, `"`, `\"`)
	fmt.Fprintf(stdout, "reg add \"HKCU\\%s\" /v %s /t REG_SZ /d \"%s\" /f\n",
		desktop.RegistryRunKey, desktop.RegistryRunValueName, escaped)
	fmt.Fprintf(stdout, "reg delete \"HKCU\\%s\" /v %s /f\n",
		desktop.RegistryRunKey, desktop.RegistryRunValueName)
}

// applyAutostart 供命令行与菜单共用：把"开启/关闭自启"落到平台实现上。
func applyAutostart(dataDir string, on bool) error {
	if strings.TrimSpace(dataDir) == "" {
		return errors.New("缺少数据目录，无法设置自启（用 -data-dir 指定）")
	}
	return setAutostart(desktopConfig{DataDir: dataDir}, on)
}
