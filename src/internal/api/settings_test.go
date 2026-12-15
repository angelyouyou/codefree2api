// settings_test.go 覆盖控制台「设置」页的端口端点：
// 非桌面形态必须说"不接管"（不能假装保存成功），桌面形态的校验与落盘要能挡住坏值。

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"codefree2api/internal/settings"
)

var (
	errTestLoad = errors.New("坏文件")
	errTestSave = errors.New("磁盘只读")
)

// fakeSettings 记录保存结果，Load 返回预置值。
type fakeSettings struct {
	cur     settings.Settings
	loadErr error
	saved   *settings.Settings
	saveErr error
}

// LoadPortSettings 返回预置的读取结果。
func (f *fakeSettings) LoadPortSettings() (settings.Settings, error) {
	return f.cur, f.loadErr
}

// SavePortSettings 记录保存值；saveErr 非空时模拟落盘失败。
func (f *fakeSettings) SavePortSettings(s settings.Settings) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	f.saved = &s
	f.cur = s
	return nil
}

// 非桌面形态（未注入）：GET 仍可用但标 configurable=false，PUT 返回 501。
func TestSettingsEndpointWithoutDesktop(t *testing.T) {
	srv := newTestServer(t, nil)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/console/api/settings", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET 状态 = %d，body=%s", rec.Code, rec.Body.String())
	}
	var view settingsView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Configurable {
		t.Fatal("未注入时应标 configurable=false")
	}
	if view.PortMode != settings.PortModeFixed || view.Port != settings.DefaultPort {
		t.Fatalf("默认视图 = %+v", view)
	}

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/console/api/settings", strings.NewReader(`{"port_mode":"auto"}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("PUT 状态 = %d，期望 501（命令行形态不接管端口）", rec.Code)
	}
}

// 桌面形态：GET 返回文件里的值，并带上本进程实际监听地址。
//
// listen_addr 是设置页展示"当前运行端口"的唯一来源：自动端口模式下配置里是
// 127.0.0.1:0，页面无法从 location.port 推出真实端口。
func TestSettingsEndpointReadsDesktopValue(t *testing.T) {
	srv := newTestServer(t, func(o *Options) {
		o.DesktopSettings = &fakeSettings{cur: settings.Settings{PortMode: settings.PortModeAuto, Port: 9000}}
		o.ListenAddr = func() string { return "127.0.0.1:55984" }
	})
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/console/api/settings", nil))
	var view settingsView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !view.Configurable || view.PortMode != settings.PortModeAuto {
		t.Fatalf("视图 = %+v", view)
	}
	if view.ListenAddr != "127.0.0.1:55984" {
		t.Fatalf("listen_addr 应为运行时地址，实际 %q", view.ListenAddr)
	}
}

// 没有运行时地址时回退到配置里的监听地址；两者都没有则为空（前端显示"未知"）。
func TestSettingsEndpointListenAddrFallsBackToConfig(t *testing.T) {
	srv := newTestServer(t, nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/console/api/settings", nil))
	var view settingsView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.ListenAddr != srv.opts.Config.ListenAddr {
		t.Fatalf("应回退到配置监听地址 %q，实际 %q", srv.opts.Config.ListenAddr, view.ListenAddr)
	}
}

// 读坏文件时 GET 回默认值（页面照常打开），不返回 500。
func TestSettingsEndpointLoadErrorFallsBack(t *testing.T) {
	srv := newTestServer(t, func(o *Options) {
		o.DesktopSettings = &fakeSettings{loadErr: errTestLoad}
	})
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/console/api/settings", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET 状态 = %d", rec.Code)
	}
	var view settingsView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.PortMode != settings.PortModeFixed || view.Port != settings.DefaultPort {
		t.Fatalf("应回默认值，实际 %+v", view)
	}
}

// 保存成功：返回 restart_required，且落盘的是归一化后的值。
func TestSettingsEndpointSavePort(t *testing.T) {
	fake := &fakeSettings{cur: settings.DefaultSettings()}
	srv := newTestServer(t, func(o *Options) {
		o.DesktopSettings = fake
		o.ProbePort = func(int) error { return nil }
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/console/api/settings", strings.NewReader(`{"port_mode":"fixed","port":18080}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT 状态 = %d，body=%s", rec.Code, rec.Body.String())
	}
	var view settingsView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !view.RestartRequired {
		t.Fatal("保存成功后应提示 restart_required")
	}
	if fake.saved == nil || fake.saved.Port != 18080 {
		t.Fatalf("落盘值 = %+v", fake.saved)
	}
}

