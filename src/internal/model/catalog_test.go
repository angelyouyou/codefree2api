// catalog_test.go 覆盖模型目录的关键行为：内置兜底、别名解析（大小写不敏感）、
// 未知模型错误、上游目录解析、同步与持久化往返、别名落库/删除、并发读。
//
// 持久化用真实的 store（t.TempDir 建库），不写内存假实现——
// 目录↔库的字段映射正是最容易出错的地方，用假实现会把它掩盖掉。

package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"codefree2api/internal/contract"
	"codefree2api/internal/store"
)

// newCatalog 建一个带真实留档库的目录；返回目录与库便于断言落库结果。
func newCatalog(t *testing.T) (*Catalog, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "gateway.db"), nil)
	if err != nil {
		t.Fatalf("打开留档库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return NewCatalog(nil, st), st
}

// 库为空时使用内置兜底，且列表按 ID 升序。
func TestCatalogFallsBackToBuiltin(t *testing.T) {
	c, _ := newCatalog(t)
	if !c.UsingBuiltin() {
		t.Fatal("空库应标记为使用内置目录")
	}
	models := c.List()
	if len(models) != len(builtin) {
		t.Fatalf("内置目录应有 %d 条，实际 %d", len(builtin), len(models))
	}
	for i := 1; i < len(models); i++ {
		if models[i-1].ID >= models[i].ID {
			t.Fatalf("列表未按 ID 升序：%s >= %s", models[i-1].ID, models[i].ID)
		}
	}
	if c.Len() != len(builtin) {
		t.Fatalf("Len 应等于条目数")
	}
	// 拿到的是副本：改它不影响目录。
	models[0].ID = "tampered"
	if _, err := c.Resolve("tampered"); err == nil {
		t.Fatal("List 返回的切片必须是副本")
	}
}

// 别名优先于 canonical，且大小写/空格不敏感。
func TestResolveAliasAndCaseInsensitive(t *testing.T) {
	c, _ := newCatalog(t)
	if err := c.SetAlias("glm", "GLM-5.3-TokenPlan"); err != nil {
		t.Fatalf("写别名失败: %v", err)
	}
	for _, name := range []string{"glm", "GLM", " Glm "} {
		m, err := c.Resolve(name)
		if err != nil {
			t.Fatalf("解析 %q 失败: %v", name, err)
		}
		if m.ID != "GLM-5.3-TokenPlan" {
			t.Fatalf("%q 应解析为 GLM-5.3-TokenPlan，实际 %s", name, m.ID)
		}
	}
	// canonical 本身也能解析，且大小写不敏感。
	if m, err := c.Resolve("glm-5.3-tokenplan"); err != nil || m.ID != "GLM-5.3-TokenPlan" {
		t.Fatalf("canonical 大小写不敏感解析失败: %v %v", m, err)
	}
	aliases := c.Aliases()
	if aliases["glm"] != "GLM-5.3-TokenPlan" {
		t.Fatalf("别名表应含 glm: %v", aliases)
	}
}

// 未知模型必须返回 ErrUnknownModel（API 层据此映射 400/404）。
func TestResolveUnknownModel(t *testing.T) {
	c, _ := newCatalog(t)
	_, err := c.Resolve("foo")
	if !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("应为 ErrUnknownModel，实际 %v", err)
	}
	if !strings.Contains(err.Error(), "unknown model") {
		t.Fatalf("错误文本应含 upstream 兼容的 unknown model：%v", err)
	}
	if _, err := c.Resolve("   "); !errors.Is(err, ErrUnknownModel) {
		t.Fatal("空模型名也应是 ErrUnknownModel")
	}
}

// 别名目标必须在目录内，否则拒绝（防止写进死链）。
func TestSetAliasRejectsUnknownTarget(t *testing.T) {
	c, _ := newCatalog(t)
	if err := c.SetAlias("a", "no-such-model"); !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("目标不在目录内应拒绝: %v", err)
	}
	if err := c.SetAlias("  ", "GLM-5.3-TokenPlan"); err == nil {
		t.Fatal("空别名应拒绝")
	}
	if err := c.SetAlias("b", "  "); err == nil {
		t.Fatal("空目标应拒绝")
	}
}

