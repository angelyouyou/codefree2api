// firewall.go 处理 `-print-firewall-command`：把 UC-SEC-04 要用户执行的命令原样打出来。
//
// 设计依据：《设计与实现文档》§4.4、§15.4 UC-SEC-04。
//
// 为什么值得一个独立开关：这条命令出现在三个地方——启动告警、安装脚本、文档。如果三处
// 各写一份，改端口或改网段只改一处，另外两处就变成"看着对、跑起来不对"。把它做成
// 二进制的一个查询口（和 §9.7 的 `-print-autostart` 同一个思路），安装脚本与文档都从
// 同一个真相来源取文本；CI 里的 `scripts/check-firewall.py` 也直接执行这条输出，
// 于是"文档里的命令"与"能跑通的命令"不会再分家。
package main

import (
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"

	"codefree2api/internal/desktop"
)

// defaultFirewallPort 与默认 listen_addr 的端口保持一致（§4.4），避免"没传参数时
// 打印的命令和实际监听端口不一致"这种最难发现的坑。
const defaultFirewallPort = 7864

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
		value := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch {
		case arg == "-print-firewall-command" || arg == "--print-firewall-command":
			requested = true
		case arg == "-listen-addr" || arg == "--listen-addr":
			listenAddr = value()
		case strings.HasPrefix(arg, "-listen-addr=") || strings.HasPrefix(arg, "--listen-addr="):
			_, after, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			listenAddr = after
		case arg == "-port" || arg == "--port":
			portText = value()
		case strings.HasPrefix(arg, "-port=") || strings.HasPrefix(arg, "--port="):
			_, after, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			portText = after
		}
	}
	if !requested {
		return false, 0
	}

	port, err := firewallPort(listenAddr, portText)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return true, 2
	}
	advice, err := desktop.FirewallAdvice(port)
	if err != nil {
		fmt.Fprintf(stderr, "无法生成防火墙命令：%v\n", err)
		return true, 2
	}
	fmt.Fprintf(stdout, "# %s\n", advice.DisplayName)
	fmt.Fprintf(stdout, "%s\n", advice.Command)
	fmt.Fprintf(stdout, "# %s\n", advice.Note)
	return true, 0
}

// firewallPort 决定命令里该出现哪个端口。
//
// 单独拆出来是为了能测：解析规则里最容易出错的是"listen_addr 非法时该报错还是默默用默认值"。
// 这里选择报错——打印一条针对错误端口的命令，比什么都不打印更误导。
func firewallPort(listenAddr, portText string) (int, error) {
	if addr := strings.TrimSpace(listenAddr); addr != "" {
		_, portPart, err := net.SplitHostPort(addr)
		if err != nil {
			return 0, fmt.Errorf("listen_addr 需为 host:port 形式（如 0.0.0.0:7864），当前 %q", listenAddr)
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
