// quota_backend.go 把上游额度接进控制台：翻译成 api 层 DTO，并做一层短缓存。
//
// 为什么要缓存：概览页每次进入都会拉一次，而上游额度接口要走完整签名 + Bearer，
// 是"看的人多、数据变得慢"的典型。20 秒的 TTL 足够让页面觉得即时，又不至于把
// 上游当数据库刷；点「刷新」时前端带 force=1 直接穿透缓存。
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"codefree2api/internal/api"
	"codefree2api/internal/store"
	"codefree2api/internal/upstream"
)

// quotaCacheTTL 是额度快照的缓存时长。
//
// 额度按 5 小时 / 7 天窗口计数，秒级变化只可能发生在自己刚发完请求之后；
// 20 秒既能反映"我刚用掉一大截"，也不会让概览页的轮询打爆上游。
const quotaCacheTTL = 20 * time.Second

// QuotaUpgradeRecorder 是升级流水读写口（*store.Store 实现）。
//
// 抽成接口有两个目的：装配层不直接依赖 SQLite 细节；测试能用内存实现观察状态机，
// 不必为"升级编排"再搭一套数据库。
type QuotaUpgradeRecorder interface {
	RecordQuotaUpgrade(store.QuotaUpgradeEntry) (int64, error)
	UpdateQuotaUpgradeResult(id int64, status, toLevel, message string) error
	RecentQuotaUpgrades(limit int) ([]store.QuotaUpgradeEntry, error)
}

// 升级 PENDING_SYNC 时的轮询参数（字段化便于测试注入）。
//
// 上游对升级是"受理后异步生效"，快照不会立刻变；5 次 × 500ms 覆盖常见的同步延迟，
// 再多只会让控制台按钮长时间转圈——超时就如实返回 PENDING_SYNC，让前端继续轮询。
const (
	defaultUpgradePollAttempts = 5
	defaultUpgradePollDelay    = 500 * time.Millisecond
)

// quotaBackend 是 api.QuotaBackend 的实现。
type quotaBackend struct {
	client *upstream.Client
	ttl    time.Duration

	// rec 为 nil 时升级仍可用，只是不记流水（没有留档库的形态也能升级）。
	rec QuotaUpgradeRecorder
	// upgradeMu 只保护 upgrading 标志：升级是"同一时刻只允许一个"的操作，
	// 但网络请求本身不能被锁包住，否则并发页面会被一起卡死。
	upgradeMu    sync.Mutex
	upgrading    bool
	pollAttempts int
	pollDelay    time.Duration

	mu        sync.Mutex
	cached    api.QuotaSnapshot
	fetchedAt time.Time
	// lastGood 是最近一次带窗口数据的快照；降级响应缺窗口时用它回填，
	// 避免把"读不到"显示成"没有用量"。
	lastGood *api.QuotaSnapshot
}

// newQuotaBackend 构造无 recorder 的额度通道：升级可用，但不记流水。
func newQuotaBackend(client *upstream.Client) api.QuotaBackend {
	return newQuotaBackendWithRecorder(client, nil)
}

// newQuotaBackendWithRecorder 构造带升级流水的额度通道：记录每次升级尝试；client 为 nil 时返回 nil。
func newQuotaBackendWithRecorder(client *upstream.Client, rec QuotaUpgradeRecorder) api.QuotaBackend {
	if client == nil {
		return nil
	}
	return &quotaBackend{
		client:       client,
		ttl:          quotaCacheTTL,
		rec:          rec,
		pollAttempts: defaultUpgradePollAttempts,
		pollDelay:    defaultUpgradePollDelay,
	}
}

