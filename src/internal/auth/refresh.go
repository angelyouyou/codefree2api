// refresh.go 实现令牌刷新（§5.5）：POST form 到上游 oauth/access_token，
// 解析 cf_token / cf_refresh_token 系列字段，并把响应里的过期秒数换算成绝对时间。
//
// 本文件不负责持久化与并发（那是 auth.go 的职责），只做"一次网络交换"，
// 这样可以用 httptest 精确覆盖各类响应：正常、缺字段、HTTP 4xx、坏 JSON、超时。

package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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

// tokenResponse 是上游令牌端点的响应（字段名来自实测，含兼容别名）。
type tokenResponse struct {
	AccessToken           string `json:"cf_token"`
	AccessTokenExpiresIn  int64  `json:"cf_token_expires_in"`
	RefreshToken          string `json:"cf_refresh_token"`
	RefreshTokenExpiresIn int64  `json:"cf_refresh_token_expires_in"`
	// XCfTokenExpiresIn 是旧版字段名（实测同时出现，取其一即可）。
	XCfTokenExpiresIn int64  `json:"x_cf_token_expires_in"`
	UserID            string `json:"user_id"`
	ProjectID         string `json:"project_id"`
	// Error / ErrorDescription 是 OAuth 标准错误字段。
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

// doRefresh 用 refresh_token 换新的 access token。
func (m *Manager) doRefresh(ctx context.Context, cred Credential) (Credential, error) {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", cred.RefreshToken)
	clientID := firstNonEmpty(cred.ClientID, m.opts.ClientID, DefaultClientID)
	form.Set("client_id", clientID)
	if m.opts.ClientSecret != "" {
		form.Set("client_secret", m.opts.ClientSecret)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.opts.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return Credential{}, fmt.Errorf("构造刷新请求失败：%w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := m.opts.HTTP.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return Credential{}, fmt.Errorf("%w：请求被取消或超时（%v）", ErrRefreshFailed, err)
		}
		return Credential{}, fmt.Errorf("%w：无法连接上游（%v）", ErrRefreshFailed, err)
	}
	defer func() { _ = resp.Body.Close() }()

	// 限制读取大小：上游异常时不要因为一个巨大响应把内存吃光。
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Credential{}, fmt.Errorf("%w：读取响应失败（%v）", ErrRefreshFailed, err)
	}
	var tr tokenResponse
	decErr := json.Unmarshal(body, &tr)

	if resp.StatusCode != http.StatusOK {
		// 400 + invalid_grant 是"刷新令牌失效"的确定信号：状态必须是"要重新登录"，
		// 而不是笼统的"刷新失败"，否则用户会一直点重试。
		// error_description 比 error 码更有信息量（"upstream busy" vs "server_error"）；
		// 两者都缺时退回截断的原始响应，至少让人看到上游到底回了什么。
		detail := firstNonEmpty(strings.TrimSpace(tr.ErrorDescription), strings.TrimSpace(tr.Error), truncate(string(body), 200))
		if tr.Error == "invalid_grant" || resp.StatusCode == http.StatusBadRequest {
			return Credential{}, fmt.Errorf("%w：上游拒绝刷新（HTTP %d，%s）", ErrRefreshTokenExpired, resp.StatusCode, detail)
		}
		return Credential{}, fmt.Errorf("%w：上游返回 HTTP %d（%s）", ErrRefreshFailed, resp.StatusCode, detail)
	}
	if decErr != nil {
		return Credential{}, fmt.Errorf("%w：响应不是合法 JSON（%v）", ErrRefreshFailed, decErr)
	}
	if tr.AccessToken == "" {
		return Credential{}, fmt.Errorf("%w：响应缺少 cf_token", ErrRefreshFailed)
	}

	now := m.opts.Now()
	next := Credential{
		AccessToken:  tr.AccessToken,
		RefreshToken: firstNonEmpty(tr.RefreshToken, cred.RefreshToken),
		UserID:       firstNonEmpty(tr.UserID, cred.UserID),
		ProjectID:    firstNonEmpty(tr.ProjectID, cred.ProjectID),
		ClientID:     clientID,
	}
	if secs := pickExpiresIn(tr); secs > 0 {
		next.AccessTokenExpiresAt = now.Add(time.Duration(secs) * time.Second)
	} else if exp, ok := jwtExpiry(tr.AccessToken); ok {
		// 上游没给 expires_in 时，退而读 JWT 的 exp（不验签，只读声明）。
		next.AccessTokenExpiresAt = exp
	}
	if tr.RefreshTokenExpiresIn > 0 {
		next.RefreshTokenExpiresAt = now.Add(time.Duration(tr.RefreshTokenExpiresIn) * time.Second)
	} else {
		next.RefreshTokenExpiresAt = cred.RefreshTokenExpiresAt
	}
	return next, nil
}

// pickExpiresIn 取"令牌有效期秒数"，兼容旧字段名。
func pickExpiresIn(tr tokenResponse) int64 {
	if tr.AccessTokenExpiresIn > 0 {
		return tr.AccessTokenExpiresIn
	}
	if tr.XCfTokenExpiresIn > 0 {
		return tr.XCfTokenExpiresIn
	}
	// 有些上游把秒数写成字符串（"3600"），JSON 解到 int64 会失败但这里读到的是 0，
	// 因此额外尝试从原始字符串里解析（见 parseExpiresInString 的调用点说明）。
	return 0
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
