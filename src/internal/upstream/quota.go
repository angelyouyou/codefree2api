// quota.go 读取上游的 token 额度（`GET /api/aebackend/quota/v1/me`）。
//
// 2026-12-13 实测（真实账号、真实签名）：上游按 token 记账，用「5 小时 + 7 天」两个
// 滑动窗口卡额度，并且只在工作日的工作时段内生效；不在时段内时返回
// `quotaStatus: BYPASSED` + `statusReason: OUTSIDE_WORK_TIME`，既不拦也不计入。
// 分析见 docs/analysis/upstream-quota-billing.md。
//
// 与 chat 端点的两点差异：
//  1. 必须带 `Authorization: Bearer <access_token>`（只带 X-Cf-Token 会 406）；
//  2. 不带 chat 专属头（quota schema / codefreeClient / subService）。
package upstream

import (
	"context"
	"errors"
	"time"
)

// QuotaPath 是额度查询端点。
const QuotaPath = "/api/aebackend/quota/v1/me"

// 额度窗口的周期标识。
const (
	// QuotaPeriodFiveHour 是"从窗口内第一条消息起算 5 小时"的短窗口。
	QuotaPeriodFiveHour = "5H"
	// QuotaPeriodSevenDay 是滚动 7 天的周窗口。
	QuotaPeriodSevenDay = "7D"
)

// 窗口状态（上游 `status` 字段）。
const (
	// QuotaWindowNotStarted 表示短窗口还没被使用过（startedAt 为空）。
	QuotaWindowNotStarted = "NOT_STARTED"
	// QuotaWindowActive 表示窗口计时中，还有余量。
	QuotaWindowActive = "ACTIVE"
	// QuotaWindowExhausted 表示窗口已耗尽。
	QuotaWindowExhausted = "EXHAUSTED"
)

// 整体额度状态（上游 `quotaStatus` 字段）。
const (
	// QuotaStatusActive 表示额度正常生效。
	QuotaStatusActive = "ACTIVE"
	// QuotaStatusBypassed 表示本次请求不限额（非工作时间或 VIP）。
	QuotaStatusBypassed = "BYPASSED"
	// QuotaStatusDegraded 表示额度服务自身不可用，客户端降级显示。
	QuotaStatusDegraded = "DEGRADED"
)

// 不限额的具体原因（上游 `statusReason` 字段）。
const (
	// QuotaReasonOutsideWorkTime 表示不在工作时段。
	QuotaReasonOutsideWorkTime = "OUTSIDE_WORK_TIME"
	// QuotaReasonVIP 表示 VIP 不限量。
	QuotaReasonVIP = "VIP"
	// QuotaReasonConfigUnavailable 表示额度系统暂时不可用。
	QuotaReasonConfigUnavailable = "CONFIG_UNAVAILABLE"
)

// QuotaWorkTime 是额度生效的工作时段。
type QuotaWorkTime struct {
	// TimeZone 是 IANA 时区名，如 `Asia/Shanghai`。
	TimeZone string `json:"time_zone"`
	// StartTime 是开始时刻，`HH:MM`。
	StartTime string `json:"start_time"`
	// EndTime 是结束时刻，`HH:MM`。
	EndTime string `json:"end_time"`
}

// QuotaWindow 是一个额度窗口的快照。
type QuotaWindow struct {
	// Period 是窗口标识：`5H` / `7D`。
	Period string `json:"period"`
	// Status 是窗口状态：NOT_STARTED / ACTIVE / EXHAUSTED。
	Status string `json:"status"`
	// Used 是已用 token 数。
	Used int64 `json:"used"`
	// Limit 是窗口额度（token）。
	Limit int64 `json:"limit"`
	// UsagePercent 是上游算好的使用百分比（0–100，可能超过 100）。
	UsagePercent int `json:"usage_percent"`
	// WarningPercent 是上游下发的告警线（实测 70）。
	WarningPercent int `json:"warning_percent"`
	// StartedAt 是窗口起算时刻；短窗口未启动时为空。
	StartedAt *time.Time `json:"started_at,omitempty"`
	// ResetAt 是窗口重置时刻；未启动时为空。
	ResetAt *time.Time `json:"reset_at,omitempty"`
}

// Remaining 返回剩余 token 数（不会为负）。
func (w QuotaWindow) Remaining() int64 {
	if w.Limit <= w.Used {
		return 0
	}
	return w.Limit - w.Used
}

