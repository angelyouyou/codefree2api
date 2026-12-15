// firewall_test.go 锁死两个平台的限流命令文案（TC-SEC-04）。
//
// 为什么要逐平台断言：这些字符串会被用户**原样粘贴**到终端里。写错一个参数
// （例如漏掉 -RemoteAddress 变成对全世界放行）不会让任何测试变红，只会让用户的
// 局域网端口暴露——所以每条都得有断言，包括"绝不能出现的东西"。
package platform

import (
	"strings"
	"testing"
)

// TestFirewallAdvice_TC_SEC_04 逐平台断言命令内容与方向性。
func TestFirewallAdvice_TC_SEC_04(t *testing.T) {
	cases := []struct {
		goos        string
		mustHave    []string
		mustNotHave []string
	}{
		{
			goos:     "windows",
			mustHave: []string{"New-NetFirewallRule", "-DisplayName \"CodeFree 2API (7864)\"", "-Direction Inbound", "-Action Allow", "-Protocol TCP", "-LocalPort 7864", "-RemoteAddress LocalSubnet", "-Profile Private"},
			// 负向对照：任何"放行全部来源/全部协议"的写法都不允许出现。
			mustNotHave: []string{"-RemoteAddress Any", "-Protocol Any", "-Profile Any", "netsh advfirewall"},
		},
		{
			goos:        "darwin",
			mustHave:    []string{"pfctl", "com.codefree2api", "pass in proto tcp from 192.168.0.0/16 to any port 7864", "pfctl -e"},
			mustNotHave: []string{"any to any"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.goos, func(t *testing.T) {
			assertFirewallAdvice(t, tc.goos, tc.mustHave, tc.mustNotHave)
		})
	}
}

// assertFirewallAdvice 校验单个平台生成的规则命令：名称、撤销说明、
// 必备片段、禁止片段与占位符五项。
func assertFirewallAdvice(t *testing.T, goos string, mustHave, mustNotHave []string) {
	t.Helper()
	advice, err := FirewallAdviceFor(goos, 7864)
	if err != nil {
		t.Fatalf("生成失败：%v", err)
	}
	if advice.DisplayName != "CodeFree 2API (7864)" {
		t.Fatalf("规则名应带端口便于用户识别，实际 %q", advice.DisplayName)
	}
	if !strings.Contains(advice.Note, "删除") && !strings.Contains(advice.Note, "撤销") {
		t.Fatalf("说明里必须写怎么撤销，否则用户只会上规则：%q", advice.Note)
	}
	assertCommandContains(t, advice.Command, mustHave)
	assertCommandOmits(t, advice.Command, mustNotHave)
	assertNoCommandPlaceholder(t, goos, advice.Command)
}

// assertCommandContains 断言命令包含每一条必备片段。
func assertCommandContains(t *testing.T, command string, wants []string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(command, want) {
			t.Fatalf("命令缺少 %q：\n%s", want, command)
		}
	}
}

// assertCommandOmits 断言命令不含任何危险写法（负向对照）。
func assertCommandOmits(t *testing.T, command string, bads []string) {
	t.Helper()
	for _, bad := range bads {
		if strings.Contains(command, bad) {
			t.Fatalf("命令里出现了危险写法 %q：\n%s", bad, command)
		}
	}
}

// assertNoCommandPlaceholder 断言命令不含「示例」占位符。注意 `<` 不能一概禁：
// macOS 的 heredoc（`<<'EOF'`）本身就有 `<<`——那条误判曾在 macOS runner 上把三平台的
// 打印路径测试打成红。先去掉 `<<` 再查剩余的 `<`。
func assertNoCommandPlaceholder(t *testing.T, goos, command string) {
	t.Helper()
	squeezed := strings.ReplaceAll(command, "<<", "")
	if strings.Contains(squeezed, "<") || strings.Contains(command, "…") {
		t.Fatalf("%s 命令含占位符，用户照抄会失败：\n%s", goos, command)
	}
}

// TestFirewallAdviceRejectsBadInput 是负向对照：非法端口/未知平台必须报错。
//
// 如果这里传什么都返回一条命令，脚本就会"验证"一条根本不成立的规则，
// 那比不验证更糟。
func TestFirewallAdviceRejectsBadInput(t *testing.T) {
	for _, port := range []int{0, -1, 65536} {
		if _, err := FirewallAdviceFor("windows", port); err == nil {
			t.Fatalf("端口 %d 应被拒绝", port)
		}
	}
	if _, err := FirewallAdviceFor("plan9", 7864); err == nil {
		t.Fatal("未知平台应报错，而不是给出一条跑不了的命令")
	} else if !strings.Contains(err.Error(), "plan9") {
		t.Fatalf("报错要带上平台名便于定位，实际 %v", err)
	}
}

// TestFirewallAdviceUsesHostGOOS 确认便捷入口读的是本机平台。
func TestFirewallAdviceUsesHostGOOS(t *testing.T) {
	advice, err := FirewallAdvice(7865)
	if err != nil {
		t.Fatalf("本机平台生成失败：%v", err)
	}
	if !strings.Contains(advice.Command, "7865") {
		t.Fatalf("端口没进命令：%s", advice.Command)
	}
}
