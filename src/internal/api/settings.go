// settings.go 提供控制台「系统设置」页的端口设置端点。
//
// 桌面端用户没法改命令行参数：双击图标启动后，端口就固定在程序里。这里让菜单
// 「系统设置…」把控制台开到 #settings，页内选自动/手动，保存到数据目录下的
// settings.json，重启后由启动流程读取。非桌面形态不注入 DesktopSettings，
// 端点返回 501，页面只读展示——命令行用户继续用 -listen-addr。

package api

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"runtime"
	"strconv"

	"codefree2api/internal/settings"
)

// DesktopSettings 是桌面端设置的读写口，由 cmd/server 注入。
//
// nil 表示本进程不接管端口（命令行/服务形态）：GET 返回 configurable=false，
// PUT 返回 501，而不是假装保存成功。
type DesktopSettings interface {
	// LoadPortSettings 返回当前设置（文件不存在/损坏时回默认值）。
	LoadPortSettings() (settings.Settings, error)
	// SavePortSettings 校验并落盘（调用方负责在下次启动时应用）。
	SavePortSettings(settings.Settings) error
}

// settingsView 是 GET/PUT 的响应体。
type settingsView struct {
	// PortMode 是 auto / fixed。
	PortMode string `json:"port_mode" openapi:"enum=auto|fixed"`
	// Port 是固定端口（auto 时为上次填过的值，仅供参考）。
	Port int `json:"port"`
	// Configurable 为 false 表示本进程不接管端口（非桌面形态）。
	Configurable bool `json:"configurable"`
	// RestartRequired 只在 PUT 成功后且未热切换时为 true：改端口必须重启进程才生效。
	RestartRequired bool `json:"restart_required,omitempty"`
	// Switched 为 true 表示已在线切换监听端口，前端可直接跳转到新的 ListenAddr。
	Switched bool `json:"switched,omitempty"`
	// DefaultPort/MinPort/MaxPort 供前端做输入提示，避免两端各写一套数字。
	DefaultPort int `json:"default_port"`
	MinPort     int `json:"min_port"`
	MaxPort     int `json:"max_port"`
	// ListenAddr 是本进程**此刻**的监听地址（如 `127.0.0.1:7864`），空表示未知。
	ListenAddr string `json:"listen_addr"`
	// Version 是当前程序版本号，供控制台展示"关于"信息。
	Version string `json:"version,omitempty"`
	// BuildTime 是构建时间，供控制台展示"关于"信息。
	BuildTime string `json:"build_time,omitempty"`
	// Platform 是当前运行平台（GOOS/GOARCH）。
	Platform string `json:"platform,omitempty"`
}

// settingsRequest 是 PUT 的入参；只收这两个字段，多余字段忽略。
type settingsRequest struct {
	PortMode string `json:"port_mode" openapi:"enum=auto|fixed"`
	Port     int    `json:"port"`
}

// handleGetSettings 处理 `GET /console/api/settings`。
func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	view := settingsView{
		PortMode:    settings.PortModeFixed,
		Port:        settings.DefaultPort,
		DefaultPort: settings.DefaultPort,
		MinPort:     settings.MinPort,
		MaxPort:     settings.MaxPort,
	}
	if s.opts.DesktopSettings == nil {
		view.ListenAddr = s.currentListenAddr()
		view.Version = s.opts.Version
		view.BuildTime = s.opts.BuildTime
		view.Platform = runtime.GOOS + "/" + runtime.GOARCH
		writeJSON(w, http.StatusOK, view)
		return
	}
	cur, err := s.opts.DesktopSettings.LoadPortSettings()
	if err != nil {
		// 读坏文件不必让设置页打不开：回默认值，让用户直接覆盖保存。
		if s.opts.Logger != nil {
			s.opts.Logger.Warn("读取桌面设置失败，按默认值展示", "err", err)
		}
		cur = settings.DefaultSettings()
	}
	view.PortMode = cur.PortMode
	view.Port = cur.Port
	view.Configurable = true
	view.ListenAddr = s.currentListenAddr()
	view.Version = s.opts.Version
	view.BuildTime = s.opts.BuildTime
	view.Platform = runtime.GOOS + "/" + runtime.GOARCH
	writeJSON(w, http.StatusOK, view)
}

