// refresh.go 实现令牌刷新（§5.5）：POST form 到上游 oauth/access_token，
// 解析 cf_token / cf_refresh_token 系列字段，并把响应里的过期秒数换算成绝对时间。
//
// 本文件不负责持久化与并发（那是 auth.go 的职责），只做"一次网络交换"，
// 这样可以用 httptest 精确覆盖各类响应：正常、缺字段、HTTP 4xx、坏 JSON、超时。

package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DefaultTokenURL 是上游换取/刷新令牌的端点（§5.1 E-05，二进制字面量）。
const DefaultTokenURL = "https://www.srdcloud.cn/api/usercenterbackend/oauth/access_token"

// DefaultClientID 是 codefree-o 的客户端 ID（原版 .rdata 常量）。
//
// client_secret 刻意**不**写进代码：它是上游凭据，提交进仓库等于泄露。
// 需要在 environment 模式下用完整授权流程时，通过 CODEFREE_CLIENT_SECRET 注入。
const DefaultClientID = "2542334461226y3rzqmr"

const (
	// grantAuthorizationCode 是授权码换取令牌的 grant_type。
	grantAuthorizationCode = "authorization_code"
	// grantRefreshToken 是标准 OAuth 刷新令牌的 grant_type。
	grantRefreshToken = "refresh_token"
	// grantRefreshCfToken 是 CodeFree 会话链续期的 grant_type。
	grantRefreshCfToken = "refresh_x_cf_token"

	// 以下常量是表单/查询参数名（RFC 6749 §4.1.3、§6 与上游 cf 链扩展）。
	// 上游换接口时只需改这里，调用点不会各写一份字面量。
	paramGrantType    = "grant_type"
	paramCode         = "code"
	paramCodeVerifier = "code_verifier"
	paramClientID     = "client_id"
	paramClientSecret = "client_secret"
	paramRedirectURI  = "redirect_uri"
	paramRefreshToken = "refresh_token"
	// paramCfRefreshToken 是 CodeFree 会话链的刷新令牌字段名。
	paramCfRefreshToken = "x_cf_refresh_token"
	// tokenTypeHintRefresh 是 RFC 7009 撤销请求里 refresh_token 的提示值。
	tokenTypeHintRefresh = "refresh_token"

	// 以下常量是令牌/续期请求的 HTTP 头名与值。
	headerContentType   = "Content-Type"
	headerAccept        = "Accept"
	headerAuthorization = "Authorization"
	contentTypeForm     = "application/x-www-form-urlencoded"
	acceptJSON          = "application/json"
	// bearerPrefix 是 Authorization 头的前缀（上游要求 Bearer 方案）。
	bearerPrefix = "Bearer "

	// oauthErrorInvalidGrant 是上游判定"刷新令牌失效"的错误码。
	oauthErrorInvalidGrant = "invalid_grant"

	// maxResponseBytes 是一次上游响应最多读入的字节数：异常时不要把内存吃光。
	maxResponseBytes = 1 << 20
	// maxErrorDetailBytes 是错误详情里引用原始响应时的截断长度。
	maxErrorDetailBytes = 200
)

