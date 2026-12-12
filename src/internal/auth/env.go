// env.go 实现 environment 模式的凭据来源与全局小工具。
//
// environment 模式用于容器/CI：凭据不能落盘（镜像层会留存），也不该在
// 多副本间共享 auth 文件。读取顺序：CODEFREE_ACCESS_TOKEN 必填，
// 其余可选；给了 refresh token 与过期时间才有机会自动刷新，否则按"未知过期"处理。

package auth

import (
	"encoding/base64"
	"os"
	"strconv"
	"strings"
	"time"
)

// 环境变量名（与 §4.2 的配置表一致）。
const (
	// EnvAccessToken 是 access token 环境变量。
	EnvAccessToken = "CODEFREE_ACCESS_TOKEN"
	// EnvRefreshToken 是 refresh token 环境变量。
	EnvRefreshToken = "CODEFREE_REFRESH_TOKEN"
	// EnvUserID 是上游用户 ID 环境变量。
	EnvUserID = "CODEFREE_USER_ID"
	// EnvProjectID 是上游项目 ID 环境变量。
	EnvProjectID = "CODEFREE_PROJECT_ID"
	// EnvExpiresIn 是 access token 剩余有效期（秒）环境变量。
	EnvExpiresIn = "CODEFREE_ACCESS_TOKEN_EXPIRES_IN"
	// EnvClientSecret 是 OAuth client secret 环境变量（不落代码）。
	EnvClientSecret = "CODEFREE_CLIENT_SECRET"
	// EnvRevokeURL 是撤销端点环境变量（RFC 7009 形状）。
	//
	// 上游**没有**撤销接口（§5.5.3：14 条候选路径全部 501），所以默认不撤销；
	// 这个变量是给"上游将来补了接口"或"用户接自建代理"留的口子，不配就不发请求。
	EnvRevokeURL = "CODEFREE_REVOKE_URL"
)

// credentialFromEnv 从环境变量组装凭据；没有 access token 时返回 ok=false。
func credentialFromEnv(getenv func(string) string, now time.Time) (Credential, bool) {
	token := strings.TrimSpace(getenv(EnvAccessToken))
	if token == "" {
		return Credential{}, false
	}
	cred := Credential{
		AccessToken:  token,
		RefreshToken: strings.TrimSpace(getenv(EnvRefreshToken)),
		UserID:       strings.TrimSpace(getenv(EnvUserID)),
		ProjectID:    strings.TrimSpace(getenv(EnvProjectID)),
	}
	// 有效期：环境变量优先，其次读 JWT 的 exp。
	if secs, err := strconv.ParseInt(strings.TrimSpace(getenv(EnvExpiresIn)), 10, 64); err == nil && secs > 0 {
		cred.AccessTokenExpiresAt = now.Add(time.Duration(secs) * time.Second)
	} else if exp, ok := jwtExpiry(token); ok {
		cred.AccessTokenExpiresAt = exp
	}
	return cred, true
}

// getenv 是 os.Getenv 的默认实现（单独抽出来便于测试注入）。
func getenv(key string) string { return os.Getenv(key) }

// base64URLDecode 解码 base64url（容忍有无 padding 两种写法）。
func base64URLDecode(s string) ([]byte, error) {
	if data, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return data, nil
	}
	return base64.URLEncoding.DecodeString(s)
}
