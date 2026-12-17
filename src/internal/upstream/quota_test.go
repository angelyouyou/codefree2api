// quota_test.go 锁死额度端点的两件事：请求头必须与 chat 不同（要 Bearer），
// 以及响应解析对上游的真实形状（2026-12-13 实测）成立。
package upstream

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

// realQuotaBody 是 2026-12-13 实测响应的脱敏副本：字段名、单位、时间格式都保持原样。
// 上游改字段名时这条会先失败，而不是等页面显示成 0。
const realQuotaBody = `{
  "level": {"level": "L4", "displayName": "L4"},
  "vip": false,
  "quotaStatus": "BYPASSED",
  "statusReason": "OUTSIDE_WORK_TIME",
  "fiveHour": {"status": "NOT_STARTED", "used": 0, "limit": 165000000, "usagePercent": 0,
    "warningPercent": 70, "startedAt": null, "resetAt": null},
  "sevenDay": {"status": "ACTIVE", "used": 592806359, "limit": 600000000, "usagePercent": 98,
    "warningPercent": 70, "startedAt": "2026-12-08T15:38:29.955+08:00",
    "resetAt": "2026-12-15T15:38:29+08:00"},
  "quotaWorkTime": {"timeZone": "Asia/Shanghai", "startTime": "08:30", "endTime": "17:30"},
  "gradingPending": false,
  "canUpgrade": false,
  "nextLevel": null,
  "nextUpgradeAt": "2026-12-15T15:38:29+08:00"
}`

// 额度请求要带 Bearer、要打对路径，且不能带 chat 专属头。
func TestFetchQuotaSendsBearerNotChatHeaders(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(realQuotaBody))
	})
	c := newClient(t, srv.URL, nil)

	if _, err := c.FetchQuota(context.Background()); err != nil {
		t.Fatalf("查询额度失败: %v", err)
	}
	got := (*seen)[0]
	if got.Path != QuotaPath {
		t.Fatalf("路径 = %q，期望 %q", got.Path, QuotaPath)
	}
	// 只带 X-Cf-Token 时上游回 406，必须补 Bearer。
	if want := "Bearer tok-abc"; got.Header.Get(HeaderAuthorization) != want {
		t.Fatalf("Authorization = %q，期望 %q", got.Header.Get(HeaderAuthorization), want)
	}
	if got.Header.Get(HeaderCfToken) == "" {
		t.Fatal("X-Cf-Token 仍要发（Bearer 是补充，不是替代）")
	}
	// chat 头会让上游把这次查询当成 chat 请求。
	for _, h := range []string{HeaderQuotaSchema, HeaderCodefreeClient, HeaderSubService} {
		if v := got.Header.Get(h); v != "" {
			t.Fatalf("%s = %q，额度端点不应发送 chat 专属头", h, v)
		}
	}
}

// fetchQuotaFromRealBody 起一个只回实测响应的假上游，返回解析结果。
func fetchQuotaFromRealBody(t *testing.T) *Quota {
	t.Helper()
	srv, _, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(realQuotaBody))
	})
	q, err := newClient(t, srv.URL, nil).FetchQuota(context.Background())
	if err != nil {
		t.Fatalf("查询额度失败: %v", err)
	}
	return q
}

// 实测响应的头部与两个窗口要能原样解析（单位是 token，百分比由上游给）。
func TestFetchQuotaParsesWindows(t *testing.T) {
	q := fetchQuotaFromRealBody(t)
	if q.Level.Level != "L4" || q.Level.DisplayName != "L4" {
		t.Fatalf("等级 = %+v", q.Level)
	}
	if q.Status != QuotaStatusBypassed || q.Reason != QuotaReasonOutsideWorkTime {
		t.Fatalf("状态 = %s / %q", q.Status, q.Reason)
	}
	if q.Enforced() {
		t.Fatal("BYPASSED 时不应判定为「正在限额」")
	}
	// 5 小时窗口还没启动：没有 startedAt，也不该被当成"已耗尽"。
	if q.FiveHour.Status != QuotaWindowNotStarted || q.FiveHour.StartedAt != nil {
		t.Fatalf("5H 窗口 = %+v", q.FiveHour)
	}
	if q.FiveHour.Limit != 165000000 {
		t.Fatalf("5H 额度 = %d，期望 165000000", q.FiveHour.Limit)
	}
	if q.SevenDay.UsagePercent != 98 {
		t.Fatalf("7D 百分比 = %d", q.SevenDay.UsagePercent)
	}
}

