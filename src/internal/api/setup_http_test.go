// setup_http_test.go 覆盖 `/setup.sh` `/setup.ps1` 的下载行为与来源限制（UC-UI-03、UC-SEC-03）。
package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"codefree2api/internal/config"
)

// getSetup 用指定 Host 头请求安装器脚本。
func getSetup(t *testing.T, srv *Server, path, host string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if host != "" {
		req.Host = host
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

// TestSetupScriptsServed 验证两个脚本以附件形式下发，且默认地址被改写为请求 Host。
func TestSetupScriptsServed(t *testing.T) {
	srv := newTestServer(t, func(o *Options) {
		o.Config = &config.Config{ListenAddr: "127.0.0.1:17963"}
	})
	cases := []struct {
		path    string
		ctype   string
		anchor  string
		notHave string
	}{
		{"/setup.sh", "text/x-shellscript", "DEFAULT_ORIGIN='http://127.0.0.1:17963'", "DEFAULT_ORIGIN='http://127.0.0.1:7864'"},
		{"/setup.ps1", "text/plain", "$defaultOrigin = 'http://127.0.0.1:17963'", "$defaultOrigin = 'http://127.0.0.1:7864'"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			rec := getSetup(t, srv, tc.path, "127.0.0.1:17963")
			if rec.Code != http.StatusOK {
				t.Fatalf("应为 200，实际 %d：%s", rec.Code, rec.Body.String())
			}
			if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, tc.ctype) {
				t.Fatalf("Content-Type 应含 %q，实际 %q", tc.ctype, ct)
			}
			if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
				t.Fatalf("应作为附件下载，实际 %q", cd)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("应禁止缓存，实际 %q", rec.Header().Get("Cache-Control"))
			}
			if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatal("应带 nosniff")
			}
			body := rec.Body.String()
			if !strings.Contains(body, tc.anchor) {
				t.Fatalf("脚本里应含 %q", tc.anchor)
			}
			if strings.Contains(body, tc.notHave) {
				t.Fatalf("不应残留旧默认地址 %q", tc.notHave)
			}
		})
	}
}

// TestSetupScriptsAcceptLocalhostAndIPv6 验证回环别名都放行。
func TestSetupScriptsAcceptLocalhostAndIPv6(t *testing.T) {
	srv := newTestServer(t, nil)
	for _, host := range []string{"localhost:7864", "127.0.0.1:7864", "[::1]:7864"} {
		if rec := getSetup(t, srv, "/setup.sh", host); rec.Code != http.StatusOK {
			t.Fatalf("Host=%s 应放行，实际 %d", host, rec.Code)
		}
	}
}

// TestSetupScriptsRejectForeignHost 是 UC-SEC-03：非本机 Host 必须拒绝生成。
func TestSetupScriptsRejectForeignHost(t *testing.T) {
	srv := newTestServer(t, func(o *Options) {
		o.Config = &config.Config{ListenAddr: "127.0.0.1:7864"}
	})
	for _, host := range []string{"evil.example.com", "192.168.1.10:7864", "10.0.0.5"} {
		rec := getSetup(t, srv, "/setup.sh", host)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("Host=%s 应 403，实际 %d", host, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "setup_host_rejected") {
			t.Fatalf("Host=%s 错误码不符：%s", host, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "DEFAULT_ORIGIN") {
			t.Fatalf("拒绝时不得返回脚本内容")
		}
	}
}

// TestSetupScriptsAllowConfiguredListenHost 验证显式绑定内网地址时该主机名可用。
func TestSetupScriptsAllowConfiguredListenHost(t *testing.T) {
	srv := newTestServer(t, func(o *Options) {
		o.Config = &config.Config{ListenAddr: "192.168.1.10:7864"}
	})
	if rec := getSetup(t, srv, "/setup.sh", "192.168.1.10:7864"); rec.Code != http.StatusOK {
		t.Fatalf("配置的监听主机应放行，实际 %d", rec.Code)
	}
	if rec := getSetup(t, srv, "/setup.sh", "192.168.1.11:7864"); rec.Code != http.StatusForbidden {
		t.Fatalf("同网段其他主机应拒绝，实际 %d", rec.Code)
	}
}

// TestSetupScriptsWildcardListenRejectsForeign 验证 0.0.0.0 监听时只允许回环。
func TestSetupScriptsWildcardListenRejectsForeign(t *testing.T) {
	srv := newTestServer(t, func(o *Options) {
		o.Config = &config.Config{ListenAddr: "0.0.0.0:7864"}
	})
	if rec := getSetup(t, srv, "/setup.sh", "192.168.1.10:7864"); rec.Code != http.StatusForbidden {
		t.Fatalf("通配监听下非回环应拒绝，实际 %d", rec.Code)
	}
	if rec := getSetup(t, srv, "/setup.sh", "127.0.0.1:7864"); rec.Code != http.StatusOK {
		t.Fatalf("回环应放行，实际 %d", rec.Code)
	}
}

// TestSetupScriptsWrongMethod 验证非 GET 回 JSON 404（方法不匹配不再返回 405，§18.3）。
func TestSetupScriptsWrongMethod(t *testing.T) {
	srv := newTestServer(t, nil)
	req := httptest.NewRequest(http.MethodPost, "/setup.sh", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST 应为 404，实际 %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"code":"not_found"`) {
		t.Fatalf("应为 JSON not_found: %s", rec.Body.String())
	}
}
