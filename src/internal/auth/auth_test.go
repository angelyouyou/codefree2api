// auth_test.go 覆盖授权管理的关键行为：状态推导、单飞刷新、文件持久化、
// environment 模式、刷新失败降级、JWT 过期兜底。
//
// 网络交换全部用 httptest：真实上游需要账号与签名，单元测试里不该依赖它。

package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeClock 是可推进的时钟，避免测试里 sleep。
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

// Now 返回当前假时间。
func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// Advance 推进假时间。
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// newClock 建一个从固定时刻开始的假时钟。
func newClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)}
}

// tokenServer 是一个可统计调用次数的假令牌端点。
type tokenServer struct {
	*httptest.Server
	calls    int32
	lastForm map[string]string
	handler  func(w http.ResponseWriter, r *http.Request)
}

// newTokenServer 启动假端点；handler 为 nil 时返回成功响应。
//
// 默认响应刻意用**真实上游的形状**（2026-12-11 实测）：标准 OAuth 2.0 字段 +
// info 对象里的用户/项目 ID。早期版本的假响应是 cf_* 字段，把"上游字段名"这件事
// 掩盖了整整一版，所以默认值必须是真实形状，兼容形状另开用例。
func newTokenServer(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) *tokenServer {
	t.Helper()
	ts := &tokenServer{lastForm: map[string]string{}}
	if handler == nil {
		handler = func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"new-token","expires_in":"3600","token_type":"Bearer","scope":"all",` +
				`"refresh_token":"new-refresh","refresh_token_expires_in":"86400",` +
				`"uid":"u-1","state":"st","id_token":"id.tok.en","ori_token":"ori","ori_session_id":"sess",` +
				`"info":{"user_id":"u-1","project_id":"p-1","nick_name":"tester"}}`))
		}
	}
	ts.handler = handler
	ts.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&ts.calls, 1)
		_ = r.ParseForm()
		for k := range r.PostForm {
			ts.lastForm[k] = r.PostForm.Get(k)
		}
		ts.handler(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts
}

// authPath 在临时目录里给出 auth 文件路径。
func authPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "codefree-auth.json")
}

// writeAuthFile 写一份"已过期/将过期"的凭据文件。
func writeAuthFile(t *testing.T, path string, cred Credential) {
	t.Helper()
	if err := SaveFile(path, cred); err != nil {
		t.Fatalf("写 auth 文件失败: %v", err)
	}
}

// 没有任何凭据时：未授权、不报错、不发请求。
func TestManagerWithoutCredentialIsUnauthenticated(t *testing.T) {
	clock := newClock()
	ts := newTokenServer(t, nil)
	m, err := NewManager(Options{Path: authPath(t), TokenURL: ts.URL, Now: clock.Now})
	if err != nil {
		t.Fatalf("空目录应能构造 Manager: %v", err)
	}
	snap := m.Snapshot(context.Background())
	if snap.Status != StatusUnauthenticated {
		t.Fatalf("应为未授权，实际 %q", snap.Status)
	}
	if atomic.LoadInt32(&ts.calls) != 0 {
		t.Fatal("未授权时不该请求上游")
	}
	if _, ok := m.Credential(); ok {
		t.Fatal("未授权时不应有凭据")
	}
}

// 文件里的 token 有效：状态为 authorized，不触发刷新。
func TestManagerReadsValidFile(t *testing.T) {
	clock := newClock()
	ts := newTokenServer(t, nil)
	path := authPath(t)
	writeAuthFile(t, path, Credential{
		AccessToken:          "valid-token",
		RefreshToken:         "refresh",
		UserID:               "u-1",
		AccessTokenExpiresAt: clock.Now().Add(2 * time.Hour),
	})

	m, err := NewManager(Options{Path: path, TokenURL: ts.URL, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	snap := m.Snapshot(context.Background())
	if snap.Status != StatusAuthorized || snap.UserID != "u-1" {
		t.Fatalf("状态/用户不符: %+v", snap)
	}
	if atomic.LoadInt32(&ts.calls) != 0 {
		t.Fatal("有效 token 不该刷新")
	}
}

// 即将过期（余量内）：Snapshot 触发刷新，并把新凭据落盘。
func TestManagerRefreshesExpiringCredential(t *testing.T) {
	clock := newClock()
	ts := newTokenServer(t, nil)
	path := authPath(t)
	writeExpiringAuthFile(t, path, clock)

	m, err := NewManager(Options{Path: path, TokenURL: ts.URL, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	snap := m.Snapshot(context.Background())
	assertExpiringSnapshotRefreshed(t, snap, ts)
	// 内存与磁盘都要更新。
	assertRefreshedMemoryCredential(t, m)
	onDisk, present, err := LoadFile(path)
	if err != nil || !present {
		t.Fatalf("读取落盘凭据失败: %v present=%v", err, present)
	}
	assertRefreshedDiskCredential(t, onDisk, clock)
}

// writeExpiringAuthFile 写入一份访问令牌即将过期（<60s 余量）的凭据文件。
func writeExpiringAuthFile(t *testing.T, path string, clock *fakeClock) {
	t.Helper()
	writeAuthFile(t, path, Credential{
		AccessToken:           "old-token",
		RefreshToken:          "old-refresh",
		UserID:                "u-1",
		AccessTokenExpiresAt:  clock.Now().Add(30 * time.Second), // < 60s 余量
		RefreshTokenExpiresAt: clock.Now().Add(24 * time.Hour),
	})
}

// assertExpiringSnapshotRefreshed 校验 Snapshot 触发一次刷新且表单使用旧 refresh token。
func assertExpiringSnapshotRefreshed(t *testing.T, snap Snapshot, ts *tokenServer) {
	t.Helper()
	if snap.Status != StatusAuthorized {
		t.Fatalf("刷新后应为 authorized，实际 %q（%s）", snap.Status, snap.LastError)
	}
	if atomic.LoadInt32(&ts.calls) != 1 {
		t.Fatalf("应恰好刷新 1 次，实际 %d", ts.calls)
	}
	if ts.lastForm["grant_type"] != "refresh_token" || ts.lastForm["refresh_token"] != "old-refresh" {
		t.Fatalf("刷新表单不符: %v", ts.lastForm)
	}
}

// assertRefreshedMemoryCredential 校验内存里的凭据已换成新令牌。
func assertRefreshedMemoryCredential(t *testing.T, m *Manager) {
	t.Helper()
	// 内存与磁盘都要更新。
	cred, ok := m.Credential()
	if !ok || cred.AccessToken != "new-token" || cred.RefreshToken != "new-refresh" {
		t.Fatalf("内存凭据未更新: %+v", cred)
	}
}

// assertRefreshedDiskCredential 校验落盘凭据已更新，且过期时间按 3600s 换算。
func assertRefreshedDiskCredential(t *testing.T, onDisk Credential, clock *fakeClock) {
	t.Helper()
	if onDisk.AccessToken != "new-token" {
		t.Fatalf("落盘未更新: %+v", onDisk)
	}
	// 过期时间应按 3600s 换算成绝对时间。
	wantExpiry := clock.Now().Add(3600 * time.Second)
	if !onDisk.AccessTokenExpiresAt.Equal(wantExpiry) {
		t.Fatalf("过期时间换算错误：want %s got %s", wantExpiry, onDisk.AccessTokenExpiresAt)
	}
}

// 并发 Snapshot 必须只刷新一次（单飞），否则会互相作废对方的 refresh token。
func TestManagerRefreshIsSingleFlight(t *testing.T) {
	clock := newClock()
	var gate sync.WaitGroup
	gate.Add(1)
	ts := newTokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		gate.Wait() // 拖住第一次刷新，让其他 goroutine 都挤在锁上
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"cf_token":"t2","cf_token_expires_in":3600}`))
	})
	path := authPath(t)
	writeAuthFile(t, path, Credential{
		AccessToken:          "t1",
		RefreshToken:         "r1",
		AccessTokenExpiresAt: clock.Now().Add(10 * time.Second),
	})
	m, err := NewManager(Options{Path: path, TokenURL: ts.URL, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = m.Snapshot(context.Background())
		}()
	}
	// 等所有 goroutine 都进入 Refresh（否则第一个还没发请求就放开闸门，
	// 后面的可能看到"仍然过期"再发一次——那不是单飞失败，而是测试时序问题）。
	waitFor(t, func() bool { return atomic.LoadInt32(&ts.calls) >= 1 })
	gate.Done()
	wg.Wait()
	if n := atomic.LoadInt32(&ts.calls); n != 1 {
		t.Fatalf("并发刷新应合并为 1 次请求，实际 %d", n)
	}
}

