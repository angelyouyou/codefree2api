// quota_backend_live_test.go 覆盖额度通道的缓存、强制刷新与鉴权错误翻译。
//
// 缓存必须只影响"是否打上游"，不能改变快照内容；401/403/406 要翻译成
// api.ErrQuotaUnauthorized，让控制台能提示重新登录，而不是显示原始 HTTP 错误。

package bootstrap

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"codefree2api/internal/api"
	"codefree2api/internal/upstream"
)

// newQuotaServer 返回固定响应的额度端点，并记录被调用次数。
func newQuotaServer(t *testing.T, status int, body string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != upstream.QuotaPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// nil 客户端表示"尚未授权"，通道本身也必须返回 nil。
func TestNewQuotaBackendNilClient(t *testing.T) {
	if got := newQuotaBackend(nil); got != nil {
		t.Fatalf("nil 客户端应返回 nil，实际 %#v", got)
	}
}

// 未强制刷新时命中缓存，force 时穿透；快照内容保持一致。
func TestQuotaBackendCachesUntilForced(t *testing.T) {
	srv, calls := newQuotaServer(t, http.StatusOK, `{
		"level": {"level": "L4", "displayName": "L4"},
		"quotaStatus": "BYPASSED",
		"sevenDay": {"status": "ACTIVE", "used": 1, "limit": 2, "usagePercent": 50}
	}`)
	backend := newQuotaBackend(newUpstreamTestClient(t, srv.URL))
	if backend == nil {
		t.Fatal("有效客户端不应返回 nil")
	}
	first, err := backend.Quota(context.Background(), false)
	if err != nil {
		t.Fatalf("首次查询失败：%v", err)
	}
	if first.Level != "L4" || first.SevenDay.UsagePercent != 50 {
		t.Fatalf("快照 = %+v", first)
	}
	if _, err := backend.Quota(context.Background(), false); err != nil {
		t.Fatalf("缓存查询失败：%v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("缓存期内应只打一次上游，实际 %d", got)
	}
	if _, err := backend.Quota(context.Background(), true); err != nil {
		t.Fatalf("强制刷新失败：%v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("force 应穿透缓存，实际 %d", got)
	}
}

// 缓存过期后要重新拉取，避免控制台永远显示旧额度。
func TestQuotaBackendExpiresCache(t *testing.T) {
	srv, calls := newQuotaServer(t, http.StatusOK, `{"level":{"level":"L1"},"quotaStatus":"ACTIVE"}`)
	backend := newQuotaBackend(newUpstreamTestClient(t, srv.URL)).(*quotaBackend)
	backend.ttl = time.Hour
	backend.fetchedAt = time.Now().Add(-2 * time.Hour)
	backend.cached = api.QuotaSnapshot{Level: "stale"}
	if _, err := backend.Quota(context.Background(), false); err != nil {
		t.Fatalf("过期刷新失败：%v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("过期后应重新请求，实际 %d", calls.Load())
	}
}

// 鉴权类状态码必须翻译成 ErrQuotaUnauthorized；其他错误原样上抛。
func TestQuotaBackendTranslatesUnauthorized(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotAcceptable} {
		srv, _ := newQuotaServer(t, status, `{"code":"UNAUTHORIZED","message":"login required"}`)
		backend := newQuotaBackend(newUpstreamTestClient(t, srv.URL))
		_, err := backend.Quota(context.Background(), false)
		if !errors.Is(err, api.ErrQuotaUnauthorized) {
			t.Fatalf("状态 %d 错误 = %v，期望 ErrQuotaUnauthorized", status, err)
		}
	}
	srv, _ := newQuotaServer(t, http.StatusInternalServerError, `{"message":"boom"}`)
	backend := newQuotaBackend(newUpstreamTestClient(t, srv.URL))
	if _, err := backend.Quota(context.Background(), false); err == nil || errors.Is(err, api.ErrQuotaUnauthorized) {
		t.Fatalf("500 应原样上抛，实际 %v", err)
	}
}

// 可升级时 NextLevel/NextUpgradeAt 要落到 DTO；空时间保持空串。
func TestToQuotaSnapshotNextLevel(t *testing.T) {
	next := upstream.QuotaLevel{Level: "L5", DisplayName: "L5 专业版"}
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	q := &upstream.Quota{NextLevel: &next, NextUpgradeAt: &at, CanUpgrade: true}
	snap := toQuotaSnapshot(q, time.Now())
	if snap.NextLevel != "L5 专业版" || snap.NextUpgradeAt != "2026-12-20T12:00:00Z" || !snap.CanUpgrade {
		t.Fatalf("升级字段 = %+v", snap)
	}
}

// 降级响应缺窗口时回填上次成功快照，并标注数据实际获取时刻。
func TestQuotaBackendBackfillsLastGoodWhenDegraded(t *testing.T) {
	var degraded atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(quotaProbeBody(degraded.Load())))
	}))
	t.Cleanup(srv.Close)
	backend := newQuotaBackend(newUpstreamTestClient(t, srv.URL))

	good, err := backend.Quota(context.Background(), true)
	if err != nil {
		t.Fatalf("首次查询失败：%v", err)
	}
	degraded.Store(true)
	stale, err := backend.Quota(context.Background(), true)
	if err != nil {
		t.Fatalf("降级查询失败：%v", err)
	}
	assertStaleSnapshot(t, good, stale)
}

