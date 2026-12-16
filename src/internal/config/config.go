// Package config 实现网关的四级配置合并与校验。
//
// 优先级（与原版语义一致）：命令行参数 > 环境变量 > 配置文件 > 默认值。
// 配置文件是稀疏合并：只覆盖显式出现的键，其余沿用低优先级来源。
//
// 设计依据：《设计与实现文档》§4.1~§4.4。
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"codefree2api/internal/product"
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
	// DefaultListenPort 是默认监听端口；数值来自 packaging/product.json 生成的
	// internal/product，避免"文档写 7864、代码改 7865"这类漂移。
	DefaultListenPort = product.DefaultPort
	// DefaultBaseURL 是上游默认基址（末尾不带斜杠，拼路径不会出现 //）。
	DefaultBaseURL = "https://www.srdcloud.cn"
	// DefaultMaxConcurrent 是默认上游并发上限。
	DefaultMaxConcurrent = 8
	// defaultRetentionHours 是响应留档默认保留小时数；写成具名常量是为了让
	// "168h" 的来历可读，而不是一个裸数字。
	defaultRetentionHours = 168
	// DefaultRetention 是响应留档默认保留时长。
	DefaultRetention = defaultRetentionHours * time.Hour
	// DefaultLogLevel 是默认日志级别：info（debug 需显式开启，避免默认刷盘）。
	DefaultLogLevel = "info"
	// DefaultImportLocalAuth 与原版一致：原版 -help 里该 bool flag 没有 "(default true)"，
	// 即默认 false（2026-12-10 复验原版 -help）。我们此前误写成 true 并声称"与原版一致"，已改正。
	// 这样"装好就能用"，不需要用户先手工登录。
	DefaultImportLocalAuth = false
)

// DefaultListenAddr 是默认监听地址，只绑回环，避免装好即暴露到局域网。
var DefaultListenAddr = "127.0.0.1:" + strconv.Itoa(DefaultListenPort)

// clientVersionFile 是 client_version 的唯一源文件；go:embed 保证二进制运行时不依赖外部文件。
// Python 侧通过 scripts/layout.py 读取同一文件，禁止再写字面量。
//
//go:embed client_version.txt
var clientVersionFile string

// DefaultClientVersion 是上报给上游的默认客户端版本，决定能力下发。
var DefaultClientVersion = strings.TrimSpace(clientVersionFile)

// 默认文件名与目录名，被配置文件定位、派生路径与兜底数据目录共用。
//
// 提成常量而不是散落字面量：这些名字一旦改动，会同时影响默认配置查找与运行时文件落点，
// 必须只有一处定义。
const (
	// defaultConfigFileName 是默认配置文件基名（数据目录与 exe 同目录都找它）。
	defaultConfigFileName = "config.yaml"
	// defaultAuthFileName 是授权文件默认名，与原版同名，便于用户迁移。
	defaultAuthFileName = "codefree-auth.json"
	// defaultSQLiteFileName 是留档数据库默认名。
	defaultSQLiteFileName = product.ArtifactPrefix + ".db"
	// defaultLogFileName 是网关日志默认名。
	defaultLogFileName = "gateway.log"
	// defaultDataDirName 是兜底用户级数据目录名。
	defaultDataDirName = product.DataDirName
)

// 字段来源标记，用于诊断与测试断言（TC-CFG-03/05）。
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
	// ListenAddr 本地监听地址，形如 127.0.0.1:7864；只接受回环地址，非回环在 Validate 阶段拒绝。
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
	// ClientVersion 上报给上游的客户端版本号，决定能力下发（默认值见 client_version.txt）。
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

// Warnings 返回启动时需要打印的非致命提示（如导入本机登录态的副作用）。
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

// stringFieldSetter 把字符串值写入 Config 的某个字段。
type stringFieldSetter func(*Config, string)

