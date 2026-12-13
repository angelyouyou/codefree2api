// firewall.go 生成"把监听端口限制在可信网络"的命令，服务于 UC-SEC-04。
//
// 设计依据：《设计与实现文档》§4.4 安全基线、§15.4 UC-SEC-04、RTM IR-015。
//
// 为什么不在进程里做 IP 过滤：UC-SEC-04 的验收口径是「功能可用但告警提示；文档明示需
// 防火墙/反代」，不是「进程内拦包」。把「谁能访问」做成应用层开关有三个具体坏处：
// 策略藏进配置项，用户在系统防火墙里看不到它；Windows 防火墙 / pf / ufw 的规则模型差得
// 很远，同一语义要维护三套还要和用户既有规则打架；出问题时无法用系统工具排查。
//
// 所以这里只做一件**能被机器验证**的事：给出恰好一条可直接粘进终端的命令。
// 告警文案、安装脚本、文档三处都引用同一份文本（`-print-firewall-command` 的输出），
// 不各写一份然后漂移——与 §5.5.5 的私有权限、§9.7 的自启是同一种做法。
package desktop

import (
	"fmt"
	"runtime"
)

// FirewallCommand 是一条"限制来源"的防火墙命令及其说明。
type FirewallCommand struct {
	// DisplayName 是规则名，用来让用户之后能认出并删除它（Windows 的 -DisplayName、
	// pf anchor 名、ufw 的 comment 都用它）。
	DisplayName string
	// Command 可直接粘贴到终端执行；本进程只打印，不执行。
	Command string
	// Note 用一句话说明"这条命令到底放行了谁"，避免用户以为它放开了全部来源。
	Note string
}

// firewallRuleName 是规则名的稳定前缀：告警、安装脚本、卸载说明都靠它认回自己那条规则。
const firewallRuleName = "CodeFree 2API"

// trustedCIDR 是默认放行来源：只限私有网段，公网地址一律不放行。
//
// 选 /16 而不是具体的网卡网段，是因为家用路由常见 192.168.0.0/16 下的任意 /24，
// 而把公网来源写进"默认建议"等于教用户开门。
const trustedCIDR = "192.168.0.0/16"

// FirewallAdviceFor 按目标平台生成命令。
//
// 入参用 goos 字符串而不是 runtime.GOOS，是为了让三个平台的文案都能在本机单元测试里
// 断言——否则只有当前平台那一条能被测到，另外两条永远是"写完没跑过"。
func FirewallAdviceFor(goos string, port int) (FirewallCommand, error) {
	if port <= 0 || port > 65535 {
		return FirewallCommand{}, fmt.Errorf("端口必须在 1~65535 之间，当前 %d", port)
	}
	name := fmt.Sprintf("%s (%d)", firewallRuleName, port)
	switch goos {
	case "windows":
		// -Profile Private + -RemoteAddress LocalSubnet：只对"专用网络里的本子网"放行。
		// 公网与"公用网络"都不在放行范围，这与 UC-CFG-02 的告警口径一致。
		return FirewallCommand{
			DisplayName: name,
			Command: fmt.Sprintf(
				`New-NetFirewallRule -DisplayName "%s" -Direction Inbound -Action Allow `+
					`-Protocol TCP -LocalPort %d -RemoteAddress LocalSubnet -Profile Private`,
				name, port),
			Note: "只放行专用网络里本子网的入站 TCP，公网地址与公用网络不受影响；" +
				"删除规则用 Remove-NetFirewallRule -DisplayName \"" + name + "\"",
		}, nil
	case "darwin":
		// macOS 默认不启用 pf。锚点写法保证只加载我们这条，不动用户既有规则；
		// 启用 pf 单独一步，因为它是全局开关。
		return FirewallCommand{
			DisplayName: name,
			Command: fmt.Sprintf(
				"sudo pfctl -a com.codefree2api -f - <<'EOF'\n"+
					"pass in proto tcp from %s to any port %d\n"+
					"EOF\n"+
					"sudo pfctl -e", trustedCIDR, port),
			Note: "把规则装进独立锚点 com.codefree2api，只放行 " + trustedCIDR +
				" 到本端口的入站 TCP。撤销用 sudo pfctl -a com.codefree2api -F rules；" +
				"若 /etc/pf.conf 未引用该锚点，需按 Apple 文档在主规则集里加一行",
		}, nil
	case "linux":
		return FirewallCommand{
			DisplayName: name,
			Command: fmt.Sprintf(
				`sudo ufw allow from %s to any port %d proto tcp comment '%s'`,
				trustedCIDR, port, name),
			Note: "只放行 " + trustedCIDR + " 到本端口的入站 TCP；撤销用 sudo ufw delete allow from " +
				trustedCIDR + fmt.Sprintf(" to any port %d proto tcp", port),
		}, nil
	}
	return FirewallCommand{}, fmt.Errorf("不支持的平台 %q：当前只有 windows / darwin / linux 三份命令", goos)
}

// FirewallAdvice 是本机平台的命令，等价于 FirewallAdviceFor(runtime.GOOS, port)。
func FirewallAdvice(port int) (FirewallCommand, error) {
	return FirewallAdviceFor(runtime.GOOS, port)
}
