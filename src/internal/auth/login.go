// login.go 编排一次交互式登录：发起授权 → 等待本地回调 → 换 token。
//
// 设计要点（§5.3）：
//   - state → session 的映射放在**内存**里并带 TTL：登录是短生命周期操作，
//     落盘只会多出一个"过期凭证文件"要清理；
//   - state **一次性**：用掉即删，重放同一个 state 必然失败；
//   - 未完成的会话有数量上限：控制台被脚本反复点"登录"时不能无限占内存；
//   - 换 token 失败时把上游错误原样带出（截断长度），不做"翻译成友好文案"的重写——
//     排障时需要看到上游到底说了什么。
//
// 本文件只做协议编排，不碰文件落盘（由 Manager.SetCredential 负责），
// 也不依赖 HTTP 路由（由 console/api 层把回调参数喂进来）。

package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DefaultLoginTTL 是单次登录会话的有效期（用户从打开浏览器到完成授权的时间窗）。
const DefaultLoginTTL = 10 * time.Minute

// maxPendingLogins 是同时存在的未完成登录会话上限。
const maxPendingLogins = 8

// ErrLoginExpired 表示登录会话不存在或已过期（用户操作太慢，或网关重启过）。
var ErrLoginExpired = errors.New("登录会话已失效（超过有效期或服务已重启），请重新发起登录")

// ErrLoginCapReached 表示未完成登录过多（可能是脚本在刷）。
var ErrLoginCapReached = errors.New("未完成的登录过多，请先完成或等待其超时")

// ErrMissingClientSecret 表示上游要求 client_secret 才能换取 token。
var ErrMissingClientSecret = errors.New("上游要求 client_secret：请通过 CODEFREE_CLIENT_SECRET 提供")

// ErrMissingCode 表示粘贴回来的内容里找不到授权码。
var ErrMissingCode = errors.New("没有找到授权码：请粘贴授权页给出的回调地址，或直接粘贴授权码")

// LoginOptions 是构造 LoginFlow 所需的依赖。
type LoginOptions struct {
	// ClientID 是 OAuth 客户端 ID；为空用 DefaultClientID。
	ClientID string
	// ClientSecret 是客户端密钥；为空表示不提交（公共客户端）。绝不写入代码或日志。
	ClientSecret string
	// AuthorizeURL 是授权页端点；为空用 DefaultAuthorizeURL。
	AuthorizeURL string
	// RedirectURI 是提交给上游的 redirect_uri；为空用 DefaultRedirectURI。
	//
	// 它必须与授权请求里的一致（RFC 6749 §4.1.3），否则换 token 会被上游拒绝。
	RedirectURI string
	// TokenURL 是换取令牌端点；为空用 DefaultTokenURL。
	TokenURL string
	// UserInfoURL 是取 x_cf_token 的用户信息端点（§5.5 第二步）。
	//
	// 为空表示**跳过**这一步：本包的单元测试默认不联网，
	// 生产路径由 cmd/server 注入（见 authEndpoints）。
	UserInfoURL string
	// HTTP 是 HTTP 客户端；为空用带超时的默认客户端。
	HTTP *http.Client
	// Now 提供时钟；nil 用 time.Now。
	Now func() time.Time
	// TTL 是会话有效期；0 用 DefaultLoginTTL。
	TTL time.Duration
	// Logger 是日志器；nil 表示静默。
	Logger Logger
}

// loginSession 是一个等待回调的登录会话。
type loginSession struct {
	pkce PKCE
	// localCallback 是编码进 state 的本机回调地址（排障与日志用）。
	localCallback string
	// randomCode 是回调地址里的本机随机串：上游只把它原样带回，是回调期唯一可用的会话标识。
	randomCode string
	// redirectURI 是提交给上游、换 token 时还要原样重发的那个值。
	redirectURI string
	createdAt   time.Time
}

// LoginFlow 管理未完成的登录会话。
type LoginFlow struct {
	opts LoginOptions

	mu       sync.Mutex
	sessions map[string]loginSession
}