// stringFieldSetters 是字符串字段名到写入器的映射。
//
// 用映射而不是在 set 里堆一个长 switch：字段集合固定且有限，新增字段只改这张表；
// 查不到同样视为"未知字段"（编程错误）；来源标记仍由 set 统一记录，保证"改了值
// 就一定有来源"。不用反射是为了不让 vet/静态检查失效。
var stringFieldSetters = map[string]stringFieldSetter{
	FieldListenAddr:    func(c *Config, v string) { c.ListenAddr = v },
	FieldAuthMode:      func(c *Config, v string) { c.AuthMode = AuthMode(v) },
	FieldDataDir:       func(c *Config, v string) { c.DataDir = v },
	FieldAuthFile:      func(c *Config, v string) { c.AuthFile = v },
	FieldLocalAuthFile: func(c *Config, v string) { c.LocalAuthFile = v },
	FieldAccessToken:   func(c *Config, v string) { c.AccessToken = v },
	FieldUserID:        func(c *Config, v string) { c.UserID = v },
	FieldProjectID:     func(c *Config, v string) { c.ProjectID = v },
	FieldBaseURL:       func(c *Config, v string) { c.BaseURL = v },
	FieldClientVersion: func(c *Config, v string) { c.ClientVersion = v },
	FieldSQLitePath:    func(c *Config, v string) { c.SQLitePath = v },
	FieldAPIKey:        func(c *Config, v string) { c.APIKey = v },
	FieldLogFile:       func(c *Config, v string) { c.LogFile = v },
	FieldLogLevel:      func(c *Config, v string) { c.LogLevel = v },
}

