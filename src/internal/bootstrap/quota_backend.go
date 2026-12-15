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
	"sync"
	"time"

	"codefree2api/internal/api"
	"codefree2api/internal/upstream"
)

// quotaCacheTTL 是额度快照的缓存时长。
//
// 额度按 5 小时 / 7 天窗口计数，秒级变化只可能发生在自己刚发完请求之后；
// 20 秒既能反映"我刚用掉一大截"，也不会让概览页的轮询打爆上游。
const quotaCacheTTL = 20 * time.Second

// quotaBackend 是 api.QuotaBackend 的实现。
type quotaBackend struct {
	client *upstream.Client
	ttl    time.Duration

	mu        sync.Mutex
	cached    api.QuotaSnapshot
	fetchedAt time.Time
}

// newQuotaBackend 构造额度通道；client 为 nil 时返回 nil（页面显示"先授权"）。
func newQuotaBackend(client *upstream.Client) api.QuotaBackend {
	if client == nil {
		return nil
	}
	return &quotaBackend{client: client, ttl: quotaCacheTTL}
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
	q.mu.Lock()
	q.cached, q.fetchedAt = snap, snap.FetchedAt
	q.mu.Unlock()
	return snap, nil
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
