// config_test.go 覆盖配置的四级合并、稀疏语义与校验规则（TC-CFG-01~10 逐条对应）。
//
// 测试全部走 LoadWith 注入（env / 数据目录 / 创建函数），不读写真实 %APPDATA%，
// 因此可在 CI 的三平台上无副作用地重复运行。

package config

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// harness 用可注入的 env 与平台数据目录跑 LoadWith，避免污染真实环境。
type harness struct {
	t        *testing.T
	dataRoot string
	env      map[string]string
}

// newHarness 构造隔离的配置测试环境（临时目录 + 受控环境变量）。
func newHarness(t *testing.T, env map[string]string) *harness {
	t.Helper()
	if env == nil {
		env = map[string]string{}
	}
	return &harness{t: t, dataRoot: filepath.Join(t.TempDir(), "appdata"), env: env}
}

// load 以给定的命令行参数加载配置。
func (h *harness) load(args ...string) (*Config, error) {
	h.t.Helper()
	return LoadWith(Options{
		Args:        args,
		Getenv:      func(k string) string { return h.env[k] },
		DataDirFunc: func() (string, bool, error) { return h.dataRoot, false, nil },
	})
}

// mustLoad 与 load 相同，但要求必须成功。
func (h *harness) mustLoad(args ...string) *Config {
	h.t.Helper()
	cfg, err := h.load(args...)
	if err != nil {
		h.t.Fatalf("加载配置失败: %v（args=%v env=%v）", err, args, h.env)
	}
	return cfg
}

// writeConfig 在目录内写文件，返回绝对路径。
func writeConfig(t *testing.T, dir, name, content string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写配置文件失败: %v", err)
	}
	return path
}

// mustContain 断言错误/日志包含子串，失败时带上“检查的是什么”。
func mustContain(t *testing.T, got, sub, what string) {
	t.Helper()
	if !strings.Contains(got, sub) {
		t.Fatalf("%s: 期望包含 %q，实际 %q", what, sub, got)
	}
}

// TC-CFG-01：无任何配置启动 → 默认值 + 数据目录自动创建。
func TestLoadDefaults_TC_CFG_01(t *testing.T) {
	t.Run("标量默认值与派生路径", testLoadDefaultsValues)
	t.Run("数据目录创建与回环告警", testLoadDefaultsSideEffects)
}

// testLoadDefaultsValues 验证所有标量默认值与四个派生路径都落在注入的数据目录下。
func testLoadDefaultsValues(t *testing.T) {
	t.Helper()
	h := newHarness(t, nil)
	cfg := h.mustLoad()

	defaults := []struct {
		name string
		got  any
		want any
	}{
		{"listen_addr 默认值", cfg.ListenAddr, "127.0.0.1:7864"},
		{"auth_mode 默认值", cfg.AuthMode, AuthModeAuto},
		{"import_local_auth 默认值", cfg.ImportLocalAuth, false},
		{"base_url 默认值", cfg.BaseURL, "https://www.srdcloud.cn"},
		{"client_version 默认值", cfg.ClientVersion, DefaultClientVersion},
		{"max_concurrent 默认值", cfg.MaxConcurrent, 8},
		{"response_retention 默认值", cfg.ResponseRetention, 168 * time.Hour},
	}
	for _, c := range defaults {
		assertEqual(t, c.name, c.got, c.want)
	}
	// 与原版 -help 的 flag 默认值一致：未设置 api_key 时不要求网关鉴权。
	assertEqual(t, "未设置 api_key 时 gateway_auth_required", cfg.GatewayAuthRequired(), false)

	derived := []struct {
		name string
		got  string
		want string
	}{
		{"auth_file 派生", cfg.AuthFile, filepath.Join(h.dataRoot, "codefree-auth.json")},
		{"sqlite_path 派生", cfg.SQLitePath, filepath.Join(h.dataRoot, "codefree2api.db")},
		{"log_file 派生", cfg.LogFile, filepath.Join(h.dataRoot, "gateway.log")},
		{"config 默认路径", cfg.ConfigFile, filepath.Join(h.dataRoot, "config.yaml")},
	}
	for _, c := range derived {
		assertEqual(t, c.name, c.got, c.want)
	}
	assertEqual(t, "listen_addr 来源", cfg.Source(FieldListenAddr), SourceDefault)
}

// TestDefaultClientVersionEmbeddedFromSourceFile 守住 client_version 的单源：
// 默认值必须来自包内 go:embed 的 client_version.txt，而不是另一处代码字面量。
func TestDefaultClientVersionEmbeddedFromSourceFile(t *testing.T) {
	raw, err := os.ReadFile("client_version.txt")
	if err != nil {
		t.Fatalf("读不到 client_version.txt：%v", err)
	}
	want := strings.TrimSpace(string(raw))
	if want == "" {
		t.Fatal("client_version.txt 为空")
	}
	if got := strings.TrimSpace(clientVersionFile); got != want {
		t.Fatalf("嵌入的客户端版本 = %q，源文件 = %q", got, want)
	}
	if DefaultClientVersion != want {
		t.Fatalf("DefaultClientVersion = %q，源文件 = %q", DefaultClientVersion, want)
	}
}

