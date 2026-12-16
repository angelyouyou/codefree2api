// upstream_wire.go 把 internal/upstream 接到配置、凭据与模型目录上：
// 构造签名客户端、把上游发现的模型映射成目录条目、执行一次同步。
//
// 这里的定位是"装配"而非"业务"：upstream 包不知道目录，目录不知道 HTTP，
// 由本文件负责两者的形状转换，便于任一侧独立测试。

package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"codefree2api/internal/api"
	"codefree2api/internal/auth"
	"codefree2api/internal/config"
	"codefree2api/internal/model"
	"codefree2api/internal/upstream"
)

// EnvSigningSecret 是签名密钥的环境变量名（§5.4：绝不写入配置文件或仓库）。
const EnvSigningSecret = "CODEFREE_SIGNING_SECRET"

// appLogger 是本文件需要的日志能力（与 upstream.Logger 同形）。
//
// 用接口而不是 *logging.Logger：测试可以注入一个只记录消息的假实现，
// 不必为了断言"有没有告警"去解析 JSON 日志行。
type appLogger interface {
	// Debug 记录调试日志。
	Debug(msg string, args ...any)
	// Info 记录信息日志。
	Info(msg string, args ...any)
	// Warn 记录告警日志。
	Warn(msg string, args ...any)
	// Error 记录错误日志。
	Error(msg string, args ...any)
}

// authCredentials 用 auth.Manager 实现 upstream.Credentials。
type authCredentials struct {
	mgr *auth.Manager
}

// AccessToken 返回当前可用的访问令牌（必要时由 Manager 内部先刷新）。
func (c authCredentials) AccessToken(ctx context.Context) string {
	if c.mgr == nil {
		return ""
	}
	snap := c.mgr.Snapshot(ctx)
	if snap.Status != auth.StatusAuthorized && snap.Status != auth.StatusEnvironment {
		return ""
	}
	cred, ok := c.mgr.Credential()
	if !ok {
		return ""
	}
	return cred.AccessToken
}

// CfToken 返回上游 `X-Cf-Token` 头要的 x_cf_token（与 access_token 是两种令牌）。
//
// 和 AccessToken 一样先走 Snapshot：它会按需触发刷新，因此这里拿到的总是
// "尽量新鲜"的 cf 令牌（x_cf_token 只有 30 分钟，不刷新就会在第二次请求时过期）。
func (c authCredentials) CfToken(ctx context.Context) string {
	if c.mgr == nil {
		return ""
	}
	_ = c.mgr.Snapshot(ctx)
	cred, ok := c.mgr.Credential()
	if !ok {
		return ""
	}
	return cred.CfToken
}

// Identity 返回 user_id / project_id（缺失时为空，请求就不发对应头）。
func (c authCredentials) Identity() (string, string) {
	if c.mgr == nil {
		return "", ""
	}
	cred, ok := c.mgr.Credential()
	if !ok {
		return "", ""
	}
	return cred.UserID, cred.ProjectID
}

// resolveSigningSecret 解析签名密钥及其来源。
//
// 优先级：真实环境变量 / .env > 发布构建注入的 CompiledSigningSecret。
// 发布包因此无需用户再配置 .env；本地仍可用环境变量覆盖，便于换密钥和联调。
func resolveSigningSecret() (string, string) {
	if secret := strings.TrimSpace(os.Getenv(EnvSigningSecret)); secret != "" {
		return secret, "env"
	}
	if secret := strings.TrimSpace(upstream.CompiledSigningSecret); secret != "" {
		return secret, "compiled"
	}
	return "", ""
}

// newUpstreamClient 按配置构造签名客户端。
//
// 签名密钥优先从 `CODEFREE_SIGNING_SECRET` 读取（启动早期会加载 .env），
// 没有时回退到发布构建注入的全局密钥。两者都没有时**不阻止启动**，网关仍可提供
// 控制台与 /healthz，只有真正调用上游时才报错，表现为一条清晰的上游错误而不是启动即崩。
func newUpstreamClient(cfg *config.Config, mgr *auth.Manager, lg appLogger) (*upstream.Client, error) {
	secret, source := resolveSigningSecret()
	client, err := upstream.New(upstream.Options{
		BaseURL: cfg.BaseURL,
		// AppID 与 OAuth client_id 是同一个值（§5.2 H-03）。
		AppID:         auth.DefaultClientID,
		SigningSecret: secret,
		ClientVersion: cfg.ClientVersion,
		Credentials:   authCredentials{mgr: mgr},
		Logger:        lg,
	})
	if err != nil {
		return nil, err
	}
	if !client.SignerReady() {
		lg.Warn("未设置签名密钥，上游调用会失败", "env", EnvSigningSecret, "hint", "写入 .env、设置环境变量，或使用带内置密钥的发布包")
	} else {
		lg.Debug("签名密钥已就绪", "source", source)
	}
	return client, nil
}

// authEndpoints 按 base-url 推导授权端点。
//
// 为什么不能写死：`-base-url` 可以指向自建/假上游（联调与端到端测试都靠它），
// 那时换 token 与取 x_cf_token 也必须跟着走同一个主机，否则测试会打到真实云端。
func authEndpoints(cfg *config.Config) (tokenURL, userInfoURL string) {
	tokenURL, userInfoURL = auth.DefaultTokenURL, auth.DefaultUserInfoURL
	if cfg == nil {
		return tokenURL, userInfoURL
	}
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" || base == upstream.DefaultBaseURL {
		return tokenURL, userInfoURL
	}
	if u, err := upstream.Endpoint(base, "/api/usercenterbackend/oauth/access_token"); err == nil {
		tokenURL = u
	}
	if u, err := upstream.Endpoint(base, "/api/usercenterbackend/user"); err == nil {
		userInfoURL = u
	}
	return tokenURL, userInfoURL
}

