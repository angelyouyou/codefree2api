// import.go 实现"导入本机 codefree-o 登录态"（§5.5.6，R-04 / IR-005）。
//
// 流程：codefreeo 包读文件并解出 x_cf_refresh_token → 用现有 cf 续期交换换一套
// 新的 x_cf_token / x_cf_refresh_token → 写进授权文件。
//
// 两个必须写明的后果（写在这里是因为用户看不到的副作用最容易让人困惑）：
//
//  1. **导入会消耗 codefree-o 自己的刷新令牌。** 上游每次续期都轮换，导入成功后
//     codefree-o 手里那份就作废了，它下次续期会失败并要求重新登录。因此只在用户
//     显式打开 import_local_auth 时才执行（默认关，与原版一致）。
//  2. **导入来的凭据只有 cf 链，没有 JWT。** codefree-o 的本地登录态只存 cf 刷新令牌，
//     不存标准 OAuth 的 refresh_token，所以导入后 access_token 为空——chat 需要的
//     x_cf_token 有，标准链的 JWT 没有。授权状态机对此的处理见
//     accessNeedsRefreshLocked 的注释（不把"没有 JWT"当成"需要刷新 JWT"）。
package auth

import (
	"context"
	"errors"
	"fmt"

	"codefree2api/internal/auth/codefreeo"
)

// ImportLocalAuthorization 从本机 codefree-o 登录态导入授权。
//
// storePath 为空表示按平台默认位置探测（配置项 local_auth_file 显式给出时用它）。
// 成功时凭据已落盘（SetCredential 内部保证），返回值里带上来源路径与本机 user_id，
// 便于调用方打一行"从哪儿导入的"日志。失败时返回的 error 已经带人话（缺文件、
// 版本不支持、解不开、上游拒绝），调用方按"降级到 oauth"处理即可。
func (m *Manager) ImportLocalAuthorization(ctx context.Context, storePath string) (ImportResult, error) {
	now := m.opts.Now()
	var token, userID, clientID, path string
	var err error
	if storePath == "" {
		token, userID, clientID, path, err = codefreeo.Import(now)
	} else {
		token, userID, clientID, path, err = codefreeo.ImportFrom(storePath, now)
	}
	if err != nil {
		return ImportResult{StorePath: path}, err
	}
	// 本机登录态属于另一个账号时停下：导入会悄悄换掉用户在网关里配好的账号。
	if have, ok := m.Credential(); ok && have.UserID != "" && userID != "" && have.UserID != userID {
		return ImportResult{StorePath: path, LocalUserID: userID},
			fmt.Errorf("本机 codefree-o 登录态属于另一个账号（%s），与当前授权（%s）不一致，已跳过导入", userID, have.UserID)
	}
	// 上游拒绝时把错误原样带出去：400 通常意味着那份刷新令牌已被 codefree-o 自己用掉。
	set, err := refreshCfToken(ctx, m.opts.HTTP, m.opts.TokenURL, firstNonEmpty(clientID, m.opts.ClientID, DefaultClientID),
		effectiveClientSecret(m.opts.ClientSecret), token, now)
	if err != nil {
		return ImportResult{StorePath: path, LocalUserID: userID}, err
	}
	cred := Credential{
		UserID:             userID,
		ClientID:           firstNonEmpty(clientID, m.opts.ClientID, DefaultClientID),
		CfToken:            set.Token,
		CfTokenExpiresAt:   set.TokenExpiresAt,
		CfRefreshToken:     set.RefreshToken,
		CfRefreshExpiresAt: set.RefreshExpiresAt,
	}
	if err := m.SetCredential(cred); err != nil {
		return ImportResult{StorePath: path, LocalUserID: userID}, err
	}
	m.opts.Logger.Info("已导入本机 codefree-o 登录态",
		"store", path, "user_id", cred.UserID, "cf_expires_at", formatTime(cred.CfTokenExpiresAt))
	return ImportResult{StorePath: path, LocalUserID: userID, Imported: true}, nil
}

// ImportResult 是一次导入尝试的结果（成功与失败都可用，便于日志说明"从哪儿读的"）。
type ImportResult struct {
	// StorePath 是读到的登录态文件路径（定位失败时为空）。
	StorePath string
	// LocalUserID 是登录态里记录的账号（可能为空）。
	LocalUserID string
	// Imported 表示凭据已交换成功并落盘。
	Imported bool
}

// ErrImportUnavailable 表示导入没有可用的来源（没装/没登录/解不开），
// 调用方据此静默降级到 oauth，而不是把它当成错误弹给用户。
var ErrImportUnavailable = errors.New("本机 codefree-o 登录态不可用")

// IsImportUnavailable 判断错误是否属于"没有可导入的登录态"。
func IsImportUnavailable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrImportUnavailable) {
		return true
	}
	for _, target := range []error{
		codefreeo.ErrNotInstalled,
		codefreeo.ErrUnsupportedVersion,
		codefreeo.ErrUndecryptable,
		codefreeo.ErrNoRefreshToken,
		codefreeo.ErrExpired,
	} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}
