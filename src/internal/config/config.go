// Package config 实现网关的四级配置合并与校验。
//
// 优先级（与原版语义一致）：命令行参数 > 环境变量 > 配置文件 > 默认值。
// 配置文件是稀疏合并：只覆盖显式出现的键，其余沿用低优先级来源。
//
// 设计依据：《设计与实现文档》§4.1~§4.4。
package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// AuthMode 是上游凭据来源的选择。
type AuthMode string

const (
	// AuthModeAuto 优先导入本机 codefree-o 登录态，失败降级 oauth。
	AuthModeAuto AuthMode = "auto"
	// AuthModeOAuth 只走网页授权。
	AuthModeOAuth AuthMode = "oauth"
	// AuthModeEnvironment 只读环境变量凭据。
	AuthModeEnvironment AuthMode = "environment"
)

// 默认值（§4.2）。
const (
	DefaultListenAddr    = "127.0.0.1:7864"
	DefaultBaseURL       = "https://www.srdcloud.cn"
	DefaultClientVersion = "1.9.0"
	DefaultMaxConcurrent = 8
	DefaultRetention     = 168 * time.Hour
	// DefaultLogLevel 是默认日志级别：info（debug 需显式开启，避免默认刷盘）。
	DefaultLogLevel = "info"
	// DefaultImportLocalAuth 与原版一致：原版 -help 里该 bool flag 没有 "(default true)"，
	// 即默认 false（2026-12-10 复验原版 -help）。我们此前误写成 true 并声称"与原版一致"，已改正。
	// 这样"装好就能用"，不需要用户先手工登录。
	DefaultImportLocalAuth = false
)

// 字段来源标记，用于诊断与测试断言（UC-CFG-03/05）。
const (
	SourceDefault = "default"
	SourceFile    = "file"
	SourceEnv     = "env"
	SourceFlag    = "flag"
	SourceDerived = "derived"
)

// 字段名常量，供 Source(field) 查询。
const (
	FieldListenAddr        = "listen_addr"
	FieldAuthMode          = "auth_mode"
	FieldDataDir           = "data_dir"
	FieldAuthFile          = "auth_file"
	FieldImportLocalAuth   = "import_local_auth"
	FieldLocalAuthFile     = "local_auth_file"
	FieldAccessToken       = "access_token"
	FieldUserID            = "user_id"
	FieldProjectID         = "project_id"
	FieldBaseURL           = "base_url"
	FieldClientVersion     = "client_version"
	FieldSQLitePath        = "sqlite_path"
	FieldResponseRetention = "response_retention"
	FieldMaxConcurrent     = "max_concurrent"
	FieldAPIKey            = "api_key"
	FieldConfigFile        = "config"
	FieldLogFile           = "log_file"
	FieldLogLevel          = "log_level"
)