// quotaProbeBody 返回额度探针的两种响应，避免测试函数里堆分支。
func quotaProbeBody(degraded bool) string {
	if degraded {
		return `{"level":{"level":"L5"},"quotaStatus":"DEGRADED","statusReason":"REDIS_UNAVAILABLE"}`
	}
	return `{"level":{"level":"L5"},"quotaStatus":"ACTIVE",
		"fiveHour":{"status":"ACTIVE","used":10,"limit":100,"usagePercent":10},
		"sevenDay":{"status":"ACTIVE","used":40,"limit":100,"usagePercent":40}}`
}

// assertStaleSnapshot 校验降级快照回填了上次窗口数据与获取时刻。
func assertStaleSnapshot(t *testing.T, good, stale api.QuotaSnapshot) {
	t.Helper()
	if !stale.Stale {
		t.Fatal("降级快照应标记 Stale")
	}
	if stale.DataAt == nil || !stale.DataAt.Equal(good.FetchedAt) {
		t.Fatalf("DataAt = %v，期望 %v", stale.DataAt, good.FetchedAt)
	}
	if stale.FiveHour.Used != 10 || stale.FiveHour.Status != "ACTIVE" || stale.SevenDay.Used != 40 {
		t.Fatalf("窗口未回填上次记录：%+v / %+v", stale.FiveHour, stale.SevenDay)
	}
	if stale.FetchedAt.Before(good.FetchedAt) {
		t.Fatalf("FetchedAt 应更新为本次查询时刻：%v < %v", stale.FetchedAt, good.FetchedAt)
	}
}

// 从未成功获取过窗口数据时，降级快照不得伪造上次记录。
func TestQuotaBackendDegradedWithoutHistoryKeepsWindowsEmpty(t *testing.T) {
	srv, _ := newQuotaServer(t, http.StatusOK, `{"level":{"level":"L5"},"quotaStatus":"DEGRADED","statusReason":"REDIS_UNAVAILABLE"}`)
	backend := newQuotaBackend(newUpstreamTestClient(t, srv.URL))

	snap, err := backend.Quota(context.Background(), false)
	if err != nil {
		t.Fatalf("降级查询失败：%v", err)
	}
	if !snap.Stale || snap.DataAt != nil {
		t.Fatalf("无历史时不应有 DataAt：stale=%v dataAt=%v", snap.Stale, snap.DataAt)
	}
	if snap.FiveHour.Status != "" || snap.SevenDay.Status != "" {
		t.Fatalf("无历史时窗口应保持为空：%+v / %+v", snap.FiveHour, snap.SevenDay)
	}
}
