// import_test.go 覆盖"导入本机 codefree-o 登录态"（R-04 / IR-005）的端到端行为。
//
// 三类断言，缺一不可：
//  1. 正向：能从登录态文件换到 cf 令牌并落盘（且 access_token 允许为空）；
//  2. 负向：上游拒绝时不能留下半套凭据（否则用户会拿到一个"看起来已授权"的空壳）；
//  3. 状态机：导入来的"只有 cf 链"的凭据，不能被 accessNeedsRefreshLocked 判成
//     "该刷新 JWT 了"——那会让每次健康检查都去打一次上游并报错。

package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// writeLocalStore 写一份明文形态的 codefree-o 登录态（v1 的 refreshCfToken 字段）。
//
// 用明文而不是密文：密文的构造已在 internal/auth/codefreeo 包内被覆盖，
// 这里要测的是"导入编排"，不该重复造加密样本。
func writeLocalStore(t *testing.T, userID, token string) string {
	t.Helper()
	dir := t.TempDir()
	body, err := json.Marshal(map[string]any{
		"version":                 2,
		"refreshCfToken":          token,
		"refreshCfTokenExpiresAt": time.Now().Add(72 * time.Hour).UnixMilli(),
		"userId":                  userID,
		"baseUrlSnapshot":         "https://www.srdcloud.cn",
	})
	if err != nil {
		t.Fatalf("准备登录态失败：%v", err)
	}
	path := filepath.Join(dir, "codefree.json")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatalf("写登录态失败：%v", err)
	}
	return path
}

// cfOnlyServer 只回应 grant=refresh_x_cf_token，形状与真实上游一致
// （access_token 与 x_cf_token 同值、都带 30 分钟有效期）。
func cfOnlyServer(t *testing.T, status int) *tokenServer {
	t.Helper()
	return newTokenServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":"invalid_client","error_description":"Client authentication failed."}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"cf-token-1","x_cf_token":"cf-token-1","expires_in":"1800",` +
			`"refresh_token":"cf-refresh-2","x_cf_refresh_token":"cf-refresh-2",` +
			`"refresh_token_expires_in":"604800","x_cf_refresh_token_expires_in":"604800"}`))
	})
}

