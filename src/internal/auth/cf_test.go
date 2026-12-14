// cf_test.go 覆盖 CodeFree 会话令牌链（§5.5 第二步与续期）：
// 登录后用 access_token 取 x_cf_token、用 x_cf_refresh_token 续期并轮换、
// 两条链互不阻塞、以及"没有 cf 刷新令牌就明确报错"。
//
// 响应形状全部照抄 2026-12-12 真实抓包（字符串形式的 expires_in、uuid 形态的 x_cf_token）。

package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// userInfoServer 是假的 /api/usercenterbackend/user：校验 Bearer 头并回 cf 令牌字段。
func userInfoServer(t *testing.T, wantJWT string) (*httptest.Server, *int32) {
	t.Helper()
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if got := r.Header.Get("Authorization"); got != "Bearer "+wantJWT {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":373814,"login":"tester",` +
			`"cf_token":"cf-1","cf_token_expires_in":"604800",` +
			`"x_cf_token":"xc-1","x_cf_token_expires_in":"1800",` +
			`"x_cf_refresh_token":"xr-1","x_cf_refresh_token_expires_in":"604800"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// 登录第二步：把 x_cf_token / x_cf_refresh_token 与绝对过期时间一起带回。
func TestLoginFetchesCfToken(t *testing.T) {
	clock := newClock()
	tokenSrv := newTokenServer(t, nil)
	infoSrv, calls := userInfoServer(t, "new-token")

	f := NewLoginFlow(LoginOptions{
		TokenURL: tokenSrv.URL, UserInfoURL: infoSrv.URL, Now: clock.Now, HTTP: tokenSrv.Client(),
	})
	_, state, err := f.StartSession("http://127.0.0.1:7864")
	if err != nil {
		t.Fatal(err)
	}
	cred, err := f.Complete(context.Background(), state, "code-1")
	if err != nil {
		t.Fatalf("登录应成功：%v", err)
	}
	if atomic.LoadInt32(calls) != 1 {
		t.Fatalf("应恰好取一次用户信息，实际 %d", calls)
	}
	if cred.CfToken != "xc-1" || cred.CfRefreshToken != "xr-1" {
		t.Fatalf("cf 令牌解析不符: %+v", cred)
	}
	if got, want := cred.CfTokenExpiresAt, clock.Now().Add(1800*time.Second); !got.Equal(want) {
		t.Fatalf("x_cf_token 过期时间：want %v got %v", want, got)
	}
	if got, want := cred.CfRefreshExpiresAt, clock.Now().Add(604800*time.Second); !got.Equal(want) {
		t.Fatalf("x_cf_refresh_token 过期时间：want %v got %v", want, got)
	}
}

// 用户信息接口失败时不该让整次登录作废（授权码已消费，重试成本高）。
func TestLoginSurvivesCfTokenFailure(t *testing.T) {
	clock := newClock()
	tokenSrv := newTokenServer(t, nil)
	infoSrv, _ := userInfoServer(t, "别的 JWT")

	f := NewLoginFlow(LoginOptions{
		TokenURL: tokenSrv.URL, UserInfoURL: infoSrv.URL, Now: clock.Now, HTTP: tokenSrv.Client(),
	})
	_, state, err := f.StartSession("http://127.0.0.1:7864")
	if err != nil {
		t.Fatal(err)
	}
	cred, err := f.Complete(context.Background(), state, "code-1")
	if err != nil {
		t.Fatalf("cf 令牌取不到也不应让登录失败：%v", err)
	}
	if cred.AccessToken != "new-token" || cred.CfToken != "" {
		t.Fatalf("应保留标准令牌、cf 令牌为空: %+v", cred)
	}
}

// 未配置 UserInfoURL（单测默认）时不发任何额外请求。
func TestLoginSkipsCfTokenWhenNotConfigured(t *testing.T) {
	clock := newClock()
	tokenSrv := newTokenServer(t, nil)
	f := NewLoginFlow(LoginOptions{TokenURL: tokenSrv.URL, Now: clock.Now, HTTP: tokenSrv.Client()})
	_, state, err := f.StartSession("http://127.0.0.1:7864")
	if err != nil {
		t.Fatal(err)
	}
	cred, err := f.Complete(context.Background(), state, "code-1")
	if err != nil {
		t.Fatal(err)
	}
	if cred.CfToken != "" {
		t.Fatalf("未配置用户信息端点时不该有 cf 令牌，实际 %q", cred.CfToken)
	}
	if got := atomic.LoadInt32(&tokenSrv.calls); got != 1 {
		t.Fatalf("只应换一次码，实际 %d 次请求", got)
	}
}

// cf 续期：带 client_secret + x_cf_refresh_token，成功后轮换两个 token 并落盘。
func TestManagerRefreshesCfToken(t *testing.T) {
	clock := newClock()
	srv, capture := newCfRefreshServer(t)
	path := authPath(t)
	writeCfExpiredAuthFile(t, path, clock)
	m, err := NewManager(Options{Path: path, TokenURL: srv.URL, ClientSecret: "sec-1", Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Refresh(context.Background(), false); err != nil {
		t.Fatalf("cf 续期应成功：%v", err)
	}
	assertCfRefreshForm(t, capture.form)
	assertCfCredentialRotated(t, m, clock)
	// 落盘后重新加载，cf 字段必须还在（否则重启即失去 chat 能力）。
	assertCfCredentialPersisted(t, path)
}

// cfRefreshCapture 记录假 cf 续期端点收到的表单，供断言复用。
type cfRefreshCapture struct {
	form map[string]string
}

// newCfRefreshServer 启动只回 cf 续期成功响应的假端点，并返回表单捕获器。
func newCfRefreshServer(t *testing.T) (*httptest.Server, *cfRefreshCapture) {
	t.Helper()
	capture := &cfRefreshCapture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		capture.form = map[string]string{}
		for k := range r.PostForm {
			capture.form[k] = r.PostForm.Get(k)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"xc-2","token_type":"bearer","expires_in":"1800",` +
			`"refresh_token":"xr-2","refresh_token_expires_in":"604800",` +
			`"x_cf_token":"xc-2","x_cf_token_expires_in":"1800",` +
			`"x_cf_refresh_token":"xr-2","x_cf_refresh_token_expires_in":"604800"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, capture
}

// writeCfExpiredAuthFile 写入标准链新鲜、cf 链已过期的凭据，触发 cf 续期分支。
func writeCfExpiredAuthFile(t *testing.T, path string, clock *fakeClock) {
	t.Helper()
	writeAuthFile(t, path, Credential{
		AccessToken:          "at-1",
		RefreshToken:         "rt-1",
		AccessTokenExpiresAt: clock.Now().Add(5 * time.Hour), // 标准链仍新鲜
		CfToken:              "xc-1",
		CfTokenExpiresAt:     clock.Now().Add(-time.Second), // cf 链已过期
		CfRefreshToken:       "xr-1",
		CfRefreshExpiresAt:   clock.Now().Add(24 * time.Hour),
	})
}

// assertCfRefreshForm 校验 cf 续期表单的 grant、刷新令牌与客户端凭据。
func assertCfRefreshForm(t *testing.T, form map[string]string) {
	t.Helper()
	if form["grant_type"] != "refresh_x_cf_token" || form["x_cf_refresh_token"] != "xr-1" {
		t.Fatalf("续期表单不符: %v", form)
	}
	if form["client_secret"] != "sec-1" || form["client_id"] != DefaultClientID {
		t.Fatalf("应带客户端凭据: %v", form)
	}
}

// assertCfCredentialRotated 校验 cf 令牌已轮换、过期时间按 1800s 换算，且标准链未被顺带刷新。
func assertCfCredentialRotated(t *testing.T, m *Manager, clock *fakeClock) {
	t.Helper()
	cred, _ := m.Credential()
	if cred.CfToken != "xc-2" || cred.CfRefreshToken != "xr-2" {
		t.Fatalf("cf 令牌应轮换: %+v", cred)
	}
	if got, want := cred.CfTokenExpiresAt, clock.Now().Add(1800*time.Second); !got.Equal(want) {
		t.Fatalf("cf 过期时间：want %v got %v", want, got)
	}
	// 标准链没到期就不该被顺带刷新（免得白白轮换掉可用的 refresh_token）。
	if cred.AccessToken != "at-1" || cred.RefreshToken != "rt-1" {
		t.Fatalf("标准链不应变化: %+v", cred)
	}
}

// assertCfCredentialPersisted 校验落盘后重新加载仍保留 cf 字段。
func assertCfCredentialPersisted(t *testing.T, path string) {
	t.Helper()
	// 落盘后重新加载，cf 字段必须还在（否则重启即失去 chat 能力）。
	reloaded, present, err := LoadFile(path)
	if err != nil || !present {
		t.Fatalf("重新加载失败: present=%v err=%v", present, err)
	}
	if reloaded.CfToken != "xc-2" || reloaded.CfRefreshToken != "xr-2" {
		t.Fatalf("cf 字段未持久化: %+v", reloaded)
	}
}

// 没有 cf 刷新令牌时给出可读错误，且不误伤标准链（标准链仍可单独刷新成功）。
func TestManagerCfTokenWithoutRefreshToken(t *testing.T) {
	clock := newClock()
	tokenSrv := newTokenServer(t, nil)
	path := authPath(t)
	writeAuthFile(t, path, Credential{
		AccessToken:          "at-1",
		RefreshToken:         "rt-1",
		AccessTokenExpiresAt: clock.Now().Add(-time.Minute),
		CfToken:              "xc-1",
		CfTokenExpiresAt:     clock.Now().Add(-time.Minute),
	})
	m, err := NewManager(Options{Path: path, TokenURL: tokenSrv.URL, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	err = m.Refresh(context.Background(), false)
	if !errors.Is(err, ErrCfTokenUnavailable) {
		t.Fatalf("应报 cf 令牌不可用，实际 %v", err)
	}
	// 标准链的那半仍然成功了：access_token 与 refresh_token 都已更新。
	cred, _ := m.Credential()
	if cred.AccessToken != "new-token" {
		t.Fatalf("标准链应已刷新: %+v", cred)
	}
}

// 假上游返回 400（refresh token 失效）：错误里要带上游原话，便于排障。
func TestRefreshCfTokenRejected(t *testing.T) {
	clock := newClock()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_client","error_description":"Client authentication failed."}`))
	}))
	t.Cleanup(srv.Close)

	_, err := refreshCfToken(context.Background(), srv.Client(), srv.URL, "cid", "sec", "xr-1", clock.Now())
	if !errors.Is(err, ErrCfTokenUnavailable) {
		t.Fatalf("应为 ErrCfTokenUnavailable，实际 %v", err)
	}
	if !strings.Contains(err.Error(), "Client authentication failed.") {
		t.Fatalf("错误里应带上游原话，实际 %v", err)
	}
}

