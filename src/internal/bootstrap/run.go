// run.go 负责进程的装配与生命周期：解析参数 → 加载配置 → 打印横幅 → 监听 →
// 处理信号 → 优雅关闭。所有"能失败"的步骤都在这里返回可读错误与确定的退出码。
//
// 为什么先 net.Listen 再 http.Serve：端口被占用是双平台最常见的启动失败，
// 只有先 Listen 才能把 "address already in use" 换成带端口的可读提示，
// 而不是让 http.ListenAndServe 返回一个被包了一层的错误（TC-OPS-04）。
//
// 代码结构：run 只保留"早期查询开关 → 启动装配 → 服务循环"三步，装配在
// run_startup.go、服务循环与收尾在 run_serve.go。拆分的目的是让每一段都能单独读懂：
// 原来的 run 有 354 行 NBNC，装配顺序被细节淹没；现在 run 的调用顺序本身就是文档
// 里的启动顺序，而阶段函数各自只做一件事。

package bootstrap

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"codefree2api/internal/api"
	"codefree2api/internal/config"
	"codefree2api/internal/desktopapp"
	"codefree2api/internal/logging"
	"codefree2api/internal/model"
	"codefree2api/internal/platform"
	"codefree2api/internal/store"
	"codefree2api/internal/upstream"
)

