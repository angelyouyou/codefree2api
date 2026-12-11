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

// envSpecs 是环境变量到字段的映射（§4.2）。
//
// CODEFREE_CONFIG_FILE 在 LoadWith 中先行处理（它决定文件位置），此处不再重复。
var envSpecs = []struct {
	// key 是环境变量名（大小写敏感，由调用方保证按名称精确读取）。
	key string
	// field 是对应的配置字段名，最终传给 set 以记录来源。
	field string
}{
	{"LISTEN_ADDR", FieldListenAddr},
	{"CODEFREE_AUTH_MODE", FieldAuthMode},
	{"CODEFREE2API_DATA_DIR", FieldDataDir},
	{"SQLITE_PATH", FieldSQLitePath},
	{"SRDCLOUD_BASE_URL", FieldBaseURL},
	{"CODEFREE_ACCESS_TOKEN", FieldAccessToken},
	{"CODEFREE_USER_ID", FieldUserID},
	{"CODEFREE_PROJECT_ID", FieldProjectID},
	{"CODEFREE2API_API_KEY", FieldAPIKey},
	{"LOG_FILE", FieldLogFile},
	{"LOG_LEVEL", FieldLogLevel},
	{"MAX_CONCURRENT", FieldMaxConcurrent},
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
	b.WriteString("  CODEFREE_CONFIG_FILE     → 配置文件路径（在加载配置前先行处理）\n")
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
