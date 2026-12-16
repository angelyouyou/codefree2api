// sign_capture_test.go 用**真实抓包**做可选签名回归：期望值不是手算的，而是
// 2026-12-10 把原版网关的上游地址指向本机透明代理后，抓到的 6 条原始外发请求
// （3 条模型目录 GET、1 条版本 GET、2 条 chat POST，其中一条是 SSE 流式）。
//
// 真实签名密钥不再入库，所以本用例只在设置了 `CODEFREE_SIGNING_SECRET` 时运行；
// 未设置时跳过，避免为了跑测试把密钥写回仓库。
//
// 意义：只要有人改动消息格式（换分隔符、加/去字段、改方法大小写）、改动 nonce 生成，
// 这组用例就会失败——它锁住的是"与真实云端握手成功"的那个字节序列。
package upstream

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

const captureAppID = "2542334461226y3rzqmr"

// realCaptureSecret 从环境变量读取真实签名密钥；缺失时跳过。
func realCaptureSecret(t *testing.T) string {
	t.Helper()
	secret := strings.TrimSpace(os.Getenv("CODEFREE_SIGNING_SECRET"))
	if secret == "" {
		t.Skip("未设置 CODEFREE_SIGNING_SECRET，跳过真实抓包签名回归")
	}
	return secret
}

// TestRealCaptureSignaturesMatchEnvSecret 用真实抓包向量复算签名。
func TestRealCaptureSignaturesMatchEnvSecret(t *testing.T) {
	cases := []struct {
		method, appID, nonce, want string
		ts                         int64
	}{
		{"GET", captureAppID, "a86dc19e-0e64-4f33-be5e-3718440497d9", "xxvagGWsPIYwXXj9btMFrAUuBwwXsgraaujj8oUtcy4=", 1796897854},
		{"GET", captureAppID, "c9966965-6513-4635-b9f5-b779f0105e47", "yiK5esdO4KUDRUQySJyRq1Rnj5JoGhPDKhM8TtFD+5A=", 1796897854},
		{"GET", captureAppID, "5bde4419-ecfb-40b6-bdff-5b39c9a777d4", "eXB4+mImA1rfD1YmR8A007Xr/c9aWvTgd9B7/Fsx9uI=", 1796897859},
		{"GET", captureAppID, "4ce8445f-99d1-4afe-ae6c-9f915112c182", "MgL+021KbUxJCvVixdr5fYxlciVv1ubo5f2SRbEaDwc=", 1796897859},
		{"POST", captureAppID, "b6201933-a5b2-4b4b-9ce3-10642aa84b86", "buj04Uebwv7NePtzZR5EmL5hfv28znJWwaK4lyVccnQ=", 1796897859},
		{"POST", captureAppID, "7509fa54-4ce1-46f0-acbd-1b64dfd0b35e", "5PL+ZgCxrWij59uEGI4QTgTB66AIpgoSFkBwd8KxGEg=", 1796897860},
	}
	s, err := NewSigner(captureAppID, realCaptureSecret(t))
	if err != nil {
		t.Fatalf("真实密钥应能构造签名器: %v", err)
	}
	if !s.Ready() {
		t.Fatal("真实密钥应让签名器就绪")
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

// TestSignerUsesDecodedSecretNotRawText 用测试密钥验证实现按 base64 解码后的字节签名。
func TestSignerUsesDecodedSecretNotRawText(t *testing.T) {
	secret := testSecret()
	ts := time.Unix(1796897854, 0)
	nonce := "a86dc19e-0e64-4f33-be5e-3718440497d9"
	s, err := NewSigner(captureAppID, secret)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Signature("GET", ts, nonce)
	if err != nil {
		t.Fatal(err)
	}

	key, err := base64.StdEncoding.DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	want := signWithKey(key, "GET", captureAppID, ts.Unix(), nonce)
	if got != want {
		t.Fatalf("签名器未按解码后的密钥签名\n got=%s\nwant=%s", got, want)
	}
	if raw := signWithKey([]byte(secret), "GET", captureAppID, ts.Unix(), nonce); got == raw {
		t.Fatal("签名器把 base64 文本当成了密钥")
	}
}

// signWithKey 用指定 key 独立复算签名（不复用 Signer）。
func signWithKey(key []byte, method, appID string, ts int64, nonce string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(method + "\n" + appID + "\n" + strconv.FormatInt(ts, 10) + "\n" + nonce))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}