// 别名与目录都要真的落库，重建 Catalog 后仍在（重启可用）。
func TestCatalogPersistsAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.db")
	seedPersistedCatalog(t, path)
	c := reopenCatalog(t, path)

	if c.UsingBuiltin() {
		t.Fatal("重开后不应回落到内置目录")
	}
	if c.Len() != 2 {
		t.Fatalf("重开后应有 2 条，实际 %d", c.Len())
	}
	m, err := c.Resolve("GLM")
	if err != nil {
		t.Fatalf("重开后别名应仍生效: %v", err)
	}
	if m.ContextWindow != 200000 || m.MaxOutputTokens != 8192 || !m.Capabilities.Reasoning {
		t.Fatalf("重开后字段丢失: %+v", m)
	}
}

// seedPersistedCatalog 在一个库文件中同步两条模型、写入别名后关闭，模拟一次完整运行。
func seedPersistedCatalog(t *testing.T, path string) {
	t.Helper()
	st, err := store.Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := NewCatalog(nil, st)
	if _, err := c.Sync(context.Background(), []Model{
		{ID: "GLM-5.3-TokenPlan", ContextWindow: 200000, MaxOutputTokens: 8192, Capabilities: Capabilities{Tools: true, Reasoning: true}},
		{ID: "Qwen3.8-27B-TokenPlan", OwnedBy: "codefree"},
	}); err != nil {
		t.Fatalf("同步失败: %v", err)
	}
	if err := c.SetAlias("glm", "GLM-5.3-TokenPlan"); err != nil {
		t.Fatalf("写别名失败: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
}

// reopenCatalog 重新打开落库文件并构造 Catalog，用例结束时关闭库。
func reopenCatalog(t *testing.T, path string) *Catalog {
	t.Helper()
	st, err := store.Open(path, nil)
	if err != nil {
		t.Fatalf("重开库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return NewCatalog(nil, st)
}

// Sync 返回新增数量，且全量替换（下架的模型消失）；空目录与已取消的 context
// 都不能破坏现有目录。
func TestSyncCountsAndReplaces(t *testing.T) {
	c, st := newCatalog(t)
	t.Run("返回新增数并全量替换", func(t *testing.T) {
		testSyncFirstPassReplaces(t, c, st)
	})
	t.Run("空目录不清空现有目录", func(t *testing.T) {
		testSyncEmptyCatalogKeepsExisting(t, c)
	})
	t.Run("已取消的 context 报错", func(t *testing.T) {
		testSyncCancelledContext(t, c)
	})
}

// testSyncFirstPassReplaces 验证首次同步新增 2、二次同步只新增 1（C），
// 下架的 B 从目录与库中消失，且同步成功后不再标记为内置目录。
func testSyncFirstPassReplaces(t *testing.T, c *Catalog, st *store.Store) {
	t.Helper()
	added, err := c.Sync(context.Background(), []Model{{ID: "A"}, {ID: "B"}})
	if err != nil {
		t.Fatalf("同步失败: %v", err)
	}
	if added != 2 {
		t.Fatalf("首次同步应新增 2，实际 %d", added)
	}
	added, err = c.Sync(context.Background(), []Model{{ID: "A"}, {ID: "C"}})
	if err != nil {
		t.Fatalf("二次同步失败: %v", err)
	}
	if added != 1 {
		t.Fatalf("二次同步应新增 1（C），实际 %d", added)
	}
	if c.UsingBuiltin() {
		t.Fatal("同步成功后不应再标记为内置目录")
	}
	if c.LastSyncedAt().IsZero() {
		t.Fatal("同步成功后 LastSyncedAt 不应为零值")
	}
	if _, err := c.Resolve("B"); !errors.Is(err, ErrUnknownModel) {
		t.Fatal("已下架的 B 应从目录消失")
	}
	if got, err := st.SupportedModels(); err != nil || len(got) != 2 {
		t.Fatalf("库内应只剩 2 条: %v %v", got, err)
	}
}

// testSyncEmptyCatalogKeepsExisting 验证空目录同步报错且不清空现有条目
// （避免上游抖动把客户端打成无模型）。
func testSyncEmptyCatalogKeepsExisting(t *testing.T, c *Catalog) {
	t.Helper()
	// 空目录不替换（避免上游抖动把客户端打成无模型）。
	before := c.Len()
	if _, err := c.Sync(context.Background(), nil); err == nil {
		t.Fatal("空目录应报错")
	}
	if _, err := c.Sync(context.Background(), []Model{{ID: "  "}}); err == nil {
		t.Fatal("全空模型 ID 应报错")
	}
	if c.Len() != before {
		t.Fatal("空目录不得清空现有目录")
	}
}

// testSyncCancelledContext 验证已取消的 context 让 Sync 直接返回错误。
func testSyncCancelledContext(t *testing.T, c *Catalog) {
	t.Helper()
	// 取消的 context 直接返回。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Sync(ctx, []Model{{ID: "Z"}}); err == nil {
		t.Fatal("已取消的 context 应报错")
	}
}

// 删除别名：存在返回 true，不存在返回 false 且不报错。
func TestDeleteAlias(t *testing.T) {
	c, st := newCatalog(t)
	if err := c.SetAlias("glm", "GLM-5.3-TokenPlan"); err != nil {
		t.Fatal(err)
	}
	ok, err := c.DeleteAlias("GLM")
	if err != nil || !ok {
		t.Fatalf("删除应成功: ok=%v err=%v", ok, err)
	}
	if ok, err := c.DeleteAlias("glm"); err != nil || ok {
		t.Fatalf("重复删除应返回 false 且无错: ok=%v err=%v", ok, err)
	}
	if _, err := c.Resolve("glm"); !errors.Is(err, ErrUnknownModel) {
		t.Fatal("删除后别名不应再生效")
	}
	if list, err := st.Aliases(); err != nil || len(list) != 0 {
		t.Fatalf("库内别名应已清空: %v %v", list, err)
	}
	if _, err := c.DeleteAlias("  "); err == nil {
		t.Fatal("空别名应报错")
	}
}

// 上游目录解析：snake_case / camelCase / {"data":[…]} / 裸数组都要能吃。
func TestParseCatalogShapes(t *testing.T) {
	t.Run("data 信封与字段兼容", testParseCatalogEnvelope)
	t.Run("裸数组", testParseCatalogRawArray)
	t.Run("坏输入报错", testParseCatalogBadInputs)
	t.Run("部分坏条目跳过", testParseCatalogPartialEntries)
}

// testParseCatalogEnvelope 验证 {"data":[…]} 信封内 snake_case 字段、能力位、
// 原始 JSON 保留，以及 model_id/name 这两个 camelCase 别名字段。
func testParseCatalogEnvelope(t *testing.T) {
	t.Helper()
	envelope := `{"data":[
		{"id":"GLM-5.3-TokenPlan","display_name":"GLM 5.3","context_window":200000,
		 "max_input_tokens":180000,"max_output_tokens":8192,"owned_by":"codefree",
		 "capabilities":{"image":true,"reasoning":true,"tools":true}},
		{"model_id":"TeleXing4.0-29B-A4B","name":"TeleXing"}
	]}`
	models, err := ParseCatalog([]byte(envelope))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("应有 2 条，实际 %d", len(models))
	}
	first := models[0]
	assertEqual(t, "id", first.ID, "GLM-5.3-TokenPlan")
	assertEqual(t, "display_name", first.DisplayName, "GLM 5.3")
	assertEqual(t, "context_window", first.ContextWindow, 200000)
	assertEqual(t, "max_input_tokens", first.MaxInputTokens, 180000)
	assertEqual(t, "max_output_tokens", first.MaxOutputTokens, 8192)
	assertEqual(t, "capabilities.image", first.Capabilities.Image, true)
	assertValidRawJSON(t, first.Raw)
	assertEqual(t, "model_id 兼容", models[1].ID, "TeleXing4.0-29B-A4B")
	assertEqual(t, "name 兼容", models[1].DisplayName, "TeleXing")
}

// testParseCatalogRawArray 验证裸数组（没有 data 信封）同样可解析。
func testParseCatalogRawArray(t *testing.T) {
	t.Helper()
	list, err := ParseCatalog([]byte(`[{"id":"X"}]`))
	if err != nil || len(list) != 1 || list[0].ID != "X" {
		t.Fatalf("裸数组解析失败: %v %v", list, err)
	}
}

// testParseCatalogBadInputs 验证截断 JSON、空数组、空 data 与无 id 条目都必须报错。
func testParseCatalogBadInputs(t *testing.T) {
	t.Helper()
	for _, bad := range []string{`{`, `[]`, `{"data":[]}`, `{"data":[{"display_name":"无 id"}]}`} {
		if _, err := ParseCatalog([]byte(bad)); err == nil {
			t.Fatalf("坏输入 %q 应报错", bad)
		}
	}
}

// testParseCatalogPartialEntries 验证部分坏条目时跳过坏的、保留好的。
func testParseCatalogPartialEntries(t *testing.T) {
	t.Helper()
	// 部分坏条目：跳过坏的，保留好的
	partial, err := ParseCatalog([]byte(`{"data":[{"id":"ok"},{"display_name":"no id"}]}`))
	if err != nil || len(partial) != 1 || partial[0].ID != "ok" {
		t.Fatalf("部分坏条目应跳过: %v %v", partial, err)
	}
}

// 重启后从库加载目录时，LastSyncedAt 必须取持久化的写入时间，而不是归零。
func TestLoadRestoresLastSyncedAt(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "gateway.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	syncedAt := time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)
	if err := st.SetSupportedModels([]contract.ModelSpec{
		{ID: "m1", JSON: `{"id":"m1"}`, UpdatedAt: syncedAt},
	}); err != nil {
		t.Fatal(err)
	}
	c := NewCatalog(nil, st)
	if got := c.LastSyncedAt(); !got.Equal(syncedAt) {
		t.Fatalf("重启后 LastSyncedAt = %v，期望 %v", got, syncedAt)
	}
	if c.UsingBuiltin() {
		t.Fatal("从库恢复的目录不应标记为内置")
	}
}

// 目录里若存了一条坏 JSON，加载时跳过而不拖垮整个目录。
func TestLoadSkipsCorruptRecord(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "gateway.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if err := st.SetSupportedModels([]contract.ModelSpec{
		{ID: "good", JSON: `{"id":"good"}`},
		{ID: "bad", JSON: `{not json`},
	}); err != nil {
		t.Fatal(err)
	}
	c := NewCatalog(nil, st)
	if c.Len() != 1 {
		t.Fatalf("应只加载 1 条，实际 %d", c.Len())
	}
	if _, err := c.Resolve("good"); err != nil {
		t.Fatalf("good 应可解析: %v", err)
	}
}

