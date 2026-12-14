// health.go 实现 /healthz：对外暴露"能不能用"的唯一事实来源。
//
// 设计要点（§6.2）：
//   - 不返回任何 token、也不返回提示词内容；
//   - 字段集与前端 app.js 的消费点一一对应（status/database/auth_*/concurrency/
//     response_retention），少一个字段前端就显示 "--"；
//   - gateway_auth_required 只在开启网关鉴权时出现（TC-AUT-01/03 的硬性要求），
//     未开启时该键**必须缺席**而不是 false；
//   - 未就绪返回 503（§6.2 "未就绪 503"），让客户端与探针能区分"进程活着"与"能用"。

package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"codefree2api/internal/config"
)

// healthResponse 是 /healthz 的线格式。
//
// 字段顺序不影响 JSON 语义，但按前端展示顺序排列便于人工比对抓包。
type healthResponse struct {
	// Status 是总体状态："ok" 表示可用；其他值（如 "degraded"）表示部分能力缺失。
	Status string `json:"status"`
	// Configuration 表示配置是否已成功加载并通过校验（当前恒为 "ok"，否则进程不会启动）。
	Configuration string `json:"configuration"`
	// Database 是留档库状态："ok" / "uninitialized" / "error: ..."。
	Database string `json:"database"`
	// AuthMode 是配置的上游凭据模式：auto / oauth / environment。
	AuthMode string `json:"auth_mode"`
	// AuthStatus 是上游授权状态；未授权时是 "missing"（与原版同字，§18.3）。
	//
	// 内部 auth 包的字段值仍叫 "unauthenticated"，只在这里翻译成对外词表：
	// 对外词表一旦发布就不能随意改名，内部命名则可以随代码演进。
	AuthStatus string `json:"auth_status"`
	// AuthUserID 是脱敏后的上游用户 ID；未授权时输出空串。
	//
	// 不用 omitempty：原版始终给这个键（未授权时是 ""），控制台与脚本按"键存在"取值，
	// 键消失会让它们把"未登录"误判成"老版本网关"（§18.3）。
	AuthUserID string `json:"auth_user_id"`
	// AuthAccount 是脱敏后的邮箱或用户名（如 "z***n@chinatelecom.cn"）；未获取到时省略。
	AuthAccount string `json:"auth_account,omitempty"`
	// AuthExpiresAt 是 access token 过期时间（RFC3339）；未知时输出 null（与原版一致）。
	AuthExpiresAt *string `json:"auth_expires_at"`
	// AuthRefreshExpiresAt 是 refresh token 过期时间（RFC3339）；未知时输出 null。
	AuthRefreshExpiresAt *string `json:"auth_refresh_expires_at"`
	// ResponseRetention 是响应留档保留时长（Go duration 字符串，如 "168h0m0s"）。
	ResponseRetention string `json:"response_retention"`
	// Concurrency 是在途请求与并发上限。
	Concurrency concurrencyInfo `json:"concurrency"`
	// GatewayAuthRequired 仅在开启网关鉴权时出现（omitempty 保证未开启时该键缺席）。
	GatewayAuthRequired bool `json:"gateway_auth_required,omitempty"`
}

// concurrencyInfo 是 /healthz 里的并发快照。
type concurrencyInfo struct {
	// Active 是当前在途上游请求数。
	Active int `json:"active"`
	// Limit 是配置的并发上限。
	Limit int `json:"limit"`
}

// handleHealth 组装并输出健康快照。
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg := s.opts.Config

	db := "uninitialized"
	if s.opts.DatabaseStatus != nil {
		db = s.opts.DatabaseStatus(ctx)
	}

	auth := AuthInfo{Status: "unauthenticated"}
	if s.opts.AuthInfo != nil {
		auth = s.opts.AuthInfo(ctx)
	} else if cfg.AuthMode == config.AuthModeEnvironment && cfg.AccessToken != "" {
		// 未接入 auth 包时，environment 模式至少能如实反映"凭据来自环境变量"。
		auth = AuthInfo{Status: "environment", UserID: cfg.UserID}
	}

	active := 0
	if s.opts.ActiveRequests != nil {
		active = s.opts.ActiveRequests()
	}

	body := healthResponse{
		Status:               statusOf(db),
		Configuration:        "ok",
		Database:             db,
		AuthMode:             string(cfg.AuthMode),
		AuthStatus:           publicAuthStatus(auth.Status),
		AuthUserID:           maskUserID(auth.UserID),
		AuthAccount:          maskAccount(auth.Account),
		AuthExpiresAt:        formatTimePtr(auth.ExpiresAt),
		AuthRefreshExpiresAt: formatTimePtr(auth.RefreshExpiresAt),
		ResponseRetention:    cfg.ResponseRetention.String(),
		Concurrency:          concurrencyInfo{Active: active, Limit: cfg.MaxConcurrent},
		GatewayAuthRequired:  cfg.GatewayAuthRequired(),
	}

	code := http.StatusOK
	if body.Status != "ok" {
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, body)
}

// statusOf 把数据库状态折算为总体状态：库可用才算 ok，否则 degraded。
//
// 这里刻意"就低不就高"：宁可让探针提前报警，也不要在留档不可用时对外宣称健康
// （响应留档缺失会影响 /v1/responses 的 previous_response_id 语义）。
func statusOf(db string) string {
	if db == "ok" {
		return "ok"
	}
	return "degraded"
}

// maskUserID 把上游用户 ID 脱敏成 "3***4"（与原版一致）；过短的 ID 直接打码。
func maskUserID(id string) string {
	if id == "" {
		return ""
	}
	runes := []rune(id)
	if len(runes) <= 2 {
		return "***"
	}
	return string(runes[0]) + "***" + string(runes[len(runes)-1])
}

// maskAccount 把邮箱或用户名脱敏后再输出到 /healthz（绝不泄露明文）。
func maskAccount(account string) string {
	account = strings.TrimSpace(account)
	if account == "" {
		return ""
	}
	if at := strings.IndexByte(account, '@'); at > 0 {
		local, domain := account[:at], account[at:]
		runes := []rune(local)
		if len(runes) <= 2 {
			return string(runes[0]) + "***" + domain
		}
		return string(runes[0]) + "***" + string(runes[len(runes)-1]) + domain
	}
	runes := []rune(account)
	if len(runes) == 2 {
		return string(runes[0]) + "*"
	}
	return maskUserID(account)
}

// publicAuthStatus 把内部授权状态翻译成对外词表。
//
// 只有"没有任何凭据"这一档换词（unauthenticated → missing）：原版用 missing 表达
// "本地还没有登录记录"，与"登录过但失效"（expired）区分开。其余状态原样透出。
func publicAuthStatus(in string) string {
	if in == "unauthenticated" || in == "" {
		return "missing"
	}
	return in
}

// formatTimePtr 把时间格式化为 RFC3339 指针；零值返回 nil（JSON 里是 null）。
//
// 用指针而不是空串：原版对未知时间给 null，`null` 与 `""` 在客户端是两种判断
// （"不知道" vs "已清空"），不该混用。
func formatTimePtr(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

// writeJSON 统一 JSON 输出：显式 Content-Type、禁止嗅探、失败时兜底 500。
func writeJSON(w http.ResponseWriter, code int, v any) {
	buf, err := json.Marshal(v)
	if err != nil {
		// 结构体是我们自己定义的，理论上不可达；仍然给出可读的 500 而不是空响应。
		http.Error(w, `{"error":"internal"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = w.Write(append(buf, '\n'))
}
