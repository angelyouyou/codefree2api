// server.go 组装 HTTP 路由：/healthz、/console 静态资源，以及后续的 /v1 兼容 API。
//
// 分层（§14.2）：api 只依赖内部包与标准库，**不 import internal/platform**；
// 平台能力由 cmd/server 注入。业务状态（数据库、授权、并发计数）通过 Options 里的
// 函数提供，api 自身不持有存储与上游客户端——这样路由层可以在没有真实依赖的情况下
// 单测（见 server_test.go）。

package api

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"time"

	"codefree2api/internal/config"
	"codefree2api/internal/settings"
)

// AuthInfo 是 /healthz 需要的上游授权快照（由 auth 包提供，当前未接入）。
type AuthInfo struct {
	// Status 是授权状态字："unauthenticated" / "authorized" / "expired" / "environment"。
	Status string
	// UserID 是上游用户 ID；输出到 /healthz 时必须脱敏（见 maskUserID）。
	UserID string
	// Account 是用户邮箱或用户名；输出到 /healthz 时必须脱敏（见 maskAccount）。
	Account string
	// ExpiresAt 是 access token 过期时间；零值表示未知。
	ExpiresAt time.Time
	// RefreshExpiresAt 是 refresh token 过期时间；零值表示未知。
	RefreshExpiresAt time.Time
}

// Options 是组装 api 层所需的全部外部依赖。
//
// 全部字段都是可选的：为零时使用"保守的安全默认值"（未初始化 / 未授权 / 0 并发），
// 使 M0 阶段就能启动并暴露真实状态，而不是靠假数据冒充就绪。
type Options struct {
	// Version 是当前程序版本号，供控制台关于/页脚展示。
	Version string
	// BuildTime 是当前程序构建时间，供控制台关于/页脚展示。
	BuildTime string
	// Config 是已校验的配置，必须非空（New 会拒绝 nil）。
	Config *config.Config
	// Console 是内嵌控制台资源（console.FS()）；nil 表示不挂载 /console。
	Console fs.FS
	// DatabaseStatus 返回数据库状态字，如 "ok" / "uninitialized" / "error: ..."；nil 视为未初始化。
	DatabaseStatus func(ctx context.Context) string
	// AuthInfo 返回上游授权快照；nil 视为未授权。
	AuthInfo func(ctx context.Context) AuthInfo
	// ActiveRequests 返回当前在途上游请求数；nil 视为 0。
	ActiveRequests func() int
	// AuthControl 是控制台登录编排器；nil 表示不启用交互式登录。
	AuthControl AuthControl
	// Catalog 是模型目录；nil 表示未装配（`/v1/models` 返回空列表）。
	Catalog Catalog
	// ModelSync 拉取一次上游目录并落库；nil 表示不支持（刷新端点返回 501）。
	ModelSync ModelSync
	// DesktopSettings 是桌面端系统设置读写口；nil 表示非桌面形态（设置端点返回 501）。
	DesktopSettings DesktopSettings
	// SwitchPort 在保存桌面端端口设置后在线切换监听端口（nil 表示仅落盘、需重启生效）。
	SwitchPort func(settings.Settings) (string, error)
	// ListenAddr 返回本进程**实际**监听地址（如 "127.0.0.1:55984"）；nil 或空表示未知。
	//
	// 配置里的 `127.0.0.1:0`（自动端口）看不出真实端口，而保存设置时又必须认出
	// "用户填的就是自己正在用的端口"——否则旧实例自占会被误报成端口冲突。
	ListenAddr func() string
	// Quota 是上游额度只读通道；nil 表示未装配（页面显示"先完成授权"）。
	Quota QuotaBackend
	// QuotaUpgrade 执行额度等级升级并读取历史；nil 表示未装配。
	QuotaUpgrade QuotaUpgrader
	// ProbePort 判断端口此刻能否绑定；nil 用 settings.ProbePort（试绑 127.0.0.1）。
	//
	// 抽成函数只为测试：真实实现要真占一个端口，断言"被占用"时不能依赖环境。
	ProbePort func(port int) error
	// Chat 是上游 chat 能力；nil 表示未装配（`/v1/chat/completions` 返回 501）。
	Chat ChatBackend
	// Limiter 是上游并发闸门；nil 表示不限制。
	Limiter *Limiter
	// ResponseStore 是 Responses 留档存储；nil 表示不支持链式追问与 GET/DELETE（相关端点返回 501）。
	ResponseStore ResponseStore
	// Record 是请求摘要的落库口；nil 表示不统计（控制台用量/分布为空）。
	Record RequestRecorder
	// ConsoleData 是控制台历史/用量端点的数据源；nil 表示留档库未启用（端点返回 503）。
	//
	// 与 ResponseStore 分开：留档"读单条"是协议能力（GET /v1/responses/{id}），
	// 而"列历史/统计用量"只是控制台展示，缺库时不应影响协议面。
	ConsoleData ConsoleData
	// Logger 是请求日志器；nil 表示不打日志（测试默认如此，保持输出干净）。
	Logger Logger
	// Now 提供时钟，便于测试断言时间格式化与请求耗时；nil 用 time.Now。
	Now func() time.Time
}

