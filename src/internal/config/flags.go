// flags.go 实现命令行层（优先级最高）：定义 flag、解析、并只应用"用户真的传了"的项。
//
// 关键设计：flag 的默认值与 config 默认值保持一致，但**是否覆盖**由 fs.Visit 判定
// （解析后回填 set 表）。否则未传的 flag 会用自己的默认值盖掉 env/file 的配置，
// 使 UC-CFG-03/05 的优先级语义失效。

package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"time"
)

// flagValues 保存命令行层解析结果，并记录哪些 flag 被显式设置。
//
// 只有"用户真的传了"的 flag 才参与覆盖，否则会盖掉 env/file（UC-CFG-03/05）。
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

func (f *flagValues) isSet(name string) bool { return f.set[name] }

// newFlagSet 定义全部命令行参数。
//
// 抽成独立函数是为了让 -h（WriteUsage）与真正解析共用同一份定义：
// 手写帮助文本必然与参数漂移（本项目已发生过一次：帮助里漏了 -log-file/-api-key）。
func newFlagSet(fv *flagValues, out io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("codefree2api", flag.ContinueOnError)
	fs.SetOutput(out)
	// Usage 置空：错误呈现由调用方决定，避免 flag 包在解析失败时混入一段风格不一致的说明。
	fs.Usage = func() {}

	fs.StringVar(&fv.listenAddr, "listen-addr", DefaultListenAddr, "监听地址")
	fs.StringVar(&fv.authMode, "auth-mode", string(AuthModeAuto), "上游凭据模式：auto|oauth|environment")
	fs.StringVar(&fv.baseURL, "base-url", DefaultBaseURL, "上游基址（必须 https，回环地址除外）")
	fs.StringVar(&fv.clientVersion, "client-version", DefaultClientVersion, "上报给上游的客户端版本")
	fs.StringVar(&fv.config, "config", "", "配置文件路径（默认 <data_dir>/config.yaml）")
	fs.StringVar(&fv.dataDir, "data-dir", "", "数据目录（默认按平台约定）")
	fs.StringVar(&fv.authFile, "auth-file", "", "授权文件路径（默认 <data_dir>/codefree-auth.json）")
	fs.StringVar(&fv.sqlitePath, "sqlite-path", "", "留档数据库路径（默认 <data_dir>/codefree2api.db）")
	fs.StringVar(&fv.logFile, "log-file", "", "日志路径（默认 <data_dir>/gateway.log）")
	fs.StringVar(&fv.logLevel, "log-level", DefaultLogLevel, "日志级别：debug|info|warn|error")
	fs.StringVar(&fv.apiKey, "api-key", "", "网关访问密钥；留空表示不鉴权")
	fs.StringVar(&fv.responseRetention, "response-retention", DefaultRetention.String(), "响应保留时长（如 168h，也可写纯小时数 168）")
	fs.IntVar(&fv.maxConcurrent, "max-concurrent", DefaultMaxConcurrent, "上游并发上限")
	fs.BoolVar(&fv.importLocalAuth, "import-local-auth", DefaultImportLocalAuth, "auto 模式下是否尝试导入本机 codefree-o 登录态")
	// 之所以"收下但不用"：托盘/菜单栏是否存在由构建标签决定，运行时无法切换。
	// 但开机自启命令里写着 -desktop（自解释），若这里不认，登录时就是
	// "flag provided but not defined: -desktop" —— 自启写了却永远起不来。
	fs.BoolVar(&fv.desktop, "desktop", false, "以桌面（托盘/菜单栏）形态启动；GUI 由构建标签决定，本参数仅作显式声明")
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

// applyFlags 逐项覆盖命令行层（优先级最高）；未显式给出的 flag 一律不动。
func (c *Config) applyFlags(fv *flagValues) error {
	if fv.isSet("listen-addr") {
		c.set(FieldListenAddr, SourceFlag, fv.listenAddr)
	}
	if fv.isSet("auth-mode") {
		c.set(FieldAuthMode, SourceFlag, fv.authMode)
	}
	if fv.isSet("base-url") {
		c.set(FieldBaseURL, SourceFlag, fv.baseURL)
	}
	if fv.isSet("client-version") {
		c.set(FieldClientVersion, SourceFlag, fv.clientVersion)
	}
	if fv.isSet("data-dir") {
		c.set(FieldDataDir, SourceFlag, fv.dataDir)
	}
	if fv.isSet("auth-file") {
		c.set(FieldAuthFile, SourceFlag, fv.authFile)
	}
	if fv.isSet("sqlite-path") {
		c.set(FieldSQLitePath, SourceFlag, fv.sqlitePath)
	}
	if fv.isSet("log-file") {
		c.set(FieldLogFile, SourceFlag, fv.logFile)
	}
	if fv.isSet("log-level") {
		c.set(FieldLogLevel, SourceFlag, fv.logLevel)
	}
	if fv.isSet("api-key") {
		c.set(FieldAPIKey, SourceFlag, fv.apiKey)
	}
	if fv.isSet("config") {
		c.ConfigFile = fv.config
		c.mark(FieldConfigFile, SourceFlag)
	}
	if fv.isSet("max-concurrent") {
		c.MaxConcurrent = fv.maxConcurrent
		c.mark(FieldMaxConcurrent, SourceFlag)
	}
	if fv.isSet("import-local-auth") {
		c.setBool(FieldImportLocalAuth, SourceFlag, fv.importLocalAuth)
	}
	if fv.isSet("response-retention") {
		d, err := parseRetention(fv.responseRetention)
		if err != nil {
			return fmt.Errorf("--response-retention=%q 非法: %w", fv.responseRetention, err)
		}
		c.ResponseRetention = d
		c.mark(FieldResponseRetention, SourceFlag)
	}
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
