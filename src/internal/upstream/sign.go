// Package upstream 封装对上游（www.srdcloud.cn）的调用：请求签名、请求头、错误分类、
// 模型目录发现，以及流式响应的非标准行为兼容（N-01…N-07 在 decode/stream 文件里处理）。
//
// 本包只依赖标准库与 internal/logging：不 import internal/platform（分层约束，§14.2），
// 也不 import internal/api。凭据通过 Credentials 接口注入，由 cmd/server 适配 auth.Manager。
//
// 与上游交互的三条硬约束（§5.2/§5.4）：
//   - 每个请求都要带 4 个签名头（appId/timestamp/nonce/signature），缺一个就是 401/406；
//   - 每个请求的 nonce 必须唯一：重放同一个 nonce 会被上游判定为重放攻击；
//   - 签名消息是 4 行文本 `METHOD\nappId\ntimestamp\nnonce`，key 是 **base64 解码后**的 secret。

package upstream

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// 上游端点路径（§5.1 E-01…E-06；字面量取自原版二进制）。
const (
	// PathChatCompletions 是 chat 补全端点（E-01）。
	PathChatCompletions = "/api/acbackend/codechat/v1/completions"
	// PathProviders 是模型供应商目录端点（E-02）。
	PathProviders = "/api/acbackend/modelproviders/v1/providers"
	// PathClientVersions 是客户端版本/模型管理端点前缀（E-03，后接 `?` 无关的路径段）。
	PathClientVersions = "/api/acbackend/modelmgr/v1/clients/codefree-o/versions/"
	// PathOAuthAccessToken 是换取/刷新令牌端点（E-05）。
	PathOAuthAccessToken = "/api/usercenterbackend/oauth/access_token"
	// PathUserInfo 是用户信息端点（E-06）。
	PathUserInfo = "/api/usercenterbackend/v1/user/info"
)

// DefaultBaseURL 是上游默认根地址。
const DefaultBaseURL = "https://www.srdcloud.cn"

// DefaultUserAgent 是默认 UA；上游未因 UA 拒绝过请求（§5.2 H-16）。
const DefaultUserAgent = "codefree-o/1.0.0"

// 签名密钥是客户端级全局密钥：源码不保存明文，发布构建通过 `-ldflags -X` 注入；
// 运行时仍优先使用 .env 或环境变量 `CODEFREE_SIGNING_SECRET`，便于本地开发与轮换。
// 这样仓库里不保存可用的签名密钥，同时保留"缺失密钥仍可启动、调用上游时才报错"的行为。

// CompiledSigningSecret 是发布构建注入的全局签名密钥。
//
// 源码中必须保持空值；发布流水线用
// `-ldflags "-X codefree2api/internal/upstream.CompiledSigningSecret=<secret>"` 写入。
// 它属于客户端级共享密钥，不是账号 token；运行时环境变量优先于这里的值。
var CompiledSigningSecret string

// ErrSignatureMissing 表示未配置签名密钥（此时任何业务请求都必然 401/406）。
var ErrSignatureMissing = errors.New("缺少签名密钥（signing secret），无法调用上游")

// Signer 生成请求签名（§5.4）。
//
// 无状态、可并发复用：所有字段在构造后只读。
type Signer struct {
	// appID 是上游分配的客户端 ID，同时用于 `X-Cf-AppId` 与签名消息第 2 行。
	appID string
	// secret 是 **base64 解码后** 的 HMAC 密钥。
	secret []byte
	// now 提供时钟（测试可注入固定时间）。
	now func() time.Time
	// nonce 生成随机串（测试可注入确定性实现）。
	nonce func() (string, error)
}

// NewSigner 用 appID 与 base64 编码的 secret 构造签名器。
//
// secret 为空是**合法的构造**（只在真正发请求时报 ErrSignatureMissing）：
// 这样用户可以先启动网关看健康状态，而不是启动就失败。
func NewSigner(appID, base64Secret string) (*Signer, error) {
	if strings.TrimSpace(appID) == "" {
		return nil, errors.New("appID 不能为空：签名消息第 2 行需要它")
	}
	s := &Signer{appID: appID, now: time.Now, nonce: randomNonce}
	if strings.TrimSpace(base64Secret) != "" {
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(base64Secret))
		if err != nil {
			return nil, fmt.Errorf("签名密钥不是合法 base64：%w", err)
		}
		if len(key) == 0 {
			return nil, errors.New("签名密钥解码后为空")
		}
		s.secret = key
	}
	return s, nil
}

// Ready 报告签名器是否具备发请求的条件。
func (s *Signer) Ready() bool { return s != nil && len(s.secret) > 0 }

// AppID 返回 appID。
func (s *Signer) AppID() string {
	if s == nil {
		return ""
	}
	return s.appID
}

// Signature 计算一次签名，返回签名值与所用的时间戳/nonce。
//
// 消息格式固定为 4 行（`\n` 连接），方法必须大写：
// 上游按字节比较，小写 `get` 会得到 401 而不是"宽松匹配"。
func (s *Signer) Signature(method string, ts time.Time, nonce string) (string, error) {
	if !s.Ready() {
		return "", ErrSignatureMissing
	}
	message := strings.Join([]string{
		strings.ToUpper(method),
		s.appID,
		strconv.FormatInt(ts.Unix(), 10),
		nonce,
	}, "\n")
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(message))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}

// Sign 生成一组签名头参数（时间戳与 nonce 由本方法现取）。
func (s *Signer) Sign(method string) (Signature, error) {
	if !s.Ready() {
		return Signature{}, ErrSignatureMissing
	}
	nonce, err := s.nonce()
	if err != nil {
		return Signature{}, fmt.Errorf("生成 nonce 失败：%w", err)
	}
	ts := s.now()
	sig, err := s.Signature(method, ts, nonce)
	if err != nil {
		return Signature{}, err
	}
	return Signature{Timestamp: ts.Unix(), Nonce: nonce, Value: sig}, nil
}

// Signature 是一次请求的签名材料。
type Signature struct {
	// Timestamp 是 Unix 秒。
	Timestamp int64
	// Nonce 是本次请求的随机串。
	Nonce string
	// Value 是 base64 的 HMAC-SHA256。
	Value string
}

// randomNonce 生成 URL 安全的随机串（12 字节 ≈ 96 bit，足够避免重放判定）。
func randomNonce() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// Endpoint 把路径拼到 base 上。
//
// 用 url.JoinPath 之前先校验 base 的 scheme：base 配成 `ftp://` 或漏了 scheme
// 时会在构造阶段就报错，而不是把一个畸形 URL 发出去得到费解的 4xx。
func Endpoint(base, path string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil {
		return "", fmt.Errorf("上游地址非法（%s）：%w", base, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("上游地址必须是 http(s)://，实际 %q", u.Scheme)
	}
	if u.Host == "" {
		return "", fmt.Errorf("上游地址缺少主机名（%s）", base)
	}
	joined, err := url.JoinPath(u.String(), path)
	if err != nil {
		return "", fmt.Errorf("拼接上游路径失败：%w", err)
	}
	return joined, nil
}
