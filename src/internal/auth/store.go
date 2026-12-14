// store.go 负责 auth 文件的读写：格式、原子写、私有权限、损坏处理。
//
// 文件格式（§5.5，与原版互操作的最小集）：
//
//	{"version":1,"user_id":"…","client_id":"…","project_id":"…",
//	 "access_token":"…","refresh_token":"…",
//	 "access_token_expires_at":1796893570952,
//	 "refresh_token_expires_at":1797496570952}
//
// 时间的**写**法沿用原版：Unix 毫秒整数。理由是同目录的 codefree-auth.json 会在
// "原版 ↔ 本程序"之间被复用（用户换回旧 exe 是常见操作），若我们写 RFC3339 字符串，
// 原版读到会整份解析失败、表现为"登录没了"。
//
// 时间的**读**法放宽：整数（毫秒；小于 1e11 的按秒处理）与 RFC3339 字符串都接受，
// 早期本程序写的就是字符串，不能因为换了写法就让老用户的文件变"损坏"。

package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// fileVersion 是当前 auth 文件格式版本。
const fileVersion = 1

const (
	// authDirMode 是 auth 文件所在目录的权限：仅当前用户可进入/列举。
	authDirMode os.FileMode = 0o700
	// authTempPattern 是原子写临时文件的命名模式（同目录 rename 才是原子的）。
	authTempPattern = ".codefree-auth-*.tmp"
	// authFileIndent 是落盘 JSON 的缩进：保持可读、便于排查与 diff。
	authFileIndent = "  "

	// secondsEpochThreshold 是"秒级时间戳"的判定上界：|v| < 1e11 秒 ≈ 5138 年，
	// 现代毫秒时间戳在 1e12 量级，两者不会混淆（兼容以秒为单位的第三方写法）。
	secondsEpochThreshold = 100_000_000_000
	// millisPerSecond 是秒转毫秒的换算系数。
	millisPerSecond = 1000
)

// expiryLayouts 是 auth 文件字符串时间字段接受的格式（按优先级尝试）。
//
// 前两种带时区；后两种是无时区形态，早期版本/第三方工具写过，不能因为换了写法
// 就让老用户的文件变"损坏"（time.Parse 对无时区串按 UTC 处理，与文件其它时间一致）。
var expiryLayouts = []string{
	time.RFC3339,
	time.RFC3339Nano,
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
}

// authFile 是磁盘上的 JSON 形态。
type authFile struct {
	Version     int    `json:"version"`
	UserID      string `json:"user_id,omitempty"`
	Account     string `json:"account,omitempty"`
	ClientID    string `json:"client_id,omitempty"`
	ProjectID   string `json:"project_id,omitempty"`
	AccessToken string `json:"access_token,omitempty"`
	// CfToken 是上游 `X-Cf-Token` 用的 x_cf_token（登录后由用户信息接口下发）。
	CfToken string `json:"cf_token,omitempty"`
	// CfRefreshToken 是 x_cf_refresh_token（grant=refresh_x_cf_token 用它续期）。
	CfRefreshToken        string `json:"cf_refresh_token,omitempty"`
	RefreshToken          string `json:"refresh_token,omitempty"`
	AccessTokenExpiresAt  expiry `json:"access_token_expires_at,omitempty"`
	CfTokenExpiresAt      expiry `json:"cf_token_expires_at,omitempty"`
	CfRefreshExpiresAt    expiry `json:"cf_refresh_expires_at,omitempty"`
	RefreshTokenExpiresAt expiry `json:"refresh_token_expires_at,omitempty"`
}

// expiry 是 auth 文件里的时间字段：内部存 Unix 毫秒，0 表示"未知"。
//
// 读：整数按毫秒（|v| < 1e11 时按秒，兼容以秒为单位的第三方写法）或 RFC3339 字符串；
// 写：整数毫秒（与原版一致）。
type expiry int64

// UnmarshalJSON 同时接受整数时间戳与 RFC3339 字符串。
func (e *expiry) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	if s == "null" || s == `""` || s == "" {
		*e = 0
		return nil
	}
	if s[0] == '"' {
		return e.unmarshalString(data)
	}
	return e.unmarshalNumber(data)
}

