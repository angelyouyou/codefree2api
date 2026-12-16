// upstream_wire_test.go 覆盖装配层：凭据适配、客户端构造、目录同步（成功/失败/降级）。

package bootstrap

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"codefree2api/internal/auth"
	"codefree2api/internal/config"
	"codefree2api/internal/model"
	"codefree2api/internal/upstream"
)

// testLogger 是丢弃一切输出的日志器（layered 断言只看行为，不看日志文本）。
type testLogger struct{ warns []string }

// Debug 忽略。
func (l *testLogger) Debug(string, ...any) {}

// Info 忽略。
func (l *testLogger) Info(string, ...any) {}

// Warn 记录消息，便于断言"缺密钥时有告警"。
func (l *testLogger) Warn(msg string, _ ...any) { l.warns = append(l.warns, msg) }

// Error 忽略。
func (l *testLogger) Error(string, ...any) {}

// providersServer 返回固定目录响应。
func providersServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != upstream.PathProviders {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// newTestAuthManager 构造一个指向临时文件的授权管理器。
func newTestAuthManager(t *testing.T) *auth.Manager {
	t.Helper()
	mgr, err := auth.NewManager(auth.Options{Path: filepath.Join(t.TempDir(), "auth.json")})
	if err != nil {
		t.Fatalf("构造 Manager 失败: %v", err)
	}
	return mgr
}

// newUpstreamTestClient 按测试服务器地址构造真实客户端（固定 app id 与 base64 密钥）。
func newUpstreamTestClient(t *testing.T, baseURL string) *upstream.Client {
	t.Helper()
	client, err := upstream.New(upstream.Options{
		BaseURL: baseURL, AppID: auth.DefaultClientID,
		SigningSecret: "c2VjcmV0", // "secret"
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// assertCatalogModelFields 校验同步后目录里单个模型的字段映射（长度、能力、归属）。
func assertCatalogModelFields(t *testing.T, cat *model.Catalog, id string) {
	t.Helper()
	got, err := cat.Resolve(id)
	if err != nil {
		t.Fatalf("解析模型失败: %v", err)
	}
	if got.ContextWindow != 128000 || got.MaxOutputTokens != 8192 ||
		!got.Capabilities.Reasoning || !got.Capabilities.Tools || got.OwnedBy != "p1" {
		t.Fatalf("目录字段映射不符: %+v", got)
	}
}

// assertResyncAddsNothing 校验同一份目录再次同步不产生新增（条数为 0）。
func assertResyncAddsNothing(t *testing.T, client *upstream.Client, cat *model.Catalog, lg *testLogger) {
	t.Helper()
	n2, err := syncCatalog(context.Background(), client, cat, lg)
	if err != nil {
		t.Fatalf("第二次同步失败: %v", err)
	}
	if n2 != 0 {
		t.Fatalf("重复同步不应新增，实际 %d", n2)
	}
}

// 同步成功：上游模型写进目录，条数为**新增**条数，目录不再标记为内置。
func TestSyncCatalogSuccess(t *testing.T) {
	srv := providersServer(t, `{"data":[{"id":"p1","models":[
		{"model":"deepseek-v4","name":"DeepSeek V4","context_length":128000,"max_tokens":8192,
		 "capabilities":{"reasoning":true,"tools":true}},
		{"model":"glm-5","context_length":200000}
	]}]}`)
	client := newUpstreamTestClient(t, srv.URL)
	cat := model.NewCatalog(&testLogger{}, nil)
	lg := &testLogger{}

	n, err := syncCatalog(context.Background(), client, cat, lg)
	if err != nil {
		t.Fatalf("同步失败: %v", err)
	}
	if n != 2 {
		t.Fatalf("应新增 2 个模型，实际 %d", n)
	}
	if cat.UsingBuiltin() {
		t.Error("同步成功后不该再标记为内置目录")
	}
	assertCatalogModelFields(t, cat, "deepseek-v4")
	// 再次同步同一份目录：没有新增，条数为 0。
	assertResyncAddsNothing(t, client, cat, lg)
}

// 缺密钥：错误信息必须点名环境变量，用户才知道该配什么。
func TestSyncCatalogWithoutSecret(t *testing.T) {
	client, err := upstream.New(upstream.Options{BaseURL: "http://127.0.0.1:1", AppID: auth.DefaultClientID})
	if err != nil {
		t.Fatal(err)
	}
	cat := model.NewCatalog(&testLogger{}, nil)
	_, err = syncCatalog(context.Background(), client, cat, &testLogger{})
	if err == nil {
		t.Fatal("缺密钥应报错")
	}
	if !strings.Contains(err.Error(), EnvSigningSecret) {
		t.Fatalf("错误应点名环境变量 %s，实际 %v", EnvSigningSecret, err)
	}
}

// 上游不可用：错误透出，目录保持原样（回退内置 4 个模型）。
func TestSyncCatalogUpstreamDown(t *testing.T) {
	client, err := upstream.New(upstream.Options{
		BaseURL: "http://127.0.0.1:1", AppID: auth.DefaultClientID, SigningSecret: "c2VjcmV0",
	})
	if err != nil {
		t.Fatal(err)
	}
	cat := model.NewCatalog(&testLogger{}, nil)
	before := cat.Len()
	if _, err := syncCatalog(context.Background(), client, cat, &testLogger{}); err == nil {
		t.Fatal("上游不可用应报错")
	}
	if cat.Len() != before || !cat.UsingBuiltin() {
		t.Fatalf("失败后目录应保持不变，实际 len=%d builtin=%v", cat.Len(), cat.UsingBuiltin())
	}
}

// 上游返回空目录：Sync 拒绝清空，错误说明"已保留现有目录"。
func TestSyncCatalogEmptyUpstream(t *testing.T) {
	srv := providersServer(t, `{"data":[]}`)
	client, err := upstream.New(upstream.Options{
		BaseURL: srv.URL, AppID: auth.DefaultClientID, SigningSecret: "c2VjcmV0",
	})
	if err != nil {
		t.Fatal(err)
	}
	cat := model.NewCatalog(&testLogger{}, nil)
	_, err = syncCatalog(context.Background(), client, cat, &testLogger{})
	if err == nil || !errors.Is(err, upstream.ErrNoModels) {
		t.Fatalf("空目录应返回 ErrNoModels，实际 %v", err)
	}
}

// nil 依赖要报错而不是 panic。
func TestSyncCatalogNilDeps(t *testing.T) {
	cat := model.NewCatalog(&testLogger{}, nil)
	if _, err := syncCatalog(context.Background(), nil, cat, &testLogger{}); err == nil {
		t.Error("nil 客户端应报错")
	}
	client, _ := upstream.New(upstream.Options{BaseURL: "http://127.0.0.1:1", AppID: "a", SigningSecret: "c2VjcmV0"})
	if _, err := syncCatalog(context.Background(), client, nil, &testLogger{}); err == nil {
		t.Error("nil 目录应报错")
	}
}

// 凭据适配：未授权时不给 token；授权后给出 token 与身份。
func TestAuthCredentials(t *testing.T) {
	mgr := newTestAuthManager(t)
	c := authCredentials{mgr: mgr}
	if got := c.AccessToken(context.Background()); got != "" {
		t.Fatalf("未授权不该给 token，实际 %q", got)
	}
	if u, p := c.Identity(); u != "" || p != "" {
		t.Fatalf("未授权不该有身份，实际 %q/%q", u, p)
	}

	mgr.SetCredential(auth.Credential{
		AccessToken: "tok-1", UserID: "u-9", ProjectID: "p-9",
	})
	if got := c.AccessToken(context.Background()); got != "tok-1" {
		t.Fatalf("token 不符: %q", got)
	}
	if u, p := c.Identity(); u != "u-9" || p != "p-9" {
		t.Fatalf("身份不符: %q/%q", u, p)
	}
}

// nil Manager 时适配器安全返回空（不上游崩、不 panic）。
func TestAuthCredentialsNilManager(t *testing.T) {
	c := authCredentials{mgr: nil}
	if c.AccessToken(context.Background()) != "" {
		t.Error("nil manager 应返回空 token")
	}
	if u, p := c.Identity(); u != "" || p != "" {
		t.Error("nil manager 应返回空身份")
	}
}

// 构造客户端：没有密钥时不阻止启动，但必须告警且签名器不就绪。
func TestNewUpstreamClientWithoutSecretWarns(t *testing.T) {
	t.Setenv(EnvSigningSecret, "")
	lg := &testLogger{}
	cfg := &config.Config{BaseURL: upstream.DefaultBaseURL, ClientVersion: "1.2.3"}
	client, err := newUpstreamClient(cfg, newTestAuthManager(t), lg)
	if err != nil {
		t.Fatalf("缺密钥不该导致构造失败: %v", err)
	}
	if client == nil {
		t.Fatal("应返回可用客户端")
	}
	if client.SignerReady() {
		t.Fatal("没有密钥时签名器不应就绪")
	}
	found := false
	for _, w := range lg.warns {
		if strings.Contains(w, "签名密钥") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("缺密钥必须告警，实际 %v", lg.warns)
	}
}

// 环境变量提供密钥后，签名器必须就绪。
func TestNewUpstreamClientWithEnvSecret(t *testing.T) {
	t.Setenv(EnvSigningSecret, EnvOverrideSecretForTest)
	cfg := &config.Config{BaseURL: upstream.DefaultBaseURL, ClientVersion: "1.2.3"}
	client, err := newUpstreamClient(cfg, newTestAuthManager(t), &testLogger{})
	if err != nil {
		t.Fatal(err)
	}
	if !client.SignerReady() {
		t.Fatal("环境变量密钥应让签名器就绪")
	}
}

// resolveSigningSecret：环境变量优先，其次才用发布构建注入的值。
func TestResolveSigningSecretPrecedence(t *testing.T) {
	old := upstream.CompiledSigningSecret
	t.Cleanup(func() { upstream.CompiledSigningSecret = old })

	t.Setenv(EnvSigningSecret, "")
	upstream.CompiledSigningSecret = EnvOverrideSecretForTest
	if got, source := resolveSigningSecret(); got != EnvOverrideSecretForTest || source != "compiled" {
		t.Fatalf("没有环境变量时应回退编译期密钥，got=%q source=%q", got, source)
	}

	t.Setenv(EnvSigningSecret, "c2VjcmV0")
	if got, source := resolveSigningSecret(); got != "c2VjcmV0" || source != "env" {
		t.Fatalf("环境变量应覆盖编译期密钥，got=%q source=%q", got, source)
	}

	upstream.CompiledSigningSecret = ""
	t.Setenv(EnvSigningSecret, "")
	if got, source := resolveSigningSecret(); got != "" || source != "" {
		t.Fatalf("两者都为空时应返回空，got=%q source=%q", got, source)
	}
}

// 发布包没有 .env 时，编译期注入的密钥也必须让签名器就绪。
func TestNewUpstreamClientUsesCompiledSecret(t *testing.T) {
	old := upstream.CompiledSigningSecret
	t.Cleanup(func() { upstream.CompiledSigningSecret = old })
	t.Setenv(EnvSigningSecret, "")
	upstream.CompiledSigningSecret = EnvOverrideSecretForTest

	cfg := &config.Config{BaseURL: upstream.DefaultBaseURL, ClientVersion: "1.2.3"}
	client, err := newUpstreamClient(cfg, newTestAuthManager(t), &testLogger{})
	if err != nil {
		t.Fatal(err)
	}
	if !client.SignerReady() {
		t.Fatal("编译期注入的密钥应让签名器就绪")
	}
}

// EnvOverrideSecretForTest 是一个合法 base64 的测试密钥（32 字节 0x2a），不是真实密钥。
const EnvOverrideSecretForTest = "KioqKioqKioqKioqKioqKioqKioqKioqKioqKioqKio="

// 非法 base 地址：构造期失败（早失败优于运行时费解错误）。
func TestNewUpstreamClientBadBaseURL(t *testing.T) {
	t.Setenv(EnvSigningSecret, "c2VjcmV0")
	cfg := &config.Config{BaseURL: "ftp://files.example"}
	if _, err := newUpstreamClient(cfg, newTestAuthManager(t), &testLogger{}); err == nil {
		t.Fatal("非法 base 应报错")
	}
}

// 有密钥时不产生告警（避免日志噪音）。
func TestNewUpstreamClientWithSecretQuiet(t *testing.T) {
	t.Setenv(EnvSigningSecret, "c2VjcmV0")
	lg := &testLogger{}
	cfg := &config.Config{BaseURL: "https://www.srdcloud.cn", ClientVersion: "1.2.3"}
	if _, err := newUpstreamClient(cfg, newTestAuthManager(t), lg); err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	if len(lg.warns) != 0 {
		t.Fatalf("配好密钥后不该告警，实际 %v", lg.warns)
	}
}

// firstNonEmpty 的边界：全空返回空串、去空白。
func TestFirstNonEmpty(t *testing.T) {
	if got := firstNonEmpty("", "  ", "x"); got != "x" {
		t.Fatalf("应为 x，实际 %q", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Fatalf("全空应为空串，实际 %q", got)
	}
	if got := firstNonEmpty("  a  "); got != "a" {
		t.Fatalf("应去空白，实际 %q", got)
	}
}
