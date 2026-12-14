// theme_test.go 守住"侧边栏与主画布跟随主题"约束：浅色模式下浅底深字，暗色模式下深底浅字，
// 且两套主题的关键前景色与背景色满足 WCAG >= 4.5:1 对比度。
package console

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const (
	minLightLuminance = 0.70
	maxDarkLuminance  = 0.15
	minContrastRatio  = 4.5
	hexColorDigits    = 6
	hexChannelWidth   = 2
	hexBase           = 16
	uint8BitSize      = 8
	srgbMaxChannel    = 255.0
	srgbLinearCutoff  = 0.03928
	srgbLinearScale   = 12.92
	srgbGammaOffset   = 0.055
	srgbGammaScale    = 1.055
	srgbGammaExp      = 2.4
	lumWeightR        = 0.2126
	lumWeightG        = 0.7152
	lumWeightB        = 0.0722
	lumOffset         = 0.05
	greenHexOffset    = 2
	blueHexOffset     = 4
)

// cssBlock 取出选择器 `sel {` 到其配对 `}` 之间的声明文本。
func cssBlock(t *testing.T, css, sel string) string {
	t.Helper()
	idx := strings.Index(css, sel+" {")
	if idx < 0 {
		t.Fatalf("tokens.css 里找不到 %s {", sel)
	}
	rest := css[idx+len(sel)+hexChannelWidth:]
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

// hexLuminance 把 #rrggbb 换成 WCAG 相对亮度（sRGB -> 线性化）。
func hexLuminance(t *testing.T, hex string) float64 {
	t.Helper()
	s := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(s) != hexColorDigits {
		t.Fatalf("需要 6 位 hex，实际 %q", hex)
	}
	ch := func(i int) float64 {
		v, err := strconv.ParseUint(s[i:i+hexChannelWidth], hexBase, uint8BitSize)
		if err != nil {
			t.Fatalf("非法 hex %q: %v", hex, err)
		}
		c := float64(v) / srgbMaxChannel
		if c <= srgbLinearCutoff {
			return c / srgbLinearScale
		}
		return math.Pow((c+srgbGammaOffset)/srgbGammaScale, srgbGammaExp)
	}
	return lumWeightR*ch(0) + lumWeightG*ch(greenHexOffset) + lumWeightB*ch(blueHexOffset)
}

func contrastRatio(l1, l2 float64) float64 {
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + lumOffset) / (l2 + lumOffset)
}

// TestSidebarFollowsTheme 验证 tokens.css 中 :root 与 html.dark 的侧栏与卡片对比度。
func TestSidebarFollowsTheme(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "console-src", "src", "styles", "tokens.css"))
	if err != nil {
		t.Fatalf("读取 tokens.css 失败: %v", err)
	}
	css := string(raw)

	cases := []struct {
		name     string
		sel      string
		bgLumMin float64
		bgLumMax float64
	}{
		{"浅色主题(:root)", ":root", minLightLuminance, 0},
		{"暗色主题(html.dark)", "html.dark", 0, maxDarkLuminance},
	}
	for _, c := range cases {
		assertSidebarTheme(t, css, c.name, c.sel, c.bgLumMin, c.bgLumMax)
		assertMainThemeContrast(t, css, c.name, c.sel)
	}
}

// assertMainThemeContrast 校验卡片文字与背景满足 WCAG >= 4.5:1。
func assertMainThemeContrast(t *testing.T, css, name, sel string) {
	t.Helper()
	block := cssBlock(t, css, sel)
	cardLum := hexLuminance(t, cssVar(t, block, "--ui-bg-card"))
	for _, fg := range []string{"--ui-text-primary", "--ui-text-secondary", "--ui-text-muted"} {
		fgVal := cssVar(t, block, fg)
		if ratio := contrastRatio(cardLum, hexLuminance(t, fgVal)); ratio < minContrastRatio {
			t.Errorf("%s 下 %s(%s) 与 --ui-bg-card 对比度 %.2f:1 < 4.5:1", name, fg, fgVal, ratio)
		}
	}
}

// assertSidebarTheme 校验侧栏底色亮度区间与各文本色的 WCAG 对比度。
func assertSidebarTheme(t *testing.T, css, name, sel string, bgLumMin, bgLumMax float64) {
	t.Helper()
	block := cssBlock(t, css, sel)
	bg := cssVar(t, block, "--sidebar-bg")
	bgLum := hexLuminance(t, bg)
	if bgLumMin > 0 && bgLum < bgLumMin {
		t.Errorf("%s 的 --sidebar-bg=%s 亮度 %.3f < %.2f", name, bg, bgLum, bgLumMin)
	}
	if bgLumMax > 0 && bgLum > bgLumMax {
		t.Errorf("%s 的 --sidebar-bg=%s 亮度 %.3f > %.2f", name, bg, bgLum, bgLumMax)
	}
	for _, fg := range []string{"--sidebar-text", "--sidebar-text-active", "--sidebar-text-muted"} {
		fgVal := cssVar(t, block, fg)
		if ratio := contrastRatio(bgLum, hexLuminance(t, fgVal)); ratio < minContrastRatio {
			t.Errorf("%s 下 %s(%s) 与 --sidebar-bg(%s) 对比度 %.2f:1 < 4.5:1", name, fg, fgVal, bg, ratio)
		}
	}
}
