// Package codefreeo 读并解密 codefree-o 桌面客户端的本地登录态（§5.5.6 本机登录态导入，R-04）。
//
// 为什么要有这一层：`auth_mode=auto` 的语义是"优先复用本机已经登录过的 codefree-o，
// 没有再走 oauth"。原版客户端把 x_cf_refresh_token 存在
//
//	~/.codefree-o/.local/share/codefree.json
//
// 里，密文形态是 `v1:<iv>:<ciphertext>:<tag>`（三段都是标准 base64）。
//
// 解密参数**不是**猜的，是从厂商客户端二进制里读出来的（2026-12-13，`@srdcloud/codefree-o`
// 的 Bun 单文件包，模块里的 `Fr()` 与 `j0`）：
//
//	key = SHA-256("codefree-o-refresh-token-local-encryption-key-v1")
//	算法 = AES-256-GCM，IV 12 字节，无附加认证数据（AAD）
//
// 这个口令是**厂商写死在客户端里的**，不是用户密码，也不保护我们的数据：拿到二进制的人
// 都能还原它。写在这里是为了互操作（同 client_id / client_secret 的处理方式），
// 而不是因为它是秘密。真要换口令，用环境变量 CODEFREE_O_CIPHER_KEY 覆盖。
//
// 边界：本包只做"读 + 解密"，不联网、不落盘；把令牌换成 cf 令牌、写进授权文件由
// internal/auth 负责（见 import.go）。导入会消耗 codefree-o 的刷新令牌（上游每次续期都轮换），
// 因此只在用户显式开启 import_local_auth 时才会执行。
package codefreeo

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// defaultPassphrase 是 codefree-o 客户端写死的本地加密口令（见文件头注释）。
	defaultPassphrase = "codefree-o-refresh-token-local-encryption-key-v1"

	// PassphraseEnv 覆盖默认口令，便于上游换口令后不必改代码。
	PassphraseEnv = "CODEFREE_O_CIPHER_KEY"

	// StorePathEnv 覆盖登录态文件路径（测试与自定义安装位置用）。
	StorePathEnv = "CODEFREE_O_STORE"

	// encryptedPrefix 是密文版本前缀；目前只有 v1。
	encryptedPrefix = "v1"
	// encryptedParts 是 "v1:iv:ciphertext:tag" 的段数。
	encryptedParts = 4
	// ivLength 是 AES-GCM 的 IV 长度（codefree-o 用 12）。
	ivLength = 12
)

// ErrNotInstalled 表示本机没有 codefree-o 的登录态文件。
var ErrNotInstalled = errors.New("本机没有 codefree-o 登录态（未安装或未登录）")

// ErrUnsupportedVersion 表示登录态版本/密文格式不认识。
var ErrUnsupportedVersion = errors.New("codefree-o 登录态格式不支持")

// ErrUndecryptable 表示密文解不开（口令不对、密文损坏，或被别的用户加密）。
var ErrUndecryptable = errors.New("codefree-o 登录态无法解密")

// ErrNoRefreshToken 表示登录态里没有可用的刷新令牌。
var ErrNoRefreshToken = errors.New("codefree-o 登录态里没有可用的刷新令牌")

// ErrExpired 表示登录态里的刷新令牌已过期。
var ErrExpired = errors.New("codefree-o 登录态里的刷新令牌已过期")

