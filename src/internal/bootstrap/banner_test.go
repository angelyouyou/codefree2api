// banner_test.go 覆盖 cmd/server 里"不依赖网络与信号"的部分：帮助/版本分支、
// 横幅内容、监听地址到 URL 的换算、配置文件状态描述，以及配置错误时的退出码。
//
// 真正的 HTTP 行为由 internal/api 的用例覆盖；进程级冒烟（监听 → curl → 优雅退出）
// 由 tests/e2e 与《实测记录》承担，避免在这里起真监听导致端口与信号测试不稳定。

package bootstrap

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"codefree2api/internal/config"
)

// assertHelpFlagsHandled 验证三种帮助开关都在配置加载之前被 preflight 接管，
// 且输出里同时有用法标题与 -listen-addr（配置文件损坏时仍能看到完整帮助）。
func assertHelpFlagsHandled(t *testing.T) {
	t.Helper()
	for _, arg := range []string{"-h", "--help", "-help"} {
		var out bytes.Buffer
		handled, code := preflight([]string{"-config", "不存在.yaml", arg}, &out)
		if !handled || code != exitOK {
			t.Fatalf("%s 应被 preflight 处理且返回 0，实际 handled=%v code=%d", arg, handled, code)
		}
		if !strings.Contains(out.String(), "用法：") || !strings.Contains(out.String(), "-listen-addr") {
			t.Fatalf("%s 的帮助内容不完整：%s", arg, out.String())
		}
	}
}

// assertVersionFlagsHandled 验证三种版本开关同样在配置加载之前生效，
// 且输出带版本号与服务名（打包脚本靠这两项识别二进制）。
func assertVersionFlagsHandled(t *testing.T) {
	t.Helper()
	for _, arg := range []string{"-version", "--version", "-v"} {
		var out bytes.Buffer
		handled, code := preflight([]string{arg}, &out)
		if !handled || code != exitOK {
			t.Fatalf("%s 应被 preflight 处理且返回 0", arg)
		}
		if !strings.Contains(out.String(), version) || !strings.Contains(out.String(), "codefree2api-server") {
			t.Fatalf("%s 的版本输出不符：%s", arg, out.String())
		}
	}
}

// 帮助与版本必须在配置加载之前生效：配置文件损坏时仍要能看帮助（preflight 的全部意义）。
func TestPreflightHelpAndVersion(t *testing.T) {
	assertHelpFlagsHandled(t)
	assertVersionFlagsHandled(t)
	var out bytes.Buffer
	if handled, _ := preflight([]string{"-listen-addr", "127.0.0.1:1"}, &out); handled {
		t.Fatal("普通参数不应被 preflight 拦截")
	}
}

// 横幅必须把"数据目录来源、配置文件是否真读到、网关鉴权状态、全部告警"都写清楚（SR-018-01）。
func TestBannerReportsSourcesAndWarnings(t *testing.T) {
	dir := t.TempDir()
	// 用真实的加载流程构造配置：只有经过 LoadWith 的 Config 才有 sources 记录，
	// 而横幅正是靠它告诉用户"这个值来自命令行还是默认值"。
	cfg, err := config.LoadWith(config.Options{
		Args:          []string{"-listen-addr", "0.0.0.0:7864", "-data-dir", dir},
		Getenv:        func(string) string { return "" },
		DataDirFunc:   func() (string, bool, error) { return dir, false, nil },
		EnsureDirFunc: func(string) error { return nil },
	})
	if err != nil {
		t.Fatalf("准备配置失败: %v", err)
	}

	var buf bytes.Buffer
	printBanner(&buf, cfg, "v9.9.9")
	got := buf.String()

	for _, want := range []string{
		"CodeFree2API v9.9.9",
		"http://0.0.0.0:7864",
		"http://127.0.0.1:7864/console/", // 0.0.0.0 在展示时必须换成 127.0.0.1
		"数据目录  " + dir + "（来源：flag）",
		"不存在，使用默认值",
		"授权模式  auto（来源：default）",
		"并发上限  8",
		"留档保留  168h0m0s",
		"网关鉴权  未开启",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("横幅缺少 %q：\n%s", want, got)
		}
	}
}