// Quota 返回额度快照；force 为真时跳过缓存。
//
// 并发下允许重复穿透（锁只保护缓存读写，不包住网络请求）：额度接口很轻，
// 与其让几个并发页面互相排队，不如各查一次——最坏情况是多打一次上游。
func (q *quotaBackend) Quota(ctx context.Context, force bool) (api.QuotaSnapshot, error) {
	if !force {
		q.mu.Lock()
		cached, at := q.cached, q.fetchedAt
		q.mu.Unlock()
		if !at.IsZero() && time.Since(at) < q.ttl {
			return cached, nil
		}
	}
	raw, err := q.client.FetchQuota(ctx)
	if err != nil {
		var apiErr *upstream.APIError
		if errors.As(err, &apiErr) && apiErr.Unauthorized() {
			return api.QuotaSnapshot{}, fmt.Errorf("%w：%v", api.ErrQuotaUnauthorized, err)
		}
		return api.QuotaSnapshot{}, err
	}
	snap := toQuotaSnapshot(raw, time.Now())
	return q.cacheSnapshot(snap), nil
}

// cacheSnapshot 在锁内更新缓存与"最近一次成功快照"。
//
// 上游降级时窗口字段为 null：能回填上次成功数据就回填，并标记 Stale / DataAt；
// 从未拿到过数据时保持窗口为空（前端显示占位，而不是伪造 0）。
func (q *quotaBackend) cacheSnapshot(snap api.QuotaSnapshot) api.QuotaSnapshot {
	q.mu.Lock()
	defer q.mu.Unlock()
	if hasWindowData(snap) {
		good := snap
		q.lastGood = &good
	} else {
		snap.Stale = true
		if q.lastGood != nil {
			snap.FiveHour, snap.SevenDay = q.lastGood.FiveHour, q.lastGood.SevenDay
			at := q.lastGood.FetchedAt
			snap.DataAt = &at
		}
	}
	q.cached, q.fetchedAt = snap, snap.FetchedAt
	return snap
}

// hasWindowData 报告本次响应是否真的带了窗口数据。
func hasWindowData(snap api.QuotaSnapshot) bool {
	return snap.FiveHour.Status != "" || snap.SevenDay.Status != ""
}

// Upgrade 执行一次等级升级：上游调用 → 落库 → 缓存/轮询。
//
// 先读一次旧快照是为了拿 from/to 等级给流水用；读失败不阻断升级（等级字段留空，
// 不能因为"记不清从哪来"就放弃用户主动发起的操作）。
// Upgrade 发起一次额度升级：同一时刻只允许一个请求打上游，避免重复升级与重复留痕。
func (q *quotaBackend) Upgrade(ctx context.Context) (api.QuotaUpgradeResult, error) {
	release, err := q.beginUpgrade()
	if err != nil {
		return api.QuotaUpgradeResult{}, err
	}
	defer release()

	before, _ := q.Quota(ctx, false)
	entry := store.QuotaUpgradeEntry{FromLevel: before.Level, ToLevel: before.NextLevel, Status: "PENDING_SYNC", Source: "console"}

	res, err := q.client.UpgradeQuota(ctx)
	if err != nil {
		return api.QuotaUpgradeResult{}, q.failUpgrade(entry, err)
	}

	entry.Status = res.Status
	id, _ := q.record(entry)
	if res.Status == "APPLIED" {
		return q.finishApplied(ctx, res.Quota, id, entry)
	}
	return q.pollUpgrade(ctx, before.Level, id)
}

// beginUpgrade 取得单飞闸门；返回的 release 必须由调用方 defer 执行。
func (q *quotaBackend) beginUpgrade() (func(), error) {
	q.upgradeMu.Lock()
	defer q.upgradeMu.Unlock()
	if q.upgrading {
		return nil, api.ErrUpgradeInProgress
	}
	q.upgrading = true
	return func() {
		q.upgradeMu.Lock()
		q.upgrading = false
		q.upgradeMu.Unlock()
	}, nil
}

