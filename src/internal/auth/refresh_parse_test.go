// refresh_parse_test.go 覆盖刷新响应解析的兼容面：info 形态、ID 兜底与过期字段。
package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// b64url 把明文编成 base64url（不带 padding），供 info/JWT 形态用例复用。
func b64url(s string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

// TestDecodeInfoObjectShapes 覆盖 info 的四种线上形态与三类失败输入。
//
// 为什么重要：上游不同部署会按对象 / JSON 字符串 / base64url / JWT 回传用户信息，
// 解不出来时授权会显示"已登录但没有用户 ID"，属于真实报障过的一类问题。
func TestDecodeInfoObjectShapes(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string // 期望的 user_id；空表示应解析失败
	}{
		{"JSON 对象", `{"user_id":"u1","project_id":"p1"}`, "u1"},
		{"JSON 字符串里套对象", `"{\"userId\":\"u2\"}"`, "u2"},
		{"base64url(JSON)", `"` + b64url(`{"uid":"u3"}`) + `"`, "u3"},
		{"JWT 载荷", `"x.` + b64url(`{"id":"u4"}`) + `.y"`, "u4"},
		{"合法 JSON 但无 ID", `{"foo":"bar"}`, ""},
		{"空字符串", `""`, ""},
		{"不是 JSON", `"not-json"`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			info, ok := decodeInfoObject(json.RawMessage(c.raw))
			if c.want == "" {
				if ok {
					t.Fatalf("应解析失败，却得到 %+v", info)
				}
				return
			}
			if !ok {
				t.Fatalf("应解析成功，raw=%s", c.raw)
			}
			if info.UserID != c.want && info.UserIDAlt != c.want && info.UID != c.want && info.ID != c.want {
				t.Fatalf("user_id 期望 %q，实际 %+v", c.want, info)
			}
		})
	}
}

// TestDecodeBase64URL 覆盖带/不带 padding 与非法输入。
func TestDecodeBase64URL(t *testing.T) {
	for _, s := range []string{"aGVsbG8", "aGVsbG8="} {
		got, ok := decodeBase64URL(s)
		if !ok || string(got) != "hello" {
			t.Fatalf("decodeBase64URL(%q) = %q, %v", s, got, ok)
		}
	}
	if _, ok := decodeBase64URL("!!!"); ok {
		t.Fatal("非法 base64 应返回 false")
	}
}

// TestJWTPayload 覆盖正常 JWT、段数不足与载荷非法。
func TestJWTPayload(t *testing.T) {
	payload := b64url(`{"sub":"1"}`)
	if got, ok := jwtPayload("h." + payload + ".s"); !ok || string(got) != `{"sub":"1"}` {
		t.Fatalf("正常 JWT 解析失败: %q %v", got, ok)
	}
	if _, ok := jwtPayload("only-one-part"); ok {
		t.Fatal("段数不足应返回 false")
	}
	if _, ok := jwtPayload("h.!!!.s"); ok {
		t.Fatal("载荷非法应返回 false")
	}
}

// TestTokenResponseIDs 覆盖 info → id_token → 顶层字段的三级兜底顺序。
func TestTokenResponseIDs(t *testing.T) {
	cases := []struct {
		name    string
		resp    tokenResponse
		wantUID string
		wantPID string
	}{
		{
			name:    "info 对象优先",
			resp:    tokenResponse{Info: json.RawMessage(`{"user_id":"iu","project_id":"ip"}`), UserID: "top"},
			wantUID: "iu", wantPID: "ip",
		},
		{
			name:    "info 缺失时读 id_token",
			resp:    tokenResponse{IDToken: "h." + b64url(`{"user_id":"ju","project_id":"jp"}`) + ".s"},
			wantUID: "ju", wantPID: "jp",
		},
		{
			name:    "id_token 缺失时读顶层 uid",
			resp:    tokenResponse{UID: "tu", ProjectID: "tp"},
			wantUID: "tu", wantPID: "tp",
		},
		{
			name: "全空",
			resp: tokenResponse{},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			uid, pid := c.resp.ids()
			if uid != c.wantUID || pid != c.wantPID {
				t.Fatalf("ids() = (%q,%q)，期望 (%q,%q)", uid, pid, c.wantUID, c.wantPID)
			}
		})
	}
}

// TestPickExpiresIn 覆盖 expires_in 三个历史字段名的取值顺序。
func TestPickExpiresIn(t *testing.T) {
	cases := []struct {
		resp tokenResponse
		want int64
	}{
		{tokenResponse{AccessTokenExpiresIn: 300}, 300},
		{tokenResponse{XCfTokenExpiresIn: 120}, 120},
		{tokenResponse{CfTokenExpiresIn: 60}, 60},
		{tokenResponse{}, 0},
	}
	for _, c := range cases {
		if got := pickExpiresIn(c.resp); got != c.want {
			t.Fatalf("pickExpiresIn(%+v) = %d，期望 %d", c.resp, got, c.want)
		}
	}
}