// 未设置 api_key 时横幅必须出现"仅建议本机使用"的提醒，而不是静默放过（TC-AUT-01）。
func TestBannerWarnsWhenNoGatewayAuth(t *testing.T) {
	cfg := &config.Config{ListenAddr: "127.0.0.1:7864", AuthMode: config.AuthModeAuto, ResponseRetention: time.Hour}
	var buf bytes.Buffer
	printBanner(&buf, cfg, "dev")
	if !strings.Contains(buf.String(), "网关鉴权  未开启") {
		t.Fatalf("未开启鉴权时的提示缺失：%s", buf.String())
	}
}

// 非回环监听时横幅必须把"该跑哪条防火墙命令"印出来（TC-SEC-04）。
//
// 判据是「用户能直接照抄」：命令里要有真实端口、要有来源限制；并且**回环监听时不许出现**
// ——对只听 127.0.0.1 的用户弹"请配防火墙"是纯噪音，会训练用户忽略告警。
func TestBannerShowsFirewallAdviceOnNonLoopback_TC_SEC_04(t *testing.T) {
	exposed := &config.Config{ListenAddr: "0.0.0.0:9007", AuthMode: config.AuthModeAuto, ResponseRetention: time.Hour}
	var buf bytes.Buffer
	printBanner(&buf, exposed, "dev")
	got := buf.String()
	if !strings.Contains(got, "已监听非回环") {
		t.Fatalf("非回环监听必须告警暴露面：\n%s", got)
	}
	if !strings.Contains(got, "9007") {
		t.Fatalf("命令里的端口必须是真实监听端口 9007：\n%s", got)
	}
	want := map[string]string{
		"windows": "New-NetFirewallRule",
		"darwin":  "pfctl",
	}[runtime.GOOS]
	if want != "" && !strings.Contains(got, want) {
		t.Fatalf("%s 上应给出 %s 命令：\n%s", runtime.GOOS, want, got)
	}

	// 负向对照：回环监听不该出现防火墙建议。
	loopback := &config.Config{ListenAddr: "127.0.0.1:9007", AuthMode: config.AuthModeAuto, ResponseRetention: time.Hour}
	var quiet bytes.Buffer
	printBanner(&quiet, loopback, "dev")
	if strings.Contains(quiet.String(), "已监听非回环") {
		t.Fatalf("只听回环时不该有防火墙告警：\n%s", quiet.String())
	}
}

// auto 模式必须说明"会不会导入本机 codefree-o 登录态"（R-04）：
// 不写这一行，用户会以为 auto 会自己复用已经登录过的 codefree-o，然后在没有任何提示的
// 情况下被要求重新登录。三种模式的期望：auto 有说明，oauth/environment 没有。
func TestBannerNotesAutoLocalAuth(t *testing.T) {
	cases := []struct {
		mode     config.AuthMode
		imports  bool
		wantNote bool
		text     string
	}{
		{config.AuthModeAuto, true, true, "优先导入本机 codefree-o 登录态"},
		{config.AuthModeAuto, false, true, "不会读取本机 codefree-o 登录态"},
		{config.AuthModeOAuth, false, false, ""},
		{config.AuthModeEnvironment, false, false, ""},
	}
	for _, c := range cases {
		cfg := &config.Config{
			ListenAddr:        "127.0.0.1:7864",
			AuthMode:          c.mode,
			ImportLocalAuth:   c.imports,
			ResponseRetention: time.Hour,
			AccessToken:       "fake-token",
		}
		var buf bytes.Buffer
		printBanner(&buf, cfg, "dev")
		got := buf.String()
		hasLine := strings.Contains(got, "授权说明  ")
		hasText := c.text != "" && strings.Contains(got, c.text)
		if c.wantNote && (!hasLine || !hasText) {
			t.Errorf("auth_mode=%s import=%v 应说明本机登录态策略，实际横幅：\n%s", c.mode, c.imports, got)
		}
		if !c.wantNote && hasLine {
			t.Errorf("auth_mode=%s 不该出现授权说明，实际横幅：\n%s", c.mode, got)
		}
	}
}