// Config 是合并并校验后的运行配置。
//
// 字段顺序与 §4.2 的配置表一致。零值并不表示"未设置"：默认值由 defaults() 一次性铺好，
// 各层只覆盖显式出现的字段。调用方应把它当只读结果使用；需要新配置时重新 Load，
// 不要手工构造（否则 sources/warnings 会缺失，诊断信息对不上）。
type Config struct {
	// ListenAddr 本地监听地址，形如 127.0.0.1:7864；非回环且无 APIKey 时启动告警。
	ListenAddr string
	// AuthMode 上游凭据来源：auto（默认，先导入本机登录态）/ oauth / environment。
	AuthMode AuthMode
	// DataDir 数据目录，auth 文件、SQLite、日志的默认落点；加载时已确保存在（0700）。
	DataDir string
	// AuthFile 授权文件路径，默认 <data_dir>/codefree-auth.json；两平台同一格式。
	AuthFile string
	// ImportLocalAuth 是否在 auto 模式下尝试导入本机 codefree-o 登录态（默认 false，与原版一致）。
	ImportLocalAuth bool
	// LocalAuthFile 显式指定的 codefree-o 登录态文件；空表示按平台默认位置探测。
	LocalAuthFile string
	// AccessToken 上游访问令牌。只来自环境变量或授权文件，刻意不允许写进 YAML。
	AccessToken string
	// UserID 上游用户 ID，签名与请求体需要；environment 模式必填。
	UserID string
	// ProjectID 上游项目 ID，可空（仅部分上游接口需要携带）。
	ProjectID string
	// BaseURL 上游基址，默认 https://www.srdcloud.cn；已去掉末尾斜杠避免拼出 //。
	BaseURL string
	// ClientVersion 上报给上游的客户端版本号，决定能力下发（默认 1.9.0）。
	ClientVersion string
	// SQLitePath 留档数据库路径，默认 <data_dir>/codefree2api.db。
	SQLitePath string
	// ResponseRetention 响应留档保留时长，默认 168h；过期由清理任务删除。
	ResponseRetention time.Duration
	// MaxConcurrent 上游并发上限，默认 8；超出后排队等待，不直接拒绝。
	MaxConcurrent int
	// APIKey 网关自身访问密钥；非空则 /v1 与控制台要求鉴权（gateway_auth_required=true）。
	APIKey string
	// ConfigFile 实际使用的配置文件路径（可能并不存在）；用于日志与诊断展示。
	ConfigFile string
	// LogFile 日志文件路径，默认 <data_dir>/gateway.log。
	LogFile string
	// LogLevel 是最低日志级别：debug/info/warn/error，默认 info。
	LogLevel string

	// sources 记录每个字段最终取自哪一层，供 Source(field) 查询与测试断言。
	sources map[string]string
	// notes 是加载期的非致命提示（如数据目录回退），Validate 时并入 warnings。
	notes []string
	// warnings 是校验阶段的告警，只打印不阻断启动。
	warnings []string
}

// Source 返回某字段最终取自哪一层（default/file/env/flag/derived）。
func (c *Config) Source(field string) string { return c.sources[field] }

// Warnings 返回需要启动时打印的非致命提示（如无鉴权暴露）。
// Warnings 返回启动时需要人注意的告警。
func (c *Config) Warnings() []string { return c.warnings }

// AuthModeNote 返回"授权模式"这一行的补充说明；没有补充说明时返回空串。
//
// 为什么需要这句话：`auto` 的语义是**先导入本机 codefree-o 登录态，失败再走 oauth**
// （`import_local_auth` 控制是否真的去读 `codefree.json`，R-04）。两种形态都必须说清楚，
// 否则用户对"为什么还要登录"只能猜：打开时说明会导入、失败才降级；关着时说明不会碰
// codefree-o 的文件。这句话同时出现在启动横幅与结构化日志里。
func (c *Config) AuthModeNote() string {
	if c.AuthMode != AuthModeAuto {
		return ""
	}
	if c.ImportLocalAuth {
		return "优先导入本机 codefree-o 登录态，导入失败降级 oauth" +
			"（导入会接管它那份刷新令牌，codefree-o 之后需重新登录）"
	}
	return "不会读取本机 codefree-o 登录态（import_local_auth=false），首次需在控制台完成一次登录"
}

// GatewayAuthRequired 对应 /healthz 的 gateway_auth_required 字段（§6.1）。
func (c *Config) GatewayAuthRequired() bool { return c.APIKey != "" }

// mark 记录某字段最终来源；sources 懒初始化（首层覆盖时才需要）。
func (c *Config) mark(field, source string) {
	if c.sources == nil {
		c.sources = make(map[string]string, 20)
	}
	c.sources[field] = source
}

