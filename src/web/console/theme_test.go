// theme_test.go 守住"侧边栏跟随主题"这条约束：浅色模式下侧边栏必须是浅底深字，
// 暗色模式下才是深底浅字。
//
// 为什么要有这条用例：侧边栏配色原本把深色底写死在 `:root`（浅色）里，暗色块再覆盖一次，
// 于是切到浅色时页面其他地方变亮、只有左侧菜单还是一整块深蓝——用户一眼就看出不对，
// 但任何"资产非空/文件存在"类型的检查都不会报警。这里把两条硬指标钉住：
//  1. `:root` 的 --sidebar-bg 必须是浅色（相对亮度 > 0.7），body.theme-dark 的必须是深色（< 0.15）；
//  2. 两种主题下 --sidebar（文字色）与 --sidebar-bg 的 WCAG 对比度都必须 ≥ 4.5:1。
package console

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// cssBlock 取出选择器 `sel {` 到其配对 `}` 之间的声明文本（资产里没有嵌套块，按首个 } 截断即可）。
func cssBlock(t *testing.T, css, sel string) string {
	t.Helper()
	idx := strings.Index(css, sel+" {")
	if idx < 0 {
		t.Fatalf("app.css 里找不到 %s {", sel)
	}
	rest := css[idx+len(sel)+2:]
	end := strings.Index(rest, "}")
	if end < 0 {
		t.Fatalf("%s 块没有闭合", sel)
	}
	return rest[:end]
}

// cssVar 取块内 `--name: value;` 的值。
func cssVar(t *testing.T, block, name string) string {
	t.Helper()
	re := regexp.MustCompile(`(?m)` + regexp.QuoteMeta(name) + `\s*:\s*([^;]+);`)
	m := re.FindStringSubmatch(block)
	if m == nil {
		t.Fatalf("块里没有 %s 声明", name)
	}
	return strings.TrimSpace(m[1])
}

