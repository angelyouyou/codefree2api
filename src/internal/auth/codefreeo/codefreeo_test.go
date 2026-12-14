// codefreeo_test.go 覆盖登录态的解析与解密：正向往返、各类畸形输入必须失败、
// 明文/密文/过期/缺文件四条读取路径，以及 Locate 的两条来源。
//
// 负向对照是本文件的重点：只验"能解开"是不够的，改一位密文/标签、换错口令都必须解不开，
// 否则"解密函数永远返回成功"也能让正向用例通过。
package codefreeo

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sealForTest 用与客户端相同的参数（AES-256-GCM、12 字节 IV、无 AAD）加密，
// 生成 "v1:iv:ct:tag"。测试里既当正样本，也当"改一位就解不开"的负样本来源。
func sealForTest(t *testing.T, passphrase, plain string, iv []byte) string {
	t.Helper()
	key := sha256.Sum256([]byte(passphrase))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("NewGCM: %v", err)
	}
	sealed := aead.Seal(nil, iv, []byte(plain), nil)
	ct, tag := sealed[:len(sealed)-aead.Overhead()], sealed[len(sealed)-aead.Overhead():]
	return encryptedPrefix + ":" + base64.StdEncoding.EncodeToString(iv) + ":" +
		base64.StdEncoding.EncodeToString(ct) + ":" + base64.StdEncoding.EncodeToString(tag)
}

// 密封→解密的往返：解出来的明文与原文逐字节相等。
func TestDecryptRoundTrip(t *testing.T) {
	iv := []byte("0123456789ab") // 12 字节，与客户端一致
	payload := sealForTest(t, defaultPassphrase, "25873a9873a6i", iv)

	got, err := Decrypt(payload)
	if err != nil {
		t.Fatalf("Decrypt 失败：%v", err)
	}
	if got != "25873a9873a6i" {
		t.Fatalf("解出的令牌不对：%q", got)
	}
}

// 负向对照：改动密文任何一位都必须解不开（GCM 认证失败），
// 否则"解密成功"就没有判别力。
func TestDecryptTamperedFails(t *testing.T) {
	iv := []byte("0123456789ab")
	payload := sealForTest(t, defaultPassphrase, "25873a9873a6i", iv)
	parts := strings.Split(payload, ":")
	if len(parts) != 4 {
		t.Fatalf("测试样本段数不对：%d", len(parts))
	}

	// 1) 密文改一位
	raw, _ := base64.StdEncoding.DecodeString(parts[2])
	raw[0] ^= 0x01
	tamperedCT := encryptedPrefix + ":" + parts[1] + ":" +
		base64.StdEncoding.EncodeToString(raw) + ":" + parts[3]
	if _, err := Decrypt(tamperedCT); !errors.Is(err, ErrUndecryptable) {
		t.Fatalf("密文被改应当报 ErrUndecryptable，实际 %v", err)
	}

	// 2) 标签改一位
	tagRaw, _ := base64.StdEncoding.DecodeString(parts[3])
	tagRaw[0] ^= 0x01
	tamperedTag := encryptedPrefix + ":" + parts[1] + ":" + parts[2] + ":" +
		base64.StdEncoding.EncodeToString(tagRaw)
	if _, err := Decrypt(tamperedTag); !errors.Is(err, ErrUndecryptable) {
		t.Fatalf("标签被改应当报 ErrUndecryptable，实际 %v", err)
	}

	// 3) 口令换成别的（模拟上游换口令而本地没跟上）
	t.Setenv(PassphraseEnv, "another-passphrase")
	if _, err := Decrypt(payload); !errors.Is(err, ErrUndecryptable) {
		t.Fatalf("口令不对应当报 ErrUndecryptable，实际 %v", err)
	}
}

