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

	// 检查顺序是"越基础越靠前"：目录/凭据模式不成立时，后面的 URL、监听地址
	// 检查没有意义，先报最根本的问题能减少用户来回试错。
	if err := c.validateCore(); err != nil {
		return err
	}
	if err := c.validateBaseURL(); err != nil {
		return err
	}
	if err := c.validateLimits(); err != nil {
		return err
	}
	if err := c.validatePaths(); err != nil {
		return err
	}
	if err := c.validateLogLevel(); err != nil {
		return err
	}
	if err := c.validateListenAddr(); err != nil {
		return err
	}
	// 告警最后收集：前面任何一项失败都会中止启动，此时告警已无意义。
	c.appendImportLocalAuthWarning()
	return nil
}

// validateCore 校验启动所必需的基础项：数据目录、凭据模式与环境模式凭据。
func (c *Config) validateCore() error {
	if strings.TrimSpace(c.DataDir) == "" {
		return errors.New("data_dir 不能为空")
	}
	if err := c.validateAuthMode(); err != nil {
		return err
	}
	if c.AuthMode == AuthModeEnvironment && strings.TrimSpace(c.AccessToken) == "" {
		return errors.New("auth_mode=environment 需要凭据：请设置 CODEFREE_ACCESS_TOKEN（以及 CODEFREE_USER_ID）")
	}
	return nil
}

// validateAuthMode 只接受三种明确的凭据来源，避免拼写错误被当成新枚举值。
func (c *Config) validateAuthMode() error {
	switch c.AuthMode {
	case AuthModeAuto, AuthModeOAuth, AuthModeEnvironment:
		return nil
	default:
		return fmt.Errorf("auth_mode 必须是 auto / oauth / environment，当前 %q", c.AuthMode)
	}
}

// validateLimits 校验并发与留档时长这类数值上限。
func (c *Config) validateLimits() error {
	if c.MaxConcurrent <= 0 {
		return fmt.Errorf("max_concurrent 必须为正整数，当前 %d", c.MaxConcurrent)
	}
	if c.ResponseRetention <= 0 {
		return fmt.Errorf("response_retention 必须为正时长，当前 %s", c.ResponseRetention)
	}
	return nil
}

// validatePaths 校验版本号与两个派生文件路径。
//
// 版本号非空是因为上游据此下发能力；路径非空是因为派生逻辑已经兜底，走到这里
// 还为空只可能是用户显式传了空值。
func (c *Config) validatePaths() error {
	if strings.TrimSpace(c.ClientVersion) == "" {
		return errors.New("client_version 不能为空（上游按版本号下发能力）")
	}
	if strings.TrimSpace(c.AuthFile) == "" {
		return errors.New("auth_file 不能为空")
	}
	if strings.TrimSpace(c.SQLitePath) == "" {
		return errors.New("sqlite_path 不能为空")
	}
	return nil
}

// validateLogLevel 校验并规范化日志级别；warning 是 warn 的兼容写法。
//
// 规范化在此完成（而不是 load 阶段），因为 Validate 是配置对外生效前的最后一道
// 关口，调用方手工改过 LogLevel 后再校验也应得到同样的规整结果。
func (c *Config) validateLogLevel() error {
	switch strings.ToLower(strings.TrimSpace(c.LogLevel)) {
	case "debug", "info", "warn", "warning", "error":
		c.LogLevel = strings.ToLower(strings.TrimSpace(c.LogLevel))
	default:
		return fmt.Errorf("log_level 必须是 debug / info / warn / error，当前 %q", c.LogLevel)
	}
	return nil
}

// validateListenAddr 校验监听地址格式，并强制只允许回环地址。
//
// 这是纯本机程序：一旦允许绑定 0.0.0.0 或局域网地址，无鉴权的控制台就会对同网段
// 可达；靠"提示用户配防火墙"既不可验证，也无法覆盖 macOS pf 未接入主规则集的情况。
// 因此这里直接拒绝任何非回环主机，而不是在启动后追加暴露告警。
func (c *Config) validateListenAddr() error {
	host, portText, err := net.SplitHostPort(c.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen_addr 需为 host:port 形式（如 127.0.0.1:%d）: %w", DefaultListenPort, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 0 || port > 65535 {
		return fmt.Errorf("listen_addr 的端口必须是 0~65535，当前 %q", portText)
	}
	if !isLoopbackHost(host) {
		return fmt.Errorf("listen_addr 仅允许回环地址（127.0.0.1、::1 或 localhost），当前 %q 会暴露到网络", c.ListenAddr)
	}
	return nil
}

// appendImportLocalAuthWarning 说明导入本机登录态的副作用。
//
// import_local_auth 现在是真的会读本机 codefree-o 登录态（R-04）。这个动作有副作用：
// 上游每次续期都轮换刷新令牌，导入后 codefree-o 手里那份就作废了。必须提前说，
// 否则用户会在下次打开 codefree-o 时莫名被要求重新登录，且完全不知道是谁干的。
func (c *Config) appendImportLocalAuthWarning() {
	if !c.ImportLocalAuth {
		return
	}
	c.warnings = append(c.warnings, "import_local_auth=true：启动时会读取本机 codefree-o 登录态，"+
		"并用它那份刷新令牌换取网关自己的令牌；上游会轮换该令牌，因此 codefree-o 之后需要重新登录")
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
