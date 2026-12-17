// client.go 是带签名的上游 HTTP 客户端：负责请求头装配、错误分类与"一次请求一次 nonce"。

package upstream

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// 请求头名（§5.2 H-01…H-16）。
const (
	// HeaderAuthorization 是 `Bearer <access_token>`。
	//
	// 保留常量供其它端点（如用户信息接口）复用：chat 端点**不发**这个头，见 Do 的说明。
	HeaderAuthorization = "Authorization"
	// HeaderCfToken 是上游另一处读取的 token 头。
	HeaderCfToken = "X-Cf-Token"
	// HeaderCfAppID 是应用 ID。
	HeaderCfAppID = "X-Cf-AppId"
	// HeaderCfTimestamp 是 Unix 秒。
	HeaderCfTimestamp = "X-Cf-Timestamp"
	// HeaderCfNonce 是每请求唯一的随机串。
	HeaderCfNonce = "X-Cf-Nonce"
	// HeaderCfSignature 是 HMAC-SHA256 签名。
	HeaderCfSignature = "X-Cf-Signature"
	// HeaderQuotaSchema 仅 chat 端点发送，固定 `1`。
	HeaderQuotaSchema = "X-Codefree-Quota-Schema"
	// HeaderCodefreeClient 仅 chat 端点发送，固定 `codefreeo`。
	HeaderCodefreeClient = "codefreeClient"
	// HeaderClientType 是客户端类型，固定 `codefree-o`。
	HeaderClientType = "Clienttype"
	// HeaderClientVersion 是客户端版本；chat 端点缺了它上游会返回 200 `{"retCode":9}`。
	HeaderClientVersion = "Clientversion"
	// HeaderSubService 仅 chat 端点发送，固定 `codefree_o_chat`。
	HeaderSubService = "subService"
	// HeaderModelName 仅 chat 端点发送。
	HeaderModelName = "modelName"
	// HeaderSessionID 透传入站 `x-session-affinity`。
	HeaderSessionID = "sessionId"
	// HeaderUserID 是用户标识，缺了上游判 406（§5.2 H-14）。
	HeaderUserID = "userId"
	// HeaderProjectID 是工程标识，缺了上游判 406（§5.2 H-15）；默认发 `0`。
	HeaderProjectID = "projectId"
	// HeaderTraceID 是每请求的追踪 ID。
	HeaderTraceID = "X-Trace-Id"
)

// 请求头的固定取值与内部限制。
//
// 这些值散落在 Do 里时看不出"它们是一组协议口径"：Content-Type/Accept 决定上游
// 返回 JSON 还是 SSE，quota schema 与 codefreeClient 是 chat 端点校验的字面量。
// 提取成常量后，改动其中任何一个都必须显式改这里，评审时一眼可见。
const (
	// headerContentType 是请求体的媒体类型；上游只接受 JSON。
	headerContentType = "Content-Type"
	// headerAccept 决定上游返回普通 JSON 还是 SSE。
	headerAccept = "Accept"
	// headerUserAgent 是客户端标识头（上游未因 UA 拒绝过请求）。
	headerUserAgent = "User-Agent"
	// contentTypeJSON 是所有请求体的媒体类型（上游只接受 JSON）。
	contentTypeJSON = "application/json"
	// acceptJSON 是普通请求的 Accept；流式请求改用 acceptSSE。
	acceptJSON = "application/json"
	// acceptSSE 让上游返回 SSE 而不是一整个 JSON（R-19 实测）。
	acceptSSE = "text/event-stream"
	// quotaSchemaValue 是 chat 端点 `X-Codefree-Quota-Schema` 的固定值。
	quotaSchemaValue = "1"
	// codefreeClientValue 是 chat 端点 `codefreeClient` 的固定值。
	codefreeClientValue = "codefreeo"
	// userAgentVersionPrefix 拼成 `codefree-o/<version>` 形式的 UA。
	userAgentVersionPrefix = "codefree-o/"
	// headerRetryAfter 是 429 响应里客户端退避所需的秒数/时间点。
	headerRetryAfter = "Retry-After"
	// maxErrorBodyBytes 限制错误响应体读取量：够解析错误信息，又不至于被大 body 拖死。
	maxErrorBodyBytes = 8 << 10
	// maxResponseBodyBytes 限制 DoJSON 的响应体读取量（防止内存被畸形响应打爆）。
	maxResponseBodyBytes = 8 << 20
	// maxErrorSnippetBytes 是解析失败时回显的响应前缀长度（足够定位，又不刷屏）。
	maxErrorSnippetBytes = 200
	// maxErrorMessageBytes 是从非 JSON 错误体里截取可读信息的长度上限。
	maxErrorMessageBytes = 300
)

