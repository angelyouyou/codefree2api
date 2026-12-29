// run_shutdown.go 承载 run 的收尾：等退出原因 → 优雅关闭 → 等后台任务结束，
// 以及桌面端"占用主线程 / 交给 goroutine"两种跑法。
//
// 单独成文件的理由：这段代码决定退出码与"端口是否真的释放"，是生命周期用例
// （TestRunLifecycle / TestRunReleasesListenerAfterStop）真正覆盖的部分；
// 与启动装配分开放，便于对照"谁申请、谁归还"。
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"codefree2api/internal/auth"
	"codefree2api/internal/desktopapp"
)

// awaitAndShutdown 等服务侧的一个退出原因，然后优雅关闭并返回退出码。
//
// 三种退出原因分别处理：Serve 自己报错（可能是崩溃）→ 直接返回对应码；
// 收到信号 / 菜单退出 → 走 Shutdown。菜单退出额外 stop()，让后台任务也一起收尾。
func (a *application) awaitAndShutdown() int {
	select {
	case err := <-a.serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.lg.Error("服务异常退出", "err", err)
			fmt.Fprintf(a.stderr, "服务异常退出：%v\n", err)
			return exitRuntime
		}
		return exitOK
	case <-a.ctx.Done():
		fmt.Fprintln(a.stdout, "收到退出信号，"+shutdownNotice)
	case <-a.quit:
		fmt.Fprintln(a.stdout, "从桌面菜单退出，"+shutdownNotice)
		a.stop()
	}

	// 9) 优雅关闭：先停监听并等待在途请求，超时后强制断开。
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	srv := a.currentServer()
	if srv != nil {
		if err := srv.Shutdown(shutdownCtx); err != nil {
			a.lg.Error("优雅关闭超时，强制退出", "err", err)
			fmt.Fprintf(a.stderr, "优雅关闭超时，强制退出：%v\n", err)
			_ = srv.Close()
			return exitRuntime
		}
	}

	// 等待 Serve goroutine 收尾，确保监听器确实已释放（否则退出码会抢跑）。
	if err := <-a.serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		a.lg.Error("关闭期间错误", "err", err)
		fmt.Fprintf(a.stderr, "关闭期间错误：%v\n", err)
		return exitRuntime
	}
	// 等清理 goroutine 收尾，避免关闭库与清理并发进行（Close 后 Ping 会失败但不致命）。
	<-a.cleanupDone
	<-a.catalogDone
	a.lg.Info("服务已停止")
	fmt.Fprintln(a.stdout, "已停止。")
	return exitOK
}

// runDesktopOrAwait 启动桌面端（若本构建带 GUI），然后进入服务侧收尾。
//
// 唯一的平台结构差异在 macOS：AppKit 只能在进程主线程上用，而 Go 里只有主 goroutine
// 确定跑在主线程（runtime.LockOSThread 只是"钉住当前线程"，从 goroutine 里钉住的不是主线程）。
// 所以 macOS 分支把主 goroutine 让给事件循环，服务与关闭流程交给另一个 goroutine；
// 两边受同一个 ctx/quit 约束，谁先触发都能正常收尾。Windows 的消息循环可以在任意
// OS 线程上跑，因此照旧用 goroutine 起托盘。
func runDesktopOrAwait(desk desktopapp.Shell, app *application, quitFn func(), consoleAddr string) int {
	if !desk.Enabled() {
		return app.awaitAndShutdown()
	}
	return runDesktopWith(desk, app, quitFn, consoleAddr, desktopapp.NeedsMainThread, desktopAuthPollInterval)
}

// runDesktopWith 是 runDesktopOrAwait 的可注入版本：needsMainThread 与 authPoll
// 由参数给出，便于测试直接覆盖 macOS 主线程分支（那是状态轮询曾经漏启动的路径）。
func runDesktopWith(desk desktopapp.Shell, app *application, quitFn func(), consoleAddr string, needsMainThread bool, authPoll time.Duration) int {
	// 授权状态用轮询同步给菜单：auth.Manager 没有变更回调，
	// 为一个只影响菜单文案的展示加订阅机制不划算。
	// 必须在平台分支之前启动：macOS 把主线程让给 AppKit 事件循环，走不到下面的 goroutine 分支。
	go syncDesktopAuthStatusWithInterval(app.ctx, desk, app.aud.manager, string(app.aud.status.Status), authPoll)
	if needsMainThread {
		result := make(chan int, 1)
		go func() { result <- app.awaitAndShutdown() }()
		desk.Run(app.ctx, quitFn)
		return <-result
	}
	go desk.Run(app.ctx, quitFn)
	app.lg.Info("桌面端已启动", "console_url", consoleAddr)
	return app.awaitAndShutdown()
}

// syncDesktopAuthStatus 轮询授权状态，只在变化时刷新菜单文案（避免每秒重设菜单）。
func syncDesktopAuthStatus(ctx context.Context, desk desktopapp.Shell, mgr *auth.Manager, initial string) {
	syncDesktopAuthStatusWithInterval(ctx, desk, mgr, initial, desktopAuthPollInterval)
}

// syncDesktopAuthStatusWithInterval 按给定间隔轮询授权状态，便于测试使用短间隔。
func syncDesktopAuthStatusWithInterval(ctx context.Context, desk desktopapp.Shell, mgr *auth.Manager, initial string, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	last := initial
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := string(mgr.Status().Status)
			if now != last {
				last = now
				desk.SetAuthStatus(now)
			}
		}
	}
}