// waitFor 轮询等待条件成立（上限 2s），避免固定 sleep 造成的偶发失败。
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("等待条件超时")
}

// 刷新失败（HTTP 400 + invalid_grant）：状态降级为 expired，错误可读。
func TestManagerRefreshFailureMarksExpired(t *testing.T) {
	clock := newClock()
	ts := newTokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"refresh token expired"}`))
	})
	path := authPath(t)
	writeAuthFile(t, path, Credential{
		AccessToken:          "old",
		RefreshToken:         "dead",
		AccessTokenExpiresAt: clock.Now().Add(-time.Minute), // 已过期
	})
	m, err := NewManager(Options{Path: path, TokenURL: ts.URL, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	snap := m.Snapshot(context.Background())
	if snap.Status != StatusExpired {
		t.Fatalf("应降级为 expired，实际 %q", snap.Status)
	}
	if !strings.Contains(snap.LastError, "刷新") {
		t.Fatalf("应保留可读错误: %q", snap.LastError)
	}
	err = m.Refresh(context.Background(), true)
	if !errors.Is(err, ErrRefreshTokenExpired) {
		t.Fatalf("应识别为刷新令牌失效，实际 %v", err)
	}
}

// 显式 ForceRefresh 在凭据仍新鲜时也必须真的发请求（用户手动点刷新）。
func TestManagerForceRefreshAlwaysCalls(t *testing.T) {
	clock := newClock()
	ts := newTokenServer(t, nil)
	path := authPath(t)
	writeAuthFile(t, path, Credential{
		AccessToken:          "fresh",
		RefreshToken:         "r",
		AccessTokenExpiresAt: clock.Now().Add(5 * time.Hour),
	})
	m, _ := NewManager(Options{Path: path, TokenURL: ts.URL, Now: clock.Now})
	if err := m.Refresh(context.Background(), true); err != nil {
		t.Fatalf("强制刷新失败: %v", err)
	}
	if atomic.LoadInt32(&ts.calls) != 1 {
		t.Fatalf("强制刷新应发 1 次请求，实际 %d", ts.calls)
	}
}

// 没有凭据时 Refresh 返回 ErrNoCredential。
func TestRefreshWithoutCredential(t *testing.T) {
	m, err := NewManager(Options{Path: authPath(t), Now: newClock().Now})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Refresh(context.Background(), true); !errors.Is(err, ErrNoCredential) {
		t.Fatalf("应为 ErrNoCredential，实际 %v", err)
	}
}

// environment 模式：读环境变量、状态为 environment、永不刷新。
func TestEnvironmentMode(t *testing.T) {
	clock := newClock()
	ts := newTokenServer(t, nil)
	env := map[string]string{
		EnvAccessToken: "env-token",
		EnvUserID:      "u-env",
		EnvExpiresIn:   "7200",
	}
	m, err := NewManager(Options{
		Path:     authPath(t),
		Mode:     ModeEnvironment,
		TokenURL: ts.URL,
		Now:      clock.Now,
		Getenv:   func(k string) string { return env[k] },
	})
	if err != nil {
		t.Fatal(err)
	}
	snap := m.Snapshot(context.Background())
	if snap.Status != StatusEnvironment || snap.UserID != "u-env" {
		t.Fatalf("environment 状态不符: %+v", snap)
	}
	if got := snap.ExpiresAt.Sub(clock.Now()); got != 2*time.Hour {
		t.Fatalf("有效期应换算为 2h，实际 %s", got)
	}
	// 即使"过期"也不刷新（凭据由外部管理）。
	clock.Advance(3 * time.Hour)
	if err := m.Refresh(context.Background(), true); err != nil {
		t.Fatalf("environment 模式刷新应是无操作: %v", err)
	}
	if atomic.LoadInt32(&ts.calls) != 0 {
		t.Fatal("environment 模式不该请求上游")
	}
}

// environment 模式缺少 access token：未授权，不读文件、不报错。
func TestEnvironmentModeWithoutToken(t *testing.T) {
	m, err := NewManager(Options{
		Path:   authPath(t),
		Mode:   ModeEnvironment,
		Getenv: func(string) string { return "" },
	})
	if err != nil {
		t.Fatal(err)
	}
	if snap := m.Snapshot(context.Background()); snap.Status != StatusUnauthenticated {
		t.Fatalf("应为未授权，实际 %q", snap.Status)
	}
}

// 损坏的 auth 文件必须报错（而不是静默当未授权）。
func TestCorruptFileIsReported(t *testing.T) {
	path := authPath(t)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := NewManager(Options{Path: path})
	if !errors.Is(err, ErrCorruptAuthFile) {
		t.Fatalf("应报 ErrCorruptAuthFile，实际 %v", err)
	}
	if !strings.Contains(err.Error(), "重新登录") {
		t.Errorf("错误应给出可操作建议: %v", err)
	}
}

// 未来版本的文件必须拒绝（避免新版写的格式被老版误解）。
func TestFutureFileVersionRejected(t *testing.T) {
	path := authPath(t)
	if err := os.WriteFile(path, []byte(`{"version":99,"access_token":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewManager(Options{Path: path}); err == nil {
		t.Fatal("应拒绝更高版本的文件")
	}
}

