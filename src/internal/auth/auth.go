// Package auth 管理上游授权：读取/持久化凭据、按需刷新、暴露状态快照。
//
// 分层（§14.2）：本包只依赖标准库与 internal/logging 的日志接口，
// **不 import internal/platform**（私有权限由 cmd/server 调用 SetHardener 注入，
// 见 perms.go；CI 的「平台无关包边界检查」会跑 `go list -deps` 验证这一点）。
// 它同样不 import internal/api——api 只需要一个函数返回快照，由 cmd/server 适配。
//
// 三种模式（§5.5）：
//   - oauth：用户在浏览器完成 PKCE 授权，凭据落 data/codefree-auth.json；
//   - environment：凭据从环境变量读（容器/CI 场景），不落盘；
//   - auto：先看环境变量 → 再看 auth 文件 → 都没有则视为未授权（需要用户在控制台登录）。
//
// 安全基线（本包所有代码都必须满足）：
//   - token **永不**写入日志、永不进入 /healthz（只输出脱敏 user_id 与到期时间）；
//   - auth 文件原子写（临时文件 + rename）+ 0600，避免半截文件与"他人可读"；
//   - 刷新失败不 panic、不阻塞请求线程，状态降级为 expired 并保留错误供控制台显示。

package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Status 是授权状态字（与 /healthz 的 auth_status 字段同值）。
type Status string

const (
	// StatusUnauthenticated 表示没有任何可用凭据（需要用户在控制台登录）。
	StatusUnauthenticated Status = "unauthenticated"
	// StatusAuthorized 表示 access token 有效。
	StatusAuthorized Status = "authorized"
	// StatusExpired 表示曾有凭据但已过期且刷新失败（需要重新登录）。
	StatusExpired Status = "expired"
	// StatusEnvironment 表示凭据来自环境变量（environment 模式）。
	StatusEnvironment Status = "environment"
)

// Ready 报告该状态是否已具备可用凭据：有效授权或环境变量凭据。
func (s Status) Ready() bool {
	return s == StatusAuthorized || s == StatusEnvironment
}

// Mode 是授权模式。
type Mode string

const (
	// ModeAuto 自动：环境变量优先，其次 auth 文件（默认）。
	ModeAuto Mode = "auto"
	// ModeEnvironment 只认环境变量。
	ModeEnvironment Mode = "environment"
	// ModeOAuth 只认 auth 文件（浏览器 PKCE 登录产生的凭据）。
	ModeOAuth Mode = "oauth"
)

// ParseMode 把配置里的字符串转成 Mode；非法值返回错误（与 config.Validate 的规则一致）。
func ParseMode(s string) (Mode, error) {
	switch Mode(s) {
	case ModeAuto:
		return ModeAuto, nil
	case ModeEnvironment:
		return ModeEnvironment, nil
	case ModeOAuth:
		return ModeOAuth, nil
	default:
		return "", fmt.Errorf("未知授权模式：%q（可选 auto / environment / oauth）", s)
	}
}

// Credential 是一组上游凭据（§5.5 的 OAuthCredential）。
//
// 上游有**两条互相独立的令牌链**（2026-12-12 抓包确认）：
//   - 标准 OAuth 链：AccessToken（JWT，24h）+ RefreshToken（10d），只用于身份接口；
//   - CodeFree 会话链：CfToken（x_cf_token，30min）+ CfRefreshToken（7d），chat 只认它。
type Credential struct {
	// AccessToken 是上游访问令牌（OAuth 响应里的 access_token，JWT 形态）。
	AccessToken string
	// CfToken 是上游 `X-Cf-Token` 头要的 x_cf_token（登录后由 /api/usercenterbackend/user 下发）。
	//
	// 实测（2026-12-12，真实账号）：上游对两个头分开校验——`Authorization: Bearer`
	// 吃 access_token，而 `X-Cf-Token` 只接受 CodeFree 会话令牌
	// （拿 access_token 去打会被判 `xCfToken is invalid for cfToken hmac validation`）。
	CfToken string
	// CfTokenExpiresAt 是 x_cf_token 过期时间；零值表示未知。
	CfTokenExpiresAt time.Time
	// CfRefreshToken 是 x_cf_refresh_token：grant=refresh_x_cf_token 用它续期（每次轮换）。
	CfRefreshToken string
	// CfRefreshExpiresAt 是 x_cf_refresh_token 过期时间；零值表示未知。
	CfRefreshExpiresAt time.Time
	// AccessTokenExpiresAt 是访问令牌过期时间；零值表示未知。
	AccessTokenExpiresAt time.Time
	// RefreshToken 是刷新令牌（cf_refresh_token）。
	RefreshToken string
	// RefreshTokenExpiresAt 是刷新令牌过期时间；零值表示未知。
	RefreshTokenExpiresAt time.Time
	// UserID 是上游用户 ID（输出时必须脱敏）。
	UserID string
	// Account 是用户资料里的邮箱或用户名（输出时必须脱敏）。
	Account string
	// ProjectID 是上游项目 ID。
	ProjectID string
	// ClientID 是产生该凭据的客户端 ID（用于刷新时带 client_id）。
	ClientID string
}

