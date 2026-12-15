// config_test.go 锁死两平台的自启配置文本与参数（TC-MAC-03 / TC-WIN-03 / TC-OPS-08）。

package autostart

import (
	"strings"
	"testing"
)

// launchd plist 必须包含启动所需的键，且路径里的 XML 元字符要转义。
func TestLaunchdPlist_TC_MAC_05(t *testing.T) {
	spec := AutostartSpec{
		ProgramPath: `/Applications/CodeFree 2API.app/Contents/MacOS/&server`,
		DataDir:     `/Users/x/Library/Application Support/codefree2api`,
		ExtraArgs:   []string{"-desktop", "-listen-addr", "127.0.0.1:8787"},
	}
	plist, err := LaunchdPlist(spec)
	if err != nil {
		t.Fatalf("生成 plist 失败: %v", err)
	}
	for _, want := range []string{
		"<key>Label</key>",
		"com.codefree2api.agent",
		"<key>ProgramArguments</key>",
		"<key>RunAtLoad</key>",
		"<key>KeepAlive</key>",
		"<key>SuccessfulExit</key>",
		"launchd.out.log",
		"launchd.err.log",
		"-desktop",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("plist 缺少 %q", want)
		}
	}
	if strings.Contains(plist, "&server") {
		t.Error("路径里的 & 必须转义成 &amp;，否则 plist 解析失败")
	}
	if !strings.Contains(plist, "&amp;server") {
		t.Error("转义后的路径未出现在 plist 中")
	}
	// RunAtLoad 必须是 true：LaunchAgent 的默认语义就是"登录即起"。
	if !strings.Contains(plist, "<key>RunAtLoad</key>\n  <true/>") {
		t.Error("RunAtLoad 应为 true")
	}
}

// 计划任务：ONLOGON、当前用户权限、命令行整体带引号（路径含空格时不加必失败）。
func TestScheduledTaskArgs_TC_WIN_03(t *testing.T) {
	spec := AutostartSpec{
		ProgramPath: `C:\Program Files\CodeFree 2API\codefree2api-server.exe`,
		DataDir:     `C:\Users\x\AppData\Roaming\codefree2api`,
		ExtraArgs:   []string{"-desktop"},
	}
	args, err := ScheduledTaskArgs(spec)
	if err != nil {
		t.Fatalf("生成参数失败: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"/Create", "/TN " + TaskName, "/SC ONLOGON", "/RL LIMITED", "/F"} {
		if !strings.Contains(joined, want) {
			t.Errorf("参数缺少 %q：%s", want, joined)
		}
	}
	tr := args[indexOf(args, "/TR")+1]
	if !strings.HasPrefix(tr, `"`) || !strings.HasSuffix(tr, `"`) {
		t.Errorf("/TR 必须整体带引号：%q", tr)
	}
	if !strings.Contains(tr, `-desktop`) {
		t.Errorf("/TR 应带上 -desktop：%q", tr)
	}

	if got := strings.Join(ScheduledTaskDeleteArgs(), " "); got != "/Delete /TN codefree2api /F" {
		t.Errorf("删除参数不符：%s", got)
	}
	if got := strings.Join(ScheduledTaskQueryArgs(), " "); got != "/Query /TN codefree2api" {
		t.Errorf("查询参数不符：%s", got)
	}
}

// 缺必填项时必须报错而不是生成一份坏配置（坏配置会静默导致"自启了但起不来"）。
func TestAutostartSpecValidation_TC_OPS_08(t *testing.T) {
	if _, err := LaunchdPlist(AutostartSpec{DataDir: "/tmp"}); err == nil {
		t.Fatal("缺 ProgramPath 应报错")
	}
	if _, err := ScheduledTaskArgs(AutostartSpec{ProgramPath: `C:\x.exe`}); err == nil {
		t.Fatal("缺 DataDir 应报错")
	}
	if _, err := LaunchdPlist(AutostartSpec{ProgramPath: "/bin/x", DataDir: "/tmp"}); err != nil {
		t.Fatalf("完整配置不应报错: %v", err)
	}
}

// indexOf 返回首个匹配下标；找不到返回 -1（仅测试使用）。
func indexOf(items []string, want string) int {
	for i, item := range items {
		if item == want {
			return i
		}
	}
	return -1
}

// 注册表 Run 值必须原样保留反斜杠并给路径加引号；用 strconv.Quote 会把 \\ 写坏。
func TestRegistryRunValue(t *testing.T) {
	cases := []struct {
		name  string
		exe   string
		extra []string
		want  string
	}{
		{
			name:  "带空格路径加引号",
			exe:   `C:\Program Files\CodeFree\codefree2api-server.exe`,
			extra: []string{"-desktop"},
			want:  `"C:\Program Files\CodeFree\codefree2api-server.exe" -desktop`,
		},
		{
			name: "无额外参数只有路径",
			exe:  `C:\app\a.exe`,
			want: `"C:\app\a.exe"`,
		},
		{
			name:  "多个参数原样拼接",
			exe:   `D:\x y\b.exe`,
			extra: []string{"-desktop", "-data-dir", `C:\d`},
			want:  `"D:\x y\b.exe" -desktop -data-dir C:\d`,
		},
	}
	for _, c := range cases {
		if got := RegistryRunValue(c.exe, c.extra...); got != c.want {
			t.Errorf("%s: RegistryRunValue() = %q，want %q", c.name, got, c.want)
		}
	}
}
