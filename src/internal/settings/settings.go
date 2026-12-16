// settings.go 定义桌面端的用户设置（端口自动/手动）与磁盘格式。
//
// 为什么单放一个文件、而不是并进 config.yaml：桌面端用户的 config.yaml 是
// "高级玩法"（命令行/服务形态共用），而这几个开关是托盘菜单里点出来的，
// 需要一个**不会被手工编辑搞坏、也不会撑爆主配置**的小文件。读写都只碰
// 数据目录下的 desktop.json，损坏时回默认值而不是让程序起不来。
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"codefree2api/internal/product"
)

const (
	// SettingsFileName 是桌面端设置文件名（在数据目录下）。
	SettingsFileName = "desktop.json"
	// PortModeAuto 表示每次启动由内核挑一个空闲端口。
	PortModeAuto = "auto"
	// PortModeFixed 表示固定端口（Port 字段）。
	PortModeFixed = "fixed"
	// DefaultPort 与 config.DefaultListenAddr 的端口保持一致，升级后行为不变。
	DefaultPort = product.DefaultPort
	// MinPort 是桌面端允许的下限：<1024 在 macOS/Linux 需要特权，桌面双击启动拿不到。
	MinPort = 1024
	// MaxPort 是 TCP 端口上限。
	MaxPort = 65535
)

// Settings 是桌面端的可改设置。
//
// 只放"用户改完要影响下一次启动"的项：自启落在系统里（注册表/launchd），
// 由平台实现直接读写，不在这里重复一份，避免两个真相。
type Settings struct {
	// PortMode 是端口来源：auto / fixed。
	PortMode string `json:"port_mode"`
	// Port 是固定端口（PortMode 为 fixed 时生效）。
	Port int `json:"port"`
}

// DefaultSettings 返回"没配过"时的行为：固定 7864，与命令行形态一致。
func DefaultSettings() Settings {
	return Settings{PortMode: PortModeFixed, Port: DefaultPort}
}

// SettingsPath 返回数据目录下的设置文件路径。
func SettingsPath(dataDir string) string {
	return filepath.Join(dataDir, SettingsFileName)
}

// Normalize 把缺省/未知值折成安全默认：端口模式不认识就当 fixed，
// 端口没填就用 7864。这样老文件、手改坏的文件都不会让启动失败。
func (s Settings) Normalize() Settings {
	s.PortMode = strings.ToLower(strings.TrimSpace(s.PortMode))
	if s.PortMode != PortModeAuto {
		s.PortMode = PortModeFixed
	}
	if s.Port <= 0 {
		s.Port = DefaultPort
	}
	return s
}

// Validate 校验保存前的设置；Load 路径不调用它（读坏文件要回默认，不是报错）。
func (s Settings) Validate() error {
	s = s.Normalize()
	if s.PortMode == PortModeFixed && (s.Port < MinPort || s.Port > MaxPort) {
		return fmt.Errorf("端口 %d 不可用：桌面端只接受 %d–%d（要随机端口请选「自动」）", s.Port, MinPort, MaxPort)
	}
	return nil
}

// ListenAddr 把设置折成监听地址；auto 用 :0 让内核挑空闲端口。
//
// 只绑回环：桌面端是"本机自用"，绑 0.0.0.0 会把网关暴露到局域网，
// 与安装指南 §6「别裸奔」的默认取向一致。
func (s Settings) ListenAddr() string {
	s = s.Normalize()
	if s.PortMode == PortModeAuto {
		return "127.0.0.1:0"
	}
	return "127.0.0.1:" + strconv.Itoa(s.Port)
}

// ProbePort 判断 127.0.0.1:port 此刻能不能绑：试绑成功后立即关闭。
//
// 用途只有一个——保存前给用户一句即时反馈（"这个端口现在被占着"），
// **不是保证**：桌面端的端口要重启才生效，中间可能被别的程序抢走（TOCTOU）。
// 真正的兜底仍是启动时监听失败那条带占用 PID 的提示。
//
// 只绑回环：与桌面端 ListenAddr 的取向一致，也避免探测行为本身去碰外部网络。
func ProbePort(port int) error {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return err
	}
	return ln.Close()
}

// LoadSettings 读设置文件；不存在返回默认值，损坏同样回默认值并附原因。
//
// 损坏时返回的 error 不是空的：调用方可以打一行告警告诉用户"你的配置被忽略了"，
// 但拿到的 Settings 一定可用，程序不会因为一个坏 JSON 起不来。
func LoadSettings(dataDir string) (Settings, error) {
	s, _, err := LoadSettingsFile(dataDir)
	return s, err
}

// LoadSettingsFile 读设置文件并报告"文件是否存在"。
//
// 启动流程需要这个区分：没写过设置文件时要沿用 config.yaml 里的端口，
// 而不是被默认值 7864 覆盖；只有用户真的在设置页保存过才接管。
func LoadSettingsFile(dataDir string) (s Settings, found bool, err error) {
	raw, readErr := os.ReadFile(SettingsPath(dataDir))
	if errors.Is(readErr, os.ErrNotExist) {
		return DefaultSettings(), false, nil
	}
	if readErr != nil {
		return DefaultSettings(), false, readErr
	}
	var parsed Settings
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return DefaultSettings(), true, fmt.Errorf("解析 %s 失败：%w", SettingsPath(dataDir), err)
	}
	return parsed.Normalize(), true, nil
}

// SaveSettings 原子写入（临时文件 + rename），权限 0600。
//
// 设置文件不含密钥，但同目录的 auth 文件是 0600；统一收紧省得以后往里加东西
// 时忘了改权限。
func SaveSettings(dataDir string, s Settings) error {
	s = s.Normalize()
	if err := s.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("创建数据目录 %s 失败：%w", dataDir, err)
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	path := SettingsPath(dataDir)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return fmt.Errorf("写入 %s 失败：%w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("替换 %s 失败：%w", path, err)
	}
	return nil
}