// Snapshot 是给 /healthz 与控制台用的只读状态快照。
type Snapshot struct {
	// Status 是状态字。
	Status Status
	// UserID 是上游用户 ID（未脱敏，调用方负责脱敏）。
	UserID string
	// Account 是用户邮箱或用户名（未脱敏，调用方负责脱敏）。
	Account string
	// ExpiresAt 是访问令牌过期时间；零值表示未知。
	ExpiresAt time.Time
	// RefreshExpiresAt 是刷新令牌过期时间；零值表示未知。
	RefreshExpiresAt time.Time
	// LastError 是最近一次刷新失败的摘要（供控制台提示，可能为空）。
	LastError string
}

// Logger 是本包需要的日志能力（与 logging.Logger 的方法子集一致）。
type Logger interface {
	// Debug 记录调试日志。
	Debug(msg string, args ...any)
	// Info 记录信息日志。
	Info(msg string, args ...any)
	// Warn 记录告警日志。
	Warn(msg string, args ...any)
	// Error 记录错误日志。
	Error(msg string, args ...any)
}

// nopLogger 是"静默"日志器实现。
type nopLogger struct{}

// Debug 丢弃调试日志。
func (nopLogger) Debug(string, ...any) {}

// Info 丢弃信息日志。
func (nopLogger) Info(string, ...any) {}

// Warn 丢弃告警日志。
func (nopLogger) Warn(string, ...any) {}

// Error 丢弃错误日志。
func (nopLogger) Error(string, ...any) {}

// ErrNoCredential 表示当前没有任何可用凭据。
var ErrNoCredential = errors.New("尚无可用凭据：请先在控制台完成登录")

// ErrRefreshFailed 表示刷新令牌失败（需要用户重新登录）。
var ErrRefreshFailed = errors.New("上游授权刷新失败")

// ErrRefreshTokenExpired 表示刷新令牌本身已过期，无法再换取 access token。
var ErrRefreshTokenExpired = errors.New("刷新令牌已过期，请重新登录")

// DefaultRefreshMargin 是提前刷新的安全余量（§5.5 的 ~60s）。
const DefaultRefreshMargin = 60 * time.Second

// defaultHTTPTimeout 是未注入 HTTP 客户端时的请求超时。
//
// 30s 足以覆盖上游令牌端点的正常慢路径，又不会让健康检查里的同步刷新久挂。
const defaultHTTPTimeout = 30 * time.Second

// Options 是构造 Manager 所需的依赖。
type Options struct {
	// Path 是 auth 文件路径（environment 模式下忽略）。
	Path string
	// Mode 是授权模式；零值按 ModeAuto 处理。
	Mode Mode
	// ClientID / ClientSecret 是上游 OAuth 客户端参数；为空时用内置默认值。
	ClientID string
	// ClientSecret 是 OAuth 客户端密钥（刷新 authorization_code 时需要）。
	ClientSecret string
	// TokenURL 是换取/刷新令牌的端点；为空时用 DefaultTokenURL。
	TokenURL string
	// RevokeURL 是撤销令牌的端点（RFC 7009 形状）；为空表示**不撤销**。
	// 上游目前没有这个接口（§5.5.3 实测 14 条候选路径全部 501），
	// 所以默认留空：登出只做本地安全擦除。将来上游补了接口可用它接上。
	RevokeURL string

	// HTTP 是 HTTP 客户端；为空时用带超时的默认客户端。
	HTTP *http.Client
	// Logger 是日志器；nil 表示静默（测试默认）。
	Logger Logger
	// Now 提供时钟；nil 用 time.Now。
	Now func() time.Time
	// Getenv 读取环境变量；nil 用 os.Getenv。
	Getenv func(string) string
	// RefreshMargin 是提前刷新余量；0 用 DefaultRefreshMargin。
	RefreshMargin time.Duration
}

