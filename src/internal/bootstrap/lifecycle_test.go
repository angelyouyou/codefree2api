// lifecycle_test.go 在进程内跑完整的启动 → 请求 → 优雅关闭链路。
//
// 为什么不做成 shell 冒烟：Windows 上很难从脚本向子进程发 Ctrl+C（需要同控制台组
// 的 GenerateConsoleCtrlEvent），而 run 已经把信号源抽成可替换的 notifyContext，
// 因此这里能真实覆盖"监听成功后收到停止信号 → Shutdown → 返回 0"这段代码，
// 而不是只测纯函数。

package bootstrap

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"codefree2api/internal/auth"
	"codefree2api/internal/platform"
	"codefree2api/web/console"
)

// freeAddr 取一个当前空闲的地址：先监听 0 端口拿到端口号，再立刻释放。
//
// 存在极小的竞态窗口（释放到 run 重新监听之间可能被别的进程抢走），
// 因此生命周期用例失败时会明确提示"可能端口被抢占"，必要时重试。
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("取空闲端口失败: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("释放端口失败: %v", err)
	}
	return addr
}

// fakeSingleton 是进程内的单实例替身：同一时刻只允许一个持有者。
//
// 真实实现在 Windows 上是按会话命名的互斥体，与数据目录无关，因此**本机正在运行网关**
// 时任何 `run()` 都会立刻以"已有实例"退出。用例只关心"跑起来之后会发生什么"，
// 所以换成这个假锁；真正的互斥体行为由 internal/platform 的用例单独覆盖。
type fakeSingleton struct{ held *bool }

// Acquire 首次成功、之后返回 ErrAlreadyRunning（模拟真实互斥体）。
func (f *fakeSingleton) Acquire() error {
	if *f.held {
		return platform.ErrAlreadyRunning
	}
	*f.held = true
	return nil
}

// Release 释放持有标记，幂等。
func (f *fakeSingleton) Release() error {
	*f.held = false
	return nil
}

// useFakeSingleton 把单实例锁换成进程内假锁，并在用例结束时还原。
func useFakeSingleton(t *testing.T) {
	t.Helper()
	var held bool
	orig := newSingleton
	newSingleton = func(string, string) (platform.Singleton, error) {
		return &fakeSingleton{held: &held}, nil
	}
	t.Cleanup(func() { newSingleton = orig })
}