// testLoadDefaultsSideEffects 验证数据目录已被创建（§4.3），且回环监听不产生暴露告警。
func testLoadDefaultsSideEffects(t *testing.T) {
	t.Helper()
	h := newHarness(t, nil)
	cfg := h.mustLoad()

	// 数据目录必须已被创建（§4.3）
	if st, err := os.Stat(h.dataRoot); err != nil || !st.IsDir() {
		t.Fatalf("数据目录未创建: %v", err)
	}
	// 回环监听 + 无密钥 → 不应有暴露告警
	assertNoWarning(t, cfg.Warnings(), "无鉴权暴露", "回环监听不应告警")
}

// TC-CFG-02：非回环监听 → 生效并告警"无鉴权暴露"。
func TestNonLoopbackWarning_TC_CFG_02(t *testing.T) {
	h := newHarness(t, nil)
	cfg := h.mustLoad("--listen-addr", "0.0.0.0:8080")
	if cfg.ListenAddr != "0.0.0.0:8080" {
		t.Fatalf("listen_addr 未生效: %q", cfg.ListenAddr)
	}
	var found bool
	for _, w := range cfg.Warnings() {
		if strings.Contains(w, "无鉴权暴露") {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺少无鉴权暴露告警，实际告警: %v", cfg.Warnings())
	}

	// 设了 api_key 就不该再提示"无鉴权"
	cfg2 := h.mustLoad("--listen-addr", "0.0.0.0:8080", "--api-key", "secret-key")
	for _, w := range cfg2.Warnings() {
		if strings.Contains(w, "无鉴权暴露") {
			t.Fatalf("已配置 api_key 仍告警: %s", w)
		}
	}
	if !cfg2.GatewayAuthRequired() {
		t.Fatal("配置 api_key 后 gateway_auth_required 应为 true")
	}
}

// TC-CFG-03：flag 与 env 同名冲突 → flag 胜出。
func TestFlagBeatsEnv_TC_CFG_03(t *testing.T) {
	h := newHarness(t, map[string]string{"LISTEN_ADDR": "127.0.0.1:1111"})
	cfg := h.mustLoad("--listen-addr", "127.0.0.1:2222")
	if cfg.ListenAddr != "127.0.0.1:2222" {
		t.Fatalf("flag 未胜出: %q", cfg.ListenAddr)
	}
	if cfg.Source(FieldListenAddr) != SourceFlag {
		t.Fatalf("来源应为 flag，实际 %q", cfg.Source(FieldListenAddr))
	}
}

// TC-CFG-04：仅 config.yaml 设置 listen_addr → yaml 生效。
func TestFileOnly_TC_CFG_04(t *testing.T) {
	h := newHarness(t, nil)
	path := writeConfig(t, h.dataRoot, "config.yaml", "listen_addr: 127.0.0.1:7865\n")
	cfg := h.mustLoad("--config", path)
	if cfg.ListenAddr != "127.0.0.1:7865" {
		t.Fatalf("yaml 未生效: %q", cfg.ListenAddr)
	}
	if cfg.Source(FieldListenAddr) != SourceFile {
		t.Fatalf("来源应为 file，实际 %q", cfg.Source(FieldListenAddr))
	}
}

// TC-CFG-05：yaml 与 env 同名 → env 胜出。
func TestEnvBeatsFile_TC_CFG_05(t *testing.T) {
	h := newHarness(t, map[string]string{"LISTEN_ADDR": "127.0.0.1:7866"})
	path := writeConfig(t, h.dataRoot, "config.yaml", "listen_addr: 127.0.0.1:7865\n")
	cfg := h.mustLoad("--config", path)
	if cfg.ListenAddr != "127.0.0.1:7866" {
		t.Fatalf("env 未胜出: %q", cfg.ListenAddr)
	}
	if cfg.Source(FieldListenAddr) != SourceEnv {
		t.Fatalf("来源应为 env，实际 %q", cfg.Source(FieldListenAddr))
	}
}

// TC-CFG-06：稀疏合并 —— 只写 auth_mode，其他仍为默认。
func TestSparseMerge_TC_CFG_06(t *testing.T) {
	h := newHarness(t, nil)
	path := writeConfig(t, h.dataRoot, "config.yaml", "auth_mode: oauth\n")
	cfg := h.mustLoad("--config", path)
	if cfg.AuthMode != AuthModeOAuth {
		t.Fatalf("auth_mode 未生效: %q", cfg.AuthMode)
	}
	if cfg.ListenAddr != DefaultListenAddr {
		t.Fatalf("稀疏合并失效，listen_addr 被改成 %q", cfg.ListenAddr)
	}
	if cfg.MaxConcurrent != DefaultMaxConcurrent || cfg.ResponseRetention != DefaultRetention {
		t.Fatalf("稀疏合并失效: max=%d retention=%s", cfg.MaxConcurrent, cfg.ResponseRetention)
	}
	if cfg.Source(FieldListenAddr) != SourceDefault {
		t.Fatalf("listen_addr 来源应仍为 default，实际 %q", cfg.Source(FieldListenAddr))
	}
}

// TC-CFG-07：http + 非回环 → 启动失败。
func TestBaseURLRequiresHTTPS_TC_CFG_07(t *testing.T) {
	h := newHarness(t, nil)
	_, err := h.load("--base-url", "http://example.com")
	if err == nil {
		t.Fatal("非回环 http 应报错")
	}
	mustContain(t, err.Error(), "must use https://", "错误信息")
}

// TC-CFG-08：http + 回环 → 允许（本地联调例外）。
func TestBaseURLLoopbackAllowed_TC_CFG_08(t *testing.T) {
	for _, base := range []string{
		"http://127.0.0.1:9999",
		"http://localhost:9999",
		"http://[::1]:9999",
	} {
		h := newHarness(t, nil)
		cfg, err := h.load("--base-url", base)
		if err != nil {
			t.Fatalf("%s 应被允许，却报错: %v", base, err)
		}
		if cfg.BaseURL != base {
			t.Fatalf("base_url 被改写: %q", cfg.BaseURL)
		}
	}

	// 尾斜杠应被规范化掉（避免拼出 //api/...）
	h := newHarness(t, nil)
	cfg := h.mustLoad("--base-url", "https://www.srdcloud.cn/")
	if cfg.BaseURL != "https://www.srdcloud.cn" {
		t.Fatalf("尾斜杠未规范化: %q", cfg.BaseURL)
	}
}

// TC-CFG-09：无效 YAML → 报错含文件与行号。
func TestInvalidYAML_TC_CFG_09(t *testing.T) {
	h := newHarness(t, nil)
	path := writeConfig(t, h.dataRoot, "config.yaml", "listen_addr: \"127.0.0.1:7864\"\n  auth_mode: oauth\n")
	_, err := h.load("--config", path)
	if err == nil {
		t.Fatal("非法 YAML 应报错")
	}
	mustContain(t, err.Error(), path, "错误信息应含文件路径")
	mustContain(t, err.Error(), "line", "错误信息应含行号")
}

// TC-CFG-10：--config 指向不存在文件 → 明确报错；env 同样处理。
func TestMissingExplicitConfig_TC_CFG_10(t *testing.T) {
	h := newHarness(t, nil)
	missing := filepath.Join(h.dataRoot, "nope.yaml")
	_, err := h.load("--config", missing)
	if !errors.Is(err, ErrConfigNotFound) {
		t.Fatalf("期望 ErrConfigNotFound，实际 %v", err)
	}
	mustContain(t, err.Error(), missing, "错误信息应含路径")

	h2 := newHarness(t, map[string]string{"CODEFREE_CONFIG_FILE": missing})
	_, err = h2.load()
	if !errors.Is(err, ErrConfigNotFound) {
		t.Fatalf("env 指定缺失文件应同样报错，实际 %v", err)
	}
}

// 默认配置文件位于 <data_dir>/config.yaml，缺失时静默跳过。
func TestDefaultConfigPathIsDataDir(t *testing.T) {
	h := newHarness(t, nil)
	writeConfig(t, h.dataRoot, "config.yaml", "max_concurrent: 3\n")
	cfg := h.mustLoad()
	if cfg.MaxConcurrent != 3 {
		t.Fatalf("默认路径配置未加载: %d", cfg.MaxConcurrent)
	}
	if cfg.Source(FieldMaxConcurrent) != SourceFile {
		t.Fatalf("来源应为 file，实际 %q", cfg.Source(FieldMaxConcurrent))
	}
}

// 四级优先级完整矩阵：同一字段被四层同时设置，验证 flag > env > file > default，
// 且每个字段的来源标记都指向真正生效的那一层。
func TestPrecedenceMatrix(t *testing.T) {
	h := newHarness(t, map[string]string{
		"LISTEN_ADDR":           "127.0.0.1:3002",
		"MAX_CONCURRENT":        "6",
		"CODEFREE2API_API_KEY":  "env-key",
		"CODEFREE_AUTH_MODE":    "environment",
		"CODEFREE_ACCESS_TOKEN": "tok",
		"SRDCLOUD_BASE_URL":     "https://env.example.com",
		"CODEFREE2API_DATA_DIR": "",
		"SQLITE_PATH":           "",
	})
	path := writeConfig(t, h.dataRoot, "config.yaml", strings.Join([]string{
		"listen_addr: 127.0.0.1:3001",
		"max_concurrent: 4",
		"api_key: file-key",
		"base_url: https://file.example.com",
		"",
	}, "\n"))
	cfg := h.mustLoad("--config", path, "--listen-addr", "127.0.0.1:3003")

	cases := []struct {
		field string
		get   func(*Config) string
		want  string
		src   string
	}{
		{FieldListenAddr, func(c *Config) string { return c.ListenAddr }, "127.0.0.1:3003", SourceFlag},
		{FieldMaxConcurrent, func(c *Config) string { return itoa(c.MaxConcurrent) }, "6", SourceEnv},
		{FieldAPIKey, func(c *Config) string { return c.APIKey }, "env-key", SourceEnv},
		{FieldBaseURL, func(c *Config) string { return c.BaseURL }, "https://env.example.com", SourceEnv},
	}
	for _, c := range cases {
		assertEqual(t, c.field, c.get(cfg), c.want)
		assertEqual(t, c.field+" 来源", cfg.Source(c.field), c.src)
	}
	// 仅出现在文件里的字段取 file
	if cfg.Source(FieldMaxConcurrent) == SourceFile {
		t.Fatal("max_concurrent 不该取自文件")
	}
}

// itoa 把整数转成十进制字符串，避免为拼接端口号引入 strconv。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

// environment 模式缺凭据 → 明确报错；补齐后通过。
func TestEnvironmentModeRequiresToken(t *testing.T) {
	h := newHarness(t, nil)
	_, err := h.load("--auth-mode", "environment")
	if err == nil {
		t.Fatal("environment 模式缺 token 应报错")
	}
	mustContain(t, err.Error(), "CODEFREE_ACCESS_TOKEN", "错误信息")

	h2 := newHarness(t, map[string]string{"CODEFREE_ACCESS_TOKEN": "tok-123"})
	cfg := h2.mustLoad("--auth-mode", "environment")
	if cfg.AccessToken != "tok-123" {
		t.Fatalf("token 未生效: %q", cfg.AccessToken)
	}
	if cfg.Source(FieldAccessToken) != SourceEnv {
		t.Fatalf("来源应为 env，实际 %q", cfg.Source(FieldAccessToken))
	}
}

// 未知 auth_mode 必须拒绝：三态是封闭集合，拼错就应立刻失败而不是默默按 auto 跑。
func TestInvalidAuthMode(t *testing.T) {
	h := newHarness(t, nil)
	_, err := h.load("--auth-mode", "magic")
	if err == nil {
		t.Fatal("未知 auth_mode 应报错")
	}
	mustContain(t, err.Error(), "auth_mode", "错误信息")
}

// listen_addr 必须是 host:port；缺端口要在启动期报错，而不是等到 bind 失败才暴露。
func TestListenAddrInvalid(t *testing.T) {
	h := newHarness(t, nil)
	_, err := h.load("--listen-addr", "127.0.0.1")
	if err == nil {
		t.Fatal("缺少端口应报错")
	}
	mustContain(t, err.Error(), "listen_addr", "错误信息")
}

// max_concurrent 两条错误路径：语义非法（0）与类型非法（env 里写了非整数）。
func TestMaxConcurrentInvalid(t *testing.T) {
	h := newHarness(t, nil)
	if _, err := h.load("--max-concurrent", "0"); err == nil {
		t.Fatal("max_concurrent=0 应报错")
	}
	h2 := newHarness(t, map[string]string{"MAX_CONCURRENT": "abc"})
	if _, err := h2.load(); err == nil {
		t.Fatal("非整数 MAX_CONCURRENT 应报错")
	}
}

// response-retention 接受 "72h" 与裸小时数 "24" 两种写法，非法值与 0 必须拒绝。
func TestRetentionParsing(t *testing.T) {
	h := newHarness(t, nil)
	if cfg, err := h.load("--response-retention", "72h"); err != nil || cfg.ResponseRetention != 72*time.Hour {
		t.Fatalf("72h 解析失败: %v %v", cfg, err)
	}
	if cfg, err := h.load("--response-retention", "24"); err != nil || cfg.ResponseRetention != 24*time.Hour {
		t.Fatalf("整数小时解析失败: %v %v", cfg, err)
	}
	if _, err := h.load("--response-retention", "forever"); err == nil {
		t.Fatal("非法时长应报错")
	}
	if _, err := h.load("--response-retention", "0h"); err == nil {
		t.Fatal("0 时长应报错")
	}
}

// 未知 YAML 键（拼写错误）应被拒，避免"改了配置却没生效"。
func TestUnknownYAMLKeyRejected(t *testing.T) {
	h := newHarness(t, nil)
	path := writeConfig(t, h.dataRoot, "config.yaml", "listen_adr: 127.0.0.1:7865\n")
	_, err := h.load("--config", path)
	if err == nil {
		t.Fatal("未知键应报错")
	}
	mustContain(t, err.Error(), "listen_adr", "错误信息应指出未知键")
}

// 文件里的相对路径相对配置文件目录展开。
func TestRelativePathsInFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cfg")
	h := newHarness(t, nil)
	path := writeConfig(t, dir, "config.yaml", strings.Join([]string{
		"auth_file: sub/codefree-auth.json",
		"sqlite_path: db/store.db",
		"",
	}, "\n"))
	cfg := h.mustLoad("--config", path)
	if want := filepath.Join(dir, "sub", "codefree-auth.json"); cfg.AuthFile != want {
		t.Fatalf("auth_file 相对路径展开错误: 期望 %q 实际 %q", want, cfg.AuthFile)
	}
	if want := filepath.Join(dir, "db", "store.db"); cfg.SQLitePath != want {
		t.Fatalf("sqlite_path 相对路径展开错误: 期望 %q 实际 %q", want, cfg.SQLitePath)
	}
}

