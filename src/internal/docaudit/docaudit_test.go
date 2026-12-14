// docaudit_test.go 用 AST 检查全仓 Go 源码的注释完善性。
//
// 这不是业务逻辑测试，而是"注释规范守卫"：把《代码注释审计》里的四条硬规则
// 变成可执行断言，避免后续新增文件时注释质量回退。
//
// 规则（编号与文档一致）：
//   - R1 文件头：每个 .go 文件在 package 子句之前必须有注释块，且至少一个注释组
//     含文件名（如 `config.go`）或包文档标记（`Package config`）；
//   - R2 导出符号：导出的函数/方法/类型必须有文档注释；导出结构体字段同样；
//   - R3 导出常量/变量：所在 const/var 块必须有组注释（逐个注释不强制，
//     因为成组的默认值/字段名常量逐个注释会淹没信息）；
//   - R4 测试函数：必须以 `Test`/`Benchmark`/`Fuzz` 开头且有注释，说明"验证什么"。
//
// 用法：go test ./internal/docaudit/ -v；失败时逐个列出 文件:行 与缺失类型。
package docaudit

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// srcRoot 返回 src/ 目录的绝对路径（本文件位于 src/internal/docaudit/）。
func srcRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试源码位置")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("推导出的 src 根目录不含 go.mod：%s", root)
	}
	return root
}

// goFiles 收集 src/ 下全部 .go 文件，跳过 vendor 与隐藏目录。
func goFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path == root {
				return nil
			}
			if strings.HasPrefix(name, ".") || name == "vendor" || name == "testdata" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, ".go") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("遍历源码失败: %v", err)
	}
	sort.Strings(files)
	return files
}

// relTo 返回相对 src/ 的展示路径，便于报告阅读。
func relTo(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}

// hasFileHeader 实现 R1：package 之前存在含文件名或包文档标记的注释。
func hasFileHeader(f *ast.File, base string) bool {
	for _, cg := range f.Comments {
		if cg.Pos() > f.Package {
			continue
		}
		text := cg.Text()
		if strings.Contains(text, base) || strings.Contains(text, "Package "+f.Name.Name) {
			return true
		}
	}
	return false
}

// auditFile 对单个文件执行 R1~R4，返回违规描述列表。
func auditFile(fset *token.FileSet, f *ast.File, base string) []string {
	var out []string
	at := func(pos token.Pos) string {
		p := fset.Position(pos)
		return p.Filename + ":" + itoa(p.Line)
	}

	if !hasFileHeader(f, base) {
		out = append(out, at(f.Package)+" R1 文件头缺失：package 前应注释文件名或包职责")
	}

	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if !needsDocForFunc(d) {
				continue
			}
			if d.Doc == nil {
				out = append(out, at(d.Pos())+" R2/R4 函数 "+d.Name.Name+" 缺少文档注释")
			}
		case *ast.GenDecl:
			out = append(out, auditGenDecl(fset, d)...)
		}
	}
	return out
}

