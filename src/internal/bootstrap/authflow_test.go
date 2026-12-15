// authflow_test.go 验证 api.AuthControl 适配层：登录成功要把凭据真正写入文件、
// 已完成 state 要能被轮询到（LoginFlow 完成后会丢弃会话，只能靠适配层记住）。

package bootstrap

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"codefree2api/internal/auth"
)

// newTestAuthController 构造一套真实的 LoginFlow + Manager（token 端点用 httptest 替代）。
func newTestAuthController(t *testing.T, tokenHandler http.HandlerFunc) (*authController, *auth.Manager, string, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(tokenHandler)
	t.Cleanup(srv.Close)
	path := filepath.Join(t.TempDir(), "codefree-auth.json")
	mgr, err := auth.NewManager(auth.Options{Path: path})
	if err != nil {
		t.Fatalf("构造 Manager 失败: %v", err)
	}
	flow := auth.NewLoginFlow(auth.LoginOptions{TokenURL: srv.URL, HTTP: srv.Client()})
	return newAuthController(flow, mgr), mgr, path, srv
}

// okTokenHandler 返回一份合法令牌响应。
func okTokenHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"cf_token":"at-1","cf_token_expires_in":3600,"cf_refresh_token":"rt-1","user_id":"u-9"}`))
}

// startAuthFlow 发起一次授权，校验授权地址里的 state 与返回的 state 一致，
// 并确认回调之前轮询不到已完成。返回可供 Complete 使用的 state。
func startAuthFlow(t *testing.T, ctl *authController) string {
	t.Helper()
	authURL, state, err := ctl.Start("http://127.0.0.1:18080")
	if err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	if u.Query().Get("state") != state {
		t.Fatal("返回的 state 必须与授权地址里的一致（前端靠它轮询）")
	}
	if ctl.Completed(state) {
		t.Fatal("尚未回调不该显示已完成")
	}
	return state
}

// completeAuthFlow 用授权码完成回调，校验完成标记、Manager 状态与凭据落盘内容。
func completeAuthFlow(t *testing.T, ctl *authController, mgr *auth.Manager, path, state string) {
	t.Helper()
	if err := ctl.Complete(context.Background(), state, "the-code"); err != nil {
		t.Fatalf("Complete 失败: %v", err)
	}
	if !ctl.Completed(state) {
		t.Fatal("完成后应能轮询到 completed=true")
	}
	snap := mgr.Status()
	if snap.Status != auth.StatusAuthorized || snap.UserID != "u-9" {
		t.Fatalf("Manager 状态不符: %+v", snap)
	}
	onDisk, present, err := auth.LoadFile(path)
	if err != nil || !present {
		t.Fatalf("凭据应已落盘: %v present=%v", err, present)
	}
	if onDisk.AccessToken != "at-1" || onDisk.RefreshToken != "rt-1" {
		t.Fatalf("落盘内容不符: %+v", onDisk)
	}
}

// 登录成功：凭据落盘、Manager 状态为 authorized、Completed 可轮询到。
func TestAuthControllerCompletesAndPersists(t *testing.T) {
	ctl, mgr, path, _ := newTestAuthController(t, okTokenHandler)
	state := startAuthFlow(t, ctl)
	completeAuthFlow(t, ctl, mgr, path, state)
}

// 回调失败时不标记完成，且不写文件。
func TestAuthControllerCompleteFailure(t *testing.T) {
	ctl, mgr, path, _ := newTestAuthController(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	})
	_, state, err := ctl.Start("http://127.0.0.1:18080")
	if err != nil {
		t.Fatal(err)
	}
	if err := ctl.Complete(context.Background(), state, "c"); err == nil {
		t.Fatal("换 token 失败应报错")
	}
	if ctl.Completed(state) {
		t.Fatal("失败不该标记完成")
	}
	if _, present, _ := auth.LoadFile(path); present {
		t.Fatal("失败不该写出凭据文件")
	}
	if snap := mgr.Status(); snap.Status != auth.StatusUnauthenticated {
		t.Fatalf("失败后仍应是未授权，实际 %q", snap.Status)
	}
}

// 未知 state 的完成请求应被拒绝（防止伪造回调写入凭据）。
func TestAuthControllerRejectsUnknownState(t *testing.T) {
	ctl, _, path, _ := newTestAuthController(t, okTokenHandler)
	if err := ctl.Complete(context.Background(), "forged", "code"); err == nil {
		t.Fatal("未知 state 应报错")
	}
	if _, present, _ := auth.LoadFile(path); present {
		t.Fatal("伪造回调不该写出凭据")
	}
}

// 登出：Manager 回到未授权且文件被删除。
func TestAuthControllerLogout(t *testing.T) {
	ctl, mgr, path, _ := newTestAuthController(t, okTokenHandler)
	_, state, err := ctl.Start("http://127.0.0.1:18080")
	if err != nil {
		t.Fatal(err)
	}
	if err := ctl.Complete(context.Background(), state, "c"); err != nil {
		t.Fatal(err)
	}
	if err := ctl.Logout(context.Background()); err != nil {
		t.Fatalf("Logout 失败: %v", err)
	}
	if snap := mgr.Status(); snap.Status != auth.StatusUnauthenticated {
		t.Fatalf("登出后应为未授权，实际 %q", snap.Status)
	}
	if _, present, _ := auth.LoadFile(path); present {
		t.Fatal("登出后不该还有凭据文件")
	}
}

// 已完成 state 集合按上限裁剪，不会无限增长。
func TestAuthControllerCompletedCap(t *testing.T) {
	ctl, _, _, _ := newTestAuthController(t, okTokenHandler)
	for i := 0; i < completedCap+5; i++ {
		_, state, err := ctl.Start("http://127.0.0.1:18080")
		if err != nil {
			t.Fatalf("第 %d 次 Start 失败: %v", i, err)
		}
		if err := ctl.Complete(context.Background(), state, "c"); err != nil {
			t.Fatalf("第 %d 次 Complete 失败: %v", i, err)
		}
	}
	ctl.mu.Lock()
	n := len(ctl.completed)
	ctl.mu.Unlock()
	if n != completedCap {
		t.Fatalf("已完成集合应裁剪到 %d，实际 %d", completedCap, n)
	}
}

// 粘贴回调 URL 完成登录：凭据同样落盘，且 Completed 可轮询到。
func TestAuthControllerCompleteInputPersists(t *testing.T) {
	ctl, mgr, path, _ := newTestAuthController(t, okTokenHandler)

	_, state, err := ctl.Start("http://127.0.0.1:18080")
	if err != nil {
		t.Fatal(err)
	}
	pasted := "http://127.0.0.1:18080/oauth2callback?from=codefree-o&randomCode=ab12&code=pasted-code"
	if err := ctl.CompleteInput(context.Background(), state, pasted); err != nil {
		t.Fatalf("CompleteInput 失败: %v", err)
	}
	if !ctl.Completed(state) {
		t.Fatal("粘贴完成后应能轮询到 completed=true")
	}
	if snap := mgr.Status(); snap.Status != auth.StatusAuthorized {
		t.Fatalf("Manager 状态不符: %+v", snap)
	}
	if _, present, err := auth.LoadFile(path); err != nil || !present {
		t.Fatalf("凭据应已落盘: %v present=%v", err, present)
	}
}

// CallbackURL 能把 state 映射回本机回调地址（控制台展示用）。
func TestAuthControllerCallbackURL(t *testing.T) {
	ctl, _, _, _ := newTestAuthController(t, okTokenHandler)
	if _, ok := ctl.CallbackURL("nope"); ok {
		t.Fatal("未知 state 不该返回回调地址")
	}
	_, state, err := ctl.Start("http://127.0.0.1:18080")
	if err != nil {
		t.Fatal(err)
	}
	cb, ok := ctl.CallbackURL(state)
	if !ok {
		t.Fatal("已知 state 应返回回调地址")
	}
	if !strings.HasPrefix(cb, "http://127.0.0.1:18080/oauth2callback?") {
		t.Fatalf("回调地址不符: %q", cb)
	}
}

// 未启用登录时不 panic：nil AuthControl 由 api 层返回 501（此处只确认构造函数不崩）。
func TestNewAuthControllerWithNilFlow(t *testing.T) {
	ctl := newAuthController(nil, nil)
	if ctl == nil {
		t.Fatal("应返回非 nil 适配器")
	}
	if _, _, err := ctl.Start("http://127.0.0.1:1/cb"); err == nil {
		t.Fatal("nil flow 时 Start 应报错而不是 panic")
	}
}

// 额外覆盖：刷新失败时的错误文案可读（供控制台展示），且不泄露 token。
func TestAuthControllerErrorIsReadable(t *testing.T) {
	ctl, _, _, _ := newTestAuthController(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"server_error","error_description":"upstream busy"}`))
	})
	_, state, err := ctl.Start("http://127.0.0.1:18080")
	if err != nil {
		t.Fatal(err)
	}
	err = ctl.Complete(context.Background(), state, "c")
	if err == nil {
		t.Fatal("应报错")
	}
	msg := err.Error()
	if !strings.Contains(msg, "503") || !strings.Contains(msg, "upstream busy") {
		t.Fatalf("错误应带上游状态与说明: %q", msg)
	}
	if strings.Contains(msg, "the-code") {
		t.Fatal("错误信息不得包含授权码")
	}
}