// set 按字段名写入字符串值并记录来源。
//
// 这里用字符串键 + switch 而不是反射，原因有三：① 字段集合固定且有限，switch 更直观；
// ② 来源标记与赋值必须成对出现，集中在一处可以保证"改了值就一定有来源"，不会漏记；
// ③ 反射会让 vet/静态检查失效。字段名只来自包内常量，因此未知字段属编程错误，
// 直接 panic（而不是返回 error）——用户输入不可能走到这里。
func (c *Config) set(field, source, value string) {
	switch field {
	case FieldListenAddr:
		c.ListenAddr = value
	case FieldAuthMode:
		c.AuthMode = AuthMode(value)
	case FieldDataDir:
		c.DataDir = value
	case FieldAuthFile:
		c.AuthFile = value
	case FieldLocalAuthFile:
		c.LocalAuthFile = value
	case FieldAccessToken:
		c.AccessToken = value
	case FieldUserID:
		c.UserID = value
	case FieldProjectID:
		c.ProjectID = value
	case FieldBaseURL:
		c.BaseURL = value
	case FieldClientVersion:
		c.ClientVersion = value
	case FieldSQLitePath:
		c.SQLitePath = value
	case FieldAPIKey:
		c.APIKey = value
	case FieldLogFile:
		c.LogFile = value
	case FieldLogLevel:
		c.LogLevel = value
	default:
		panic("config: 未知字段 " + field)
	}
	c.mark(field, source)
}

// setBool 是 set 的布尔版本；目前只有 import_local_auth 一个布尔字段，
// 故用白名单断言而非再写一个 switch。传错字段同样是编程错误 → panic。
func (c *Config) setBool(field, source string, value bool) {
	if field != FieldImportLocalAuth {
		panic("config: 非布尔字段 " + field)
	}
	c.ImportLocalAuth = value
	c.mark(field, source)
}

// defaults 返回只含默认值的配置（不含数据目录推导与校验）。
func defaults() *Config {
	cfg := &Config{
		ListenAddr:        DefaultListenAddr,
		AuthMode:          AuthModeAuto,
		ImportLocalAuth:   false,
		LogLevel:          DefaultLogLevel,
		BaseURL:           DefaultBaseURL,
		ClientVersion:     DefaultClientVersion,
		ResponseRetention: DefaultRetention,
		MaxConcurrent:     DefaultMaxConcurrent,
	}
	for _, f := range []string{
		FieldListenAddr, FieldAuthMode, FieldImportLocalAuth, FieldBaseURL,
		FieldClientVersion, FieldResponseRetention, FieldMaxConcurrent,
		FieldDataDir, FieldAuthFile, FieldLocalAuthFile, FieldAccessToken,
		FieldUserID, FieldProjectID, FieldSQLitePath, FieldAPIKey,
		FieldConfigFile, FieldLogFile, FieldLogLevel,
	} {
		cfg.mark(f, SourceDefault)
	}
	return cfg
}

// Options 控制加载行为，便于测试注入。
//
// 注意分层约束（ADR-0004 + §14.2）：config 属核心包，**不得 import internal/platform**。
// 平台相关能力（数据目录、私有权限）由 cmd/server 注入，CI 有守卫检查这条边界。
type Options struct {
	// Args 是命令行参数（不含程序名）。
	Args []string
	// Getenv 读环境变量；nil 表示 os.Getenv。
	Getenv func(string) string
	// DataDirFunc 返回平台默认数据目录；nil 表示内置兜底（用户配置目录）。
	DataDirFunc func() (dir string, fallback bool, err error)
	// EnsureDirFunc 创建数据目录；nil 表示 os.MkdirAll(dir, 0700)。
	EnsureDirFunc func(dir string) error
	// Stderr 接收 flag 包的用法输出；nil 表示丢弃。
	Stderr io.Writer
	// ExecutableDirFunc 返回可执行文件目录，用于"配置文件回退到 exe 同目录"。
	// nil 表示用 os.Executable 自行推导。
	ExecutableDirFunc func() (string, error)
}

// Load 用进程真实参数与环境变量加载配置（等价于 LoadWith 的零注入形式）。
//
// cmd/server 走 LoadWith 注入 platform 能力；本函数保留给脚本、测试与工具使用，
// 此时数据目录退回 os.UserConfigDir()（Linux 上与 platform 的 XDG 路径略有差异，见 §4.5）。
func Load(args []string) (*Config, error) {
	return LoadWith(Options{Args: args, Getenv: os.Getenv})
}