// 保存的文件权限必须是 0600，且目录 0700（token 泄露等于账号泄露）。
func TestSaveFilePermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested")
	path := filepath.Join(dir, "codefree-auth.json")
	if err := SaveFile(path, Credential{AccessToken: "t"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows 的 Chmod 只影响只读位，0600 无法通过 Mode() 验证；
	// v1.29 起真正的收紧由 platform.HardenFile 写 DACL 完成（《设计文档》§5.5.5），
	// 那条路径的断言在 store_acl_windows_test.go 里用 icacls 读回做。这里仍分平台，
	// 避免"用 Mode() 断言 Windows 权限"这种假绿/假红。
	if runtime.GOOS == "windows" {
		if info.Mode().Perm()&0o200 == 0 {
			t.Fatalf("文件不该是只读（写入需要可写位）：%v", info.Mode().Perm())
		}
	} else if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("文件权限应为 0600，实际 %v", perm)
	}
	// 临时文件不得残留（原子写的常见缺陷）。
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("临时文件未清理: %s", e.Name())
		}
	}
}

// 落盘往返：时间、字段都要保住。
func TestSaveLoadRoundTrip(t *testing.T) {
	path := authPath(t)
	want := Credential{
		AccessToken:           "at",
		RefreshToken:          "rt",
		UserID:                "u",
		ProjectID:             "p",
		ClientID:              "c",
		AccessTokenExpiresAt:  time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC),
		RefreshTokenExpiresAt: time.Date(2027, 1, 8, 13, 0, 0, 0, time.UTC),
	}
	if err := SaveFile(path, want); err != nil {
		t.Fatal(err)
	}
	got, present, err := LoadFile(path)
	if err != nil || !present {
		t.Fatalf("读取失败: %v present=%v", err, present)
	}
	if got != want {
		t.Fatalf("往返不一致：\nwant %+v\ngot  %+v", want, got)
	}
}