// Manager 持有当前凭据并负责刷新。
//
// 两把锁是刻意的：mu 保护状态（读多写少、临界区极短），refreshMu 负责单飞
// （把并发刷新合并成一次网络请求）。若只用一把锁把网络请求包进去，
// 所有读状态的健康检查都会被一次慢刷新阻塞。
type Manager struct {
	opts Options

	mu       sync.Mutex
	cred     Credential
	haveCred bool
	status   Status
	lastErr  error
	// fileStatus 记录"落盘凭据"的原始状态，用于区分 environment 与文件来源。
	fromEnv bool
	// epoch 是"登出代数"：每次 Logout 自增。正在飞行的刷新会带着旧序号回来，
	// 发现序号变了就丢弃结果，避免把刚删掉的凭据又写回磁盘（见 logout.go 的说明）。
	epoch uint64

	refreshMu sync.Mutex
}

// NewManager 读取环境变量或 auth 文件并构造 Manager。
//
// 文件不存在**不是错误**（首次启动的正常状态）；只有文件存在但不可解析时才报错，
// 因为那通常意味着用户手工改坏了文件，静默忽略会让"登录了却还是未授权"无从排查。
func NewManager(o Options) (*Manager, error) {
	o = o.withDefaults()
	m := &Manager{opts: o, status: StatusUnauthenticated}

	// environment 模式（以及 auto 模式下的环境变量优先）：
	// 显式给了 access token 就以它为准，避免"环境变量与文件不一致"时行为不可预测。
	if o.Mode == ModeEnvironment || o.Mode == ModeAuto {
		if cred, ok := credentialFromEnv(o.Getenv, o.Now()); ok {
			m.cred, m.haveCred, m.fromEnv, m.status = cred, true, true, StatusEnvironment
			return m, nil
		}
		if o.Mode == ModeEnvironment {
			return m, nil // 只有未授权状态，不读文件
		}
	}

	if o.Path == "" {
		return m, nil
	}
	return m.loadFile()
}

// withDefaults 补齐 Options 的零值缺省，保证调用方只填关心的字段也能工作。
func (o Options) withDefaults() Options {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Getenv == nil {
		o.Getenv = getenv
	}
	if o.Mode == "" {
		o.Mode = ModeAuto
	}
	if o.RefreshMargin <= 0 {
		o.RefreshMargin = DefaultRefreshMargin
	}
	if o.HTTP == nil {
		o.HTTP = &http.Client{Timeout: defaultHTTPTimeout}
	}
	if o.TokenURL == "" {
		o.TokenURL = DefaultTokenURL
	}
	if o.Logger == nil {
		// 静默日志器：调用点不必到处判空（Options.Logger 的文档承诺"nil 表示静默"）。
		o.Logger = nopLogger{}
	}
	return o
}

// loadFile 在文件模式下补读落盘凭据；文件不存在保持未授权（首次启动的正常状态）。
func (m *Manager) loadFile() (*Manager, error) {
	cred, present, err := LoadFile(m.opts.Path)
	if err != nil {
		return nil, err
	}
	if !present {
		return m, nil
	}
	m.cred, m.haveCred = cred, true
	m.status = m.statusForLocked(m.opts.Now())
	return m, nil
}