// set 按字段名写入字符串值并记录来源。
//
// 字段名只来自包内常量，因此未知字段属编程错误，直接 panic（而不是返回 error）——
// 用户输入不可能走到这里。赋值与来源标记在同一个函数里成对完成，不会出现"改了值
// 但来源还停留在上一层"。
func (c *Config) set(field, source, value string) {
	setter, ok := stringFieldSetters[field]
	if !ok {
		panic("config: 未知字段 " + field)
	}
	setter(c, value)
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
// 此时数据目录退回 os.UserConfigDir()（与 platform 的用户级路径可能略有差异，见 §4.5）。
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
		return filepath.Join(base, defaultDataDirName), false, nil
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
	deps := resolveLoadDeps(o)

	cfg := defaults()

	// 1) 先解析 flag，仅收集值，不落库（保证优先级顺序）。
	fv, err := parseFlags(o.Args, deps.stderr)
	if err != nil {
		return nil, err
	}

	// 2) 定位配置文件：flag > env > <数据目录>/config.yaml。
	configPath, explicit, err := cfg.resolveConfigPath(fv, deps)
	if err != nil {
		return nil, err
	}

	// 3) 配置文件（稀疏合并）。
	if err := cfg.loadFile(configPath, explicit); err != nil {
		return nil, err
	}

	// 4) 环境变量。
	if err := cfg.applyEnv(deps.getenv); err != nil {
		return nil, err
	}

	// 5) 命令行参数。
	if err := cfg.applyFlags(fv); err != nil {
		return nil, err
	}

	// 6) 数据目录定稿（必要时创建），再补派生路径。
	if err := cfg.resolveDataDir(deps.dataDirOf, deps.ensureDir); err != nil {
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

// loadDeps 是 LoadWith 用到的注入依赖；nil 项在 resolveLoadDeps 里统一换成生产默认实现。
//
// 集中归一化有两个好处：各步骤不必重复判空，同一个依赖也不会被探测两次
// （例如平台数据目录与可执行文件目录在定位配置阶段只需要探测一次）。
type loadDeps struct {
	// getenv 读环境变量，nil 时用 os.Getenv。
	getenv func(string) string
	// dataDirOf 返回平台默认数据目录，nil 时用 fallbackDataDir。
	dataDirOf func() (string, bool, error)
	// ensureDir 创建数据目录，nil 时用 defaultEnsureDir。
	ensureDir func(string) error
	// stderr 接收 flag 包的用法输出，nil 时丢弃。
	stderr io.Writer
	// exeDirOf 返回可执行文件目录，nil 时用 defaultExecutableDir。
	exeDirOf func() (string, error)
}

// resolveLoadDeps 把 Options 里的 nil 注入项补成生产默认实现。
func resolveLoadDeps(o Options) loadDeps {
	deps := loadDeps{
		getenv:    o.Getenv,
		dataDirOf: o.DataDirFunc,
		ensureDir: o.EnsureDirFunc,
		stderr:    o.Stderr,
		exeDirOf:  o.ExecutableDirFunc,
	}
	if deps.getenv == nil {
		deps.getenv = os.Getenv
	}
	if deps.dataDirOf == nil {
		deps.dataDirOf = fallbackDataDir
	}
	if deps.ensureDir == nil {
		deps.ensureDir = defaultEnsureDir
	}
	if deps.stderr == nil {
		deps.stderr = io.Discard
	}
	if deps.exeDirOf == nil {
		deps.exeDirOf = defaultExecutableDir
	}
	return deps
}

// resolveConfigPath 按 flag > env > 数据目录默认位置的优先级定位配置文件。
//
// 返回 explicit=true 表示路径来自用户的显式指定（--config 或 CODEFREE_CONFIG_FILE），
// 此时文件缺失必须报 ErrConfigNotFound 而不是静默跳过（TC-CFG-10）。
// ConfigFile 的来源也在这里记录，避免调用方再猜一次路径从哪来。
func (c *Config) resolveConfigPath(fv *flagValues, deps loadDeps) (string, bool, error) {
	if fv.isSet(flagConfig) {
		c.ConfigFile = fv.config
		c.mark(FieldConfigFile, SourceFlag)
		return fv.config, true, nil
	}
	if v := strings.TrimSpace(deps.getenv(envConfigFile)); v != "" {
		c.ConfigFile = v
		c.mark(FieldConfigFile, SourceEnv)
		return v, true, nil
	}
	path, err := c.defaultConfigPath(fv, deps)
	if err != nil {
		return "", false, err
	}
	c.ConfigFile = path
	c.mark(FieldConfigFile, SourceDefault)
	return path, false, nil
}

// defaultConfigPath 推导默认配置文件位置：<数据目录>/config.yaml，并回退到 exe 同目录。
func (c *Config) defaultConfigPath(fv *flagValues, deps loadDeps) (string, error) {
	base, err := c.configBaseDir(fv, deps)
	if err != nil {
		return "", err
	}
	path := filepath.Join(base, defaultConfigFileName)
	return c.preferExecutableConfig(path, deps), nil
}

// configBaseDir 返回默认配置文件所在的数据目录。
//
// 顺序是 flag > env > 平台默认；平台默认这一步会被记进 DataDir（来源 derived），
// 这样第 6 步 resolveDataDir 不必重复探测，也不会重复追加回退提示。
func (c *Config) configBaseDir(fv *flagValues, deps loadDeps) (string, error) {
	if fv.isSet(flagDataDir) {
		return fv.dataDir, nil
	}
	if v := deps.getenv(envDataDir); v != "" {
		return v, nil
	}
	d, fallback, err := deps.dataDirOf()
	if err != nil {
		return "", err
	}
	c.DataDir = d
	c.mark(FieldDataDir, SourceDerived)
	if fallback {
		c.addDataDirFallbackNote(d)
	}
	return d, nil
}

// preferExecutableConfig 在数据目录没有配置文件时回退到 exe 同目录。
//
// 原版就是在 exe 同目录找 config.yaml（README-Windows.txt 第 9 节）；少了这一步，
// "把 exe 换成本程序"的用户会发现自己的配置被静默忽略。数据目录那份优先，因为
// 它是本程序的标准落点，exe 同目录只是兼容旧部署。
func (c *Config) preferExecutableConfig(path string, deps loadDeps) string {
	if fileExists(path) {
		return path
	}
	exeDir, err := deps.exeDirOf()
	if err != nil || exeDir == "" {
		return path
	}
	alt := filepath.Join(exeDir, defaultConfigFileName)
	if !fileExists(alt) {
		return path
	}
	c.notes = append(c.notes, "配置文件取自可执行文件同目录："+alt)
	return alt
}

// addDataDirFallbackNote 记录"用户级数据目录不可用、回退到 exe 同目录"的提示。
//
// 两条回退路径（定位配置阶段与定稿阶段）共用同一句文案，避免告警措辞漂移；
// 同一目录只会被其中一条走到，因此不会重复追加。
func (c *Config) addDataDirFallbackNote(dir string) {
	c.notes = append(c.notes, "未找到用户级数据目录，回退到可执行文件同目录 data/："+dir)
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
			c.addDataDirFallbackNote(d)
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
		c.AuthFile = filepath.Join(c.DataDir, defaultAuthFileName)
		c.mark(FieldAuthFile, SourceDerived)
	}
	if c.SQLitePath == "" {
		c.SQLitePath = filepath.Join(c.DataDir, defaultSQLiteFileName)
		c.mark(FieldSQLitePath, SourceDerived)
	}
	if c.LogFile == "" {
		c.LogFile = filepath.Join(c.DataDir, defaultLogFileName)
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

// ErrConfigNotFound 表示显式指定的配置文件不存在（TC-CFG-10）。
var ErrConfigNotFound = errors.New("配置文件不存在")
