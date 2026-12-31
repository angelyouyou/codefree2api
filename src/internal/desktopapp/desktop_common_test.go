// desktop_common_test.go 覆盖平台无关的桌面公共面：自检记录器、导出包装与自启参数归一化。
//
// 平台外壳本身需要窗口系统，只能在真机验收；这里守住的是脚本与菜单共同依赖的
// 文本契约（SELFTEST_JSON、退出码、on/off 归一化），这些在任何 CI 主机上都应一致。

package desktopapp

import (
	"bytes"
	"strings"
	"testing"
)

// 自检记录器：成功/失败都要即时打印，失败行必须带 FAIL，detail 可选。
func TestSelfTestRecorder(t *testing.T) {
	var out bytes.Buffer
	r := newSelfTestRecorder(&out)
	if !r.record("tray", true, "") {
		t.Fatal("record(true) 应返回 true")
	}
	if r.record("menu", false, "缺少状态项") {
		t.Fatal("record(false) 应返回 false")
	}
	text := out.String()
	for _, want := range []string{"  OK   tray", "  FAIL menu", "[缺少状态项]"} {
		if !strings.Contains(text, want) {
			t.Fatalf("输出缺少 %q：\n%s", want, text)
		}
	}
	if failed := summarizeSelfTest(r.checks); failed != 1 {
		t.Fatalf("失败数 = %d，期望 1", failed)
	}
}

// finishSelfTest：JSON 可解析、汇总计数正确，失败时退出码为 1。
func TestFinishSelfTest(t *testing.T) {
	var out bytes.Buffer
	checks := []selfTestCheck{{Name: "tray", OK: true}, {Name: "menu", OK: false}}
	code := finishSelfTest(&out, map[string]any{"platform": "test"}, checks)
	if code != desktopSelfTestFailed {
		t.Fatalf("有失败项时退出码 = %d，期望 %d", code, desktopSelfTestFailed)
	}
	text := out.String()
	if !strings.Contains(text, "SELFTEST_JSON:") || !strings.Contains(text, "通过 1，失败 1") {
		t.Fatalf("汇总输出不完整：\n%s", text)
	}

	out.Reset()
	if code := finishSelfTest(&out, map[string]any{}, []selfTestCheck{{Name: "tray", OK: true}}); code != desktopSelfTestOK {
		t.Fatalf("全部通过时退出码 = %d，期望 %d", code, desktopSelfTestOK)
	}
}

// 导出面：调用方只依赖 export.go，平台实现细节不能泄漏到 cmd 层。
func TestDesktopExportSurface(t *testing.T) {
	if New(desktopConfig{Version: "test"}).Enabled() {
		t.Skip("本构建带桌面端，导出面的 stub 断言不适用")
	}
	if !ModeRequested([]string{"--desktop"}) || ModeRequested([]string{"-desktop=false"}) {
		t.Fatal("ModeRequested 只应认显式开启写法")
	}
	if got := ConsoleURL("0.0.0.0:9000", ""); got != "http://127.0.0.1:9000/console/" {
		t.Fatalf("ConsoleURL = %q", got)
	}
	if handled, code := PrintAutostartIfRequested([]string{"-listen-addr", ":0"}, &bytes.Buffer{}, &bytes.Buffer{}); handled || code != 0 {
		t.Fatalf("无自启参数时不应接管：handled=%v code=%d", handled, code)
	}
	if handled, code := MaybeRunSelfTest([]string{"-listen-addr", ":0"}, &bytes.Buffer{}, &bytes.Buffer{}, "test"); handled || code != 0 {
		t.Fatalf("无自检参数时不应接管：handled=%v code=%d", handled, code)
	}
	ShowStartupError("标题", "正文")
	ShowNotice("标题", "正文")
}

// 自启开关的三种开启写法与三种关闭写法都要认。
func TestParseAutostartToggle(t *testing.T) {
	for _, value := range []string{"on", "true", "1"} {
		if on, ok := parseAutostartToggle(value); !ok || !on {
			t.Fatalf("parseAutostartToggle(%q) = (%v, %v)", value, on, ok)
		}
	}
	for _, value := range []string{"off", "false", "0"} {
		if on, ok := parseAutostartToggle(value); !ok || on {
			t.Fatalf("parseAutostartToggle(%q) = (%v, %v)", value, on, ok)
		}
	}
	if _, ok := parseAutostartToggle("yes"); ok {
		t.Fatal("未知值应判为无效")
	}
}

// 菜单文案是脚本/截图验收的共同契约。
func TestAutostartStateLabel(t *testing.T) {
	if autostartStateLabel(true) != "开启" || autostartStateLabel(false) != "关闭" {
		t.Fatal("自启状态文案不符合菜单契约")
	}
}

// 空数据目录必须在写系统配置之前挡下。
func TestApplyAutostartRejectsEmptyDataDir(t *testing.T) {
	if err := applyAutostart("  ", true); err == nil {
		t.Fatal("空数据目录应报错，不能静默写系统配置")
	}
}

// 显式目标应原样返回，不触发任何平台探测。
func TestResolveAutostartTargetsExplicit(t *testing.T) {
	if dataDir, exe, ok := resolveAutostartTargets("/tmp/cf2", "/tmp/cf2.exe", &bytes.Buffer{}); !ok || dataDir != "/tmp/cf2" || exe != "/tmp/cf2.exe" {
		t.Fatalf("显式目标 = (%q, %q, %v)", dataDir, exe, ok)
	}
}