// Store 是 codefree.json 的结构（version 2）。
//
// 只声明实际用到的字段：多出来的字段不影响解析，少字段按零值处理。
// 注意 version 2 有两种形态：
//   - 密文：encrypted_refresh_cf_token = "v1:iv:ct:tag"
//   - 明文：refresh_cf_token（客户端在无法用 crypto 的环境下回落到明文）
type Store struct {
	// Version 是落盘格式版本；目前认 1 与 2，其它版本报 ErrUnsupportedVersion。
	Version int `json:"version"`
	// EncryptedRefreshCfToken 是 "v1:<iv>:<ct>:<tag>" 形态的密文（AES-256-GCM）。
	EncryptedRefreshCfToken string `json:"encryptedRefreshCfToken"`
	// RefreshCfToken 是明文本形态；客户端在没有 crypto 的环境下会回落到它。
	RefreshCfToken string `json:"refreshCfToken"`
	// RefreshCfTokenExpiresAtMs 是刷新令牌的到期时刻（Unix 毫秒，与原版一致）。
	RefreshCfTokenExpiresAtMs int64 `json:"refreshCfTokenExpiresAt"`
	// UserID 是登录态所属账号；导入时用它挡住"串台到另一个账号"。
	UserID string `json:"userId"`
	// ClientID 是客户端 ID，缺省时由调用方回落到 DefaultClientID。
	ClientID string `json:"clientId"`
	// BaseURLSnapshot 是登录时记录的上游地址，仅用于诊断。
	BaseURLSnapshot string `json:"baseUrlSnapshot"`
}

// RefreshExpiresAt 把毫秒时间戳换成绝对时间；缺省时返回零值。
func (s Store) RefreshExpiresAt() time.Time {
	if s.RefreshCfTokenExpiresAtMs <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(s.RefreshCfTokenExpiresAtMs)
}

// Locate 返回本机登录态文件路径：先看 CODEFREE_O_STORE，再按 home 目录拼。
//
// 位置是 codefree-o 自己定的 XDG 风格路径（Windows 上也一样，它不用 LOCALAPPDATA）。
func Locate() (string, error) {
	if p := strings.TrimSpace(os.Getenv(StorePathEnv)); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("%w：拿不到用户主目录", ErrNotInstalled)
	}
	return filepath.Join(home, ".codefree-o", ".local", "share", "codefree.json"), nil
}

// Load 读取并解析登录态文件。
func Load(path string) (Store, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Store{}, fmt.Errorf("%w：%s", ErrNotInstalled, path)
		}
		return Store{}, fmt.Errorf("读取 codefree-o 登录态失败：%w", err)
	}
	var s Store
	if err := json.Unmarshal(raw, &s); err != nil {
		return Store{}, fmt.Errorf("%w：不是合法 JSON（%v）", ErrUnsupportedVersion, err)
	}
	// version 1 是更早的明文格式，字段名相同，同样能用；未知版本不猜。
	if s.Version != 1 && s.Version != 2 {
		return Store{}, fmt.Errorf("%w：version=%d", ErrUnsupportedVersion, s.Version)
	}
	return s, nil
}

// RefreshToken 取出可用的 x_cf_refresh_token：明文优先，其次解密；顺带检查过期。
//
// now 用于判断过期（传零值表示不检查），全是纯函数逻辑，便于测试。
func (s Store) RefreshToken(now time.Time) (string, error) {
	token := strings.TrimSpace(s.RefreshCfToken)
	if token == "" {
		dec, err := Decrypt(s.EncryptedRefreshCfToken)
		if err != nil {
			return "", err
		}
		token = dec
	}
	if token == "" {
		return "", ErrNoRefreshToken
	}
	if !now.IsZero() {
		if exp := s.RefreshExpiresAt(); !exp.IsZero() && !now.Before(exp) {
			return "", fmt.Errorf("%w（%s）", ErrExpired, exp.Format(time.RFC3339))
		}
	}
	return token, nil
}

// Decrypt 解开 "v1:iv:ciphertext:tag" 形态的密文。
//
// 空串按"没有密文"处理，返回 ErrNoRefreshToken，避免把"字段缺失"报成"解不开"。
func Decrypt(payload string) (string, error) {
	payload = strings.TrimSpace(payload)
	if payload == "" {
		return "", ErrNoRefreshToken
	}
	parts, err := splitEncrypted(payload)
	if err != nil {
		return "", err
	}
	iv, ct, tag, err := decodeEncryptedParts(parts)
	if err != nil {
		return "", err
	}
	plain, err := openGCM(iv, ct, tag)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(plain))
	if token == "" {
		return "", ErrNoRefreshToken
	}
	return token, nil
}