// --data-dir 生效时，派生路径跟随它。
func TestDataDirFlagDrivesDerivedPaths(t *testing.T) {
	h := newHarness(t, nil)
	custom := filepath.Join(t.TempDir(), "custom-data")
	cfg := h.mustLoad("--data-dir", custom)
	if cfg.DataDir != filepath.Clean(custom) {
		t.Fatalf("data_dir 未生效: %q", cfg.DataDir)
	}
	if st, err := os.Stat(custom); err != nil || !st.IsDir() {
		t.Fatalf("自定义数据目录未创建: %v", err)
	}
	if want := filepath.Join(custom, "codefree2api.db"); cfg.SQLitePath != want {
		t.Fatalf("派生路径未跟随 data_dir: %q", cfg.SQLitePath)
	}
	if cfg.Source(FieldDataDir) != SourceFlag {
		t.Fatalf("data_dir 来源应为 flag，实际 %q", cfg.Source(FieldDataDir))
	}
}

// Validate 幂等：重复调用不重复累积告警。
func TestValidateIdempotentWarnings(t *testing.T) {
	h := newHarness(t, nil)
	cfg := h.mustLoad("--listen-addr", "0.0.0.0:8080")
	first := len(cfg.Warnings())
	if err := cfg.Validate(); err != nil {
		t.Fatalf("二次校验失败: %v", err)
	}
	if got := len(cfg.Warnings()); got != first {
		t.Fatalf("告警累积: 首次 %d，二次 %d", first, got)
	}
}

