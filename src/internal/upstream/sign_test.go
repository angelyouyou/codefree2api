// sign_test.go 校验签名算法本身：用**手算的期望值**（而不是调用 Signer 自己）确认
// 消息格式、密钥解码、方法大写这三处最容易写错的地方。

package upstream

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

// manualSignature 在测试里独立实现一遍 spec（§5.4），作为交叉验证。
func manualSignature(method, appID string, ts int64, nonce, secretPlain string) string {
	msg := method + "\n" + appID + "\n" + itoa(ts) + "\n" + nonce
	mac := hmac.New(sha256.New, []byte(secretPlain))
	mac.Write([]byte(msg))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// itoa 是 strconv.FormatInt 的极简替代（只处理正整数时间戳）。
func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// 固定时间戳下的签名必须与手工计算一致。
func TestSignatureMatchesManual(t *testing.T) {
	const appID = "app-1"
	const secret = "s3cr3t-key"
	enc := base64.StdEncoding.EncodeToString([]byte(secret))
	s, err := NewSigner(appID, enc)
	if err != nil {
		t.Fatalf("构造签名器失败: %v", err)
	}
	ts := time.Unix(1796821109, 0)
	got, err := s.Signature("POST", ts, "nonce-xyz")
	if err != nil {
		t.Fatalf("签名失败: %v", err)
	}
	want := manualSignature("POST", appID, 1796821109, "nonce-xyz", secret)
	if got != want {
		t.Fatalf("签名不符\n got=%s\nwant=%s", got, want)
	}
}

// 方法必须大写参与签名：小写应得到不同结果（上游按字节比较）。
func TestSignatureMethodUppercased(t *testing.T) {
	s, err := NewSigner("app-1", base64.StdEncoding.EncodeToString([]byte("k")))
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Unix(1700000000, 0)
	upper, _ := s.Signature("GET", ts, "n")
	lower, _ := s.Signature("get", ts, "n")
	if upper != lower {
		t.Fatal("实现应把方法统一大写后签名")
	}
	want := manualSignature("GET", "app-1", 1700000000, "n", "k")
	if upper != want {
		t.Fatalf("大写签名不符: got=%s want=%s", upper, want)
	}
}

// 不同 nonce/时间戳必须产生不同签名（防止实现忽略某个字段）。
func TestSignatureVariesWithInputs(t *testing.T) {
	s, err := NewSigner("app-1", base64.StdEncoding.EncodeToString([]byte("k")))
	if err != nil {
		t.Fatal(err)
	}
	base, _ := s.Signature("POST", time.Unix(1000, 0), "n1")
	if other, _ := s.Signature("POST", time.Unix(1000, 0), "n2"); other == base {
		t.Error("nonce 未参与签名")
	}
	if other, _ := s.Signature("POST", time.Unix(1001, 0), "n1"); other == base {
		t.Error("时间戳未参与签名")
	}
	if other, _ := s.Signature("PUT", time.Unix(1000, 0), "n1"); other == base {
		t.Error("方法未参与签名")
	}
}

// 密钥必须按 base64 解码后使用：把原文当 key 会得到不同签名。
func TestSignatureDecodesBase64Key(t *testing.T) {
	plain := "raw-secret"
	enc := base64.StdEncoding.EncodeToString([]byte(plain))
	s, err := NewSigner("app-1", enc)
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Unix(1700000000, 0)
	got, _ := s.Signature("POST", ts, "n")

	// 若实现错误地把 base64 文本直接当 key：
	wrongMac := hmac.New(sha256.New, []byte(enc))
	wrongMac.Write([]byte("POST\napp-1\n1700000000\nn"))
	wrong := base64.StdEncoding.EncodeToString(wrongMac.Sum(nil))
	if got == wrong {
		t.Fatal("实现把 base64 文本当成了密钥，未解码")
	}
	if got != manualSignature("POST", "app-1", 1700000000, "n", plain) {
		t.Fatal("未按解码后的密钥签名")
	}
}

// 空 secret 允许构造（便于先起网关看健康状态），但 Ready() 为假、签名报错。
func TestSignerWithoutSecret(t *testing.T) {
	s, err := NewSigner("app-1", "")
	if err != nil {
		t.Fatalf("空 secret 应允许构造: %v", err)
	}
	if s.Ready() {
		t.Error("无密钥时 Ready 应为假")
	}
	if _, err := s.Signature("GET", time.Unix(1, 0), "n"); !errors.Is(err, ErrSignatureMissing) {
		t.Fatalf("应为 ErrSignatureMissing，实际 %v", err)
	}
	if _, err := s.Sign("GET"); !errors.Is(err, ErrSignatureMissing) {
		t.Fatalf("Sign 也应为 ErrSignatureMissing，实际 %v", err)
	}
}

// 非法 base64 / 空 appID / 解码后为空：构造期就报错并说明原因。
func TestNewSignerValidation(t *testing.T) {
	if _, err := NewSigner("app", "not-base64!!"); err == nil {
		t.Error("非法 base64 应报错")
	}
	if _, err := NewSigner("", base64.StdEncoding.EncodeToString([]byte("k"))); err == nil {
		t.Error("空 appID 应报错")
	}
	if _, err := NewSigner("app", "===="); err == nil {
		t.Error("解码为空应报错")
	}
}

// Sign 每次给出新 nonce，时间戳取自注入的时钟。
func TestSignUsesInjectedClockAndNonce(t *testing.T) {
	s, err := NewSigner("app-1", base64.StdEncoding.EncodeToString([]byte("k")))
	if err != nil {
		t.Fatal(err)
	}
	fixed := time.Unix(1796821109, 0)
	calls := 0
	s.now = func() time.Time { return fixed }
	s.nonce = func() (string, error) {
		calls++
		return "nonce-" + itoa(int64(calls)), nil
	}
	sig, err := s.Sign("POST")
	if err != nil {
		t.Fatalf("Sign 失败: %v", err)
	}
	if sig.Timestamp != 1796821109 {
		t.Errorf("时间戳应来自注入时钟，实际 %d", sig.Timestamp)
	}
	if sig.Nonce != "nonce-1" {
		t.Errorf("nonce 应来自注入实现，实际 %q", sig.Nonce)
	}
	if sig.Value != manualSignature("POST", "app-1", 1796821109, "nonce-1", "k") {
		t.Error("签名值与手工计算不符")
	}
	sig2, _ := s.Sign("POST")
	if sig2.Nonce == sig.Nonce {
		t.Error("两次 Sign 的 nonce 应不同")
	}
}

// nonce 生成失败要向上传递，而不是发一个空 nonce 的请求。
func TestSignPropagatesNonceError(t *testing.T) {
	s, err := NewSigner("app-1", base64.StdEncoding.EncodeToString([]byte("k")))
	if err != nil {
		t.Fatal(err)
	}
	s.nonce = func() (string, error) { return "", errors.New("熵源不可用") }
	if _, err := s.Sign("GET"); err == nil || !strings.Contains(err.Error(), "熵源不可用") {
		t.Fatalf("应传播 nonce 错误，实际 %v", err)
	}
}

// 随机 nonce 应该长度稳定且 URL 安全（不含 +/= 以免头里出现奇怪字符）。
func TestRandomNonceShape(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		n, err := randomNonce()
		if err != nil {
			t.Fatalf("生成失败: %v", err)
		}
		if len(n) != 16 {
			t.Fatalf("12 字节 base64url 应为 16 字符，实际 %q", n)
		}
		if strings.ContainsAny(n, "+/=") {
			t.Fatalf("应为 raw url-safe 编码: %q", n)
		}
		if seen[n] {
			t.Fatalf("nonce 重复: %q", n)
		}
		seen[n] = true
	}
}

// AppID/Ready 对 nil 接收者安全（调用方可能持有 nil 签名器）。
func TestSignerNilSafe(t *testing.T) {
	var s *Signer
	if s.Ready() {
		t.Error("nil 签名器 Ready 应为假")
	}
	if s.AppID() != "" {
		t.Error("nil 签名器 AppID 应为空")
	}
}

// Endpoint 保留 base 的路径前缀（自建反代场景）。
func TestEndpointKeepsBasePath(t *testing.T) {
	got, err := Endpoint("https://gw.example/prefix", PathProviders)
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://gw.example/prefix"+PathProviders {
		t.Fatalf("应保留前缀，实际 %q", got)
	}
}
