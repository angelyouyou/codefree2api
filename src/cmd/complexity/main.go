// complexity 是仓库的"函数规模门禁"：按 McCabe 圈复杂度与 NBNC 行数逐函数打分，
// 超过阈值的函数一律报出来并以非零码退出。
//
// 为什么要自己写一个：gocyclo 只算圈复杂度，funlen 只算物理行数，两者都不看
// "NBNC（非空、非注释行）"，而本项目要的正是这组口径组合。口径写在这里，
// 任何人 `go run ./cmd/complexity` 都能复现同一组数字。
//
// 口径定义（与 scripts/gates/check-complexity.py 的说明一致）：
//
//   - 圈复杂度：函数体基线 1，加上 if、for、range、每个非 default 的 case 分支、
//     每个非 default 的 select 分支、每个 && 与 ||。命中即 +1，不做嵌套加权。
//   - NBNC：函数体大括号区间内（含起止行）"非空且非纯注释"的行数。行尾注释仍算
//     代码行；函数签名行不计入（避免长参数表把函数判成臃肿）。
//   - 作用域：默认扫描全部 .go 文件（含 _test.go）；加 -production-only 只扫业务代码。
//
// 用法：
//
//	cd src && go run ./cmd/complexity                  # 全量
//	cd src && go run ./cmd/complexity -production-only # 只看业务代码
//	cd src && go run ./cmd/complexity -top 20          # 附带各维度 Top N
//
// 退出码：0 全部达标；1 存在超限函数；2 参数/解析错误。

// Package main 实现复杂度门禁命令行入口。
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// violation 描述一个超限函数的全部度量值。
type violation struct {
	display string // 展示名：相对 src 的路径 + ":" + 函数名
	file    string // 绝对路径，便于编辑器跳转
	line    int    // 函数体起始行
	cyc     int    // 圈复杂度
	nbnc    int    // 非空非注释行数
	span    int    // 函数体物理行数，仅用于报告
}

// options 汇总命令行开关，避免在多个函数之间传一长串参数。
type options struct {
	root       string
	maxCyc     int
	maxNBNC    int
	prodOnly   bool
	top        int
	maxListed  int
	allowFile  string
	quietClean bool
	withLits   bool
}

// main 只做"解析参数 → 收集 → 汇报"三段，具体逻辑都在下面的小函数里。
func main() {
	opts, err := parseOptions()
	if err != nil {
		fmt.Fprintf(os.Stderr, "复杂度门禁：%v\n", err)
		os.Exit(2)
	}
	all, err := collect(opts.root, opts.prodOnly, opts.withLits)
	if err != nil {
		fmt.Fprintf(os.Stderr, "复杂度门禁：%v\n", err)
		os.Exit(2)
	}
	allowed := loadAllowList(opts.allowFile)
	violated, exempted := split(all, opts, allowed)
	os.Exit(report(all, violated, exempted, opts))
}

// parseOptions 解析命令行并做最小校验（空 root 是笔误，直接拒绝）。
func parseOptions() (options, error) {
	var opts options
	flag.StringVar(&opts.root, "root", ".", "扫描根目录（通常是 src）")
	flag.IntVar(&opts.maxCyc, "max-cyc", 10, "圈复杂度上限（超过即违规）")
	flag.IntVar(&opts.maxNBNC, "max-nbnc", 50, "NBNC 行数上限（超过即违规）")
	flag.BoolVar(&opts.prodOnly, "production-only", false, "只扫业务代码，跳过 _test.go")
	flag.IntVar(&opts.top, "top", 0, "额外打印 Top N（按圈复杂度、再按 NBNC）")
	flag.IntVar(&opts.maxListed, "max-listed", 200, "最多打印多少条违规（0 表示不限制）")
	flag.StringVar(&opts.allowFile, "allow-file", "", "豁免清单文件（每行 path:func，# 开头为注释）")
	flag.BoolVar(&opts.quietClean, "quiet-if-clean", false, "全部达标时不打印汇总")
	flag.BoolVar(&opts.withLits, "func-literals", true, "把闭包（函数字面量）也按独立函数度量")
	flag.Parse()
	if opts.root == "" {
		return opts, fmt.Errorf("-root 不能为空")
	}
	return opts, nil
}

