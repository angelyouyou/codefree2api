// run_startup.go 承载 bootstrap 用到的各个启动阶段函数。
//
// 拆分原则：每个函数只负责一个阶段（配置、日志、锁、库、授权、上游…），要么成功，
// 要么把可读错误写进日志/stderr 并返回确定的退出码。调用顺序仍由 run.go 的 bootstrap
// 逐条写明——顺序本身是行为的一部分（见那里的阶段编号），不能靠阅读顺序去猜。
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"codefree2api/internal/api"
	"codefree2api/internal/auth"
	"codefree2api/internal/config"
	"codefree2api/internal/desktopapp"
	"codefree2api/internal/logging"
	"codefree2api/internal/model"
	"codefree2api/internal/platform"
	"codefree2api/internal/product"
	"codefree2api/internal/settings"
	"codefree2api/internal/store"
	"codefree2api/internal/upstream"
	"codefree2api/web/console"
)

// loadStartupConfig 读取并校验配置；失败时打印与旧实现逐字相同的提示。
//
// .env 也在这里接入：先补环境再读配置，配置确定数据目录后再补载一次，
// 这样本地开发和打包后的程序都不需要每次 export 签名密钥。
func loadStartupConfig(args []string, stderr io.Writer) (cfg *config.Config, done bool, code int) {
	loadDotEnv(stderr)
	cfg, err := config.LoadWith(config.Options{
		Args:          args,
		Getenv:        os.Getenv,
		DataDirFunc:   platform.DataDir,
		EnsureDirFunc: platform.EnsureDir,
		Stderr:        stderr,
	})
	if err != nil {
		fmt.Fprintf(stderr, "启动失败：%v\n", err)
		return nil, true, exitConfig
	}
	loadDataDirEnvFile(cfg.DataDir, stderr)
	return cfg, false, exitOK
}

// applyDesktopPortSettings 在桌面形态下用 dataDir/settings.json 覆盖监听地址。
//
// 为什么只在桌面形态生效：命令行/服务形态的端口由 `-listen-addr` 或 config.yaml
// 决定，多一个来源会让排障时"到底谁覆盖了谁"说不清。桌面端用户双击图标启动，
// 没有命令行可加，设置页就是唯一入口。
//
// 显式 `-listen-addr` 永远优先：用户临时换端口排障时，不该被设置页里的值抢回去。
func applyDesktopPortSettings(cfg *config.Config, args []string, stderr io.Writer) {
	if !desktopShellEnabled {
		return
	}
	if listenAddrExplicit(args) {
		return
	}
	s, found, err := settings.LoadSettingsFile(cfg.DataDir)
	if err != nil {
		// 文件坏了不是启动失败：回默认值并留一句人话，用户可以在设置页重新保存。
		fmt.Fprintf(stderr, "警告：%v，本次仍用配置里的端口（%s）。\n", err, cfg.ListenAddr)
	}
	if !found {
		// 没保存过：沿用 config.yaml / 默认值，不拿 desktop 的默认端口去覆盖。
		return
	}
	cfg.ListenAddr = s.ListenAddr()
}

// listenAddrExplicit 判断命令行是否显式给了 -listen-addr（含 -- 与 = 两种写法）。
func listenAddrExplicit(args []string) bool {
	for _, a := range args {
		if a == "-listen-addr" || a == "--listen-addr" ||
			strings.HasPrefix(a, "-listen-addr=") || strings.HasPrefix(a, "--listen-addr=") {
			return true
		}
	}
	return false
}

// openLogger 按配置打开结构化日志；失败时退回 stderr，但必须让用户看见这件事。
//
// 日志不是可选项：桌面形态没有控制台，告警只进日志；但日志文件打不开也不该让网关
// 起不来——"能服务"优先于"能记录"，代价是 stderr 上多一条警告。
func openLogger(cfg *config.Config, stderr io.Writer) *logging.Logger {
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
	return lg
}

// closeLogger 关闭日志句柄；写盘失败意味着日志可能不完整，静默会误导排障。
func closeLogger(lg *logging.Logger, stderr io.Writer) {
	if err := lg.Close(); err != nil {
		fmt.Fprintf(stderr, "警告：日志关闭失败（日志可能不完整）：%v\n", err)
	}
}