// SetCredential 落盘并使状态变为 authorized；Logout 删除文件并回到未授权。
func TestSetCredentialAndLogout(t *testing.T) {
	clock := newClock()
	path := authPath(t)
	m, err := NewManager(Options{Path: path, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetCredential(Credential{AccessToken: "a1", AccessTokenExpiresAt: clock.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if snap := m.Status(); snap.Status != StatusAuthorized {
		t.Fatalf("应为 authorized，实际 %q", snap.Status)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("凭据应已落盘: %v", err)
	}
	if err := m.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
	if snap := m.Status(); snap.Status != StatusUnauthenticated {
		t.Fatalf("退出后应为未授权，实际 %q", snap.Status)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("退出后应删除文件: %v", err)
	}
	// 重复 Logout 必须成功（幂等）。
	if err := m.Logout(context.Background()); err != nil {
		t.Fatalf("重复 Logout 应成功: %v", err)
	}
}

// 空 access token 的 SetCredential 必须拒绝（否则会写出"看似已登录"的坏文件）。
func TestSetCredentialRejectsEmptyToken(t *testing.T) {
	m, _ := NewManager(Options{Path: authPath(t)})
	if err := m.SetCredential(Credential{}); err == nil {
		t.Fatal("空 token 应被拒绝")
	}
}

// JWT 的 exp 在缺少 expires_in 时作为兜底。
func TestJWTExpiryFallback(t *testing.T) {
	exp := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"exp":` + jsonInt(exp.Unix()) + `}`))
	token := "header." + payload + ".sig"

	ts := newTokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"cf_token":"` + token + `"}`))
	})
	clock := newClock()
	path := authPath(t)
	writeAuthFile(t, path, Credential{AccessToken: "old", RefreshToken: "r", AccessTokenExpiresAt: clock.Now().Add(-time.Hour)})
	m, _ := NewManager(Options{Path: path, TokenURL: ts.URL, Now: clock.Now})
	if err := m.Refresh(context.Background(), true); err != nil {
		t.Fatalf("刷新失败: %v", err)
	}
	cred, _ := m.Credential()
	if !cred.AccessTokenExpiresAt.Equal(exp) {
		t.Fatalf("应从 JWT exp 推导过期时间：want %s got %s", exp, cred.AccessTokenExpiresAt)
	}
}