// Snapshot 返回当前状态；若 access token 即将过期则**先尝试刷新**（阻塞到刷新结束）。
//
// 为什么在"读状态"时刷新：/healthz 与控制台都会周期性调用它，这是唯一能保证
// "用户看到 expired 时确实已经没有可用 token"的时机；后台定时器会带来额外的协程生命周期。
func (m *Manager) Snapshot(ctx context.Context) Snapshot {
	if m.needsRefresh() {
		if err := m.Refresh(ctx, false); err != nil {
			// 刷新失败已经把状态置为 expired，这里只是避免把错误再抛给健康检查。
			m.opts.Logger.Warn("授权刷新失败", "err", err)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}

// Status 返回当前状态快照，**不触发刷新**（供日志/首屏使用）。
func (m *Manager) Status() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}

// Credential 返回当前凭据与其是否存在的标志（上游客户端用它取 access token）。
func (m *Manager) Credential() (Credential, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.haveCred {
		return Credential{}, false
	}
	return m.cred, true
}

// Refresh 刷新令牌。
//
// 两条链分别判断（§5.5）：
//   - x_cf_token 即将过期 → 用 x_cf_refresh_token 走 refresh_x_cf_token（chat 的关键路径）；
//     没有可用的 cf 刷新令牌时，退回"用 access_token 调 /user"（只在登录后立刻有效）。
//   - access_token 即将过期 → 走标准 refresh_token 授权。
//
// 两条链互不阻塞：cf 链失败不会阻止标准链已经拿到的新令牌落盘，反之亦然。
// force=false 时若两条链都还新鲜则直接返回 nil；force=true 用于"用户点了重新登录/手动刷新"。
func (m *Manager) Refresh(ctx context.Context, force bool) error {
	// 单飞：并发调用会排队，只有第一个真正发请求；后续进入时状态已被更新。
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()

	plan, needed, err := m.planRefresh(force)
	if err != nil || !needed {
		return err
	}
	next, firstErr := m.renewCredentials(ctx, plan)
	if next != plan.cred {
		if err := m.commitRefresh(next, firstErr, plan.epoch); err != nil {
			return err
		}
	}
	if firstErr != nil {
		m.setError(firstErr)
		return firstErr
	}
	return nil
}

// refreshPlan 是一次刷新在锁内取得的一致快照：以哪份凭据为基准、要续哪条链。
type refreshPlan struct {
	cred       Credential
	now        time.Time
	epoch      uint64
	needCf     bool
	needAccess bool
}

// planRefresh 在锁内决定这次要续哪条链，并取出一致快照。
//
// 返回值 needed=false 表示无需刷新（环境变量模式、或两条链都还新鲜）。
func (m *Manager) planRefresh(force bool) (refreshPlan, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.haveCred {
		return refreshPlan{}, false, ErrNoCredential
	}
	if m.fromEnv {
		// 环境变量模式的凭据由外部管理，网关不去刷新（刷了也无处写回）。
		return refreshPlan{}, false, nil
	}
	plan := refreshPlan{cred: m.cred, now: m.opts.Now(), epoch: m.epoch}
	plan.needCf = m.cfNeedsRefreshLocked(plan.cred, plan.now)
	if force && (plan.cred.CfToken != "" || plan.cred.CfRefreshToken != "") {
		// 手动刷新时只要本地有 cf 令牌就一并续期（用户点"刷新令牌"就是想要全新的两套）。
		plan.needCf = true
	}
	plan.needAccess = force || m.accessNeedsRefreshLocked(plan.cred, plan.now)
	return plan, plan.needCf || plan.needAccess, nil
}

// renewCredentials 按计划续期两条链。
//
// 两条链互不阻塞：cf 链失败不会阻止标准链已经拿到的新令牌落盘，反之亦然；
// 错误只保留第一个（根因），后续错误不覆盖它。
func (m *Manager) renewCredentials(ctx context.Context, plan refreshPlan) (Credential, error) {
	next := plan.cred
	var firstErr error
	if plan.needCf {
		set, err := m.renewCfToken(ctx, plan.cred)
		if err != nil {
			firstErr = err
		} else {
			next = adoptCfTokenSet(next, set)
		}
	}
	if plan.needAccess {
		var err error
		next, err = m.renewAccessToken(ctx, plan, next)
		firstErr = orFirst(firstErr, err)
	}
	return next, firstErr
}

// adoptCfTokenSet 把一次 cf 续期的结果合并进凭据；上游没给的字段沿用旧值。
func adoptCfTokenSet(next Credential, set cfTokenSet) Credential {
	next.CfToken = set.Token
	next.CfTokenExpiresAt = set.TokenExpiresAt
	if set.RefreshToken != "" {
		next.CfRefreshToken = set.RefreshToken
	}
	if !set.RefreshExpiresAt.IsZero() {
		next.CfRefreshExpiresAt = set.RefreshExpiresAt
	}
	return next
}

// renewAccessToken 续期标准 OAuth 链并合并结果；失败时 next 原样返回（cf 链的成果仍可落盘）。
func (m *Manager) renewAccessToken(ctx context.Context, plan refreshPlan, next Credential) (Credential, error) {
	cred := plan.cred
	if cred.RefreshToken == "" {
		return next, fmt.Errorf("%w：没有刷新令牌", ErrRefreshFailed)
	}
	if !cred.RefreshTokenExpiresAt.IsZero() && plan.now.Unix() >= cred.RefreshTokenExpiresAt.Unix() {
		return next, fmt.Errorf("%w：刷新令牌已于 %s 过期", ErrRefreshTokenExpired,
			cred.RefreshTokenExpiresAt.Format(time.RFC3339))
	}
	ref, err := m.doRefresh(ctx, cred)
	if err != nil {
		return next, err
	}
	return adoptRefreshResult(next, cred, ref, plan.needCf), nil
}

// adoptRefreshResult 把标准刷新的新令牌合并进凭据。
func adoptRefreshResult(next, cred, ref Credential, cfRenewed bool) Credential {
	next.AccessToken = ref.AccessToken
	next.AccessTokenExpiresAt = ref.AccessTokenExpiresAt
	next.RefreshToken = firstNonEmpty(ref.RefreshToken, next.RefreshToken)
	next.RefreshTokenExpiresAt = ref.RefreshTokenExpiresAt
	next.UserID = firstNonEmpty(ref.UserID, next.UserID)
	next.Account = firstNonEmpty(ref.Account, next.Account)
	next.ProjectID = firstNonEmpty(ref.ProjectID, next.ProjectID)
	return adoptRefreshCfFields(next, cred, ref, cfRenewed)
}

// adoptRefreshCfFields 决定是否采纳标准刷新响应里的 cf 令牌。
//
// cf 链的采纳判据：**只看"标准刷新是否换了新 cf 令牌"，不看本轮是否续过 cf**。
//
// 实测（2026-12-12，真实账号）：标准刷新（grant=refresh_token）的响应里
// **不带** cf 字段（顶层只有 access_token/refresh_token/id_token/info/…），
// 所以这条分支在真实上游上不会改变任何东西；保留它是因为"上游将来补回、
// 或用户接自建代理"时可能出现 cf 令牌，而那时后发的一组才是服务端认可的那组
// ——绝不能因为"本轮 cf 分支已经续过"就丢掉它（那会把作废的令牌当新的用）。
func adoptRefreshCfFields(next, cred, ref Credential, cfRenewed bool) Credential {
	if ref.CfToken != "" && ref.CfToken != cred.CfToken {
		next.CfToken = ref.CfToken
		next.CfTokenExpiresAt = ref.CfTokenExpiresAt
		if ref.CfRefreshToken != "" {
			next.CfRefreshToken = ref.CfRefreshToken
			next.CfRefreshExpiresAt = ref.CfRefreshExpiresAt
		}
		return next
	}
	if cfRenewed {
		return next
	}
	next.CfToken = firstNonEmpty(ref.CfToken, next.CfToken)
	// 标准刷新响应通常**不带** cf 字段。此时必须保留原来的 cf 过期时间，
	// 否则会被写成零值（= 未知），cf 链从此不再自动续期，直到用户手工重登。
	if !ref.CfTokenExpiresAt.IsZero() {
		next.CfTokenExpiresAt = ref.CfTokenExpiresAt
	}
	next.CfRefreshToken = firstNonEmpty(ref.CfRefreshToken, next.CfRefreshToken)
	if !ref.CfRefreshExpiresAt.IsZero() {
		next.CfRefreshExpiresAt = ref.CfRefreshExpiresAt
	}
	return next
}

// commitRefresh 先核对登出代际，再把刷新结果落盘并安装到内存。
//
// 落盘失败不阻断本次请求：内存里已有新 token，只是重启后需要重新刷新。
func (m *Manager) commitRefresh(next Credential, firstErr error, epoch uint64) error {
	if m.epochChanged(epoch) {
		// 刷新期间用户点了登出：结果必须作废，否则等于把刚擦掉的凭据又写回去。
		return ErrLoggedOut
	}
	if saveErr := SaveFile(m.opts.Path, next); saveErr != nil {
		m.opts.Logger.Warn("授权凭据落盘失败", "path", m.opts.Path, "err", saveErr)
	}
	m.installCredential(next, firstErr)
	m.opts.Logger.Info("授权已刷新",
		"expires_at", formatTime(next.AccessTokenExpiresAt),
		"cf_expires_at", formatTime(next.CfTokenExpiresAt),
		"user_id_present", next.UserID != "")
	return nil
}

// epochChanged 报告登出代际是否已经变化（刷新结果据此丢弃）。
func (m *Manager) epochChanged(epoch uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.epoch != epoch
}

// installCredential 安装刷新后的凭据并重算状态；成功刷新时清掉上次的错误。
func (m *Manager) installCredential(next Credential, firstErr error) {
	m.mu.Lock()
	m.cred, m.haveCred = next, true
	if firstErr == nil {
		m.lastErr = nil
	}
	m.status = m.statusForLocked(m.opts.Now())
	m.mu.Unlock()
}

// renewCfToken 用 x_cf_refresh_token 续期 x_cf_token。
//
// 刻意**不**在刷新路径上退回 `GET /api/usercenterbackend/user`：那个接口只对
// "刚签发几秒的 access_token"有效，拿落盘的老 JWT 去调固定 401 Bad credentials
// （2026-12-12 实测），只会把一次正常刷新变成噪音。登录流程里已经调过一次，
// 落盘时 cf 令牌就该在；真的丢了只能重新登录。
func (m *Manager) renewCfToken(ctx context.Context, cred Credential) (cfTokenSet, error) {
	if cred.CfRefreshToken == "" {
		return cfTokenSet{}, fmt.Errorf("%w：本地没有 cf 刷新令牌", ErrCfTokenUnavailable)
	}
	now := m.opts.Now()
	if !cred.CfRefreshExpiresAt.IsZero() && now.Unix() >= cred.CfRefreshExpiresAt.Unix() {
		return cfTokenSet{}, fmt.Errorf("%w：cf 刷新令牌已于 %s 过期",
			ErrCfTokenUnavailable, cred.CfRefreshExpiresAt.Format(time.RFC3339))
	}
	clientID := firstNonEmpty(cred.ClientID, m.opts.ClientID, DefaultClientID)
	return refreshCfToken(ctx, m.opts.HTTP, m.opts.TokenURL, clientID,
		effectiveClientSecret(m.opts.ClientSecret), cred.CfRefreshToken, now)
}

// orFirst 保留第一个错误（后续错误只影响日志，不掩盖根因）。
func orFirst(first, next error) error {
	if first != nil {
		return first
	}
	return next
}

// SetCredential 安装一组新凭据（登录回调/导入成功后调用），并落盘。
//
// 落盘在返回前完成：否则"登录成功但重启又未授权"会让用户以为登录没生效。
func (m *Manager) SetCredential(cred Credential) error {
	// 允许"只有 cf 链"的凭据：导入本机 codefree-o 登录态（import.go）拿到的就只有
	// x_cf_refresh_token —— chat 需要的是 x_cf_token，标准 OAuth 的 JWT 那份它不存。
	if cred.AccessToken == "" && cred.CfToken == "" {
		return errors.New("凭据缺少 access_token 与 cf_token")
	}
	if m.opts.Path == "" {
		return errors.New("未配置 auth 文件路径，无法保存凭据")
	}
	if err := SaveFile(m.opts.Path, cred); err != nil {
		return err
	}
	m.mu.Lock()
	m.cred, m.haveCred, m.fromEnv, m.lastErr = cred, true, false, nil
	m.status = m.statusForLocked(m.opts.Now())
	m.mu.Unlock()
	m.opts.Logger.Info("授权凭据已更新", "expires_at", formatTime(cred.AccessTokenExpiresAt))
	return nil
}

// Logout 撤销（尽力而为）并清除本地凭据，把状态置为未授权。
//
// 实现与"为什么上游撤销默认关闭"见 logout.go：上游目前没有撤销接口，
// 登出的硬保证是**本地安全擦除**，撤销只在配置了 RevokeURL 时尝试。

// needsRefresh 在锁外判断是否需要刷新（先快速看状态，避免每次都抢锁）。
func (m *Manager) needsRefresh() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.needsRefreshLocked()
}