// logConfigWarnings 把配置告警写进结构化日志（横幅之外的第二条通道）。
func logConfigWarnings(lg *logging.Logger, cfg *config.Config) {
	for _, warn := range cfg.Warnings() {
		lg.Warn("配置告警", "warning", warn)
	}
}

// noopRelease 是"本平台没有单实例锁"时的占位释放动作，避免调用点判空。
func noopRelease() {}

// installPlatformHardener 把平台层的"权限收紧"实现注入 auth，并登记恢复动作。
//
// 为什么不放在 auth 里直接 import platform：§14.2 的分层约束（CI 的「平台无关包边界
// 检查」用 `go list -deps` 验证核心包不依赖平台实现）。auth 只需要"收紧权限"这个动作，
// 注入两个函数即可。
//
// **这一步必须在任何一次凭据落盘之前完成**，否则 Windows 上用的是默认 `os.Chmod`
// （只翻只读位，等于没收紧）。
func installPlatformHardener(app *application) {
	app.addCloser(auth.SetHardener(auth.Hardener{
		File: platform.HardenFile,
		Dir:  platform.HardenDir,
	}))
}

// loadModelCatalog 从留档库恢复模型目录（空库用内置兜底），并记录初始规模。
func (a *application) loadModelCatalog() {
	a.catalog = model.NewCatalog(a.lg, a.st)
	logCatalogLoaded(a.lg, a.catalog)
}

// notifyAlreadyRunning 在桌面形态遇到重复启动时弹出提示框；测试可替换。
var notifyAlreadyRunning = desktopapp.ShowNotice

// alreadyRunningNotice 组装桌面端重复启动时给用户看的提示文案。
//
// 必须点明"旧实例可能是命令行启动的（没有菜单栏/托盘图标）"：用户双击 .app/.exe
// 后浏览器仍能打开旧实例页面，看起来页面正常，唯独菜单栏图标不见——不解释这一点，
// 用户只会以为程序坏了，而不是有个没带桌面的旧进程占着锁。
func alreadyRunningNotice(cfg *config.Config) (title, message string) {
	title = product.DisplayName + " 已在运行"
	message = "检测到已有实例正在运行，本次启动已退出。\n\n" +
		"如果菜单栏/托盘没有图标，可能是此前由命令行或旧版本启动的实例在运行。" +
		"请先结束该进程，再重新打开本程序。\n\n" +
		"控制台：" + desktopapp.ConsoleURL(cfg.ListenAddr, "")
	return title, message
}

// acquireInstanceLock 获取单实例锁，返回关闭锁的收尾动作与是否应结束进程。
//
// "已在运行"按 exitOK 返回：那是用户重复双击的正常操作，不该进错误日志或弹错误框。
// 桌面形态额外弹一个提示框：.app / GUI 版没有控制台可看，静默退出只会让用户看到
// "页面能打开但没有菜单栏/托盘图标"（旧实例若是命令行版本来就没有外壳）。
// 不支持锁的平台不阻断启动（宁可多实例也不让用户打不开），但必须留痕。
func acquireInstanceLock(cfg *config.Config, stdout, stderr io.Writer, lg *logging.Logger) (release func(), done bool, code int) {
	lock, lockErr := newSingleton(instanceLockName, cfg.DataDir)
	if lockErr != nil {
		lg.Warn("单实例锁不可用，继续启动", "err", lockErr)
		return noopRelease, false, exitOK
	}
	if err := lock.Acquire(); err != nil {
		if errors.Is(err, platform.ErrAlreadyRunning) {
			fmt.Fprintf(stdout, "已有实例在运行，本次启动退出。\n原因：%v\n", err)
			lg.Info("检测到已有实例，退出本次启动", "data_dir", filepath.Base(cfg.DataDir))
			if desktopShellEnabled {
				title, message := alreadyRunningNotice(cfg)
				notifyAlreadyRunning(title, message)
			}
			return noopRelease, true, exitOK
		}
		lg.Error("获取单实例锁失败", "err", err)
		fmt.Fprintf(stderr, "启动失败：%v\n", err)
		return noopRelease, true, exitConfig
	}
	return func() {
		if err := lock.Release(); err != nil {
			fmt.Fprintf(stderr, "警告：释放单实例锁失败：%v\n", err)
		}
	}, false, exitOK
}