// userInfoResponse 的字段别名要能同时吃 "x_cf_token" 与 "cf_token"。
func TestUserInfoResponseAliases(t *testing.T) {
	var info userInfoResponse
	if err := json.Unmarshal([]byte(`{"cf_token":"only-cf","cf_token_expires_in":600}`), &info); err != nil {
		t.Fatal(err)
	}
	set := info.set(time.Unix(0, 0))
	if set.Token != "only-cf" {
		t.Fatalf("应回落到 cf_token，实际 %q", set.Token)
	}
	if got, want := set.TokenExpiresAt, time.Unix(600, 0); !got.Equal(want) {
		t.Fatalf("数字形式的 cf_token_expires_in 应被接受：want %v got %v", want, got)
	}
}

// 标准刷新响应若**顺带**换发了 cf 令牌，要一并采纳（原版解析 `refresh_cf_token_expires_in` 即此意）；
// 没换发时沿用旧值，且**不能**把旧 cf 令牌的过期时间往前推。
func TestStandardRefreshAdoptsCfFieldsWhenRotated(t *testing.T) {
	clock := newClock()
	oldCfExpiry := clock.Now().Add(10 * time.Minute)
	assertStandardRefreshAdoptsRotatedCf(t, clock, oldCfExpiry)
	assertStandardRefreshKeepsCfWhenNotRotated(t, clock, oldCfExpiry)
}