// tokenResponse 是上游令牌端点的响应。
//
// 2026-12-11 用真实账号实测：上游返回的是**标准 OAuth 2.0** 结构
// （access_token / expires_in / refresh_token / refresh_token_expires_in / token_type /
// scope / id_token / info / ori_session_id / ori_token / uid / state），
// 并不存在 cf_token。cf_* 字段名是本项目自己 API 的对外字段，早期实现误当成了上游字段，
// 因此保留为兼容别名（老部署/自建测试服务器仍可能返回它）。
type tokenResponse struct {
	AccessToken           string  `json:"access_token"`
	AccessTokenExpiresIn  flexInt `json:"expires_in"`
	RefreshToken          string  `json:"refresh_token"`
	RefreshTokenExpiresIn flexInt `json:"refresh_token_expires_in"`
	TokenType             string  `json:"token_type"`
	Scope                 string  `json:"scope"`
	UID                   string  `json:"uid"`
	// IDToken 是上游签发的身分令牌（JWT）；真实响应里 info 是空串，ID 只剩这里可挖。
	IDToken string `json:"id_token"`
	// OriToken / OriSessionID 是上游原样回传的会话标识（目前不参与签名，保留备查）。
	OriToken     string `json:"ori_token"`
	OriSessionID string `json:"ori_session_id"`
	// Info 是上游附带的用户信息（真实响应里是空字符串，形态见 decodeInfoObject）。
	Info json.RawMessage `json:"info"`

	// XCfToken / XCfRefreshToken 是 grant=refresh_x_cf_token 的字段名，
	// 也出现在用户信息接口的响应里（cf.go 单独定义，这里保留同一套别名）。
	XCfToken        string `json:"x_cf_token"`
	XCfRefreshToken string `json:"x_cf_refresh_token"`

	// CfToken 等是兼容别名（见上）。
	CfToken            string  `json:"cf_token"`
	CfTokenExpiresIn   flexInt `json:"cf_token_expires_in"`
	CfRefreshToken     string  `json:"cf_refresh_token"`
	CfRefreshExpiresIn flexInt `json:"cf_refresh_token_expires_in"`
	// XCfTokenExpiresIn 是旧版字段名（实测同时出现，取其一即可）。
	XCfTokenExpiresIn flexInt `json:"x_cf_token_expires_in"`
	UserID            string  `json:"user_id"`
	ProjectID         string  `json:"project_id"`
	// Error / ErrorDescription 是 OAuth 标准错误字段。
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

// flexInt 是"数字或数字字符串"都能吃的整数。
//
// 真实上游（2026-12-11 实测）把 expires_in 写成字符串 `"7200"`；
// 用 int64 直接解会把一次成功登录判成"响应不是合法 JSON"。
// 解析不出来时按 0 处理（退化为用 JWT 的 exp 或"过期时间未知"），不阻断登录。
type flexInt int64

// UnmarshalJSON 实现 json.Unmarshaler（容忍 number / string / null / 小数）。
func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" || s == "" {
		*f = 0
		return nil
	}
	s = strings.Trim(s, `"`)
	if s == "" {
		*f = 0
		return nil
	}
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		*f = flexInt(v)
		return nil
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		*f = flexInt(int64(v))
		return nil
	}
	*f = 0
	return nil
}

// tokenInfo 是上游 info 对象里网关需要的两个 ID。
//
// 字段名可能有多种写法（下划线/驼峰），全部收进来按优先级取第一个非空值。
type tokenInfo struct {
	UserID     string `json:"user_id"`
	UserIDAlt  string `json:"userId"`
	UID        string `json:"uid"`
	ID         string `json:"id"`
	ProjectID  string `json:"project_id"`
	ProjectAlt string `json:"projectId"`
	PID        string `json:"pid"`
}

// accessToken 返回访问令牌（标准字段优先，cf_token 兜底）。
func (t tokenResponse) accessToken() string {
	return firstNonEmpty(t.AccessToken, t.CfToken)
}

// refreshToken 返回刷新令牌（同上）。
func (t tokenResponse) refreshToken() string {
	return firstNonEmpty(t.RefreshToken, t.CfRefreshToken)
}

// cfToken 返回上游 `X-Cf-Token` 头要的 x_cf_token。
//
// 只有 grant=refresh_x_cf_token 的响应带它（`x_cf_token` 字段，同时镜像到 access_token）；
// 授权码换取与标准刷新的响应里没有，登录时由 /api/usercenterbackend/user 单独下发。
// 拿 access_token（JWT）顶替会被上游判 `xCfToken is invalid for cfToken hmac validation`。
func (t tokenResponse) cfToken() string {
	return firstNonEmpty(t.XCfToken, t.CfToken)
}