// SubServiceChat 是 chat 端点必需的 subService 取值（§5.2 H-09，v1.4 定稿）。
const SubServiceChat = "codefree_o_chat"

// DefaultProjectID 是 `projectId` 头的默认值（原版对每个请求都发 `0`）。
const DefaultProjectID = "0"

// ClientType 是 `Clienttype` 头的固定取值（实测：可省略，但原版恒发）。
const ClientType = "codefree-o"

// firstNonEmptyString 返回第一个非空（去空白后）字符串。
func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// Client 是带签名的上游客户端。
//
// 并发安全：除 http.Client 内的连接池外无共享可变状态；签名器无状态。
type Client struct {
	base          string
	http          *http.Client
	sign          *Signer
	creds         Credentials
	clientVersion string
	userAgent     string
	log           Logger
}

// Logger 是本包需要的最小日志接口（与 auth 包同样的做法：不 import 具体实现）。
type Logger interface {
	// Debug 记录调试日志。
	Debug(msg string, args ...any)
	// Info 记录信息日志。
	Info(msg string, args ...any)
	// Warn 记录告警日志。
	Warn(msg string, args ...any)
	// Error 记录错误日志。
	Error(msg string, args ...any)
}

// nopLogger 在未注入日志器时静默丢弃所有记录。
type nopLogger struct{}

// Debug 丢弃。
func (nopLogger) Debug(string, ...any) {}

// Info 丢弃。
func (nopLogger) Info(string, ...any) {}

// Warn 丢弃。
func (nopLogger) Warn(string, ...any) {}

// Error 丢弃。
func (nopLogger) Error(string, ...any) {}

// Credentials 提供调用上游所需的凭据与身份。
//
// 用接口而不是直接吃 auth.Manager：本包不 import internal/auth（分层约束），
// 也便于测试只给一个固定 token。
type Credentials interface {
	// AccessToken 返回可用的访问令牌；未授权时返回空串。
	AccessToken(ctx context.Context) string
	// Identity 返回 user_id / project_id（可能为空，空了就不发对应头）。
	Identity() (userID, projectID string)
}

// CfTokenProvider 是 Credentials 的可选扩展：提供上游 `X-Cf-Token` 头要的 x_cf_token。
//
// 为什么单独一个接口：x_cf_token 与 access_token 在上游是**两种令牌**（前者登录时
// 一次性下发、后者到期可刷新）。只实现 Credentials 的调用方自动退化为"用 access_token
// 顶替"，保持向后兼容。
type CfTokenProvider interface {
	// CfToken 返回 x_cf_token；为空表示没有单独的值（用 access_token 顶替）。
	CfToken(ctx context.Context) string
}

// staticCredentials 是测试与"单 token"场景的简易实现。
type staticCredentials struct {
	token     string
	userID    string
	projectID string
}

// AccessToken 返回固定令牌。
func (c staticCredentials) AccessToken(context.Context) string { return c.token }

// Identity 返回固定身份。
func (c staticCredentials) Identity() (string, string) { return c.userID, c.projectID }