// splitEncrypted 校验密文段数与版本前缀，返回四段原始字段。
func splitEncrypted(payload string) ([]string, error) {
	parts := strings.Split(payload, ":")
	if len(parts) != encryptedParts {
		return nil, fmt.Errorf("%w：密文段数 %d，期望 %d", ErrUnsupportedVersion, len(parts), encryptedParts)
	}
	if parts[0] != encryptedPrefix {
		return nil, fmt.Errorf("%w：密文版本 %q", ErrUnsupportedVersion, parts[0])
	}
	return parts, nil
}

// decodeEncryptedParts 解出 IV/密文/认证标签，并校验 IV 长度与非空密文。
func decodeEncryptedParts(parts []string) (iv, ct, tag []byte, err error) {
	// label 里带中文排版需要的空格差异："IV " 与"密文"（错误文案与旧实现逐字一致）。
	iv, err = decodeBase64Field(parts[1], "IV ")
	if err != nil {
		return nil, nil, nil, err
	}
	if len(iv) != ivLength {
		return nil, nil, nil, fmt.Errorf("%w：IV 长度 %d，期望 %d", ErrUndecryptable, len(iv), ivLength)
	}
	ct, err = decodeBase64Field(parts[2], "密文")
	if err != nil {
		return nil, nil, nil, err
	}
	tag, err = decodeBase64Field(parts[3], "认证标签")
	if err != nil {
		return nil, nil, nil, err
	}
	if len(ct) == 0 {
		return nil, nil, nil, fmt.Errorf("%w：密文为空", ErrUndecryptable)
	}
	return iv, ct, tag, nil
}

// decodeBase64Field 解码一个标准 base64 字段；label 只用于错误文案。
func decodeBase64Field(value, label string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("%w：%s不是合法 base64（%v）", ErrUndecryptable, label, err)
	}
	return b, nil
}

// openGCM 用内置口令派生的密钥做 AES-256-GCM 解密。
func openGCM(iv, ct, tag []byte) ([]byte, error) {
	block, err := aes.NewCipher(deriveKey())
	if err != nil {
		return nil, fmt.Errorf("%w：%v", ErrUndecryptable, err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("%w：%v", ErrUndecryptable, err)
	}
	plain, err := aead.Open(nil, iv, append(ct, tag...), nil)
	if err != nil {
		// GCM 认证失败只有一种含义：口令不对或密文被改过，不区分（区分会泄露信息）。
		return nil, fmt.Errorf("%w：%v", ErrUndecryptable, err)
	}
	return plain, nil
}

// deriveKey 返回 AES-256 密钥：SHA-256(口令)。与客户端 Fr() 的实现一致。
func deriveKey() []byte {
	pass := defaultPassphrase
	if v := strings.TrimSpace(os.Getenv(PassphraseEnv)); v != "" {
		pass = v
	}
	sum := sha256.Sum256([]byte(pass))
	return sum[:]
}

// Import 是"从本机 codefree-o 登录态里取刷新令牌"的便捷入口。
//
// 返回令牌、登录态里的 user_id/client_id（可能为空）与登录态路径，便于调用方落日志。
func Import(now time.Time) (token, userID, clientID, path string, err error) {
	path, err = Locate()
	if err != nil {
		return "", "", "", "", err
	}
	return ImportFrom(path, now)
}

// ImportFrom 与 Import 相同，但显式指定登录态文件路径（配置项 local_auth_file 用）。
func ImportFrom(path string, now time.Time) (token, userID, clientID, gotPath string, err error) {
	store, err := Load(path)
	if err != nil {
		return "", "", "", path, err
	}
	token, err = store.RefreshToken(now)
	if err != nil {
		return "", "", "", path, err
	}
	return token, store.UserID, store.ClientID, path, nil
}