// expiresIn 返回访问令牌剩余秒数（两套字段取第一个非零值）。
func (t tokenResponse) expiresIn() int64 {
	for _, v := range []flexInt{t.AccessTokenExpiresIn, t.XCfTokenExpiresIn, t.CfTokenExpiresIn} {
		if v > 0 {
			return int64(v)
		}
	}
	return 0
}

// refreshExpiresIn 返回刷新令牌剩余秒数。
func (t tokenResponse) refreshExpiresIn() int64 {
	for _, v := range []flexInt{t.RefreshTokenExpiresIn, t.CfRefreshExpiresIn} {
		if v > 0 {
			return int64(v)
		}
	}
	return 0
}

// ids 从响应里取出用户 ID 与项目 ID（info → id_token 声明 → 顶层字段）。
//
// info 的形态在不同部署里不一样（对象 / JSON 字符串 / base64url / JWT 载荷），
// 真实响应（2026-12-11）里 info 是空字符串，因此 id_token 的声明必须一起看。
func (t tokenResponse) ids() (userID, projectID string) {
	userID, projectID = t.idsFromInfo()
	if userID == "" || projectID == "" {
		u, p := t.idsFromIDToken()
		userID = firstNonEmpty(userID, u)
		projectID = firstNonEmpty(projectID, p)
	}
	userID = firstNonEmpty(userID, t.UID, t.UserID)
	projectID = firstNonEmpty(projectID, t.ProjectID)
	return userID, projectID
}

// idsFromIDToken 从 id_token 的声明里取用户/项目 ID。
func (t tokenResponse) idsFromIDToken() (userID, projectID string) {
	payload, ok := jwtPayload(t.IDToken)
	if !ok {
		return "", ""
	}
	var claims tokenInfo
	if err := json.Unmarshal(payload, &claims); err != nil {
		return "", ""
	}
	return firstNonEmpty(claims.UserID, claims.UserIDAlt, claims.UID, claims.ID),
		firstNonEmpty(claims.ProjectID, claims.ProjectAlt, claims.PID)
}

// idTokenClaims 返回 id_token 的声明字段名（诊断用，不打值）。
func (t tokenResponse) idTokenClaims() string {
	payload, ok := jwtPayload(t.IDToken)
	if !ok {
		return "缺失"
	}
	return jsonKeys(payload)
}

// idsFromInfo 只从 info 里取 ID（不参与顶层兜底）。
func (t tokenResponse) idsFromInfo() (userID, projectID string) {
	if len(t.Info) == 0 {
		return "", ""
	}
	if info, ok := decodeInfoObject(t.Info); ok {
		return firstNonEmpty(info.UserID, info.UserIDAlt, info.UID, info.ID),
			firstNonEmpty(info.ProjectID, info.ProjectAlt, info.PID)
	}
	return "", ""
}

// decodeInfoObject 尽力把 info 解成用户信息对象。
//
// 支持的形态：JSON 对象、JSON 字符串里再套一个 JSON 对象、base64url(JSON)、JWT 载荷。
func decodeInfoObject(raw json.RawMessage) (tokenInfo, bool) {
	var info tokenInfo
	if decodeInfoCandidate(raw, &info) {
		return info, true
	}
	s, ok := infoString(raw)
	if !ok {
		return tokenInfo{}, false
	}
	// 候选按"字符串本体 → base64url → JWT 载荷"排：前一种是上游实际用过的形态，
	// 后两种是不同部署的历史写法，顺序保持与旧实现一致（先命中先返回）。
	for _, candidate := range infoCandidates(s) {
		if decodeInfoCandidate(candidate, &info) {
			return info, true
		}
	}
	return tokenInfo{}, false
}

// infoCandidates 列出一个字符串载荷可能编码的字节候选。
func infoCandidates(s string) [][]byte {
	out := [][]byte{[]byte(s)}
	if decoded, ok := decodeBase64URL(s); ok {
		out = append(out, decoded)
	}
	if payload, ok := jwtPayload(s); ok {
		out = append(out, payload)
	}
	return out
}

