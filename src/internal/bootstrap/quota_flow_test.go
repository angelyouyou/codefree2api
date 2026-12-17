// quota_flow_test.go 覆盖额度升级的端到端链路：真实上游客户端 → bootstrap 编排 → SQLite 流水。
//
// 单元用例用内存 recorder 观察状态机；这里换成真实 *store.Store，确认"升级成功"与
// "再次升级冲突"两条路径最终都落到 quota_upgrades 表，且历史读数与前端展示一致。
package bootstrap

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"codefree2api/internal/api"
	"codefree2api/internal/store"
	"codefree2api/internal/upstream"
)

// TestUpgradeIntegrationPersistsRow 验证全链路：L5 升到 L6 落 APPLIED，再次升级 409 落 FAILED。
//
// 假上游在被成功升级后把快照切成 L6，模拟"授理后立即生效"；第二次 POST 返回 409，
// 断言最新流水翻成 FAILED，证明失败也能留痕。
func TestUpgradeIntegrationPersistsRow(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "archive.db"), nil)
	if err != nil {
		t.Fatalf("建库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var upgraded int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == upstream.QuotaUpgradePath {
			if atomic.LoadInt32(&upgraded) == 1 {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"code":"AI_QUOTA_UPGRADE_NOT_AVAILABLE","message":"当前不满足升级条件","reason":"LEVEL_NOT_USER_UPGRADABLE"}`))
				return
			}
			atomic.StoreInt32(&upgraded, 1)
			_, _ = w.Write([]byte(`{"status":"APPLIED","quota":` + quotaBody("L6") + `}`))
			return
		}
		if atomic.LoadInt32(&upgraded) == 1 {
			_, _ = w.Write([]byte(quotaBody("L6")))
			return
		}
		_, _ = w.Write([]byte(quotaBody("L5")))
	}))
	t.Cleanup(srv.Close)

	qb := newQuotaBackendWithRecorder(newUpstreamTestClient(t, srv.URL), st)
	up := qb.(api.QuotaUpgrader)

	if _, err := up.Upgrade(context.Background()); err != nil {
		t.Fatalf("首次升级失败: %v", err)
	}
	// 传 force=true 强制回源，绕过快照缓存，确认假上游此刻确已切到 L6。
	snap, err := qb.Quota(context.Background(), true)
	if err != nil || snap.Level != "L6" {
		t.Fatalf("升级后额度 = %+v err=%v，期望 L6", snap, err)
	}

	entries, err := st.RecentQuotaUpgrades(10)
	if err != nil || len(entries) != 1 {
		t.Fatalf("流水 = %+v err=%v，期望 1 条", entries, err)
	}
	if entries[0].Status != "APPLIED" || entries[0].FromLevel != "L5" || entries[0].ToLevel != "L6" {
		t.Fatalf("首条流水 = %+v，期望 APPLIED L5→L6", entries[0])
	}

	_, err = up.Upgrade(context.Background())
	var failed *api.QuotaUpgradeFailedError
	if !errors.As(err, &failed) || failed.Status != http.StatusConflict {
		t.Fatalf("第二次升级应返回 409 翻译错误，实际 %v", err)
	}

	entries, err = st.RecentQuotaUpgrades(10)
	if err != nil || len(entries) != 2 {
		t.Fatalf("流水 = %+v err=%v，期望 2 条", entries, err)
	}
	// 断言最新一条流水保留了失败原因与升级前等级，证明 409 拒绝也完整留痕。
	if entries[0].Status != "FAILED" || entries[0].Reason != "LEVEL_NOT_USER_UPGRADABLE" || entries[0].FromLevel != "L6" {
		t.Fatalf("最新流水 = %+v，期望 FAILED / LEVEL_NOT_USER_UPGRADABLE / L6", entries[0])
	}
}