// unmarshalString 解析字符串形态的时间。
//
// 解析不了的时间不该让整份文件报废（否则用户只能删文件重登），按"未知"处理。
func (e *expiry) unmarshalString(data []byte) error {
	var str string
	if err := json.Unmarshal(data, &str); err != nil {
		return err
	}
	if str == "" {
		*e = 0
		return nil
	}
	for _, layout := range expiryLayouts {
		if t, err := time.Parse(layout, str); err == nil {
			*e = expiry(t.UnixMilli())
			return nil
		}
	}
	*e = 0
	return nil
}

// unmarshalNumber 解析数字形态的时间：毫秒整数，或小于 1e11 的秒级写法。
func (e *expiry) unmarshalNumber(data []byte) error {
	var num json.Number
	if err := json.Unmarshal(data, &num); err != nil {
		return err
	}
	if v, err := num.Int64(); err == nil {
		if v > -secondsEpochThreshold && v < secondsEpochThreshold {
			v *= millisPerSecond
		}
		*e = expiry(v)
		return nil
	}
	f, err := num.Float64()
	if err != nil {
		return err
	}
	*e = expiry(int64(f))
	return nil
}

// MarshalJSON 输出 Unix 毫秒整数（与原版一致）。
func (e expiry) MarshalJSON() ([]byte, error) {
	return []byte(strconv.FormatInt(int64(e), 10)), nil
}

// Time 把磁盘上的值转成 time.Time；0 返回零值（"未知"而不是"1970 年已过期"）。
//
// 统一返回 UTC：同一毫秒在不同进程里若带不同 Local 时区，`reflect.DeepEqual` 与 `==`
// 会判成"不同"，让往返测试和日志比对无谓地抖动。
func (e expiry) Time() time.Time {
	if e == 0 {
		return time.Time{}
	}
	return time.UnixMilli(int64(e)).UTC()
}

// expiryOf 把 time.Time 转成磁盘值；零值映射为 0（配合 omitempty 直接不写这一项）。
func expiryOf(t time.Time) expiry {
	if t.IsZero() {
		return 0
	}
	return expiry(t.UnixMilli())
}

// ErrCorruptAuthFile 表示 auth 文件存在但内容不可用。
var ErrCorruptAuthFile = errors.New("授权文件无法解析")

// LoadFile 读取 auth 文件。
//
// 返回值 present=false 表示文件不存在（首次启动的正常状态）；
// 文件存在但解析失败时返回包装了 ErrCorruptAuthFile 的错误，并**不**静默忽略——
// 否则用户会看到"文件明明在那，网关却说未授权"，无从下手。
func LoadFile(path string) (Credential, bool, error) {
	if path == "" {
		return Credential{}, false, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Credential{}, false, nil
		}
		return Credential{}, false, fmt.Errorf("读取授权文件 %s 失败：%w", path, err)
	}
	var f authFile
	if err := json.Unmarshal(data, &f); err != nil {
		return Credential{}, false, fmt.Errorf("%w（%s）：%v；可删除该文件后重新登录", ErrCorruptAuthFile, path, err)
	}
	if f.Version != 0 && f.Version > fileVersion {
		return Credential{}, false, fmt.Errorf("%w（%s）：文件版本 %d 高于本程序支持的 %d，请升级程序",
			ErrCorruptAuthFile, path, f.Version, fileVersion)
	}
	cred := Credential{
		AccessToken:           f.AccessToken,
		CfToken:               f.CfToken,
		CfRefreshToken:        f.CfRefreshToken,
		RefreshToken:          f.RefreshToken,
		UserID:                f.UserID,
		Account:               f.Account,
		ProjectID:             f.ProjectID,
		ClientID:              f.ClientID,
		AccessTokenExpiresAt:  f.AccessTokenExpiresAt.Time(),
		CfTokenExpiresAt:      f.CfTokenExpiresAt.Time(),
		CfRefreshExpiresAt:    f.CfRefreshExpiresAt.Time(),
		RefreshTokenExpiresAt: f.RefreshTokenExpiresAt.Time(),
	}
	// 有文件但没有 access token：视为"曾经登录过、现在没凭据"，不报错但也不当作已授权。
	if cred.AccessToken == "" && cred.RefreshToken == "" && cred.CfToken == "" {
		return Credential{}, false, nil
	}
	return cred, true, nil
}