// decodeInfoCandidate 尝试把一段字节解成 tokenInfo；只有解出至少一个 ID 才算成功，
// 因为"合法 JSON 但没有 ID"不能作为取到用户信息的依据。
func decodeInfoCandidate(data []byte, info *tokenInfo) bool {
	*info = tokenInfo{}
	if err := json.Unmarshal(data, info); err != nil {
		return false
	}
	return info.hasID()
}

// hasID 报告 tokenInfo 是否解出了任一用户 ID 字段。
func (info tokenInfo) hasID() bool {
	return info.UserID != "" || info.UserIDAlt != "" || info.UID != "" || info.ID != ""
}

// infoString 取出 info 的字符串形态；顶层不是 JSON 字符串或去空白后为空时返回 false。
func infoString(raw json.RawMessage) (string, bool) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	s = strings.TrimSpace(s)
	return s, s != ""
}

// decodeBase64URL 解 base64url（有无 padding 都认）。
func decodeBase64URL(s string) ([]byte, bool) {
	s = strings.TrimRight(s, "=")
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, false
	}
	return b, true
}

// jwtPayload 取出 JWT 的中间段（不验签；只用于读信息）。
func jwtPayload(tok string) ([]byte, bool) {
	parts := strings.Split(tok, ".")
	if len(parts) < 2 {
		return nil, false
	}
	return decodeBase64URL(parts[1])
}

// infoKeys 返回 info 的形状描述（诊断用；只报类型/长度，绝不打印值）。
func (t tokenResponse) infoKeys() string {
	if len(t.Info) == 0 {
		return "缺失"
	}
	raw := strings.TrimSpace(string(t.Info))
	switch {
	case strings.HasPrefix(raw, "{"):
		return "对象(" + jsonKeys(t.Info) + ")"
	case strings.HasPrefix(raw, `"`):
		var s string
		if err := json.Unmarshal(t.Info, &s); err != nil {
			return "字符串(无法解码)"
		}
		shape := "字符串"
		switch {
		case strings.HasPrefix(strings.TrimSpace(s), "{"):
			shape = "字符串内 JSON"
		case strings.Count(s, ".") == 2:
			shape = "字符串内 JWT"
		default:
			shape = "字符串(非 JSON)"
		}
		return shape + "，长度 " + strconv.Itoa(len(s))
	default:
		return "非对象类型"
	}
}

// doRefresh 用 refresh_token 换新的 access token。
func (m *Manager) doRefresh(ctx context.Context, cred Credential) (Credential, error) {
	clientID := firstNonEmpty(cred.ClientID, m.opts.ClientID, DefaultClientID)
	req, err := newTokenRequest(ctx, m.opts.TokenURL, refreshForm(cred, clientID, m.opts.ClientSecret))
	if err != nil {
		return Credential{}, fmt.Errorf("构造刷新请求失败：%w", err)
	}
	resp, err := m.opts.HTTP.Do(req)
	if err != nil {
		return Credential{}, refreshTransportError(err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := readTokenBody(resp.Body)
	if err != nil {
		return Credential{}, fmt.Errorf("%w：读取响应失败（%v）", ErrRefreshFailed, err)
	}
	var tr tokenResponse
	decErr := json.Unmarshal(body, &tr)
	if resp.StatusCode != http.StatusOK {
		return Credential{}, refreshStatusError(resp.StatusCode, tr, body)
	}
	if decErr != nil {
		return Credential{}, fmt.Errorf("%w：响应不是合法 JSON（%v）", ErrRefreshFailed, decErr)
	}
	if tr.accessToken() == "" {
		return Credential{}, missingAccessTokenError(body, tr)
	}
	return credentialFromRefresh(cred, tr, clientID, m.opts.Now()), nil
}

// refreshForm 组装标准刷新的表单（机密客户端才带 client_secret）。
func refreshForm(cred Credential, clientID, clientSecret string) url.Values {
	form := url.Values{}
	form.Set(paramGrantType, grantRefreshToken)
	form.Set(paramRefreshToken, cred.RefreshToken)
	form.Set(paramClientID, clientID)
	if clientSecret != "" {
		form.Set(paramClientSecret, clientSecret)
	}
	return form
}

// newTokenRequest 构造表单编码的 POST 请求（令牌端点只有这一种形状）。
func newTokenRequest(ctx context.Context, tokenURL string, form url.Values) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set(headerContentType, contentTypeForm)
	req.Header.Set(headerAccept, acceptJSON)
	return req, nil
}

// readTokenBody 读取响应体，并对异常巨大的响应设上限。
func readTokenBody(body io.Reader) ([]byte, error) {
	return io.ReadAll(io.LimitReader(body, maxResponseBytes))
}

// refreshTransportError 区分"取消/超时"与"连不上"，两者排查方向完全不同。
func refreshTransportError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w：请求被取消或超时（%v）", ErrRefreshFailed, err)
	}
	return fmt.Errorf("%w：无法连接上游（%v）", ErrRefreshFailed, err)
}

