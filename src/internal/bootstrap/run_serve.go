// run_serve.go 承载服务循环：组装 HTTP 层、占用端口、起后台任务、起桌面端，
// 以及"等退出原因 → 优雅关闭 → 等后台任务收尾"的收尾流程。
//
// 与 run_startup.go 的分界线是"是否已经开始对外服务"：bootstrap 里任何一步失败都
// 不会留下监听器；本文件的代码只在服务已可对外响应之后运行（端口占用失败除外）。
package bootstrap

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"codefree2api/internal/api"
	"codefree2api/internal/config"
	"codefree2api/internal/desktopapp"
	"codefree2api/internal/logging"
	"codefree2api/internal/model"
	"codefree2api/internal/product"
	"codefree2api/internal/settings"
	"codefree2api/internal/store"
	"codefree2api/internal/upstream"
)

// serve 启动 HTTP 层与后台任务，然后把主流程交给"等待退出原因"。
//
// 启动顺序是行为的一部分：先组装 api、再 Listen、最后才 Serve；
// 只有先 Listen 才能把端口冲突变成带端口号的可读提示（TC-OPS-04）。
func (a *application) serve() int {
	// 6) 组装 HTTP 层。数据库状态由 store.Ping 实时决定，因此 /healthz 能如实返回 200。
	srv, done, code := buildAPIServer(a)
	if done {
		return code
	}

	// 7) 先占端口，把"端口冲突"变成能读懂的一句话；桌面端未显式指定端口时自动换空闲端口。
	ln, done, code := listenForService(a.cfg, a.lg, a.stderr, desktopShellEnabled && !listenAddrExplicit(a.args))
	if done {
		return code
	}
	a.apiSrv = srv
	a.srvMu.Lock()
	a.listenAddr = ln.Addr().String()
	a.server = newHTTPServer(srv)
	a.srvMu.Unlock()
	a.serveErr = make(chan error, 1)

	// 8.1) 过期留档清理：启动先清一次，之后每小时一次，退出时随 ctx 结束。
	a.cleanupDone = startRetentionCleanup(a.ctx, a.st, a.cfg, a.lg)

	// 8.2) 目录定期刷新：每小时一次。上游目录变化（新增模型/改窗口）不需要重启网关；
	//      失败只告警——继续用旧目录比让 /v1/models 变空更安全。
	a.catalogDone = startCatalogRefresh(a.ctx, a.up, a.catalog, a.lg)

	a.serveListener(a.server, ln)

	logServiceStarted(a, ln)
	fmt.Fprintf(a.stdout, "已开始监听 %s（Ctrl+C 停止）\n", ln.Addr().String())
	// 机器可读的一行：打包后的 launcher 脚本据此打开真正在用的端口（自动端口时尤其重要），
	// 而不是写死 7864。人类读的输出上一行已经有了，这一行是给脚本的。
	fmt.Fprintf(a.stdout, "console_url=%s\n", desktopapp.ConsoleURL(ln.Addr().String(), ""))

	// 8.3) 桌面端（形态 B）：只有带 GUI 的构建才会真的起托盘/菜单栏。
	//      退出走独立 channel 而不是复用 ctx：托盘退出要让日志写明"是用户点的退出"，
	//      与收到信号的处理路径分开，排障时才能区分。
	desk, quit, quitFn, consoleAddr := newDesktopShell(a, ln.Addr().String())
	a.srvMu.Lock()
	a.desk = desk
	a.srvMu.Unlock()
	a.quit = quit
	return runDesktopOrAwait(desk, a, quitFn, consoleAddr)
}

