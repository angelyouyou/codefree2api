// quota.go 提供控制台「上游额度」只读端点。
//
// 上游把额度拆成「5 小时 + 7 天」两个窗口，并且只在工作日的工作时段内生效；
// 查询要走签名 + Bearer，且没有配额响应头可读。所以这里代理一次查询，把结果
// 归一成页面直接可用的形状，并在装配层做短缓存（见 cmd/server 的 QuotaCache），
// 避免每次开页面都打上游。
//
// 与其余 `/console/api/*` 一致：免网关凭据（页面本身不持密钥）。
package api

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// QuotaWindowSnapshot 是单个额度窗口的只读快照（已由装配层从 upstream 折算）。
type QuotaWindowSnapshot struct {
	// Period 是窗口标识：`5H` / `7D`。
	Period string `json:"period" openapi:"enum=5H|7D"`
	// Status 是 NOT_STARTED / ACTIVE / EXHAUSTED。
	Status string `json:"status" openapi:"enum=NOT_STARTED|ACTIVE|EXHAUSTED"`
	// Used 是已用 token 数。
	Used int64 `json:"used"`
	// Limit 是窗口额度（token）。
	Limit int64 `json:"limit"`
	// UsagePercent 是上游算好的百分比。
	UsagePercent int `json:"usage_percent"`
	// WarningPercent 是上游下发的告警线。
	WarningPercent int `json:"warning_percent"`
	// StartedAt 是窗口起算时刻（RFC3339），空表示上游没给（短窗口未启动）。
	StartedAt string `json:"started_at,omitempty"`
	// ResetAt 是窗口重置时刻（RFC3339），空表示上游没给。
	ResetAt string `json:"reset_at,omitempty"`
}

// QuotaSnapshot 是一次额度查询的结果。
type QuotaSnapshot struct {
	// Level 是等级展示名（如 `L4`）。
	Level string `json:"level"`
	// VIP 表示不限量。
	VIP bool `json:"vip"`
	// Status 是 ACTIVE / BYPASSED / DEGRADED。
	Status string `json:"status" openapi:"enum=ACTIVE|BYPASSED|DEGRADED"`
	// Reason 是 BYPASSED/DEGRADED 的原因（OUTSIDE_WORK_TIME / VIP / CONFIG_UNAVAILABLE）。
	Reason string `json:"reason,omitempty"`
	// FiveHour 是 5 小时窗口。
	FiveHour QuotaWindowSnapshot `json:"five_hour"`
	// SevenDay 是 7 天窗口。
	SevenDay QuotaWindowSnapshot `json:"seven_day"`
	// WorkTimeZone 是额度生效时段的时区（IANA 名）。
	WorkTimeZone string `json:"work_time_zone,omitempty"`
	// WorkStart 是生效时段的开始时刻，`HH:MM`。
	WorkStart string `json:"work_start,omitempty"`
	// WorkEnd 是生效时段的结束时刻，`HH:MM`。
	WorkEnd string `json:"work_end,omitempty"`
	// CanUpgrade 表示此刻是否可申请升级。
	CanUpgrade bool `json:"can_upgrade"`
	// NextLevel 是下一等级的展示名，不可升级时为空。
	NextLevel string `json:"next_level,omitempty"`
	// NextUpgradeAt 是下次可升级时刻（RFC3339），不可升级时为空。
	NextUpgradeAt string `json:"next_upgrade_at,omitempty"`
	// GradingPending 表示等级评定中。
	GradingPending bool `json:"grading_pending"`
	// FetchedAt 是这份快照的获取时刻（装配层缓存命中时是缓存写入时刻）。
	FetchedAt time.Time `json:"fetched_at"`
}

// QuotaBackend 拉取一次上游额度；装配层负责翻译与缓存。
//
// nil 表示未装配（例如还没授权起上游客户端），端点回 `available:false`。
type QuotaBackend interface {
	// Quota 返回额度快照；force 为真时跳过缓存。
	Quota(ctx context.Context, force bool) (QuotaSnapshot, error)
}

// quotaView 是 `GET /console/api/quota` 的响应体。
//
// 失败不返回 5xx：额度读不到不该让概览页整块变错误——页面按 available=false 展示
// 原因（未授权 / 上游不可达）即可，其余监控数据照常显示。
type quotaView struct {
	// Available 表示这次是否拿到了额度。
	Available bool `json:"available"`
	// Reason 是拿不到时的原因：not_configured / unauthorized / upstream_error。
	Reason string `json:"reason,omitempty"`
	// Message 是给人看的一句话。
	Message string `json:"message,omitempty"`
	// Quota 在 Available 为真时存在。
	Quota *QuotaSnapshot `json:"quota,omitempty"`
}

const (
	quotaMessageNotConfigured = "尚未完成授权。请到「授权管理」完成登录，再刷新本页。"
	quotaMessageUnauthorized  = "授权已失效或额度权限不足。请到「授权管理」重新登录，再刷新本页。"
	quotaMessageUpstream      = "暂时无法获取上游额度，请稍后点「刷新」重试。"
)

// quotaUnavailableMessage 把内部失败原因翻成用户可执行的一句话。
// 上游原始报文只进日志，不直接暴露到概览页。
func quotaUnavailableMessage(reason string) string {
	switch reason {
	case "not_configured":
		return quotaMessageNotConfigured
	case "unauthorized":
		return quotaMessageUnauthorized
	default:
		return quotaMessageUpstream
	}
}

// handleConsoleQuota 处理 `GET /console/api/quota`。
func (s *Server) handleConsoleQuota(w http.ResponseWriter, r *http.Request) {
	if s.opts.Quota == nil {
		writeJSON(w, http.StatusOK, quotaView{
			Available: false,
			Reason:    "not_configured",
			Message:   quotaUnavailableMessage("not_configured"),
		})
		return
	}
	// ?force=1 供「刷新」按钮绕过短缓存。
	force := r.URL.Query().Get("force") == "1"
	snap, err := s.opts.Quota.Quota(r.Context(), force)
	if err != nil {
		reason := quotaFailureReason(err)
		if s.opts.Logger != nil {
			s.opts.Logger.Warn("查询上游额度失败", "reason", reason, "err", err)
		}
		writeJSON(w, http.StatusOK, quotaView{
			Available: false,
			Reason:    reason,
			Message:   quotaUnavailableMessage(reason),
		})
		return
	}
	writeJSON(w, http.StatusOK, quotaView{Available: true, Quota: &snap})
}

// ErrQuotaUnauthorized 表示额度查询缺少有效凭据（上游 401/403/406）。
//
// 装配层把上游的鉴权类错误折成这个哨兵；页面据此提示"重新登录"，而不是把
// 一句上游报文直接糊在概览页上。
var ErrQuotaUnauthorized = errors.New("额度查询未授权")

// quotaFailureReason 把失败归类成页面可直接判断的几个值。
func quotaFailureReason(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, ErrQuotaUnauthorized) {
		return "unauthorized"
	}
	return "upstream_error"
}