// refreshStatusError 把非 200 响应翻译成刷新错误。
//
// 400 + invalid_grant 是"刷新令牌失效"的确定信号：状态必须是"要重新登录"，
// 而不是笼统的"刷新失败"，否则用户会一直点重试。
// error_description 比 error 码更有信息量（"upstream busy" vs "server_error"）；
// 两者都缺时退回截断的原始响应，至少让人看到上游到底回了什么。
func refreshStatusError(status int, tr tokenResponse, body []byte) error {
	detail := responseDetail(tr.ErrorDescription, tr.Error, body)
	if tr.Error == oauthErrorInvalidGrant || status == http.StatusBadRequest {
		return fmt.Errorf("%w：上游拒绝刷新（HTTP %d，%s）", ErrRefreshTokenExpired, status, detail)
	}
	return fmt.Errorf("%w：上游返回 HTTP %d（%s）", ErrRefreshFailed, status, detail)
}

// responseDetail 从上游响应的错误字段里挑出最适合放进错误文案的详情。
//
// 不同响应结构（标准 / cf 链）都有 error_description 与 error，这里只收字符串，
// 避免为两种 response 类型各写一份。
func responseDetail(description, code string, body []byte) string {
	return firstNonEmpty(strings.TrimSpace(description), strings.TrimSpace(code),
		truncate(string(body), maxErrorDetailBytes))
}

// missingAccessTokenError 是"200 但响应没有 access_token"的统一文案（刷新与登录共用）。
func missingAccessTokenError(body []byte, tr tokenResponse) error {
	return fmt.Errorf("%w：响应缺少 access_token（顶层字段：%s；info 字段：%s）",
		ErrRefreshFailed, jsonKeys(body), tr.infoKeys())
}

// credentialFromRefresh 把一次标准刷新响应折算成下一份凭据。
func credentialFromRefresh(cred Credential, tr tokenResponse, clientID string, now time.Time) Credential {
	infoUserID, infoProjectID := tr.ids()
	next := Credential{
		AccessToken:  tr.accessToken(),
		CfToken:      firstNonEmpty(tr.cfToken(), cred.CfToken),
		RefreshToken: firstNonEmpty(tr.refreshToken(), cred.RefreshToken),
		UserID:       firstNonEmpty(infoUserID, cred.UserID),
		ProjectID:    firstNonEmpty(infoProjectID, cred.ProjectID),
		ClientID:     clientID,
	}
	applyAccessExpiry(&next, tr, now)
	applyRefreshExpiry(&next, cred, tr, now)
	applyCfExpiry(&next, cred, tr, now)
	return next
}

// applyAccessExpiry 按 expires_in 计算 access token 到期时刻。
//
// 上游没给 expires_in 时，退而读 JWT 的 exp（不验签，只读声明）。
func applyAccessExpiry(next *Credential, tr tokenResponse, now time.Time) {
	if secs := tr.expiresIn(); secs > 0 {
		next.AccessTokenExpiresAt = now.Add(time.Duration(secs) * time.Second)
		return
	}
	if exp, ok := jwtExpiry(tr.accessToken()); ok {
		next.AccessTokenExpiresAt = exp
	}
}

