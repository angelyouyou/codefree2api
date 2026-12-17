// quota_backend_upgrade_test.go 覆盖升级编排：上游调用 → 落库 → 缓存/失败翻译。
//
// 用内存 recorder 观察"流水写了什么"，而不是断言 SQLite 细节：
// 装配层的职责是把状态机走对，持久化本身由 store 包自己的测试守住。

package bootstrap

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"codefree2api/internal/api"
	"codefree2api/internal/store"
	"codefree2api/internal/upstream"
)

// memRecorder 是 QuotaUpgradeRecorder 的内存实现，id 用 1 起的自增序号。
type memRecorder struct {
	mu      sync.Mutex
	entries []store.QuotaUpgradeEntry
	nextID  int64
}

// RecordQuotaUpgrade 追加一条流水并分配自增 id；At 用 id 充当序号，便于断言顺序。
func (m *memRecorder) RecordQuotaUpgrade(e store.QuotaUpgradeEntry) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	e.At = time.UnixMilli(m.nextID)
	m.entries = append(m.entries, e)
	return m.nextID, nil
}

// UpdateQuotaUpgradeResult 按 id 回填状态；id 不存在时返回错误，模拟真实 store 语义。
func (m *memRecorder) UpdateQuotaUpgradeResult(id int64, status, toLevel, msg string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.entries {
		if int64(i+1) == id {
			m.entries[i].Status, m.entries[i].ToLevel, m.entries[i].Message = status, toLevel, msg
			return nil
		}
	}
	return errors.New("not found")
}

// RecentQuotaUpgrades 返回流水副本，避免调用方与测试的锁外修改互相影响。
func (m *memRecorder) RecentQuotaUpgrades(int) ([]store.QuotaUpgradeEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]store.QuotaUpgradeEntry(nil), m.entries...), nil
}

// quotaBody 生成一个最小可解析的额度响应；level 决定等级展示名。
func quotaBody(level string) string {
	return `{"level":{"level":"` + level + `","displayName":"` + level + `"},"vip":false,
	"quotaStatus":"ACTIVE","statusReason":null,
	"fiveHour":{"status":"ACTIVE","used":0,"limit":1,"usagePercent":0,"warningPercent":70},
	"sevenDay":{"status":"ACTIVE","used":0,"limit":1,"usagePercent":0,"warningPercent":70},
	"quotaWorkTime":{"timeZone":"Asia/Shanghai","startTime":"08:30","endTime":"17:30"},
	"gradingPending":false,"canUpgrade":false,"nextLevel":null,"nextUpgradeAt":null}`
}

// newUpgradeServer 起一个假上游并返回指向它的真实客户端（复用 bootstrap 测试辅助）。
func newUpgradeServer(t *testing.T, handler http.HandlerFunc) *upstream.Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return newUpstreamTestClient(t, srv.URL)
}

// APPLIED 时结果要带新额度，且流水状态回填为 APPLIED。
func TestUpgradeAppliedUpdatesCacheAndRecords(t *testing.T) {
	client := newUpgradeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == upstream.QuotaUpgradePath {
			_, _ = w.Write([]byte(`{"status":"APPLIED","quota":` + quotaBody("L5") + `}`))
			return
		}
		_, _ = w.Write([]byte(quotaBody("L4")))
	})
	rec := &memRecorder{}
	qb := newQuotaBackendWithRecorder(client, rec)
	up := qb.(api.QuotaUpgrader)

	res, err := up.Upgrade(context.Background())
	if err != nil {
		t.Fatalf("升级失败: %v", err)
	}
	if res.Status != "APPLIED" || res.Quota == nil || res.Quota.Level != "L5" {
		t.Fatalf("结果 = %+v", res)
	}
	got, _ := rec.RecentQuotaUpgrades(10)
	if len(got) != 1 || got[0].Status != "APPLIED" {
		t.Fatalf("流水 = %+v", got)
	}
}

// 409 要翻译成 QuotaUpgradeFailedError，同时把 reason 落进流水（便于排障）。
func TestUpgradeConflictRecordsFailed(t *testing.T) {
	client := newUpgradeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == upstream.QuotaUpgradePath {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"code":"AI_QUOTA_UPGRADE_NOT_AVAILABLE","message":"当前不满足升级条件","reason":"LEVEL_NOT_USER_UPGRADABLE"}`))
			return
		}
		_, _ = w.Write([]byte(quotaBody("L4")))
	})
	rec := &memRecorder{}
	up := newQuotaBackendWithRecorder(client, rec).(api.QuotaUpgrader)

	_, err := up.Upgrade(context.Background())
	var failed *api.QuotaUpgradeFailedError
	if !errors.As(err, &failed) || failed.Status != http.StatusConflict {
		t.Fatalf("错误 = %v", err)
	}
	got, _ := rec.RecentQuotaUpgrades(10)
	if len(got) != 1 || got[0].Status != "FAILED" || got[0].Reason != "LEVEL_NOT_USER_UPGRADABLE" {
		t.Fatalf("流水 = %+v", got)
	}
}