// collect 遍历目录，把所有函数（不只超限的）的度量收集起来。
func collect(root string, prodOnly, withLits bool) ([]violation, error) {
	var all []violation
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if shouldSkipDir(root, path, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		if prodOnly && strings.HasSuffix(path, "_test.go") {
			return nil
		}
		all = append(all, analyzeFile(path, withLits)...)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("遍历 %s 失败：%w", root, err)
	}
	return all, nil
}

// shouldSkipDir 跳过隐藏目录、vendor、testdata 与 node_modules：它们要么是工具缓存，要么是第三方依赖/夹具。
func shouldSkipDir(root, path, name string) bool {
	if path == root {
		return false
	}
	return strings.HasPrefix(name, ".") || name == "vendor" || name == "testdata" || name == "node_modules"
}

// split 按阈值与豁免清单分组：超限且未豁免的才进 violated。
func split(all []violation, opts options, allowed map[string]struct{}) (violated, exempted []violation) {
	for _, v := range all {
		if v.cyc <= opts.maxCyc && v.nbnc <= opts.maxNBNC {
			continue
		}
		if _, ok := allowed[v.display]; ok {
			exempted = append(exempted, v)
			continue
		}
		violated = append(violated, v)
	}
	sortViolations(violated)
	sortViolations(exempted)
	return violated, exempted
}

// report 打印结果并返回退出码（0 通过 / 1 失败）。
func report(all, violated, exempted []violation, opts options) int {
	listed := violated
	if opts.maxListed > 0 && len(listed) > opts.maxListed {
		listed = listed[:opts.maxListed]
	}
	for _, v := range listed {
		fmt.Printf("超限  %-64s cyc=%-3d nbnc=%-3d span=%-3d\n", v.display, v.cyc, v.nbnc, v.span)
	}
	if opts.maxListed > 0 && len(violated) > opts.maxListed {
		fmt.Printf("…… 另有 %d 条未列出（用 -max-listed 0 看全量）\n", len(violated)-opts.maxListed)
	}
	if len(exempted) > 0 {
		// 豁免不静默：每次跑都点名，避免"清单越滚越大但没人看"。
		fmt.Printf("豁免  %d 条（来自 %s）\n", len(exempted), opts.allowFile)
	}
	if len(violated) == 0 {
		if !opts.quietClean {
			fmt.Printf("\n复杂度门禁通过：%d 个函数，全部满足 cyc≤%d 且 NBNC≤%d（豁免 %d 条）。\n",
				len(all), opts.maxCyc, opts.maxNBNC, len(exempted))
		}
		printTop(all, opts.top)
		return 0
	}
	fmt.Printf("\n复杂度门禁失败：%d 个函数超限（cyc>%d 或 NBNC>%d），共扫描 %d 个函数。\n",
		len(violated), opts.maxCyc, opts.maxNBNC, len(all))
	printTop(all, opts.top)
	return 1
}

// analyzeFile 解析单个文件并对每个函数声明（含方法）计算度量。
// 返回的是全部函数（不只超限的），好让汇总能报"共扫描 N 个函数"。
func analyzeFile(path string, withLits bool) []violation {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		fmt.Fprintf(os.Stderr, "复杂度门禁：解析 %s 失败：%v\n", path, err)
		os.Exit(2)
	}
	lines, notCode := readLines(fset, file, path)

	var out []violation
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		name := funcName(fn)
		out = append(out, measure(fset, name, fn.Body, lines, notCode))
		if withLits {
			out = append(out, measureLiterals(fset, name, fn.Body, lines, notCode)...)
		}
	}
	return out
}