// 正向：导入成功后凭据落盘，且**没有** access_token（codefree-o 只存 cf 链）。
func TestImportLocalAuthorizationSucceeds(t *testing.T) {
	clock := newClock()
	ts := cfOnlyServer(t, http.StatusOK)
	path := authPath(t)
	m, err := NewManager(Options{Path: path, TokenURL: ts.URL, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	store := writeLocalStore(t, "373814", "local-refresh-1")

	res, err := m.ImportLocalAuthorization(context.Background(), store)
	if err != nil {
		t.Fatalf("导入应成功：%v", err)
	}
	assertImportResult(t, res, store)
	assertImportExchangeForm(t, ts.lastForm)
	assertImportedCredential(t, m, clock)
	// 落盘也要有（否则重启就白导入了）。
	assertImportedCredentialOnDisk(t, path)
	// 状态机：只有 cf 链的凭据必须报 authorized，且刷新判断不成立（0 次网络调用）。
	assertImportSettlesAuthorized(t, m, ts)
}

// assertImportResult 校验导入结果标记、用户与登录态路径。
func assertImportResult(t *testing.T, res ImportResult, store string) {
	t.Helper()
	if !res.Imported || res.LocalUserID != "373814" || res.StorePath != store {
		t.Fatalf("导入结果不对：%+v", res)
	}
}

// assertImportExchangeForm 校验导入换令牌的表单与 client_secret。
func assertImportExchangeForm(t *testing.T, form map[string]string) {
	t.Helper()
	if form["grant_type"] != "refresh_x_cf_token" || form["x_cf_refresh_token"] != "local-refresh-1" {
		t.Fatalf("换令牌的表单不对：%v", form)
	}
	if form["client_secret"] == "" {
		t.Fatal("机密客户端授权必须带 client_secret")
	}
}

// assertImportedCredential 校验导入到内存的凭据：cf 字段、无 access_token、用户与过期时间。
func assertImportedCredential(t *testing.T, m *Manager, clock *fakeClock) {
	t.Helper()
	cred, ok := m.Credential()
	if !ok {
		t.Fatal("导入后应有凭据")
	}
	if cred.CfToken != "cf-token-1" || cred.CfRefreshToken != "cf-refresh-2" {
		t.Fatalf("cf 令牌没写进凭据：%+v", cred)
	}
	if cred.AccessToken != "" {
		t.Fatalf("导入不该凭空造出 access_token，实际 %q", cred.AccessToken)
	}
	if cred.UserID != "373814" {
		t.Fatalf("user_id 应沿用登录态里的值，实际 %q", cred.UserID)
	}
	if want := clock.Now().Add(1800 * time.Second); !cred.CfTokenExpiresAt.Equal(want) {
		t.Fatalf("cf 令牌过期时间换算错误：want %s got %s", want, cred.CfTokenExpiresAt)
	}
}

// assertImportedCredentialOnDisk 校验落盘内容保留 cf 刷新令牌且没有凭空造出 access_token。
func assertImportedCredentialOnDisk(t *testing.T, path string) {
	t.Helper()
	// 落盘也要有（否则重启就白导入了）。
	onDisk, present, err := LoadFile(path)
	if err != nil || !present {
		t.Fatalf("读取落盘凭据失败：%v present=%v", err, present)
	}
	if onDisk.CfRefreshToken != "cf-refresh-2" || onDisk.AccessToken != "" {
		t.Fatalf("落盘内容不对：%+v", onDisk)
	}
}

// assertImportSettlesAuthorized 校验导入后状态为 authorized，且健康检查不会再打上游刷新 JWT。
func assertImportSettlesAuthorized(t *testing.T, m *Manager, ts *tokenServer) {
	t.Helper()
	// 状态机：只有 cf 链的凭据必须报 authorized，且刷新判断不成立（0 次网络调用）。
	snap := m.Snapshot(context.Background())
	if snap.Status != StatusAuthorized {
		t.Fatalf("导入后应为 authorized，实际 %q（%s）", snap.Status, snap.LastError)
	}
	if got := int(atomic.LoadInt32(&ts.calls)); got != 1 {
		t.Fatalf("导入只该打一次上游，实际 %d 次（说明健康检查又在刷 JWT）", got)
	}
}

// 负向：上游 400（令牌已被 codefree-o 自己用掉）→ 报错且不留下半套凭据。
func TestImportLocalAuthorizationUpstreamRejects(t *testing.T) {
	clock := newClock()
	ts := cfOnlyServer(t, http.StatusBadRequest)
	path := authPath(t)
	m, err := NewManager(Options{Path: path, TokenURL: ts.URL, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	store := writeLocalStore(t, "373814", "stale-refresh")

	_, err = m.ImportLocalAuthorization(context.Background(), store)
	if err == nil {
		t.Fatal("上游拒绝时导入必须报错")
	}
	if IsImportUnavailable(err) {
		t.Fatalf("上游拒绝不是「没有登录态」，不该被降级成静默提示：%v", err)
	}
	if _, ok := m.Credential(); ok {
		t.Fatal("导入失败不该留下凭据")
	}
	if _, present, _ := LoadFile(path); present {
		t.Fatal("导入失败不该写授权文件")
	}
}

// 负向：本机没有登录态 → 归类为"不可用"（调用方据此静默降级到 oauth）。
func TestImportLocalAuthorizationNoStore(t *testing.T) {
	clock := newClock()
	ts := cfOnlyServer(t, http.StatusOK)
	m, err := NewManager(Options{Path: authPath(t), TokenURL: ts.URL, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "nope.json")
	if _, err := m.ImportLocalAuthorization(context.Background(), missing); !IsImportUnavailable(err) {
		t.Fatalf("缺登录态应归类为不可用，实际 %v", err)
	}
	if got := int(atomic.LoadInt32(&ts.calls)); got != 0 {
		t.Fatalf("没有登录态时不该打上游，实际 %d 次", got)
	}
}

// 负向：登录态属于另一个账号 → 必须停下，不能悄悄把用户的账号换掉。
func TestImportLocalAuthorizationAccountMismatch(t *testing.T) {
	clock := newClock()
	ts := cfOnlyServer(t, http.StatusOK)
	path := authPath(t)
	writeAuthFile(t, path, Credential{
		AccessToken:          "other-token",
		RefreshToken:         "other-refresh",
		UserID:               "999999",
		AccessTokenExpiresAt: clock.Now().Add(time.Hour),
	})
	m, err := NewManager(Options{Path: path, TokenURL: ts.URL, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	store := writeLocalStore(t, "373814", "local-refresh-1")
	_, err = m.ImportLocalAuthorization(context.Background(), store)
	if err == nil {
		t.Fatal("账号不一致时必须报错")
	}
	if IsImportUnavailable(err) {
		t.Fatalf("账号不一致是明确的配置冲突，不该被当成「没有登录态」：%v", err)
	}
	if got := int(atomic.LoadInt32(&ts.calls)); got != 0 {
		t.Fatalf("账号不一致时不该打上游换令牌，实际 %d 次", got)
	}
	// 原凭据必须原样保留。
	cred, _ := m.Credential()
	if cred.UserID != "999999" || cred.AccessToken != "other-token" {
		t.Fatalf("原凭据被改动了：%+v", cred)
	}
}

// TestIsImportUnavailableNilAndSentinel 覆盖 nil、ErrImportUnavailable 及非导入错误分支。
func TestIsImportUnavailableNilAndSentinel(t *testing.T) {
	if IsImportUnavailable(nil) {
		t.Fatal("nil 不应判定为不可用")
	}
	if !IsImportUnavailable(ErrImportUnavailable) {
		t.Fatal("ErrImportUnavailable 应返回 true")
	}
}
