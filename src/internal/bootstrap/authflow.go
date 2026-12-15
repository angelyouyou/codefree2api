// authflow.go 把 internal/auth 的 LoginFlow / Manager 适配成 api.AuthControl。
//
// 为什么需要适配层而不是让 api 直接 import auth：
//   - api 只该懂 HTTP；把 PKCE 会话表塞进 api 会让那层同时承担协议与传输两类职责；
//   - cmd/server 是唯一知道"凭据该落到哪个文件"的地方（data_dir 在配置里）。
//
// 这里额外维护一个"已完成 state"集合：LoginFlow 在 Complete 成功后丢弃会话，
// 若只问 Pending 就无法区分"刚成功"与"根本不存在的 state"，
// 前端轮询会永远拿到 completed=false。

package bootstrap

import (
	"context"
	"errors"
	"sync"

	"codefree2api/internal/auth"
)

// completedCap 是已完成 state 集合的上限（每个约 30 字节，纯防泄漏）。
const completedCap = 64

// ErrAuthDisabled 表示本进程没有可用的登录编排器（配置缺失时构造出的空适配器）。
var ErrAuthDisabled = errors.New("本进程未启用交互式登录")

// authController 组合登录编排与凭据管理，实现 api.AuthControl。
type authController struct {
	flow *auth.LoginFlow
	mgr  *auth.Manager

	mu        sync.Mutex
	completed []string
}

// newAuthController 构造适配器。
func newAuthController(flow *auth.LoginFlow, mgr *auth.Manager) *authController {
	return &authController{flow: flow, mgr: mgr}
}

// Start 创建登录会话，返回授权地址与 state（state 从授权地址解析）。
func (c *authController) Start(localBase string) (string, string, error) {
	if c.flow == nil {
		return "", "", ErrAuthDisabled
	}
	authURL, state, err := c.flow.StartSession(localBase)
	if err != nil {
		return "", "", err
	}
	return authURL, state, nil
}

// CallbackURL 返回该 state 对应的本机回调地址。
func (c *authController) CallbackURL(state string) (string, bool) {
	if c.flow == nil {
		return "", false
	}
	return c.flow.CallbackURL(state)
}

// Complete 兑换授权码并把凭据写入 auth 文件。
func (c *authController) Complete(ctx context.Context, state, code string) error {
	if c.flow == nil || c.mgr == nil {
		return ErrAuthDisabled
	}
	cred, err := c.flow.Complete(ctx, state, code)
	if err != nil {
		return err
	}
	if err := c.mgr.SetCredential(cred); err != nil {
		return err
	}
	c.markCompleted(state)
	return nil
}

// CompleteByRandomCode 处理上游只带回 code + randomCode（不带 state）的真实回调。
func (c *authController) CompleteByRandomCode(ctx context.Context, randomCode, code string) error {
	if c.flow == nil || c.mgr == nil {
		return ErrAuthDisabled
	}
	usedState, cred, err := c.flow.CompleteByRandomCode(ctx, randomCode, code)
	if err != nil {
		return err
	}
	if err := c.mgr.SetCredential(cred); err != nil {
		return err
	}
	c.markCompleted(usedState)
	return nil
}

// CompleteInput 处理"粘贴回调 URL / 授权码"这种不经过本机回调的完成路径。
func (c *authController) CompleteInput(ctx context.Context, state, input string) error {
	if c.flow == nil || c.mgr == nil {
		return ErrAuthDisabled
	}
	cred, err := c.flow.CompleteInput(ctx, state, input)
	if err != nil {
		return err
	}
	if err := c.mgr.SetCredential(cred); err != nil {
		return err
	}
	c.markCompleted(state)
	return nil
}

// Completed 报告该 state 的登录是否已完成。
func (c *authController) Completed(state string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.completed {
		if s == state {
			return true
		}
	}
	return false
}

// Logout 删除本地凭据。
func (c *authController) Logout(ctx context.Context) error {
	if c.mgr == nil {
		return ErrAuthDisabled
	}
	return c.mgr.Logout(ctx)
}

// markCompleted 记录已完成的 state，并按上限裁剪（FIFO）。
func (c *authController) markCompleted(state string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.completed = append(c.completed, state)
	if len(c.completed) > completedCap {
		c.completed = c.completed[len(c.completed)-completedCap:]
	}
}