// 未知 flag 应报错（而不是被静默忽略）。
func TestUnknownFlagRejected(t *testing.T) {
	h := newHarness(t, nil)
	if _, err := h.load("--nope", "1"); err == nil {
		t.Fatal("未知 flag 应报错")
	}
}

// 平台默认数据目录回退时，必须提示用户数据落在 exe 旁边（TC-OPS-05 的可观测面）。
func TestFallbackDataDirWarns(t *testing.T) {
	h := newHarness(t, nil)
	fallbackDir := filepath.Join(t.TempDir(), "exe", "data")
	cfg, err := LoadWith(Options{
		Getenv:      func(string) string { return "" },
		DataDirFunc: func() (string, bool, error) { return fallbackDir, true, nil },
		EnsureDirFunc: func(dir string) error {
			return os.MkdirAll(dir, 0o700)
		},
	})
	if err != nil {
		t.Fatalf("回退场景加载失败: %v", err)
	}
	if cfg.DataDir != filepath.Clean(fallbackDir) {
		t.Fatalf("data_dir 应为回退目录: %q", cfg.DataDir)
	}
	var found bool
	for _, w := range cfg.Warnings() {
		if strings.Contains(w, "回退到可执行文件同目录 data/") {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺少数据目录回退告警，实际 %v", cfg.Warnings())
	}
	_ = h
}

// 数据目录无法创建时必须中止启动，并指明目录（避免半启动状态）。
func TestEnsureDirFailureAborts(t *testing.T) {
	_, err := LoadWith(Options{
		Getenv:        func(string) string { return "" },
		DataDirFunc:   func() (string, bool, error) { return filepath.Join(t.TempDir(), "d"), false, nil },
		EnsureDirFunc: func(string) error { return errors.New("permission denied") },
	})
	if err == nil {
		t.Fatal("目录创建失败应中止")
	}
	mustContain(t, err.Error(), "创建数据目录", "错误信息")
	mustContain(t, err.Error(), "permission denied", "错误应保留底层原因")
}

// 平台默认目录探测失败时，错误应向上传递而不是静默继续。
func TestDataDirFuncErrorPropagates(t *testing.T) {
	_, err := LoadWith(Options{
		Getenv:      func(string) string { return "" },
		DataDirFunc: func() (string, bool, error) { return "", false, errors.New("no home") },
	})
	if err == nil {
		t.Fatal("探测失败应返回错误")
	}
	mustContain(t, err.Error(), "no home", "错误信息")
}

// -h 的帮助文本必须覆盖全部真实参数与全部环境变量。
//
// 这条用例来自一次真实事故：手写帮助漏了 -log-file 与 -api-key，用户以为参数不存在。
// 现在帮助由 newFlagSet/PrintDefaults 与 envSpecs 生成，本用例守住"没有漂移"。
func TestUsageCoversAllFlagsAndEnv(t *testing.T) {
	fv := &flagValues{set: map[string]bool{}}
	fs := newFlagSet(fv, io.Discard)

	var usage bytes.Buffer
	WriteUsage(&usage)
	text := usage.String()

	fs.VisitAll(func(f *flag.Flag) {
		if !strings.Contains(text, "-"+f.Name) {
			t.Errorf("帮助缺少参数 -%s", f.Name)
		}
	})

	envText := EnvSummary()
	for _, spec := range envSpecs {
		if !strings.Contains(envText, spec.key) {
			t.Errorf("环境变量说明缺少 %s", spec.key)
		}
	}
	if !strings.Contains(envText, "CODEFREE_CONFIG_FILE") {
		t.Error("环境变量说明缺少 CONFIG_FILE（它在加载前单独处理，最容易被漏）")
	}

	// 帮助里出现的默认值必须与常量一致，避免"默认值和文档两张皮"。
	if DefaultImportLocalAuth != false {
		t.Error("import-local-auth 默认值应为 false（原版 -help 未标 default true）")
	}
	if !strings.Contains(text, DefaultListenAddr) {
		t.Errorf("帮助应展示默认监听地址 %s", DefaultListenAddr)
	}
}

// `-desktop` 必须被接受，哪怕本构建没有 GUI。
//
// 回归用例：开机自启命令里写的是 `exe -desktop`（自解释桌面形态），而 flag 包遇到未定义
// 参数会直接 `flag provided but not defined: -desktop` 并让进程退出——于是"自启已开启"
// 但登录后什么都没起来，界面上还看不出错。这个 bug 真发生过，靠打包制品冒烟才暴露。
func TestDesktopFlagAccepted(t *testing.T) {
	h := newHarness(t, nil)
	if _, err := h.load("-desktop"); err != nil {
		t.Fatalf("-desktop 应被接受（自启命令里就是它）：%v", err)
	}
	// 拼错仍必须报错：接受 -desktop 不等于放行任意未知参数。
	h2 := newHarness(t, nil)
	if _, err := h2.load("-desktopk"); err == nil {
		t.Fatal("未知参数 -desktopk 应报错，否则拼错的自启命令会静默失效")
	}
}

// log_level 是新增字段：默认 info、非法值必须启动失败、四个合法值都要能过。
// 同时验证配置文件的 yaml tag 与环境变量层都没有写错（否则会静默忽略）。
func TestLogLevelDefaultsAndValidation(t *testing.T) {
	t.Run("默认值与合法枚举", testLogLevelDefaultsAndLegalValues)
	t.Run("非法值在加载阶段失败", testLogLevelRejectsIllegalValue)
	t.Run("配置文件与环境变量层", testLogLevelLayers)
}

// testLogLevelDefaultsAndLegalValues 验证默认值为 info，且全部合法枚举值都能通过校验。
func testLogLevelDefaultsAndLegalValues(t *testing.T) {
	t.Helper()
	h := newHarness(t, nil)
	cfg, err := h.load()
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.LogLevel != DefaultLogLevel {
		t.Fatalf("默认 log_level 应为 %q，实际 %q", DefaultLogLevel, cfg.LogLevel)
	}

	for _, ok := range []string{"debug", "info", "warn", "warning", "error", "DEBUG"} {
		h := newHarness(t, nil)
		cfg, err := h.load("--log-level", ok)
		if err != nil {
			t.Fatalf("加载失败(%s): %v", ok, err)
		}
		if err := cfg.Validate(); err != nil {
			t.Errorf("log_level=%q 应合法: %v", ok, err)
		}
	}
}

// testLogLevelRejectsIllegalValue 验证非法值在 LoadWith 内部校验时即失败，并点名 log_level。
func testLogLevelRejectsIllegalValue(t *testing.T) {
	t.Helper()
	// LoadWith 内部就会 Validate，因此非法值在加载阶段即失败（这正是我们要的：
	// 配置错误绝不允许"启动成功后再出问题"）。
	h := newHarness(t, nil)
	_, err := h.load("--log-level", "verbose")
	if err == nil {
		t.Fatal("非法 log_level 必须让加载失败")
	} else if !strings.Contains(err.Error(), "log_level") {
		t.Errorf("错误信息应指出 log_level：%v", err)
	}
}

// testLogLevelLayers 验证配置文件层读取 log_level，且环境变量层优先并记到 env 来源。
func testLogLevelLayers(t *testing.T) {
	t.Helper()
	// 配置文件层也要能读到（防止 yaml tag 写错导致静默忽略）。
	h := newHarness(t, nil)
	writeConfig(t, h.dataRoot, "config.yaml", "log_level: debug\n")
	cfg, err := h.load()
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.LogLevel != "debug" {
		t.Fatalf("配置文件 log_level 未生效：%q", cfg.LogLevel)
	}
	if got := cfg.Source(FieldLogLevel); got != SourceFile {
		t.Errorf("来源应记为 file，实际 %q", got)
	}

	// 环境变量层（LOG_LEVEL）。
	h = newHarness(t, map[string]string{"LOG_LEVEL": "warn"})
	cfg, err = h.load()
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.LogLevel != "warn" || cfg.Source(FieldLogLevel) != SourceEnv {
		t.Fatalf("环境变量 log_level 未生效：%q / %q", cfg.LogLevel, cfg.Source(FieldLogLevel))
	}
}

// TestLoadConfigFromExeDir_CompatOriginal 覆盖"配置放在 exe 同目录"的回退（原版 README 第 9 节）。
//
// 原版在 exe 同目录找 config.yaml；我们把默认位置改成 <data_dir>/config.yaml 之后，
// 若不回退，从原版升级的用户会发现"配置文件明明在那，却一点没生效"。
func TestLoadConfigFromExeDir_CompatOriginal(t *testing.T) {
	h := newHarness(t, nil)
	exeDir := filepath.Join(t.TempDir(), "exe")
	writeConfig(t, exeDir, "config.yaml", "listen_addr: 127.0.0.1:7871\n")

	cfg, err := LoadWith(Options{
		Getenv:            func(string) string { return "" },
		DataDirFunc:       func() (string, bool, error) { return h.dataRoot, false, nil },
		ExecutableDirFunc: func() (string, error) { return exeDir, nil },
	})
	if err != nil {
		t.Fatalf("加载配置失败：%v", err)
	}
	if want := filepath.Join(exeDir, "config.yaml"); cfg.ConfigFile != want {
		t.Fatalf("应回退到 exe 同目录配置 %q，实际 %q", want, cfg.ConfigFile)
	}
	if cfg.ListenAddr != "127.0.0.1:7871" {
		t.Fatalf("exe 同目录配置未生效：listen_addr=%q", cfg.ListenAddr)
	}
}

// TestLoadConfigPrefersDataDirOverExeDir：两处都有 config.yaml 时，数据目录那份优先，
// 且**不能**因为 exe 同目录有旧文件而被顶替（否则用户改了数据目录的配置却不生效）。
func TestLoadConfigPrefersDataDirOverExeDir(t *testing.T) {
	h := newHarness(t, nil)
	exeDir := filepath.Join(t.TempDir(), "exe")
	writeConfig(t, exeDir, "config.yaml", "listen_addr: 127.0.0.1:7872\n")
	writeConfig(t, h.dataRoot, "config.yaml", "listen_addr: 127.0.0.1:7873\n")

	cfg, err := LoadWith(Options{
		Getenv:            func(string) string { return "" },
		DataDirFunc:       func() (string, bool, error) { return h.dataRoot, false, nil },
		ExecutableDirFunc: func() (string, error) { return exeDir, nil },
	})
	if err != nil {
		t.Fatalf("加载配置失败：%v", err)
	}
	if want := filepath.Join(h.dataRoot, "config.yaml"); cfg.ConfigFile != want {
		t.Fatalf("应优先数据目录配置 %q，实际 %q", want, cfg.ConfigFile)
	}
	if cfg.ListenAddr != "127.0.0.1:7873" {
		t.Fatalf("数据目录配置未生效：listen_addr=%q", cfg.ListenAddr)
	}
}

// TestLoadConfigExplicitBeatsExeDir：显式 --config 指定不存在的文件时，必须照旧报错，
// 不能偷偷换成 exe 同目录那份（否则用户以为改了路径，其实读的是别的文件）。
func TestLoadConfigExplicitBeatsExeDir(t *testing.T) {
	h := newHarness(t, nil)
	exeDir := filepath.Join(t.TempDir(), "exe")
	writeConfig(t, exeDir, "config.yaml", "listen_addr: 127.0.0.1:7874\n")
	missing := filepath.Join(t.TempDir(), "nope.yaml")

	_, err := LoadWith(Options{
		Args:              []string{"--config", missing},
		Getenv:            func(string) string { return "" },
		DataDirFunc:       func() (string, bool, error) { return h.dataRoot, false, nil },
		ExecutableDirFunc: func() (string, error) { return exeDir, nil },
	})
	if err == nil {
		t.Fatal("显式指定的配置文件不存在时必须报错")
	}
}

// auto 模式必须说明"会不会导入本机 codefree-o 登录态"（R-04）。
//
// AuthModeNote 是启动横幅与结构化日志共用的唯一文案来源，所以这里测它就等于同时守住
// 两处输出：auto 有说明（且随 import_local_auth 变），oauth/environment 没有
// （后者本来就不涉及导入，多一句是噪音）。
func TestAuthModeNoteOnlyForAuto(t *testing.T) {
	for _, c := range []struct {
		mode    AuthMode
		imports bool
		want    bool
		text    string
	}{
		{AuthModeAuto, true, true, "优先导入本机 codefree-o 登录态"},
		{AuthModeAuto, false, true, "不会读取本机 codefree-o 登录态"},
		{AuthModeOAuth, false, false, ""},
		{AuthModeEnvironment, false, false, ""},
	} {
		// 只测 AuthModeNote 这一个纯函数，所以直接构造结构体：environment 模式要凭据，
		// 走完整加载会把用例的注意力从"文案"引到"凭据"上。
		cfg := &Config{AuthMode: c.mode, ImportLocalAuth: c.imports}
		note := cfg.AuthModeNote()
		if c.want && note == "" {
			t.Errorf("auth_mode=%s import=%v 应有说明，实际为空", c.mode, c.imports)
		}
		if c.want && !strings.Contains(note, c.text) {
			t.Errorf("auth_mode=%s import=%v 的说明不对：%q（期望包含 %q）", c.mode, c.imports, note, c.text)
		}
		if !c.want && note != "" {
			t.Errorf("auth_mode=%s 不该有说明，实际 %q", c.mode, note)
		}
	}
}

// import_local_auth=true 会真的去读本机 codefree-o 登录态，并且**消耗**它那份刷新令牌。
//
// 这条用例守的是"副作用必须提前说明"：用户照着原版把 import_local_auth 打开，如果程序
// 不告诉他"codefree-o 会被顶下线"，下次打开客户端被要求重新登录时就完全找不到原因。
func TestValidateWarnsImportLocalAuthConsumesToken(t *testing.T) {
	h := newHarness(t, nil)
	cfg := h.mustLoad("--import-local-auth")
	if !cfg.ImportLocalAuth {
		t.Fatal("--import-local-auth 未生效，用例前提不成立")
	}
	var hit string
	for _, w := range cfg.Warnings() {
		if strings.Contains(w, "import_local_auth=true") {
			hit = w
			break
		}
	}
	if hit == "" {
		t.Fatalf("缺少 import_local_auth 的副作用告警，实际告警：%v", cfg.Warnings())
	}
	if !strings.Contains(hit, "重新登录") {
		t.Errorf("告警应说明 codefree-o 需要重新登录：%q", hit)
	}
	// 默认（false）时不该出现这条告警，否则每次启动都在喊同一句话。
	cfg2 := h.mustLoad()
	for _, w := range cfg2.Warnings() {
		if strings.Contains(w, "import_local_auth=true") {
			t.Fatalf("默认配置不该出现该告警：%q", w)
		}
	}
}

// ExposedToNetwork 是 TC-SEC-04 的判据：它错了，横幅要么漏报暴露面，要么对只看回环的
// 用户刷无意义的防火墙提示。这里把几种写法逐一定死，包括"空主机名 = 所有网卡"。
func TestExposedToNetwork_TC_SEC_04(t *testing.T) {
	cases := []struct {
		addr    string
		exposed bool
		port    int
	}{
		{"127.0.0.1:7864", false, 7864},
		{"localhost:7864", false, 7864},
		{"[::1]:7864", false, 7864},
		{"0.0.0.0:9000", true, 9000},
		{":7864", true, 7864},
		{"192.168.1.5:7864", true, 7864},
		// 解析不了时按"没有额外暴露"处理：Validate 早就因为格式错误拒绝启动，
		// 这里再喊一次暴露没有意义。
		{"not-an-address", false, 0},
	}
	for _, tc := range cases {
		cfg := &Config{ListenAddr: tc.addr}
		_, port, exposed := cfg.ExposedToNetwork()
		if exposed != tc.exposed {
			t.Errorf("%s 的 exposed 应为 %v，实际 %v", tc.addr, tc.exposed, exposed)
		}
		if tc.exposed && port != tc.port {
			t.Errorf("%s 的端口应为 %d，实际 %d", tc.addr, tc.port, port)
		}
	}
}

// assertEqual 断言 got 与 want 相等；what 说明被检查的字段或场景。
// 抽出来是为了让表驱动用例的循环体只保留"取值 → 断言"，不重复拼错误信息。
func assertEqual[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: 期望 %v 实际 %v", what, want, got)
	}
}

// assertNoWarning 断言告警列表中不含 sub 片段；用于"本不该出现某条告警"的负向检查。
func assertNoWarning(t *testing.T, warnings []string, sub, what string) {
	t.Helper()
	for _, w := range warnings {
		if strings.Contains(w, sub) {
			t.Fatalf("%s: 意外告警 %q", what, w)
		}
	}
}

// TestLoadAndFileRetentionEdgeCases 覆盖顶层 Load 入口与配置文件非正数保留期校验。
func TestLoadAndFileRetentionEdgeCases(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"response_retention":"0s"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEFREE_DATA_DIR", dir)
	if _, err := Load([]string{"--config", cfgPath}); err == nil {
		t.Fatal("response_retention=0s 应被拒绝")
	}
	if err := os.WriteFile(cfgPath, []byte(`{"response_retention":"48h"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load([]string{"--config", cfgPath})
	if err != nil {
		t.Fatalf("合法配置 Load 失败: %v", err)
	}
	if cfg.ResponseRetention != 48*time.Hour {
		t.Fatalf("response_retention 应为 48h，实际 %v", cfg.ResponseRetention)
	}
}
