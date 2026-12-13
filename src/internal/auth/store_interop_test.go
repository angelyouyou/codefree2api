// store_interop_test.go 守住 auth 文件与原版的双向互操作。
//
// 背景（R-16）：原版 `data/codefree-auth.json` 里的过期时间是 **Unix 毫秒整数**
// （如 `1796893570952`），本程序最初按 RFC3339 字符串解析，于是"把原版的 exe 换成本程序"
// 会直接启动失败：`json: cannot unmarshal number into Go struct field ... of type string`。
// 用户看到的是"换了新版本，登录就没了"。这几个用例分别钉住：读得懂原版、写得出原版、
// 也读得懂本程序早期的字符串写法。
package auth

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestLoadFile_AcceptsOriginalEpochMillis 用原版真实形态（毫秒整数 + client_id）读取。
func TestLoadFile_AcceptsOriginalEpochMillis(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "codefree-auth.json")
	// 1796893570952 ms = 2026-12-10T09:06:10.952Z
	raw := `{
  "version": 1,
  "user_id": "373814",
  "client_id": "2542334461226y3rzqmr",
  "access_token": "at-original",
  "refresh_token": "rt-original",
  "access_token_expires_at": 1796893570952,
  "refresh_token_expires_at": 1797496570952,
  "base_url": "https://www.srdcloud.cn"
}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("写测试文件失败：%v", err)
	}
	cred, present, err := LoadFile(path)
	if err != nil {
		t.Fatalf("原版格式必须能读，实际报错：%v", err)
	}
	if !present {
		t.Fatal("文件有 token，present 应为 true")
	}
	if want := time.UnixMilli(1796893570952).UTC(); !cred.AccessTokenExpiresAt.Equal(want) {
		t.Errorf("访问令牌过期时间：want %s got %s", want, cred.AccessTokenExpiresAt)
	}
	if want := time.UnixMilli(1797496570952).UTC(); !cred.RefreshTokenExpiresAt.Equal(want) {
		t.Errorf("刷新令牌过期时间：want %s got %s", want, cred.RefreshTokenExpiresAt)
	}
	if cred.ClientID != "2542334461226y3rzqmr" {
		t.Errorf("client_id 应保留，got %q", cred.ClientID)
	}
}

// TestLoadFile_AcceptsSecondLevelEpoch 容忍以"秒"为单位的第三方写法。
func TestLoadFile_AcceptsSecondLevelEpoch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codefree-auth.json")
	raw := `{"version":1,"access_token":"at","access_token_expires_at":1796893570}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("写测试文件失败：%v", err)
	}
	cred, present, err := LoadFile(path)
	if err != nil || !present {
		t.Fatalf("秒级时间戳应能读：present=%v err=%v", present, err)
	}
	if want := time.UnixMilli(1796893570000).UTC(); !cred.AccessTokenExpiresAt.Equal(want) {
		t.Errorf("秒级时间戳换算错误：want %s got %s", want, cred.AccessTokenExpiresAt)
	}
}

// TestLoadFile_AcceptsLegacyRFC3339 兼容本程序早期写出的字符串格式（不能因为换写法就让老文件变"损坏"）。
func TestLoadFile_AcceptsLegacyRFC3339(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codefree-auth.json")
	raw := `{"version":1,"access_token":"at","access_token_expires_at":"2026-12-09T15:00:00Z"}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("写测试文件失败：%v", err)
	}
	cred, present, err := LoadFile(path)
	if err != nil || !present {
		t.Fatalf("RFC3339 字符串应能读：present=%v err=%v", present, err)
	}
	if want := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC); !cred.AccessTokenExpiresAt.Equal(want) {
		t.Errorf("字符串时间解析错误：want %s got %s", want, cred.AccessTokenExpiresAt)
	}
}

// TestLoadFile_UnparsableTimeIsUnknownNotCorrupt 时间写坏了按"未知"处理，而不是让整份文件报废。
func TestLoadFile_UnparsableTimeIsUnknownNotCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codefree-auth.json")
	raw := `{"version":1,"access_token":"at","access_token_expires_at":"下周三"}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("写测试文件失败：%v", err)
	}
	cred, present, err := LoadFile(path)
	if err != nil {
		t.Fatalf("时间不可解析不应报错：%v", err)
	}
	if !present {
		t.Fatal("token 仍在，present 应为 true")
	}
	if !cred.AccessTokenExpiresAt.IsZero() {
		t.Errorf("不可解析的时间应为零值，got %s", cred.AccessTokenExpiresAt)
	}
}

// TestSaveFile_WritesEpochMillisReadableByOriginal 写出的必须是原版读得懂的整数毫秒。
func TestSaveFile_WritesEpochMillisReadableByOriginal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codefree-auth.json")
	expiry := time.UnixMilli(1796893570952).UTC()
	if err := SaveFile(path, Credential{
		AccessToken:           "at",
		RefreshToken:          "rt",
		UserID:                "u",
		ClientID:              "c",
		AccessTokenExpiresAt:  expiry,
		RefreshTokenExpiresAt: expiry.Add(7 * 24 * time.Hour),
	}); err != nil {
		t.Fatalf("写 auth 文件失败：%v", err)
	}
	blob, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读回失败：%v", err)
	}
	originalView := parseOriginalAuthView(t, blob)
	assertOriginalAuthViewValues(t, originalView)
	// 再读回，时间必须一致（双向闭环）。
	assertEpochMillisRoundTrip(t, path, expiry)
}

// originalAuthView 是"原版视角"的 auth 文件结构：过期时间字段就是 int64 毫秒。
type originalAuthView struct {
	Version              int    `json:"version"`
	UserID               string `json:"user_id"`
	ClientID             string `json:"client_id"`
	AccessToken          string `json:"access_token"`
	AccessTokenExpiresAt int64  `json:"access_token_expires_at"`
}

// parseOriginalAuthView 按原版的 int64 过期时间结构解析落盘内容。
func parseOriginalAuthView(t *testing.T, blob []byte) originalAuthView {
	t.Helper()
	// 用"原版视角"的结构体解析：字段类型就是 int64。
	var originalView originalAuthView
	if err := json.Unmarshal(blob, &originalView); err != nil {
		t.Fatalf("原版按 int64 解析必须成功，实际：%v\n文件内容：%s", err, blob)
	}
	return originalView
}

// assertOriginalAuthViewValues 校验写出的是原版读得懂的毫秒整数且其它字段未丢失。
func assertOriginalAuthViewValues(t *testing.T, originalView originalAuthView) {
	t.Helper()
	if originalView.AccessTokenExpiresAt != 1796893570952 {
		t.Errorf("应写毫秒整数 1796893570952，实际 %d", originalView.AccessTokenExpiresAt)
	}
	if originalView.UserID != "u" || originalView.ClientID != "c" || originalView.AccessToken != "at" {
		t.Errorf("其它字段丢失：%+v", originalView)
	}
}

// assertEpochMillisRoundTrip 校验落盘再读回后访问令牌过期时间与写入一致。
func assertEpochMillisRoundTrip(t *testing.T, path string, expiry time.Time) {
	t.Helper()
	// 再读回，时间必须一致（双向闭环）。
	cred, present, err := LoadFile(path)
	if err != nil || !present {
		t.Fatalf("读回失败：present=%v err=%v", present, err)
	}
	if !cred.AccessTokenExpiresAt.Equal(expiry) {
		t.Errorf("往返后时间不一致：want %s got %s", expiry, cred.AccessTokenExpiresAt)
	}
}