// NewLoginFlow 创建登录编排器。
func NewLoginFlow(o LoginOptions) *LoginFlow {
	if o.Logger == nil {
		o.Logger = nopLogger{}
	}
	if o.ClientID == "" {
		o.ClientID = DefaultClientID
	}
	if o.AuthorizeURL == "" {
		o.AuthorizeURL = DefaultAuthorizeURL
	}
	if o.RedirectURI == "" {
		o.RedirectURI = DefaultRedirectURI
	}
	if o.TokenURL == "" {
		o.TokenURL = DefaultTokenURL
	}

	if o.HTTP == nil {
		o.HTTP = &http.Client{Timeout: defaultHTTPTimeout}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.TTL <= 0 {
		o.TTL = DefaultLoginTTL
	}
	return &LoginFlow{opts: o, sessions: make(map[string]loginSession)}
}

// Start 创建一个登录会话并返回浏览器应打开的授权地址。
//
// 需要单独拿到 state 时用 StartSession（API 层要向控制台回传 state 供轮询）。
func (f *LoginFlow) Start(localBase string) (string, error) {
	authURL, _, err := f.StartSession(localBase)
	return authURL, err
}

// StartSession 创建一个登录会话，返回授权地址与该会话的 state。
//
// localBase 形如 http://127.0.0.1:7864（只带 scheme 与 host:port），
// 网关会拼成 http://…/oauth2callback?from=codefree-o&randomCode=xxxx 并把它编码进 state；
// 提交给上游的 redirect_uri 则固定是 DefaultRedirectURI（上游已注册的那个地址）。
// 这样本机端口怎么变都不需要上游配合，也不会把未注册的地址交给上游。
func (f *LoginFlow) StartSession(localBase string) (string, string, error) {
	if err := validateLocalBase(localBase); err != nil {
		return "", "", err
	}
	callback, err := localCallbackURL(localBase)
	if err != nil {
		return "", "", err
	}
	pkce, err := NewPKCE()
	if err != nil {
		return "", "", err
	}
	// state 由回调地址编码而来：上游页面把它原样带回，网关再按完整串校验一次性。
	pkce.State = encodeState(callback)

	authURL, err := authorizeURL(f.opts.AuthorizeURL, pkce, f.opts.ClientID, f.opts.RedirectURI)
	if err != nil {
		return "", "", err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.opts.Now()
	// 顺手清理过期会话：登录是低频操作，逐次清理比单开一个清理协程简单且没有泄漏风险。
	for state, s := range f.sessions {
		if now.Sub(s.createdAt) > f.opts.TTL {
			delete(f.sessions, state)
		}
	}
	if len(f.sessions) >= maxPendingLogins {
		return "", "", ErrLoginCapReached
	}
	f.sessions[pkce.State] = loginSession{
		pkce:          pkce,
		localCallback: callback,
		randomCode:    callbackRandomCode(callback),
		redirectURI:   f.opts.RedirectURI,
		createdAt:     now,
	}
	return authURL, pkce.State, nil
}

// CallbackURL 返回某个待完成会话的本机回调地址（控制台展示/排障用）。
func (f *LoginFlow) CallbackURL(state string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[state]
	if !ok {
		return "", false
	}
	return s.localCallback, true
}

// Pending 报告某个 state 是否仍在等待回调（前端轮询用）。
func (f *LoginFlow) Pending(state string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[state]
	if !ok {
		return false
	}
	if f.opts.Now().Sub(s.createdAt) > f.opts.TTL {
		delete(f.sessions, state)
		return false
	}
	return true
}

// Complete 处理回调：校验 state（一次性）、用 code + verifier 换 token。
//
// state 在校验通过后**立即删除**：即使换 token 失败也不能复用该 state，
// 否则同一个授权码可能被重复提交（上游通常会拒绝，但本地也不该留这个窗口）。
func (f *LoginFlow) Complete(ctx context.Context, state, code string) (Credential, error) {
	if strings.TrimSpace(state) == "" {
		return Credential{}, ErrStateMismatch
	}
	if strings.TrimSpace(code) == "" {
		return Credential{}, errors.New("回调缺少 code：授权被拒绝或页面未正常返回")
	}

	f.mu.Lock()
	s, ok := f.sessions[state]
	if ok {
		delete(f.sessions, state)
	}
	f.mu.Unlock()
	if !ok {
		return Credential{}, ErrStateMismatch
	}
	if f.opts.Now().Sub(s.createdAt) > f.opts.TTL {
		return Credential{}, ErrLoginExpired
	}

	return f.exchangeCode(ctx, s, code)
}

// CompleteByRandomCode 处理"上游没把 state 带回来"的真实回调。
//
// 实测（2026-12-11，真实账号）：上游 `/login/oauth-srdcloud-redirect` 把浏览器送回本机时
// 只带 `code`，我们自己拼进回调地址的 `from`/`randomCode` 原样保留，**`state` 不会出现**。
// 因此回调必须能只靠 randomCode 定位会话；state 存在时仍走更严格的 Complete。
// 返回被消费的 state，好让上层把"已完成"标到前端正在轮询的那条会话上。
func (f *LoginFlow) CompleteByRandomCode(ctx context.Context, randomCode, code string) (string, Credential, error) {
	if strings.TrimSpace(code) == "" {
		return "", Credential{}, errors.New("回调缺少 code：授权被拒绝或页面未正常返回")
	}
	if strings.TrimSpace(randomCode) == "" {
		return "", Credential{}, ErrStateMismatch
	}

	f.mu.Lock()
	var (
		s   loginSession
		key string
		ok  bool
	)
	for k, cand := range f.sessions {
		if cand.randomCode == randomCode {
			s, key, ok = cand, k, true
			break
		}
	}
	if ok {
		delete(f.sessions, key)
	}
	f.mu.Unlock()
	if !ok {
		return "", Credential{}, ErrStateMismatch
	}
	if f.opts.Now().Sub(s.createdAt) > f.opts.TTL {
		return key, Credential{}, ErrLoginExpired
	}
	cred, err := f.exchangeCode(ctx, s, code)
	return key, cred, err
}

// ParseCallbackInput 从用户粘贴的内容里取出 state 与授权码。
//
// 为什么需要它：授权页有时只在页面上显示回调 URL（浏览器没跳到本机），
// 原版客户端因此同时接受"完整回调 URL"和"裸授权码"两种粘贴内容（§5.3）。
// 这里按同样规则解析：能解析出 code 参数就当 URL 处理，否则整串都当作授权码。
func ParseCallbackInput(input string) (state, code string, err error) {
	raw := strings.TrimSpace(input)
	// 用户从浏览器复制时常带上引号或尖括号。
	raw = strings.Trim(raw, `"'`+"`")
	raw = strings.TrimPrefix(raw, "<")
	raw = strings.TrimSuffix(raw, ">")
	if raw == "" {
		return "", "", ErrMissingCode
	}

	looksLikeURL := strings.Contains(raw, "://")
	if looksLikeURL || strings.Contains(raw, "code=") {
		u, perr := url.Parse(raw)
		if perr != nil {
			return "", "", fmt.Errorf("%w（解析回调地址失败：%v）", ErrMissingCode, perr)
		}
		q := u.Query()
		if e := strings.TrimSpace(q.Get("error")); e != "" {
			desc := strings.TrimSpace(q.Get("error_description"))
			if desc == "" {
				desc = e
			}
			return "", "", fmt.Errorf("上游拒绝了本次授权：%s", desc)
		}
		code = strings.TrimSpace(q.Get("code"))
		state = strings.TrimSpace(q.Get("state"))
		if code == "" {
			return "", "", ErrMissingCode
		}
		return state, code, nil
	}

	// 裸授权码：不允许夹带空白（夹带通常意味着用户复制了半句话）。
	if strings.ContainsAny(raw, " \t\r\n") {
		return "", "", ErrMissingCode
	}
	return "", raw, nil
}

// CompleteInput 处理"粘贴回来"的登录输入：先解析出 code（可能还有 state），再换 token。
//
// state 优先用调用方给的那个（控制台一直持有它）；粘贴的 URL 里若带 state 且两者不一致，
// 以粘贴内容为准会有被诱导的风险，因此判为不匹配而不是静默采用。
func (f *LoginFlow) CompleteInput(ctx context.Context, state, input string) (Credential, error) {
	pastedState, code, err := ParseCallbackInput(input)
	if err != nil {
		return Credential{}, err
	}
	if pastedState != "" {
		if state != "" && pastedState != state {
			return Credential{}, ErrStateMismatch
		}
		state = pastedState
	}
	return f.Complete(ctx, state, code)
}

// exchangeCode 用授权码换令牌：表单构造、状态码映射、凭据装配各自成步，
// 方便错误路径单独测试；成功返回的凭据尚未落盘（由 Complete 负责）。
func (f *LoginFlow) exchangeCode(ctx context.Context, s loginSession, code string) (Credential, error) {
	req, err := newTokenRequest(ctx, f.opts.TokenURL, authorizationCodeForm(f.opts, s, code))
	if err != nil {
		return Credential{}, fmt.Errorf("构造换取令牌请求失败：%w", err)
	}
	resp, err := f.opts.HTTP.Do(req)
	if err != nil {
		return Credential{}, fmt.Errorf("%w：无法连接上游（%v）", ErrRefreshFailed, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := readTokenBody(resp.Body)
	if err != nil {
		return Credential{}, fmt.Errorf("%w：读取响应失败（%v）", ErrRefreshFailed, err)
	}
	var tr tokenResponse
	decErr := json.Unmarshal(body, &tr)

	if resp.StatusCode != http.StatusOK {
		return Credential{}, exchangeStatusError(resp.StatusCode, tr, body)
	}
	if decErr != nil {
		return Credential{}, fmt.Errorf("%w：响应不是合法 JSON（%v）", ErrRefreshFailed, decErr)
	}
	f.opts.Logger.Debug("oauth/access_token 响应字段结构",
		"top_keys", jsonKeys(body), "info_keys", tr.infoKeys(), "id_token_claims", tr.idTokenClaims())
	if tr.accessToken() == "" {
		return Credential{}, missingAccessTokenError(body, tr)
	}
	userID, projectID := tr.ids()
	if userID == "" {
		return Credential{}, missingUserIDError(body, tr)
	}

	now := f.opts.Now()
	cred := credentialFromAuthorization(f.opts, tr, userID, projectID, now)
	f.attachCfToken(ctx, &cred, now)
	return cred, nil
}

// authorizationCodeForm 组装授权码换取的 PKCE 表单（机密客户端才带 client_secret）。
func authorizationCodeForm(o LoginOptions, s loginSession, code string) url.Values {
	form := url.Values{}
	form.Set(paramGrantType, grantAuthorizationCode)
	form.Set(paramCode, code)
	form.Set(paramCodeVerifier, s.pkce.Verifier)
	form.Set(paramClientID, o.ClientID)
	form.Set(paramRedirectURI, s.redirectURI)
	if o.ClientSecret != "" {
		form.Set(paramClientSecret, o.ClientSecret)
	}
	return form
}

// exchangeStatusError 把授权码换取的失败响应翻译成登录错误。
func exchangeStatusError(status int, tr tokenResponse, body []byte) error {
	detail := responseDetail(tr.ErrorDescription, tr.Error, body)
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		// 401/403 常见于"没带 client_secret"或 client_id 不匹配，
		// 给出可操作的提示比"授权失败"有用得多。
		return fmt.Errorf("%w（HTTP %d，%s）", ErrMissingClientSecret, status, detail)
	}
	return fmt.Errorf("%w：上游返回 HTTP %d（%s）", ErrRefreshFailed, status, detail)
}

// missingUserIDError 是"响应里没有用户 ID"的登录错误（只附字段名，不打值）。
//
// 上游签名头里的 userId 必须来自登录结果（缺了会被 406 拒绝）；
// projectId 不是必需项：上游客户端的默认值是 "0"（见 upstream.DefaultProjectID），
// 参考实现落盘的凭据里也只有 user_id、没有 project_id（2026-12-11 核对）。
func missingUserIDError(body []byte, tr tokenResponse) error {
	return fmt.Errorf("%w：响应里没有用户 ID（顶层字段：%s；info：%s；id_token 声明：%s）",
		ErrRefreshFailed, jsonKeys(body), tr.infoKeys(), tr.idTokenClaims())
}

// credentialFromAuthorization 把一次授权码换取响应折算成凭据（不含 cf 会话令牌）。
func credentialFromAuthorization(o LoginOptions, tr tokenResponse, userID, projectID string, now time.Time) Credential {
	cred := Credential{
		AccessToken:  tr.accessToken(),
		CfToken:      tr.cfToken(),
		RefreshToken: tr.refreshToken(),
		UserID:       userID,
		ProjectID:    projectID,
		ClientID:     o.ClientID,
	}
	if secs := tr.expiresIn(); secs > 0 {
		cred.AccessTokenExpiresAt = now.Add(time.Duration(secs) * time.Second)
	} else if exp, ok := jwtExpiry(tr.accessToken()); ok {
		cred.AccessTokenExpiresAt = exp
	}
	if secs := tr.refreshExpiresIn(); secs > 0 {
		cred.RefreshTokenExpiresAt = now.Add(time.Duration(secs) * time.Second)
	}
	return cred
}

// attachCfToken 用刚拿到的 access_token 换 CodeFree 会话令牌（chat 的 X-Cf-Token 只认它）。
//
// 这一步失败**不让登录失败**：授权码已经消费掉了，重试必须重新走一遍浏览器，
// 对用户来说"登录成功但暂时取不到会话令牌"要好过"整次登录作废"。
// 缺失时 Manager.Refresh 会在下一次请求前用 cf 刷新令牌或同一个 JWT 再补。
func (f *LoginFlow) attachCfToken(ctx context.Context, cred *Credential, now time.Time) {
	if f.opts.UserInfoURL == "" {
		return
	}
	set, err := fetchCfToken(ctx, f.opts.HTTP, f.opts.UserInfoURL, cred.AccessToken, now)
	if err != nil {
		return
	}
	f.opts.Logger.Debug("usercenterbackend/user 响应字段结构", "top_keys", set.TopKeys)
	cred.CfToken = set.Token
	cred.CfTokenExpiresAt = set.TokenExpiresAt
	cred.CfRefreshToken = set.RefreshToken
	cred.CfRefreshExpiresAt = set.RefreshExpiresAt
	cred.Account = firstNonEmpty(set.Account, cred.Account)
}

// Sessions 返回当前未完成会话数（控制台展示/测试用）。
func (f *LoginFlow) Sessions() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sessions)
}