// applyRefreshExpiry 按 refresh_token_expires_in 计算刷新令牌到期时刻；缺失时沿用旧值。
func applyRefreshExpiry(next *Credential, cred Credential, tr tokenResponse, now time.Time) {
	if secs := tr.refreshExpiresIn(); secs > 0 {
		next.RefreshTokenExpiresAt = now.Add(time.Duration(secs) * time.Second)
		return
	}
	next.RefreshTokenExpiresAt = cred.RefreshTokenExpiresAt
}

// applyCfExpiry 合并标准刷新响应里的 cf 字段。
//
// cf 令牌：标准刷新通常不回它（回了也原样带着旧值），所以只在"真的换发了新值"时
// 才按响应里的有效期重新计时；否则一律沿用旧值，避免把 30 分钟的 x_cf_token
// 误标成 7 天有效——那会让网关跳过续期，直到上游 401 才暴露。
func applyCfExpiry(next *Credential, cred Credential, tr tokenResponse, now time.Time) {
	next.CfRefreshToken = firstNonEmpty(tr.XCfRefreshToken, tr.CfRefreshToken, cred.CfRefreshToken)
	next.CfTokenExpiresAt = cred.CfTokenExpiresAt
	next.CfRefreshExpiresAt = cred.CfRefreshExpiresAt
	if got := tr.cfToken(); got != "" && got != cred.CfToken {
		next.CfTokenExpiresAt = expiresAtOr(now,
			firstPositive(tr.XCfTokenExpiresIn, tr.CfTokenExpiresIn), next.CfTokenExpiresAt)
	}
	if got := firstNonEmpty(tr.XCfRefreshToken, tr.CfRefreshToken); got != "" && got != cred.CfRefreshToken {
		next.CfRefreshExpiresAt = expiresAtOr(now,
			firstPositive(tr.CfRefreshExpiresIn), next.CfRefreshExpiresAt)
	}
}

// expiresAtOr 把秒数换算成绝对时间；秒数缺失（<=0）时保留 fallback（"未知"沿用旧值）。
func expiresAtOr(now time.Time, secs int64, fallback time.Time) time.Time {
	if secs <= 0 {
		return fallback
	}
	return now.Add(time.Duration(secs) * time.Second)
}

// pickExpiresIn 取"令牌有效期秒数"，兼容旧字段名。
func pickExpiresIn(tr tokenResponse) int64 {
	return tr.expiresIn()
}

// jwtExpiry 读取 JWT 的 exp 声明（不验证签名，仅用于显示与提前刷新）。
//
// 为什么允许不验签：token 来自上游 HTTPS 响应，验签需要上游公钥（未公开）；
// 我们只用 exp 做"什么时候该刷新"的提示，真正的授权判定仍由上游 401 决定。
func jwtExpiry(token string) (time.Time, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}, false
	}
	payload, err := base64URLDecode(parts[1])
	if err != nil {
		return time.Time{}, false
	}
	var claims struct {
		Exp json.Number `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Exp == "" {
		return time.Time{}, false
	}
	secs, err := strconv.ParseInt(claims.Exp.String(), 10, 64)
	if err != nil || secs <= 0 {
		return time.Time{}, false
	}
	return time.Unix(secs, 0), true
}

// firstNonEmpty 返回第一个非空字符串。
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// truncate 截断过长的错误响应，避免把上游整页 HTML 写进日志。
func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

// jsonKeys 返回 JSON 对象的顶层字段名（排序后），用于诊断"响应结构变了"。
//
// 刻意只暴露字段名：值里可能含有令牌，写进日志等于把凭据落盘。
func jsonKeys(body []byte) string {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return "非 JSON 对象"
	}
	if len(m) == 0 {
		return "空对象"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}
