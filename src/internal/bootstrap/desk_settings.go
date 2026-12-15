// desk_settings.go 把数据目录下的 settings.json 接给控制台设置页。
//
// 分层：api 层只认接口（DesktopSettings），这里负责把 dataDir 与平台无关的
// settings 包接起来；非桌面形态返回 nil，端点如实回 501。

package bootstrap

import (
	"codefree2api/internal/api"
	"codefree2api/internal/settings"
)

// desktopSettingsStore 按数据目录读写 settings.json。
type desktopSettingsStore struct {
	dataDir string
}

// LoadPortSettings 读设置；文件缺失/损坏由 settings 包回默认值。
func (d desktopSettingsStore) LoadPortSettings() (settings.Settings, error) {
	return settings.LoadSettings(d.dataDir)
}

// SavePortSettings 校验并落盘；只在下次启动时生效（当前进程端口不会热切换）。
func (d desktopSettingsStore) SavePortSettings(s settings.Settings) error {
	return settings.SaveSettings(d.dataDir, s)
}

// desktopSettingsFor 只在桌面形态注入设置读写口。
//
// 命令行/服务形态不注入：它们的端口由 -listen-addr / config.yaml 决定，
// 设置页保存一个"下次启动才生效、而且可能被参数覆盖"的值只会误导。
func desktopSettingsFor(app *application) api.DesktopSettings {
	if app == nil || app.cfg == nil || !desktopShellEnabled {
		return nil
	}
	return desktopSettingsStore{dataDir: app.cfg.DataDir}
}