// 非法端口：400 且不落盘，错误码可供前端定位。
func TestSettingsEndpointRejectsBadPort(t *testing.T) {
	fake := &fakeSettings{cur: settings.DefaultSettings()}
	srv := newTestServer(t, func(o *Options) { o.DesktopSettings = fake })
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/console/api/settings", strings.NewReader(`{"port_mode":"fixed","port":80}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT 状态 = %d，期望 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "settings_invalid_port") {
		t.Fatalf("错误码缺失：%s", rec.Body.String())
	}
	if fake.saved != nil {
		t.Fatalf("非法值不应落盘，实际保存了 %+v", fake.saved)
	}
}

// 坏 JSON：400，不落盘。
func TestSettingsEndpointRejectsBadJSON(t *testing.T) {
	fake := &fakeSettings{cur: settings.DefaultSettings()}
	srv := newTestServer(t, func(o *Options) { o.DesktopSettings = fake })
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/console/api/settings", strings.NewReader(`{`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT 状态 = %d，期望 400", rec.Code)
	}
	if fake.saved != nil {
		t.Fatal("坏 JSON 不应落盘")
	}
}

// auto 模式：非法 Port 不挡道（用户上次填过 80 又切自动），落盘为 auto。
func TestSettingsEndpointAutoIgnoresPort(t *testing.T) {
	fake := &fakeSettings{cur: settings.DefaultSettings()}
	srv := newTestServer(t, func(o *Options) { o.DesktopSettings = fake })
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/console/api/settings", strings.NewReader(`{"port_mode":"auto","port":80}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT 状态 = %d，body=%s", rec.Code, rec.Body.String())
	}
	if fake.saved == nil || fake.saved.PortMode != settings.PortModeAuto {
		t.Fatalf("落盘值 = %+v", fake.saved)
	}
}

