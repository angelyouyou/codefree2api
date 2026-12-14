// cf.go 负责 "x_cf_token" 的获取与续期（§5.5 cf 令牌链）。
//
// 背景（2026-12-12 用真实账号 + 参考程序抓包确认）：
//
//	上游把令牌分成两条独立的链，`X-Cf-Token` 只认第二条：
//	  1. 标准 OAuth 链：/api/usercenterbackend/oauth/access_token
//	     grant=authorization_code → access_token（JWT，24h）+ refresh_token（10d）
//	  2. CodeFree 会话链：授权码换取成功后，用 JWT 调
//	     GET /api/usercenterbackend/user（Bearer <JWT>）拿到
//	     x_cf_token（30min）+ x_cf_refresh_token（7d）
//	     之后用 grant=refresh_x_cf_token + x_cf_refresh_token 续期（每次轮换）
//
// 只有 x_cf_token 能过 chat 端点；把 JWT 塞进 `X-Cf-Token` 必定被拒
// （`xCfToken is invalid for cfToken hmac validation`）。
//
// 本文件只做"一次网络交换"，持久化与并发在 auth.go。

package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultUserInfoURL 是取用户信息（含 x_cf_token）的端点。
//
// 抓包实证：参考程序在授权码换取成功后立刻调它，响应尾部带 cf_token / x_cf_token /
// x_cf_refresh_token 三组字段。
const DefaultUserInfoURL = "https://www.srdcloud.cn/api/usercenterbackend/user"

// DefaultClientSecret 是 codefree-o 桌面客户端的 OAuth client_secret。
//
// 为什么写进代码：`grant_type=refresh_x_cf_token` 是**机密客户端**授权，
// 不带 client_secret 时上游固定回 400 `incorrect_client_credentials`。
// 这个值来自厂商客户端二进制（与 client_id、签名密钥同源，三者都已在参考实现里公开），
// 需要换用自己的应用凭据时用环境变量 CODEFREE_CLIENT_SECRET 覆盖。
const DefaultClientSecret = "254233446135xuMOKaXTmgNMby4f42Ae7DRhEBAe"

// ErrCfTokenUnavailable 表示拿不到 x_cf_token（需要重新登录）。
var ErrCfTokenUnavailable = errors.New("无法获取 CodeFree 会话令牌（x_cf_token），请重新登录")

// cfTokenSet 是一次 x_cf_token 交换的结果。
type cfTokenSet struct {
	// Token 是 x_cf_token（chat 端点 X-Cf-Token 头的值）。
	Token string
	// RefreshToken 是 x_cf_refresh_token（7 天，每次续期都会轮换）。
	RefreshToken string
	// TokenExpiresAt / RefreshExpiresAt 是两者的绝对过期时间；零值表示上游没给。
	TokenExpiresAt   time.Time
	RefreshExpiresAt time.Time
	// TopKeys 是响应顶层 JSON 键名列表（仅用于 Debug 日志排查，不含任何值）。
	TopKeys string
	// Account 是用户资料里的展示标识（优先 email，其次 name / login）。
	Account string
}

// legacyTokenResponse 是 grant=refresh_x_cf_token 的响应（与标准响应字段同名但语义不同）。
//
// 实测（2026-12-12）：x_cf_token 同时镜像到 access_token，x_cf_refresh_token 同时镜像到
// refresh_token，expires_in=1800 / refresh_token_expires_in=604800。
type legacyTokenResponse struct {
	AccessToken           string  `json:"access_token"`
	ExpiresIn             flexInt `json:"expires_in"`
	RefreshToken          string  `json:"refresh_token"`
	RefreshTokenExpiresIn flexInt `json:"refresh_token_expires_in"`
	XCfToken              string  `json:"x_cf_token"`
	XCfTokenExpiresIn     flexInt `json:"x_cf_token_expires_in"`
	XCfRefreshToken       string  `json:"x_cf_refresh_token"`
	XCfRefreshExpiry      flexInt `json:"x_cf_refresh_token_expires_in"`
	Error                 string  `json:"error"`
	ErrorDescription      string  `json:"error_description"`
}

