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
	"strconv"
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
	// Stale 表示窗口数据不是本次实时返回（额度服务降级时回填上次成功快照）。
	Stale bool `json:"stale"`
	// DataAt 是窗口数据的实际获取时刻；Stale 为真且为空表示从未成功获取过。
	DataAt *time.Time `json:"data_at,omitempty"`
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

// QuotaUpgrader 执行一次升级并读取升级历史。
//
// 与 QuotaBackend 一样只暴露接口：真正的上游调用与落库在装配层，api 包不 import
// internal/upstream 或 internal/store（§14.2 分层约束）。
type QuotaUpgrader interface {
	Upgrade(ctx context.Context) (QuotaUpgradeResult, error)
	UpgradeHistory(ctx context.Context, limit int) ([]QuotaUpgradeRecord, error)
}

// QuotaUpgradeResult 是控制台升级接口的响应体。
type QuotaUpgradeResult struct {
	// Status 是 APPLIED（已生效）或 PENDING_SYNC（待下游同步）。
	Status string `json:"status"`
	// Quota 是升级后的最新快照；PENDING_SYNC 时可能为空。
	Quota *QuotaSnapshot `json:"quota,omitempty"`
}

// QuotaUpgradeRecord 是一条升级历史。
type QuotaUpgradeRecord struct {
	// FromLevel 是升级前等级展示名。
	FromLevel string `json:"from_level"`
	// ToLevel 是升级后等级展示名。
	ToLevel string `json:"to_level"`
	// Status 是升级结果：APPLIED / PENDING_SYNC / FAILED。
	Status string `json:"status"`
	// Reason 是失败原因码（成功时为空）。
	Reason string `json:"reason,omitempty"`
	// Message 是给人看的一句话（成功时可为空）。
	Message string `json:"message,omitempty"`
	// CreatedAt 是这次升级的发起时刻。
	CreatedAt time.Time `json:"created_at"`
}

// quotaUpgradeHistoryView 是 `GET /console/api/quota/upgrades` 的响应体。
type quotaUpgradeHistoryView struct {
	Items []QuotaUpgradeRecord `json:"items"`
}

// ErrUpgradeInProgress 表示已有升级在进行。
//
// 单独做哨兵：前端要把它和"不满足升级条件"分开提示（后者引导用户看规则，
// 前者只需稍后重试）。
var ErrUpgradeInProgress = errors.New("已有升级在进行")

// QuotaUpgradeFailedError 是 bootstrap 翻译后的升级失败（保留上游状态码与 code）。
type QuotaUpgradeFailedError struct {
	// Status 是响应用的 HTTP 状态码；0 时按 503 处理。
	Status int
	// Code 是错误信封里的 code（前端据此分支提示）。
	Code string
	// Message 是给人看的一句话。
	Message string
}

// Error 实现 error。
func (e *QuotaUpgradeFailedError) Error() string { return e.Message }

// handleConsoleQuotaUpgrade 处理 `POST /console/api/quota/upgrade`。
func (s *Server) handleConsoleQuotaUpgrade(w http.ResponseWriter, r *http.Request) {
	if s.opts.QuotaUpgrade == nil {
		s.writeError(w, http.StatusServiceUnavailable, "upgrade_unavailable", "尚未完成授权，无法升级。")
		return
	}
	res, err := s.opts.QuotaUpgrade.Upgrade(r.Context())
	if err != nil {
		s.writeQuotaUpgradeError(w, err)
		return
	}
	// PENDING_SYNC 表示"已受理、下游异步生效"：用 202 让前端知道还要轮询额度，
	// 而不是把它当成已生效的 200 直接刷新展示。
	status := http.StatusOK
	if res.Status == "PENDING_SYNC" {
		status = http.StatusAccepted
	}
	writeJSON(w, status, res)
}

// writeQuotaUpgradeError 把升级错误映射成控制台错误信封。
func (s *Server) writeQuotaUpgradeError(w http.ResponseWriter, err error) {
	var failed *QuotaUpgradeFailedError
	switch {
	case errors.Is(err, ErrUpgradeInProgress):
		s.writeError(w, http.StatusConflict, "upgrade_in_progress", "升级正在进行，请稍候。")
	case errors.Is(err, ErrQuotaUnauthorized):
		s.writeError(w, http.StatusUnauthorized, "unauthorized", "授权已失效，请重新登录后再试。")
	case errors.As(err, &failed):
		// bootstrap 已把上游状态码翻译好，这里原样透传；缺省按"暂不可用"处理，
		// 避免 0 状态码写进响应行。
		if failed.Status == 0 {
			failed.Status = http.StatusServiceUnavailable
		}
		s.writeError(w, failed.Status, failed.Code, failed.Message)
	default:
		if s.opts.Logger != nil {
			s.opts.Logger.Warn("额度升级失败", "err", err)
		}
		s.writeError(w, http.StatusServiceUnavailable, "upgrade_unavailable", "暂时无法完成升级，请稍后重试。")
	}
}

// handleConsoleQuotaUpgrades 处理 `GET /console/api/quota/upgrades`。
func (s *Server) handleConsoleQuotaUpgrades(w http.ResponseWriter, r *http.Request) {
	if s.opts.QuotaUpgrade == nil {
		// 未装配时回空列表而不是 503：历史区块不该因为"还没授权"整块报错。
		writeJSON(w, http.StatusOK, quotaUpgradeHistoryView{Items: []QuotaUpgradeRecord{}})
		return
	}
	limit := 10
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	items, err := s.opts.QuotaUpgrade.UpgradeHistory(r.Context(), limit)
	if err != nil {
		s.writeError(w, http.StatusServiceUnavailable, "upgrade_unavailable", "暂时无法读取升级历史。")
		return
	}
	if items == nil {
		items = []QuotaUpgradeRecord{}
	}
	writeJSON(w, http.StatusOK, quotaUpgradeHistoryView{Items: items})
}