// syncBuffer 是可并发读写的缓冲区：run 在后台 goroutine 里写日志，
// 用例在主 goroutine 里读，必须加锁（否则 -race 会报数据竞争）。
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write 实现 io.Writer。
func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String 返回当前累计输出。
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// bootTimeout 是"等服务开始响应"的预算。
//
// 为什么不写死 5s：CI 上这三个用例跑的是 `go test -race`，竞态检测让编译器插桩、
// 加上 runner 的冷启动与 SQLite 首次建库，实测启动会越过 5s（v1.29 首次上 GitHub
// Actions 就是四条生命周期用例一起红在 "5s 内未开始响应"）。超时属于环境预算，
// 不属于被测行为，所以给足并允许用环境变量再放宽。
var bootTimeout = func() time.Duration {
	if v := os.Getenv("CODEFREE_TEST_BOOT_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 30 * time.Second
}()

// waitForHealth 轮询 /healthz 直到服务开始响应或超时。
func waitForHealth(t *testing.T, baseURL string) *http.Response {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(bootTimeout)
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := client.Get(baseURL + "/healthz")
		if err == nil {
			return resp
		}
		lastErr = err
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("服务在 %s 内未开始响应: %v（若是 -race/冷缓存环境，可用 CODEFREE_TEST_BOOT_TIMEOUT 放宽）", bootTimeout, lastErr)
	return nil
}

// controllableRun 是一次进程内 run() 的运行句柄：stdout/stderr 便于断言日志，
// done 用于等待退出码，stop 等价于收到 Ctrl+C/SIGTERM。
type controllableRun struct {
	stdout *syncBuffer
	stderr *syncBuffer
	done   chan int
	stop   context.CancelFunc
}

// startControllableRun 在 addr/dataDir 上起一次 run()，并把真实信号源换成可 cancel 的 context。
//
// 返回的 health 是该实例 /healthz 的首次成功响应，由断言函数负责关闭；
// 退出信号与 notifyContext 还原都登记在 Cleanup 里，用例中途失败也不会污染后续用例。
func startControllableRun(t *testing.T, addr, dataDir string) (*controllableRun, *http.Response) {
	t.Helper()
	r := &controllableRun{
		stdout: &syncBuffer{},
		stderr: &syncBuffer{},
		done:   make(chan int, 1),
	}
	// 用可控 context 替换真实信号：cancel 即等价于收到 Ctrl+C/SIGTERM。
	stopCtx, stopCancel := context.WithCancel(context.Background())
	r.stop = stopCancel
	origNotify := notifyContext
	notifyContext = func(context.Context, ...os.Signal) (context.Context, context.CancelFunc) {
		return context.WithCancel(stopCtx)
	}
	t.Cleanup(func() {
		stopCancel()
		notifyContext = origNotify
	})
	go func() {
		r.done <- run([]string{"-listen-addr", addr, "-data-dir", dataDir}, r.stdout, r.stderr)
	}()
	return r, waitForHealth(t, "http://"+addr)
}

// assertHealthReportsReady 校验 /healthz 已反映留档库就绪：200 + 三个字段 + 不再 uninitialized。
func assertHealthReportsReady(t *testing.T, resp *http.Response) {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()
	// 留档库接入后 /healthz 必须是 200 且 database=ok；若库打不开，run 会直接返回 exitConfig。
	if resp.StatusCode != http.StatusOK {
		t.Errorf("库已接入，/healthz 应为 200，实际 %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	for _, want := range []string{`"status":"ok"`, `"database":"ok"`, `"auth_status":"missing"`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("/healthz 应含 %s：%s", want, body)
		}
	}
	if strings.Contains(string(body), "uninitialized") {
		t.Errorf("库已就绪，不应再报告 uninitialized：%s", body)
	}
}

// assertDataDirContents 校验留档库与日志文件都真的落在数据目录里。
// 库名是 codefree2api.db（与 §4.2 默认派生一致），不是 gateway.db。
func assertDataDirContents(t *testing.T, dataDir string) {
	t.Helper()
	for _, name := range []string{"codefree2api.db", "gateway.log"} {
		if _, err := os.Stat(filepath.Join(dataDir, name)); err != nil {
			t.Errorf("数据目录缺少 %s: %v", name, err)
		}
	}
}

// assertConsoleResourceServed 校验控制台静态资源可取到（与前端 app.js 的路径契约一致）。
func assertConsoleResourceServed(t *testing.T, baseURL string) {
	t.Helper()
	target := "/console/favicon.svg"
	for _, n := range console.Names() {
		if strings.HasPrefix(n, "assets/") && strings.HasSuffix(n, ".js") {
			target = "/console/" + n
			break
		}
	}
	res, err := http.Get(baseURL + target)
	if err != nil {
		t.Fatalf("取 %s 失败: %v", target, err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("%s 应为 200，实际 %d", target, res.StatusCode)
	}
}

// assertGracefulShutdown 触发停止信号，校验退出码、生命周期日志与端口释放。
func assertGracefulShutdown(t *testing.T, r *controllableRun, addr string) {
	t.Helper()
	r.stop()
	select {
	case code := <-r.done:
		if code != exitOK {
			t.Fatalf("优雅关闭应返回 %d，实际 %d\nstdout=%s\nstderr=%s", exitOK, code, r.stdout.String(), r.stderr.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("停止后 15s 内未退出\nstdout=%s", r.stdout.String())
	}

	out := r.stdout.String()
	for _, want := range []string{"已开始监听", "收到退出信号", "已停止。"} {
		if !strings.Contains(out, want) {
			t.Errorf("生命周期输出缺少 %q：\n%s", want, out)
		}
	}
	// 端口必须已释放：能重新监听同一地址说明 Shutdown 真的生效了。
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("退出后端口仍被占用（Shutdown 未生效）: %v", err)
	}
	_ = ln.Close()
}

// 完整链路：监听 → /healthz（200 ok，留档库已接入）→ /console/ 资源 → 停止信号 → 返回 0。
func TestRunLifecycle(t *testing.T) {
	addr := freeAddr(t)
	useFakeSingleton(t)
	dataDir := t.TempDir()

	r, resp := startControllableRun(t, addr, dataDir)

	// 运行中必须已经注入平台层的权限收紧实现：忘了注入时 Windows 上凭据文件
	// 只会 chmod（等于不收紧），而日志和 /healthz 都看不出来。
	if !auth.HardenerInjected() {
		t.Errorf("run 期间应已注入 auth 的 Hardener（否则 Windows 上凭据权限等于没收紧）")
	}
	assertHealthReportsReady(t, resp)
	assertDataDirContents(t, dataDir)
	// 控制台资源必须能取到（与前端 app.js 的路径契约一致）。
	assertConsoleResourceServed(t, "http://"+addr)
	assertGracefulShutdown(t, r, addr)
}

// 停止后不应再有监听：即便有 keep-alive 客户端，Shutdown 也必须让地址立即不可连。
func TestRunReleasesListenerAfterStop(t *testing.T) {
	addr := freeAddr(t)
	useFakeSingleton(t)
	stopCtx, stopCancel := context.WithCancel(context.Background())
	origNotify := notifyContext
	notifyContext = func(context.Context, ...os.Signal) (context.Context, context.CancelFunc) {
		return context.WithCancel(stopCtx)
	}
	t.Cleanup(func() { notifyContext = origNotify })

	done := make(chan int, 1)
	go func() { done <- run([]string{"-listen-addr", addr, "-data-dir", t.TempDir()}, io.Discard, io.Discard) }()
	waitForHealth(t, "http://"+addr).Body.Close()

	stopCancel()
	select {
	case code := <-done:
		if code != exitOK {
			t.Fatalf("退出码应为 0，实际 %d", code)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("停止超时")
	}

	conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatal("退出后仍能建立连接，监听器未释放")
	}
}

// 配置告警必须同时进结构化日志：桌面形态没有控制台，横幅看不见。
//
// 这条用例的存在理由很具体：`import_local_auth=true 目前不生效` 这类告警原先只走
// printBanner → stdout，`-H windowsgui` 下 stdout 是黑洞，用户翻 gateway.log 一无所获。
func TestRunLogsConfigWarnings(t *testing.T) {
	addr := freeAddr(t)
	useFakeSingleton(t)
	stopCtx, stopCancel := context.WithCancel(context.Background())
	defer stopCancel()
	origNotify := notifyContext
	notifyContext = func(context.Context, ...os.Signal) (context.Context, context.CancelFunc) {
		return context.WithCancel(stopCtx)
	}
	t.Cleanup(func() { notifyContext = origNotify })

	dataDir := t.TempDir()
	// 这个用例只关心"告警有没有进日志"，不能让启动过程真的去读开发机上的
	// ~/.codefree-o/... 并打一次上游（否则本机单测会消耗真实令牌、还依赖网络）。
	// CODEFREE_O_STORE 指到一个不存在的路径，让导入按"没有可导入的登录态"降级。
	//
	// **必须放在数据目录之外**：导入失败的 error 里带着这个路径，而本用例下面那条
	// 断言要求 gateway.log 不出现数据目录的绝对路径（日志会跟着数据目录搬机器）。
	// 放在 dataDir 里就等于自己把路径写进日志、再断言它不该出现——2026-12-13 三平台
	// 一起红就是这么来的。
	t.Setenv("CODEFREE_O_STORE", filepath.Join(t.TempDir(), "absent.json"))
	done := make(chan int, 1)
	go func() {
		done <- run([]string{"-listen-addr", addr, "-data-dir", dataDir, "-import-local-auth"}, io.Discard, io.Discard)
	}()
	waitForHealth(t, "http://"+addr).Body.Close()

	stopCancel()
	select {
	case code := <-done:
		if code != exitOK {
			t.Fatalf("退出码应为 0，实际 %d", code)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("停止超时")
	}

	logBytes, err := os.ReadFile(filepath.Join(dataDir, "gateway.log"))
	if err != nil {
		t.Fatalf("读日志失败：%v", err)
	}
	logText := string(logBytes)
	for _, want := range []string{"配置告警", "import_local_auth=true", "重新登录"} {
		if !strings.Contains(logText, want) {
			t.Errorf("日志里应出现 %q，实际日志：\n%s", want, logText)
		}
	}
	// 日志里不许出现数据目录的绝对路径：gateway.log 会跟着数据目录一起搬到新机器，
	// 里面留旧路径就等于把旧机器的绑定带过去（跨机器迁移检查按这条判定）。
	// 这条断言是本机就能守的；漏掉时 Windows 还会因为 8.3 短名（CONSTA~1）让扫描
	// 扫不到，于是在 CI 上只表现为 Linux/macOS 红——所以必须在单测里也钉一遍。
	if strings.Contains(logText, dataDir) {
		t.Errorf("gateway.log 里出现了数据目录绝对路径 %q；日志只该记文件名。实际日志：\n%s", dataDir, logText)
	}
}

// 编译期保证 syncBuffer 满足 io.Writer，避免签名漂移后才发现。
var _ io.Writer = (*syncBuffer)(nil)

// 同一数据目录的第二个实例必须**干净退出**（exitOK + 可读提示），
// 而不是抢端口失败、也不是带着半打开的库继续跑。
//
// TC-OPS-07 的要求包含"提示原因"与"不产生二次副作用"：因此这里除了断言退出码，
// 还断言提示里出现"已有实例在运行"，并确认第一个实例仍然健康（没被顶掉）。
func TestSecondInstanceIsRejected(t *testing.T) {
	addr := freeAddr(t)
	useFakeSingleton(t)
	dataDir := t.TempDir()
	stopCtx, stopCancel := context.WithCancel(context.Background())
	defer stopCancel()
	origNotify := notifyContext
	notifyContext = func(context.Context, ...os.Signal) (context.Context, context.CancelFunc) {
		return context.WithCancel(stopCtx)
	}
	t.Cleanup(func() { notifyContext = origNotify })

	first := make(chan int, 1)
	go func() {
		first <- run([]string{"-listen-addr", addr, "-data-dir", dataDir}, io.Discard, io.Discard)
	}()
	waitForHealth(t, "http://"+addr).Body.Close()

	var stdout, stderr syncBuffer
	secondAddr := freeAddr(t)
	code := run([]string{"-listen-addr", secondAddr, "-data-dir", dataDir}, &stdout, &stderr)

	if code != exitOK {
		t.Fatalf("重复启动应以 %d 退出，实际 %d\nstdout=%s\nstderr=%s", exitOK, code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "已有实例在运行") {
		t.Fatalf("应提示已有实例：\nstdout=%s", stdout.String())
	}
	if stderr.String() != "" {
		t.Errorf("重复启动不该往 stderr 写错误：%s", stderr.String())
	}
	// 第二个实例不能占用端口（否则用户会看到"随机端口起来了"的诡异状态）。
	if ln, err := net.Listen("tcp", secondAddr); err != nil {
		t.Fatalf("第二个实例不应占用端口 %s: %v", secondAddr, err)
	} else {
		_ = ln.Close()
	}
	// 第一个实例必须还活着。
	waitForHealth(t, "http://"+addr).Body.Close()

	stopCancel()
	select {
	case code := <-first:
		if code != exitOK {
			t.Fatalf("第一个实例应正常退出，实际 %d", code)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("第一个实例退出超时")
	}
}