// Options 是 Client 的构造参数。
type Options struct {
	// BaseURL 是上游根地址，空则用 DefaultBaseURL。
	BaseURL string
	// AppID 是签名消息里的应用 ID，空则报错（签名必需）。
	AppID string
	// SigningSecret 是 base64 编码的签名密钥；为空时构造成功但请求报 ErrSignatureMissing。
	SigningSecret string
	// ClientVersion 是 E-03 探测与 UA 用的版本号。
	ClientVersion string
	// Credentials 提供令牌；nil 时按"未授权"处理（请求仍会发出但必然 401）。
	Credentials Credentials
	// HTTP 是底层客户端；nil 时用 60s 超时、禁重定向的默认实例。
	HTTP *http.Client
	// Logger 为 nil 时静默。
	Logger Logger
	// Now 供测试注入时钟（目前仅用于日志/签名，签名器自带时钟）。
	Now func() time.Time
}

// New 构造带签名的客户端。
func New(o Options) (*Client, error) {
	base := strings.TrimSpace(o.BaseURL)
	if base == "" {
		base = DefaultBaseURL
	}
	if _, err := Endpoint(base, "/"); err != nil {
		return nil, err
	}
	sign, err := NewSigner(o.AppID, o.SigningSecret)
	if err != nil {
		return nil, err
	}
	hc := o.HTTP
	if hc == nil {
		hc = &http.Client{
			Timeout: 60 * time.Second,
			// 不跟随重定向：上游不会重定向到别的域，跟随会把 Authorization 头泄露给第三方。
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	ua := DefaultUserAgent
	if v := strings.TrimSpace(o.ClientVersion); v != "" {
		ua = userAgentVersionPrefix + v
	}
	if o.Logger == nil {
		o.Logger = nopLogger{}
	}
	return &Client{
		base:          base,
		http:          hc,
		sign:          sign,
		creds:         o.Credentials,
		clientVersion: strings.TrimSpace(o.ClientVersion),
		userAgent:     ua,
		log:           o.Logger,
	}, nil
}

// APIError 是上游返回的非 2xx 响应。
type APIError struct {
	// Status 是 HTTP 状态码。
	Status int
	// Code 是上游错误码（有则填）。
	Code string
	// Reason 是上游的细分原因（如 LEVEL_NOT_USER_UPGRADABLE），升级端点用它区分拒绝场景。
	Reason string
	// Message 是可读错误信息，来自上游 body 或状态文本。
	Message string
	// RequestID 是本次请求的追踪 ID，便于与上游排障对齐。
	RequestID string
	// UpstreamRequestID 是上游错误体里自带的 requestId；为空表示错误体未提供。
	//
	// 与 RequestID 分开：前者是本地 X-Trace-Id，后者是上游侧编号，排障时两侧都要能对。
	UpstreamRequestID string
}

// RateLimitError 是上游 429 的结构化描述（保留 Retry-After）。
//
// Unwrap 到 ErrRateLimited，使 errors.Is(err, ErrRateLimited) 仍然成立。
type RateLimitError struct {
	// Message 是上游给的可读信息。
	Message string
	// RetryAfter 是上游 Retry-After 头的原始值（可能为空）。
	RetryAfter string
}

// Error 实现 error。
func (e *RateLimitError) Error() string {
	return fmt.Sprintf("%v：%s", ErrRateLimited, e.Message)
}

// Unwrap 使 errors.Is 能匹配 ErrRateLimited。
func (e *RateLimitError) Unwrap() error { return ErrRateLimited }

// Error 实现 error。
func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	if e.Code != "" {
		return fmt.Sprintf("上游返回 HTTP %d（%s）：%s", e.Status, e.Code, msg)
	}
	return fmt.Sprintf("上游返回 HTTP %d：%s", e.Status, msg)
}

// Unauthorized 报告是否为鉴权类错误（401/403/406）。
//
// 406 也算：原版二进制探活时上游对未签名请求返回 406（§5.1 E-02 实测），
// 语义是"没有有效凭据"，如果只判 401/403 会把最常见的失败原因漏掉。
func (e *APIError) Unauthorized() bool {
	return e.Status == http.StatusUnauthorized ||
		e.Status == http.StatusForbidden ||
		e.Status == http.StatusNotAcceptable
}

// ErrRateLimited 表示上游限流（429）。
var ErrRateLimited = errors.New("上游限流（429），请稍后重试")

// Request 描述一次上游调用。
type Request struct {
	// Method 是 HTTP 方法，必须大写（签名按字节比较）。
	Method string
	// Path 是端点路径（相对 base）。
	Path string
	// Query 是附加查询参数，nil 表示无。
	Query map[string]string
	// Body 是 JSON 请求体；nil 表示无 body。
	Body any
	// Chat 为真时补发 chat 专属头（quota schema / codefreeClient / subService / modelName）。
	Chat bool
	// Model 是 chat 请求的模型名（canonical），Chat 为真时写入 `modelName` 头。
	Model string
	// SessionID 透传入站 `x-session-affinity`。
	SessionID string
	// Stream 为真时调用方会把响应体当 SSE 流读取（此时不预读 body）。
	Stream bool
	// TraceID 非空时用作 X-Trace-Id，使网关与上游两侧日志可对账；为空时自行生成。
	TraceID string
	// Bearer 为真时额外地发 `Authorization: Bearer <access_token>`。
	//
	// 只有额度类端点要它：chat 端点实测只认 X-Cf-Token，多带 Authorization 反而会在
	// JWT 过期后把本来可用的请求拖坏（见 setCredentialHeaders 的说明）。
	Bearer bool
}

// Response 是一次上游调用的结果。
type Response struct {
	// Status 是状态码。
	Status int
	// RequestID 是本次请求的追踪 ID。
	RequestID string
	// Body 是响应体；Stream 为真时由调用方负责 Close。
	Body io.ReadCloser
	// Header 是响应头。
	Header http.Header
}

// Do 发出一次签名请求；非 2xx 时返回 *APIError（并已读完并关闭 body）。
func (c *Client) Do(ctx context.Context, req Request) (*Response, error) {
	if !c.sign.Ready() {
		return nil, ErrSignatureMissing
	}
	httpReq, requestID, err := c.newHTTPRequest(ctx, req)
	if err != nil {
		return nil, err
	}

	started := time.Now()
	resp, err := c.http.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("请求上游失败：%w", err)
	}
	elapsed := time.Since(started)

	if isSuccessStatus(resp.StatusCode) {
		return &Response{Status: resp.StatusCode, RequestID: requestID, Body: resp.Body, Header: resp.Header}, nil
	}
	return c.failedResponse(resp, req.Path, requestID, elapsed)
}

