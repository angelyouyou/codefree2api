// setup_http.go 提供 `/setup.sh` 与 `/setup.ps1` 两个下载端点（设计文档 §8.2）。
//
// 安全要点：**只允许本机来源**。这两个脚本会被 `curl | bash` / `irm | iex` 直接执行，
// 若任意 Host 都能取到一份"把 base_url 指向攻击者 IP"的脚本，就是把一键接入
// 变成了远程代码注入的入口（TC-SEC-03）。
package api

import (
	"net"
	"net/http"
	"strconv"
	"strings"

	"codefree2api/internal/product"
	"codefree2api/internal/setup"
)

// setupContentType 按脚本语言给出 Content-Type；统一带 charset 便于浏览器预览。
var setupContentType = map[string]string{
	setup.ShName: "text/x-shellscript; charset=utf-8",
	setup.PSName: "text/plain; charset=utf-8",
}

// handleSetupSh 下发 POSIX 安装器。
func (s *Server) handleSetupSh(w http.ResponseWriter, r *http.Request) {
	s.serveSetupScript(w, r, setup.ShName)
}

// handleSetupPS 下发 PowerShell 安装器。
func (s *Server) handleSetupPS(w http.ResponseWriter, r *http.Request) {
	s.serveSetupScript(w, r, setup.PSName)
}

// serveSetupScript 校验来源、渲染默认地址并写出脚本。
func (s *Server) serveSetupScript(w http.ResponseWriter, r *http.Request, name string) {
	host := requestHostOnly(r.Host)
	if !s.validSetupHost(host) {
		// 用 403 而不是 404：让用户知道"服务在，但拒绝从这里生成"，
		// 否则会被误读为网关没启动。
		s.writeError(w, http.StatusForbidden, "setup_host_rejected",
			"只允许通过本机地址获取接入脚本；请用 http://127.0.0.1:"+s.portHint()+" 访问")
		return
	}
	origin := "http://" + r.Host
	if r.TLS != nil {
		origin = "https://" + r.Host
	}
	script, err := setup.Render(name, origin)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "setup_render_failed", err.Error())
		return
	}

	h := w.Header()
	h.Set("Content-Type", setupContentType[name])
	// 作为附件下载：浏览器直接打开看到源码比执行更安全，也方便用户先审阅。
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(script)
}

// validSetupHost 判断 Host 是否为本机来源。
//
// 允许 localhost / 回环 IP，以及配置里显式监听的**非通配**主机名：
// 有人会把网关绑到内网地址供同机容器 target，此时 Host 就是那个地址。
func (s *Server) validSetupHost(host string) bool {
	if host == "" {
		return false
	}
	if isLoopbackName(host) {
		return true
	}
	if s.opts.Config == nil {
		return false
	}
	listenHost := requestHostOnly(s.opts.Config.ListenAddr)
	if listenHost == "" || listenHost == "0.0.0.0" || listenHost == "::" {
		// 通配监听时，除了回环之外没有"可信主机名"可依据。
		return false
	}
	return strings.EqualFold(host, listenHost)
}

// isLoopbackName 识别 localhost 与回环字面量。
func isLoopbackName(host string) bool {
	host = strings.ToLower(strings.Trim(host, "[]"))
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// requestHostOnly 去掉 Host 里的端口，返回小写主机名。
func requestHostOnly(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		return strings.ToLower(host)
	}
	// 没有端口（或 IPv6 字面量未加方括号）时直接按主机处理。
	return strings.ToLower(strings.Trim(raw, "[]"))
}

// portHint 返回当前监听端口，用于错误文案里的可操作指引。
func (s *Server) portHint() string {
	if s.opts.Config == nil || s.opts.Config.ListenAddr == "" {
		return strconv.Itoa(product.DefaultPort)
	}
	if _, port, err := net.SplitHostPort(s.opts.Config.ListenAddr); err == nil && port != "" {
		return port
	}
	return strconv.Itoa(product.DefaultPort)
}
