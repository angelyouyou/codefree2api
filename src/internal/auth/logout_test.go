// logout_test.go 覆盖登出的三件事：撤销（尽力而为）、安全擦除、与刷新的竞态。
//
// 上游撤销的**真实接口并不存在**（§5.5.3 实测 14 条候选路径全部 501），
// 所以这里测的是"配了端点时的形状"与"没配端点时绝不发请求"，
// 而不是"撤销成功"这一不存在的上游行为。

package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// 配了 RevokeURL 时：按 RFC 7009 形状发 refresh_token，并把本地文件清掉。
func TestLogoutRevokesUpstreamWhenConfigured(t *testing.T) {
	var gotForm map[string]string
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_ = r.ParseForm()
		gotForm = map[string]string{
			"token":           r.PostForm.Get("token"),
			"token_type_hint": r.PostForm.Get("token_type_hint"),
			"client_id":       r.PostForm.Get("client_id"),
			"client_secret":   r.PostForm.Get("client_secret"),
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	path := authPath(t)
	writeAuthFile(t, path, Credential{
		AccessToken: "at", RefreshToken: "rt-secret",
		AccessTokenExpiresAt: time.Now().Add(time.Hour),
		UserID:               "373814",
	})
	m, err := NewManager(Options{Path: path, RevokeURL: srv.URL, ClientSecret: "sec"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Logout(context.Background()); err != nil {
		t.Fatalf("登出应成功：%v", err)
	}
	if calls != 1 {
		t.Fatalf("应恰好调用一次撤销端点，实际 %d", calls)
	}
	if gotForm["token"] != "rt-secret" || gotForm["token_type_hint"] != "refresh_token" {
		t.Fatalf("撤销参数形状不符：%v", gotForm)
	}
	if gotForm["client_id"] == "" || gotForm["client_secret"] != "sec" {
		t.Fatalf("撤销应带 client_id/client_secret：%v", gotForm)
	}
	if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("登出后 auth 文件必须不存在：%v", statErr)
	}
	if st := m.Status(); st.Status != StatusUnauthenticated {
		t.Fatalf("状态应为 unauthenticated，实际 %v", st.Status)
	}
}

// 没配 RevokeURL（默认）：绝不发任何网络请求——上游没有撤销接口，乱打只会制造噪音。
func TestLogoutWithoutRevokeURLSkipsNetwork(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	path := authPath(t)
	writeAuthFile(t, path, Credential{AccessToken: "at", RefreshToken: "rt", AccessTokenExpiresAt: time.Now().Add(time.Hour)})
	m, err := NewManager(Options{Path: path, HTTP: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Logout(context.Background()); err != nil {
		t.Fatalf("登出应成功：%v", err)
	}
	if calls != 0 {
		t.Fatalf("未配置端点时不应发请求，实际 %d 次", calls)
	}
}

// 撤销端点失败（500）：登出仍必须成功，且本地文件必须已经清掉。
func TestLogoutSucceedsWhenRevokeFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	path := authPath(t)
	writeAuthFile(t, path, Credential{AccessToken: "at", RefreshToken: "rt", AccessTokenExpiresAt: time.Now().Add(time.Hour)})
	m, err := NewManager(Options{Path: path, RevokeURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Logout(context.Background()); err != nil {
		t.Fatalf("撤销失败不应让登出失败：%v", err)
	}
	if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("本地凭据必须已删除：%v", statErr)
	}
	if st := m.Status(); st.Status != StatusUnauthenticated {
		t.Fatalf("状态应为 unauthenticated，实际 %v", st.Status)
	}
}

// 登出与刷新撞车：刷新已经拿到新令牌，但登出先发生 → 结果必须作废，绝不能把凭据写回磁盘。
func TestLogoutDiscardsInFlightRefresh(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		_, _ = w.Write([]byte(`{"access_token":"at-new","expires_in":"86400","refresh_token":"rt-new","refresh_token_expires_in":"864000"}`))
	}))
	t.Cleanup(srv.Close)

	path := authPath(t)
	writeAuthFile(t, path, Credential{
		AccessToken: "at-old", RefreshToken: "rt-old",
		AccessTokenExpiresAt: time.Now().Add(-time.Minute), // 已过期 → Refresh 会真的去打上游
		CfToken:              "cf-old", CfRefreshToken: "xr-old",
		CfRefreshExpiresAt: time.Now().Add(-time.Minute),
	})
	m, err := NewManager(Options{Path: path, TokenURL: srv.URL, RevokeURL: ""})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	wg.Add(1)
	var refreshErr error
	go func() {
		defer wg.Done()
		refreshErr = m.Refresh(context.Background(), false)
	}()

	<-entered
	if err := m.Logout(context.Background()); err != nil {
		t.Fatalf("登出应成功：%v", err)
	}
	close(release)
	wg.Wait()

	if !errors.Is(refreshErr, ErrLoggedOut) {
		t.Fatalf("刷新应因登出作废（ErrLoggedOut），实际 %v", refreshErr)
	}
	if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("刷新结果不得把凭据写回磁盘：%v", statErr)
	}
	if st := m.Status(); st.Status != StatusUnauthenticated {
		t.Fatalf("状态应保持 unauthenticated，实际 %v", st.Status)
	}
	cred, _ := m.Credential()
	if cred.AccessToken != "" {
		t.Fatalf("内存里也不该再持有令牌：%+v", cred)
	}
}

// secureRemove 要能删掉普通文件，且对不存在的文件视作成功（登出必须无条件生效）。
func TestSecureRemoveOverwritesThenDeletes(t *testing.T) {
	dir := t.TempDir()
	path := dir + string(os.PathSeparator) + "auth.json"
	payload := strings.Repeat("secret-token-", 32)
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := secureRemove(path); err != nil {
		t.Fatalf("擦除失败：%v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("文件应已删除：%v", err)
	}
	if err := secureRemove(path); err != nil {
		t.Fatalf("文件不存在时应视作成功：%v", err)
	}
}
