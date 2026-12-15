// quota_test.go 覆盖概览页额度端点的契约：未装配不报错、失败不报 5xx、
// 鉴权类失败能被归到 unauthorized（页面靠它提示重新登录）。
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// fakeQuota 是可控的额度后端。
type fakeQuota struct {
	snap  QuotaSnapshot
	err   error
	force bool
	calls int
}

// Quota 返回预设结果并记录 force 参数。
func (f *fakeQuota) Quota(_ context.Context, force bool) (QuotaSnapshot, error) {
	f.calls++
	f.force = force
	return f.snap, f.err
}

// decodeQuotaView 解析响应体。
func decodeQuotaView(t *testing.T, body []byte) quotaView {
	t.Helper()
	var v quotaView
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("解析响应失败: %v（body=%s）", err, body)
	}
	return v
}

// 没有额度通道时（未授权启动）：200 + available=false，页面据此显示"先授权"。
func TestConsoleQuotaNotConfigured(t *testing.T) {
	srv := newTestServer(t, nil)
	rr := do(t, srv, "GET", "/console/api/quota")
	if rr.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200", rr.Code)
	}
	v := decodeQuotaView(t, rr.Body.Bytes())
	if v.Available || v.Reason != "not_configured" || !strings.Contains(v.Message, "授权管理") {
		t.Fatalf("响应 = %+v", v)
	}
}

// 装配了额度通道：透传快照，并支持 ?force=1 穿透缓存。
func TestConsoleQuotaAvailable(t *testing.T) {
	snap := QuotaSnapshot{
		Level:  "L4",
		Status: "ACTIVE",
		FiveHour: QuotaWindowSnapshot{
			Period: "5H", Status: "ACTIVE", Used: 100, Limit: 1000, UsagePercent: 10, WarningPercent: 70,
		},
		SevenDay: QuotaWindowSnapshot{
			Period: "7D", Status: "ACTIVE", Used: 900, Limit: 1000, UsagePercent: 90, WarningPercent: 70,
			ResetAt: "2026-12-15T15:38:29+08:00",
		},
		WorkTimeZone: "Asia/Shanghai", WorkStart: "08:30", WorkEnd: "17:30",
		FetchedAt: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC),
	}
	backend := &fakeQuota{snap: snap}
	srv := newTestServer(t, func(o *Options) { o.Quota = backend })

	v := decodeQuotaView(t, do(t, srv, "GET", "/console/api/quota").Body.Bytes())
	if !v.Available || v.Quota == nil {
		t.Fatalf("响应 = %+v", v)
	}
	if v.Quota.Level != "L4" || v.Quota.SevenDay.UsagePercent != 90 {
		t.Fatalf("快照未透传：%+v", v.Quota)
	}
	if backend.force {
		t.Fatal("默认不应强制穿透缓存")
	}

	// 刷新按钮带 force=1。
	_ = do(t, srv, "GET", "/console/api/quota?force=1")
	if !backend.force {
		t.Fatal("force=1 应透传到后端")
	}
}

// 鉴权类失败：200 + unauthorized，页面提示重新登录而不是报 5xx。
func TestConsoleQuotaUnauthorized(t *testing.T) {
	backend := &fakeQuota{err: fmt.Errorf("%w：上游返回 HTTP 401", ErrQuotaUnauthorized)}
	srv := newTestServer(t, func(o *Options) { o.Quota = backend })

	rr := do(t, srv, "GET", "/console/api/quota")
	if rr.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200（额度读不到不该让概览页整块报错）", rr.Code)
	}
	v := decodeQuotaView(t, rr.Body.Bytes())
	if v.Available || v.Reason != "unauthorized" || !strings.Contains(v.Message, "重新登录") {
		t.Fatalf("响应 = %+v", v)
	}
	if strings.Contains(v.Message, "401") {
		t.Fatalf("不应把上游原始报文暴露给页面: %+v", v)
	}
}

// 其它上游失败归类成 upstream_error，页面只拿到可执行提示，不拿上游原始报文。
func TestConsoleQuotaUpstreamError(t *testing.T) {
	backend := &fakeQuota{err: errors.New("上游返回 HTTP 500：boom")}
	srv := newTestServer(t, func(o *Options) { o.Quota = backend })

	v := decodeQuotaView(t, do(t, srv, "GET", "/console/api/quota").Body.Bytes())
	if v.Available || v.Reason != "upstream_error" || !strings.Contains(v.Message, "刷新") {
		t.Fatalf("响应 = %+v", v)
	}
	if strings.Contains(v.Message, "HTTP 500") || strings.Contains(v.Message, "boom") {
		t.Fatalf("不应把上游原始报文暴露给页面: %+v", v)
	}
}