// needsRefreshLocked 判断凭据是否过期或即将过期（两条链任一即可）。
func (m *Manager) needsRefreshLocked() bool {
	if !m.haveCred || m.fromEnv {
		return false
	}
	now := m.opts.Now()
	return m.accessNeedsRefreshLocked(m.cred, now) || m.cfNeedsRefreshLocked(m.cred, now)
}

// accessNeedsRefreshLocked 判断标准 OAuth 链是否需要刷新。
//
// 只有 cf 链的凭据（导入本机 codefree-o 登录态得到的那种）**不算**需要刷新：它连
// refresh_token 都没有，去刷新只会得到一条"没有刷新令牌"，把一次正常导入变成
// 一条每次健康检查都刷屏的错误。等用户真的走一次 oauth 登录，JWT 链自然就补齐了。
func (m *Manager) accessNeedsRefreshLocked(cred Credential, now time.Time) bool {
	if cred.AccessToken == "" && cred.RefreshToken == "" {
		return false
	}
	if cred.AccessToken == "" {
		return true
	}
	// 过期时间未知时不做主动刷新：盲目刷新会浪费上游配额，且可能把有效 token 换掉。
	if cred.AccessTokenExpiresAt.IsZero() {
		return false
	}
	return expiresWithin(now, cred.AccessTokenExpiresAt, m.opts.RefreshMargin)
}