// fileExists 判断路径是否是一个存在的普通文件。
func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// defaultExecutableDir 返回可执行文件所在目录（解析软链）。
func defaultExecutableDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, lerr := filepath.EvalSymlinks(exe); lerr == nil {
		exe = resolved
	}
	return filepath.Dir(exe), nil
}

// fallbackDataDir 是 config 包内的最小兜底实现（不 import platform）。
//
// 生产路径由 cmd/server 传入 platform.DataDir（含 macOS Application Support、
// Windows %APPDATA%、回退 exe 同目录 data/）；这里只保证单独调用 Load 也可用。
func fallbackDataDir() (string, bool, error) {
	if base, err := os.UserConfigDir(); err == nil && base != "" {
		return filepath.Join(base, "codefree2api"), false, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", false, errors.New("无法确定数据目录：既无用户配置目录，也无法定位可执行文件")
	}
	return filepath.Join(filepath.Dir(exe), "data"), true, nil
}

// defaultEnsureDir 的注入兜底：只创建目录并设 0700。
//
// 生产中由 cmd/server 传入 platform.EnsureDir（内部同样 0700，但会带平台差异处理，
// 例如 Windows 上还需要收紧 ACL 的后续步骤）。
func defaultEnsureDir(dir string) error { return os.MkdirAll(dir, 0o700) }

