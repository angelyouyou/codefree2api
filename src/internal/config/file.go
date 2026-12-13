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
// 否则返回 ErrConfigNotFound，避免"以为加载了配置其实没加载"（TC-CFG-10）。
func (c *Config) loadFile(path string, explicit bool) error {
	raw, missing, err := readConfigFile(path, explicit)
	if err != nil {
		return err
	}
	if missing {
		return nil
	}

	fc, err := decodeFileConfig(path, raw)
	if err != nil {
		return err
	}
	if fc == nil {
		return nil // 空文件等价于未配置
	}
	return c.applyFileConfig(path, fc)
}

// readConfigFile 读取配置文件内容，并把"默认路径不存在"与真实读取错误区分开。
//
// 默认路径不存在不是错误（首次启动就应能起来）；显式指定的路径不存在则必须报错，
// 否则用户会以为配置已生效。
func readConfigFile(path string, explicit bool) (raw []byte, missing bool, err error) {
	raw, err = os.ReadFile(path)
	if err == nil {
		return raw, false, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, false, fmt.Errorf("读取配置文件 %s 失败: %w", path, err)
	}
	if !explicit {
		return nil, true, nil
	}
	return nil, false, fmt.Errorf("%w：%s（来源：--config 或 %s）", ErrConfigNotFound, path, envConfigFile)
}

// decodeFileConfig 把 YAML 解码成稀疏视图；空文件返回 (nil, nil)。
//
// KnownFields(true) 让拼错的键直接报错，而不是静默忽略——后者会表现为
// "改了配置却没生效"，排查成本远高于启动时报错。
func decodeFileConfig(path string, raw []byte) (*fileConfig, error) {
	var fc fileConfig
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&fc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		// yaml.v3 的错误信息自带 "line N"，与文件路径一起给出定位（TC-CFG-09）
		return nil, fmt.Errorf("解析配置文件 %s 失败: %w", path, err)
	}
	return &fc, nil
}

// applyFileConfig 把稀疏视图逐项合并进 Config；未出现的键保持低优先级来源不动。
func (c *Config) applyFileConfig(path string, fc *fileConfig) error {
	base := filepath.Dir(path)
	c.setFileString(FieldListenAddr, fc.ListenAddr, base)
	c.setFileString(FieldAuthMode, fc.AuthMode, base)
	c.setFileString(FieldDataDir, fc.DataDir, base)
	c.setFileString(FieldAuthFile, fc.AuthFile, base)
	c.setFileString(FieldLocalAuthFile, fc.LocalAuthFile, base)
	c.setFileString(FieldBaseURL, fc.BaseURL, base)
	c.setFileString(FieldClientVersion, fc.ClientVersion, base)
	c.setFileString(FieldSQLitePath, fc.SQLitePath, base)
	c.setFileString(FieldAPIKey, fc.APIKey, base)
	c.setFileString(FieldLogFile, fc.LogFile, base)
	c.setFileString(FieldLogLevel, fc.LogLevel, base)

	if fc.ImportLocalAuth != nil {
		c.setBool(FieldImportLocalAuth, SourceFile, *fc.ImportLocalAuth)
	}
	if fc.MaxConcurrent != nil {
		c.MaxConcurrent = *fc.MaxConcurrent
		c.mark(FieldMaxConcurrent, SourceFile)
	}
	return c.applyFileRetention(path, fc.ResponseRetention)
}

// setFileString 合并一个字符串字段。
//
// 稀疏语义：指针为 nil（键未出现）跳过；去空白后为空也跳过（空值不等于"显式设空"）。
// 路径字段的相对值相对配置文件所在目录展开，而不是相对进程 CWD——用户把配置放在
// 任意目录时，里面的相对路径应该跟着配置文件走。
func (c *Config) setFileString(field string, v *string, base string) {
	if v == nil {
		return
	}
	val := strings.TrimSpace(*v)
	if val == "" {
		return
	}
	if isPathField(field) && !filepath.IsAbs(val) {
		val = filepath.Join(base, val)
	}
	c.set(field, SourceFile, val)
}

// applyFileRetention 解析并应用配置文件里的 response_retention。
//
// 文件层只接受 Go 时长写法（如 168h），不接受命令行层的"纯小时数"简写：
// YAML 里写 168 很容易被误读成纳秒或天，显式单位更不容易出错。
func (c *Config) applyFileRetention(path string, v *string) error {
	if v == nil {
		return nil
	}
	d, err := time.ParseDuration(strings.TrimSpace(*v))
	if err != nil {
		return fmt.Errorf("配置文件 %s：response_retention 需为时长（如 168h）: %w", path, err)
	}
	c.ResponseRetention = d
	c.mark(FieldResponseRetention, SourceFile)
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
