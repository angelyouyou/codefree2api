// desk_settings.go 把数据目录下的 desktop.json 接给控制台设置页。
//
// 分层：api 层只认接口（DesktopSettings），这里负责把 dataDir 与平台无关的
// desktop 包接起来；非桌面形态返回 nil，端点如实回 501。

package main

import (
	"codefree2api/internal/api"
	"codefree2api/internal/desktop"
)

// desktopSettingsStore 按数据目录读写 desktop.json。
type desktopSettingsStore struct {
	dataDir string
}

// LoadPortSettings 读设置；文件缺失/损坏由 desktop 包回默认值。
func (d desktopSettingsStore) LoadPortSettings() (desktop.Settings, error) {
	return desktop.LoadSettings(d.dataDir)
}

// SavePortSettings 校验并落盘；只在下次启动时生效（当前进程端口不会热切换）。
func (d desktopSettingsStore) SavePortSettings(s desktop.Settings) error {
	return desktop.SaveSettings(d.dataDir, s)
}

// desktopSettingsFor 只在桌面形态注入设置读写口。
//
// 命令行/服务形态不注入：它们的端口由 -listen-addr / config.yaml 决定，
// 设置页保存一个"下次启动才生效、而且可能被参数覆盖"的值只会误导。
func desktopSettingsFor(app *application) api.DesktopSettings {
	if app == nil || app.cfg == nil || !desktopModeRequested(app.args) {
		return nil
	}
	return desktopSettingsStore{dataDir: app.cfg.DataDir}
}
