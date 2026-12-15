// menu_test.go 锁死两端共用的菜单内容与自启描述。
//
// 这里能测的只有"数据长什么样"，测不到"图标有没有出现在托盘/菜单栏"——后者需要真机。
// 但菜单内容一旦漂移（少一项、顺序变、勾选状态不对），用户是立刻能感觉到的，
// 而这恰恰是纯逻辑，值得在 CI 里守住。
package desktop

import (
	"strings"
	"testing"
)

// 菜单项与顺序固定：两端 GUI 代码各自实现绘制，内容必须来自同一份数据。
func TestBuildMenu_TC_WIN_01(t *testing.T) {
	menu := BuildMenu("http://127.0.0.1:8787/console/", "/tmp/data/gateway.log", "authorized", true, "v1.9.0")

	assertMenuIDs(t, menu)
	assertMenuFlags(t, menu)
}

// assertMenuIDs 断言菜单项数量、顺序与分隔线位置。
func assertMenuIDs(t *testing.T, menu Menu) {
	t.Helper()
	wantIDs := []string{
		ActionOpenConsole,
		ActionPortSettings,
		ActionOpenDataDir,
		ActionOpenLog,
		"", // 分隔线
		IDStatus,
		IDVersion,
		ActionToggleAutostart,
		"", // 分隔线
		ActionQuit,
	}
	if len(menu.Items) != len(wantIDs) {
		t.Fatalf("菜单应有 %d 项，实际 %d 项", len(wantIDs), len(menu.Items))
	}
	for i, want := range wantIDs {
		if menu.Items[i].ID != want {
			t.Fatalf("第 %d 项 ID 应为 %q，实际 %q", i, want, menu.Items[i].ID)
		}
	}
	if !menu.Items[4].Separator || !menu.Items[8].Separator {
		t.Fatal("第 5、9 项应为分隔线")
	}
}

// assertMenuFlags 断言各菜单项的置灰、勾选与文案内容。
func assertMenuFlags(t *testing.T, menu Menu) {
	t.Helper()
	assertMenuStatusAndVersion(t, menu)
	if !menu.Items[7].Checked {
		t.Fatal("自启开启时该项应显示勾选")
	}
	// 菜单只写动作名：每条都拼一遍 URL 会把菜单撑长、也难扫；地址在控制台页可查。
	if menu.Items[0].Label != "打开CodeFree 2API页面" {
		t.Fatalf("控制台项文案应为动作名：%q", menu.Items[0].Label)
	}
	if strings.Contains(menu.Items[0].Label, "://") {
		t.Fatalf("控制台项不应打印 URL：%q", menu.Items[0].Label)
	}
	assertMenuSymbols(t, menu)
	if menu.Items[3].Disabled {
		t.Fatal("配了日志文件时「打开日志」应可点")
	}
}

func assertMenuStatusAndVersion(t *testing.T, menu Menu) {
	t.Helper()
	if !menu.Items[5].Disabled || !strings.Contains(menu.Items[5].Label, "已授权") {
		t.Fatalf("授权状态行应置灰且包含当前状态：%q", menu.Items[5].Label)
	}
	if !menu.Items[6].Disabled || !strings.Contains(menu.Items[6].Label, "v1.9.0") {
		t.Fatalf("版本行应置灰且包含版本号：%q", menu.Items[6].Label)
	}
}

func assertMenuSymbols(t *testing.T, menu Menu) {
	t.Helper()
	// 图标标识必须给出：macOS 侧按 SF Symbol 名画图标，测试锁住"不是空字符串"，
	// 免得将来改动把图标整批丢掉而没人发现（真正画没画由 macOS 自检读回）。
	for _, item := range menu.Items {
		if item.Separator {
			continue
		}
		if item.Symbol == "" {
			t.Fatalf("菜单项 %q 缺少图标标识", item.Label)
		}
	}
}

// 没配日志文件时「打开日志」必须置灰：点了会弹"文件不存在"的系统错误框，
// 比"看得见但点不动"更糟。这一条同时锁住"置灰而不是隐藏"的选择。
func TestBuildMenuLogItemDisabledWithoutPath_TC_WIN_01(t *testing.T) {
	menu := BuildMenu("http://127.0.0.1:1/", "  ", "missing", false)
	if !menu.Items[3].Disabled {
		t.Fatal("没有日志文件时「打开日志」应置灰")
	}
	if menu.Items[3].ID != ActionOpenLog {
		t.Fatalf("第 3 项应是打开日志，实际 %q", menu.Items[2].ID)
	}
}

// 自启勾选状态必须跟着入参走；未知授权状态要有可读兜底，不能出现空白。
func TestBuildMenuState_TC_MAC_01(t *testing.T) {
	menu := BuildMenu("http://127.0.0.1:1/", "", "  ", false)
	if menu.Items[7].Checked {
		t.Fatal("自启关闭时不应显示勾选")
	}
	if !strings.Contains(menu.Items[6].Label, "dev") {
		t.Fatalf("未传版本时应兜底成 dev：%q", menu.Items[6].Label)
	}
	if !strings.Contains(menu.Items[5].Label, "未知") {
		t.Fatalf("空状态应兜底成 未知：%q", menu.Items[5].Label)
	}
}

// TestFormatAuthStatus 验证授权状态枚举到中文展示文案的完整映射。
func TestFormatAuthStatus(t *testing.T) {
	cases := map[string]string{
		"authorized": "已授权",
		"MISSING":    "未授权",
		"expired":    "已过期",
		"unknown":    "未知",
		"  ":         "未知",
		"custom":     "custom",
	}
	for in, want := range cases {
		if got := FormatAuthStatus(in); got != want {
			t.Fatalf("FormatAuthStatus(%q) = %q, want %q", in, got, want)
		}
	}
}

// launchd plist 必须包含启动所需的键，且路径里的 XML 元字符要转义。
func TestLaunchdPlist_TC_MAC_03(t *testing.T) {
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