// Server 持有路由表与依赖，可被 http.Server 或 httptest 直接使用。
type Server struct {
	opts Options
	mux  *http.ServeMux
	now  func() time.Time
	// auth 是交互式登录编排器；nil 表示未启用（相关端点返回 501）。
	auth AuthControl
}

// New 校验依赖并注册路由。Config 为 nil 属于调用方编程错误，直接返回错误。
func New(o Options) (*Server, error) {
	if o.Config == nil {
		return nil, errors.New("api: Options.Config 不能为空")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	s := &Server{opts: o, mux: http.NewServeMux(), now: o.Now, auth: o.AuthControl}
	s.routes()
	return s, nil
}

// Handler 返回可直接挂到 http.Server 的处理器（外层已包请求日志）。
//
// 日志包在 mux 外面，因此 404/405 这类"没人处理的请求"也会被记录——
// 排查"为什么客户端 404"时这行日志往往就是答案。
func (s *Server) Handler() http.Handler {
	// 顺序有意：先选定 trace id，再记录日志——否则日志里的 trace_id 与响应头不一致。
	// withUnknownRouteJSON 紧贴 mux：它只改写 404/405（见 errors.go），
	// 放在日志/panic 兜底之内，正常的流式响应不经过它。
	return withTraceID(s.withRequestLog(s.withRecover(s.withUnknownRouteJSON(s.mux))))
}

// routes 注册全部路由。
//
// 使用 Go 1.22+ 的方法路由（"GET /path"），方法不匹配时标准库自动返回 405，
// 无需在 handler 里手写 MethodNotAllowed。
// /{$} 精确匹配根路径，避免 "GET /" 变成通配前缀而吞掉其他路由。
func (s *Server) routes() {
	s.mux.HandleFunc("GET /{$}", s.handleRoot)
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /favicon.ico", s.handleFaviconFallback)
	s.mux.HandleFunc("GET /v1/models", s.handleModels)
	s.mux.HandleFunc("POST /v1/chat/completions", s.handleChatCompletions)
	// Anthropic Messages 兼容面（§6.3）：上游只认 chat，本层做双向转换。
	s.mux.HandleFunc("POST /v1/messages", s.handleAnthropicMessages)
	s.mux.HandleFunc("POST /v1/messages/count_tokens", s.handleAnthropicCountTokens)
	// Responses 兼容面（§6.4）：链式追问与留档回查。
	s.mux.HandleFunc("POST /v1/responses", s.handleResponses)
	s.mux.HandleFunc("GET /v1/responses/{id}", s.handleResponseByID)
	s.mux.HandleFunc("DELETE /v1/responses/{id}", s.handleDeleteResponse)
	s.mux.HandleFunc("POST /console/api/models/refresh", s.handleModelsRefresh)
	// 控制台模型列表：与 `/v1/models` 同构但免网关凭据，供内嵌页面直接消费。
	s.mux.HandleFunc("GET /console/api/models", s.handleConsoleModels)
	// 控制台设置页：桌面端端口自动/手动（写入数据目录，重启生效）。
	s.mux.HandleFunc("GET /console/api/settings", s.handleGetSettings)
	s.mux.HandleFunc("PUT /console/api/settings", s.handlePutSettings)
	// 控制台“测试”页：复用同一批 handler，但不要求网关凭据（页面本身不持密钥）。
	// 具体取舍与“控制台 API 一律开放”一致，见 console_auth_test.go。
	s.mux.HandleFunc("POST /console/api/chat/completions", s.consoleRoute(s.handleChatCompletions))
	s.mux.HandleFunc("POST /console/api/responses", s.consoleRoute(s.handleResponses))
	s.mux.HandleFunc("GET /console/api/responses/{id}", s.consoleRoute(s.handleResponseByID))
	s.mux.HandleFunc("DELETE /console/api/responses/{id}", s.consoleRoute(s.handleDeleteResponse))
	// 控制台背景页消费的只读数据 + 别名读写（§16.2）。
	s.mux.HandleFunc("/console/api/aliases", s.handleConsoleAliases)
	s.mux.HandleFunc("GET /console/api/responses", s.handleConsoleResponses)
	s.mux.HandleFunc("GET /console/api/requests", s.handleConsoleRequests)
	s.mux.HandleFunc("DELETE /console/api/requests/{id}", s.handleConsoleDeleteRequest)
	// 概览页的上游额度：只读、带短缓存，读不到不报 5xx。
	s.mux.HandleFunc("GET /console/api/quota", s.handleConsoleQuota)
	// 额度等级升级与升级历史：写操作走装配层的升级编排器。
	s.mux.HandleFunc("POST /console/api/quota/upgrade", s.handleConsoleQuotaUpgrade)
	s.mux.HandleFunc("GET /console/api/quota/upgrades", s.handleConsoleQuotaUpgrades)
	s.mux.HandleFunc("GET /console/api/model-usage", s.handleConsoleModelUsage)
	s.mux.HandleFunc("GET /console/api/request-history", s.handleConsoleRequestHistory)
	s.mux.HandleFunc("GET /console/api/openapi.json", s.handleOpenAPISpec)
	// 一键接入脚本（§8.2）：只允许本机来源，默认地址按实际监听地址改写。
	s.mux.HandleFunc("GET /setup.sh", s.handleSetupSh)
	s.mux.HandleFunc("GET /setup.ps1", s.handleSetupPS)
	// 交互式登录（§6.2）：start/status/complete/logout 供控制台调用，回调由浏览器直接访问。
	s.mux.HandleFunc("POST /auth/codefree/start", s.handleAuthStart)
	s.mux.HandleFunc("GET /auth/codefree/status", s.handleAuthStatus)
	s.mux.HandleFunc("POST /auth/codefree/complete", s.handleAuthComplete)
	s.mux.HandleFunc("POST /auth/codefree/logout", s.handleAuthLogout)
	// 授权页会按 state 里编码的地址把浏览器送到 /oauth2callback（原版用的是同一个路径）。
	s.mux.HandleFunc("GET /oauth2callback", s.handleOAuthCallback)
	// 旧回调地址保留：升级前的 state 或用户收藏的回调地址仍能落地。
	s.mux.HandleFunc("GET /login/oauth-srdcloud-redirect", s.handleOAuthCallback)

	if s.opts.Console != nil {
		s.mux.HandleFunc("GET /console", s.handleConsoleRedirect)
		s.mux.HandleFunc("GET /console/{$}", s.handleConsoleIndex)
		s.mux.HandleFunc("GET /console/assets/{asset}", s.handleConsoleViteAsset)
		s.mux.HandleFunc("GET /console/{asset}", s.handleConsoleAsset)
	}
}

// handleRoot 把根路径跳到控制台（对齐原版：打开即控制台）。
func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/console/", http.StatusFound)
}

// handleFaviconFallback 让浏览器对 /favicon.ico 的自动请求也能拿到图标，
// 避免控制台日志里出现无意义的 404（图标本身是 SVG，Content-Type 如实标注）。
func (s *Server) handleFaviconFallback(w http.ResponseWriter, r *http.Request) {
	if s.opts.Console == nil {
		http.NotFound(w, r)
		return
	}
	serveAsset(w, r, s.opts.Console, "favicon.svg")
}
