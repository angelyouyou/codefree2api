// run.go 负责进程的装配与生命周期：解析参数 → 加载配置 → 打印横幅 → 监听 →
// 处理信号 → 优雅关闭。所有"能失败"的步骤都在这里返回可读错误与确定的退出码。
//
// 为什么先 net.Listen 再 http.Serve：端口被占用是双平台最常见的启动失败，
// 只有先 Listen 才能把 "address already in use" 换成带端口的可读提示，
// 而不是让 http.ListenAndServe 返回一个被包了一层的错误（UC-OPS-04）。

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"codefree2api/internal/api"
	"codefree2api/internal/auth"
	"codefree2api/internal/config"
	"codefree2api/internal/logging"
	"codefree2api/internal/model"
	"codefree2api/internal/platform"
	"codefree2api/internal/store"
	"codefree2api/web/console"
)

// 进程级超时与退出码常量。
const (
	// shutdownGrace 是优雅关闭的等待上限；超出后强制关闭（UC-OPS-01 要求 ≤10s）。
	shutdownGrace = 10 * time.Second
	// readHeaderTimeout 防止慢速请求头攻击（本机场景影响小，但默认值不应是无限制）。
	readHeaderTimeout = 10 * time.Second
	// idleTimeout 让 keep-alive 连接在空闲后回收，避免控制台标签页长期占连接。
	idleTimeout = 120 * time.Second
	// cleanupInterval 是过期留档的清理间隔（1 小时）。
	cleanupInterval = time.Hour

	// catalogRefreshInterval 是模型目录的定期刷新间隔（1 小时）。
	// 上游目录变动不频繁，1 小时足够新模型在当天可用，也不会给上游添麻烦。
	catalogRefreshInterval = time.Hour

	// catalogSyncTimeout 是单次目录同步的上限。离线环境下 DNS 可能挂很久，
	// 给它 20s 就够；超时只意味着这一轮同步放弃，不影响服务。
	catalogSyncTimeout = 20 * time.Second
	// localAuthImportTimeout 是"导入本机 codefree-o 登录态"的上限：两次网络往返
	// （读文件是本地操作，换令牌要打上游），给 15s 足够；超时按导入失败降级到 oauth。
	localAuthImportTimeout = 15 * time.Second

	// exitOK 正常退出；exitRuntime 运行期错误；exitConfig 配置或监听失败。
	exitOK      = 0
	exitRuntime = 1
	exitConfig  = 2
)

// notifyContext 是 signal.NotifyContext 的可替换入口，仅供测试注入"立即完成"的信号源。
//
// 生产路径永远是标准库实现；测试里换成可控 context 后，就能在进程内完整走一遍
// "监听 → 收到信号 → 优雅关闭 → 返回 0"而无需真的发送 OS 信号（Windows 上尤其难做）。
var notifyContext = signal.NotifyContext

// newSingleton 是单实例锁的构造入口，仅供测试替换。
//
// 为什么需要这个接缝：Windows 的命名互斥体是**按登录会话**命名的（`Local\codefree2api`），
// 与数据目录无关。于是"本机正跑着一个网关"（很常见——那正是你在用的那个）会让
// 生命周期用例在第一个 `run()` 里就拿到 `ErrAlreadyRunning` 并以 0 退出；用例红，
// 但报错看起来像"服务起不来"。以前的办法是"跑测试前先把网关停掉"，那等于把环境要求
// 写成了口头约定，CI 也就只能在"关掉自家产品"的前提下才算绿。现在用例显式换成
// 进程内的假锁，只测生命周期与"第二个实例被拒"这两件事本身。
var newSingleton = platform.NewSingleton