// syncCatalog 拉一次上游目录并写入 model.Catalog。
//
// 主路径是 E-03（客户端版本端点，实测返回真实模型清单），E-02（供应商目录）作为兜底：
// 实测 E-02 返回的是空数组，只在它真的给出模型时才采用。
// 返回相对旧目录的新增条数。任何失败都由调用方决定是告警还是回退——本函数不吞错误。
func syncCatalog(ctx context.Context, client *upstream.Client, cat *model.Catalog, lg appLogger) (int, error) {
	if client == nil {
		return 0, errors.New("上游客户端未初始化")
	}
	if cat == nil {
		return 0, errors.New("模型目录未初始化")
	}
	discovered, source, err := discoverUpstreamModels(ctx, client, lg)
	if err != nil {
		if errors.Is(err, upstream.ErrSignatureMissing) {
			return 0, fmt.Errorf("缺少签名密钥（环境变量 %s），无法同步模型目录", EnvSigningSecret)
		}
		return 0, err
	}
	models := make([]model.Model, 0, len(discovered))
	for _, d := range discovered {
		models = append(models, model.Model{
			ID:              d.ID,
			DisplayName:     firstNonEmpty(d.Name, d.ID),
			ContextWindow:   d.ContextWindow,
			MaxInputTokens:  d.MaxInputTokens,
			MaxOutputTokens: d.MaxOutputTokens,
			OwnedBy:         firstNonEmpty(d.Provider, "codefree"),
			Capabilities: model.Capabilities{
				Image:     d.Image,
				Reasoning: d.Reasoning,
				Tools:     d.Tools,
			},
		})
	}
	n, err := cat.Sync(ctx, models)
	if err != nil {
		return n, fmt.Errorf("写入模型目录失败：%w", err)
	}
	lg.Info("模型目录已同步", "source", source, "count", n)
	return n, nil
}

// discoverUpstreamModels 依次尝试 E-03 与 E-02，返回第一个非空结果与来源标识。
//
// 先 E-03 是因为实测它才是真实模型来源；E-02 返回 `{"providers":[]}`，
// 解析出 0 条时不应把它当成"目录为空"而覆盖内置目录。
func discoverUpstreamModels(ctx context.Context, client *upstream.Client, lg appLogger) ([]upstream.DiscoveredModel, string, error) {
	var err error
	if client.ClientVersion() != "" {
		var models []upstream.DiscoveredModel
		models, err = client.FetchClientModels(ctx)
		if err == nil && len(models) > 0 {
			return models, "client-versions", nil
		}
		if err != nil && !errors.Is(err, upstream.ErrNoModels) {
			lg.Warn("客户端版本端点拉取模型目录失败，尝试供应商目录", "err", err.Error())
		}
	}
	fallback, fallbackErr := client.FetchProviders(ctx)
	if fallbackErr == nil && len(fallback) > 0 {
		return fallback, "providers", nil
	}
	if err != nil {
		return nil, "", err
	}
	if fallbackErr != nil {
		return nil, "", fallbackErr
	}
	return nil, "", upstream.ErrNoModels
}

// firstNonEmpty 返回第一个非空（去空白后）字符串。
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// chatBackend 把 upstream.Client 适配成 api.ChatBackend。
//
// 适配器的主要职责是**翻译错误**：api 层只能看到 api.UpstreamError，
// 不能（也不应）认识 upstream.APIError —— 这样"上游 406 要提示重新登录"只写一处。
type chatBackend struct {
	client *upstream.Client
}

// Chat 发起一次 chat 调用并返回响应体（流式时为 SSE）。
func (b chatBackend) Chat(ctx context.Context, payload map[string]any, model, sessionID, traceID string) (io.ReadCloser, error) {
	if b.client == nil {
		return nil, errors.New("上游客户端未初始化")
	}
	resp, err := b.client.Chat(ctx, payload, model, sessionID, traceID)
	if err != nil {
		return nil, translateUpstreamError(err)
	}
	return resp.Body, nil
}

// translateUpstreamError 把 upstream 的错误翻译成 api.UpstreamError。
//
// 未知错误原样返回（api 会归为 502 upstream_error），
// 不要为了"统一”而把原因丢掉。
func translateUpstreamError(err error) error {
	var apiErr *upstream.APIError
	if errors.As(err, &apiErr) {
		return &api.UpstreamError{
			Status:       apiErr.Status,
			Message:      apiErr.Message,
			Unauthorized: apiErr.Unauthorized(),
		}
	}
	// 429 优先取结构化类型，以便把 Retry-After 一起传给客户端。
	var rl *upstream.RateLimitError
	if errors.As(err, &rl) {
		return &api.UpstreamError{
			Status: 429, Message: rl.Message, RateLimited: true, RetryAfter: rl.RetryAfter,
		}
	}
	if errors.Is(err, upstream.ErrRateLimited) {
		return &api.UpstreamError{Status: 429, Message: err.Error(), RateLimited: true}
	}
	return err
}
