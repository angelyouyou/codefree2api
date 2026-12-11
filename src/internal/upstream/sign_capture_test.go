// sign_capture_test.go 用**真实抓包**做签名回归：期望值不是手算的，而是
// 2026-12-10 把原版网关的上游地址指向本机透明代理后，抓到的 6 条原始外发请求
// （3 条模型目录 GET、1 条版本 GET、2 条 chat POST，其中一条是 SSE 流式）。
//
// 意义：只要有人改动消息格式（换分隔符、加/去字段、改方法大小写）、改动 nonce 生成，
// 或换掉内置默认密钥，这组用例就会失败——它锁住的是"与真实云端握手成功"的那个字节序列。
//
// 复现方式（§12 联调记录 R-19）：把这些向量里的 method/appId/timestamp/nonce 代进
// `Signature`，结果必须与上游真实收到的 `X-Cf-Signature` 逐字节一致。
package upstream

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"testing"
	"time"
)

// TestDefaultSigningSecretMatchesRealCapture 用真实抓包向量复算签名。
func TestDefaultSigningSecretMatchesRealCapture(t *testing.T) {
	cases := []struct {
		method, appID, nonce, want string
		ts                         int64
	}{
		{"GET", "2542334461226y3rzqmr", "a86dc19e-0e64-4f33-be5e-3718440497d9", "xxvagGWsPIYwXXj9btMFrAUuBwwXsgraaujj8oUtcy4=", 1796897854},
		{"GET", "2542334461226y3rzqmr", "c9966965-6513-4635-b9f5-b779f0105e47", "yiK5esdO4KUDRUQySJyRq1Rnj5JoGhPDKhM8TtFD+5A=", 1796897854},
		{"GET", "2542334461226y3rzqmr", "5bde4419-ecfb-40b6-bdff-5b39c9a777d4", "eXB4+mImA1rfD1YmR8A007Xr/c9aWvTgd9B7/Fsx9uI=", 1796897859},
		{"GET", "2542334461226y3rzqmr", "4ce8445f-99d1-4afe-ae6c-9f915112c182", "MgL+021KbUxJCvVixdr5fYxlciVv1ubo5f2SRbEaDwc=", 1796897859},
		{"POST", "2542334461226y3rzqmr", "b6201933-a5b2-4b4b-9ce3-10642aa84b86", "buj04Uebwv7NePtzZR5EmL5hfv28znJWwaK4lyVccnQ=", 1796897859},
		{"POST", "2542334461226y3rzqmr", "7509fa54-4ce1-46f0-acbd-1b64dfd0b35e", "5PL+ZgCxrWij59uEGI4QTgTB66AIpgoSFkBwd8KxGEg=", 1796897860},
	}
	s, err := NewSigner("2542334461226y3rzqmr", DefaultSigningSecret)
	if err != nil {
		t.Fatalf("内置默认密钥应能构造签名器: %v", err)
	}
	if !s.Ready() {
		t.Fatal("内置默认密钥应让签名器就绪")
	}
	for _, c := range cases {
		got, err := s.Signature(c.method, time.Unix(c.ts, 0), c.nonce)
		if err != nil {
			t.Fatalf("签名失败: %v", err)
		}
		if got != c.want {
			t.Errorf("%s %s 的签名不符\n got=%s\nwant=%s", c.method, c.nonce, got, c.want)
		}
	}
}

// TestDefaultSigningSecretShape 锁住默认密钥的形态（32 字节 HMAC-SHA256 密钥）。
func TestDefaultSigningSecretShape(t *testing.T) {
	key, err := base64.StdEncoding.DecodeString(DefaultSigningSecret)
	if err != nil {
		t.Fatalf("默认密钥不是合法 base64: %v", err)
	}
	if len(key) != 32 {
		t.Fatalf("默认密钥解码后应为 32 字节，实际 %d", len(key))
	}
}

// TestDefaultSigningSecretIsNotRawKey 防止有人把 base64 文本直接当密钥用。
//
// 真实上游按 base64 解码后的 32 字节校验：若实现改成"原文当 key"，
// 上面那组真实向量会全部不符，这里再显式挡一次改法。
func TestDefaultSigningSecretIsNotRawKey(t *testing.T) {
	const want = "xxvagGWsPIYwXXj9btMFrAUuBwwXsgraaujj8oUtcy4="
	ts := time.Unix(1796897854, 0)
	nonce := "a86dc19e-0e64-4f33-be5e-3718440497d9"

	// 错误实现：把 base64 文本（44 字节）直接当 HMAC key。
	msg := "GET\n2542334461226y3rzqmr\n1796897854\n" + nonce
	mac := hmac.New(sha256.New, []byte(DefaultSigningSecret))
	mac.Write([]byte(msg))
	wrong := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if wrong == want {
		t.Fatal("测试向量失效：原文当 key 竟然也能算出真实签名")
	}

	// 正确实现：base64 解码后 32 字节。
	s, err := NewSigner("2542334461226y3rzqmr", DefaultSigningSecret)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Signature("GET", ts, nonce)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("签名器未按解码后的密钥签名\n got=%s\nwant=%s", got, want)
	}
	if got == wrong {
		t.Fatal("签名器把 base64 文本当成了密钥")
	}
}