// assertStandardRefreshAdoptsRotatedCf 情形一：标准刷新响应换了新 cf 令牌，必须一并采纳并按自己的有效期计时。
func assertStandardRefreshAdoptsRotatedCf(t *testing.T, clock *fakeClock, oldCfExpiry time.Time) {
	t.Helper()
	// 情形一：换了新的 cf 令牌。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"at-2","expires_in":"86400","refresh_token":"rt-2",` +
			`"refresh_token_expires_in":"864000","x_cf_token":"xc-new","x_cf_token_expires_in":"1800",` +
			`"x_cf_refresh_token":"xr-new","x_cf_refresh_token_expires_in":"604800"}`))
	}))
	t.Cleanup(srv.Close)

	path := authPath(t)
	writeAuthFile(t, path, Credential{
		AccessToken: "at-1", RefreshToken: "rt-1",
		AccessTokenExpiresAt: clock.Now().Add(time.Minute),
		CfToken:              "xc-old", CfTokenExpiresAt: oldCfExpiry,
		CfRefreshToken: "xr-old", CfRefreshExpiresAt: clock.Now().Add(time.Hour),
	})
	m, err := NewManager(Options{Path: path, TokenURL: srv.URL, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Refresh(context.Background(), false); err != nil {
		t.Fatalf("标准刷新应成功：%v", err)
	}
	cred, _ := m.Credential()
	if cred.CfToken != "xc-new" || cred.CfRefreshToken != "xr-new" {
		t.Fatalf("应采纳响应里的 cf 令牌: %+v", cred)
	}
	if got, want := cred.CfTokenExpiresAt, clock.Now().Add(1800*time.Second); !got.Equal(want) {
		t.Fatalf("新 cf 令牌按自己的有效期计时：want %v got %v", want, got)
	}
}

// assertStandardRefreshKeepsCfWhenNotRotated 情形二：响应里没有 cf 字段时沿用旧值，过期时间不变。
func assertStandardRefreshKeepsCfWhenNotRotated(t *testing.T, clock *fakeClock, oldCfExpiry time.Time) {
	t.Helper()
	// 情形二：响应里没有 cf 字段（真实上游的常见形态）→ 沿用旧值、过期时间不变。
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"at-3","expires_in":"86400","refresh_token":"rt-3",` +
			`"refresh_token_expires_in":"864000"}`))
	}))
	t.Cleanup(srv2.Close)
	path2 := authPath(t)
	writeAuthFile(t, path2, Credential{
		AccessToken: "at-1", RefreshToken: "rt-1",
		AccessTokenExpiresAt: clock.Now().Add(time.Minute),
		CfToken:              "xc-keep", CfTokenExpiresAt: oldCfExpiry,
		CfRefreshToken: "xr-keep", CfRefreshExpiresAt: clock.Now().Add(time.Hour),
	})
	m2, err := NewManager(Options{Path: path2, TokenURL: srv2.URL, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	if err := m2.Refresh(context.Background(), false); err != nil {
		t.Fatalf("标准刷新应成功：%v", err)
	}
	got, _ := m2.Credential()
	if got.CfToken != "xc-keep" || !got.CfTokenExpiresAt.Equal(oldCfExpiry) {
		t.Fatalf("没换发时应沿用旧 cf 令牌与旧过期时间: %+v", got)
	}
}

// 两条链同时续期、且**标准刷新也换了 cf 令牌**时，采纳标准刷新那一组（后发的）。
//
// 边界说明（2026-12-12 实测）：真实上游的标准刷新响应**不带** cf 字段，
// 所以本用例只有自建/桩服务器才触发——它保护的是"上游将来补回 cf 字段"或
// "用户接自建代理"的情形：那种时候若因为"本轮 cf 分支已续过"而丢弃后发的一组，
// 落盘的可能正是已被服务端作废的旧令牌（续期时 400 invalid_client）。
func TestStandardRefreshCfTokensWinOverCfBranch(t *testing.T) {
	clock := newClock()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.PostForm.Get("grant_type") {
		case "refresh_x_cf_token":
			// cf 分支：先换发第二组。
			_, _ = w.Write([]byte(`{"x_cf_token":"xc-branch","x_cf_token_expires_in":"1800",` +
				`"x_cf_refresh_token":"xr-branch","x_cf_refresh_token_expires_in":"604800"}`))
		default:
			// 标准刷新：后换发第三组，也是服务端最终认可的那组。
			_, _ = w.Write([]byte(`{"access_token":"at-2","expires_in":"86400","refresh_token":"rt-2",` +
				`"refresh_token_expires_in":"864000","x_cf_token":"xc-standard","x_cf_token_expires_in":"1800",` +
				`"x_cf_refresh_token":"xr-standard","x_cf_refresh_token_expires_in":"604800"}`))
		}
	}))
	t.Cleanup(srv.Close)

	path := authPath(t)
	writeAuthFile(t, path, Credential{
		AccessToken: "at-1", RefreshToken: "rt-1",
		AccessTokenExpiresAt: clock.Now().Add(-time.Minute), // 两条链都过期 → 两个分支都跑
		CfToken:              "xc-old", CfTokenExpiresAt: clock.Now().Add(-time.Minute),
		CfRefreshToken: "xr-old", CfRefreshExpiresAt: clock.Now().Add(time.Hour),
	})
	m, err := NewManager(Options{Path: path, TokenURL: srv.URL, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Refresh(context.Background(), false); err != nil {
		t.Fatalf("两条链都应刷新成功：%v", err)
	}
	cred, _ := m.Credential()
	if cred.CfToken != "xc-standard" || cred.CfRefreshToken != "xr-standard" {
		t.Fatalf("应采纳标准刷新（后发）的 cf 令牌，实际 cf=%q cf_refresh=%q",
			cred.CfToken, cred.CfRefreshToken)
	}
	if cred.AccessToken != "at-2" || cred.RefreshToken != "rt-2" {
		t.Fatalf("标准链也应更新：%+v", cred)
	}
	// 落盘的也必须是同一组（否则重启后用到的是被作废的令牌）。
	onDisk, _, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if onDisk.CfRefreshToken != "xr-standard" {
		t.Fatalf("落盘应为最新 cf 刷新令牌，实际 %q", onDisk.CfRefreshToken)
	}
}

// TestUserInfoAccountPriority 验证 /user 响应按 email -> name -> login 顺序提取账号标识。
func TestUserInfoAccountPriority(t *testing.T) {
	now := time.Now()
	if got := (userInfoResponse{Email: "a@b.com", Name: "Alice", Login: "alice"}).set(now).Account; got != "a@b.com" {
		t.Fatalf("应优先取 email，实际 %q", got)
	}
	if got := (userInfoResponse{Name: "Alice", Login: "alice"}).set(now).Account; got != "Alice" {
		t.Fatalf("无 email 应回退 name，实际 %q", got)
	}
	if got := (userInfoResponse{Login: "alice"}).set(now).Account; got != "alice" {
		t.Fatalf("无 email/name 应回退 login，实际 %q", got)
	}
}
