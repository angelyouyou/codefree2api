// embed_test.go 验证内嵌控制台资产的完整性：缺文件、空文件、路径穿越都要在测试期暴露。
//
// 前端没有构建链，资产就是运行文件，所以"忘记把新文件加进 //go:embed 指令"
// 是这类项目最常见的线上故障——这组用例的目的就是让它变成构建期红灯。

package console

import (
	"bytes"
	"io/fs"
	"strings"
	"testing"
)

// 资产清单必须与 //go:embed 指令一致；缺一个都会让控制台挂掉。
func TestNames(t *testing.T) {
	names := Names()
	want := []string{"index.html", "app.css", "app.js", "favicon.svg"}
	if len(names) != len(want) {
		t.Fatalf("资产数量应为 %d，实际 %d: %v", len(want), len(names), names)
	}
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[n] = true
	}
	for _, w := range want {
		if !set[w] {
			t.Fatalf("缺少资产 %q，实际 %v", w, names)
		}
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

// 内容级冒烟：验证资产确实是"这一版"的前端，而非空占位或被截断。
func TestAssetContentSanity(t *testing.T) {
	index := mustAsset(t, "index.html")
	assertAssetMarkers(t, "index.html", index, []string{
		`id="toast"`, `id="historyRows"`, `id="chatSend"`, `id="responseSend"`,
		"/console/app.css", "/console/app.js",
	})

	js := mustAsset(t, "app.js")
	assertAssetMarkers(t, "app.js", js, []string{"use strict", "console-theme", "/console/api/aliases"})

	css := mustAsset(t, "app.css")
	if !bytes.Contains(css, []byte("theme-dark")) {
		t.Fatal("app.css 缺少 theme-dark 变量组")
	}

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
	for _, marker := range markers {
		if !bytes.Contains(data, []byte(marker)) {
			t.Fatalf("%s 缺少关键标记 %q", name, marker)
		}
	}
}