// run 是 main 的可测试版本：参数与输出全部显式传入，不读全局状态。
//
// 装配顺序与 §4.3 一致：数据目录能力注入 config（config 不 import platform），
// 配置校验通过后才创建 api 层与监听，任何一步失败都不会留下半启动的进程。
func run(args []string, stdout, stderr io.Writer) int {
	// 1) 帮助与版本：必须早于配置解析，否则"配置坏了就看不了帮助"。
	if handled, code := preflight(args, stdout); handled {
		return code
	}

	// 1.5) 自启配置导出：打包/部署脚本用它生成同一份 LaunchAgent / 计划任务，
	//      早于配置加载——这一步不需要配置，也不该因为配置坏了就导不出来。
	if handled, code := printAutostartIfRequested(args, stdout, stderr); handled {
		return code
	}

	// 1.55) 防火墙命令导出：安装脚本与文档从这里取文本（UC-SEC-04），
	//       同样不需要配置——它只关心端口，而端口来自参数。
	if handled, code := printFirewallCommandIfRequested(args, stdout, stderr); handled {
		return code
	}

	// 1.6) 桌面外壳自检：同样早于配置加载——它检查的是外壳（窗口/图标/菜单），
	//      不是服务配置。退出码 3 表示"本平台或本会话不具备自检条件"，不是失败。
	if handled, code := maybeRunDesktopSelfTest(args, stdout, stderr); handled {
		return code
	}

	// 2) 加载配置：注入平台能力，核心包不反向依赖 internal/platform。
	cfg, err := config.LoadWith(config.Options{
		Args:          args,
		Getenv:        os.Getenv,
		DataDirFunc:   platform.DataDir,
		EnsureDirFunc: platform.EnsureDir,
		Stderr:        stderr,
	})
	if err != nil {
		fmt.Fprintf(stderr, "启动失败：%v\n", err)
		return exitConfig
	}

	// 3) 横幅与告警：配置来源、数据目录回退、无鉴权暴露等都必须在第一时间可见。
	printBanner(stdout, cfg, version)

	// 4) 打开结构化日志。失败不致命：退回 stderr 也要把服务跑起来，
	//    但必须让用户看到"日志没落盘"这件事（否则排查时会以为日志缺失是 bug）。
	level, lvErr := logging.ParseLevel(cfg.LogLevel)
	if lvErr != nil {
		// 理论上 Validate 已经挡掉非法值；这里仍兜住，避免"配置校验与解析规则漂移"时崩溃。
		fmt.Fprintf(stderr, "警告：%v，改用 info。\n", lvErr)
		level = logging.LevelInfo
	}
	lg, logErr := logging.New(logging.Options{Path: cfg.LogFile, Level: level})
	if logErr != nil {
		fmt.Fprintf(stderr, "警告：无法打开日志文件 %s（%v），改为只输出到终端。\n", cfg.LogFile, logErr)
		lg, _ = logging.New(logging.Options{Writer: stderr, Level: level})
	}
	// 关闭放在 defer 里：任何返回路径都保证日志句柄归还，且关闭错误一律上报
	// （写盘失败意味着日志可能不完整，静默会误导排障）。
	defer func() {
		if err := lg.Close(); err != nil {
			fmt.Fprintf(stderr, "警告：日志关闭失败（日志可能不完整）：%v\n", err)
		}
	}()

	// 4.05) 把平台层的"权限收紧"实现注入 auth。
	//     为什么不放在 auth 里直接 import platform：§14.2 的分层约束（CI 的「平台无关包
	//     边界检查」用 `go list -deps` 验证核心包不依赖平台实现）。auth 只需要"收紧权限"
	//     这个动作，注入两个函数即可。
	//     **这一步必须在任何一次凭据落盘之前完成**，否则 Windows 上用的是默认
	//     `os.Chmod`（只翻只读位，等于没收紧）。
	restoreHardener := auth.SetHardener(auth.Hardener{
		File: platform.HardenFile,
		Dir:  platform.HardenDir,
	})
	defer restoreHardener()

	// 4.1) 配置告警进结构化日志。横幅只写到 stdout，而桌面形态（`-H windowsgui`）
	//     没有控制台——不落日志的话，"数据目录回退""import_local_auth 不生效"这类
	//     告警在托盘模式下等于不存在，用户遇到怪行为时翻日志也找不到线索。
	//     banner 已经打印过一遍，这里不是重复：两条通道各自都可能被单独查看。
	for _, warn := range cfg.Warnings() {
		lg.Warn("配置告警", "warning", warn)
	}

	// 4.5) 单实例锁。必须在打开库与监听端口之前：
	//     - 若先开库再失败，会留下 WAL/SHM 文件，用户会误以为"上次启动成功了"；
	//     - 若先监听再失败，端口占用错误会盖住真正原因（重复启动）。
	//    "已在运行"按 **exitOK** 退出：这是用户重复双击的正常操作，不该弹出错误框、
	//    也不该进错误日志污染（只记一条 info）。
	lock, lockErr := newSingleton("codefree2api", cfg.DataDir)
	if lockErr != nil {
		// 未支持单实例锁的平台不阻断启动（宁可多实例也不让用户打不开），但必须留痕。
		lg.Warn("单实例锁不可用，继续启动", "err", lockErr)
	} else {
		if err := lock.Acquire(); err != nil {
			if errors.Is(err, platform.ErrAlreadyRunning) {
				fmt.Fprintf(stdout, "已有实例在运行，本次启动退出。\n原因：%v\n", err)
				lg.Info("检测到已有实例，退出本次启动", "data_dir", filepath.Base(cfg.DataDir))
				return exitOK
			}
			lg.Error("获取单实例锁失败", "err", err)
			fmt.Fprintf(stderr, "启动失败：%v\n", err)
			return exitConfig
		}
		defer func() {
			if err := lock.Release(); err != nil {
				fmt.Fprintf(stderr, "警告：释放单实例锁失败：%v\n", err)
			}
		}()
	}

	// 4.9) 监听信号。提前到启动早期创建：首次目录同步也会用到这个 ctx，
	//      这样用户在"启动卡住"时按 Ctrl+C 能立刻退出，而不是等同步超时。
	ctx, stop := notifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 5) 打开留档库。库坏/不可写的错误信息里已带修复指引，直接透出给用户；
	//    这是"启动即失败"而不是"运行到一半才炸"——留档缺失会静默损失链式追问能力。
	st, err := store.Open(cfg.SQLitePath, lg)
	if err != nil {
		lg.Error("留档库打开失败", "sqlite_path", filepath.Base(cfg.SQLitePath), "err", err)
		fmt.Fprintf(stderr, "启动失败：%v\n", err)
		return exitConfig
	}
	defer func() {
		if err := st.Close(); err != nil {
			fmt.Fprintf(stderr, "警告：关闭留档库失败：%v\n", err)
		}
	}()

	// 5.1) 模型目录：从库恢复（库空则用内置兜底），保证 /v1/models 立即可用。
	catalog := model.NewCatalog(lg, st)
	lg.Info("模型目录已加载", "models", catalog.Len(), "builtin", catalog.UsingBuiltin(), "aliases", len(catalog.Aliases()))

	// 5.2) 授权管理器：读环境变量或 auth 文件（文件不存在是正常的首次启动）。
	//      文件损坏属于"用户配置坏了"→ 直接失败并给出修复建议，不静默降级成未授权，
	//      否则用户会看到"明明登录过却要求再登录"，无从判断是文件写坏了。
	authTokenURL, authUserInfoURL := authEndpoints(cfg)
	authMgr, authErr := auth.NewManager(auth.Options{
		Path:         cfg.AuthFile,
		Mode:         auth.Mode(cfg.AuthMode),
		ClientSecret: os.Getenv(auth.EnvClientSecret),
		RevokeURL:    os.Getenv(auth.EnvRevokeURL),
		TokenURL:     authTokenURL,
		Logger:       lg,
	})
	if authErr != nil {
		lg.Error("授权状态读取失败", "auth_file", cfg.AuthFile, "err", authErr)
		fmt.Fprintf(stderr, "启动失败：%v\n", authErr)
		return exitConfig
	}
	// 5.2.0) auto + import_local_auth：先试着复用本机 codefree-o 的登录态（R-04 / IR-005）。
	//        顺序刻意放在"读状态之后、打印横幅之前"：横幅里的 auth_status 必须是导入后的真实值。
	//        导入失败一律降级成 oauth（那是 auto 的语义），但必须留日志——否则用户会以为
	//        "我明明配了 import_local_auth，为什么还要登录"。
	if cfg.AuthMode == config.AuthModeAuto && cfg.ImportLocalAuth {
		if cur := authMgr.Status(); cur.Status == auth.StatusAuthorized {
			// 已经有可用凭据就不碰 codefree-o 的文件：导入会消耗它那份刷新令牌（上游轮换），
			// 在"本来就能跑"的时候去动它，收益为零、副作用实实在在。
			lg.Info("已有可用授权，跳过本机登录态导入", "auth_status", string(cur.Status))
		} else {
			importCtx, importCancel := context.WithTimeout(ctx, localAuthImportTimeout)
			res, importErr := authMgr.ImportLocalAuthorization(importCtx, cfg.LocalAuthFile)
			importCancel()
			// 日志里只写文件名：local_auth_file 为空时是"自动探测"，写成 "." 会误导。
			storeName := "自动探测"
			if res.StorePath != "" {
				storeName = filepath.Base(res.StorePath)
			}
			switch {
			case importErr == nil && res.Imported:
				lg.Info("本机登录态导入成功",
					"local_auth_file", storeName, "user_id_present", res.LocalUserID != "")
			case auth.IsImportUnavailable(importErr):
				// 没装/没登录/解不开：这是最常见的情况，说明白"降级到 oauth"即可。
				lg.Info("本机没有可导入的 codefree-o 登录态，按 oauth 处理",
					"local_auth_file", storeName, "reason", importErr)
			default:
				// 上游拒绝或落盘失败：不阻断启动，但要把原因说清楚（多半是那份令牌已被用掉）。
				lg.Warn("本机登录态导入失败，按 oauth 处理",
					"local_auth_file", storeName, "err", importErr)
			}
		}
	}

	snap := authMgr.Status()
	lg.Info("授权状态已就绪",
		"auth_mode", string(cfg.AuthMode),
		"auth_status", string(snap.Status),
		"expires_at", snap.ExpiresAt,
		"refresh_expires_at", snap.RefreshExpiresAt,
		"user_id_present", snap.UserID != "")
	// 5.2.1) 升级后第一次启动：给"老版本写下的授权文件"补一次权限收紧。
	//        SaveFile 只保证**新写**的文件是私有的；旧文件仍带着从用户目录继承来的 DACL
	//        （同机其他账号可读）。这里只收紧已存在的文件，失败不阻断启动——但必须留日志，
	//        否则"以为收紧了其实没收紧"就是不可查的。
	if cfg.AuthFile != "" {
		if _, statErr := os.Stat(cfg.AuthFile); statErr == nil {
			if hardenErr := platform.HardenFile(cfg.AuthFile); hardenErr != nil {
				lg.Warn("授权文件权限收紧失败", "auth_file", filepath.Base(cfg.AuthFile), "err", hardenErr)
			} else {
				lg.Info("授权文件权限已收紧", "auth_file", filepath.Base(cfg.AuthFile))
			}
		}
	}

	// 桌面外壳（-H windowsgui）没有控制台，横幅看不见；这条告警必须进日志文件，
	// 否则"auto 不导登录态"这件事在托盘形态下彻底静默。
	if note := cfg.AuthModeNote(); note != "" {
		lg.Warn("授权模式说明",
			"auth_mode", string(cfg.AuthMode),
			"note", note,
			"import_local_auth", cfg.ImportLocalAuth,
			"local_auth_file", filepath.Base(cfg.LocalAuthFile))
	}

	// 5.3) 交互式登录编排：PKCE 会话表在内存，凭据仍由 5.2 的 Manager 落盘。
	loginFlow := auth.NewLoginFlow(auth.LoginOptions{
		ClientID:     auth.DefaultClientID,
		ClientSecret: os.Getenv(auth.EnvClientSecret),
		TokenURL:     authTokenURL,
		UserInfoURL:  authUserInfoURL,
	})
	authCtl := newAuthController(loginFlow, authMgr)

	// 5.4) 上游客户端：签名密钥只从环境变量取（§5.4），缺失时仅告警——网关仍可提供
	//      控制台与 /healthz，只有真正调用上游时才报一条可读的错。
	up, upErr := newUpstreamClient(cfg, authMgr, lg)
	if upErr != nil {
		lg.Error("上游客户端构造失败", "base_url", cfg.BaseURL, "err", upErr)
		fmt.Fprintf(stderr, "启动失败：%v\n", upErr)
		return exitConfig
	}

	// 5.5) 首次目录同步：失败不阻塞启动（回退内置兜底表），因为"目录暂时同步不到"
	//      不应该让用户连控制台都打不开。限制 20s，避免离线环境卡在启动阶段。
	syncCtx, syncCancel := context.WithTimeout(ctx, catalogSyncTimeout)
	if _, err := syncCatalog(syncCtx, up, catalog, lg); err != nil {
		lg.Warn("首次模型目录同步失败，继续使用当前目录", "err", err, "models", catalog.Len())
	}
	syncCancel()

	// 6) 组装 HTTP 层。数据库状态由 store.Ping 实时决定，因此 /healthz 现在能如实返回 200；
	//    上游授权尚未接入，auth_status 仍是 unauthenticated（如实反映，不伪造 ready）。
	// 并发闸门：与 /healthz 的 active_requests 共用同一计数器，避免两套数字对不上。
	limiter := api.NewLimiter(cfg.MaxConcurrent)

	// 控制台历史/用量只读端点需要留档库；库未打开时保持 nil（接口而非 typed-nil），
	// 让端点如实返回 503，而不是把一个 nil *store.Store 塞进接口后调用即 panic。
	var consoleData api.ConsoleData
	var recorder api.RequestRecorder
	if st != nil {
		consoleData = st
		recorder = st
	}

	srv, err := api.New(api.Options{
		Config:      cfg,
		Console:     console.FS(),
		Logger:      lg,
		Catalog:     catalog,
		AuthControl: authCtl,
		ModelSync: func(ctx context.Context) (int, error) {
			return syncCatalog(ctx, up, catalog, lg)
		},
		Chat:           chatBackend{client: up},
		Limiter:        limiter,
		ActiveRequests: limiter.Active,
		// Responses 链式追问与 GET/DELETE 靠留档；库未打开时保持 nil，相关端点透明地返回 501。
		ResponseStore: st,
		ConsoleData:   consoleData,
		Record:        recorder,
		AuthInfo: func(ctx context.Context) api.AuthInfo {
			s := authMgr.Snapshot(ctx)
			return api.AuthInfo{
				Status:           string(s.Status),
				UserID:           s.UserID,
				ExpiresAt:        s.ExpiresAt,
				RefreshExpiresAt: s.RefreshExpiresAt,
			}
		},
		DatabaseStatus: func(ctx context.Context) string {
			if err := st.Ping(ctx); err != nil {
				return "error: " + err.Error()
			}
			return "ok"
		},
	})
	if err != nil {
		lg.Error("服务启动失败", "stage", "api", "err", err)
		fmt.Fprintf(stderr, "启动失败：%v\n", err)
		return exitConfig
	}

	// 7) 先占端口，把"端口冲突"变成能读懂的一句话。
	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		addrInUse := isAddrInUse(err)
		lg.Error("监听失败", "listen_addr", cfg.ListenAddr, "addr_in_use", addrInUse, "err", err)
		fmt.Fprintf(stderr, "监听 %s 失败：%v\n", cfg.ListenAddr, err)
		if addrInUse {
			fmt.Fprintf(stderr, "提示：端口已被占用，可能已有实例在运行；用 -listen-addr 换端口或先结束旧进程。\n")
			// 能查到 PID 就把话说到底：只说"被占用"等于把定位工作丢回给用户（UC-OPS-04）。
			// 查不到（lsof 缺失、权限不足等）就只少这一行，不编造。
			if pid, pidErr := listenerPID(cfg.ListenAddr); pidErr == nil {
				fmt.Fprintf(stderr, "      占用者：PID %d（确认是本程序旧实例后再结束它，别误杀别的服务）。\n", pid)
			}
		}
		return exitConfig
	}

	hs := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		// http.Server 自身的错误（TLS 握手失败、连接异常）走标准库 log，
		// 由 cmd 统一重定向到同一文件，避免出现"第二份日志没人知道在哪"。
		ErrorLog: nil,
	}

	// 8.1) 过期留档清理：启动先清一次，之后每小时一次，退出时随 ctx 结束。
	//
	//     用 ticker 而不是"只在启动时清"：长期运行的网关不能只在重启时才回收空间。
	//     反过来，只在 ticker 上清也不对：停机一周后再启动，库里躺着的是早就该删的行，
	//     而用户要等满一小时才看到体积下降（SR-010-02）。两件事都要做。
	//     清理失败只告警：留档清理不该拖垮正在服务的网关。
	if n, err := st.Cleanup(ctx, cfg.ResponseRetention); err != nil {
		lg.Warn("启动清理过期留档失败", "err", err)
	} else if n > 0 {
		lg.Info("启动已清理过期留档", "deleted", n)
	}
	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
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

	// 8.2) 目录定期刷新：每小时一次。上游目录变化（新增模型/改窗口）不需要重启网关；
	//      失败只告警——继续用旧目录比让 /v1/models 变空更安全。
	catalogDone := make(chan struct{})
	go func() {
		defer close(catalogDone)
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

	serveErr := make(chan error, 1)
	go func() {
		// Serve 正常关闭时返回 ErrServerClosed，由下面的分支统一处理。
		serveErr <- hs.Serve(ln)
	}()

	lg.Info("服务已启动",
		"listen_addr", ln.Addr().String(),
		"version", version,
		"auth_mode", string(cfg.AuthMode),
		"database", "ok",
	)
	fmt.Fprintf(stdout, "已开始监听 %s（Ctrl+C 停止）\n", ln.Addr().String())

	// 8.3) 桌面外壳（形态 B）：只有带 GUI 的构建才会真的起托盘/菜单栏。
	//      失败不影响服务：newDesktop 的实现负责内部降级并打印警告，这里不做 nil 判断。
	//      退出走独立 channel 而不是复用 ctx：托盘退出要让日志写明"是用户点的退出"，
	//      与收到信号的处理路径分开，排障时才能区分。
	consoleAddr := consoleURL(ln.Addr().String(), "")
	desk := newDesktop(desktopConfig{
		ConsoleURL: consoleAddr,
		DataDir:    cfg.DataDir,
		LogPath:    cfg.LogFile,
		AuthStatus: string(snap.Status),
		Autostart:  autostartEnabled(cfg.DataDir),
		Version:    version,
	})
	quit := make(chan struct{})
	var quitOnce sync.Once
	if !desk.Enabled() && desktopModeRequested(args) {
		// 显式要桌面形态却落到 stub：必须说出来，不能让用户以为托盘在后台。
		fmt.Fprintf(stderr, "提示：本构建不含桌面外壳（需要 -tags desktop 且 Windows），已按无界面方式运行；控制台：%s\n", consoleAddr)
	}
	// awaitAndShutdown 是"服务侧"的收尾：等信号 / 等 Serve 报错 / 等菜单退出，然后优雅关闭。
	// 抽成闭包是为了让 macOS 分支能把主 goroutine 让给 AppKit 事件循环（见下面的说明）。
	awaitAndShutdown := func() int {
		select {
		case err := <-serveErr:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				lg.Error("服务异常退出", "err", err)
				fmt.Fprintf(stderr, "服务异常退出：%v\n", err)
				return exitRuntime
			}
			return exitOK
		case <-ctx.Done():
			fmt.Fprintln(stdout, "收到退出信号，正在关闭（等待在途请求，最多 10s）…")
		case <-quit:
			fmt.Fprintln(stdout, "从桌面菜单退出，正在关闭（等待在途请求，最多 10s）…")
			stop()
		}

		// 9) 优雅关闭：先停监听并等待在途请求，超时后强制断开。
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
		defer cancel()
		if err := hs.Shutdown(shutdownCtx); err != nil {
			lg.Error("优雅关闭超时，强制退出", "err", err)
			fmt.Fprintf(stderr, "优雅关闭超时，强制退出：%v\n", err)
			_ = hs.Close()
			return exitRuntime
		}

		// 等待 Serve goroutine 收尾，确保监听器确实已释放（否则退出码会抢跑）。
		if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
			lg.Error("关闭期间错误", "err", err)
			fmt.Fprintf(stderr, "关闭期间错误：%v\n", err)
			return exitRuntime
		}
		// 等清理 goroutine 收尾，避免关闭库与清理并发进行（Close 后 Ping 会失败但不致命）。
		<-cleanupDone
		<-catalogDone
		lg.Info("服务已停止")
		fmt.Fprintln(stdout, "已停止。")
		return exitOK
	}

	if desk.Enabled() {
		quitFn := func() { quitOnce.Do(func() { close(quit) }) }
		if desktopNeedsMainThread {
			// AppKit 只能在进程主线程上用，而 Go 里只有主 goroutine 确定跑在主线程
			// （runtime.LockOSThread 只是"钉住当前线程"，从 goroutine 里钉住的不是主线程）。
			// 所以主 goroutine 进事件循环，服务与关闭流程交给另一个 goroutine：
			// 两边都受同一个 ctx/quit 约束，谁先触发都能正常收尾。
			// 这是 macOS 与 Windows 唯一的结构差异——Windows 的消息循环可以在任意 OS 线程上跑。
			result := make(chan int, 1)
			go func() { result <- awaitAndShutdown() }()
			desk.Run(ctx, quitFn)
			return <-result
		}
		go desk.Run(ctx, quitFn)
		lg.Info("桌面外壳已启动", "console_url", consoleAddr)
		// 授权状态用轮询同步给菜单：auth.Manager 没有变更回调，
		// 为一个只影响菜单文案的展示加订阅机制不划算；5s 一次的开销可以忽略。
		go func() {
			ticker := time.NewTicker(5 * time.Second)
			defer ticker.Stop()
			last := string(snap.Status)
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					now := string(authMgr.Status().Status)
					if now != last {
						last = now
						desk.SetAuthStatus(now)
					}
				}
			}
		}()
	}

	return awaitAndShutdown()
}