// listenForService 监听配置地址；桌面端未显式指定端口且默认端口被占用时自动分配空闲端口，
// 其余情况打印冲突提示并退出。
func listenForService(cfg *config.Config, lg *logging.Logger, stderr io.Writer, allowPortFallback bool) (ln net.Listener, done bool, code int) {
	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		addrInUse := isAddrInUse(err)
		if addrInUse && allowPortFallback {
			if fallbackLn, fbErr := listenFallbackPort(cfg.ListenAddr); fbErr == nil {
				lg.Warn("默认端口已被占用，桌面端自动分配空闲端口",
					"wanted", cfg.ListenAddr,
					"actual", fallbackLn.Addr().String(),
				)
				return fallbackLn, false, exitOK
			}
		}
		lg.Error("监听失败", "listen_addr", cfg.ListenAddr, "addr_in_use", addrInUse, "err", err)
		fmt.Fprintf(stderr, "监听 %s 失败：%v\n", cfg.ListenAddr, err)
		if addrInUse {
			fmt.Fprintf(stderr, "提示：端口已被占用，可能已有实例在运行；用 -listen-addr 换端口或先结束旧进程。\n")
			reportListenerPID(cfg.ListenAddr, stderr)
			if desktopShellEnabled {
				msg := fmt.Sprintf("监听 %s 失败：端口已被占用。\n请关闭占用该端口的程序，或改用其他端口后重试。", cfg.ListenAddr)
				if pid, pidErr := listenerPID(cfg.ListenAddr); pidErr == nil {
					msg += fmt.Sprintf("\n\n当前占用进程 PID：%d", pid)
				}
				desktopapp.ShowStartupError(product.DisplayName+" 启动失败", msg)
			}
		}
		return nil, true, exitConfig
	}
	return ln, false, exitOK
}

// listenFallbackPort 在原端口被占用时依次尝试后续 10 个端口，最后回退到系统随机空闲端口（:0）。
func listenFallbackPort(listenAddr string) (net.Listener, error) {
	host, portStr, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return nil, err
	}
	if port, convErr := strconv.Atoi(portStr); convErr == nil && port > 0 {
		for offset := 1; offset <= 10; offset++ {
			candidate := port + offset
			if candidate > 65535 {
				break
			}
			if ln, listenErr := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(candidate))); listenErr == nil {
				return ln, nil
			}
		}
	}
	return net.Listen("tcp", net.JoinHostPort(host, "0"))
}

// reportListenerPID 打印占用端口的 PID；查不到（lsof 缺失、权限不足等）就少这一行，不编造。
//
// 只说"被占用"等于把定位工作丢回给用户（TC-OPS-04），所以能查到就一直说到 PID。
func reportListenerPID(listenAddr string, stderr io.Writer) {
	pid, pidErr := listenerPID(listenAddr)
	if pidErr != nil {
		return
	}
	fmt.Fprintf(stderr, "      占用者：PID %d（确认是本程序旧实例后再结束它，别误杀别的服务）。\n", pid)
}

// newHTTPServer 按进程级超时构造 http.Server。
//
// http.Server 自身的错误（TLS 握手失败、连接异常）走标准库 log，
// 由 cmd 统一重定向到同一文件，避免出现"第二份日志没人知道在哪"。
func newHTTPServer(srv *api.Server) *http.Server {
	return &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          nil,
	}
}

// logServiceStarted 记录"已开始服务"的关键字段（含实际监听地址，便于 -listen-addr :0）。
func logServiceStarted(app *application, ln net.Listener) {
	app.lg.Info("服务已启动",
		"listen_addr", ln.Addr().String(),
		"version", version,
		"auth_mode", string(app.cfg.AuthMode),
		"database", "ok",
	)
}

// startRetentionCleanup 启动时清一次过期留档，并起一个按 cleanupInterval 触发的清理协程。
//
// 用 ticker 而不是"只在启动时清"：长期运行的网关不能只在重启时才回收空间。
// 反过来，只在 ticker 上清也不对：停机一周后再启动，库里躺着的是早就该删的行，
// 而用户要等满一小时才看到体积下降（SR-010-02）。两件事都要做。
// 清理失败只告警：留档清理不该拖垮正在服务的网关。
func startRetentionCleanup(ctx context.Context, st *store.Store, cfg *config.Config, lg *logging.Logger) <-chan struct{} {
	if n, err := st.Cleanup(ctx, cfg.ResponseRetention); err != nil {
		lg.Warn("启动清理过期留档失败", "err", err)
	} else if n > 0 {
		lg.Info("启动已清理过期留档", "deleted", n)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(cleanupInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// 单次清理失败只告警：留档清理不该拖垮正在服务的网关。
				if _, err := st.Cleanup(ctx, cfg.ResponseRetention); err != nil {
					lg.Warn("清理过期留档失败", "err", err)
				}
			}
		}
	}()
	return done
}

