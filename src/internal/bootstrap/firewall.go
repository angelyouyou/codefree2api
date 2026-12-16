// firewall.go 处理 `-print-firewall-command`：把 TC-SEC-04 要用户执行的命令原样打出来。
//
// 设计依据：《设计与实现文档》§4.4、§15.4 TC-SEC-04。
//
// 为什么值得一个独立开关：这条命令出现在三个地方——启动告警、安装脚本、文档。如果三处
// 各写一份，改端口或改网段只改一处，另外两处就变成"看着对、跑起来不对"。把它做成
// 二进制的一个查询口（和 §9.7 的 `-print-autostart` 同一个思路），安装脚本与文档都从
// 同一个真相来源取文本；CI 里的 `scripts/gates/check-firewall.py` 也直接执行这条输出，
// 于是"文档里的命令"与"能跑通的命令"不会再分家。
package bootstrap

import (
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"

	"codefree2api/internal/platform"
	"codefree2api/internal/product"
)

// defaultFirewallPort 与默认 listen_addr 的端口保持一致（§4.4），避免"没传参数时
// 打印的命令和实际监听端口不一致"这种最难发现的坑。
const defaultFirewallPort = product.DefaultPort

// printFirewallCommandIfRequested 处理 `-print-firewall-command`。
//
// 只读参数、不加载配置：它的用途是给脚本/文档/告警取文案，配置坏了也应该能取。
// 端口来源优先级：`-listen-addr host:port` > `-port N` > 默认 7864。
func printFirewallCommandIfRequested(args []string, stdout, stderr io.Writer) (bool, int) {
	requested := false
	listenAddr := ""
	portText := ""
	for i := 0; i < len(args); i++ {
		arg := args[i]

		// 开关本身没有值：只认 `-print-firewall-command` / `--print-firewall-command`，
		// `-print-firewall-command=x` 仍按旧行为视为未请求。
		if _, hasValue, ok := matchFlag(arg, "print-firewall-command"); ok && !hasValue {
			requested = true
			continue
		}
		if value, ok := takeFlagValue(args, &i, "listen-addr"); ok {
			listenAddr = value
			continue
		}
		if value, ok := takeFlagValue(args, &i, "port"); ok {
			portText = value
		}
	}
	if !requested {
		return false, exitOK
	}

	port, err := firewallPort(listenAddr, portText)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return true, exitConfig
	}
	advice, err := platform.FirewallAdvice(port)
	if err != nil {
		fmt.Fprintf(stderr, "无法生成防火墙命令：%v\n", err)
		return true, exitConfig
	}
	fmt.Fprintf(stdout, "# %s\n", advice.DisplayName)
	fmt.Fprintf(stdout, "%s\n", advice.Command)
	fmt.Fprintf(stdout, "# %s\n", advice.Note)
	return true, exitOK
}

// firewallPort 决定命令里该出现哪个端口。
//
// 单独拆出来是为了能测：解析规则里最容易出错的是"listen_addr 非法时该报错还是默默用默认值"。
// 这里选择报错——打印一条针对错误端口的命令，比什么都不打印更误导。
func firewallPort(listenAddr, portText string) (int, error) {
	if addr := strings.TrimSpace(listenAddr); addr != "" {
		_, portPart, err := net.SplitHostPort(addr)
		if err != nil {
			return 0, fmt.Errorf("listen_addr 需为 host:port 形式（如 0.0.0.0:%d），当前 %q", defaultFirewallPort, listenAddr)
		}
		parsed, convErr := strconv.Atoi(portPart)
		if convErr != nil {
			return 0, fmt.Errorf("listen_addr 里的端口不是数字：%q", portPart)
		}
		return parsed, nil
	}
	if text := strings.TrimSpace(portText); text != "" {
		parsed, err := strconv.Atoi(text)
		if err != nil {
			return 0, fmt.Errorf("-port 需要数字，当前 %q", text)
		}
		return parsed, nil
	}
	return defaultFirewallPort, nil
}