// set 把响应折算成 cfTokenSet（字段缺失时按"未知过期时间"处理）。
func (r legacyTokenResponse) set(now time.Time) cfTokenSet {
	out := cfTokenSet{
		Token:        firstNonEmpty(r.XCfToken, r.AccessToken),
		RefreshToken: firstNonEmpty(r.XCfRefreshToken, r.RefreshToken),
	}
	if secs := firstPositive(r.XCfTokenExpiresIn, r.ExpiresIn); secs > 0 {
		out.TokenExpiresAt = now.Add(time.Duration(secs) * time.Second)
	}
	if secs := firstPositive(r.XCfRefreshExpiry, r.RefreshTokenExpiresIn); secs > 0 {
		out.RefreshExpiresAt = now.Add(time.Duration(secs) * time.Second)
	}
	return out
}

// userInfoResponse 是 GET /api/usercenterbackend/user 的响应里与 cf 令牌相关的字段。
//
// 实测字段（2026-12-12）：`cf_token`、`cf_token_expires_in`（字符串 "604800"）、
// `x_cf_token`（uuid）、`x_cf_token_expires_in`（"1800"）、
// `x_cf_refresh_token`（13 位）、`x_cf_refresh_token_expires_in`（"604800"）。
type userInfoResponse struct {
	ID                    json.Number `json:"id"`
	CfToken               string      `json:"cf_token"`
	CfTokenExpiresIn      flexInt     `json:"cf_token_expires_in"`
	XCfToken              string      `json:"x_cf_token"`
	XCfTokenExpiresIn     flexInt     `json:"x_cf_token_expires_in"`
	XCfRefreshToken       string      `json:"x_cf_refresh_token"`
	XCfRefreshTokenExpiry flexInt     `json:"x_cf_refresh_token_expires_in"`
	Email                 string      `json:"email"`
	Login                 string      `json:"login"`
	Name                  string      `json:"name"`
}

// set 把用户信息折算成 cfTokenSet。
func (r userInfoResponse) set(now time.Time) cfTokenSet {
	out := cfTokenSet{
		Token:        firstNonEmpty(r.XCfToken, r.CfToken),
		RefreshToken: r.XCfRefreshToken,
		Account:      firstNonEmpty(strings.TrimSpace(r.Email), strings.TrimSpace(r.Name), strings.TrimSpace(r.Login)),
	}
	if secs := firstPositive(r.XCfTokenExpiresIn, r.CfTokenExpiresIn); secs > 0 {
		out.TokenExpiresAt = now.Add(time.Duration(secs) * time.Second)
	}
	if secs := firstPositive(r.XCfRefreshTokenExpiry, r.CfTokenExpiresIn); secs > 0 {
		out.RefreshExpiresAt = now.Add(time.Duration(secs) * time.Second)
	}
	return out
}

