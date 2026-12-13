// pkce.go 实现 PKCE（RFC 7636）参数生成与 authorize URL 构造。
//
// 为什么必须 PKCE：网关是**公共客户端**（client_secret 不应出现在用户机器上），
// 授权码在本地回调端口上传递，没有 code_verifier 的绑定就会被同机进程截获重放。
// 上游要求的 method 是 S256（§5.3），这里只实现 S256，不做 plain 降级——
// 降级意味着"看起来支持 PKCE，实际可被绕过"。
//
// 随机数统一走 crypto/rand：用 math/rand 生成 verifier/state 会让授权流程
// 在理论上可预测，这属于"能跑但完全不该上线"的实现。
//
// ## 授权地址的三段式（§5.3，2026-12 与原版 1.12 客户端对齐）
//
// 原版不是"把 redirect_uri 直接指向本机"，而是：
//
//	redirect_uri = https://www.srdcloud.cn/login/oauth-srdcloud-redirect  （上游固定值）
//	state        = base64url( http://127.0.0.1:<port>/oauth2callback?from=codefree-o&randomCode=xxxx )
//
// 也就是**授权码先回到上游页面，再由上游页面按 state 里编码的地址跳回本机**。
// 这样 redirect_uri 始终是上游注册过的那一个（自建地址不可能注册），
// 本机回调地址换端口也不需要上游配合。已用原版 1.12 客户端实测确认该形状。

package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// DefaultAuthorizeURL 是上游授权页面端点（§5.3 的 {base}/login/oauth/authorize）。
//
// 注意路径是 /login/oauth/authorize 而不是 /oauth/authorize：后者在上游根本不存在，
// 浏览器会落到上游 SPA 的 /404 页——这正是"点登录后弹窗停在 404"的直接原因。
const DefaultAuthorizeURL = "https://www.srdcloud.cn/login/oauth/authorize"

// DefaultRedirectURI 是提交给上游的 redirect_uri。
//
// 它必须是上游**已注册**的回调地址，本地端口不能出现在这里（见文件头注释）。
const DefaultRedirectURI = "https://www.srdcloud.cn/login/oauth-srdcloud-redirect"

// LocalCallbackPath 是本机接收授权码的路径（编码在 state 里）。
//
// 用 /oauth2callback 而不是控制台的 /login/…：这是原版行为，用户对照排障时一致。
const LocalCallbackPath = "/oauth2callback"

// 本地回调地址里的固定参数与随机串长度。
const (
	// callbackFromValue 是回调 URL 里 from 参数的固定值（原版同样写 codefree-o）。
	callbackFromValue = "codefree-o"
	// paramFrom / paramRandomCode 是回调 URL 的两个查询参数名。
	paramFrom       = "from"
	paramRandomCode = "randomCode"
	// randomCodeBytes 是 randomCode 的随机字节数；4 字节 → 8 个十六进制字符。
	// 原版只用了 2 字节（4 个字符），这里放大一倍：state 是对外可见的，熵越高越好。
	randomCodeBytes = 4
)

// 随机串长度（字节）。base64url 后 verifier 约 86 字符，落在 RFC 要求的 43–128 之间。
const (
	// verifierBytes 是 code_verifier 的随机字节数。
	verifierBytes = 64
	// stateBytes 是纯随机 state 的字节数（16 字节 ≈ 128 bit，足够防猜测）。
	stateBytes = 16
)

// ErrStateMismatch 表示回调里的 state 未知/已用过/已过期。
//
// 三种情况合并成一个错误是刻意的：加粗区分只会给攻击者提供"state 存在但过期"
// 这类信息，对用户排障没有帮助。
var ErrStateMismatch = errors.New("OAuth state 校验失败（可能已过期或被重放），请重新登录")

// PKCE 是一次授权所需的一组参数。
type PKCE struct {
	// State 是防 CSRF 的一次性串，回调时必须原样带回。
	// 走完整登录流程时它由本地回调地址编码而来（见 StartSession）。
	State string
	// Verifier 是 code_verifier（只在本地保存，换 token 时提交）。
	Verifier string
	// Challenge 是 S256(code_verifier) 的 base64url，放进 authorize URL。
	Challenge string
}