// QuotaLevel 是用户等级。
type QuotaLevel struct {
	// Level 是等级标识，如 `L4`。
	Level string `json:"level"`
	// DisplayName 是展示名（上游目前与 Level 相同）。
	DisplayName string `json:"display_name"`
}

// Quota 是额度查询的解析结果。
type Quota struct {
	// Level 是当前等级。
	Level QuotaLevel `json:"level"`
	// VIP 表示是否 VIP（不限量）。
	VIP bool `json:"vip"`
	// Status 是整体状态：ACTIVE / BYPASSED / DEGRADED。
	Status string `json:"status"`
	// Reason 是不限额/降级的原因，正常时为空。
	Reason string `json:"reason,omitempty"`
	// FiveHour 是 5 小时窗口。
	FiveHour QuotaWindow `json:"five_hour"`
	// SevenDay 是 7 天窗口。
	SevenDay QuotaWindow `json:"seven_day"`
	// WorkTime 是额度生效时段。
	WorkTime QuotaWorkTime `json:"work_time"`
	// CanUpgrade 表示当前是否可申请升级。
	CanUpgrade bool `json:"can_upgrade"`
	// NextLevel 是下一等级；不可升级时为空。
	NextLevel *QuotaLevel `json:"next_level,omitempty"`
	// NextUpgradeAt 是下次可升级时刻。
	NextUpgradeAt *time.Time `json:"next_upgrade_at,omitempty"`
	// GradingPending 表示等级评定中。
	GradingPending bool `json:"grading_pending"`
}

// Enforced 报告此刻额度是否真的在拦人。
//
// BYPASSED（非工作时间 / VIP）与 DEGRADED（额度服务不可用）都放行；
// 只有 ACTIVE 且某个窗口耗尽才会拦。
func (q Quota) Enforced() bool {
	return q.Status == QuotaStatusActive
}

// Exhausted 返回已耗尽的窗口周期列表（空表示还有余量）。
func (q Quota) Exhausted() []string {
	var out []string
	if q.FiveHour.Status == QuotaWindowExhausted {
		out = append(out, QuotaPeriodFiveHour)
	}
	if q.SevenDay.Status == QuotaWindowExhausted {
		out = append(out, QuotaPeriodSevenDay)
	}
	return out
}

// quotaPayload 是上游响应的线格式；字段名与上游一致，解析后转成对外的 Quota。
type quotaPayload struct {
	Level struct {
		Level       string `json:"level"`
		DisplayName string `json:"displayName"`
	} `json:"level"`
	VIP           bool               `json:"vip"`
	QuotaStatus   string             `json:"quotaStatus"`
	StatusReason  string             `json:"statusReason"`
	FiveHour      quotaWindowPayload `json:"fiveHour"`
	SevenDay      quotaWindowPayload `json:"sevenDay"`
	QuotaWorkTime struct {
		TimeZone  string `json:"timeZone"`
		StartTime string `json:"startTime"`
		EndTime   string `json:"endTime"`
	} `json:"quotaWorkTime"`
	GradingPending bool `json:"gradingPending"`
	CanUpgrade     bool `json:"canUpgrade"`
	NextLevel      *struct {
		Level       string `json:"level"`
		DisplayName string `json:"displayName"`
	} `json:"nextLevel"`
	NextUpgradeAt *string `json:"nextUpgradeAt"`
}

// quotaWindowPayload 是单个窗口的线格式。
type quotaWindowPayload struct {
	Status         string  `json:"status"`
	Used           int64   `json:"used"`
	Limit          int64   `json:"limit"`
	UsagePercent   int     `json:"usagePercent"`
	WarningPercent int     `json:"warningPercent"`
	StartedAt      *string `json:"startedAt"`
	ResetAt        *string `json:"resetAt"`
}

// FetchQuota 拉取一次额度。未授权时上游回 401/406，调用方按"需要重新登录"处理。
func (c *Client) FetchQuota(ctx context.Context) (*Quota, error) {
	var payload quotaPayload
	if err := c.DoJSON(ctx, Request{Method: "GET", Path: QuotaPath, Bearer: true}, &payload); err != nil {
		return nil, err
	}
	return toQuota(payload), nil
}