// 进程级超时与退出码常量。
const (
	// shutdownGrace 是优雅关闭的等待上限；超出后强制关闭（TC-OPS-01 要求 ≤10s）。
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
	// desktopAuthPollInterval 是菜单授权状态的刷新间隔。auth.Manager 没有变更回调，
	// 为一个只影响菜单文案的展示加订阅机制不划算；5s 一次的开销可以忽略。
	desktopAuthPollInterval = 5 * time.Second

	// defaultListenPort 是未指定端口时的默认监听端口。防火墙命令与桌面自检的
	// 示例地址都取它，保证"打印出来的端口"与"默认真的监听的端口"不会各说一套。
	defaultListenPort = 7864

	// instanceLockName 是单实例锁的名字（按登录会话命名，见 newSingleton 的说明）。
	instanceLockName = "codefree2api"

	// shutdownNotice 是收到退出信号后打印的收尾提示；"10s" 与 shutdownGrace 一致。
	shutdownNotice = "正在关闭（等待在途请求，最多 10s）…"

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
// 它只做三段（顺序不可调换）：
//  1. 早期查询开关：帮助/版本/自启导出/防火墙命令/桌面自检，必须在读配置之前——
//     配置坏了也要能看帮助、导出部署脚本、自检外壳；
//  2. 启动装配：配置 → 日志 → 单实例锁 → 信号 → 留档库 → 模型目录 → 授权 →
//     上游 → 首次目录同步（见 bootstrap）；
//  3. 服务循环：HTTP 层 → 监听 → 后台清理/刷新 → 托盘/菜单栏 → 等待退出 → 优雅关闭。
//
// 任何一步失败都返回确定的退出码，且已获取的资源按逆序归还（见 application.close）。
func run(args []string, stdout, stderr io.Writer) int {
	if handled, code := handleEarlyExit(args, stdout, stderr); handled {
		return code
	}

	app, code := bootstrap(args, stdout, stderr)
	if app == nil {
		return code
	}
	defer app.close()

	return app.serve()
}

// handleEarlyExit 处理四个"不进入服务循环"的查询开关。
//
// 顺序固定：帮助/版本 → 自启配置 → 防火墙命令 → 桌面自检。它们都不读配置，
// 所以都放在 config.LoadWith 之前；自检的退出码 3 表示"本平台或本会话不具备条件"，
// 不是失败（见 desktop.go 的退出码说明）。
func handleEarlyExit(args []string, stdout, stderr io.Writer) (bool, int) {
	// 1) 帮助与版本：必须早于配置解析，否则"配置坏了就看不了帮助"。
	if handled, code := preflight(args, stdout); handled {
		return true, code
	}

	// 1.5) 自启配置导出：打包/部署脚本用它生成同一份 LaunchAgent / 计划任务，
	//      早于配置加载——这一步不需要配置，也不该因为配置坏了就导不出来。
	if handled, code := desktopapp.PrintAutostartIfRequested(args, stdout, stderr); handled {
		return true, code
	}

	// 1.55) 防火墙命令导出：安装脚本与文档从这里取文本（TC-SEC-04），
	//       同样不需要配置——它只关心端口，而端口来自参数。
	if handled, code := printFirewallCommandIfRequested(args, stdout, stderr); handled {
		return true, code
	}

	// 1.6) 桌面端自检：同样早于配置加载——它检查的是外壳（窗口/图标/菜单），
	//      不是服务配置。退出码 3 表示"本平台或本会话不具备自检条件"，不是失败。
	return desktopapp.MaybeRunSelfTest(args, stdout, stderr, version)
}

// application 汇总一次 run 已装配好的进程级资源与收尾动作。
//
// 为什么显式持有 closers：启动阶段拆到 bootstrap 之后，资源是在那里获取的；
// 但"任何一条失败路径都按逆序归还"这条约束必须保留（与原来 run 里的 defer 语义一致）。
type application struct {
	// args 是原始命令行：桌面形态提示需要判断用户是否显式传了 -desktop。
	args []string
	cfg  *config.Config
	lg   *logging.Logger
	st   *store.Store
	aud  authorization
	up   *upstream.Client
	// catalog 是模型目录；后台刷新与 HTTP 层都用同一份。
	catalog *model.Catalog
	ctx     context.Context
	// stop 取消信号 context；关闭时先于单实例锁执行，与原来的 defer 顺序一致。
	stop context.CancelFunc

	// stdout/stderr 是 run 传进来的输出端，收尾告警也写回同一处。
	stdout io.Writer
	stderr io.Writer

	// listenAddr 是监听成功后的实际地址（自动端口时与 cfg.ListenAddr 不同），
	// 供控制台设置页识别"这个端口就是自己在用"，也留给排障读。
	srvMu      sync.RWMutex
	listenAddr string

	// serve 阶段填充，awaitAndShutdown 使用。
	apiSrv      *api.Server
	desk        desktopapp.Shell
	server      *http.Server
	serveErr    chan error
	cleanupDone <-chan struct{}
	catalogDone <-chan struct{}
	quit        <-chan struct{}

	closers []func()
}

// addCloser 登记一个收尾动作。
func (a *application) addCloser(fn func()) {
	a.closers = append(a.closers, fn)
}

// close 按登记的逆序归还资源，等价于原来 run 里 defer 的 LIFO 执行。
//
// 顺序含义（逆序执行时）：留档库 → 信号 → 单实例锁 → 权限收紧 → 日志。
// 日志最后关，保证前面所有"关闭失败"的告警都还能落盘。
func (a *application) close() {
	for i := len(a.closers) - 1; i >= 0; i-- {
		a.closers[i]()
	}
}

// bootstrap 完成"进入服务循环之前"的全部装配，返回可服务的 application。
//
// 阶段顺序与 §4.3 一致，且每一步都只在前一步成功后才执行：
// 数据目录能力注入 config（config 不 import platform）→ 配置校验 → 横幅 → 日志 →
// 权限收紧注入 → 配置告警 → 单实例锁 → 信号 → 留档库 → 模型目录 → 授权 →
// 上游客户端 → 首次目录同步。任何一步失败都不会留下半启动的进程。
//
// 失败时返回 nil 与退出码；已经获取的资源由 defer 里的 app.close 归还。
func bootstrap(args []string, stdout, stderr io.Writer) (*application, int) {
	app := &application{args: args, stdout: stdout, stderr: stderr}
	ok := false
	defer func() {
		if !ok {
			app.close()
		}
	}()

	// 2) 加载配置：注入平台能力，核心包不反向依赖 internal/platform。
	cfg, done, code := loadStartupConfig(args, stderr)
	if done {
		return nil, code
	}
	app.cfg = cfg

	// 3.05) 桌面形态读用户设置（端口自动/手动）。必须在横幅与监听之前：
	//       横幅要显示真实监听地址，监听要绑对端口。`-listen-addr` 显式给出时以参数为准。
	applyDesktopPortSettings(cfg, args, stderr)

	// 3) 横幅与告警：配置来源、数据目录回退、无鉴权暴露等都必须在第一时间可见。
	printBanner(stdout, cfg, version)

	// 4) 打开结构化日志。失败不致命：退回 stderr 也要把服务跑起来，
	//    但必须让用户看到"日志没落盘"这件事（否则排查时会以为日志缺失是 bug）。
	lg := openLogger(cfg, stderr)
	app.lg = lg
	app.addCloser(func() { closeLogger(lg, stderr) })

	// 4.05) 把平台层的"权限收紧"实现注入 auth（必须在任何一次凭据落盘之前完成）。
	installPlatformHardener(app)

	// 4.1) 配置告警进结构化日志。横幅只写到 stdout，而桌面形态（`-H windowsgui`）
	//     没有控制台——不落日志的话，"数据目录回退""import_local_auth 不生效"这类
	//     告警在托盘模式下等于不存在，用户遇到怪行为时翻日志也找不到线索。
	//     banner 已经打印过一遍，这里不是重复：两条通道各自都可能被单独查看。
	logConfigWarnings(lg, cfg)

	// 4.5) 单实例锁。必须在打开库与监听端口之前：
	//     - 若先开库再失败，会留下 WAL/SHM 文件，用户会误以为"上次启动成功了"；
	//     - 若先监听再失败，端口占用错误会盖住真正原因（重复启动）。
	//    "已在运行"按 **exitOK** 退出：这是用户重复双击的正常操作，不该弹出错误框、
	//    也不该进错误日志污染（只记一条 info）。
	releaseLock, done, code := acquireInstanceLock(cfg, stdout, stderr, lg)
	if done {
		return nil, code
	}
	app.addCloser(releaseLock)

	// 4.9) 监听信号。提前到启动早期创建：首次目录同步也会用到这个 ctx，
	//      这样用户在"启动卡住"时按 Ctrl+C 能立刻退出，而不是等同步超时。
	ctx, stop := notifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	app.ctx = ctx
	app.stop = stop
	app.addCloser(stop)

	// 5) 打开留档库。库坏/不可写的错误信息里已带修复指引，直接透出给用户；
	//    这是"启动即失败"而不是"运行到一半才炸"——留档缺失会静默损失链式追问能力。
	st, done, code := openArchiveStore(cfg, lg, stderr)
	if done {
		return nil, code
	}
	app.st = st
	app.addCloser(func() { closeArchiveStore(st, stderr) })

	// 5.1) 模型目录：从库恢复（库空则用内置兜底），保证 /v1/models 立即可用。
	app.loadModelCatalog()

	// 5.2) 授权管理器与交互式登录编排（含本机登录态导入、旧文件权限收紧）。
	aud, done, code := setupAuthorization(ctx, cfg, lg, stderr)
	if done {
		return nil, code
	}
	app.aud = aud

	// 5.4) 上游客户端：签名密钥只从环境变量取（§5.4），缺失时仅告警——网关仍可提供
	//      控制台与 /healthz，只有真正调用上游时才报一条可读的错。
	up, done, code := buildUpstreamClient(cfg, aud.manager, lg, stderr)
	if done {
		return nil, code
	}
	app.up = up

	// 5.5) 首次目录同步：失败不阻塞启动（回退内置兜底表），因为"目录暂时同步不到"
	//      不应该让用户连控制台都打不开。限制 20s，避免离线环境卡在启动阶段。
	syncCatalogOnStartup(ctx, up, app.catalog, lg)

	ok = true
	return app, exitOK
}