// measureLiterals 把函数里的闭包（函数字面量）当作独立函数度量。
//
// 不数闭包会留下明显的后门：把 200 行塞进 `go func(){...}()` 或 `t.Run` 回调，
// 顶层函数依旧"达标"。闭包命名用 `外层名#lit<起始行>`，行号稳定、可定位。
func measureLiterals(fset *token.FileSet, outer string, body *ast.BlockStmt, lines []string, notCode map[int]bool) []violation {
	var out []violation
	ast.Inspect(body, func(n ast.Node) bool {
		lit, ok := n.(*ast.FuncLit)
		if !ok || lit.Body == nil {
			return true
		}
		line := fset.Position(lit.Pos()).Line
		name := fmt.Sprintf("%s#lit%d", outer, line)
		out = append(out, measure(fset, name, lit.Body, lines, notCode))
		return true
	})
	return out
}

// readLines 读取源码行并标记"非代码行"（空行或纯注释行）。
func readLines(fset *token.FileSet, file *ast.File, path string) ([]string, map[int]bool) {
	src, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "复杂度门禁：读取 %s 失败：%v\n", path, err)
		os.Exit(2)
	}
	lines := strings.Split(string(src), "\n")
	return lines, nonCodeLines(fset, file, lines)
}

// measure 计算单个函数的圈复杂度、NBNC 与物理行数。
func measure(fset *token.FileSet, name string, body *ast.BlockStmt, lines []string, notCode map[int]bool) violation {
	start := fset.Position(body.Lbrace).Line
	end := fset.Position(body.Rbrace).Line
	return violation{
		display: displayPath(fset.Position(body.Pos()).Filename) + ":" + name,
		file:    fset.Position(body.Pos()).Filename,
		line:    start,
		cyc:     cyclomatic(body),
		nbnc:    countCodeLines(notCode, start, end, len(lines)),
		span:    end - start + 1,
	}
}

// funcName 取函数/方法的展示名（方法带接收者类型）。
func funcName(fn *ast.FuncDecl) string {
	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		return receiverName(fn.Recv.List[0].Type) + "." + fn.Name.Name
	}
	return fn.Name.Name
}

// countCodeLines 统计 [start, end] 内不是"空行/纯注释"的行数。
func countCodeLines(notCode map[int]bool, start, end, total int) int {
	n := 0
	for ln := start; ln <= end && ln-1 < total; ln++ {
		if !notCode[ln] {
			n++
		}
	}
	return n
}

// cyclomatic 按文件头注释里的口径累加判定点。
func cyclomatic(body *ast.BlockStmt) int {
	cyc := 1
	ast.Inspect(body, func(n ast.Node) bool {
		switch t := n.(type) {
		case *ast.IfStmt:
			cyc++
		case *ast.ForStmt, *ast.RangeStmt:
			cyc++
		case *ast.CaseClause:
			// default 分支不是新的判定路径（gocyclo 同口径）。
			if t.List != nil {
				cyc++
			}
		case *ast.CommClause:
			// select 的 default 同理。
			if t.Comm != nil {
				cyc++
			}
		case *ast.BinaryExpr:
			if t.Op == token.LAND || t.Op == token.LOR {
				cyc++
			}
		}
		return true
	})
	return cyc
}

// commentSpan 是注释在文件中的字节偏移区间。
type commentSpan struct{ from, to int }

// nonCodeLines 标记"空行或纯注释行"（1 基行号 → true）。
//
// 判断方式不是看行首是不是 `//`，而是看这一行里每个非空白字符是否都落在注释
// 区间内：这样 `x := 1 // 说明` 仍算代码行，块注释中间的 `* 内容` 也能正确识别。
func nonCodeLines(fset *token.FileSet, file *ast.File, lines []string) map[int]bool {
	res := make(map[int]bool, len(lines))
	tf := fset.File(file.Pos())
	if tf == nil {
		return res
	}
	spans := commentSpans(tf, file)
	for i, text := range lines {
		line := i + 1
		// Split 会在文件末尾多切出一个空串；越过 token.File 的行号直接当空行。
		if line > tf.LineCount() {
			res[line] = true
			continue
		}
		base := tf.Offset(tf.LineStart(line))
		res[line] = !lineHasCode(text, base, spans)
	}
	return res
}

