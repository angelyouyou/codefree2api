// autostart_darwin.go 把 `-apply-autostart on|off` 落到 macOS 的真实机制上：
// 写 `~/Library/LaunchAgents/com.codefree2api.agent.plist`，再用 launchctl 加载/卸载。
//
// 之前这里是空白（落回 desktop_stub.go），所以 macOS 上执行 `-apply-autostart on`
// 会报"当前构建不含桌面端"。那是 Windows 视角的判断：macOS 的自启根本不需要
// AppKit/CGO，只是"一个 plist + 两条 launchctl 命令"，没有任何理由不做。
//
// 逻辑本身在 internal/autostart（无构建标签），因此可以在 Windows 上单测；
// 本文件只负责把真实环境接上去：HOME 目录、os.Executable、os/exec。
//
//go:build darwin

package desktopapp

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"codefree2api/internal/autostart"
)

// launchctlRunner 是真实执行器：把命令交给系统 launchctl。
func launchctlRunner(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		// 把 launchctl 自己的输出带出来：它是判断"plist 语法错/标签冲突"的唯一线索。
		if msg := trimOutput(out); msg != "" {
			return fmt.Errorf("%w（launchctl 输出：%s）", err, msg)
		}
		return err
	}
	return nil
}

// trimOutput 去掉命令输出两端的空白，并限长，避免把整页诊断塞进错误信息。
func trimOutput(b []byte) string {
	s := string(b)
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r' || s[len(s)-1] == ' ') {
		s = s[:len(s)-1]
	}
	const max = 400
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}

// autostartHome 返回当前用户主目录（LaunchAgents 在它下面）。
func autostartHome() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("无法确定用户主目录：%w", err)
	}
	if home == "" {
		return "", fmt.Errorf("无法确定用户主目录：$HOME 为空")
	}
	return home, nil
}

// autostartEnabled 判断 LaunchAgent 是否真的处于已加载状态。
func autostartEnabled(_ string) bool {
	home, err := autostartHome()
	if err != nil {
		return false
	}
	return autostart.Enabled(home, launchctlRunner)
}

// setAutostart 开启/关闭登录自启。
//
// 开启时把自身绝对路径写进 plist：用 `os.Executable` 而不是 `os.Args[0]`，
// 因为后者可能是相对路径或经 PATH 解析的裸名字，launchd 启动时的工作目录不是它。
func setAutostart(cfg desktopConfig, on bool) error {
	home, err := autostartHome()
	if err != nil {
		return err
	}
	if !on {
		return autostart.Remove(home, launchctlRunner)
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("无法确定自身路径：%w", err)
	}
	// 解析符号链接：用户可能通过 /usr/local/bin 里的软链运行，launchd 需要真实文件。
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	path, err := autostart.Install(home, exe, cfg.DataDir, launchctlRunner)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "已写入 %s 并注册登录自启（%s）。\n", path, autostart.Label)
	return nil
}