// jsonInt 把 int64 转成十进制字符串（避免在小工具里引 strconv 重复）。
func jsonInt(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// ParseMode 的合法/非法值。
func TestParseMode(t *testing.T) {
	for _, s := range []string{"auto", "environment", "oauth"} {
		if _, err := ParseMode(s); err != nil {
			t.Errorf("%q 应合法: %v", s, err)
		}
	}
	if _, err := ParseMode("bogus"); err == nil {
		t.Fatal("非法模式应报错")
	}
}

// 上游返回 200 但缺少 cf_token：必须当成失败，不能把空 token 存下去。
func TestRefreshMissingTokenFails(t *testing.T) {
	ts := newTokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"cf_token_expires_in":3600}`))
	})
	clock := newClock()
	path := authPath(t)
	writeAuthFile(t, path, Credential{AccessToken: "old", RefreshToken: "r", AccessTokenExpiresAt: clock.Now().Add(-time.Hour)})
	m, _ := NewManager(Options{Path: path, TokenURL: ts.URL, Now: clock.Now})
	m.mu.Lock()
	m.status = StatusExpired
	m.mu.Unlock()
	err := m.Refresh(context.Background(), true)
	if err == nil || !strings.Contains(err.Error(), "cf_token") {
		t.Fatalf("应因缺少 cf_token 失败，实际 %v", err)
	}
	if _, present, _ := LoadFile(path); !present {
		t.Fatal("失败时不应删除已有文件")
	}
}

// 刷新令牌本身已过期：不发请求，直接给出"重新登录"。
func TestExpiredRefreshTokenShortCircuits(t *testing.T) {
	ts := newTokenServer(t, nil)
	clock := newClock()
	path := authPath(t)
	writeAuthFile(t, path, Credential{
		AccessToken:           "old",
		RefreshToken:          "r",
		AccessTokenExpiresAt:  clock.Now().Add(-time.Hour),
		RefreshTokenExpiresAt: clock.Now().Add(-time.Minute),
	})
	m, _ := NewManager(Options{Path: path, TokenURL: ts.URL, Now: clock.Now})
	err := m.Refresh(context.Background(), true)
	if !errors.Is(err, ErrRefreshTokenExpired) {
		t.Fatalf("应识别刷新令牌过期，实际 %v", err)
	}
	if atomic.LoadInt32(&ts.calls) != 0 {
		t.Fatal("刷新令牌已过期时不该请求上游")
	}
}

// TestNopLoggerAndSetCredentialBranches 覆盖 nopLogger 空实现与 SetCredential 分支。
func TestNopLoggerAndSetCredentialBranches(t *testing.T) {
	var nl nopLogger
	nl.Debug("d")
	nl.Info("i")
	nl.Warn("w")
	nl.Error("e")

	m, err := NewManager(Options{Path: authPath(t)})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetCredential(Credential{AccessToken: "tok-set"}); err != nil {
		t.Fatalf("SetCredential 失败: %v", err)
	}
	if st := m.Snapshot(context.Background()).Status; st == "missing" || st == "" {
		t.Fatalf("写入凭据后状态不应为空或 missing，实际 %q", st)
	}
}

// 标准刷新响应不带 cf 字段时，不能把原有的 cf 过期时间清成零值。
// 零值表示"未知"，会让 cf 链从此不再自动续期（直到用户手工重登）。
func TestAdoptRefreshCfFieldsKeepsExpiryWhenResponseOmitsCF(t *testing.T) {
	now := time.Now()
	cred := Credential{
		CfToken:            "cf-old",
		CfTokenExpiresAt:   now.Add(30 * time.Minute),
		CfRefreshToken:     "cf-refresh-old",
		CfRefreshExpiresAt: now.Add(7 * 24 * time.Hour),
	}
	ref := Credential{AccessToken: "new-access", AccessTokenExpiresAt: now.Add(24 * time.Hour)}

	got := adoptRefreshCfFields(cred, cred, ref, false)
	if got.CfToken != cred.CfToken || got.CfRefreshToken != cred.CfRefreshToken {
		t.Fatalf("cf 令牌不应被清空: %+v", got)
	}
	if !got.CfTokenExpiresAt.Equal(cred.CfTokenExpiresAt) {
		t.Fatalf("cf 过期时间被改写: want %s got %s", cred.CfTokenExpiresAt, got.CfTokenExpiresAt)
	}
	if !got.CfRefreshExpiresAt.Equal(cred.CfRefreshExpiresAt) {
		t.Fatalf("cf 刷新过期时间被改写: want %s got %s", cred.CfRefreshExpiresAt, got.CfRefreshExpiresAt)
	}
}

// 过期判断必须按墙钟走。macOS 睡眠期间单调时钟不前进，若用 time.Time.Before
// 比较带单调时钟的过期时间，睡醒后会把早已过期的 30 分钟 cf 令牌当成仍然有效。
func TestExpiresWithinUsesWallClock(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	if expiresWithin(now, now.Add(61*time.Second), time.Minute) {
		t.Fatal("还有 61 秒才过期，不该提前刷新")
	}
	if !expiresWithin(now, now.Add(59*time.Second), time.Minute) {
		t.Fatal("只剩 59 秒，应该刷新")
	}
	if expiresWithin(now, time.Time{}, time.Minute) {
		t.Fatal("过期时间未知时不该主动刷新")
	}
}