// cfNeedsRefreshLocked 判断 CodeFree 会话链是否需要刷新。
//
// x_cf_token 只有 30 分钟，是 chat 的硬门槛，因此它过期就必须续期；
// 完全没有 cf 令牌时也返回 true（登录后如果 /user 那一步失败，这里会补一次）。
func (m *Manager) cfNeedsRefreshLocked(cred Credential, now time.Time) bool {
	if cred.CfToken == "" {
		// 空 cf 令牌只在这种情况下主动补：本地有 cf 刷新令牌（登录后 /user 那步失败过）。
		// 老版本凭据文件里既没有 cf_token 也没有 cf_refresh_token，此时去调上游只会
		// 每次健康检查都打一发 401；留给 chat 请求报一条明确的上游错误更好。
		return cred.CfRefreshToken != ""
	}
	if cred.CfTokenExpiresAt.IsZero() {
		return false
	}
	return expiresWithin(now, cred.CfTokenExpiresAt, m.opts.RefreshMargin)
}

// statusForLocked 依据凭据推导状态字。
func (m *Manager) statusForLocked(now time.Time) Status {
	if !m.haveCred {
		return StatusUnauthenticated
	}
	if m.fromEnv {
		return StatusEnvironment
	}
	if m.cred.AccessTokenExpiresAt.IsZero() {
		return StatusAuthorized
	}
	if now.Unix() < m.cred.AccessTokenExpiresAt.Unix() {
		return StatusAuthorized
	}
	return StatusExpired
}

