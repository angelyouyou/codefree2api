// autostart_unavailable.go 是没有桌面端、也没有 macOS launchd 的构建里的自启实现。
//
// 覆盖范围：Windows 无 `-tags desktop`（命令行版），以及所有非交付平台（含 Linux）。
// 这些形态没有"托盘菜单可以勾"，自启就明确报不支持——比悄悄返回 nil 好得多：
// 用户看到"开机自启已开启"却发现重启后什么都没起，是最难查的一类问题。
//
//go:build !(desktop && windows) && !darwin

package desktopapp

// autostartEnabled 在无自启能力的构建里恒为 false。
func autostartEnabled(_ string) bool { return false }

// setAutostart 直接报"不支持"，避免调用方误以为设置成功。
func setAutostart(_ desktopConfig, _ bool) error { return errDesktopUnavailable }
