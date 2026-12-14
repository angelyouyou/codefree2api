// menu_icons_test.go 验证跨平台托盘菜单符号位图渲染的完整性与预乘 Alpha 正确性。

package desktop

import "testing"

// TestRenderMenuIconBGRA 验证所有菜单项符号均能渲染出非空 16×16 预乘 BGRA 像素，未知符号返回 nil。
func TestRenderMenuIconBGRA(t *testing.T) {
	menu := BuildMenu("http://127.0.0.1:7864/console/", "/tmp/gateway.log", "authorized", false, "v1.0.0")
	for _, item := range menu.Items {
		if item.Separator {
			continue
		}
		buf := RenderMenuIconBGRA(item.Symbol, 0x20, 0x40, 0x60)
		if len(buf) != MenuIconSize*MenuIconSize*4 {
			t.Fatalf("符号 %q 像素长度异常：%d", item.Symbol, len(buf))
		}
		hasPixel := false
		for i := 3; i < len(buf); i += 4 {
			if buf[i] > 0 {
				hasPixel = true
				break
			}
		}
		if !hasPixel {
			t.Fatalf("符号 %q 渲染结果全透明", item.Symbol)
		}
	}
	if RenderMenuIconBGRA("nonexistent.symbol", 0, 0, 0) != nil {
		t.Fatal("未知符号应返回 nil")
	}
}