// openArchiveStore 打开留档库；失败即启动失败（错误信息里已带修复指引）。
func openArchiveStore(cfg *config.Config, lg *logging.Logger, stderr io.Writer) (st *store.Store, done bool, code int) {
	st, err := store.Open(cfg.SQLitePath, lg)
	if err != nil {
		lg.Error("留档库打开失败", "sqlite_path", filepath.Base(cfg.SQLitePath), "err", err)
		fmt.Fprintf(stderr, "启动失败：%v\n", err)
		return nil, true, exitConfig
	}
	return st, false, exitOK
}

// closeArchiveStore 关闭留档库；失败只告警，不改变已经确定的退出码。
func closeArchiveStore(st *store.Store, stderr io.Writer) {
	if err := st.Close(); err != nil {
		fmt.Fprintf(stderr, "警告：关闭留档库失败：%v\n", err)
	}
}

// logCatalogLoaded 记录模型目录的初始规模与来源，便于确认"用的是库还是内置兜底"。
func logCatalogLoaded(lg *logging.Logger, catalog *model.Catalog) {
	lg.Info("模型目录已加载", "models", catalog.Len(), "builtin", catalog.UsingBuiltin(), "aliases", len(catalog.Aliases()))
}

// authorization 汇总启动期授权装配的制品。
//
// 三个字段恰好对应三处使用方：api 层要 controller、上游客户端要 manager、
// 桌面菜单要启动时的状态快照。打包成一个值避免 setupAuthorization 返回一长串参数。
type authorization struct {
	manager *auth.Manager
	control *authController
	status  auth.Snapshot
}

// setupAuthorization 装配授权管理器、本机登录态导入与交互式登录编排。
//
// 顺序刻意固定：先把状态读出来 → 再决定要不要导入本机 codefree-o 登录态 →
// 打印最终状态 → 给旧授权文件补一次权限收紧。横幅里的 auth_status 必须是导入后的真值。
func setupAuthorization(ctx context.Context, cfg *config.Config, lg *logging.Logger, stderr io.Writer) (aud authorization, done bool, code int) {
	authTokenURL, authUserInfoURL := authEndpoints(cfg)
	// 5.2) 授权管理器：读环境变量或 auth 文件（文件不存在是正常的首次启动）。
	//      文件损坏属于"用户配置坏了"→ 直接失败并给出修复建议，不静默降级成未授权，
	//      否则用户会看到"明明登录过却要求再登录"，无从判断是文件写坏了。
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
		return authorization{}, true, exitConfig
	}

	importLocalAuthorization(ctx, cfg, authMgr, lg)

	snap := authMgr.Status()
	lg.Info("授权状态已就绪",
		"auth_mode", string(cfg.AuthMode),
		"auth_status", string(snap.Status),
		"expires_at", snap.ExpiresAt,
		"refresh_expires_at", snap.RefreshExpiresAt,
		"user_id_present", snap.UserID != "")

	hardenAuthFileOnStartup(cfg, lg)
	logAuthModeNote(cfg, lg)

	// 5.3) 交互式登录编排：PKCE 会话表在内存，凭据仍由 5.2 的 Manager 落盘。
	loginFlow := auth.NewLoginFlow(auth.LoginOptions{
		ClientID:     auth.DefaultClientID,
		ClientSecret: os.Getenv(auth.EnvClientSecret),
		TokenURL:     authTokenURL,
		UserInfoURL:  authUserInfoURL,
		Logger:       lg,
	})
	control := newAuthController(loginFlow, authMgr)
	return authorization{manager: authMgr, control: control, status: snap}, false, exitOK
}

