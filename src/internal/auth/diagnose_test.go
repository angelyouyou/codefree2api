// diagnose_test.go 覆盖两条"只报形状、不打值"的诊断路径：
// 授权文件里的时间解析（未知不得当成已过期）与登录响应缺 user_id 时的错误文案。

package auth

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

// parseTime 是"人类可读时间"的宽松解析：空串/非法值必须返回零值，
// 由调用方显示"未知"；若这里把非法值折成 time.Now 或报错，授权状态会被误判成已过期。
func TestParseTimeKeepsZeroForUnknown(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		wantZero bool
		wantUnix int64
	}{
		{"空串", "", true, 0},
		{"非时间文本", "not-a-time", true, 0},
		{"缺少时区", "2026-12-13T10:00:00", true, 0},
		{"UTC", "2026-12-13T10:00:00Z", false, 1797156000},
		{"东八区", "2026-12-13T18:00:00+08:00", false, 1797156000},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := parseTime(c.in)
			if got.IsZero() != c.wantZero {
				t.Fatalf("parseTime(%q).IsZero()=%v，期望 %v", c.in, got.IsZero(), c.wantZero)
			}
			if !c.wantZero && got.Unix() != c.wantUnix {
				t.Fatalf("parseTime(%q).Unix()=%d，期望 %d（时区偏移应归一到同一时刻）", c.in, got.Unix(), c.wantUnix)
			}
		})
	}
}

// 登录成功后却拿不到 user_id 时，错误必须：
//  1. 能被 errors.Is 认成 ErrRefreshFailed（上层据此给"重新登录"提示）；
//  2. 报出顶层字段名与 id_token 声明名，方便用户/排障判断上游改了什么；
//  3. 绝不带出 token 或 ID 的值本身。
func TestMissingUserIDErrorNamesShapeWithoutValues(t *testing.T) {
	body := []byte(`{"access_token":"secret-token","email":"a@b.c"}`)
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"userId":"u-secret","projectId":"p-secret"}`))
	tr := tokenResponse{IDToken: "header." + payload + ".sig"}

	err := missingUserIDError(body, tr)
	if !errors.Is(err, ErrRefreshFailed) {
		t.Fatalf("missingUserIDError 应可被认成 ErrRefreshFailed，实际 %v", err)
	}
	msg := err.Error()
	for _, want := range []string{"响应里没有用户 ID", "access_token,email", "projectId,userId"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("错误文案缺少 %q：%s", want, msg)
		}
	}
	for _, leaked := range []string{"secret-token", "u-secret", "p-secret"} {
		if strings.Contains(msg, leaked) {
			t.Fatalf("错误文案泄露了值 %q：%s", leaked, msg)
		}
	}
}

// 没有 id_token 时，声明栏只能报"缺失"，不能编造字段名。
func TestMissingUserIDErrorWithoutIDToken(t *testing.T) {
	msg := missingUserIDError([]byte(`{}`), tokenResponse{}).Error()
	if !strings.Contains(msg, "id_token 声明：缺失") {
		t.Fatalf("无 id_token 时应报缺失：%s", msg)
	}
	if !strings.Contains(msg, "空对象") {
		t.Fatalf("空 body 应报空对象：%s", msg)
	}
}