// 并发解析与写入不应 panic 或丢数据（配合 -race 更有意义，CI 会跑）。
func TestCatalogConcurrentAccess(t *testing.T) {
	c, _ := newCatalog(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				switch j % 3 {
				case 0:
					_ = c.List()
				case 1:
					_, _ = c.Resolve("GLM-5.3-TokenPlan")
				case 2:
					if i == 0 {
						_ = c.SetAlias(fmt.Sprintf("a%d", j), "GLM-5.3-TokenPlan")
					}
				}
			}
		}(i)
	}
	wg.Wait()
	if c.Len() != len(builtin) {
		t.Fatalf("并发后目录不应变化: %d", c.Len())
	}
}

// assertEqual 断言 got 与 want 相等；what 说明被检查的字段或场景。
// 抽出来是为了让表驱动用例的循环体只保留"取值 → 断言"，不重复拼错误信息。
func assertEqual[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: 期望 %v 实际 %v", what, want, got)
	}
}

// assertValidRawJSON 断言条目保留了可解析的原始 JSON（透传上游扩展字段依赖它）。
func assertValidRawJSON(t *testing.T, raw json.RawMessage) {
	t.Helper()
	if len(raw) == 0 || !json.Valid(raw) {
		t.Fatal("必须保留原始 JSON 以便透传扩展字段")
	}
}