// NewPKCE 生成一组新的 PKCE 参数（state 由 crypto/rand 直接生成）。
//
// 单独导出是为了让不依赖回调地址的调用方（测试、诊断）也能拿到合法参数；
// 真正发起登录走 LoginFlow.StartSession，那里会把 state 换成编码后的回调地址。
func NewPKCE() (PKCE, error) {
	state, err := randomToken(stateBytes)
	if err != nil {
		return PKCE{}, fmt.Errorf("生成 state 失败：%w", err)
	}
	verifier, err := randomToken(verifierBytes)
	if err != nil {
		return PKCE{}, fmt.Errorf("生成 code_verifier 失败：%w", err)
	}
	return PKCE{State: state, Verifier: verifier, Challenge: challengeFor(verifier)}, nil
}

// challengeFor 计算 S256 challenge。
func challengeFor(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// randomToken 生成 n 字节随机数的 base64url（无 padding）编码。
func randomToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// randomHex 生成 n 字节随机数的十六进制小写编码（randomCode 用）。
func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// authorizeURL 构造授权页地址。
//
// 参数顺序固定（便于测试断言与用户对照原版），且**不**包含 client_secret。
func authorizeURL(base string, p PKCE, clientID, redirectURI string) (string, error) {
	if clientID == "" {
		return "", errors.New("缺少 client_id，无法发起授权")
	}
	if redirectURI == "" {
		return "", errors.New("缺少 redirect_uri，无法发起授权")
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("授权端点地址非法（%s）：%w", base, err)
	}
	q := u.Query()
	q.Set(paramClientID, clientID)
	q.Set("response_type", "code")
	q.Set(paramRedirectURI, redirectURI)
	q.Set("state", p.State)
	q.Set("code_challenge", p.Challenge)
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// localCallbackURL 在本地基础地址上拼出回调 URL（含 from/randomCode）。
//
// localBase 形如 http://127.0.0.1:7864，只带 scheme 与 host:port。
func localCallbackURL(localBase string) (string, error) {
	code, err := randomHex(randomCodeBytes)
	if err != nil {
		return "", fmt.Errorf("生成 randomCode 失败：%w", err)
	}
	u, err := url.Parse(strings.TrimRight(localBase, "/") + LocalCallbackPath)
	if err != nil {
		return "", fmt.Errorf("本地回调地址非法（%s）：%w", localBase, err)
	}
	q := u.Query()
	q.Set(paramFrom, callbackFromValue)
	q.Set(paramRandomCode, code)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// callbackRandomCode 取出回调 URL 里的 randomCode（会话在回调期靠它定位）。
//
// 解析失败返回空串：调用方按"没有 randomCode"处理，绝不会拿空串去匹配会话。
func callbackRandomCode(callbackURL string) string {
	u, err := url.Parse(callbackURL)
	if err != nil {
		return ""
	}
	return u.Query().Get(paramRandomCode)
}

// encodeState 把回调 URL 编码成 state（base64url 无 padding）。
//
// 为什么不用随机 state + 服务端映射：上游页面需要知道"往哪跳"，
// 而它只会把 state 原样带回；把地址塞进 state 是唯一不需要上游配置的办法。
// 随机性由 randomCode 提供，服务端仍然按**完整 state 串**做一次性校验。
func encodeState(callbackURL string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(callbackURL))
}

// decodeState 还原 state 里的回调 URL（排障与测试用；校验仍以服务端会话表为准）。
func decodeState(state string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(state)
	if err != nil {
		return "", fmt.Errorf("state 不是合法的 base64url：%w", err)
	}
	return string(raw), nil
}

// validateLocalBase 只接受 http://127.0.0.1:<port> / http://localhost:<port> 这类本机地址。
//
// 为什么限制：回调 URL 会被编码进 state 并交给浏览器跳转，若被配置成公网地址，
// 授权码会经网络传输并可能落到第三方，PKCE 也救不了这种配置错误。
func validateLocalBase(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("本地回调地址非法（%s）：%w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("本地回调地址必须是 http(s)://127.0.0.1，实际协议 %q", u.Scheme)
	}
	host := strings.ToLower(u.Hostname())
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return fmt.Errorf("本地回调地址指向非本机地址（%s）；授权码只应回传到本机回环地址", host)
	}
	if u.Port() == "" {
		return fmt.Errorf("本地回调地址缺少端口（%s）；回调服务需要明确端口", raw)
	}
	if p := u.Path; p != "" && p != "/" {
		return fmt.Errorf("本地回调地址不该带路径（%s）；路径由网关拼成 %s", raw, LocalCallbackPath)
	}
	return nil
}