// LoadWith 按 Options 加载配置。
//
// 数据目录的解析顺序独立于配置文件：先由 flag/env/平台默认定位数据目录，
// 再读取 <data_dir>/config.yaml；配置文件里的 data_dir 只影响派生路径
// （auth_file/sqlite_path/log_file），不会反向改变配置文件的查找位置，
// 避免"配置在 A 目录、数据在 B 目录"的循环依赖。
func LoadWith(o Options) (*Config, error) {
	getenv := o.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	dataDirOf := o.DataDirFunc
	if dataDirOf == nil {
		dataDirOf = fallbackDataDir
	}
	ensureDir := o.EnsureDirFunc
	if ensureDir == nil {
		ensureDir = defaultEnsureDir
	}
	stderr := o.Stderr
	if stderr == nil {
		stderr = io.Discard
	}

	cfg := defaults()

	// 1) 先解析 flag，仅收集值，不落库（保证优先级顺序）。
	fv, err := parseFlags(o.Args, stderr)
	if err != nil {
		return nil, err
	}

	// 2) 定位配置文件：flag > env > <数据目录>/config.yaml。
	configPath, explicit := "", false
	if fv.isSet("config") {
		configPath, explicit = fv.config, true
	} else if v := strings.TrimSpace(getenv("CODEFREE_CONFIG_FILE")); v != "" {
		configPath, explicit = v, true
	} else {
		base := ""
		switch {
		case fv.isSet("data-dir"):
			base = fv.dataDir
		case getenv("CODEFREE2API_DATA_DIR") != "":
			base = getenv("CODEFREE2API_DATA_DIR")
		default:
			d, fallback, derr := dataDirOf()
			if derr != nil {
				return nil, derr
			}
			base = d
			// 记下平台默认数据目录，避免第 6 步重复探测与重复告警。
			cfg.DataDir = d
			cfg.mark(FieldDataDir, SourceDerived)
			if fallback {
				cfg.notes = append(cfg.notes, "未找到用户级数据目录，回退到可执行文件同目录 data/："+d)
			}
		}
		configPath = filepath.Join(base, "config.yaml")
		// 回退：数据目录里没有 config.yaml 时，再看可执行文件同目录。
		// 原版就是在 exe 同目录找 config.yaml（README-Windows.txt 第 9 节），
		// 少了这一步，"把 exe 换成本程序"的用户会发现自己的配置被静默忽略。
		if !fileExists(configPath) {
			exeDirOf := o.ExecutableDirFunc
			if exeDirOf == nil {
				exeDirOf = defaultExecutableDir
			}
			if exeDir, eerr := exeDirOf(); eerr == nil && exeDir != "" {
				alt := filepath.Join(exeDir, "config.yaml")
				if fileExists(alt) {
					configPath = alt
					cfg.notes = append(cfg.notes, "配置文件取自可执行文件同目录："+alt)
				}
			}
		}
	}
	cfg.ConfigFile = configPath
	cfg.mark(FieldConfigFile, SourceDefault)
	if fv.isSet("config") {
		cfg.mark(FieldConfigFile, SourceFlag)
	} else if strings.TrimSpace(getenv("CODEFREE_CONFIG_FILE")) != "" {
		cfg.mark(FieldConfigFile, SourceEnv)
	}

	// 3) 配置文件（稀疏合并）。
	if err := cfg.loadFile(configPath, explicit); err != nil {
		return nil, err
	}

	// 4) 环境变量。
	if err := cfg.applyEnv(getenv); err != nil {
		return nil, err
	}

	// 5) 命令行参数。
	if err := cfg.applyFlags(fv); err != nil {
		return nil, err
	}

	// 6) 数据目录定稿（必要时创建），再补派生路径。
	if err := cfg.resolveDataDir(dataDirOf, ensureDir); err != nil {
		return nil, err
	}
	cfg.derivePaths()

	// 7) 规范化 + 校验（含告警收集）。
	cfg.normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// resolveDataDir 确定最终数据目录并确保其存在。
//
// 只有"前面几层都没给 data_dir"时才调 dataDirOf()；第 2 步已经探测过的情况会
// 直接有值，因此不会重复探测、也不会重复追加回退提示（notes 只增不减）。
// 顺序上"先定目录再算派生路径"，保证 auth_file/sqlite_path/log_file 落在最终目录下。
func (c *Config) resolveDataDir(dataDirOf func() (string, bool, error), ensureDir func(string) error) error {
	if c.DataDir == "" {
		d, fb, err := dataDirOf()
		if err != nil {
			return err
		}
		c.DataDir = d
		c.mark(FieldDataDir, SourceDerived)
		if fb {
			c.notes = append(c.notes, "未找到用户级数据目录，回退到可执行文件同目录 data/："+d)
		}
	}
	c.DataDir = filepath.Clean(c.DataDir)
	if err := ensureDir(c.DataDir); err != nil {
		return fmt.Errorf("创建数据目录 %s 失败: %w", c.DataDir, err)
	}
	return nil
}

// derivePaths 在数据目录确定后补齐未显式设置的默认路径。
//
// 三个默认文件名对应 §4.2：授权文件与原版同名（便于迁移），SQLite 与日志用本项目名。
// 只填空值，用户显式给的路径一律不动。
func (c *Config) derivePaths() {
	if c.AuthFile == "" {
		c.AuthFile = filepath.Join(c.DataDir, "codefree-auth.json")
		c.mark(FieldAuthFile, SourceDerived)
	}
	if c.SQLitePath == "" {
		c.SQLitePath = filepath.Join(c.DataDir, "codefree2api.db")
		c.mark(FieldSQLitePath, SourceDerived)
	}
	if c.LogFile == "" {
		c.LogFile = filepath.Join(c.DataDir, "gateway.log")
		c.mark(FieldLogFile, SourceDerived)
	}
}

// normalize 做与校验无关的纯规范化（不改语义，只消除书写差异）。
//
// 去空白：允许 `LISTEN_ADDR=" 127.0.0.1:7864 "` 这类从 shell 复制来的值。
// BaseURL 去掉末尾 "/"：上游路径以 "/api/..." 拼接，否则会拼出 "//api/..."（部分
// 网关/CDN 会把双斜杠当不同路径，导致 404）。
// auth_mode 统一小写：YAML/env/flag 里写 Auto 也应按 auto 处理。
func (c *Config) normalize() {
	c.ListenAddr = strings.TrimSpace(c.ListenAddr)
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	c.ClientVersion = strings.TrimSpace(c.ClientVersion)
	c.AuthMode = AuthMode(strings.ToLower(strings.TrimSpace(string(c.AuthMode))))
}

// ErrConfigNotFound 表示显式指定的配置文件不存在（UC-CFG-10）。
var ErrConfigNotFound = errors.New("配置文件不存在")