// fetchCfToken 用 access_token（JWT）换一组 cf 令牌。
//
// 上游要求 Bearer 头；不发送任何其它头也能成功（2026-12-12 实测）。
// 注意：该接口对"很久以前签发的 JWT"会回 401 Bad credentials，因此它只适合
// 登录后立刻调用；日常续期请走 refreshCfToken。
func fetchCfToken(ctx context.Context, hc *http.Client, url, accessToken string, now time.Time) (cfTokenSet, error) {
	if strings.TrimSpace(accessToken) == "" {
		return cfTokenSet{}, fmt.Errorf("%w：缺少 access_token", ErrCfTokenUnavailable)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return cfTokenSet{}, fmt.Errorf("构造用户信息请求失败：%w", err)
	}
	req.Header.Set(headerAccept, acceptJSON)
	req.Header.Set(headerAuthorization, bearerPrefix+accessToken)

	resp, err := hc.Do(req)
	if err != nil {
		return cfTokenSet{}, fmt.Errorf("%w：无法连接上游（%v）", ErrCfTokenUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := readTokenBody(resp.Body)
	if err != nil {
		return cfTokenSet{}, fmt.Errorf("%w：读取响应失败（%v）", ErrCfTokenUnavailable, err)
	}
	if resp.StatusCode != http.StatusOK {
		return cfTokenSet{}, fmt.Errorf("%w：上游返回 HTTP %d（%s）",
			ErrCfTokenUnavailable, resp.StatusCode, truncate(string(body), maxErrorDetailBytes))
	}
	var info userInfoResponse
	if err := json.Unmarshal(body, &info); err != nil {
		return cfTokenSet{}, fmt.Errorf("%w：响应不是合法 JSON（%v）", ErrCfTokenUnavailable, err)
	}
	set := info.set(now)
	set.TopKeys = jsonKeys(body)
	if set.Token == "" {
		return cfTokenSet{}, fmt.Errorf("%w：响应里没有 x_cf_token（顶层字段：%s）",
			ErrCfTokenUnavailable, jsonKeys(body))
	}
	return set, nil
}

// refreshCfToken 用 x_cf_refresh_token 续期 x_cf_token（grant=refresh_x_cf_token）。
//
// 这是机密客户端授权：client_secret 必须带，否则上游回 400 incorrect_client_credentials。
// 每次成功都会轮换 x_cf_refresh_token，调用方必须立刻把新的写回。
func refreshCfToken(ctx context.Context, hc *http.Client, tokenURL, clientID, clientSecret, refreshToken string, now time.Time) (cfTokenSet, error) {
	if strings.TrimSpace(refreshToken) == "" {
		return cfTokenSet{}, fmt.Errorf("%w：缺少 x_cf_refresh_token", ErrCfTokenUnavailable)
	}
	form := url.Values{}
	form.Set(paramGrantType, grantRefreshCfToken)
	form.Set(paramCfRefreshToken, refreshToken)
	form.Set(paramClientID, clientID)
	form.Set(paramClientSecret, clientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return cfTokenSet{}, fmt.Errorf("构造 x_cf_token 续期请求失败：%w", err)
	}
	req.Header.Set(headerContentType, contentTypeForm)
	req.Header.Set(headerAccept, acceptJSON)

	resp, err := hc.Do(req)
	if err != nil {
		return cfTokenSet{}, fmt.Errorf("%w：无法连接上游（%v）", ErrCfTokenUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := readTokenBody(resp.Body)
	if err != nil {
		return cfTokenSet{}, fmt.Errorf("%w：读取响应失败（%v）", ErrCfTokenUnavailable, err)
	}
	var tr legacyTokenResponse
	decErr := json.Unmarshal(body, &tr)
	if resp.StatusCode != http.StatusOK {
		detail := responseDetail(tr.ErrorDescription, tr.Error, body)
		if resp.StatusCode == http.StatusBadRequest {
			// 400 = x_cf_refresh_token 失效（或客户端凭据不对）：只能重新登录。
			return cfTokenSet{}, fmt.Errorf("%w：上游拒绝续期（HTTP %d，%s）", ErrCfTokenUnavailable, resp.StatusCode, detail)
		}
		return cfTokenSet{}, fmt.Errorf("%w：上游返回 HTTP %d（%s）", ErrCfTokenUnavailable, resp.StatusCode, detail)
	}
	if decErr != nil {
		return cfTokenSet{}, fmt.Errorf("%w：响应不是合法 JSON（%v）", ErrCfTokenUnavailable, decErr)
	}
	set := tr.set(now)
	if set.Token == "" {
		return cfTokenSet{}, fmt.Errorf("%w：响应里没有 x_cf_token（顶层字段：%s）",
			ErrCfTokenUnavailable, jsonKeys(body))
	}
	return set, nil
}

// firstPositive 返回第一个 > 0 的秒数。
func firstPositive(values ...flexInt) int64 {
	for _, v := range values {
		if v > 0 {
			return int64(v)
		}
	}
	return 0
}

// effectiveClientSecret 返回实际使用的 client_secret（显式配置优先，其次内置值）。
func effectiveClientSecret(configured string) string {
	return firstNonEmpty(configured, DefaultClientSecret)
}
