// main_test.go 守护复杂度门禁自身的度量口径：门禁如果算错，全仓的"达标"都是假的。
//
// 这里不测命令行输出（那是 scripts/gates/check-complexity.py 的事），只测三件容易写错的事：
// 判定点计数（case/select 的 default 不算、&&/|| 算）、NBNC 对注释与空行的识别、
// 以及"超限函数必须被报出来"的端到端最小用例。

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// parseSnippet 把一段源码解析成文件对象，供各用例复用。
func parseSnippet(t *testing.T, src string) (*token.FileSet, *ast.File, []string) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "snippet.go", src, parser.ParseComments)
	if err != nil {
		t.Fatalf("解析用例源码失败: %v", err)
	}
	return fset, file, strings.Split(src, "\n")
}

// TestCyclomaticCountsDecisionPoints 验证判定点口径：
// default 分支不 +1，&& 与 || 各 +1，嵌套 if/for 逐个 +1。
func TestCyclomaticCountsDecisionPoints(t *testing.T) {
	src := `package p

func f(x int) {
	if x > 0 && x < 10 {
		for i := 0; i < x; i++ {
		}
	} else if x == 0 || x == -1 {
	}
	switch x {
	case 1:
	case 2:
	default:
	}
}
`
	_, file, _ := parseSnippet(t, src)
	var body *ast.BlockStmt
	for _, d := range file.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok {
			body = fn.Body
		}
	}
	if body == nil {
		t.Fatal("用例没有解析出函数体")
	}
	// 基线 1 + if + && + for + else-if + || + case1 + case2 = 8（default 不计）。
	if got := cyclomatic(body); got != 8 {
		t.Fatalf("圈复杂度口径错误: got %d, want 8", got)
	}
}

// TestNonCodeLinesSkipsCommentsAndBlanks 验证 NBNC 只保留"真正有代码"的行：
// 行尾注释照样算代码行，块注释中间的 `*` 行不算。
func TestNonCodeLinesSkipsCommentsAndBlanks(t *testing.T) {
	src := `package p

// 文件级注释

func f() {
	// 纯注释行
	x := 1 // 行尾注释仍算代码
	/*
	   块注释
	*/
	_ = x
}
`
	fset, file, lines := parseSnippet(t, src)
	notCode := nonCodeLines(fset, file, lines)
	code := []int{5, 7, 11} // func f() { / x := 1 / _ = x
	for _, ln := range code {
		if notCode[ln] {
			t.Fatalf("第 %d 行应算代码行，却被判成空行/注释", ln)
		}
	}
	for _, ln := range []int{3, 6, 8, 9, 10} {
		if !notCode[ln] {
			t.Fatalf("第 %d 行应是空行或纯注释，却被算成代码", ln)
		}
	}
}

// TestAnalyzeFileFlagsOversizedFunction 端到端验证"超限必报"：
// 构造一个 NBNC 超过阈值的函数，analyzeFile 必须把它包含在结果里。
func TestAnalyzeFileFlagsOversizedFunction(t *testing.T) {
	var body string
	for i := 0; i < 60; i++ {
		body += "\t_ = 1\n"
	}
	src := "package p\n\n// f 是夹具函数。\nfunc f() {\n" + body + "}\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "fixture.go")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("写夹具失败: %v", err)
	}
	got := analyzeFile(path, false)
	if len(got) != 1 {
		t.Fatalf("应报出 1 个函数，实际 %d", len(got))
	}
	if got[0].nbnc <= 50 {
		t.Fatalf("NBNC 统计偏小: %d", got[0].nbnc)
	}
	if !strings.HasSuffix(got[0].display, "fixture.go:f") {
		t.Fatalf("展示名不含文件名: %s", got[0].display)
	}
}

// TestLoadAllowListIgnoresCommentsAndBlanks 验证豁免清单解析：注释与空行不算条目。
func TestLoadAllowListIgnoresCommentsAndBlanks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "allow.txt")
	content := "# 豁免说明\n\ninternal/a.go:F\n  internal/b.go:G  \n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写豁免清单失败: %v", err)
	}
	got := loadAllowList(path)
	if len(got) != 2 {
		t.Fatalf("应解析出 2 条，实际 %d: %v", len(got), got)
	}
	if _, ok := got["internal/a.go:F"]; !ok {
		t.Fatal("缺少 internal/a.go:F")
	}
	if _, ok := got["internal/b.go:G"]; !ok {
		t.Fatal("缺少 internal/b.go:G（两侧空格应被裁掉）")
	}
}