// currentListenAddr 返回本进程实际监听地址，取不到时回空串。
//
// 先问运行时地址（自动端口下只有它有真实端口），再回退配置值。
func (s *Server) currentListenAddr() string {
	if s.opts.ListenAddr != nil {
		if addr := s.opts.ListenAddr(); addr != "" {
			return addr
		}
	}
	if s.opts.Config != nil {
		return s.opts.Config.ListenAddr
	}
	return ""
}

// isCurrentListenPort 判断 port 是否就是本进程正在监听的端口。
//
// 必须只看 currentListenAddr()（运行时实际地址优先，仅未注入时回退 Config.ListenAddr）；
// 不能把两者都放进列表一起比——热切端口后 Config.ListenAddr 仍保留启动初值（如 7864），
// 若同时比对它，切回 7864 时会被误判成"本来就在 7864"而跳过切换。
func (s *Server) isCurrentListenPort(port int) bool {
	addr := s.currentListenAddr()
	if addr == "" {
		return false
	}
	_, cur, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	n, err := strconv.Atoi(cur)
	return err == nil && n != 0 && n == port
}

// handlePutSettings 处理 `PUT /console/api/settings`。
func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	if s.opts.DesktopSettings == nil {
		s.writeError(w, http.StatusNotImplemented, "settings_not_supported",
			"本进程不接管端口：命令行形态请用 -listen-addr 指定")
		return
	}
	var req settingsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, "settings_bad_json", "请求体不是合法 JSON")
		return
	}
	next := settings.Settings{PortMode: req.PortMode, Port: req.Port}.Normalize()
	if err := next.Validate(); err != nil {
		s.writeError(w, http.StatusBadRequest, "settings_invalid_port", err.Error())
		return
	}
	if err := s.probeTargetPort(next); err != nil {
		s.writeError(w, http.StatusBadRequest, "settings_port_in_use",
			fmt.Sprintf("端口 %d 现在被占用（可能已有旧实例或别的程序在用）：换一个端口，或选「自动」。"+
				"注意这只是一次即时检查，重启时仍需确保端口空闲。", next.Port))
		return
	}
	if err := s.opts.DesktopSettings.SavePortSettings(next); err != nil {
		s.writeError(w, http.StatusInternalServerError, "settings_write_failed", "保存设置失败："+err.Error())
		return
	}
	s.respondSavedSettings(w, next)
}

// probeTargetPort 在保存前探测固定端口是否空闲；自动模式或目标正是当前端口时跳过。
func (s *Server) probeTargetPort(next settings.Settings) error {
	if next.PortMode != settings.PortModeFixed || s.isCurrentListenPort(next.Port) {
		return nil
	}
	probe := s.opts.ProbePort
	if probe == nil {
		probe = settings.ProbePort
	}
	return probe(next.Port)
}

// respondSavedSettings 在设置落盘后按需触发在线热切换并写回响应视图。
func (s *Server) respondSavedSettings(w http.ResponseWriter, next settings.Settings) {
	view := settingsView{
		PortMode:     next.PortMode,
		Port:         next.Port,
		Configurable: true,
		DefaultPort:  settings.DefaultPort,
		MinPort:      settings.MinPort,
		MaxPort:      settings.MaxPort,
		ListenAddr:   s.currentListenAddr(),
		Version:      s.opts.Version,
		BuildTime:    s.opts.BuildTime,
		Platform:     runtime.GOOS + "/" + runtime.GOARCH,
	}
	needSwitch := next.PortMode == settings.PortModeAuto || !s.isCurrentListenPort(next.Port)
	if s.opts.SwitchPort != nil && needSwitch {
		newAddr, err := s.opts.SwitchPort(next)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, "settings_port_in_use",
				fmt.Sprintf("切换到目标端口失败：%v", err))
			return
		}
		view.Switched = true
		view.ListenAddr = newAddr
	} else if needSwitch {
		view.RestartRequired = true
	}
	writeJSON(w, http.StatusOK, view)
}