// 各种畸形密文都必须被拒（段数、版本前缀、base64、IV 长度、空密文）。
func TestDecryptMalformed(t *testing.T) {
	cases := []struct {
		name    string
		payload string
		want    error
	}{
		{"空串", "", ErrNoRefreshToken},
		{"只有两段", "v1:abcd", ErrUnsupportedVersion},
		{"版本不认识", "v2:abcd:abcd:abcd", ErrUnsupportedVersion},
		{"IV 不是 base64", "v1:!!!!:abcd:abcd", ErrUndecryptable},
		{"IV 长度不对", "v1:" + base64.StdEncoding.EncodeToString([]byte("short")) + ":abcd:abcd", ErrUndecryptable},
		{"密文不是 base64", "v1:AAAAAAAAAAAAAAAA:!!!!:abcd", ErrUndecryptable},
		{"标签不是 base64", "v1:AAAAAAAAAAAAAAAA:abcd:!!!!", ErrUndecryptable},
		{"密文为空", "v1:AAAAAAAAAAAAAAAA::AAAAAAAAAAAAAAAAAAAAAA==", ErrUndecryptable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decrypt(tc.payload)
			if !errors.Is(err, tc.want) {
				t.Fatalf("期望 %v，实际 %v", tc.want, err)
			}
		})
	}
}

// 明文形态优先：有 refreshCfToken 时不碰密文。
func TestStoreRefreshTokenPlaintext(t *testing.T) {
	s := Store{Version: 2, RefreshCfToken: "2587085514a4B", RefreshCfTokenExpiresAtMs: 4102444800000}
	got, err := s.RefreshToken(time.UnixMilli(1000))
	if err != nil {
		t.Fatalf("明文形态应当直接可用：%v", err)
	}
	if got != "2587085514a4B" {
		t.Fatalf("取到的令牌不对：%q", got)
	}
}

// 只有密文时走解密路径，且能拿到正确的明文令牌。
func TestStoreRefreshTokenEncrypted(t *testing.T) {
	payload := sealForTest(t, defaultPassphrase, "25873a9873a6i", []byte("0123456789ab"))
	s := Store{Version: 2, EncryptedRefreshCfToken: payload}
	got, err := s.RefreshToken(time.Time{})
	if err != nil {
		t.Fatalf("密文形态应当能解出令牌：%v", err)
	}
	if got != "25873a9873a6i" {
		t.Fatalf("解出的令牌不对：%q", got)
	}
}

// 过期后必须报 ErrExpired，而不是把死令牌交给调用方。
func TestStoreRefreshTokenExpired(t *testing.T) {
	payload := sealForTest(t, defaultPassphrase, "25873a9873a6i", []byte("0123456789ab"))
	exp := time.UnixMilli(1_700_000_000_000)
	s := Store{Version: 2, EncryptedRefreshCfToken: payload, RefreshCfTokenExpiresAtMs: exp.UnixMilli()}
	if _, err := s.RefreshToken(exp.Add(time.Second)); !errors.Is(err, ErrExpired) {
		t.Fatalf("过期应当报 ErrExpired，实际 %v", err)
	}
	// 同一份登录态在过期前必须能读出来（负向对照要有正向基线）
	if _, err := s.RefreshToken(exp.Add(-time.Second)); err != nil {
		t.Fatalf("未过期时不该报错：%v", err)
	}
}

// 两种形态都没写时必须报 ErrNoRefreshToken。
func TestStoreRefreshTokenMissing(t *testing.T) {
	if _, err := (Store{Version: 2}).RefreshToken(time.Time{}); !errors.Is(err, ErrNoRefreshToken) {
		t.Fatalf("既没有明文也没有密文时应当报 ErrNoRefreshToken，实际 %v", err)
	}
}

// Load 认得 version 1/2，缺文件报 ErrNotInstalled，格式不对报 ErrUnsupportedVersion。
func TestLoad(t *testing.T) {
	dir := t.TempDir()

	write := func(name string, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatalf("写测试文件失败：%v", err)
		}
		return p
	}

	if _, err := Load(filepath.Join(dir, "missing.json")); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("文件不存在应当报 ErrNotInstalled，实际 %v", err)
	}

	if _, err := Load(write("bad.json", "{not json")); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("坏 JSON 应当报 ErrUnsupportedVersion，实际 %v", err)
	}

	if _, err := Load(write("v3.json", `{"version":3}`)); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("version=3 应当报 ErrUnsupportedVersion，实际 %v", err)
	}

	good := write("good.json", `{"version":2,"encryptedRefreshCfToken":"v1:a:b:c","refreshCfTokenExpiresAt":1797426890151,"userId":"373814","baseUrlSnapshot":"https://www.srdcloud.cn"}`)
	s, err := Load(good)
	if err != nil {
		t.Fatalf("version=2 应当能读：%v", err)
	}
	if s.UserID != "373814" || s.RefreshCfTokenExpiresAtMs != 1797426890151 {
		t.Fatalf("字段没解出来：%+v", s)
	}
	if got := s.RefreshExpiresAt().UTC().Format(time.RFC3339); got != "2026-12-16T13:14:50Z" {
		t.Fatalf("过期时间换算不对：%s", got)
	}

	// version 1 是更早的明文格式，也要认
	v1 := write("v1.json", `{"version":1,"refreshCfToken":"2587085514a4B"}`)
	if _, err := Load(v1); err != nil {
		t.Fatalf("version=1 应当能读：%v", err)
	}
}

