// env.go 实现环境变量层：优先级高于配置文件、低于命令行。
//
// 变量名与 §4.2 一一对应。为兼容原版，LISTEN_ADDR / SQLITE_PATH / LOG_FILE /
// MAX_CONCURRENT 沿用无前缀写法；本项目新增的则加 CODEFREE_ / CODEFREE2API_ 前缀，
// 避免污染用户环境。空字符串一律视为未设置，便于 CI 里"清空变量"。

package config

import (
	"fmt"
	"strconv"
	"strings"
)

// 环境变量名常量。
//
// 变量名在 envSpecs、LoadWith（决定配置文件/数据目录位置）与 EnvSummary 的提示文案里
// 多处出现；集中定义可避免改名时漏改一处，导致"帮助写了一个名字、代码只读另一个"。
const (
	// envPrefixCodefree 是兼容原版（codefree-o 登录态）变量的前缀。
	envPrefixCodefree = "CODEFREE_"
	// envPrefixCodefree2API 是本项目自有变量的前缀，避免污染用户环境。
	envPrefixCodefree2API = "CODEFREE2API_"

	// envListenAddr 沿用原版无前缀写法，保证既有部署脚本不改也能用。
	envListenAddr = "LISTEN_ADDR"
	// envAuthMode 选择上游凭据来源。
	envAuthMode = envPrefixCodefree + "AUTH_MODE"
	// envDataDir 覆盖数据目录；LoadWith 在定位配置文件前也要读它。
	envDataDir = envPrefixCodefree2API + "DATA_DIR"
	// envSQLitePath 沿用原版无前缀写法。
	envSQLitePath = "SQLITE_PATH"
	// envBaseURL 是上游基址变量（沿用 SRDCLOUD_ 前缀）。
	envBaseURL = "SRDCLOUD_BASE_URL"
	// envAccessToken 是上游访问令牌，只允许走环境变量或授权文件。
	envAccessToken = envPrefixCodefree + "ACCESS_TOKEN"
	// envUserID 是上游用户 ID。
	envUserID = envPrefixCodefree + "USER_ID"
	// envProjectID 是可选的上游项目 ID。
	envProjectID = envPrefixCodefree + "PROJECT_ID"
	// envAPIKey 是网关自身访问密钥。
	envAPIKey = envPrefixCodefree2API + "API_KEY"
	// envLogFile 沿用原版无前缀写法。
	envLogFile = "LOG_FILE"
	// envLogLevel 是最低日志级别。
	envLogLevel = "LOG_LEVEL"
	// envMaxConcurrent 沿用原版无前缀写法。
	envMaxConcurrent = "MAX_CONCURRENT"
	// envConfigFile 决定配置文件位置；在 LoadWith 中先行读取，故不进入 envSpecs。
	envConfigFile = envPrefixCodefree + "CONFIG_FILE"
)

// envSpecs 是环境变量到字段的映射（§4.2）。
//
// CODEFREE_CONFIG_FILE 在 LoadWith 中先行处理（它决定文件位置），此处不再重复。
var envSpecs = []struct {
	// key 是环境变量名（大小写敏感，由调用方保证按名称精确读取）。
	key string
	// field 是对应的配置字段名，最终传给 set 以记录来源。
	field string
}{
	{envListenAddr, FieldListenAddr},
	{envAuthMode, FieldAuthMode},
	{envDataDir, FieldDataDir},
	{envSQLitePath, FieldSQLitePath},
	{envBaseURL, FieldBaseURL},
	{envAccessToken, FieldAccessToken},
	{envUserID, FieldUserID},
	{envProjectID, FieldProjectID},
	{envAPIKey, FieldAPIKey},
	{envLogFile, FieldLogFile},
	{envLogLevel, FieldLogLevel},
	{envMaxConcurrent, FieldMaxConcurrent},
}

// EnvSummary 返回"环境变量 → 配置字段"的对照文本，供 -h 使用。
//
// 与 envSpecs 同源，因此新增变量时帮助自动同步，不会出现"文档写了、代码没实现"。
func EnvSummary() string {
	var b strings.Builder
	b.WriteString("环境变量（优先级低于命令行、高于配置文件）：\n")
	for _, spec := range envSpecs {
		fmt.Fprintf(&b, "  %-24s → %s\n", spec.key, spec.field)
	}
	fmt.Fprintf(&b, "  %-24s → 配置文件路径（在加载配置前先行处理）\n", envConfigFile)
	return b.String()
}

// applyEnv 覆盖环境变量层。空字符串视为未设置（便于 CI 清空变量）。
func (c *Config) applyEnv(getenv func(string) string) error {
	for _, spec := range envSpecs {
		raw := strings.TrimSpace(getenv(spec.key))
		if raw == "" {
			continue
		}
		if spec.field == FieldMaxConcurrent {
			n, err := strconv.Atoi(raw)
			if err != nil {
				return fmt.Errorf("环境变量 %s=%q 不是整数: %w", spec.key, raw, err)
			}
			c.MaxConcurrent = n
			c.mark(FieldMaxConcurrent, SourceEnv)
			continue
		}
		c.set(spec.field, SourceEnv, raw)
	}
	return nil
}