// toQuota 把线格式额度转成对外结构。
func toQuota(payload quotaPayload) *Quota {
	q := &Quota{
		Level:    QuotaLevel{Level: payload.Level.Level, DisplayName: payload.Level.DisplayName},
		VIP:      payload.VIP,
		Status:   payload.QuotaStatus,
		Reason:   payload.StatusReason,
		FiveHour: toQuotaWindow(QuotaPeriodFiveHour, payload.FiveHour),
		SevenDay: toQuotaWindow(QuotaPeriodSevenDay, payload.SevenDay),
		WorkTime: QuotaWorkTime{
			TimeZone:  payload.QuotaWorkTime.TimeZone,
			StartTime: payload.QuotaWorkTime.StartTime,
			EndTime:   payload.QuotaWorkTime.EndTime,
		},
		CanUpgrade:     payload.CanUpgrade,
		GradingPending: payload.GradingPending,
		NextUpgradeAt:  parseQuotaTime(payload.NextUpgradeAt),
	}
	if payload.NextLevel != nil {
		q.NextLevel = &QuotaLevel{Level: payload.NextLevel.Level, DisplayName: payload.NextLevel.DisplayName}
	}
	return q
}

// QuotaUpgradePath 是额度升级端点。
const QuotaUpgradePath = QuotaPath + "/upgrade"

// QuotaUpgrade 是一次升级调用的结果。
type QuotaUpgrade struct {
	// Status 是升级状态，如 APPLIED / PENDING_SYNC；上游缺省时按 APPLIED 处理。
	Status string
	// Quota 是升级后的额度快照；上游未返回额度时为 nil。
	Quota *Quota
}

// QuotaUpgradeError 是升级被拒时的结构化错误（HTTP 409 等）。
type QuotaUpgradeError struct {
	// Status 是上游 HTTP 状态码，如 409。
	Status int
	// Code 是上游错误码，如 `AI_QUOTA_UPGRADE_NOT_AVAILABLE`。
	Code string
	// Reason 是上游给出的具体原因，如 `LEVEL_NOT_USER_UPGRADABLE`。
	Reason string
	// Message 是面向用户的错误说明。
	Message string
	// RequestID 是上游 requestId，缺省时退回本地 trace ID。
	RequestID string
}

// Error 实现 error。
func (e *QuotaUpgradeError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "上游升级失败"
}

// Unauthorized 报告是否为鉴权类错误（与 APIError 同口径）。
func (e *QuotaUpgradeError) Unauthorized() bool {
	return e.Status == 401 || e.Status == 403 || e.Status == 406
}

// quotaUpgradePayload 是升级响应的线格式。
type quotaUpgradePayload struct {
	Status string        `json:"status"`
	Quota  *quotaPayload `json:"quota"`
}

// UpgradeQuota 发起一次等级升级。无请求体，签名方法为 POST。
func (c *Client) UpgradeQuota(ctx context.Context) (*QuotaUpgrade, error) {
	var payload quotaUpgradePayload
	if err := c.DoJSON(ctx, Request{Method: "POST", Path: QuotaUpgradePath, Bearer: true}, &payload); err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			// 优先暴露上游自带的 requestId；错误体没给时退回本地 trace ID，避免字段为空。
			requestID := apiErr.UpstreamRequestID
			if requestID == "" {
				requestID = apiErr.RequestID
			}
			return nil, &QuotaUpgradeError{
				Status:    apiErr.Status,
				Code:      apiErr.Code,
				Reason:    apiErr.Reason,
				Message:   apiErr.Message,
				RequestID: requestID,
			}
		}
		return nil, err
	}
	status := payload.Status
	if status == "" {
		status = "APPLIED"
	}
	up := &QuotaUpgrade{Status: status}
	if payload.Quota != nil {
		up.Quota = toQuota(*payload.Quota)
	}
	return up, nil
}

// toQuotaWindow 把线格式的窗口转成对外结构，并补上周期标识。
func toQuotaWindow(period string, w quotaWindowPayload) QuotaWindow {
	return QuotaWindow{
		Period:         period,
		Status:         w.Status,
		Used:           w.Used,
		Limit:          w.Limit,
		UsagePercent:   w.UsagePercent,
		WarningPercent: w.WarningPercent,
		StartedAt:      parseQuotaTime(w.StartedAt),
		ResetAt:        parseQuotaTime(w.ResetAt),
	}
}

// parseQuotaTime 解析上游的时间戳；解析不了返回 nil。
//
// 上游给的是带时区的 RFC3339（`2026-12-08T15:38:29.955+08:00`）；这里不因一个坏
// 时间戳让整次额度查询失败——界面上少一行时间，比整页报错有用。
func parseQuotaTime(raw *string) *time.Time {
	if raw == nil || *raw == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, *raw)
	if err != nil {
		return nil
	}
	return &t
}