// startCatalogRefresh 起一个按 catalogRefreshInterval 触发的目录刷新协程。
//
// 同步有独立的超时：离线环境下 DNS 可能挂很久，不能让刷新协程被一次同步卡死。
// 失败只告警——继续用旧目录比让 /v1/models 变空更安全。
func startCatalogRefresh(ctx context.Context, up *upstream.Client, catalog *model.Catalog, lg *logging.Logger) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(catalogRefreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				refreshCtx, cancel := context.WithTimeout(ctx, catalogSyncTimeout)
				if n, err := syncCatalog(refreshCtx, up, catalog, lg); err != nil {
					lg.Warn("定期模型目录同步失败，保留现有目录", "err", err, "models", catalog.Len())
				} else {
					lg.Info("模型目录已刷新", "models", n)
				}
				cancel()
			}
		}
	}()
	return done
}

// serveListener 在后台启动 hs.Serve(ln)；仅当 hs 仍是当前活动服务器时才把退出错误送入 serveErr，
// 避免热切换端口关闭旧服务器时误触发整个进程退出。
func (a *application) serveListener(hs *http.Server, ln net.Listener) {
	go func() {
		err := hs.Serve(ln)
		a.srvMu.RLock()
		isCurrent := a.server == hs
		a.srvMu.RUnlock()
		if isCurrent && a.serveErr != nil {
			select {
			case a.serveErr <- err:
			default:
			}
		}
	}()
}

// switchListenPort 在线切换监听端口：先绑定新端口成功，再切换活动服务器并延迟优雅关闭旧端口，
// 保证当前设置请求的 HTTP 响应先完整写回浏览器。
func (a *application) switchListenPort(next settings.Settings) (string, error) {
	if !desktopShellEnabled || a.apiSrv == nil {
		return "", fmt.Errorf("当前运行形态不支持在线切换端口")
	}
	ln, err := net.Listen("tcp", next.ListenAddr())
	if err != nil {
		return "", err
	}
	newAddr := ln.Addr().String()
	newSrv := newHTTPServer(a.apiSrv)

	a.srvMu.Lock()
	oldSrv := a.server
	a.server = newSrv
	a.listenAddr = newAddr
	desk := a.desk
	a.srvMu.Unlock()

	a.serveListener(newSrv, ln)
	if desk != nil {
		desk.SetConsoleURL(desktopapp.ConsoleURL(newAddr, ""))
	}
	a.lg.Info("服务端口已热切换", "listen_addr", newAddr)

	if oldSrv != nil {
		go func() {
			time.Sleep(150 * time.Millisecond)
			ctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
			defer cancel()
			_ = oldSrv.Shutdown(ctx)
		}()
	}
	return newAddr, nil
}

// currentListenAddr 线程安全地读取当前实际监听地址。
func (a *application) currentListenAddr() string {
	a.srvMu.RLock()
	defer a.srvMu.RUnlock()
	return a.listenAddr
}

// currentServer 返回当前活动的 http.Server。
func (a *application) currentServer() *http.Server {
	a.srvMu.RLock()
	defer a.srvMu.RUnlock()
	return a.server
}

// newDesktopShell 按运行时状态创建桌面端，并返回退出通道与"请求退出"函数。
//
// 外壳创建失败不影响服务：newDesktop 的实现负责内部降级并打印警告，这里不做 nil 判断。
// 显式要桌面形态却落到 stub 时必须说出来，不能让用户以为托盘在后台。
func newDesktopShell(app *application, listenAddr string) (desk desktopapp.Shell, quit <-chan struct{}, quitFn func(), consoleAddr string) {
	consoleAddr = desktopapp.ConsoleURL(listenAddr, "")
	desk = desktopapp.New(desktopapp.Config{
		ConsoleURL: consoleAddr,
		DataDir:    app.cfg.DataDir,
		LogPath:    app.cfg.LogFile,
		AuthStatus: currentAuthStatus(app),
		Autostart:  desktopapp.AutostartEnabled(app.cfg.DataDir),
		Version:    version,
	})
	if !desk.Enabled() && desktopapp.ModeRequested(app.args) {
		fmt.Fprintf(app.stderr, "提示：本构建不含桌面端（需要 -tags desktop 且 Windows），已按无界面方式运行；控制台：%s\n", consoleAddr)
	}
	quitCh := make(chan struct{})
	var quitOnce sync.Once
	return desk, quitCh, func() { quitOnce.Do(func() { close(quitCh) }) }, consoleAddr
}

// currentAuthStatus 读取授权管理器的当前状态（菜单与授权状态的唯一真相来源）。
// manager 未装配（仅测试路径）时才退回启动快照。
func currentAuthStatus(app *application) string {
	if app.aud.manager == nil {
		return string(app.aud.status.Status)
	}
	return string(app.aud.manager.Status().Status)
}
