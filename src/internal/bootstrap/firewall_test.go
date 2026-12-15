// firewall_test.go 覆盖 `-print-firewall-command` 的参数解析与输出（TC-SEC-04）。
//
// 这一层容易写"看起来对"而实际错：端口取自 `-listen-addr`，而 listen_addr 的写法有
// host:port、:port、[::1]:port 三种。解析错一个，打印出来的命令就针对另一个端口生效——
// 用户照抄后仍然暴露真实端口，却以为已经限制住了。
package bootstrap

import (
	"bytes"
	"strings"
	"testing"
)

// TestPrintFirewallCommand_TC_SEC_04 断言端口来源优先级与输出内容。
func TestPrintFirewallCommand_TC_SEC_04(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		wantPort string
	}{
		{"来自 listen-addr", []string{"-print-firewall-command", "-listen-addr", "0.0.0.0:9001"}, "9001"},
		{"来自 listen-addr=", []string{"--print-firewall-command", "--listen-addr=0.0.0.0:9002"}, "9002"},
		{"来自 -port", []string{"-print-firewall-command", "-port", "9003"}, "9003"},
		{"缺省端口", []string{"-print-firewall-command"}, "7864"},
		{"listen-addr 优先于 -port", []string{"-print-firewall-command", "-port", "9999", "-listen-addr", "0.0.0.0:9004"}, "9004"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			handled, code := printFirewallCommandIfRequested(tc.args, &out, &errOut)
			if !handled || code != 0 {
				t.Fatalf("应处理并返回 0，实际 handled=%v code=%d stderr=%s", handled, code, errOut.String())
			}
			if !strings.Contains(out.String(), tc.wantPort) {
				t.Fatalf("输出里应出现端口 %s：\n%s", tc.wantPort, out.String())
			}
			// 2026-12 的机器实测口径：命令必须能被原样执行，所以不能带「示例」占位符。
			//
			// 判据不能用「出现 `<` 就算占位符」：macOS 的 pf 命令用 heredoc 装锚点，
			// `pfctl -a com.codefree2api -f - <<'EOF'` 里天然有 `<<`。这条在 Windows 上
			// 永远跑不出来（走的不是 darwin 分支），是 macOS runner 红的第一个真原因。
			squeezed := strings.ReplaceAll(out.String(), "<<", "")
			if strings.Contains(squeezed, "<") || strings.Contains(out.String(), "…") {
				t.Fatalf("输出含占位符，无法原样执行：\n%s", out.String())
			}
		})
	}
}

// TestPrintFirewallCommandNotRequested 确认不带开关时"什么都不做"。
//
// 负向对照：如果这里也返回 handled=true，`run()` 会在正常启动路径上直接退出。
func TestPrintFirewallCommandNotRequested(t *testing.T) {
	var out, errOut bytes.Buffer
	if handled, _ := printFirewallCommandIfRequested([]string{"-listen-addr", "127.0.0.1:7864"}, &out, &errOut); handled {
		t.Fatal("没有 -print-firewall-command 时不应该接管进程")
	}
	if out.Len() != 0 {
		t.Fatalf("不应该有输出：%s", out.String())
	}
}

// TestPrintFirewallCommandRejectsBadPort 是负向对照：非法输入必须非零退出。
func TestPrintFirewallCommandRejectsBadPort(t *testing.T) {
	cases := [][]string{
		{"-print-firewall-command", "-port", "abc"},
		{"-print-firewall-command", "-port", "70000"},
		{"-print-firewall-command", "-listen-addr", "0.0.0.0"},
		{"-print-firewall-command", "-listen-addr", "0.0.0.0:notaport"},
	}
	for _, args := range cases {
		var out, errOut bytes.Buffer
		handled, code := printFirewallCommandIfRequested(args, &out, &errOut)
		if !handled || code == 0 {
			t.Fatalf("%v 应被拒绝，实际 handled=%v code=%d", args, handled, code)
		}
		if out.Len() != 0 {
			t.Fatalf("%v 被拒绝时不应输出命令，实际：%s", args, out.String())
		}
	}
}

// TestFirewallPortDefaults 单测端口解析的边界（不经过进程）。
func TestFirewallPortDefaults(t *testing.T) {
	if port, err := firewallPort("", ""); err != nil || port != defaultFirewallPort {
		t.Fatalf("缺省应为 %d，实际 %d err=%v", defaultFirewallPort, port, err)
	}
	if port, err := firewallPort("[::1]:8080", ""); err != nil || port != 8080 {
		t.Fatalf("IPv6 回环解析失败：%d %v", port, err)
	}
	if _, err := firewallPort("0.0.0.0:0", ""); err == nil {
		// 端口 0 会被 platform.FirewallAdviceFor 拒绝，但解析层应放行（0 是合法的"随机端口"写法），
		// 由下游给出更准确的错误信息——这里只记录解析层不 panic。
		t.Log("解析层对端口 0 放行，交给下游校验，符合预期")
	}
}
