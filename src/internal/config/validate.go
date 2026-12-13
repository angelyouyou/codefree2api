// validate.go 集中"能不能启动"的判断，以及"能启动但必须警告"的情况。
//
// 约定（§4.4）：返回 error = 必须中止启动；追加到 warnings = 只打印不阻断。
// Validate 必须幂等——启动流程与测试都可能重复调用，重复调用不得累积重复告警，
// 因此每次都由 notes 重新构造 warnings。

package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// Validate 校验配置的可用性并生成启动告警（§4.4）。
//
// 返回值：error 表示必须中止启动；Warnings() 里的条目只打印不阻断。
// 幂等：多次调用不会累积重复告警。
func (c *Config) Validate() error {
	c.warnings = append([]string{}, c.notes...)

	if strings.TrimSpace(c.DataDir) == "" {
		return errors.New("data_dir 不能为空")
	}
	switch c.AuthMode {
	case AuthModeAuto, AuthModeOAuth, AuthModeEnvironment:
	default:
		return fmt.Errorf("auth_mode 必须是 auto / oauth / environment，当前 %q", c.AuthMode)
	}
	if c.AuthMode == AuthModeEnvironment && strings.TrimSpace(c.AccessToken) == "" {
		return errors.New("auth_mode=environment 需要凭据：请设置 CODEFREE_ACCESS_TOKEN（以及 CODEFREE_USER_ID）")
	}
	if err := c.validateBaseURL(); err != nil {
		return err
	}
	if c.MaxConcurrent <= 0 {
		return fmt.Errorf("max_concurrent 必须为正整数，当前 %d", c.MaxConcurrent)
	}
	if c.ResponseRetention <= 0 {
		return fmt.Errorf("response_retention 必须为正时长，当前 %s", c.ResponseRetention)
	}
	if strings.TrimSpace(c.ClientVersion) == "" {
		return errors.New("client_version 不能为空（上游按版本号下发能力）")
	}
	if strings.TrimSpace(c.AuthFile) == "" {
		return errors.New("auth_file 不能为空")
	}
	if strings.TrimSpace(c.SQLitePath) == "" {
		return errors.New("sqlite_path 不能为空")
	}
	switch strings.ToLower(strings.TrimSpace(c.LogLevel)) {
	case "debug", "info", "warn", "warning", "error":
		c.LogLevel = strings.ToLower(strings.TrimSpace(c.LogLevel))
	default:
		return fmt.Errorf("log_level 必须是 debug / info / warn / error，当前 %q", c.LogLevel)
	}

	host, _, err := net.SplitHostPort(c.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen_addr 需为 host:port 形式（如 127.0.0.1:7864）: %w", err)
	}
	// 非回环暴露 + 无密钥 = 把上游额度敞开给局域网，必须显著提示（UC-CFG-02）。
	if !isLoopbackHost(host) && c.APIKey == "" {
		c.warnings = append(c.warnings, fmt.Sprintf(
			"listen_addr=%s 监听非回环地址且未设置 api_key：控制台与 /v1 将无鉴权暴露，请用防火墙或反向代理限制来源",
			c.ListenAddr))
	}
	// import_local_auth 现在是真的会读本机 codefree-o 登录态（R-04）。这个动作有副作用：
	// 上游每次续期都轮换刷新令牌，导入后 codefree-o 手里那份就作废了。必须提前说，
	// 否则用户会在下次打开 codefree-o 时莫名被要求重新登录，且完全不知道是谁干的。
	if c.ImportLocalAuth {
		c.warnings = append(c.warnings, "import_local_auth=true：启动时会读取本机 codefree-o 登录态，"+
			"并用它那份刷新令牌换取网关自己的令牌；上游会轮换该令牌，因此 codefree-o 之后需要重新登录")
	}
	return nil
}

// validateBaseURL 强制 https，回环主机例外（本地联调/测试桩）。
func (c *Config) validateBaseURL() error {
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return fmt.Errorf("base_url 不是合法 URL: %w", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("base_url 需形如 https://www.srdcloud.cn，当前 %q", c.BaseURL)
	}
	if strings.EqualFold(u.Scheme, "https") {
		return nil
	}
	if isLoopbackHost(u.Hostname()) {
		return nil
	}
	return fmt.Errorf("base_url must use https://：非回环主机 %s 不允许明文 http（当前 %q）", u.Hostname(), c.BaseURL)
}

// isLoopbackHost 判断主机名是否回环。空主机名（":8080"）表示所有网卡，不算回环。
func isLoopbackHost(host string) bool {
	h := strings.TrimSpace(host)
	if h == "" {
		return false
	}
	if strings.EqualFold(h, "localhost") {
		return true
	}
	if ip := net.ParseIP(strings.Trim(h, "[]")); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// ExposedToNetwork 报告监听地址是否超出回环，并返回宿主名与端口（UC-SEC-04 的判据）。
//
// 为什么把这件事做成方法而不是让调用方自己切字符串：`ListenAddr` 解析与"什么算回环"
// 的口径必须和 `Validate` 里那条告警、`validateBaseURL` 的放行判断完全一致。
// 一旦三处各写一份，"配置说回环、横幅说暴露"这类自相矛盾的输出迟早出现。
func (c *Config) ExposedToNetwork() (host string, port int, exposed bool) {
	host, portText, err := net.SplitHostPort(c.ListenAddr)
	if err != nil {
		return "", 0, false
	}
	parsed, convErr := strconv.Atoi(portText)
	if convErr != nil {
		return host, 0, false
	}
	return host, parsed, !isLoopbackHost(host)
}
