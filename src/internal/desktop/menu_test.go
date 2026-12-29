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
		ActionOpenDataDir,
		ActionOpenLog,
		ActionPortSettings,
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
	if menu.Items[0].Label != "打开页面" {
		t.Fatalf("控制台项文案应为动作名：%q", menu.Items[0].Label)
	}
	if strings.Contains(menu.Items[0].Label, "://") {
		t.Fatalf("控制台项不应打印 URL：%q", menu.Items[0].Label)
	}
	assertMenuSymbols(t, menu)
	if menu.Items[2].Disabled {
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
	if !menu.Items[2].Disabled {
		t.Fatal("没有日志文件时「打开日志」应置灰")
	}
	if menu.Items[2].ID != ActionOpenLog {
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
		"authorized":      "已授权",
		"environment":     "已授权",
		"MISSING":         "未授权",
		"unauthenticated": "未授权",
		"expired":         "已过期",
		"unknown":         "未知",
		"  ":              "未知",
		"custom":          "custom",
	}
	for in, want := range cases {
		if got := FormatAuthStatus(in); got != want {
			t.Fatalf("FormatAuthStatus(%q) = %q, want %q", in, got, want)
		}
	}
}
