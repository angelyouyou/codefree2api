// file.go 实现配置文件层：稀疏 YAML 解析、未知键拒绝、相对路径按配置文件目录展开。
//
// 文件层是四级里唯一的"稀疏"层——只有显式出现的键才覆盖低优先级来源，因此用指针
// 字段表达"未出现"，而不是靠零值判断（零值无法区分"写了 0"和"没写"）。

package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// fileConfig 是配置文件的稀疏视图：指针为 nil 表示该键未出现，不覆盖其他来源。
//
// 刻意不含 access_token/user_id/project_id：凭据只允许走环境变量或授权文件，
// 避免 token 被写进可被备份/同步的 YAML（§4.2、§5.5）。
type fileConfig struct {
	ListenAddr        *string `yaml:"listen_addr"`
	AuthMode          *string `yaml:"auth_mode"`
	DataDir           *string `yaml:"data_dir"`
	AuthFile          *string `yaml:"auth_file"`
	LocalAuthFile     *string `yaml:"local_auth_file"`
	ImportLocalAuth   *bool   `yaml:"import_local_auth"`
	BaseURL           *string `yaml:"base_url"`
	ClientVersion     *string `yaml:"client_version"`
	SQLitePath        *string `yaml:"sqlite_path"`
	ResponseRetention *string `yaml:"response_retention"`
	MaxConcurrent     *int    `yaml:"max_concurrent"`
	APIKey            *string `yaml:"api_key"`
	LogFile           *string `yaml:"log_file"`
	LogLevel          *string `yaml:"log_level"`
}

// loadFile 读取并稀疏合并配置文件。
//
// explicit=false 时文件缺失属正常（默认路径可能尚未创建）；explicit=true 时必须存在，
// 否则返回 ErrConfigNotFound，避免"以为加载了配置其实没加载"（UC-CFG-10）。
func (c *Config) loadFile(path string, explicit bool) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if explicit {
				return fmt.Errorf("%w：%s（来源：--config 或 CODEFREE_CONFIG_FILE）", ErrConfigNotFound, path)
			}
			return nil
		}
		return fmt.Errorf("读取配置文件 %s 失败: %w", path, err)
	}

	var fc fileConfig
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true) // 拼错的键直接报错，而不是静默忽略
	if err := dec.Decode(&fc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil // 空文件等价于未配置
		}
		// yaml.v3 的错误信息自带 "line N"，与文件路径一起给出定位（UC-CFG-09）
		return fmt.Errorf("解析配置文件 %s 失败: %w", path, err)
	}

	base := filepath.Dir(path)
	// str 把"指针值 → Config 字段"：nil（键未出现）跳过、空值跳过、
	// 路径字段做"相对配置文件目录"展开，最后统一走 set 记录来源。
	str := func(field string, v *string) {
		if v == nil {
			return
		}
		val := strings.TrimSpace(*v)
		if val == "" {
			return // 空值视为未设置，保持稀疏语义
		}
		if isPathField(field) && !filepath.IsAbs(val) {
			val = filepath.Join(base, val) // 相对路径相对配置文件所在目录
		}
		c.set(field, SourceFile, val)
	}

	str(FieldListenAddr, fc.ListenAddr)
	str(FieldAuthMode, fc.AuthMode)
	str(FieldDataDir, fc.DataDir)
	str(FieldAuthFile, fc.AuthFile)
	str(FieldLocalAuthFile, fc.LocalAuthFile)
	str(FieldBaseURL, fc.BaseURL)
	str(FieldClientVersion, fc.ClientVersion)
	str(FieldSQLitePath, fc.SQLitePath)
	str(FieldAPIKey, fc.APIKey)
	str(FieldLogFile, fc.LogFile)
	str(FieldLogLevel, fc.LogLevel)

	if fc.ImportLocalAuth != nil {
		c.setBool(FieldImportLocalAuth, SourceFile, *fc.ImportLocalAuth)
	}
	if fc.MaxConcurrent != nil {
		c.MaxConcurrent = *fc.MaxConcurrent
		c.mark(FieldMaxConcurrent, SourceFile)
	}
	if fc.ResponseRetention != nil {
		d, perr := time.ParseDuration(strings.TrimSpace(*fc.ResponseRetention))
		if perr != nil {
			return fmt.Errorf("配置文件 %s：response_retention 需为时长（如 168h）: %w", path, perr)
		}
		c.ResponseRetention = d
		c.mark(FieldResponseRetention, SourceFile)
	}
	return nil
}

// isPathField 标记需要做"相对配置文件目录"展开的字段。
func isPathField(field string) bool {
	switch field {
	case FieldDataDir, FieldAuthFile, FieldSQLitePath, FieldLogFile, FieldLocalAuthFile:
		return true
	}
	return false
}