// 时间字段与工作时段：上游给 +08:00，解析后必须是同一时刻。
func TestFetchQuotaParsesTimes(t *testing.T) {
	q := fetchQuotaFromRealBody(t)
	if q.SevenDay.Period != QuotaPeriodSevenDay {
		t.Fatalf("7D 周期 = %q", q.SevenDay.Period)
	}
	if got, want := q.SevenDay.Remaining(), int64(7193641); got != want {
		t.Fatalf("7D 剩余 = %d，期望 %d", got, want)
	}
	if q.SevenDay.ResetAt == nil {
		t.Fatal("7D 应有重置时刻")
	}
	want := time.Date(2026, 12, 15, 15, 38, 29, 0, time.FixedZone("", 8*3600))
	if !q.SevenDay.ResetAt.Equal(want) {
		t.Fatalf("重置时刻 = %s，期望 %s", q.SevenDay.ResetAt, want)
	}
	if q.WorkTime.TimeZone != "Asia/Shanghai" || q.WorkTime.StartTime != "08:30" || q.WorkTime.EndTime != "17:30" {
		t.Fatalf("工作时段 = %+v", q.WorkTime)
	}
	// 不可升级时仍要给出下次可升级时刻（页面用它显示"下次可升级"）。
	if q.NextUpgradeAt == nil || q.CanUpgrade {
		t.Fatalf("下一升级时刻 = %v，可升级 = %v", q.NextUpgradeAt, q.CanUpgrade)
	}
}

// 401 要能被识别成"鉴权类"，装配层据此提示重新登录。
func TestFetchQuotaUnauthorized(t *testing.T) {
	srv, _, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"Status":401,"Detail":"Bad credentials"}`))
	})
	_, err := newClient(t, srv.URL, nil).FetchQuota(context.Background())
	if err == nil {
		t.Fatal("401 应返回错误")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("错误类型 = %T，期望 *APIError", err)
	}
	if !apiErr.Unauthorized() {
		t.Fatalf("401 应判为鉴权失败：%+v", apiErr)
	}
}

// 耗尽窗口要能列出来（装配层与页面都靠它）。
func TestQuotaExhausted(t *testing.T) {
	q := Quota{
		FiveHour: QuotaWindow{Status: QuotaWindowExhausted},
		SevenDay: QuotaWindow{Status: QuotaWindowExhausted},
	}
	got := q.Exhausted()
	if len(got) != 2 || got[0] != QuotaPeriodFiveHour || got[1] != QuotaPeriodSevenDay {
		t.Fatalf("耗尽窗口 = %v", got)
	}
	if (Quota{SevenDay: QuotaWindow{Status: QuotaWindowActive}}).Exhausted() != nil {
		t.Fatal("还有余量时不应报耗尽")
	}
}

// 坏时间戳不能让整次查询失败：界面上少一行时间，好过整页报错。
func TestParseQuotaTimeToleratesBadValues(t *testing.T) {
	bad := "not-a-time"
	if parseQuotaTime(&bad) != nil {
		t.Fatal("非法时间应返回 nil")
	}
	empty := ""
	if parseQuotaTime(&empty) != nil {
		t.Fatal("空串应返回 nil")
	}
	ok := "2026-12-08T15:38:29.955+08:00"
	got := parseQuotaTime(&ok)
	if got == nil || got.Year() != 2026 {
		t.Fatalf("合法时间应解析出来：%v", got)
	}
}

// TestUpgradeQuotaSendsPostNoChatHeaders 验证升级用 POST、无请求体、带 Bearer 且不发 chat 专属头。
func TestUpgradeQuotaSendsPostNoChatHeaders(t *testing.T) {
	srv, seen, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"APPLIED","quota":{"level":{"level":"L6","displayName":"L6"},
			"vip":false,"quotaStatus":"ACTIVE","statusReason":null,
			"fiveHour":{"status":"ACTIVE","used":0,"limit":1,"usagePercent":0,"warningPercent":70},
			"sevenDay":{"status":"ACTIVE","used":0,"limit":1,"usagePercent":0,"warningPercent":70},
			"quotaWorkTime":{"timeZone":"Asia/Shanghai","startTime":"08:30","endTime":"17:30"},
			"gradingPending":false,"canUpgrade":false,"nextLevel":null,"nextUpgradeAt":null}}`))
	})
	c := newClient(t, srv.URL, nil)

	up, err := c.UpgradeQuota(context.Background())
	if err != nil {
		t.Fatalf("升级失败: %v", err)
	}
	got := (*seen)[0]
	assertUpgradeRequestShape(t, got)
	assertNoChatOnlyHeaders(t, got)
	if up.Status != "APPLIED" || up.Quota == nil || up.Quota.Level.Level != "L6" {
		t.Fatalf("解析结果 = %+v", up)
	}
}

