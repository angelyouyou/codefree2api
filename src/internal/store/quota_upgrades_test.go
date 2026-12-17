// quota_upgrades_test.go 锁死额度升级流水的持久化行为：写入自增 id、
// 按 id 回填结果、最近记录的数量上限与时间倒序，以及 v3 迁移后的表可读。
package store

import (
	"testing"
	"time"
)

// TestRecordAndRecentQuotaUpgrades 验证写入返回 id、回填结果后能读回最新状态。
func TestRecordAndRecentQuotaUpgrades(t *testing.T) {
	st := newStore(t, nil)
	at := time.UnixMilli(1_700_000_000_000)
	id, err := st.RecordQuotaUpgrade(QuotaUpgradeEntry{
		At: at, FromLevel: "L4", ToLevel: "L5", Status: "PENDING_SYNC", Source: "console",
	})
	if err != nil || id == 0 {
		t.Fatalf("写入失败: id=%d err=%v", id, err)
	}
	if err := st.UpdateQuotaUpgradeResult(id, "APPLIED", "L5", "ok"); err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	got, err := st.RecentQuotaUpgrades(10)
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if len(got) != 1 || got[0].Status != "APPLIED" || got[0].FromLevel != "L4" || got[0].ToLevel != "L5" {
		t.Fatalf("记录 = %+v", got)
	}
}

// TestRecentQuotaUpgradesLimitAndOrder 验证 limit 生效且结果按时间倒序。
func TestRecentQuotaUpgradesLimitAndOrder(t *testing.T) {
	st := newStore(t, nil)
	for i := 0; i < 3; i++ {
		if _, err := st.RecordQuotaUpgrade(QuotaUpgradeEntry{At: time.UnixMilli(int64(i + 1)), Status: "FAILED"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.RecentQuotaUpgrades(2)
	if err != nil || len(got) != 2 {
		t.Fatalf("limit 失效: %v %d", err, len(got))
	}
	if !got[0].At.After(got[1].At) {
		t.Fatalf("未按时间倒序: %+v", got)
	}
}

// TestUpdateQuotaUpgradeMissingID 验证回填不存在的 id 时返回错误。
func TestUpdateQuotaUpgradeMissingID(t *testing.T) {
	st := newStore(t, nil)
	if err := st.UpdateQuotaUpgradeResult(999, "APPLIED", "L5", ""); err == nil {
		t.Fatal("不存在的 id 应报错")
	}
}

// TestQuotaUpgradesMigrationForward 验证迁移到 v3 后升级流水表可读。
func TestQuotaUpgradesMigrationForward(t *testing.T) {
	st := newStore(t, nil)
	assertSchemaVersion(t, st) // newStore 已应用 v3，且版本等于 currentSchemaVersion(3)
	if _, err := st.RecentQuotaUpgrades(1); err != nil {
		t.Fatalf("v3 表不可读: %v", err)
	}
}