// expiresWithin 判断 at 是否已到或将在 margin 内到期。
//
// 为什么不直接用 time.Time.Before：凭据里的过期时间常常来自 time.Now().Add(...)，
// 自带单调时钟；而 macOS 的单调时钟在系统睡眠期间**不前进**。睡一小时后醒来，
// 30 分钟的 x_cf_token 在墙上时钟里早过期了，单调时钟却可能只走了几分钟，
// 于是自动续期被跳过，下一个上游请求直接 401。
// 统一按 Unix 墙钟比较，宁可早刷新一次，也不能拿着过期令牌去撞上游。
func expiresWithin(now, at time.Time, margin time.Duration) bool {
	if at.IsZero() {
		return false
	}
	return now.Unix() >= at.Unix()-int64(margin/time.Second)
}

// snapshotLocked 组装快照（调用方持锁）。
func (m *Manager) snapshotLocked() Snapshot {
	s := Snapshot{
		Status:           m.status,
		UserID:           m.cred.UserID,
		Account:          m.cred.Account,
		ExpiresAt:        m.cred.AccessTokenExpiresAt,
		RefreshExpiresAt: m.cred.RefreshTokenExpiresAt,
	}
	if m.lastErr != nil {
		s.LastError = m.lastErr.Error()
	}
	return s
}

// setError 记录刷新失败并把状态降级为 expired（未授权状态保持未授权）。
func (m *Manager) setError(err error) {
	m.mu.Lock()
	m.lastErr = err
	if m.haveCred {
		m.status = StatusExpired
	}
	userID := m.cred.UserID
	m.mu.Unlock()
	m.opts.Logger.Error("授权刷新失败", "err", err, "user_id_present", userID != "")
}

// formatTime 统一时间格式（零值输出空串，便于日志与前端判断"未知"）。
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
