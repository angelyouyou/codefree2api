// store_test.go 覆盖留档库的关键行为：建库与迁移、损坏库的可读报错、
// 链式留档与级联删除（TC-STO-02）、keyset 分页（TC-STO-01）、
// 过期清理、请求摘要与用量聚合、并发写。
//
// 所有用例都在 t.TempDir() 内建库，互不干扰，也不碰真实数据目录。

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// newStore 在临时目录建库，并在用例结束时关闭。
func newStore(t *testing.T, now func() time.Time) *Store {
	t.Helper()
	s, err := openWithClock(filepath.Join(t.TempDir(), "gateway.db"), nil, now)
	if err != nil {
		t.Fatalf("打开留档库失败: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// assertSchemaTables 断言建库后四张业务表 + schema_migrations 都在。
func assertSchemaTables(t *testing.T, s *Store) {
	t.Helper()
	var tables int
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN
		('schema_migrations','responses','supported_models','model_aliases','requests')`).Scan(&tables); err != nil {
		t.Fatalf("统计表失败: %v", err)
	}
	if tables != 5 {
		t.Fatalf("应有 5 张表，实际 %d", tables)
	}
}

// assertSchemaVersion 断言库内记录的版本等于 currentSchemaVersion。
func assertSchemaVersion(t *testing.T, s *Store) {
	t.Helper()
	var version int
	if err := s.db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatalf("读取版本失败: %v", err)
	}
	if version != currentSchemaVersion {
		t.Fatalf("结构版本应为 %d，实际 %d", currentSchemaVersion, version)
	}
}

// assertWALJournal 断言 journal_mode 为 WAL。
func assertWALJournal(t *testing.T, s *Store) {
	t.Helper()
	var journal string
	if err := s.db.QueryRow(`PRAGMA journal_mode`).Scan(&journal); err != nil {
		t.Fatalf("读取 journal_mode 失败: %v", err)
	}
	if !strings.EqualFold(journal, "wal") {
		t.Fatalf("应为 WAL 模式，实际 %q", journal)
	}
}

// assertForeignKeysOn 断言外键开启（级联删除的前提）。
func assertForeignKeysOn(t *testing.T, s *Store) {
	t.Helper()
	var fk int
	if err := s.db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil {
		t.Fatalf("读取 foreign_keys 失败: %v", err)
	}
	if fk != 1 {
		t.Fatal("外键必须开启，否则级联删除失效（TC-STO-02）")
	}
}

// assertDatabaseFileUsable 断言库文件存在且可 Ping 通。
func assertDatabaseFileUsable(t *testing.T, s *Store) {
	t.Helper()
	if _, err := os.Stat(s.Path()); err != nil {
		t.Fatalf("库文件应存在: %v", err)
	}
	// 目录 0700 / 文件由 SQLite 创建（Windows 上权限位不体现，故只断言存在）。
	if err := s.Ping(context.Background()); err != nil {
		t.Fatalf("Ping 失败: %v", err)
	}
}

// 建库后四张表都在，结构版本为最新，且 PRAGMA 符合设计（WAL + 外键）。
func TestOpenCreatesSchemaAndPragmas(t *testing.T) {
	s := newStore(t, nil)
	assertSchemaTables(t, s)
	assertSchemaVersion(t, s)
	assertWALJournal(t, s)
	assertForeignKeysOn(t, s)
	assertDatabaseFileUsable(t, s)
}

// 损坏的库必须给出可操作的中文错误，而不是 panic 或含糊的驱动报错（TC-OPS-02）。
func TestOpenReportsCorruptDatabase(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "broken.db")
	if err := os.WriteFile(path, []byte("这不是 SQLite 数据库，只是一段文本"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, nil)
	if err == nil {
		_ = s.db.Close()
		t.Fatal("损坏的库必须打开失败")
	}
	if !errors.Is(err, ErrCorrupt) {
		t.Errorf("应可用 errors.Is 判定为 ErrCorrupt：%v", err)
	}
	for _, want := range []string{"留档库", "改名", "重建"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("错误信息缺少修复指引 %q：%v", want, err)
		}
	}
}

// 目录不可创建时也要有可读错误。
func TestOpenReportsUnwritablePath(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(filepath.Join(blocker, "sub", "gateway.db"), nil); err == nil {
		t.Fatal("目录不可创建时应失败")
	}
	if _, err := Open("   ", nil); err == nil {
		t.Fatal("空路径应失败")
	}
}

// seedChain 写入 r1→r2→r3 的链式留档（时间递增），返回基准时间。
func seedChain(t *testing.T, s *Store) time.Time {
	t.Helper()
	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	ids := []string{"r1", "r2", "r3"}
	for i, id := range ids {
		prev := ""
		if i > 0 {
			prev = ids[i-1]
		}
		err := s.Put(StoredResponse{
			ID:                 id,
			CreatedAt:          base.Add(time.Duration(i) * time.Second),
			Model:              "srdcloud-chat",
			RequestJSON:        fmt.Sprintf(`{"turn":%d}`, i+1),
			ResponseJSON:       fmt.Sprintf(`{"id":%q}`, id),
			PreviousResponseID: prev,
		})
		if err != nil {
			t.Fatalf("写入 %s 失败: %v", id, err)
		}
	}
	return base
}

// assertGetRoundTrip 断言 Get 返回的字段与写入一致。
func assertGetRoundTrip(t *testing.T, s *Store, base time.Time) {
	t.Helper()
	got, ok, err := s.Get("r2")
	if err != nil || !ok {
		t.Fatalf("Get r2 失败: ok=%v err=%v", ok, err)
	}
	if got.Model != "srdcloud-chat" || got.PreviousResponseID != "r1" || !got.CreatedAt.Equal(base.Add(time.Second)) {
		t.Fatalf("Get 往返字段不符: %+v", got)
	}
}

// assertChainOldestToNewest 断言 Chain 由老到新，且缺失 id 返回空切片而非错误。
func assertChainOldestToNewest(t *testing.T, s *Store) {
	t.Helper()
	chain, err := s.Chain("r3")
	if err != nil {
		t.Fatalf("Chain 失败: %v", err)
	}
	if len(chain) != 3 || chain[0].ID != "r1" || chain[1].ID != "r2" || chain[2].ID != "r3" {
		t.Fatalf("链序应由老到新，实际 %+v", chain)
	}

	// 缺失的 id：Chain 返回空切片而不是错误（调用方按"未找到"处理）。
	if c, err := s.Chain("nope"); err != nil || len(c) != 0 {
		t.Fatalf("不存在的链应返回空: %v %v", c, err)
	}
}

// assertCascadeDeleted 断言删除链首后子孙全部消失。
func assertCascadeDeleted(t *testing.T, s *Store) {
	t.Helper()
	// 删除链首 → 子孙全部消失（由外键级联保证）。
	if err := s.Delete("r1"); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	for _, id := range []string{"r1", "r2", "r3"} {
		if _, ok, err := s.Get(id); err != nil {
			t.Fatalf("Get %s 出错: %v", id, err)
		} else if ok {
			t.Fatalf("删父后 %s 仍存在，级联失效", id)
		}
	}
}

// 链式留档：Put/Get 往返、Chain 由老到新、删父级联删子孙（TC-STO-02）。
func TestChainAndCascadeDelete(t *testing.T) {
	s := newStore(t, nil)
	base := seedChain(t, s)
	assertGetRoundTrip(t, s, base)
	assertChainOldestToNewest(t, s)
	assertCascadeDeleted(t, s)
}

// Put 同 id 幂等覆盖，不留重复行。
func TestPutIsIdempotent(t *testing.T) {
	s := newStore(t, nil)
	for i := 0; i < 3; i++ {
		if err := s.Put(StoredResponse{ID: "same", Model: fmt.Sprintf("m%d", i)}); err != nil {
			t.Fatalf("写入失败: %v", err)
		}
	}
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM responses WHERE id='same'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("同 id 应只有 1 行，实际 %d", n)
	}
	got, _, _ := s.Get("same")
	if got.Model != "m2" {
		t.Fatalf("应保留最后一次写入，实际 %q", got.Model)
	}
	if err := s.Put(StoredResponse{}); err == nil {
		t.Fatal("空 id 应被拒绝")
	}
}

// seedPagedResponses 写入 total 条留档，每 4 条共享同一毫秒（压测复合游标）。
func seedPagedResponses(t *testing.T, s *Store, total int) {
	t.Helper()
	base := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	for i := 0; i < total; i++ {
		// 故意让 4 条共享同一毫秒，验证 (created_at, id) 复合游标不会漏/重。
		created := base.Add(time.Duration(i/4) * time.Millisecond)
		if err := s.Put(StoredResponse{ID: fmt.Sprintf("r%03d", i), CreatedAt: created}); err != nil {
			t.Fatalf("写入失败: %v", err)
		}
	}
}

// collectAllPages 逐页取完并记录每页大小与各 id 的出现次数。
func collectAllPages(t *testing.T, s *Store, pageSize int) (sizes []int, seen map[string]int) {
	t.Helper()
	seen = map[string]int{}
	cursor := ""
	for page := 0; page < 10; page++ {
		items, next, err := s.ListResponses(pageSize, cursor)
		if err != nil {
			t.Fatalf("第 %d 页失败: %v", page+1, err)
		}
		sizes = append(sizes, len(items))
		for _, it := range items {
			seen[it.ID]++
		}
		if next == "" {
			break
		}
		cursor = next
	}
	return sizes, seen
}

// assertPageSizesAndCoverage 断言分页为 50/50/20，且每条恰好出现一次。
func assertPageSizesAndCoverage(t *testing.T, sizes []int, seen map[string]int, total int) {
	t.Helper()
	if len(sizes) != 3 || sizes[0] != 50 || sizes[1] != 50 || sizes[2] != 20 {
		t.Fatalf("分页应为 50/50/20，实际 %v", sizes)
	}
	if len(seen) != total {
		t.Fatalf("应覆盖 %d 条，实际 %d", total, len(seen))
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("%s 出现 %d 次（游标重复）", id, n)
		}
	}
}

// assertNewestFirstAndCursorValidation 断言时间倒序与游标校验。
func assertNewestFirstAndCursorValidation(t *testing.T, s *Store) {
	t.Helper()
	// 顺序必须是时间倒序。
	first, _, err := s.ListResponses(1, "")
	if err != nil || len(first) != 1 {
		t.Fatalf("取首条失败: %v", err)
	}
	if first[0].ID != "r119" {
		t.Fatalf("最新一条应为 r119，实际 %s", first[0].ID)
	}

	// 非法游标要报错（由 API 层转 400），不能静默返回第一页。
	if _, _, err := s.ListResponses(10, "!!!not-base64!!!"); err == nil {
		t.Fatal("非法游标应报错")
	}
	if _, _, err := s.ListResponses(10, encodeCursor(0, "x")); err != nil {
		t.Fatalf("合法游标不应报错: %v", err)
	}
}

// keyset 分页：120 条 → 50/50/20 三页，无重复无漏项（TC-STO-01）。
func TestListResponsesPagination(t *testing.T) {
	s := newStore(t, nil)
	const total = 120
	seedPagedResponses(t, s, total)
	sizes, seen := collectAllPages(t, s, 50)
	assertPageSizesAndCoverage(t, sizes, seen, total)
	assertNewestFirstAndCursorValidation(t, s)
}

// 搜索按 ID/模型子串命中，且 LIKE 通配符按普通字符处理。
func TestSearchResponses(t *testing.T) {
	s := newStore(t, nil)
	base := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	for i, row := range []StoredResponse{
		{ID: "resp_alpha", Model: "glm-5.3"},
		{ID: "resp_beta", Model: "qwen-3"},
		{ID: "resp_100%", Model: "glm-5.3"},
	} {
		row.CreatedAt = base.Add(time.Duration(i) * time.Second)
		if err := s.Put(row); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		query string
		want  []string
	}{
		{"alpha", []string{"resp_alpha"}},
		{"GLM-5.3", []string{"resp_100%", "resp_alpha"}},
		{"100%", []string{"resp_100%"}},
	}
	for _, c := range cases {
		got, err := s.SearchResponses(10, c.query)
		if err != nil {
			t.Fatalf("搜索 %q 失败：%v", c.query, err)
		}
		if len(got) != len(c.want) {
			t.Fatalf("搜索 %q 期望 %d 条，实际 %d：%v", c.query, len(c.want), len(got), got)
		}
		for i, id := range c.want {
			if got[i].ID != id {
				t.Fatalf("搜索 %q 第 %d 条应为 %s，实际 %s", c.query, i, id, got[i].ID)
			}
		}
	}
}

// 过期清理只删老数据，且返回删除条数。
func TestCleanupRemovesOnlyExpired(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	s := newStore(t, func() time.Time { return now })

	old := StoredResponse{ID: "old", CreatedAt: now.Add(-200 * time.Hour)}
	fresh := StoredResponse{ID: "fresh", CreatedAt: now.Add(-time.Hour)}
	if err := s.Put(old); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(fresh); err != nil {
		t.Fatal(err)
	}

	n, err := s.Cleanup(context.Background(), 168*time.Hour)
	if err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("应删除 1 条，实际 %d", n)
	}
	if _, ok, _ := s.Get("old"); ok {
		t.Fatal("过期记录应被删除")
	}
	if _, ok, _ := s.Get("fresh"); !ok {
		t.Fatal("未过期记录必须保留")
	}
	if _, err := s.Cleanup(context.Background(), 0); err == nil {
		t.Fatal("非正保留时长应被拒绝")
	}
}

// seedRequestRecords 写入三条请求摘要，并用同 id 覆盖 q3（模拟重试）。
func seedRequestRecords(t *testing.T, s *Store) {
	t.Helper()
	base := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	recs := []RequestRecord{
		{ID: "q1", TS: base, API: "chat", Model: "m-a", Status: 200, LatencyMS: 120, PromptTokens: 10, CompletionTokens: 20},
		{ID: "q2", TS: base.Add(time.Second), API: "chat", Model: "m-a", Status: 200, LatencyMS: 150, PromptTokens: 5, CompletionTokens: 7},
		{ID: "q3", TS: base.Add(2 * time.Second), API: "anthropic", Model: "m-b", Status: 502, LatencyMS: 40, Error: "上游 502"},
	}
	for _, r := range recs {
		if err := s.RecordRequest(r); err != nil {
			t.Fatalf("记录失败: %v", err)
		}
	}
	// 同 id 覆盖（重试场景）不应产生重复行。
	if err := s.RecordRequest(RequestRecord{ID: "q3", TS: base.Add(3 * time.Second), API: "anthropic", Model: "m-b", Status: 200}); err != nil {
		t.Fatal(err)
	}
}

// assertRequestHistoryNewestFirst 断言历史按时间倒序取 2 条，且覆盖写入生效。
func assertRequestHistoryNewestFirst(t *testing.T, s *Store) {
	t.Helper()
	hist, err := s.RequestHistory(2)
	if err != nil {
		t.Fatalf("历史查询失败: %v", err)
	}
	if len(hist) != 2 || hist[0].ID != "q3" || hist[1].ID != "q2" {
		t.Fatalf("历史应按时间倒序取 2 条，实际 %+v", hist)
	}
	if hist[0].Status != 200 {
		t.Fatalf("覆盖写入未生效: %+v", hist[0])
	}
}

// assertUsageMA 断言 m-a 的请求数与 token 聚合。
func assertUsageMA(t *testing.T, got ModelUsage) {
	t.Helper()
	if got.Model != "m-a" || got.Requests != 2 || got.PromptTokens != 15 || got.CompletionTokens != 27 {
		t.Fatalf("m-a 聚合不符: %+v", got)
	}
}

// assertUsageMB 断言 m-b 的请求数聚合。
func assertUsageMB(t *testing.T, got ModelUsage) {
	t.Helper()
	if got.Model != "m-b" || got.Requests != 1 {
		t.Fatalf("m-b 聚合不符: %+v", got)
	}
}

// assertModelUsageAggregates 断言按模型聚合的条数与各模型用量。
func assertModelUsageAggregates(t *testing.T, s *Store) {
	t.Helper()
	usage, err := s.ModelUsage()
	if err != nil {
		t.Fatalf("用量聚合失败: %v", err)
	}
	if len(usage) != 2 {
		t.Fatalf("应有 2 个模型，实际 %+v", usage)
	}
	assertUsageMA(t, usage[0])
	assertUsageMB(t, usage[1])
}

// 请求摘要、历史与用量聚合。
func TestRequestHistoryAndUsage(t *testing.T) {
	s := newStore(t, nil)
	seedRequestRecords(t, s)
	assertRequestHistoryNewestFirst(t, s)
	assertModelUsageAggregates(t, s)
	if err := s.RecordRequest(RequestRecord{}); err == nil {
		t.Fatal("空 id 应被拒绝")
	}
}

// 并发写不应因锁竞争失败（WAL + busy_timeout）。
func TestConcurrentWrites(t *testing.T) {
	s := newStore(t, nil)
	const workers, per = 8, 25
	var wg sync.WaitGroup
	errCh := make(chan error, workers)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < per; i++ {
				id := fmt.Sprintf("w%d-%d", w, i)
				if err := s.Put(StoredResponse{ID: id, Model: "m"}); err != nil {
					errCh <- err
					return
				}
				if err := s.RecordRequest(RequestRecord{ID: id, Model: "m", Status: 200}); err != nil {
					errCh <- err
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("并发写失败: %v", err)
	}

	var responses, requests int
	if err := s.db.QueryRow(`SELECT count(*) FROM responses`).Scan(&responses); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM requests`).Scan(&requests); err != nil {
		t.Fatal(err)
	}
	if responses != workers*per || requests != workers*per {
		t.Fatalf("应有 %d 条，实际 responses=%d requests=%d", workers*per, responses, requests)
	}
}

// 关闭后继续用会返回错误而不是 panic；重复关闭安全。
func TestCloseIsSafe(t *testing.T) {
	s := newStore(t, nil)
	if err := s.Close(); err != nil {
		t.Fatalf("关闭失败: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("重复关闭应安全: %v", err)
	}
	if err := s.Ping(context.Background()); err == nil {
		t.Fatal("关闭后 Ping 应报错")
	}
}

// 版本高于程序支持时必须拒绝启动（防止新版库被旧程序写坏）。
func TestMigrateRejectsNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "future.db")
	s, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES(?, 0)`, currentSchemaVersion+5); err != nil {
		t.Fatalf("伪造版本失败: %v", err)
	}
	_ = s.db.Close()

	if _, err := Open(path, nil); err == nil {
		t.Fatal("库版本高于程序时应拒绝打开")
	} else if !strings.Contains(err.Error(), "高于本程序支持") {
		t.Errorf("错误信息应说明版本不兼容：%v", err)
	}
}

// DSN 必须能被驱动解析（Windows 盘符 + 反斜杠是常见坑）。
func TestDSNIsUsableOnThisPlatform(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub dir", "gateway.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, nil)
	if err != nil {
		t.Fatalf("含空格路径应可用: %v", err)
	}
	defer func() { _ = s.Close() }()
	if err := s.Put(StoredResponse{ID: "x"}); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
}

// withExtraMigration 临时把结构版本推到 baseVersion+1 并注入一条迁移，返回还原函数。
//
// 为什么要这么绕：currentSchemaVersion 目前是 1，migrate 的"逐版本执行"循环永远只走
// "从 0 建到 1"这一条路径，**前向升级分支在生产里从未被执行过**。等到真改表那天才发现
// 路径不通（或回滚不干净）是最糟的时机，所以在测试里演练一遍。
func withExtraMigration(t *testing.T, sql string) func() {
	t.Helper()
	baseVersion, baseMigrations := currentSchemaVersion, migrations
	next := append([]string{}, baseMigrations...)
	next = append(next, sql)
	migrations, currentSchemaVersion = next, baseVersion+1
	restored := false
	restore := func() {
		if restored {
			return
		}
		restored = true
		migrations, currentSchemaVersion = baseMigrations, baseVersion
	}
	t.Cleanup(restore)
	return restore
}

// seedResponsesDB 建库并写入一条留档后关闭，留给后续"升级打开"。
func seedResponsesDB(t *testing.T, path string) {
	t.Helper()
	first, err := Open(path, nil)
	if err != nil {
		t.Fatalf("建库失败: %v", err)
	}
	if err := first.Put(StoredResponse{
		ID: "r1", CreatedAt: time.UnixMilli(1000), Model: "m", ResponseJSON: `{"ok":true}`,
	}); err != nil {
		t.Fatalf("写入留档失败: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("关闭老库失败: %v", err)
	}
}

// openStoreExpectSuccess 打开库，失败时用 failMsg 说明是哪一步。
func openStoreExpectSuccess(t *testing.T, path, failMsg string) *Store {
	t.Helper()
	s, err := Open(path, nil)
	if err != nil {
		t.Fatalf("%s: %v", failMsg, err)
	}
	return s
}

// closeStore 关闭库，失败时用 failMsg 说明是哪一步。
func closeStore(t *testing.T, s *Store, failMsg string) {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Fatalf("%s: %v", failMsg, err)
	}
}

// assertHasColumn 断言 requests 表存在名为 name 的列。
func assertHasColumn(t *testing.T, s *Store, name string) {
	t.Helper()
	var columns int
	if err := s.db.QueryRow(
		`SELECT count(*) FROM pragma_table_info('requests') WHERE name=?`, name).Scan(&columns); err != nil {
		t.Fatalf("检查新列失败: %v", err)
	}
	if columns != 1 {
		t.Fatalf("迁移应添加 %s 列", name)
	}
}

// assertLegacyRowPreserved 断言迁移后旧数据仍保留且字段未被改动。
func assertLegacyRowPreserved(t *testing.T, s *Store) {
	t.Helper()
	stored, ok, err := s.Get("r1")
	if err != nil || !ok {
		t.Fatalf("迁移后旧数据应保留：ok=%v err=%v", ok, err)
	}
	if stored.Model != "m" {
		t.Fatalf("迁移后旧数据被改动：model=%q", stored.Model)
	}
}

// 前向迁移：老库打开时自动补到最新结构，旧数据不丢，且第二次打开不重复执行。
func TestMigrateForwardAppliesNewVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	seedResponsesDB(t, path)

	restore := withExtraMigration(t, `ALTER TABLE requests ADD COLUMN trace_id TEXT NOT NULL DEFAULT '';`)

	upgraded := openStoreExpectSuccess(t, path, "升级打开失败")
	assertSchemaVersion(t, upgraded)
	assertHasColumn(t, upgraded, "trace_id")
	assertLegacyRowPreserved(t, upgraded)
	closeStore(t, upgraded, "关闭升级后的库失败")

	// 已是最新版本：再打开不得重复执行迁移（重复 ALTER 会因列已存在而失败）。
	// 注意此时结构版本仍是注入后的 "+1"，还原要放在最后——否则会先触发"库比程序新"的拒绝。
	again := openStoreExpectSuccess(t, path, "版本已最新时不应重复迁移")
	closeStore(t, again, "关闭失败")
	restore()
}

// 迁移失败必须整体回滚：版本号不前进、库仍可打开（下次可重试），不留半截结构。
func TestMigrateFailureRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	first, err := Open(path, nil)
	if err != nil {
		t.Fatalf("建库失败: %v", err)
	}
	baseVersion := currentSchemaVersion
	if err := first.Close(); err != nil {
		t.Fatalf("关闭老库失败: %v", err)
	}

	restore := withExtraMigration(t, `ALTER TABLE 这张表不存在 ADD COLUMN x TEXT;`)
	if s, err := Open(path, nil); err == nil {
		_ = s.db.Close()
		t.Fatal("坏迁移必须让打开失败")
	}
	restore()

	recovered, err := Open(path, nil)
	if err != nil {
		t.Fatalf("回滚后应能正常打开: %v", err)
	}
	defer func() { _ = recovered.Close() }()
	var version int
	if err := recovered.db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatalf("读取版本失败: %v", err)
	}
	if version != baseVersion {
		t.Fatalf("失败迁移不应推进版本号：期望 %d，实际 %d", baseVersion, version)
	}
	var columns int
	if err := recovered.db.QueryRow(
		`SELECT count(*) FROM pragma_table_info('requests') WHERE name='x'`).Scan(&columns); err != nil {
		t.Fatalf("检查表结构失败: %v", err)
	}
	if columns != 0 {
		t.Fatal("失败迁移不应留下结构改动")
	}
}

// seedLegacyOriginalDB 用原版 exe 的真实建表语句造一个"原版库"。
func seedLegacyOriginalDB(t *testing.T, path string) {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatalf("打开原版库失败：%v", err)
	}
	// 失败路径也要收尾，否则 t.TempDir 的清理会因句柄未关而报错（掩盖真正的失败原因）。
	defer func() { _ = raw.Close() }()
	legacyDDL := []string{
		`CREATE TABLE responses (
			response_id TEXT PRIMARY KEY,
			parent_response_id TEXT,
			model TEXT NOT NULL,
			status TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL,
			input_items BLOB NOT NULL,
			output_items BLOB NOT NULL,
			response_json BLOB NOT NULL
		)`,
		`CREATE TABLE model_aliases (alias_key TEXT PRIMARY KEY, target TEXT NOT NULL)`,
		`CREATE TABLE supported_models (model_id TEXT PRIMARY KEY, model_json TEXT NOT NULL)`,
		`CREATE TABLE request_stats (ts INTEGER NOT NULL, model TEXT NOT NULL, source TEXT NOT NULL)`,
		`INSERT INTO responses(response_id, model, status, created_at, expires_at, input_items, output_items, response_json)
		 VALUES ('resp_legacy', 'm', 'completed', 1, 2, x'00', x'00', x'7b7d')`,
	}
	for _, ddl := range legacyDDL {
		if _, err := raw.Exec(ddl); err != nil {
			t.Fatalf("建原版表失败：%v\n%s", err, ddl)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("关闭原版库失败：%v", err)
	}
}

// assertLegacySideBySideDB 断言识别出原版库后另开 -v2 新库，原库路径被记录。
func assertLegacySideBySideDB(t *testing.T, path string) {
	t.Helper()
	s, err := Open(path, nil)
	if err != nil {
		t.Fatalf("遇到原版库必须能启动（另开新库），实际失败：%v", err)
	}
	defer func() { _ = s.Close() }()

	if got := s.LegacyDBPath(); got != path {
		t.Fatalf("应记录原版库路径 %q，实际 %q", path, got)
	}
	alt := legacySafePath(path)
	if s.path != alt {
		t.Fatalf("实际应使用 %q，实际 %q", alt, s.path)
	}
	if _, err := os.Stat(alt); err != nil {
		t.Fatalf("新库文件未创建：%v", err)
	}
}

// assertOriginalDBIntact 断言原库结构、数据都没被改动，也没被加上我们的表。
func assertOriginalDBIntact(t *testing.T, path string) {
	t.Helper()
	// 原库必须**原样**保留：结构没变、原版那行还在、也没有被加上我们的表。
	check, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatalf("复核原库失败：%v", err)
	}
	defer func() { _ = check.Close() }()
	var n int
	if err := check.QueryRow(`SELECT count(*) FROM responses WHERE response_id='resp_legacy'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("原库数据被破坏：n=%d err=%v", n, err)
	}
	if err := check.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='requests'`).Scan(&n); err != nil {
		t.Fatalf("复核原库表失败：%v", err)
	}
	if n != 0 {
		t.Fatal("原库里不应出现本程序的 requests 表（说明我们改动了原库）")
	}
}

// TestOpen_LegacyOriginalDBIsPreserved 覆盖"把原版 exe 换成本程序"时的库兼容。
//
// 原版的 responses 表用 response_id 主键、没有 requests 摘要表；如果直接跑我们的 v1 迁移，
// 会在这里炸掉：`CREATE INDEX ... ON responses(created_at DESC, id DESC)` →
// "no such column: id"，于是整个网关起不来。正确做法是识别出"这不是我们的库"、
// 原样保留，另开一个 -v2.db 继续用。
func TestOpen_LegacyOriginalDBIsPreserved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codefree2api.db")
	seedLegacyOriginalDB(t, path)
	assertLegacySideBySideDB(t, path)
	assertOriginalDBIntact(t, path)
}

// TestOpen_OurOwnDBIsNotMistakenForLegacy 防止误判：自己的库不能触发旁路。
func TestOpen_OurOwnDBIsNotMistakenForLegacy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codefree2api.db")
	s, err := Open(path, nil)
	if err != nil {
		t.Fatalf("Open 失败：%v", err)
	}
	defer func() { _ = s.Close() }()
	if got := s.LegacyDBPath(); got != "" {
		t.Fatalf("自家库不该被当成原版库，实际标记为 %q", got)
	}
	if s.path != path {
		t.Fatalf("应该用原路径 %q，实际 %q", path, s.path)
	}
}

// TestLegacySafePath 钉住替代文件名的推导（同目录、加 -v2、保留扩展名）。
func TestLegacySafePath(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		filepath.Join(dir, "codefree2api.db"): filepath.Join(dir, "codefree2api-v2.db"),
		filepath.Join(dir, "gw.db"):           filepath.Join(dir, "gw-v2.db"),
		filepath.Join(dir, "nodb"):            filepath.Join(dir, "nodb-v2.db"),
		filepath.Join(dir, "a.b.db"):          filepath.Join(dir, "a.b-v2.db"),
	}
	for in, want := range cases {
		if got := legacySafePath(in); got != want {
			t.Errorf("legacySafePath(%q) = %q，期望 %q", in, got, want)
		}
	}
}

// TestStoreQueryAndDeleteEdgeCases 覆盖分页边界、无效游标、空链查询与删除幂等。
func TestStoreQueryAndDeleteEdgeCases(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "edge.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	if err := s.Ping(context.Background()); err != nil {
		t.Fatalf("Ping 失败: %v", err)
	}
	if err := s.Delete("missing"); err != nil {
		t.Fatalf("删除不存在记录应幂等返回 nil，实际 %v", err)
	}
	if chain, err := s.Chain("missing"); err != nil || len(chain) != 0 {
		t.Fatalf("不存在 ID 查链应返回空切片: len=%d err=%v", len(chain), err)
	}
	if _, _, err := s.ListResponses(-1, "bad-cursor"); err == nil {
		t.Fatal("非法游标应报错")
	}
}

// TestStoreEmptyStatsEdgeCases 覆盖空库查询历史与模型用量的安全返回。
func TestStoreEmptyStatsEdgeCases(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "empty.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if pts, err := s.RequestHistory(0); err != nil || len(pts) != 0 {
		t.Fatalf("空库查询历史应返回空切片: len=%d err=%v", len(pts), err)
	}
	if usage, err := s.ModelUsage(); err != nil || len(usage) != 0 {
		t.Fatalf("空库统计模型用量应返回空切片: len=%d err=%v", len(usage), err)
	}
}

// TestStorePutChainAndPagination 覆盖留档链与游标分页。
func TestStorePutChainAndPagination(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "chain.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	_ = s.Put(StoredResponse{ID: "r1", Model: "m1", CreatedAt: time.Now().Add(-72 * time.Hour)})
	_ = s.Put(StoredResponse{ID: "r2", PreviousResponseID: "r1", Model: "m1", CreatedAt: time.Now()})
	chain, err := s.Chain("r2")
	if err != nil || len(chain) != 2 {
		t.Fatalf("两跳链查询应返回 2 条: len=%d err=%v", len(chain), err)
	}
	page1, cursor, err := s.ListResponses(1, "")
	if err != nil || len(page1) != 1 || cursor == "" {
		t.Fatalf("分页第一页异常: len=%d cursor=%q err=%v", len(page1), cursor, err)
	}
	if page2, _, err := s.ListResponses(10, cursor); err != nil || len(page2) != 1 {
		t.Fatalf("分页第二页异常: len=%d err=%v", len(page2), err)
	}
}

// TestStoreCleanupAndEmptyIDRejection 覆盖过期清理与空 ID 写入拒绝。
func TestStoreCleanupAndEmptyIDRejection(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "cleanup.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	_ = s.Put(StoredResponse{ID: "old", Model: "m1", CreatedAt: time.Now().Add(-72 * time.Hour)})
	if deleted, err := s.Cleanup(context.Background(), 24*time.Hour); err != nil || deleted != 1 {
		t.Fatalf("应清理 1 条过期留档: deleted=%d err=%v", deleted, err)
	}
	if err := s.RecordRequest(RequestRecord{}); err == nil {
		t.Fatal("空 ID RecordRequest 应报错")
	}
	if err := s.Put(StoredResponse{}); err == nil {
		t.Fatal("空 ID Put 应报错")
	}
}

// TestStoreRecordRequestAndUsage 覆盖请求记录写入、历史查询与模型用量统计。
func TestStoreRecordRequestAndUsage(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "usage.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err := s.Put(StoredResponse{ID: "resp_1", CreatedAt: time.Now(), Model: "DeepSeek-V4.1"}); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}
	if err := s.RecordRequest(RequestRecord{ID: "req_1", Model: "DeepSeek-V4.1", Status: 200, LatencyMS: 42, ResponseID: "resp_1"}); err != nil {
		t.Fatalf("RecordRequest 失败: %v", err)
	}
	recs, err := s.RequestHistory(10)
	if err != nil || len(recs) != 1 {
		t.Fatalf("RequestHistory 应返回 1 条: len=%d err=%v", len(recs), err)
	}
	if recs[0].ResponseID != "resp_1" {
		t.Fatalf("请求摘要应带响应主键，实际 %q", recs[0].ResponseID)
	}
	if usage, err := s.ModelUsage(); err != nil || len(usage) != 1 || usage[0].Requests != 1 {
		t.Fatalf("ModelUsage 应统计 1 次: usage=%+v err=%v", usage, err)
	}
}

// TestStoreDeleteRequestCascades 验证删请求摘要时同一事务清掉关联响应。
func TestStoreDeleteRequestCascades(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "delete-request.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err := s.Put(StoredResponse{ID: "resp_1", CreatedAt: time.Now(), Model: "m"}); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}
	if err := s.RecordRequest(RequestRecord{ID: "req_1", Model: "m", ResponseID: "resp_1"}); err != nil {
		t.Fatalf("RecordRequest 失败: %v", err)
	}
	if ok, err := s.DeleteRequest("req_1"); err != nil || !ok {
		t.Fatalf("DeleteRequest 应成功: ok=%v err=%v", ok, err)
	}
	if _, ok, err := s.Get("resp_1"); err != nil || ok {
		t.Fatalf("删除请求应一并删除关联响应: ok=%v err=%v", ok, err)
	}
	if ok, err := s.DeleteRequest("missing"); err != nil || ok {
		t.Fatalf("删除不存在的请求应返回 false: ok=%v err=%v", ok, err)
	}
}

// TestStoreClosedResponseErrors 验证关闭后的 Store 对响应表读写方法返回错误。
func TestStoreClosedResponseErrors(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "closed.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.db.Close()
	if err := s.Ping(context.Background()); err == nil {
		t.Error("关闭后 Ping 应报错")
	}
	if _, _, err := s.Get("r1"); err == nil {
		t.Error("关闭后 Get 应报错")
	}
	if _, err := s.Chain("r1"); err == nil {
		t.Error("关闭后 Chain 应报错")
	}
	if err := s.Delete("r1"); err == nil {
		t.Error("关闭后 Delete 应报错")
	}
	if _, _, err := s.ListResponses(10, ""); err == nil {
		t.Error("关闭后 ListResponses 应报错")
	}
	if _, err := s.Cleanup(context.Background(), time.Hour); err == nil {
		t.Error("关闭后 Cleanup 应报错")
	}
}

// TestStoreClosedModelAndStatsErrors 验证关闭后的 Store 对统计与模型目录方法返回错误。
func TestStoreClosedModelAndStatsErrors(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "closed2.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.db.Close()
	if err := s.RecordRequest(RequestRecord{ID: "r1", Model: "m1"}); err == nil {
		t.Error("关闭后 RecordRequest 应报错")
	}
	if _, err := s.RequestHistory(10); err == nil {
		t.Error("关闭后 RequestHistory 应报错")
	}
	if _, err := s.ModelUsage(); err == nil {
		t.Error("关闭后 ModelUsage 应报错")
	}
	if err := s.SetSupportedModels([]ModelSpec{{ID: "m1", JSON: "{}"}}); err == nil {
		t.Error("关闭后 SetSupportedModels 应报错")
	}
	if _, err := s.SupportedModels(); err == nil {
		t.Error("关闭后 SupportedModels 应报错")
	}
	if _, err := s.Aliases(); err == nil {
		t.Error("关闭后 Aliases 应报错")
	}
	if _, err := s.DeleteAlias("a"); err == nil {
		t.Error("关闭后 DeleteAlias 应报错")
	}
}