// importLocalAuthorization 处理 auto + import_local_auth：复用本机 codefree-o 的登录态
// （R-04 / IR-005）。
//
// 已经有可用凭据就不碰 codefree-o 的文件：导入会消耗它那份刷新令牌（上游轮换），
// 在"本来就能跑"的时候去动它，收益为零、副作用实实在在。
// 导入失败一律降级成 oauth（那是 auto 的语义），但必须留日志——否则用户会以为
// "我明明配了 import_local_auth，为什么还要登录"。
func importLocalAuthorization(ctx context.Context, cfg *config.Config, authMgr *auth.Manager, lg *logging.Logger) {
	if cfg.AuthMode != config.AuthModeAuto || !cfg.ImportLocalAuth {
		return
	}
	if cur := authMgr.Status(); cur.Status.Ready() {
		lg.Info("已有可用授权，跳过本机登录态导入", "auth_status", string(cur.Status))
		return
	}

	importCtx, importCancel := context.WithTimeout(ctx, localAuthImportTimeout)
	res, importErr := authMgr.ImportLocalAuthorization(importCtx, cfg.LocalAuthFile)
	importCancel()
	storeName := localAuthStoreLabel(res.StorePath)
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

// localAuthStoreLabel 生成日志里的"导入来源"标签：只写文件名。
//
// local_auth_file 为空时是"自动探测"，写成 "." 会误导，所以单独给一句中文。
func localAuthStoreLabel(path string) string {
	if path == "" {
		return "自动探测"
	}
	return filepath.Base(path)
}

// hardenAuthFileOnStartup 给"老版本写下的授权文件"补一次权限收紧（升级后第一次启动）。
//
// SaveFile 只保证**新写**的文件是私有的；旧文件仍带着从用户目录继承来的 DACL
// （同机其他账号可读）。这里只收紧已存在的文件，失败不阻断启动——但必须留日志，
// 否则"以为收紧了其实没收紧"就是不可查的。
func hardenAuthFileOnStartup(cfg *config.Config, lg *logging.Logger) {
	if cfg.AuthFile == "" {
		return
	}
	if _, statErr := os.Stat(cfg.AuthFile); statErr != nil {
		return
	}
	if hardenErr := platform.HardenFile(cfg.AuthFile); hardenErr != nil {
		lg.Warn("授权文件权限收紧失败", "auth_file", filepath.Base(cfg.AuthFile), "err", hardenErr)
		return
	}
	lg.Info("授权文件权限已收紧", "auth_file", filepath.Base(cfg.AuthFile))
}

// logAuthModeNote 记录授权模式说明：桌面形态没有控制台，这条告警必须进日志文件。
func logAuthModeNote(cfg *config.Config, lg *logging.Logger) {
	if note := cfg.AuthModeNote(); note != "" {
		lg.Warn("授权模式说明",
			"auth_mode", string(cfg.AuthMode),
			"note", note,
			"import_local_auth", cfg.ImportLocalAuth,
			"local_auth_file", filepath.Base(cfg.LocalAuthFile))
	}
}

// buildUpstreamClient 构造上游客户端；失败时记录基址与原因并返回退出码。
func buildUpstreamClient(cfg *config.Config, authMgr *auth.Manager, lg *logging.Logger, stderr io.Writer) (up *upstream.Client, done bool, code int) {
	up, upErr := newUpstreamClient(cfg, authMgr, lg)
	if upErr != nil {
		lg.Error("上游客户端构造失败", "base_url", cfg.BaseURL, "err", upErr)
		fmt.Fprintf(stderr, "启动失败：%v\n", upErr)
		return nil, true, exitConfig
	}
	return up, false, exitOK
}

// syncCatalogOnStartup 做一次带超时的目录同步；失败只告警，继续用当前目录。
func syncCatalogOnStartup(ctx context.Context, up *upstream.Client, catalog *model.Catalog, lg *logging.Logger) {
	syncCtx, cancel := context.WithTimeout(ctx, catalogSyncTimeout)
	defer cancel()
	if _, err := syncCatalog(syncCtx, up, catalog, lg); err != nil {
		lg.Warn("首次模型目录同步失败，继续使用当前目录", "err", err, "models", catalog.Len())
	}
}

func consoleStoreAdapters(st *store.Store) (api.ConsoleData, api.RequestRecorder) {
	if st == nil {
		return nil, nil
	}
	return st, st
}

// quotaUpgradeRecorder 把 *store.Store 转成 recorder；st 为 nil 时返回 nil 接口。
//
// 必须显式判 nil 再返回 nil：直接 `return st` 会得到"非 nil 接口包着 nil 指针"，
// 下游 `q.rec == nil` 判不出来，调用方法时才崩——这是典型的 typed-nil 陷阱。
func quotaUpgradeRecorder(st *store.Store) QuotaUpgradeRecorder {
	if st == nil {
		return nil
	}
	return st
}

// quotaUpgraderOf 从 QuotaBackend 取升级能力；nil 或未实现时返回 nil。
//
// 升级是可选能力：api 层用 nil 表示"未装配"，端点在未授权时如实返回 503。
func quotaUpgraderOf(qb api.QuotaBackend) api.QuotaUpgrader {
	if qb == nil {
		return nil
	}
	up, _ := qb.(api.QuotaUpgrader)
	return up
}

// buildAPIServer 组装 HTTP 层。
//
// 数据库状态由 store.Ping 实时决定，因此 /healthz 现在能如实返回 200；
// 上游授权尚未接入，auth_status 仍是 unauthenticated（如实反映，不伪造 ready）。
// 并发闸门与 /healthz 的 active_requests 共用同一计数器，避免两套数字对不上。
func buildAPIServer(app *application) (srv *api.Server, done bool, code int) {
	cfg, lg, st, catalog, up := app.cfg, app.lg, app.st, app.catalog, app.up
	limiter := api.NewLimiter(cfg.MaxConcurrent)
	consoleData, recorder := consoleStoreAdapters(st)
	// 额度通道同时承担只读查询与升级：recorder 为 nil 时退化成只读（无留档库的形态）。
	qb := newQuotaBackendWithRecorder(up, quotaUpgradeRecorder(st))

	srv, err := api.New(api.Options{
		Version:   version,
		BuildTime: buildTime,
		Config:    cfg,
		Console:   console.FS(),
		Logger:    lg,
		// 桌面形态才接管端口：设置页保存后可热切换监听端口并落盘。
		DesktopSettings: desktopSettingsFor(app),
		SwitchPort:      app.switchListenPort,
		ListenAddr:      app.currentListenAddr,
		Catalog:         catalog,
		AuthControl:     app.aud.control,
		ModelSync: func(ctx context.Context) (int, error) {
			return syncCatalog(ctx, up, catalog, lg)
		},
		Chat:           chatBackend{client: up},
		Quota:          qb,
		QuotaUpgrade:   quotaUpgraderOf(qb),
		Limiter:        limiter,
		ActiveRequests: limiter.Active,
		// Responses 链式追问与 GET/DELETE 靠留档；库未打开时保持 nil，相关端点透明地返回 501。
		ResponseStore:  st,
		ConsoleData:    consoleData,
		Record:         recorder,
		AuthInfo:       authInfoFunc(app),
		DatabaseStatus: databaseStatusFunc(st),
	})
	if err != nil {
		lg.Error("服务启动失败", "stage", "api", "err", err)
		fmt.Fprintf(app.stderr, "启动失败：%v\n", err)
		return nil, true, exitConfig
	}
	return srv, false, exitOK
}

// authInfoFunc 把授权快照映射成控制台展示所需的 AuthInfo。
func authInfoFunc(app *application) func(context.Context) api.AuthInfo {
	return func(ctx context.Context) api.AuthInfo {
		s := app.aud.manager.Snapshot(ctx)
		return api.AuthInfo{
			Status:           string(s.Status),
			UserID:           s.UserID,
			Account:          s.Account,
			ExpiresAt:        s.ExpiresAt,
			RefreshExpiresAt: s.RefreshExpiresAt,
		}
	}
}

// databaseStatusFunc 把库健康检查翻译成控制台状态字符串。
func databaseStatusFunc(st *store.Store) func(context.Context) string {
	return func(ctx context.Context) string {
		if err := st.Ping(ctx); err != nil {
			return "error: " + err.Error()
		}
		return "ok"
	}
}