// TestRefreshTransportErrorKinds 确认"取消/超时"与"连不上"给出不同排查方向。
func TestRefreshTransportErrorKinds(t *testing.T) {
	for _, in := range []error{context.Canceled, context.DeadlineExceeded} {
		err := refreshTransportError(in)
		if !errors.Is(err, ErrRefreshFailed) {
			t.Fatalf("%v 应包装 ErrRefreshFailed，实际 %v", in, err)
		}
		if !contains(err.Error(), "取消或超时") {
			t.Fatalf("应提示取消/超时，实际 %q", err)
		}
	}
	err := refreshTransportError(errors.New("dial tcp: connection refused"))
	if !errors.Is(err, ErrRefreshFailed) || !contains(err.Error(), "无法连接上游") {
		t.Fatalf("连接错误文案不符: %v", err)
	}
}

// contains 是局部字符串包含判断，避免为一个断言引入 strings 依赖噪音。
func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// TestFlexIntAndJWTExpiry 覆盖 flexInt 反序列化边界与 jwtExpiry 畸形令牌回退。
func TestFlexIntAndJWTExpiry(t *testing.T) {
	cases := []struct {
		in   string
		want flexInt
	}{
		{`null`, 0},
		{`""`, 0},
		{`"7200"`, 7200},
		{`3600.9`, 3600},
		{`"invalid"`, 0},
	}
	for _, c := range cases {
		var got flexInt
		if err := got.UnmarshalJSON([]byte(c.in)); err != nil || got != c.want {
			t.Fatalf("UnmarshalJSON(%s) = (%d, %v)，期望 (%d, nil)", c.in, got, err, c.want)
		}
	}
	for _, tok := range []string{"", "a.b", "a.!!!.c", "a.e30.c"} {
		if _, ok := jwtExpiry(tok); ok {
			t.Fatalf("畸形/无 exp 的 JWT %q 应返回 false", tok)
		}
	}
}

// TestTruncateAndStatusError 覆盖 truncate 与 refreshStatusError 分支。
func TestTruncateAndStatusError(t *testing.T) {
	if got := truncate("abcdef", 3); got != "abc…" {
		t.Fatalf("truncate 应截断并加省略号，实际 %q", got)
	}
	if got := truncate("ab", 5); got != "ab" {
		t.Fatalf("短串不应截断，实际 %q", got)
	}
	if err := refreshStatusError(401, tokenResponse{Error: "invalid_grant"}, []byte("unauthorized")); !errors.Is(err, ErrRefreshTokenExpired) {
		t.Fatalf("invalid_grant 应映射为 ErrRefreshTokenExpired，实际 %v", err)
	}
	if err := refreshStatusError(500, tokenResponse{}, []byte("server error")); !errors.Is(err, ErrRefreshFailed) {
		t.Fatalf("500 应映射为 ErrRefreshFailed，实际 %v", err)
	}
}

// TestPKCEStateAndCallbackHelpers 覆盖 state 编解码与本地回调 URL 边界。
func TestPKCEStateAndCallbackHelpers(t *testing.T) {
	u, err := localCallbackURL("http://127.0.0.1:7864")
	if err != nil || callbackRandomCode(u) == "" {
		t.Fatalf("localCallbackURL/callbackRandomCode 失败: u=%q err=%v", u, err)
	}
	if got := callbackRandomCode("://bad"); got != "" {
		t.Fatalf("非法回调地址应返回空 randomCode，实际 %q", got)
	}
	if _, err := localCallbackURL("://bad"); err == nil {
		t.Fatal("非法 localBase 应报错")
	}
	st := encodeState(u)
	if decoded, err := decodeState(st); err != nil || decoded != u {
		t.Fatalf("decodeState 还原失败: got=%q err=%v", decoded, err)
	}
	if _, err := decodeState("%%%"); err == nil {
		t.Fatal("非法 base64url state 应报错")
	}
}

// TestBase64URLDecodeAndCredentialFromEnv 覆盖 base64url 容错与环境变量凭据组装边界。
func TestBase64URLDecodeAndCredentialFromEnv(t *testing.T) {
	if b, err := base64URLDecode("eyJleHAiOjE3MDAwMDAwMDB9"); err != nil || len(b) == 0 {
		t.Fatalf("无 padding base64url 解码失败: %v", err)
	}
	if _, err := base64URLDecode("%%%"); err == nil {
		t.Fatal("非法 base64url 应报错")
	}
	if _, ok := credentialFromEnv(func(string) string { return "" }, time.Now()); ok {
		t.Fatal("缺 access token 应返回 false")
	}
	envMap := map[string]string{EnvAccessToken: "a.eyJleHAiOjE3MDAwMDAwMDB9.c", EnvUserID: "u1"}
	cred, ok := credentialFromEnv(func(k string) string { return envMap[k] }, time.Now())
	if !ok || cred.AccessTokenExpiresAt.IsZero() || cred.UserID != "u1" {
		t.Fatalf("应从 JWT 提取过期时间并保留 UserID: ok=%v cred=%+v", ok, cred)
	}
}

// TestTokenResponseInfoKeys 覆盖 infoKeys 对不同上游 info 载荷的诊断描述。
func TestTokenResponseInfoKeys(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{`{"userId":"u1"}`, "对象"},
		{`"{\"id\":1}"`, "字符串内 JSON"},
		{`"a.b.c"`, "字符串内 JWT"},
		{`"plain"`, "字符串(非 JSON)"},
		{`123`, "非对象类型"},
	}
	for _, c := range cases {
		got := (tokenResponse{Info: json.RawMessage(c.raw)}).infoKeys()
		if !contains(got, c.want) {
			t.Fatalf("infoKeys(%s) = %q，期望包含 %q", c.raw, got, c.want)
		}
	}
}
