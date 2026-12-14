// models_refresh_test.go 覆盖控制台"同步模型目录"端点：成功、未启用、上游失败三类结果。

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// POST /console/api/models/refresh 成功后返回条数。
func TestModelsRefreshOK(t *testing.T) {
	called := 0
	s := newTestServer(t, func(o *Options) {
		o.ModelSync = func(context.Context) (int, error) {
			called++
			return 7, nil
		}
	})
	rec := do(t, s, http.MethodPost, "/console/api/models/refresh")
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	if called != 1 {
		t.Fatalf("应调用一次同步，实际 %d", called)
	}
	var body modelsRefreshResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if body.Count != 7 || !body.Synced || body.Status != "ok" {
		t.Fatalf("响应不符: %+v", body)
	}
}

// TestModelsListAndRefreshSyncMeta 验证控制台模型列表与刷新响应附带 last_synced_at 与自动同步周期。
func TestModelsListAndRefreshSyncMeta(t *testing.T) {
	cat := &fakeCatalog{syncedAt: time.Now()}
	s := newTestServer(t, func(o *Options) {
		o.Catalog = cat
		o.ModelSync = func(context.Context) (int, error) { return 2, nil }
	})
	consoleRec := do(t, s, http.MethodGet, "/console/api/models")
	var listBody modelsResponse
	_ = json.Unmarshal(consoleRec.Body.Bytes(), &listBody)
	if listBody.AutoSyncIntervalSecond != consoleAutoSyncIntervalSeconds || listBody.LastSyncedAt == nil {
		t.Fatalf("列表同步元信息不符: %+v", listBody)
	}
	rec2 := do(t, s, http.MethodPost, "/console/api/models/refresh")
	var rb modelsRefreshResponse
	_ = json.Unmarshal(rec2.Body.Bytes(), &rb)
	if rb.LastSyncedAt == nil {
		t.Fatal("已同步目录刷新后应返回 last_synced_at")
	}
}

// 未注入 ModelSync 时返回 501，前端据此隐藏/禁用按钮。
func TestModelsRefreshDisabled(t *testing.T) {
	s := newTestServer(t, nil)
	rec := do(t, s, http.MethodPost, "/console/api/models/refresh")
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("应为 501，实际 %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "models_refresh_disabled") {
		t.Fatalf("应带错误码: %s", rec.Body.String())
	}
}

// 上游失败用 503 + upstream_model_refresh_error + type=server_error（与原版对齐，§18.3）。
func TestModelsRefreshUpstreamFailure(t *testing.T) {
	s := newTestServer(t, func(o *Options) {
		o.ModelSync = func(context.Context) (int, error) {
			return 0, errors.New("拉取模型供应商目录失败：HTTP 503")
		}
	})
	rec := do(t, s, http.MethodPost, "/console/api/models/refresh")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("应为 503，实际 %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "upstream_model_refresh_error") || !strings.Contains(body, `"type":"server_error"`) {
		t.Fatalf("应为 upstream_model_refresh_error/server_error: %s", body)
	}
	if !strings.Contains(body, "503") {
		t.Fatalf("应透出上游原因: %s", body)
	}
}

// GET 不应命中该路由：方法不匹配统一回 JSON 404 not_found（与原版一致，§18.3）。
func TestModelsRefreshRejectsGet(t *testing.T) {
	s := newTestServer(t, func(o *Options) {
		o.ModelSync = func(context.Context) (int, error) { return 1, nil }
	})
	rec := do(t, s, http.MethodGet, "/console/api/models/refresh")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET 应为 404，实际 %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "not_found") {
		t.Fatalf("应带 not_found: %s", rec.Body.String())
	}
}

// 同步失败时响应体不能出现 token 之类的凭据（错误文本来自上游，需过滤）。
func TestModelsRefreshErrorHasNoToken(t *testing.T) {
	s := newTestServer(t, func(o *Options) {
		o.ModelSync = func(context.Context) (int, error) {
			return 0, errors.New("上游返回 HTTP 401：token 已过期")
		}
	})
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/console/api/models/refresh", nil))
	if strings.Contains(rec.Body.String(), "Bearer") || strings.Contains(rec.Body.String(), "cf_token") {
		t.Fatalf("响应泄露凭据: %s", rec.Body.String())
	}
}