// needsDocForFunc 判断函数是否必须有注释：导出的，或测试/基准/模糊测试入口。
func needsDocForFunc(d *ast.FuncDecl) bool {
	name := d.Name.Name
	if ast.IsExported(name) {
		return true
	}
	for _, prefix := range []string{"Test", "Benchmark", "Fuzz"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// auditGenDecl 检查导出类型、导出结构体字段、以及导出常量/变量块的组注释。
func auditGenDecl(fset *token.FileSet, d *ast.GenDecl) []string {
	at := func(pos token.Pos) string {
		p := fset.Position(pos)
		return p.Filename + ":" + itoa(p.Line)
	}

	switch d.Tok {
	case token.TYPE:
		return auditTypeSpecs(at, d)
	case token.CONST, token.VAR:
		return auditValueSpecs(at, d)
	}
	return nil
}

// auditTypeSpecs 实现 R2 的类型部分：导出类型注释与导出结构体字段注释。
func auditTypeSpecs(at func(token.Pos) string, d *ast.GenDecl) []string {
	var out []string
	for _, spec := range d.Specs {
		ts, ok := spec.(*ast.TypeSpec)
		if !ok || !ast.IsExported(ts.Name.Name) {
			continue
		}
		if ts.Doc == nil && d.Doc == nil {
			out = append(out, at(ts.Pos())+" R2 导出类型 "+ts.Name.Name+" 缺少文档注释")
		}
		out = append(out, auditStructFields(at, ts)...)
	}
	return out
}

// auditStructFields 检查导出结构体的导出字段是否都有文档注释。
func auditStructFields(at func(token.Pos) string, ts *ast.TypeSpec) []string {
	st, ok := ts.Type.(*ast.StructType)
	if !ok {
		return nil
	}
	var out []string
	for _, field := range st.Fields.List {
		for _, name := range field.Names {
			if ast.IsExported(name.Name) && field.Doc == nil && field.Comment == nil {
				out = append(out, at(field.Pos())+" R2 导出字段 "+ts.Name.Name+"."+name.Name+" 缺少文档注释")
			}
		}
	}
	return out
}

// auditValueSpecs 实现 R3：导出常量/变量所在块必须有组注释或逐项注释。
func auditValueSpecs(at func(token.Pos) string, d *ast.GenDecl) []string {
	var out []string
	for _, spec := range d.Specs {
		vs, ok := spec.(*ast.ValueSpec)
		if !ok {
			continue
		}
		// 逐个注释也算达标（AuthMode 这类语义各异的常量逐个说明比组注释更清楚）。
		if d.Doc != nil || vs.Doc != nil || vs.Comment != nil {
			continue
		}
		for _, name := range vs.Names {
			if ast.IsExported(name.Name) {
				out = append(out, at(vs.Pos())+" R3 导出常量/变量 "+name.Name+" 缺少注释（组注释或逐项注释均可）")
				break
			}
		}
	}
	return out
}

// itoa 是 strconv.Itoa 的极简替代，避免为一行引入额外 import。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// TestCommentRules 是全仓注释规范的唯一入口：一次列出所有违规。
func TestCommentRules(t *testing.T) {
	root := srcRoot(t)
	files := goFiles(t, root)
	if len(files) < 10 {
		t.Fatalf("扫描到的 Go 文件过少（%d），可能在错误的目录运行", len(files))
	}

	fset := token.NewFileSet()
	var violations []string
	for _, path := range files {
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("解析 %s 失败: %v", path, err)
		}
		violations = append(violations, auditFile(fset, f, filepath.Base(path))...)
	}

	// 报告里把绝对路径换成相对 src/ 的路径，便于定位
	for i, v := range violations {
		violations[i] = strings.ReplaceAll(v, root+string(filepath.Separator), "")
	}
	if len(violations) > 0 {
		t.Fatalf("注释规范违规 %d 处：\n%s", len(violations), strings.Join(violations, "\n"))
	}
	t.Logf("注释规范检查通过：%d 个 Go 文件", len(files))
}

// TestGuardDetectsViolations 用合成源码反证守卫有效：全绿必须来自"真的检查过"，
// 而不是规则写错导致永不报错。同时验证补全注释后归零，避免规则过严无法满足。
func TestGuardDetectsViolations(t *testing.T) {
	const bad = `package demo

type Exported struct {
	NoDoc string
}

func NoDocFunc() {}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "demo.go", bad, parser.ParseComments)
	if err != nil {
		t.Fatalf("解析合成源码失败: %v", err)
	}
	got := auditFile(fset, f, "demo.go")
	// 期望 4 处：R1 文件头 + R2 类型 Exported + R2 字段 Exported.NoDoc + R2 函数 NoDocFunc
	if len(got) != 4 {
		t.Fatalf("期望 4 处违规，实际 %d 处：\n%s", len(got), strings.Join(got, "\n"))
	}
	for _, want := range []string{"R1", "Exported", "NoDoc", "NoDocFunc"} {
		joined := strings.Join(got, "\n")
		if !strings.Contains(joined, want) {
			t.Errorf("违规清单缺少 %q：\n%s", want, joined)
		}
	}

	const good = `// demo.go 是合规样例，用于反证守卫不会误报。

package demo

// Exported 是导出类型。
type Exported struct {
	// NoDoc 现在有注释了。
	NoDoc string
}

// NoDocFunc 是导出函数。
func NoDocFunc() {}
`
	f2, err := parser.ParseFile(fset, "demo.go", good, parser.ParseComments)
	if err != nil {
		t.Fatalf("解析合规样例失败: %v", err)
	}
	if v := auditFile(fset, f2, "demo.go"); len(v) != 0 {
		t.Fatalf("合规样例不应报违规，实际：\n%s", strings.Join(v, "\n"))
	}
}
