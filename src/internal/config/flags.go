// flags.go 实现命令行层（优先级最高）：定义 flag、解析、并只应用"用户真的传了"的项。
//
// 关键设计：flag 的默认值与 config 默认值保持一致，但**是否覆盖**由 fs.Visit 判定
// （解析后回填 set 表）。否则未传的 flag 会用自己的默认值盖掉 env/file 的配置，
// 使 TC-CFG-03/05 的优先级语义失效。

package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"time"

	"codefree2api/internal/product"
)

// 命令行参数名常量。
//
// 参数名同时出现在 newFlagSet（定义）与 applyFlags（判断是否显式设置）里，
// 直接写两遍字面量时，改一处漏一处会让某个参数"能解析但永远不生效"。
const (
	flagListenAddr        = "listen-addr"
	flagAuthMode          = "auth-mode"
	flagBaseURL           = "base-url"
	flagClientVersion     = "client-version"
	flagConfig            = "config"
	flagDataDir           = "data-dir"
	flagAuthFile          = "auth-file"
	flagSQLitePath        = "sqlite-path"
	flagLogFile           = "log-file"
	flagLogLevel          = "log-level"
	flagAPIKey            = "api-key"
	flagResponseRetention = "response-retention"
	flagMaxConcurrent     = "max-concurrent"
	flagImportLocalAuth   = "import-local-auth"
	flagDesktop           = "desktop"
)

// flagValues 保存命令行层解析结果，并记录哪些 flag 被显式设置。
//
// 只有"用户真的传了"的 flag 才参与覆盖，否则会盖掉 env/file（TC-CFG-03/05）。
type flagValues struct {
	listenAddr        string
	authMode          string
	dataDir           string
	authFile          string
	baseURL           string
	clientVersion     string
	sqlitePath        string
	responseRetention string
	logFile           string
	logLevel          string
	apiKey            string
	config            string
	maxConcurrent     int
	importLocalAuth   bool
	// desktop 只做"显式声明"用：GUI 由构建标签（-tags desktop）决定，这里收下参数
	// 是为了让开机自启命令（`exe -desktop`）能自解释且不会因"未知参数"直接启动失败。
	desktop bool
	// set 记录"用户显式传了哪些 flag"（由 fs.Visit 回填）——只有这里的项才会覆盖低优先级来源。
	set map[string]bool
}

// isSet 判断用户是否显式传过某个 flag：只有显式传入才允许覆盖文件/环境变量层。
func (f *flagValues) isSet(name string) bool { return f.set[name] }

// newFlagSet 定义全部命令行参数。
//
// 抽成独立函数是为了让 -h（WriteUsage）与真正解析共用同一份定义：
// 手写帮助文本必然与参数漂移（本项目已发生过一次：帮助里漏了 -log-file/-api-key）。
func newFlagSet(fv *flagValues, out io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(product.ArtifactPrefix, flag.ContinueOnError)
	fs.SetOutput(out)
	// Usage 置空：错误呈现由调用方决定，避免 flag 包在解析失败时混入一段风格不一致的说明。
	fs.Usage = func() {}

	fs.StringVar(&fv.listenAddr, flagListenAddr, DefaultListenAddr, "监听地址")
	fs.StringVar(&fv.authMode, flagAuthMode, string(AuthModeAuto), "上游凭据模式：auto|oauth|environment")
	fs.StringVar(&fv.baseURL, flagBaseURL, DefaultBaseURL, "上游基址（必须 https，回环地址除外）")
	fs.StringVar(&fv.clientVersion, flagClientVersion, DefaultClientVersion, "上报给上游的客户端版本")
	fs.StringVar(&fv.config, flagConfig, "", "配置文件路径（默认 <data_dir>/"+defaultConfigFileName+"）")
	fs.StringVar(&fv.dataDir, flagDataDir, "", "数据目录（默认按平台约定）")
	fs.StringVar(&fv.authFile, flagAuthFile, "", "授权文件路径（默认 <data_dir>/"+defaultAuthFileName+"）")
	fs.StringVar(&fv.sqlitePath, flagSQLitePath, "", "留档数据库路径（默认 <data_dir>/"+defaultSQLiteFileName+"）")
	fs.StringVar(&fv.logFile, flagLogFile, "", "日志路径（默认 <data_dir>/"+defaultLogFileName+"）")
	fs.StringVar(&fv.logLevel, flagLogLevel, DefaultLogLevel, "日志级别：debug|info|warn|error")
	fs.StringVar(&fv.apiKey, flagAPIKey, "", "网关访问密钥；留空表示不鉴权")
	fs.StringVar(&fv.responseRetention, flagResponseRetention, DefaultRetention.String(), "响应保留时长（如 168h，也可写纯小时数 168）")
	fs.IntVar(&fv.maxConcurrent, flagMaxConcurrent, DefaultMaxConcurrent, "上游并发上限")
	fs.BoolVar(&fv.importLocalAuth, flagImportLocalAuth, DefaultImportLocalAuth, "auto 模式下是否尝试导入本机 codefree-o 登录态")
	// 之所以"收下但不用"：托盘/菜单栏是否存在由构建标签决定，运行时无法切换。
	// 但开机自启命令里写着 -desktop（自解释），若这里不认，登录时就是
	// "flag provided but not defined: -desktop" —— 自启写了却永远起不来。
	fs.BoolVar(&fv.desktop, flagDesktop, false, "以桌面（托盘/菜单栏）形态启动；GUI 由构建标签决定，本参数仅作显式声明")
	return fs
}