// failUpgrade 记录失败流水，并把上游错误翻译成 api 自有错误。
func (q *quotaBackend) failUpgrade(entry store.QuotaUpgradeEntry, err error) error {
	entry.Status = "FAILED"
	entry.Message = err.Error()
	var qe *upstream.QuotaUpgradeError
	if errors.As(err, &qe) {
		entry.Reason, entry.Code, entry.RequestID = qe.Reason, qe.Code, qe.RequestID
	}
	// 失败也要留痕：用户点过一次却没记录，事后无从解释"为什么没升"。
	q.record(entry)
	if qe == nil {
		return err
	}
	if qe.Unauthorized() {
		return fmt.Errorf("%w：%v", api.ErrQuotaUnauthorized, err)
	}
	return &api.QuotaUpgradeFailedError{
		Status:  qe.Status,
		Code:    upgradeCodeFor(qe),
		Message: upgradeMessageFor(qe),
	}
}

// pollUpgrade 等待 PENDING_SYNC 生效：先取一次，再在两次尝试之间等待，直到等级变化或次数用尽。
// 基线为空时（升级前没读到等级）把首次成功快照当作基线，不算"变化"；否则会把首次轮询误判为已生效。
func (q *quotaBackend) pollUpgrade(ctx context.Context, baseline string, id int64) (api.QuotaUpgradeResult, error) {
	for i := 0; i < q.pollAttempts; i++ {
		if applied, ok := q.pollOnce(ctx, &baseline, id); ok {
			return applied, nil
		}
		if i < q.pollAttempts-1 && q.pollDelay > 0 {
			select {
			case <-ctx.Done():
				return api.QuotaUpgradeResult{Status: "PENDING_SYNC"}, ctx.Err()
			case <-time.After(q.pollDelay):
			}
		}
	}
	return q.pendingUpgrade(ctx)
}

// pollOnce 抓一次额度；命中新等级时把流水回填为 APPLIED。
func (q *quotaBackend) pollOnce(ctx context.Context, baseline *string, id int64) (api.QuotaUpgradeResult, bool) {
	snap, err := q.fetchAndCache(ctx)
	if err != nil {
		return api.QuotaUpgradeResult{}, false
	}
	if *baseline == "" {
		*baseline = snap.Level
		return api.QuotaUpgradeResult{}, false
	}
	if snap.Level == *baseline {
		return api.QuotaUpgradeResult{}, false
	}
	q.update(id, "APPLIED", snap.Level, "")
	return api.QuotaUpgradeResult{Status: "APPLIED", Quota: &snap}, true
}

// pendingUpgrade 返回 PENDING_SYNC；尽力带回当前快照，失败时保持无快照而不是伪造空值。
func (q *quotaBackend) pendingUpgrade(ctx context.Context) (api.QuotaUpgradeResult, error) {
	snap, err := q.Quota(ctx, true)
	if err != nil {
		return api.QuotaUpgradeResult{Status: "PENDING_SYNC"}, nil
	}
	return api.QuotaUpgradeResult{Status: "PENDING_SYNC", Quota: &snap}, nil
}

// finishApplied 把上游已确认的新额度写进缓存，并回填流水。
func (q *quotaBackend) finishApplied(ctx context.Context, raw *upstream.Quota, id int64, entry store.QuotaUpgradeEntry) (api.QuotaUpgradeResult, error) {
	var snap api.QuotaSnapshot
	if raw != nil {
		snap = q.cacheSnapshot(toQuotaSnapshot(raw, time.Now()))
	} else {
		var err error
		snap, err = q.fetchAndCache(ctx)
		if err != nil {
			q.update(id, "FAILED", entry.ToLevel, err.Error())
			return api.QuotaUpgradeResult{}, err
		}
	}
	q.update(id, "APPLIED", snap.Level, "")
	return api.QuotaUpgradeResult{Status: "APPLIED", Quota: &snap}, nil
}

// fetchAndCache 拉一次快照并写入缓存，供升级后的轮询复用。
func (q *quotaBackend) fetchAndCache(ctx context.Context) (api.QuotaSnapshot, error) {
	raw, err := q.client.FetchQuota(ctx)
	if err != nil {
		return api.QuotaSnapshot{}, err
	}
	snap := toQuotaSnapshot(raw, time.Now())
	return q.cacheSnapshot(snap), nil
}

