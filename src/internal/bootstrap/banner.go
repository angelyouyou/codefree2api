// banner.go 负责启动横幅与 -h/-version 这类"不进入服务循环"的分支。
//
// 横幅存在的意义不是好看，而是把"这次到底用了哪份配置"变成屏幕上的事实：
// 数据目录、配置文件、授权模式、以及所有配置告警都必须一眼可见（§4.5、SR-018-01）。

package bootstrap

import (
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strings"

	"codefree2api/internal/config"
	"codefree2api/internal/platform"
	"codefree2api/internal/product"
)

// preflight 处理 -h/--help 与 -version/--version；返回 handled 表示已处理完毕。
//
// 必须在 config.LoadWith 之前调用：配置文件损坏时仍然要能看帮助与版本，
// 否则用户会陷入"改不动配置、也看不到怎么改"的死循环。
func preflight(args []string, stdout io.Writer) (handled bool, code int) {
	for _, a := range args {
		switch a {
		case "-h", "--help", "-help":
			printUsage(stdout)
			return true, exitOK
		case "-version", "--version", "-v":
			fmt.Fprintf(stdout, "%s %s (%s/%s, %s)\n", product.BinaryName, version, runtime.GOOS, runtime.GOARCH, runtime.Version())
			return true, exitOK
		}
	}
	return false, exitOK
}

// printUsage 输出人工可读的参数说明。
//
// 参数列表与"环境变量对照"都由 config 包生成（config.WriteUsage / config.EnvSummary），
// 而不是在这里手抄一份：手抄必然漂移，本项目已因此漏过 -log-file / -api-key。
func printUsage(w io.Writer) {
	fmt.Fprintf(w, "%s —— 把 www.srdcloud.cn 的 CodeFree 能力转成 OpenAI / Anthropic / Responses API。\n\n", product.ProductID)
	fmt.Fprintf(w, "用法：\n  %s [选项]\n\n", product.BinaryName)
	config.WriteUsage(w)
	fmt.Fprint(w, "\n")
	fmt.Fprint(w, config.EnvSummary())
	fmt.Fprintf(w, `
示例：
  %s                              # 本机 127.0.0.1:%d 启动，控制台 http://127.0.0.1:%d/console/
  %s -data-dir ./data             # 把配置/授权/留档都放到指定目录
  %s -listen-addr 0.0.0.0:%d -api-key s3cret   # 对外暴露（务必配 api_key）
`, product.BinaryName, product.DefaultPort, product.DefaultPort,
		product.BinaryName, product.BinaryName, product.DefaultPort)
}

// listenDescription 把监听地址写成给人看的文案。
//
// `:0` 是"自动选端口"的写法（桌面端设置页选「自动」时用）。直接把
// http://127.0.0.1:0 打到横幅上，用户会以为地址坏了，所以换成一句说明，
// 实际端口在监听成功后的日志与控制台菜单里都有。
func listenDescription(addr string) string {
	if _, port, err := net.SplitHostPort(addr); err == nil && port == "0" {
		return "自动（由系统挑空闲端口，实际地址见日志或菜单「打开页面」）"
	}
	return "http://" + addr
}

// printBanner 打印启动信息与全部配置告警。
//
// 参数 cfg 必须已经通过 config.Validate（LoadWith 保证），因此这里的告警
// 就是"本次运行需要人注意的全部事项"，不需要在别处重复输出。
func printBanner(w io.Writer, cfg *config.Config, ver string) {
	line := strings.Repeat("─", 62)
	fmt.Fprintf(w, "%s\n", line)
	fmt.Fprintf(w, "%s %s  （%s/%s）\n", product.ProductID, ver, runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(w, "  监听      %s\n", listenDescription(cfg.ListenAddr))
	fmt.Fprintf(w, "  控制台    http://%s/console/\n", hostForURL(cfg.ListenAddr))
	fmt.Fprintf(w, "  数据目录  %s（来源：%s）\n", cfg.DataDir, cfg.Source(config.FieldDataDir))
	fmt.Fprintf(w, "  配置文件  %s\n", configFileDescription(cfg))
	fmt.Fprintf(w, "  授权模式  %s（来源：%s）\n", cfg.AuthMode, cfg.Source(config.FieldAuthMode))
	// auto 目前没有"导入本机 codefree-o 登录态"这一步（R-04），必须在这行下面明说，
	// 否则用户会以为 auto 会自己找到已登录的 codefree-o。
	if note := cfg.AuthModeNote(); note != "" {
		fmt.Fprintf(w, "  授权说明  %s\n", note)
	}
	fmt.Fprintf(w, "  上游基址  %s\n", cfg.BaseURL)
	fmt.Fprintf(w, "  并发上限  %d\n", cfg.MaxConcurrent)
	fmt.Fprintf(w, "  留档保留  %s（%s）\n", cfg.ResponseRetention, cfg.SQLitePath)
	fmt.Fprintf(w, "  日志      %s\n", cfg.LogFile)
	if cfg.GatewayAuthRequired() {
		fmt.Fprintf(w, "  网关鉴权  已开启（/v1 与控制台需 Bearer token）\n")
	} else {
		fmt.Fprintf(w, "  网关鉴权  未开启（仅建议本机使用；暴露到网络前请设置 api_key）\n")
	}
	fmt.Fprintf(w, "%s\n", line)

	for _, warn := range cfg.Warnings() {
		fmt.Fprintf(w, "⚠  %s\n", warn)
	}

	// TC-SEC-04：监听非回环时，把"该跑哪条防火墙命令"直接印在横幅里。
	//
	// 只写一句"请用防火墙限制来源"是不够的：用户不知道具体该跑什么，于是要么忽略，
	// 要么从网上抄一条把端口对全世界放行的规则。这里打印的文本与
	// `-print-firewall-command` 是同一份（同一个函数生成），安装脚本、文档、告警
	// 三处不会各说一套。
	if host, port, exposed := cfg.ExposedToNetwork(); exposed {
		if advice, err := platform.FirewallAdvice(port); err == nil {
			fmt.Fprintf(w, "⚠  已监听非回环地址 %s：控制台与 /v1 对网络可达。建议先限制来源：\n", host)
			fmt.Fprintf(w, "     %s\n", indentLines(advice.Command, "     "))
			fmt.Fprintf(w, "     （%s）\n", advice.Note)
		}
	}
}

// indentLines 给多行命令的续行补缩进：macOS 那条是 heredoc，不缩进会顶格糊在横幅左边，
// 用户复制时容易只选中第一行。
func indentLines(text, prefix string) string {
	return strings.ReplaceAll(text, "\n", "\n"+prefix)
}

// configFileDescription 描述配置来源：文件路径 + 是否真的读到了文件。
//
// 这一行最容易被误读：用户以为 "配置文件=/x/config.yaml" 就一定读到了，
// 实际上不存在时是"使用默认值"。因此把缺失状态显式写出来。
func configFileDescription(cfg *config.Config) string {
	if cfg.ConfigFile == "" {
		return "（未指定，使用默认值）"
	}
	if _, err := os.Stat(cfg.ConfigFile); err != nil {
		return cfg.ConfigFile + "（不存在，使用默认值）"
	}
	return cfg.ConfigFile + "（已加载）"
}

// hostForURL 把监听地址转成可在浏览器打开的 host:port。
//
// 监听 0.0.0.0 / :: 时不能直接拼进 URL（浏览器会当作无效地址），改用 127.0.0.1，
// 因为控制台本来就是本机访问用的。
func hostForURL(listenAddr string) string {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return listenAddr
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}
