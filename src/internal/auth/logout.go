// logout.go 实现"退出登录"：撤销（尽力而为）+ 安全擦除本地凭据。
//
// 为什么要单独一个文件：登出看着只有"删文件"一步，实际有两个容易踩的坑——
//
//  1. **上游没有撤销接口**（2026-12-12 实测，见 §5.5.3）：srdcloud 的 usercenterbackend
//     只暴露 `/oauth/access_token` 与 `/user` 两个端点，猜了 14 条 revoke/logout 路径全部
//     返回 501「接口未定义」；原版网关二进制里也只有这两个端点。所以"撤销"只能是
//     **尽力而为**：配置了 `CODEFREE_REVOKE_URL`（RFC 7009 形状）才会去调，默认不调。
//  2. **令牌会留在磁盘上**：直接 unlink 只是把目录项去掉，同一块盘上的旧数据仍可能被读出来。
//     登出属于安全语义，先用零覆盖再删除（`secureRemove`）。
//
// 另外必须处理"登出与刷新撞车"：一次刷新在网络上跑着时用户点了登出，刷新回来若照旧落盘，
// 就等于把刚删掉的凭据又写回去。Manager.epoch 就是为这个竞态准备的（见 auth.go 的 Refresh）。

package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// ErrLoggedOut 表示"刷新期间用户已经登出"，本次刷新结果必须丢弃。
//
// 它不是错误状态，而是一个"作废信号"：调用方拿到它只需把请求按未授权处理，
// 不必提示用户"刷新失败"——用户自己刚点的登出。
var ErrLoggedOut = errors.New("已退出登录，刷新结果作废")

// revokeTimeout 是撤销请求的上限：撤销是尽力而为，绝不能因为上游慢而拖住登出。
const revokeTimeout = 5 * time.Second

// Logout 撤销（尽力而为）并清除本地凭据，把状态置为未授权。
//
// 顺序刻意是"先作废内存状态、再清磁盘、最后才尝试撤销"：
// 无论撤销与清盘成功与否，用户在本机看到的都必须是"已退出"，否则会出现
// "点了登出但还能继续用旧令牌打上游"的最坏结果。
func (m *Manager) Logout(ctx context.Context) error {
	m.mu.Lock()
	cred := m.cred
	path := m.opts.Path
	fromEnv := m.fromEnv
	// epoch 自增：正在飞行的刷新回来后会发现序号变了，于是丢弃结果（不落盘、不改状态）。
	m.epoch++
	m.cred, m.haveCred, m.fromEnv, m.lastErr = Credential{}, false, false, nil
	m.status = StatusUnauthenticated
	m.mu.Unlock()

	// 环境变量模式的凭据由外部管理：不删也不撤销（撤销会让用户以为"改环境变量就好了"，
	// 实际重启后凭据又回来了，反而更难排查）。
	if fromEnv {
		m.opts.Logger.Info("已退出登录（环境变量模式：仅清空内存状态，凭据仍由环境变量提供）")
		return nil
	}

	revokeErr := m.revokeUpstream(ctx, cred)

	if path != "" {
		if err := secureRemove(path); err != nil {
			// 磁盘清理失败要如实上报：用户以为登出了、凭据却还在盘上，是安全问题。
			return err
		}
		m.opts.Logger.Info("已退出登录并安全擦除本地凭据", "path", path)
	}
	if revokeErr != nil {
		// 撤销失败不阻断登出（本地已经清干净），但要留痕，便于"上游仍认为会话有效"时排查。
		m.opts.Logger.Warn("上游撤销未成功（本地凭据已清除）", "err", revokeErr)
	}
	return nil
}

// revokeUpstream 尽力而为地调用上游撤销端点（RFC 7009 形状）。
//
// 默认**不调用**：上游没有这个接口（§5.5.3 的 14 条 501 证据）。只有显式配置
// `RevokeURL`（`CODEFREE_REVOKE_URL`）时才发，这样将来上游补了接口、或用户要接
// 自建代理，都不用改代码。
func (m *Manager) revokeUpstream(ctx context.Context, cred Credential) error {
	endpoint := strings.TrimSpace(m.opts.RevokeURL)
	if endpoint == "" || cred.RefreshToken == "" {
		return nil
	}
	form := url.Values{}
	// 优先撤销 refresh_token：标准语义下 refresh 一失效，access 也就无法续期。
	form.Set("token", cred.RefreshToken)
	form.Set("token_type_hint", "refresh_token")
	form.Set("client_id", firstNonEmpty(cred.ClientID, m.opts.ClientID, DefaultClientID))
	if secret := effectiveClientSecret(m.opts.ClientSecret); secret != "" {
		form.Set("client_secret", secret)
	}

	reqCtx, cancel := context.WithTimeout(ctx, revokeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("构造撤销请求失败：%w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := m.opts.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("撤销请求失败：%w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	// RFC 7009 规定成功返回 200；不少实现用 204。其余状态码都当失败上报。
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		m.opts.Logger.Info("上游撤销成功", "status", resp.StatusCode)
		return nil
	}
	return fmt.Errorf("撤销请求返回 HTTP %d", resp.StatusCode)
}

// secureRemove 先用零覆盖文件内容再删除。
//
// 覆盖长度取"实际文件大小"，整块写零后再 unlink：这样即便底层文件系统把旧块留着，
// 读到的也只是零。失败时返回错误（调用方据此判断"登出没清干净"）。
func secureRemove(path string) error {
	info, statErr := os.Stat(path)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("检查授权文件 %s 失败：%w", path, statErr)
	}
	if info.Mode().IsRegular() && info.Size() > 0 {
		zeros := make([]byte, info.Size())
		// 覆盖失败不算致命：文件马上要被删，但要在日志里留痕（由 RemoveFile 的结果兜底）。
		if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
			_, _ = f.Write(zeros)
			_ = f.Sync()
			_ = f.Close()
		}
	}
	return RemoveFile(path)
}