// newHTTPRequest 装配一次上游调用：目标 URL、请求体、全部请求头与签名。
//
// 装配与"发送 + 错误分类"分在两处，Do 才是可读的主流程；这里每个失败点都带着
// 同一层的上下文返回，调用方不需要再拼一次错误前缀。
func (c *Client) newHTTPRequest(ctx context.Context, req Request) (*http.Request, string, error) {
	target, err := c.requestTarget(req)
	if err != nil {
		return nil, "", err
	}
	body, err := encodeRequestBody(req.Body)
	if err != nil {
		return nil, "", err
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	httpReq, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, "", fmt.Errorf("构造上游请求失败：%w", err)
	}
	requestID := requestIDFor(req.TraceID)
	c.setCommonHeaders(httpReq.Header, req, requestID)
	c.setCredentialHeaders(ctx, httpReq.Header)
	c.setBearerHeader(ctx, httpReq.Header, req.Bearer)
	c.setChatHeaders(httpReq.Header, req)
	setHeaderIfNotEmpty(httpReq.Header, HeaderSessionID, req.SessionID)
	if err := c.applySignature(httpReq.Header, method); err != nil {
		return nil, "", err
	}
	return httpReq, requestID, nil
}

// requestTarget 拼出最终 URL；查询参数用稳定键序，便于日志与断言对比。
func (c *Client) requestTarget(req Request) (string, error) {
	target, err := Endpoint(c.base, req.Path)
	if err != nil {
		return "", err
	}
	if len(req.Query) > 0 {
		target += "?" + encodeQuery(req.Query)
	}
	return target, nil
}

