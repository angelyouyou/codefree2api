// launchd.go 实现 macOS 的开机自启落地：写 LaunchAgent 的 plist，再用 launchctl 注册。
//
// 为什么单独放一个"无构建标签"的包：这段逻辑本质是"生成一个文件 + 跑两条命令"，
// 不依赖 AppKit、不需要 CGO，也不用到 macOS 专属系统调用。把它写成平台无关的纯函数，
// 就能在 Windows 上（也就是本项目的开发机）用假 runner 把每条分支都跑一遍——
// 真机只剩"launchctl 认不认这份 plist"这一件事需要验。
//
// 与之对照：菜单栏（NSStatusItem）必须 CGO + macOS SDK，只能在 Mac 上编译验证，
// 所以那部分按 R-12 仍是"未实现"，不要因为本文件能跑就以为 macOS 桌面形态齐了。
package autostart

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"codefree2api/internal/desktop"
)

// Label 是 LaunchAgent 的标识，必须与 internal/desktop 生成的 plist 里的一致。
const Label = "com." + desktop.TaskName + ".agent"

// PListName 是 plist 文件在 LaunchAgents 目录下的文件名。
const PListName = Label + ".plist"

// Runner 执行一条外部命令（launchctl），返回其错误。
//
// 抽成函数类型是为了让测试注入假实现：在 Windows 上不可能有 launchctl，
// 但"什么时候调用它、参数顺序对不对、失败了怎么报"照样可以断言。
type Runner func(name string, args ...string) error

// AgentDir 返回当前用户的 LaunchAgents 目录（`~/Library/LaunchAgents`）。
func AgentDir(home string) string {
	return filepath.Join(home, "Library", "LaunchAgents")
}

// PListPath 返回 plist 的完整路径。
func PListPath(home string) string {
	return filepath.Join(AgentDir(home), PListName)
}

// Install 写 plist 并让 launchd 加载它，返回 plist 路径。
//
// 步骤与顺序都有理由：
//  1. 先 unload 再 load——LaunchAgent 已注册时直接 load 会报 "service already loaded"，
//     而"再执行一次开启"必须是幂等的（用户在菜单里点两次不该看到错误）。
//  2. unload 的错误忽略：首次安装时它必然失败（还没注册），这是正常路径。
//  3. load 的错误**不能**忽略：plist 写好了但没加载，等于"看起来开了、实际没开"，
//     必须让调用方带着路径报错，用户才知道该去看什么。
func Install(home, program, dataDir string, run Runner) (string, error) {
	if run == nil {
		return "", errors.New("缺少 launchctl 执行器（run 不能为空）")
	}
	plist, err := desktop.LaunchdPlist(desktop.AutostartSpec{
		ProgramPath: program,
		DataDir:     dataDir,
	})
	if err != nil {
		return "", err
	}
	dir := AgentDir(home)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建 %s 失败：%w", dir, err)
	}
	path := PListPath(home)
	// 0644：launchd 以当前用户身份读它，不需要可执行位。
	if err := os.WriteFile(path, []byte(plist), 0o644); err != nil {
		return "", fmt.Errorf("写入 %s 失败：%w", path, err)
	}
	_ = run("launchctl", "unload", path)
	if err := run("launchctl", "load", "-w", path); err != nil {
		return path, fmt.Errorf("plist 已写入 %s，但 launchctl load 失败：%w", path, err)
	}
	return path, nil
}

// Remove 卸载并删除 plist。
//
// plist 不存在也算成功（"关掉一个本来就没开的东西"不该报错），
// 但删除文件失败必须报出来——那意味着下次登录还会自启。
func Remove(home string, run Runner) error {
	path := PListPath(home)
	if _, err := os.Stat(path); err == nil {
		if run != nil {
			_ = run("launchctl", "unload", path)
		}
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("删除 %s 失败：%w", path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("检查 %s 失败：%w", path, err)
	}
	// 兜底：plist 被手工删掉、但服务还挂在 launchd 里（unload 找不到文件就无能为力）。
	if run != nil {
		_ = run("launchctl", "remove", Label)
	}
	return nil
}

// Enabled 判断自启是否真的生效：plist 在，且 launchd 认识它。
//
// 只查文件是不够的（文件在但没加载过，重启后不会启动），
// 只查 launchctl 也不够（`launchctl list` 对未注册的标签返回非 0，但读不到"是否启用"），
// 两个条件同时成立才算"已开启"。
func Enabled(home string, run Runner) bool {
	if _, err := os.Stat(PListPath(home)); err != nil {
		return false
	}
	if run == nil {
		return false
	}
	return run("launchctl", "list", Label) == nil
}