// 真实上游只回 code + randomCode：适配层同样要落盘并标记完成。
func TestAuthControllerCompleteByRandomCode(t *testing.T) {
	ctl, mgr, path, _ := newTestAuthController(t, okTokenHandler)
	state := startAuthFlow(t, ctl)
	callback, ok := ctl.CallbackURL(state)
	if !ok {
		t.Fatal("已知 state 应返回回调地址")
	}
	u, err := url.Parse(callback)
	if err != nil {
		t.Fatal(err)
	}
	randomCode := u.Query().Get("randomCode")
	if randomCode == "" {
		t.Fatalf("回调地址缺少 randomCode：%q", callback)
	}
	if err := ctl.CompleteByRandomCode(context.Background(), randomCode, "the-code"); err != nil {
		t.Fatalf("按 randomCode 完成失败：%v", err)
	}
	if !ctl.Completed(state) {
		t.Fatal("完成后应能轮询到 completed=true")
	}
	if snap := mgr.Status(); snap.Status != auth.StatusAuthorized {
		t.Fatalf("Manager 状态不符: %+v", snap)
	}
	if _, present, err := auth.LoadFile(path); err != nil || !present {
		t.Fatalf("凭据应已落盘: %v present=%v", err, present)
	}
}

// 确保测试不被时钟/网络拖慢：Start+Complete 全流程应在秒级完成。
func TestAuthControllerLatencyBudget(t *testing.T) {
	ctl, _, _, _ := newTestAuthController(t, okTokenHandler)
	start := time.Now()
	_, state, err := ctl.Start("http://127.0.0.1:18080")
	if err != nil {
		t.Fatal(err)
	}
	if err := ctl.Complete(context.Background(), state, "c"); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("本地登录流程耗时异常: %s", d)
	}
}