// hexLuminance 把 #rrggbb 换成 WCAG 相对亮度（sRGB → 线性化）。
func hexLuminance(t *testing.T, value string) float64 {
	t.Helper()
	v := strings.TrimSpace(value)
	if len(v) != 7 || v[0] != '#' {
		t.Fatalf("暂只支持 #rrggbb 形式，拿到 %q", value)
	}
	ch := make([]float64, 3)
	for i := 0; i < 3; i++ {
		n, err := strconv.ParseUint(v[1+i*2:3+i*2], 16, 8)
		if err != nil {
			t.Fatalf("颜色 %q 解析失败: %v", value, err)
		}
		c := float64(n) / 255
		if c <= 0.03928 {
			ch[i] = c / 12.92
		} else {
			ch[i] = math.Pow((c+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*ch[0] + 0.7152*ch[1] + 0.0722*ch[2]
}

// contrastRatio 是 WCAG 对比度公式。
func contrastRatio(a, b float64) float64 {
	hi, lo := math.Max(a, b), math.Min(a, b)
	return (hi + 0.05) / (lo + 0.05)
}

// TestSidebarFollowsTheme 断言两套主题下侧边栏的底色与可读性。
func TestSidebarFollowsTheme(t *testing.T) {
	raw, err := Asset("app.css")
	if err != nil {
		t.Fatalf("读取 app.css 失败: %v", err)
	}
	css := string(raw)

	cases := []struct {
		name     string
		sel      string
		bgLumMax float64 // 底色的亮度上限
		bgLumMin float64 // 底色亮度下限
	}{
		{name: "浅色（:root）", sel: ":root", bgLumMin: 0.7},
		{name: "暗色（body.theme-dark）", sel: "body.theme-dark", bgLumMax: 0.15},
	}
	for _, c := range cases {
		assertSidebarTheme(t, css, c.name, c.sel, c.bgLumMin, c.bgLumMax)
	}

	// 暗色块必须把侧边栏相关变量全部覆盖，否则切到暗色会残留浅色底上的一段深字。
	dark := cssBlock(t, css, "body.theme-dark")
	for _, name := range []string{"--sidebar-bg", "--sidebar", "--sidebar-dim", "--sidebar-strong", "--sidebar-hover", "--sidebar-line"} {
		_ = cssVar(t, dark, name) // 缺失会 t.Fatalf
	}
	// 浅色块同理：这些变量必须定义在 :root，否则暗色以外的地方取到空值。
	root := cssBlock(t, css, ":root")
	for _, name := range []string{"--sidebar-bg", "--sidebar", "--sidebar-strong", "--sidebar-hover", "--sidebar-line"} {
		_ = cssVar(t, root, name)
	}

	// 主画布与品牌高亮对比度检查：保证两套主题下卡片正文、次要文字与选中胶囊都满足 WCAG ≥ 4.5:1。
	for _, c := range cases {
		assertMainThemeContrast(t, css, c.name, c.sel)
	}
}

// assertMainThemeContrast 校验两套主题下卡片正文（--ink/--ink-2 对 --panel）与高亮态（--brand-ink 对 --brand-soft）的对比度。
func assertMainThemeContrast(t *testing.T, css, name, sel string) {
	t.Helper()
	block := cssBlock(t, css, sel)
	panelLum := hexLuminance(t, cssVar(t, block, "--panel"))
	for _, pair := range []struct {
		fg, bg string
		bgLum  float64
	}{
		{fg: "--ink", bg: "--panel", bgLum: panelLum},
		{fg: "--ink-2", bg: "--panel", bgLum: panelLum},
		{fg: "--brand-ink", bg: "--brand-soft", bgLum: hexLuminance(t, cssVar(t, block, "--brand-soft"))},
	} {
		fgVal := cssVar(t, block, pair.fg)
		if ratio := contrastRatio(pair.bgLum, hexLuminance(t, fgVal)); ratio < 4.5 {
			t.Errorf("%s 下 %s(%s) 与 %s 对比度 %.2f:1 < 4.5:1", name, pair.fg, fgVal, pair.bg, ratio)
		}
	}
}

// assertSidebarTheme 断言单个主题块下侧边栏底色的亮度区间，
// 以及文字色/次要文字色与底色的 WCAG 对比度。
func assertSidebarTheme(t *testing.T, css, name, sel string, bgLumMin, bgLumMax float64) {
	t.Helper()
	block := cssBlock(t, css, sel)
	bg := cssVar(t, block, "--sidebar-bg")
	ink := cssVar(t, block, "--sidebar")
	bgLum := hexLuminance(t, bg)
	inkLum := hexLuminance(t, ink)

	if bgLumMin > 0 && bgLum < bgLumMin {
		t.Errorf("%s 的 --sidebar-bg=%s 亮度 %.3f < %.2f：浅色主题的侧边栏不是浅底，用户会看到一块深色菜单", name, bg, bgLum, bgLumMin)
	}
	if bgLumMax > 0 && bgLum > bgLumMax {
		t.Errorf("%s 的 --sidebar-bg=%s 亮度 %.3f > %.2f：暗色主题的侧边栏应是深底", name, bg, bgLum, bgLumMax)
	}
	if ratio := contrastRatio(bgLum, inkLum); ratio < 4.5 {
		t.Errorf("%s 下 --sidebar(%s) 与 --sidebar-bg(%s) 对比度 %.2f:1 < 4.5:1，文字不可读", name, ink, bg, ratio)
	}
	// --sidebar-dim 用在导航分组标题与底部状态（11px 小字），对比度也不能低于 4.5:1。
	dim := cssVar(t, block, "--sidebar-dim")
	if ratio := contrastRatio(bgLum, hexLuminance(t, dim)); ratio < 4.5 {
		t.Errorf("%s 下 --sidebar-dim(%s) 与 --sidebar-bg(%s) 对比度 %.2f:1 < 4.5:1，分组标题看不清", name, dim, bg, ratio)
	}
}