// commentSpans 收集文件内所有注释的字节偏移区间。
func commentSpans(tf *token.File, file *ast.File) []commentSpan {
	var spans []commentSpan
	for _, group := range file.Comments {
		for _, c := range group.List {
			spans = append(spans, commentSpan{tf.Offset(c.Pos()), tf.Offset(c.End())})
		}
	}
	return spans
}

// lineHasCode 判断一行里是否存在"注释之外"的非空白字符。
func lineHasCode(text string, base int, spans []commentSpan) bool {
	for j := 0; j < len(text); j++ {
		if text[j] == ' ' || text[j] == '\t' || text[j] == '\r' {
			continue
		}
		if !inAnySpan(spans, base+j) {
			return true
		}
	}
	return false
}

// inAnySpan 判断某个字节偏移是否落在任一注释区间内。
func inAnySpan(spans []commentSpan, off int) bool {
	for _, s := range spans {
		if off >= s.from && off < s.to {
			return true
		}
	}
	return false
}

// receiverName 提取方法接收者的类型名（去掉指针与泛型参数）。
func receiverName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return receiverName(t.X)
	case *ast.IndexExpr:
		return receiverName(t.X)
	case *ast.Ident:
		return t.Name
	}
	return "?"
}

// displayPath 把绝对路径压成相对 src/ 的短路径，报告里更好读。
func displayPath(path string) string {
	slash := filepath.ToSlash(path)
	if i := strings.Index(slash, "/src/"); i >= 0 {
		return slash[i+5:]
	}
	return slash
}

// sortViolations 按"圈复杂度降序，NBNC 降序，路径升序"稳定排序，保证报告可复现。
func sortViolations(vs []violation) {
	sort.SliceStable(vs, func(i, j int) bool {
		if vs[i].cyc != vs[j].cyc {
			return vs[i].cyc > vs[j].cyc
		}
		if vs[i].nbnc != vs[j].nbnc {
			return vs[i].nbnc > vs[j].nbnc
		}
		return vs[i].display < vs[j].display
	})
}

// printTop 打印两个维度的 Top N，方便定位"下一个该拆谁"。
func printTop(vs []violation, n int) {
	if n <= 0 || len(vs) == 0 {
		return
	}
	byCyc := append([]violation(nil), vs...)
	sortViolations(byCyc)
	printRanked(byCyc, n, "圈复杂度")
	byNBNC := append([]violation(nil), vs...)
	sort.SliceStable(byNBNC, func(i, j int) bool {
		if byNBNC[i].nbnc != byNBNC[j].nbnc {
			return byNBNC[i].nbnc > byNBNC[j].nbnc
		}
		return byNBNC[i].cyc > byNBNC[j].cyc
	})
	printRanked(byNBNC, n, "NBNC")
}

// printRanked 打印一个维度的 Top N 榜单（榜单前半段永远是最值得拆的函数）。
func printRanked(vs []violation, n int, title string) {
	fmt.Printf("\n%s Top %d：\n", title, min(n, len(vs)))
	for i, v := range vs {
		if i >= n {
			break
		}
		fmt.Printf("  %-64s cyc=%-3d nbnc=%-3d\n", v.display, v.cyc, v.nbnc)
	}
}

// loadAllowList 读取豁免清单。空文件名表示不豁免。
//
// 清单格式：每行 `path:func`（与报告里的展示名一致），# 开头为注释。
// 豁免只用于"确实拆不动且已评审"的个例；新代码不应往清单里加东西。
func loadAllowList(path string) map[string]struct{} {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "复杂度门禁：读取豁免清单 %s 失败：%v\n", path, err)
		os.Exit(2)
	}
	res := map[string]struct{}{}
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		res[line] = struct{}{}
	}
	return res
}
