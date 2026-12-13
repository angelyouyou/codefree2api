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

	"codefree2api/internal/desktop"
)

var (
	errTestLoad = errors.New("坏文件")
	errTestSave = errors.New("磁盘只读")
)

// fakeSettings 记录保存结果，Load 返回预置值。
type fakeSettings struct {
	cur     desktop.Settings
	loadErr error
	saved   *desktop.Settings
	saveErr error
}

// LoadPortSettings 返回预置的读取结果。
func (f *fakeSettings) LoadPortSettings() (desktop.Settings, error) {
	return f.cur, f.loadErr
}

// SavePortSettings 记录保存值；saveErr 非空时模拟落盘失败。
func (f *fakeSettings) SavePortSettings(s desktop.Settings) error {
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
	if view.PortMode != desktop.PortModeFixed || view.Port != desktop.DefaultPort {
		t.Fatalf("默认视图 = %+v", view)
	}

	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/console/api/settings", strings.NewReader(`{"port_mode":"auto"}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("PUT 状态 = %d，期望 501（命令行形态不接管端口）", rec.Code)
	}
}

// 桌面形态：GET 返回文件里的值。
func TestSettingsEndpointReadsDesktopValue(t *testing.T) {
	srv := newTestServer(t, func(o *Options) {
		o.DesktopSettings = &fakeSettings{cur: desktop.Settings{PortMode: desktop.PortModeAuto, Port: 9000}}
	})
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/console/api/settings", nil))
	var view settingsView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !view.Configurable || view.PortMode != desktop.PortModeAuto {
		t.Fatalf("视图 = %+v", view)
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
	if view.PortMode != desktop.PortModeFixed || view.Port != desktop.DefaultPort {
		t.Fatalf("应回默认值，实际 %+v", view)
	}
}

// 保存成功：返回 restart_required，且落盘的是归一化后的值。
func TestSettingsEndpointSavePort(t *testing.T) {
	fake := &fakeSettings{cur: desktop.DefaultSettings()}
	srv := newTestServer(t, func(o *Options) { o.DesktopSettings = fake })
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
	fake := &fakeSettings{cur: desktop.DefaultSettings()}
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
	fake := &fakeSettings{cur: desktop.DefaultSettings()}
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
	fake := &fakeSettings{cur: desktop.DefaultSettings()}
	srv := newTestServer(t, func(o *Options) { o.DesktopSettings = fake })
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/console/api/settings", strings.NewReader(`{"port_mode":"auto","port":80}`))
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT 状态 = %d，body=%s", rec.Code, rec.Body.String())
	}
	if fake.saved == nil || fake.saved.PortMode != desktop.PortModeAuto {
		t.Fatalf("落盘值 = %+v", fake.saved)
	}
}

// 保存失败：500 并把原因带回（磁盘只读/无权限时用户要能看出为什么）。
func TestSettingsEndpointSaveError(t *testing.T) {
	srv := newTestServer(t, func(o *Options) {
		o.DesktopSettings = &fakeSettings{cur: desktop.DefaultSettings(), saveErr: errTestSave}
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
