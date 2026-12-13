// refresh_parse_test.go 覆盖刷新响应解析的兼容面：info 形态、ID 兜底与过期字段。
package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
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