// assertUpgradeRequestShape 断言升级请求用 POST、无请求体、带 Bearer。
func assertUpgradeRequestShape(t *testing.T, got captureRequest) {
	t.Helper()
	if got.Method != http.MethodPost || got.Path != QuotaUpgradePath {
		t.Fatalf("请求 = %s %s，期望 POST %s", got.Method, got.Path, QuotaUpgradePath)
	}
	if got.Body != "" {
		t.Fatalf("升级不应带请求体，实际 %q", got.Body)
	}
	if want := "Bearer tok-abc"; got.Header.Get(HeaderAuthorization) != want {
		t.Fatalf("Authorization = %q，期望 %q", got.Header.Get(HeaderAuthorization), want)
	}
}

// assertNoChatOnlyHeaders 断言升级端点不携带 chat 专属头。
func assertNoChatOnlyHeaders(t *testing.T, got captureRequest) {
	t.Helper()
	for _, h := range []string{HeaderQuotaSchema, HeaderCodefreeClient, HeaderSubService} {
		if v := got.Header.Get(h); v != "" {
			t.Fatalf("%s = %q，升级端点不应发送 chat 专属头", h, v)
		}
	}
}

// TestUpgradeQuotaPendingSync 验证 202 且仅带状态时解析为 PENDING_SYNC、额度为 nil。
func TestUpgradeQuotaPendingSync(t *testing.T) {
	srv, _, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"status":"PENDING_SYNC"}`))
	})
	up, err := newClient(t, srv.URL, nil).UpgradeQuota(context.Background())
	if err != nil {
		t.Fatalf("升级失败: %v", err)
	}
	if up.Status != "PENDING_SYNC" || up.Quota != nil {
		t.Fatalf("解析结果 = %+v", up)
	}
}

// TestUpgradeQuotaConflict 验证 409 解析为 *QuotaUpgradeError 且字段齐全、不算鉴权错误。
func TestUpgradeQuotaConflict(t *testing.T) {
	srv, _, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"code":"AI_QUOTA_UPGRADE_NOT_AVAILABLE","message":"当前不满足升级条件","reason":"LEVEL_NOT_USER_UPGRADABLE","requestId":"req-1"}`))
	})
	_, err := newClient(t, srv.URL, nil).UpgradeQuota(context.Background())
	var qe *QuotaUpgradeError
	if !errors.As(err, &qe) {
		t.Fatalf("错误 = %v，期望 *QuotaUpgradeError", err)
	}
	if qe.Status != 409 || qe.Code != "AI_QUOTA_UPGRADE_NOT_AVAILABLE" ||
		qe.Reason != "LEVEL_NOT_USER_UPGRADABLE" || qe.RequestID != "req-1" {
		t.Fatalf("错误字段 = %+v", qe)
	}
	if qe.Unauthorized() {
		t.Fatal("409 不应算鉴权错误")
	}
}

// TestUpgradeQuotaUnauthorized 验证 401 解析为鉴权类 *QuotaUpgradeError。
func TestUpgradeQuotaUnauthorized(t *testing.T) {
	srv, _, _ := newSignedServer(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"unauthorized"}`))
	})
	_, err := newClient(t, srv.URL, nil).UpgradeQuota(context.Background())
	var qe *QuotaUpgradeError
	if !errors.As(err, &qe) || !qe.Unauthorized() {
		t.Fatalf("错误 = %v，期望鉴权类 QuotaUpgradeError", err)
	}
}