// record 写一条流水；没有 recorder 时不影响升级主流程。
func (q *quotaBackend) record(e store.QuotaUpgradeEntry) (int64, error) {
	if q.rec == nil {
		return 0, nil
	}
	return q.rec.RecordQuotaUpgrade(e)
}

// update 回填流水最终状态；id 为 0 表示当初没记上，直接跳过。
func (q *quotaBackend) update(id int64, status, toLevel, msg string) {
	if q.rec == nil || id == 0 {
		return
	}
	_ = q.rec.UpdateQuotaUpgradeResult(id, status, toLevel, msg)
}

// UpgradeHistory 返回升级流水；没有 recorder 时返回空（而不是报错）。
func (q *quotaBackend) UpgradeHistory(_ context.Context, limit int) ([]api.QuotaUpgradeRecord, error) {
	if q.rec == nil {
		return nil, nil
	}
	entries, err := q.rec.RecentQuotaUpgrades(limit)
	if err != nil {
		return nil, err
	}
	out := make([]api.QuotaUpgradeRecord, 0, len(entries))
	for _, e := range entries {
		out = append(out, api.QuotaUpgradeRecord{
			FromLevel: e.FromLevel, ToLevel: e.ToLevel, Status: e.Status,
			Reason: e.Reason, Message: e.Message, CreatedAt: e.At,
		})
	}
	return out, nil
}

// upgradeCodeFor / upgradeMessageFor 把上游 reason 翻成稳定 code 与中文文案。
//
// 前端只认这几个稳定 code，不直接展示上游 code——上游改名时提示不该跟着坏。
func upgradeCodeFor(e *upstream.QuotaUpgradeError) string {
	if e.Status == http.StatusConflict {
		return "upgrade_not_available"
	}
	return "upgrade_unavailable"
}

func upgradeMessageFor(e *upstream.QuotaUpgradeError) string {
	if e.Message != "" {
		return e.Message
	}
	return "当前不满足升级条件"
}

// toQuotaSnapshot 把上游结构翻成控制台 DTO。
func toQuotaSnapshot(q *upstream.Quota, now time.Time) api.QuotaSnapshot {
	snap := api.QuotaSnapshot{
		Level:          quotaLevelName(q.Level),
		VIP:            q.VIP,
		Status:         q.Status,
		Reason:         q.Reason,
		FiveHour:       toQuotaWindowSnapshot(q.FiveHour),
		SevenDay:       toQuotaWindowSnapshot(q.SevenDay),
		WorkTimeZone:   q.WorkTime.TimeZone,
		WorkStart:      q.WorkTime.StartTime,
		WorkEnd:        q.WorkTime.EndTime,
		CanUpgrade:     q.CanUpgrade,
		NextUpgradeAt:  formatQuotaTime(q.NextUpgradeAt),
		GradingPending: q.GradingPending,
		FetchedAt:      now,
	}
	if q.NextLevel != nil {
		snap.NextLevel = quotaLevelName(*q.NextLevel)
	}
	return snap
}

// toQuotaWindowSnapshot 翻译单个窗口。
func toQuotaWindowSnapshot(w upstream.QuotaWindow) api.QuotaWindowSnapshot {
	return api.QuotaWindowSnapshot{
		Period:         w.Period,
		Status:         w.Status,
		Used:           w.Used,
		Limit:          w.Limit,
		UsagePercent:   w.UsagePercent,
		WarningPercent: w.WarningPercent,
		StartedAt:      formatQuotaTime(w.StartedAt),
		ResetAt:        formatQuotaTime(w.ResetAt),
	}
}

// quotaLevelName 优先用展示名，没有就退回等级标识。
func quotaLevelName(l upstream.QuotaLevel) string {
	if l.DisplayName != "" {
		return l.DisplayName
	}
	return l.Level
}

// formatQuotaTime 把时刻格式化成 RFC3339（秒级足够），nil 返回空串。
func formatQuotaTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}