// parseFlags 解析命令行；错误由调用方决定如何呈现（-h 返回 flag.ErrHelp）。
func parseFlags(args []string, out io.Writer) (*flagValues, error) {
	fv := &flagValues{set: make(map[string]bool, 12)}
	fs := newFlagSet(fv, out)
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	fs.Visit(func(f *flag.Flag) { fv.set[f.Name] = true })
	return fv, nil
}

// WriteUsage 输出参数说明，供 -h 使用。
//
// 直接复用 newFlagSet + PrintDefaults：新增参数只要改一处，帮助必然同步。
// （本项目曾出现手写帮助漏掉 -log-file/-api-key 的事故，故改为生成式。）
func WriteUsage(w io.Writer) {
	fv := &flagValues{set: map[string]bool{}}
	fs := newFlagSet(fv, io.Discard)
	fs.SetOutput(w)
	fmt.Fprintln(w, "选项（优先级：命令行 > 环境变量 > 配置文件 > 默认值）：")
	fs.PrintDefaults()
	fmt.Fprintln(w, "  -h, --help\n    \t显示本帮助")
	fmt.Fprintln(w, "  -version, -v\n    \t显示版本")
}

// flagStringBinding 描述一个字符串型 flag 与目标配置字段的绑定。
type flagStringBinding struct {
	// flag 是命令行参数名。
	flag string
	// field 是目标配置字段名，传给 set 以记录来源。
	field string
	// value 从解析结果里取出该 flag 的字符串值。
	value func(*flagValues) string
}

// stringFlagBindings 覆盖所有"值即字符串"的命令行参数。
//
// 把"名字、字段、取值"集中成一张表，applyFlags 只做遍历：新增参数时不必再复制
// 一段 if isSet + set，也不会漏记来源。config/max-concurrent/import-local-auth/
// response-retention 有额外副作用或类型转换，仍单独处理。
var stringFlagBindings = []flagStringBinding{
	{flagListenAddr, FieldListenAddr, func(fv *flagValues) string { return fv.listenAddr }},
	{flagAuthMode, FieldAuthMode, func(fv *flagValues) string { return fv.authMode }},
	{flagBaseURL, FieldBaseURL, func(fv *flagValues) string { return fv.baseURL }},
	{flagClientVersion, FieldClientVersion, func(fv *flagValues) string { return fv.clientVersion }},
	{flagDataDir, FieldDataDir, func(fv *flagValues) string { return fv.dataDir }},
	{flagAuthFile, FieldAuthFile, func(fv *flagValues) string { return fv.authFile }},
	{flagSQLitePath, FieldSQLitePath, func(fv *flagValues) string { return fv.sqlitePath }},
	{flagLogFile, FieldLogFile, func(fv *flagValues) string { return fv.logFile }},
	{flagLogLevel, FieldLogLevel, func(fv *flagValues) string { return fv.logLevel }},
	{flagAPIKey, FieldAPIKey, func(fv *flagValues) string { return fv.apiKey }},
}

// applyFlags 逐项覆盖命令行层（优先级最高）；未显式给出的 flag 一律不动。
//
// 字符串字段走 stringFlagBindings；其余字段要么有额外解析（时长），要么不是字符串
// （并发数、布尔），要么有副作用（config 决定配置文件路径），单独处理更清楚。
func (c *Config) applyFlags(fv *flagValues) error {
	for _, binding := range stringFlagBindings {
		if fv.isSet(binding.flag) {
			c.set(binding.field, SourceFlag, binding.value(fv))
		}
	}
	if fv.isSet(flagConfig) {
		c.ConfigFile = fv.config
		c.mark(FieldConfigFile, SourceFlag)
	}
	if fv.isSet(flagMaxConcurrent) {
		c.MaxConcurrent = fv.maxConcurrent
		c.mark(FieldMaxConcurrent, SourceFlag)
	}
	if fv.isSet(flagImportLocalAuth) {
		c.setBool(FieldImportLocalAuth, SourceFlag, fv.importLocalAuth)
	}
	if !fv.isSet(flagResponseRetention) {
		return nil
	}
	d, err := parseRetention(fv.responseRetention)
	if err != nil {
		return fmt.Errorf("--response-retention=%q 非法: %w", fv.responseRetention, err)
	}
	c.ResponseRetention = d
	c.mark(FieldResponseRetention, SourceFlag)
	return nil
}

// parseRetention 支持 Go 时长与纯小时数两种写法，兼容习惯差异。
func parseRetention(raw string) (time.Duration, error) {
	s := raw
	if n, err := strconv.Atoi(s); err == nil {
		return time.Duration(n) * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, errors.New("需为时长写法（如 168h / 72h30m）或整数小时数")
	}
	return d, nil
}
