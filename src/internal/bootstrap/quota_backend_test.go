// quota_backend_test.go 只覆盖翻译这一层：把上游结构翻成控制台 DTO 时，
// 「空值怎么表达」最容易出错（前端靠空串判断"上游没给"）。
package bootstrap

import (
	"testing"
	"time"

	"codefree2api/internal/upstream"
)

// sampleQuota 是 2026-12-13 实测形状的最小副本：5H 未启动、7D 98%。
func sampleQuota() *upstream.Quota {
	reset := time.Date(2026, 12, 15, 15, 38, 29, 0, time.FixedZone("", 8*3600))
	return &upstream.Quota{
		Level:  upstream.QuotaLevel{Level: "L4", DisplayName: "L4"},
		Status: upstream.QuotaStatusBypassed,
		Reason: upstream.QuotaReasonOutsideWorkTime,
		FiveHour: upstream.QuotaWindow{
			Period: upstream.QuotaPeriodFiveHour,
			Status: upstream.QuotaWindowNotStarted,
			Limit:  165000000,
		},
		SevenDay: upstream.QuotaWindow{
			Period:         upstream.QuotaPeriodSevenDay,
			Status:         upstream.QuotaWindowActive,
			Used:           592806359,
			Limit:          600000000,
			UsagePercent:   98,
			WarningPercent: 70,
			ResetAt:        &reset,
		},
		WorkTime: upstream.QuotaWorkTime{TimeZone: "Asia/Shanghai", StartTime: "08:30", EndTime: "17:30"},
	}
}

// 头部字段：等级、整体状态、快照时刻要逐项落地。
func TestToQuotaSnapshotHeader(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	snap := toQuotaSnapshot(sampleQuota(), now)
	if snap.Level != "L4" {
		t.Fatalf("等级 = %q", snap.Level)
	}
	if snap.Status != "BYPASSED" || snap.Reason != "OUTSIDE_WORK_TIME" {
		t.Fatalf("状态 = %q / %q", snap.Status, snap.Reason)
	}
	if !snap.FetchedAt.Equal(now) {
		t.Fatalf("FetchedAt = %s", snap.FetchedAt)
	}
}

// 窗口字段：没时间戳的窗口必须留空串，别让前端拿到 0001-01-01。
func TestToQuotaSnapshotWindows(t *testing.T) {
	snap := toQuotaSnapshot(sampleQuota(), time.Now())
	if snap.FiveHour.ResetAt != "" || snap.FiveHour.StartedAt != "" {
		t.Fatalf("5H 时间不应被填成零值：%+v", snap.FiveHour)
	}
	if snap.SevenDay.ResetAt != "2026-12-15T15:38:29+08:00" {
		t.Fatalf("7D 重置时刻 = %q", snap.SevenDay.ResetAt)
	}
	if snap.SevenDay.Used != 592806359 || snap.SevenDay.UsagePercent != 98 {
		t.Fatalf("7D 数值 = %+v", snap.SevenDay)
	}
}

// 说明字段：生效时段要透传，升级路径为空时不能瞎编。
func TestToQuotaSnapshotMeta(t *testing.T) {
	snap := toQuotaSnapshot(sampleQuota(), time.Now())
	if snap.WorkStart != "08:30" || snap.WorkEnd != "17:30" || snap.WorkTimeZone != "Asia/Shanghai" {
		t.Fatalf("工作时段 = %+v", snap)
	}
	if snap.NextLevel != "" || snap.CanUpgrade {
		t.Fatalf("不可升级时应为空：%q / %v", snap.NextLevel, snap.CanUpgrade)
	}
}

// 等级展示名缺失时退回标识，别让页面显示空白。
func TestQuotaLevelNameFallback(t *testing.T) {
	if got := quotaLevelName(upstream.QuotaLevel{Level: "L5"}); got != "L5" {
		t.Fatalf("退化为 %q", got)
	}
	if got := quotaLevelName(upstream.QuotaLevel{Level: "L5", DisplayName: "L5 专业版"}); got != "L5 专业版" {
		t.Fatalf("优先展示名，得到 %q", got)
	}
}