// Locate 认环境变量覆盖，否则拼 home 下的默认路径。
func TestLocate(t *testing.T) {
	t.Setenv(StorePathEnv, filepath.Join("C:", "custom", "codefree.json"))
	got, err := Locate()
	if err != nil {
		t.Fatalf("Locate 失败：%v", err)
	}
	if got != filepath.Join("C:", "custom", "codefree.json") {
		t.Fatalf("应当使用环境变量给的路径，实际 %q", got)
	}

	t.Setenv(StorePathEnv, "")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("没有主目录，跳过：%v", err)
	}
	got, err = Locate()
	if err != nil {
		t.Fatalf("Locate 失败：%v", err)
	}
	want := filepath.Join(home, ".codefree-o", ".local", "share", "codefree.json")
	if got != want {
		t.Fatalf("默认路径不对：%q，期望 %q", got, want)
	}
}

// Import 要把"定位 → 解析 → 取令牌"串起来；这里用环境变量指向临时文件做端到端验证。
// Import 端到端：环境变量指到临时文件能读到，删掉之后报 ErrNotInstalled。
func TestImportEndToEnd(t *testing.T) {
	dir := t.TempDir()
	payload := sealForTest(t, defaultPassphrase, "25873a9873a6i", []byte("0123456789ab"))
	body, err := json.Marshal(map[string]any{
		"version":                 2,
		"encryptedRefreshCfToken": payload,
		"refreshCfTokenExpiresAt": time.UnixMilli(4102444800000).UnixMilli(),
		"userId":                  "373814",
		"baseUrlSnapshot":         "https://www.srdcloud.cn",
	})
	if err != nil {
		t.Fatalf("准备测试数据失败：%v", err)
	}
	path := filepath.Join(dir, "codefree.json")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatalf("写测试文件失败：%v", err)
	}
	t.Setenv(StorePathEnv, path)

	token, userID, _, gotPath, err := Import(time.UnixMilli(1_700_000_000_000))
	if err != nil {
		t.Fatalf("Import 失败：%v", err)
	}
	if token != "25873a9873a6i" || userID != "373814" || gotPath != path {
		t.Fatalf("Import 结果不对：token=%q userID=%q path=%q", token, userID, gotPath)
	}

	// 负向：文件被删掉之后必须报 ErrNotInstalled，而不是给个空令牌
	if err := os.Remove(path); err != nil {
		t.Fatalf("删测试文件失败：%v", err)
	}
	if _, _, _, _, err := Import(time.Time{}); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("文件没了应当报 ErrNotInstalled，实际 %v", err)
	}
}

// TestRefreshExpiresAtAndLocateEnv 覆盖 RefreshExpiresAt 零值/毫秒转换及 CODEFREE_O_STORE 定位。
func TestRefreshExpiresAtAndLocateEnv(t *testing.T) {
	if !(Store{}).RefreshExpiresAt().IsZero() {
		t.Fatal("零毫秒应返回零时间")
	}
	if got := (Store{RefreshCfTokenExpiresAtMs: 1700000000000}).RefreshExpiresAt(); got.IsZero() {
		t.Fatal("正毫秒应返回非零时间")
	}
	t.Setenv(StorePathEnv, "/tmp/custom-store.json")
	if got, err := Locate(); err != nil || got != "/tmp/custom-store.json" {
		t.Fatalf("环境变量覆盖路径失败: got=%q err=%v", got, err)
	}
}