// encodeRequestBody 把请求体序列化成可重放的 Reader；nil body 表示没有请求体。
func encodeRequestBody(body any) (io.Reader, error) {
	if body == nil {
		return nil, nil
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("序列化请求体失败：%w", err)
	}
	return bytes.NewReader(raw), nil
}

// requestIDFor 优先复用调用方传入的追踪 ID，保证网关与上游两侧日志能对账。
func requestIDFor(traceID string) string {
	if id := strings.TrimSpace(traceID); id != "" {
		return id
	}
	return newRequestID()
}

// setCommonHeaders 写入与调用方、端点都无关的基础头。
func (c *Client) setCommonHeaders(h http.Header, req Request, requestID string) {
	h.Set(headerContentType, contentTypeJSON)
	// 流式必须声明 Accept：上游据此决定返回 SSE 而非一整个 JSON。
	h.Set(headerAccept, acceptForStream(req.Stream))
	h.Set(headerUserAgent, c.userAgent)
	h.Set(HeaderTraceID, requestID)
	// 客户端身份三元组：实测缺 `Clientversion` 时 chat 端点返回 200 `{"retCode":9}`（
	// 一个既不是 4xx 也不是 5xx 的"业务失败"，排查成本极高），所以和原版一样恒定发送。
	h.Set(HeaderClientType, ClientType)
	setHeaderIfNotEmpty(h, HeaderClientVersion, c.clientVersion)
}

// acceptForStream 按请求形态选择 Accept；流式与非流式是两种完全不同的响应协议。
func acceptForStream(stream bool) string {
	if stream {
		return acceptSSE
	}
	return acceptJSON
}

// setCredentialHeaders 写入凭据与身份头。
//
// 只发 `X-Cf-Token`，**不发** `Authorization`。实测（2026-12-12 抓包，参考程序）：
// 真实客户端的 chat 请求只有 `X-Cf-Token`，没有任何 `Authorization`。原实现会把
// access_token（JWT）塞进 Authorization，虽然上游容忍，但 JWT 24h 就会失效而
// x_cf_token 可以续期 7 天——一旦 JWT 链断掉，多余的 Authorization 反而会让
// 本来可用的 chat 请求被拒。
func (c *Client) setCredentialHeaders(ctx context.Context, h http.Header) {
	cfToken := c.cfToken(ctx)
	if cfToken == "" {
		cfToken = c.credentialToken(ctx)
	}
	setHeaderIfNotEmpty(h, HeaderCfToken, cfToken)

	userID, projectID := c.identity()
	setHeaderIfNotEmpty(h, HeaderUserID, userID)
	// 实测（2026-12-10，真实云端）：`projectId` 缺失时上游返回
	// 406「认证失败,可能原因:鉴权字段未传或鉴权路由不匹配」，
	// 即使签名完全正确也一样；原版固定发 `0`，这里跟随同一默认值。
	h.Set(HeaderProjectID, firstNonEmptyString(projectID, DefaultProjectID))
}

// setBearerHeader 按需补 `Authorization: Bearer`。
//
// 额度端点（`/api/aebackend/quota/v1/me`）与 chat 不同：实测只带 X-Cf-Token 会 406
// 「认证失败,可能原因:鉴权字段未传或鉴权路由不匹配」，必须同时带 access_token。
func (c *Client) setBearerHeader(ctx context.Context, h http.Header, need bool) {
	if !need {
		return
	}
	if token := c.credentialToken(ctx); token != "" {
		h.Set(HeaderAuthorization, "Bearer "+token)
	}
}

// identity 在未注入凭据时返回空身份（请求仍会发出，只是必然被上游拒绝）。
func (c *Client) identity() (userID, projectID string) {
	if c.creds == nil {
		return "", ""
	}
	return c.creds.Identity()
}

// setChatHeaders 只给 chat 端点补业务头：非 chat 端点带这些头会被上游当成陌生字段。
func (c *Client) setChatHeaders(h http.Header, req Request) {
	if !req.Chat {
		return
	}
	h.Set(HeaderQuotaSchema, quotaSchemaValue)
	h.Set(HeaderCodefreeClient, codefreeClientValue)
	h.Set(HeaderSubService, SubServiceChat)
	setHeaderIfNotEmpty(h, HeaderModelName, req.Model)
}