// SaveFile 原子写入 auth 文件（临时文件 + fsync + rename，0600）。
//
// 为什么必须原子：程序被强杀时若直接覆写，用户会得到一个**半截 JSON**，
// 下次启动既登不上也刷不了，只能手动删文件。rename 在同一目录内是原子的，
// 因此读者要么看到旧内容，要么看到新内容。
func SaveFile(path string, cred Credential) error {
	if path == "" {
		return errors.New("未配置授权文件路径")
	}
	dir := filepath.Dir(path)
	if err := ensureAuthDir(dir); err != nil {
		return err
	}
	blob, err := marshalAuthFile(cred)
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, authTempPattern)
	if err != nil {
		return fmt.Errorf("创建临时授权文件失败：%w", err)
	}
	return writeAuthFileAtomic(tmp, blob, path)
}

// ensureAuthDir 创建 auth 文件目录并收紧权限。
//
// 目录必须在写文件**之前**收紧：Windows 上新文件会继承目录的 ACE，
// 先建文件再改目录等于把一个短暂的"别人可读"窗口留在那。POSIX 侧就是 chmod 0700。
// 实现由外层注入（perms.go）：核心包不 import internal/platform。
func ensureAuthDir(dir string) error {
	if err := os.MkdirAll(dir, authDirMode); err != nil {
		return fmt.Errorf("创建授权文件目录 %s 失败：%w", dir, err)
	}
	if err := hardener.Dir(dir); err != nil {
		return fmt.Errorf("收紧授权文件目录 %s 的权限失败：%w", dir, err)
	}
	return nil
}

// marshalAuthFile 把凭据编码成磁盘 JSON（缩进 + 末尾换行，保持可读与 diff 友好）。
func marshalAuthFile(cred Credential) ([]byte, error) {
	payload := authFile{
		Version:               fileVersion,
		UserID:                cred.UserID,
		Account:               cred.Account,
		ClientID:              cred.ClientID,
		ProjectID:             cred.ProjectID,
		AccessToken:           cred.AccessToken,
		CfToken:               cred.CfToken,
		CfRefreshToken:        cred.CfRefreshToken,
		RefreshToken:          cred.RefreshToken,
		AccessTokenExpiresAt:  expiryOf(cred.AccessTokenExpiresAt),
		CfTokenExpiresAt:      expiryOf(cred.CfTokenExpiresAt),
		CfRefreshExpiresAt:    expiryOf(cred.CfRefreshExpiresAt),
		RefreshTokenExpiresAt: expiryOf(cred.RefreshTokenExpiresAt),
	}
	blob, err := json.MarshalIndent(payload, "", authFileIndent)
	if err != nil {
		return nil, fmt.Errorf("序列化授权文件失败：%w", err)
	}
	return append(blob, '\n'), nil
}

// writeAuthFileAtomic 收紧临时文件权限、写入并 fsync，最后 rename 到目标路径。
//
// 任何一条失败路径都要删掉临时文件，否则数据目录里会堆积半成品。
func writeAuthFileAtomic(tmp *os.File, blob []byte, path string) error {
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	// 先收紧权限再写内容：反过来的话，内容在 0644 的窗口里可能已被其他进程读到。
	// 这里走注入的 hardener.File 而不是 tmp.Chmod：Windows 上 Chmod 只动只读位，
	// 真正把 DACL 换成"仅当前用户 + SYSTEM + 管理员"的是 platform.HardenFile
	// （《设计文档》§5.5.5），由 cmd/server 注入进来。
	if err := hardener.File(tmpName); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("设置临时文件权限失败：%w", err)
	}
	if _, err := tmp.Write(blob); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("写入临时授权文件失败：%w", err)
	}
	// fsync 保证 rename 之后不会因为断电变成空文件（这是"登录丢失"最常见的原因）。
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("同步临时授权文件失败：%w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭临时授权文件失败：%w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("替换授权文件 %s 失败：%w", path, err)
	}
	return nil
}

// RemoveFile 删除 auth 文件；文件不存在视为成功（登出必须无条件生效）。
func RemoveFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("删除授权文件 %s 失败：%w", path, err)
	}
	return nil
}

// parseTime 解析 RFC3339；空串或非法值返回零值（"未知"而不是"已过期"）。
//
// 保留给读取"人类可读时间"的调用方（如配置里的 response_retention 之外的场景）；
// auth 文件本身走 expiry 的两种格式兼容解析。
func parseTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}
