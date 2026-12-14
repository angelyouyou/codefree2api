// models_test.go 覆盖 store 侧的模型目录/别名持久化：汇总行、全量替换、
// 别名归一化与覆盖删除、JSON 转义。
//
// 这些行为被 model 包间接使用，但失败现场通常出现在库层（例如汇总行缺失、
// 别名大小写重复），因此在 store 侧单独钉一遍。

package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// newModelStore 建临时库。
func newModelStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "gateway.db"), nil)
	if err != nil {
		t.Fatalf("打开留档库失败: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// seedSupportedModels 写入 A/B 两条有效模型，并故意混入空 ID 与外部汇总行（都该被忽略）。
func seedSupportedModels(t *testing.T, s *Store) {
	t.Helper()
	if err := s.SetSupportedModels([]ModelSpec{
		{ID: "A", JSON: `{"id":"A"}`},
		{ID: "B", JSON: `{"id":"B"}`},
		{ID: "  ", JSON: `{}`},                 // 空 ID 跳过
		{ID: SummaryModelID, JSON: `["fake"]`}, // 汇总行由库自己写，不接受外部传入
	}); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
}

// readSummaryJSON 读取 `__all__` 汇总行的原始 JSON 文本。
func readSummaryJSON(t *testing.T, s *Store) string {
	t.Helper()
	var summary string
	if err := s.db.QueryRow(`SELECT model_json FROM supported_models WHERE model_id = ?`, SummaryModelID).Scan(&summary); err != nil {
		t.Fatalf("汇总行缺失: %v", err)
	}
	return summary
}

// assertSummaryIDs 断言汇总行能解析为 JSON 数组，且内容恰好为 want。
func assertSummaryIDs(t *testing.T, summary string, want ...string) {
	t.Helper()
	var ids []string
	if err := json.Unmarshal([]byte(summary), &ids); err != nil {
		t.Fatalf("汇总行不是 JSON 数组: %v", err)
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("汇总行内容不符: %v", ids)
	}
}

// 全量替换语义 + `__all__` 汇总行。
func TestSetSupportedModelsReplacesAndSummarizes(t *testing.T) {
	s := newModelStore(t)

	seedSupportedModels(t, s)
	got, err := s.SupportedModels()
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("应有 2 条，实际 %d（%+v）", len(got), got)
	}
	assertSummaryIDs(t, readSummaryJSON(t, s), "A", "B")

	// 全量替换：旧条目必须消失。
	if err := s.SetSupportedModels([]ModelSpec{{ID: "C", JSON: `{"id":"C"}`}}); err != nil {
		t.Fatalf("再次写入失败: %v", err)
	}
	got, err = s.SupportedModels()
	if err != nil || len(got) != 1 || got[0].ID != "C" {
		t.Fatalf("全量替换失败: %v %v", got, err)
	}
}

// 汇总行的 JSON 数组必须转义引号/反斜杠，否则库里的 JSON 会被模型名弄坏。
func TestSummaryJSONEscapes(t *testing.T) {
	s := newModelStore(t)
	weird := `he said "hi" \ there`
	if err := s.SetSupportedModels([]ModelSpec{{ID: weird, JSON: `{}`}}); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	var summary string
	if err := s.db.QueryRow(`SELECT model_json FROM supported_models WHERE model_id = ?`, SummaryModelID).Scan(&summary); err != nil {
		t.Fatal(err)
	}
	var ids []string
	if err := json.Unmarshal([]byte(summary), &ids); err != nil {
		t.Fatalf("转义失败，JSON 不可解析: %v（原文 %s）", err, summary)
	}
	if len(ids) != 1 || ids[0] != weird {
		t.Fatalf("转义后内容不符: %q", ids)
	}
}

// assertAliasNormalized 断言别名写入后被 trim + 小写化为唯一一条。
func assertAliasNormalized(t *testing.T, s *Store) {
	t.Helper()
	if err := s.SetAlias("  GLM ", "GLM-5.3-TokenPlan"); err != nil {
		t.Fatalf("写入别名失败: %v", err)
	}
	list, err := s.Aliases()
	if err != nil || len(list) != 1 {
		t.Fatalf("应有 1 条别名: %v %v", list, err)
	}
	if list[0].Alias != "glm" || list[0].Target != "GLM-5.3-TokenPlan" {
		t.Fatalf("别名应归一化为小写: %+v", list[0])
	}
}

// assertAliasOverwrite 断言同别名不同大小写只覆盖、不产生第二行。
func assertAliasOverwrite(t *testing.T, s *Store) {
	t.Helper()
	if err := s.SetAlias("glm", "Qwen3.8-27B-TokenPlan"); err != nil {
		t.Fatalf("覆盖别名失败: %v", err)
	}
	list, _ := s.Aliases()
	if len(list) != 1 || list[0].Target != "Qwen3.8-27B-TokenPlan" {
		t.Fatalf("覆盖失败: %+v", list)
	}
}

// assertAliasDeletesAndRejectsEmpty 断言删除、重复删除与空值拒绝。
func assertAliasDeletesAndRejectsEmpty(t *testing.T, s *Store) {
	t.Helper()
	ok, err := s.DeleteAlias("GLM")
	if err != nil || !ok {
		t.Fatalf("删除应成功: %v %v", ok, err)
	}
	if ok, err := s.DeleteAlias("glm"); err != nil || ok {
		t.Fatalf("重复删除应返回 false: %v %v", ok, err)
	}
	if err := s.SetAlias("", "x"); err == nil {
		t.Fatal("空别名应拒绝")
	}
	if err := s.SetAlias("x", "   "); err == nil {
		t.Fatal("空目标应拒绝")
	}
	if _, err := s.DeleteAlias(" "); err == nil {
		t.Fatal("空别名删除应报错")
	}
}

// 别名：归一化（小写 + trim）、覆盖、删除、空值拒绝。
func TestAliasCRUD(t *testing.T) {
	s := newModelStore(t)
	assertAliasNormalized(t, s)
	assertAliasOverwrite(t, s)
	assertAliasDeletesAndRejectsEmpty(t, s)
}

// 空目录写入后只留汇总行，读取返回空切片而不是错误。
func TestSupportedModelsEmptyAfterClear(t *testing.T) {
	s := newModelStore(t)
	if err := s.SetSupportedModels(nil); err != nil {
		t.Fatalf("写入空目录应成功: %v", err)
	}
	got, err := s.SupportedModels()
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("应为 0 条，实际 %d", len(got))
	}
	var summary string
	if err := s.db.QueryRow(`SELECT model_json FROM supported_models WHERE model_id = ?`, SummaryModelID).Scan(&summary); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(summary, "[") {
		t.Fatalf("空目录的汇总行应是空数组: %s", summary)
	}
}

// TestSupportedModelsRoundtripAndCleanup 覆盖非空模型目录持久化和别名读取。
func TestSupportedModelsRoundtripAndCleanup(t *testing.T) {
	s := newModelStore(t)
	if err := s.SetSupportedModels([]ModelSpec{{ID: "DeepSeek-V4.1", JSON: `{"id":"DeepSeek-V4.1"}`}}); err != nil {
		t.Fatalf("写入目录失败: %v", err)
	}
	got, err := s.SupportedModels()
	if err != nil || len(got) != 1 || got[0].ID != "DeepSeek-V4.1" {
		t.Fatalf("读取目录异常: got=%+v err=%v", got, err)
	}
	if _, err := s.Cleanup(context.Background(), 0); err == nil {
		t.Fatal("零保留期清理应拒绝并报错")
	}
}