// 两种"配置文件状态"必须能区分：已加载 vs 不存在（后者最容易让人以为配置生效了）。
func TestConfigFileDescription(t *testing.T) {
	if got := configFileDescription(&config.Config{}); !strings.Contains(got, "未指定") {
		t.Errorf("空路径应说明未指定，实际 %q", got)
	}
	missing := filepath.Join(t.TempDir(), "nope.yaml")
	if got := configFileDescription(&config.Config{ConfigFile: missing}); !strings.Contains(got, "不存在") {
		t.Errorf("缺失文件应标注不存在，实际 %q", got)
	}
	real := filepath.Join(t.TempDir(), "config.yaml")
	if err := writeFile(real, []byte("listen_addr: 127.0.0.1:1234\n")); err != nil {
		t.Fatalf("准备临时配置文件失败: %v", err)
	}
	if got := configFileDescription(&config.Config{ConfigFile: real}); !strings.Contains(got, "已加载") {
		t.Errorf("存在的文件应标注已加载，实际 %q", got)
	}
}

// 监听地址 → URL 的换算：通配地址要换成回环地址，否则浏览器打不开。
func TestHostForURL(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1:7864": "127.0.0.1:7864",
		"0.0.0.0:7864":   "127.0.0.1:7864",
		"[::]:7864":      "127.0.0.1:7864",
		"[::1]:7864":     "[::1]:7864",
		"localhost:7864": "localhost:7864",
		"坏地址":            "坏地址",
	}
	for in, want := range cases {
		if got := hostForURL(in); got != want {
			t.Errorf("hostForURL(%q) = %q，期望 %q", in, got, want)
		}
	}
}

// 配置错误必须以 exitConfig(2) 退出，并且不打印横幅（避免"看起来启动了"）。
func TestRunRejectsBadConfig(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run([]string{"-auth-mode", "nonsense", "-listen-addr", "127.0.0.1:0"}, &out, &errOut)
	if code != exitConfig {
		t.Fatalf("非法 auth-mode 应以 %d 退出，实际 %d", exitConfig, code)
	}
	if !strings.Contains(errOut.String(), "启动失败") {
		t.Fatalf("错误信息缺失：%s", errOut.String())
	}
	if strings.Contains(out.String(), "已开始监听") {
		t.Fatalf("配置失败时不应进入监听：%s", out.String())
	}
}

// 端口占用要给出可读提示，而不是把底层错误直接甩给用户（TC-OPS-04）。
func TestRunReportsPortInUse(t *testing.T) {
	useFakeSingleton(t) // 本机可能正跑着网关，会影响单实例锁；这里只测端口冲突
	// 先用 0 端口拿到一个真实被占用的地址，再让 run 去监听同一端口。
	addr := occupiedAddr(t)
	var out, errOut bytes.Buffer
	code := run([]string{"-listen-addr", addr, "-data-dir", t.TempDir()}, &out, &errOut)
	if code != exitConfig {
		t.Fatalf("端口占用应以 %d 退出，实际 %d；stderr=%s", exitConfig, code, errOut.String())
	}
	combined := out.String() + errOut.String()
	if !strings.Contains(combined, "监听") || !strings.Contains(combined, "端口已被占用") {
		t.Fatalf("端口占用提示缺失：%s", combined)
	}
	// 光说"被占用"不够：需求要求给出占用者指引，能查到就必须打出来（TC-OPS-04）。
	// 占用者是本测试进程自己（occupiedAddr 就地开了监听），所以 PID 必须等于 os.Getpid()。
	if runtime.GOOS == "windows" {
		if want := "PID " + strconv.Itoa(os.Getpid()); !strings.Contains(combined, want) {
			t.Fatalf("端口占用提示缺少占用者 %s：%s", want, combined)
		}
	}
}

// 横幅对 :0 要说"自动"，不能把 http://127.0.0.1:0 直接打给用户看。
func TestListenDescriptionAutoPort(t *testing.T) {
	if got := listenDescription("127.0.0.1:0"); !strings.Contains(got, "自动") {
		t.Fatalf(":0 应显示自动选端口，实际 %q", got)
	}
	if got := listenDescription("127.0.0.1:7864"); got != "http://127.0.0.1:7864" {
		t.Fatalf("固定端口应保持 URL 形式，实际 %q", got)
	}
}