// 端口被占用：400 + settings_port_in_use，且不落盘。
// 这一条把"保存前试绑"的行为锁死：不能让用户存下一个重启后必然起不来的端口。
func TestSettingsEndpointRejectsBusyPort(t *testing.T) {
	fake := &fakeSettings{cur: settings.DefaultSettings()}
	srv := newTestServer(t, func(o *Options) {
		o.DesktopSettings = fake
		o.ProbePort = func(port int) error {
			if port != 18080 {
				t.Fatalf("探测了错误的端口 %d", port)
			}
			return errors.New("bind: address already in use")
		}
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/console/api/settings", strings.NewReader(`{"port_mode":"fixed","port":18080}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT 状态 = %d，期望 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "settings_port_in_use") {
		t.Fatalf("错误码缺失：%s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "18080") {
		t.Fatalf("提示里应带端口号：%s", rec.Body.String())
	}
	if fake.saved != nil {
		t.Fatalf("占用端口不应落盘，实际保存了 %+v", fake.saved)
	}
}

// 目标就是当前监听端口时不探测：旧实例还占着它，那是它自己，重启时会释放。
func TestSettingsEndpointAllowsCurrentListenPort(t *testing.T) {
	fake := &fakeSettings{cur: settings.DefaultSettings()}
	srv := newTestServer(t, func(o *Options) {
		o.Config.ListenAddr = "127.0.0.1:18080"
		o.DesktopSettings = fake
		o.ProbePort = func(int) error { return errors.New("bind: address already in use") }
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/console/api/settings", strings.NewReader(`{"port_mode":"fixed","port":18080}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("保存当前端口应放行，状态 = %d，body=%s", rec.Code, rec.Body.String())
	}
	if fake.saved == nil || fake.saved.Port != 18080 {
		t.Fatalf("落盘值 = %+v", fake.saved)
	}
}

// 自动端口时配置里是 :0，只能靠运行时地址认出"自己"：
// 用户从地址栏抄下端口填进设置页，不该被判成冲突。
func TestSettingsEndpointAllowsActualListenPort(t *testing.T) {
	fake := &fakeSettings{cur: settings.Settings{PortMode: settings.PortModeAuto, Port: settings.DefaultPort}}
	srv := newTestServer(t, func(o *Options) {
		o.Config.ListenAddr = "127.0.0.1:0"
		o.ListenAddr = func() string { return "127.0.0.1:55984" }
		o.DesktopSettings = fake
		o.ProbePort = func(int) error { return errors.New("bind: address already in use") }
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/console/api/settings", strings.NewReader(`{"port_mode":"fixed","port":55984}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("保存自己在用的端口应放行，状态 = %d，body=%s", rec.Code, rec.Body.String())
	}
	if fake.saved == nil || fake.saved.Port != 55984 {
		t.Fatalf("落盘值 = %+v", fake.saved)
	}
}

// 自动模式没有具体端口：不探测（探测 :0 没有意义）。
func TestSettingsEndpointAutoSkipsProbe(t *testing.T) {
	fake := &fakeSettings{cur: settings.DefaultSettings()}
	probed := 0
	srv := newTestServer(t, func(o *Options) {
		o.DesktopSettings = fake
		o.ProbePort = func(int) error { probed++; return nil }
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/console/api/settings", strings.NewReader(`{"port_mode":"auto"}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT 状态 = %d，body=%s", rec.Code, rec.Body.String())
	}
	if probed != 0 {
		t.Fatalf("auto 模式不该探测端口，实际探测 %d 次", probed)
	}
}

// 保存失败：500 并把原因带回（磁盘只读/无权限时用户要能看出为什么）。
func TestSettingsEndpointSaveError(t *testing.T) {
	srv := newTestServer(t, func(o *Options) {
		o.DesktopSettings = &fakeSettings{cur: settings.DefaultSettings(), saveErr: errTestSave}
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/console/api/settings", strings.NewReader(`{"port_mode":"auto"}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("PUT 状态 = %d，期望 500", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "settings_write_failed") {
		t.Fatalf("错误码缺失：%s", rec.Body.String())
	}
}

// 非桌面形态也必须免网关凭据：设置页是控制台的一部分（与 console_auth_test 同一取舍）。
func TestSettingsEndpointIgnoresGatewayAuth(t *testing.T) {
	srv := newTestServer(t, func(o *Options) {
		o.Config.AuthMode = "gateway"
		o.Config.APIKey = "secret"
	})
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/console/api/settings", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("控制台设置端点不应要求网关凭据，状态 = %d", rec.Code)
	}
}

// 热切换端口：SwitchPort 注入时返回 switched=true 与新地址，不返回 restart_required。
func TestSettingsEndpointSwitchPort(t *testing.T) {
	fake := &fakeSettings{cur: settings.DefaultSettings()}
	srv := newTestServer(t, func(o *Options) {
		o.DesktopSettings = fake
		o.ProbePort = func(int) error { return nil }
		o.SwitchPort = func(s settings.Settings) (string, error) {
			return "127.0.0.1:18081", nil
		}
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/console/api/settings", strings.NewReader(`{"port_mode":"fixed","port":18081}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT 状态 = %d，body=%s", rec.Code, rec.Body.String())
	}
	var view settingsView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !view.Switched || view.RestartRequired {
		t.Fatalf("热切换后应返回 switched=true 且 restart_required=false，实际 %+v", view)
	}
	if view.ListenAddr != "127.0.0.1:18081" {
		t.Fatalf("listen_addr = %q，期望 127.0.0.1:18081", view.ListenAddr)
	}
}

// 热切换失败：SwitchPort 返回错误时回 400 settings_port_in_use。
func TestSettingsEndpointSwitchPortError(t *testing.T) {
	fake := &fakeSettings{cur: settings.DefaultSettings()}
	srv := newTestServer(t, func(o *Options) {
		o.DesktopSettings = fake
		o.ProbePort = func(int) error { return nil }
		o.SwitchPort = func(settings.Settings) (string, error) {
			return "", errors.New("bind: address already in use")
		}
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/console/api/settings", strings.NewReader(`{"port_mode":"fixed","port":18082}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT 状态 = %d，期望 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "settings_port_in_use") {
		t.Fatalf("错误码缺失：%s", rec.Body.String())
	}
}

// 热切换后再切回启动初始端口（7863 -> 7864）：不能被启动时的 Config.ListenAddr=7864 误判为无需切换。
func TestSettingsEndpointSwitchBackToStartupPort(t *testing.T) {
	fake := &fakeSettings{cur: settings.Settings{PortMode: settings.PortModeFixed, Port: 7863}}
	switched := false
	srv := newTestServer(t, func(o *Options) {
		o.Config.ListenAddr = "127.0.0.1:7864"
		o.ListenAddr = func() string { return "127.0.0.1:7863" }
		o.DesktopSettings = fake
		o.ProbePort = func(int) error { return nil }
		o.SwitchPort = func(s settings.Settings) (string, error) {
			switched = true
			return "127.0.0.1:7864", nil
		}
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/console/api/settings", strings.NewReader(`{"port_mode":"fixed","port":7864}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT 状态 = %d，body=%s", rec.Code, rec.Body.String())
	}
	var view settingsView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !switched || !view.Switched || view.ListenAddr != "127.0.0.1:7864" {
		t.Fatalf("切回初始端口应触发 SwitchPort，实际 switched=%v view=%+v", switched, view)
	}
}
