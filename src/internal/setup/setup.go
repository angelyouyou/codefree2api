// setup.go 把一键接入脚本作为资源嵌入二进制，并按实际监听地址改写默认网关地址。
//
// 为什么嵌入而不是运行时读文件：用户是 `curl .../setup.sh | bash` 直接执行，
// 单文件二进制（含 macOS .app / Windows 单 exe）里没有源码树可读。
//
// 只做一处参数化：脚本里的默认网关地址。其余逻辑（备份清单、原子替换、
// 守护进程重启）保持在脚本里——它们需要宿主 shell 能力，搬进 Go 反而更难维护。
package setup

import (
	"embed"
	"fmt"
	"strconv"
	"strings"

	"codefree2api/internal/product"
)

// 脚本资源名（与 assets/ 下的文件名一致）。
const (
	// ShName 是 POSIX 安装器的资源名。
	ShName = "setup.sh"
	// PSName 是 PowerShell 安装器的资源名。
	PSName = "setup.ps1"
)

// defaultOrigin 是两份脚本里硬编码的默认网关地址。
//
// 它与 config 的默认监听地址一致（127.0.0.1:7864）；
// 服务端渲染时会替换成实际地址，所以这里只作为"替换锚点"存在。
var defaultOrigin = "http://127.0.0.1:" + strconv.Itoa(product.DefaultPort)

// assets 是嵌入的安装器脚本。
//
//go:embed assets/setup.sh assets/setup.ps1
var assets embed.FS

// Script 返回未改写默认地址的原始脚本（测试与文档对拍用）。
func Script(name string) ([]byte, error) {
	raw, err := assets.ReadFile("assets/" + name)
	if err != nil {
		return nil, fmt.Errorf("读取内嵌脚本 %s 失败：%w", name, err)
	}
	return raw, nil
}

// Render 返回把默认网关地址替换为 origin 的脚本。
//
// origin 由调用方校验（必须是本机回环地址），这里只拒绝空值，
// 避免生成 `DEFAULT_ORIGIN=”` 这种"看起来成功、跑起来连不上"的脚本。
func Render(name, origin string) ([]byte, error) {
	origin = strings.TrimRight(strings.TrimSpace(origin), "/")
	if origin == "" {
		return nil, fmt.Errorf("网关地址为空，无法生成 %s", name)
	}
	raw, err := Script(name)
	if err != nil {
		return nil, err
	}
	text := string(raw)
	var anchor, replacement string
	switch name {
	case ShName:
		// 只替换默认值那一行，保留脚本其余部分的引号风格。
		anchor = "DEFAULT_ORIGIN='" + defaultOrigin + "'"
		replacement = "DEFAULT_ORIGIN='" + origin + "'"
	case PSName:
		anchor = "$defaultOrigin = '" + defaultOrigin + "'"
		replacement = "$defaultOrigin = '" + origin + "'"
	default:
		return nil, fmt.Errorf("未知安装器脚本：%s", name)
	}
	// 用 Contains 判断锚点是否存在，而不是比较替换结果：
	// 请求地址恰好等于默认地址时替换结果与原文件相同，比较法会误判为"锚点缺失"。
	if !strings.Contains(text, anchor) {
		return nil, fmt.Errorf("脚本里没有找到默认地址锚点（%s），拒绝生成半成品", anchor)
	}
	return []byte(strings.Replace(text, anchor, replacement, 1)), nil
}

// Names 返回全部可下发的脚本名（供路由注册与文档校验使用）。
func Names() []string { return []string{ShName, PSName} }