// applySignature 生成签名并把四个签名头写入请求。
//
// 签名消息只包含方法名，所以必须传入**大写后**的方法：upstream 按字节比较。
func (c *Client) applySignature(h http.Header, method string) error {
	sig, err := c.sign.Sign(method)
	if err != nil {
		return err
	}
	h.Set(HeaderCfAppID, c.sign.AppID())
	h.Set(HeaderCfTimestamp, fmt.Sprintf("%d", sig.Timestamp))
	h.Set(HeaderCfNonce, sig.Nonce)
	h.Set(HeaderCfSignature, sig.Value)
	return nil
}

// setHeaderIfNotEmpty 只在值非空时写头；空值写进去会变成"存在但为空"，与缺失不等价。
func setHeaderIfNotEmpty(h http.Header, name, value string) {
	if value != "" {
		h.Set(name, value)
	}
}

// isSuccessStatus 报告状态码是否属于 2xx。
func isSuccessStatus(status int) bool {
	return status >= http.StatusOK && status < http.StatusMultipleChoices
}

// failedResponse 读完并关闭错误响应体，再按 429/其它分类返回。
//
// 读完 body 是为了让连接可复用；限制读取量是为了不让畸形的巨大错误体拖垮网关。
func (c *Client) failedResponse(resp *http.Response, path, requestID string, elapsed time.Duration) (*Response, error) {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	_ = resp.Body.Close()
	apiErr := &APIError{
		Status:            resp.StatusCode,
		RequestID:         requestID,
		UpstreamRequestID: extractErrorRequestID(raw),
		Code:              extractErrorCode(raw),
		Reason:            extractErrorReason(raw),
		Message:           extractErrorMessage(raw),
	}
	c.log.Warn("上游请求失败",
		"status", resp.StatusCode,
		"path", path,
		"request_id", requestID,
		"elapsed_ms", elapsed.Milliseconds(),
		"code", apiErr.Code)
	if resp.StatusCode == http.StatusTooManyRequests {
		// 429 带上上游的 Retry-After：客户端需要具体秒数才能正确退避。
		return nil, &RateLimitError{
			Message:    apiErr.Message,
			RetryAfter: strings.TrimSpace(resp.Header.Get(headerRetryAfter)),
		}
	}
	return nil, apiErr
}

// DoJSON 发出请求并把 2xx 响应解码到 out。
func (c *Client) DoJSON(ctx context.Context, req Request, out any) error {
	resp, err := c.Do(ctx, req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return fmt.Errorf("读取上游响应失败：%w", err)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("解析上游响应失败：%w（前 %d 字节：%s）", err, maxErrorSnippetBytes, truncate(string(raw), maxErrorSnippetBytes))
	}
	return nil
}

// ChatEndpoint 返回 chat 完整地址（供日志与文档展示）。
func (c *Client) ChatEndpoint() string {
	u, err := Endpoint(c.base, PathChatCompletions)
	if err != nil {
		return c.base + PathChatCompletions
	}
	return u
}

// BaseURL 返回根地址。
func (c *Client) BaseURL() string { return c.base }

// ClientVersion 返回配置的客户端版本（E-03 路径末段；空表示未配置）。
func (c *Client) ClientVersion() string {
	if c == nil {
		return ""
	}
	return c.clientVersion
}

// SignerReady 报告签名器是否具备发请求的条件（缺密钥时所有上游调用都会失败）。
func (c *Client) SignerReady() bool { return c != nil && c.sign != nil && c.sign.Ready() }

// credentialToken 取令牌；Credentials 为 nil 时返回空串（不 panic）。
func (c *Client) credentialToken(ctx context.Context) string {
	if c.creds == nil {
		return ""
	}
	return strings.TrimSpace(c.creds.AccessToken(ctx))
}

