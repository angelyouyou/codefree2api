// embed_test.go 验证内嵌控制台资产的完整性：缺文件、空文件、路径穿越都要在测试期暴露。
package console

import (
	"io/fs"
	"strings"
	"testing"
)

// 资产清单必须包含入口页、图标及 Vite 构建产物（assets/*.js）。
func TestNames(t *testing.T) {
	names := Names()
	if len(names) < 3 {
		t.Fatalf("资产数量过少: %v", names)
	}
	set := make(map[string]bool, len(names))
	hasJS := false
	for _, n := range names {
		set[n] = true
		if strings.HasPrefix(n, "assets/") && strings.HasSuffix(n, ".js") {
			hasJS = true
		}
	}
	for _, want := range []string{"index.html", "favicon.svg"} {
		if !set[want] {
			t.Fatalf("缺少必需资产 %q，实际 %v", want, names)
		}
	}
	if !hasJS {
		t.Fatalf("缺少构建产物 assets/*.js，实际 %v", names)
	}
}

// 每个资产都必须能从 FS 打开且非空。
func TestFSAssetsReadable(t *testing.T) {
	fsys := FS()
	for _, name := range Names() {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", name, err)
		}
		if len(data) == 0 {
			t.Fatalf("资产 %s 为空", name)
		}
	}
}

// Asset 是 handler 的取值入口：命中返回内容，未命中返回错误（不能 panic）。
func TestAsset(t *testing.T) {
	for _, name := range Names() {
		got, err := Asset(name)
		if err != nil {
			t.Fatalf("Asset(%q) 失败: %v", name, err)
		}
		if len(got) == 0 {
			t.Fatalf("Asset(%q) 返回空内容", name)
		}
	}
	if _, err := Asset("nope.txt"); err == nil {
		t.Fatal("不存在的资产应返回错误")
	}
	if _, err := Asset("../index.html"); err == nil {
		t.Fatal("路径穿越应被 embed 规则拒绝")
	}
}

// 内容级冒烟：验证入口页为 Vite 构建产物，含根挂载点与 /console/ 基准路径。
func TestAssetContentSanity(t *testing.T) {
	index := mustAsset(t, "index.html")
	assertAssetMarkers(t, "index.html", index, []string{
		`id="root"`, "/console/assets/", "/console/favicon.svg",
	})

	icon := mustAsset(t, "favicon.svg")
	if !strings.HasPrefix(strings.TrimSpace(string(icon)), "<svg") {
		t.Fatal("favicon.svg 内容不是 SVG")
	}
}

// mustAsset 取出内嵌资产，缺失时终止当前用例。
func mustAsset(t *testing.T, name string) []byte {
	t.Helper()
	data, err := Asset(name)
	if err != nil {
		t.Fatalf("缺少 %s: %v", name, err)
	}
	return data
}

// assertAssetMarkers 断言资产内容包含全部关键标记。
func assertAssetMarkers(t *testing.T, name string, data []byte, markers []string) {
	t.Helper()
	text := string(data)
	for _, m := range markers {
		if !strings.Contains(text, m) {
			t.Errorf("%s 缺少关键标记 %q", name, m)
		}
	}
}