// cfToken 取独立的 x_cf_token；凭据实现没提供时返回空串（调用方再退回 access_token）。
func (c *Client) cfToken(ctx context.Context) string {
	provider, ok := c.creds.(CfTokenProvider)
	if !ok || provider == nil {
		return ""
	}
	return strings.TrimSpace(provider.CfToken(ctx))
}

// encodeQuery 用稳定的键序拼查询串（便于日志与断言对比）。
func encodeQuery(q map[string]string) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	// 插入排序：参数通常 <8 个，比引入 sort 更省事。
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	var sb strings.Builder
	for i, k := range keys {
		if i > 0 {
			sb.WriteByte('&')
		}
		sb.WriteString(url.QueryEscape(k))
		sb.WriteByte('=')
		sb.WriteString(url.QueryEscape(q[k]))
	}
	return sb.String()
}

// newRequestID 生成 16 位十六进制追踪 ID。
func newRequestID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%016x", time.Now().UnixNano())
	}
	const hex = "0123456789abcdef"
	out := make([]byte, 16)
	for i, b := range buf {
		out[i*2] = hex[b>>4]
		out[i*2+1] = hex[b&0x0f]
	}
	return string(out)
}

// errorEnvelope 覆盖上游几种可能的错误包装形状。
type errorEnvelope struct {
	Error   json.RawMessage `json:"error"`
	Message string          `json:"message"`
	Code    any             `json:"code"`
}

// upstreamError 是上游**实际**使用的错误形状（2026-12-09 实测）：
//
//	{"Status":406,"Detail":"认证失败,可能原因:鉴权字段未传或鉴权路由不匹配"}
//
// 字段是 PascalCase 且没有 `error` 包装，与 OpenAI 风格完全不同；必须先试它，
// 否则用户只会看到一坨原始 JSON。
type upstreamError struct {
	Status int    `json:"Status"`
	Detail string `json:"Detail"`
}

// extractErrorMessage 尽力从错误 body 里取出可读信息。
func extractErrorMessage(raw []byte) string {
	var ue upstreamError
	if err := json.Unmarshal(raw, &ue); err == nil && strings.TrimSpace(ue.Detail) != "" {
		return strings.TrimSpace(ue.Detail)
	}
	var env errorEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return truncate(strings.TrimSpace(string(raw)), maxErrorMessageBytes)
	}
	// error 可能是字符串，也可能是 {message, code} 对象。
	var asString string
	if err := json.Unmarshal(env.Error, &asString); err == nil && strings.TrimSpace(asString) != "" {
		return strings.TrimSpace(asString)
	}
	var asObject struct {
		Message string `json:"message"`
		Code    any    `json:"code"`
	}
	if err := json.Unmarshal(env.Error, &asObject); err == nil && asObject.Message != "" {
		return asObject.Message
	}
	if env.Message != "" {
		return env.Message
	}
	return truncate(strings.TrimSpace(string(raw)), maxErrorMessageBytes)
}

// extractErrorCode 尽力从错误 body 里取出错误码。
func extractErrorCode(raw []byte) string {
	var env errorEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return ""
	}
	var asObject struct {
		Code any `json:"code"`
	}
	if err := json.Unmarshal(env.Error, &asObject); err == nil {
		if s := anyToString(asObject.Code); s != "" {
			return s
		}
	}
	return anyToString(env.Code)
}

// anyToString 把 JSON 标量转成字符串（错误码可能是数字或字符串）。
func anyToString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return fmt.Sprintf("%g", t)
	case json.Number:
		return t.String()
	default:
		return ""
	}
}

// truncate 按字节截断并加省略号（不破坏 UTF-8 边界以外的东西，仅用于日志）。
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// extractErrorReason 从错误体里取上游的细分 reason（如 LEVEL_NOT_USER_UPGRADABLE）。
func extractErrorReason(raw []byte) string {
	var env struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return ""
	}
	return strings.TrimSpace(env.Reason)
}

// extractErrorRequestID 从错误体里取上游自带的 requestId；缺失或格式不对时返回空串。
func extractErrorRequestID(raw []byte) string {
	var env struct {
		RequestID string `json:"requestId"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return ""
	}
	return strings.TrimSpace(env.RequestID)
}
