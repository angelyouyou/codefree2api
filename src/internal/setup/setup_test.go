// setup_test.go 校验内嵌安装器与 docs 基线一致，并覆盖默认地址改写。
//
// 与基线对拍的理由：`docs/assets/baseline/setup.sh` 是审计与文档引用的"蓝图"，
// 而真正下发的是 `assets/` 里的副本。两份一旦漂移，文档就会描述一个不存在的脚本。
package setup

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"codefree2api/internal/testutil"
)

// TestAssetsNonEmpty 确认两个脚本都真的嵌进来了（embed 路径写错时此处失败）。
func TestAssetsNonEmpty(t *testing.T) {
	for _, name := range Names() {
		raw, err := Script(name)
		if err != nil {
			t.Fatalf("%s 读取失败：%v", name, err)
		}
		if len(raw) < 1024 {
			t.Fatalf("%s 只有 %d 字节，明显不是完整安装器", name, len(raw))
		}
		// 二进制内容混进来通常是 embed 写错文件。
		if bytes.ContainsRune(raw, 0) {
			t.Fatalf("%s 含 NUL 字节，不是文本脚本", name)
		}
	}
}

// TestAssetsMatchBaseline 保证内嵌副本与 docs 下的基线逐字节一致。
func TestAssetsMatchBaseline(t *testing.T) {
	cases := map[string]string{
		ShName: testutil.RepoPath(t, "docs/assets/baseline/setup.sh"),
		PSName: testutil.RepoPath(t, "docs/assets/baseline/setup.ps1"),
	}
	for name, path := range cases {
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("读取基线 %s 失败：%v", path, err)
		}
		got, err := Script(name)
		if err != nil {
			t.Fatalf("%s 读取失败：%v", name, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s 与基线 %s 不一致：内嵌 %d 字节 / 基线 %d 字节；请同步两份文件", name, path, len(got), len(want))
		}
	}
}

// TestRenderReplacesOrigin 校验默认地址被替换，且只改一处、不破坏其余内容。
func TestRenderReplacesOrigin(t *testing.T) {
	const origin = "http://127.0.0.1:17963"
	sh, err := Render(ShName, origin)
	if err != nil {
		t.Fatalf("渲染 setup.sh 失败：%v", err)
	}
	if !strings.Contains(string(sh), "DEFAULT_ORIGIN='"+origin+"'") {
		t.Fatal("setup.sh 的默认地址未替换")
	}
	if strings.Contains(string(sh), defaultOrigin) {
		t.Fatal("替换后仍残留旧默认地址")
	}
	ps, err := Render(PSName, origin)
	if err != nil {
		t.Fatalf("渲染 setup.ps1 失败：%v", err)
	}
	if !strings.Contains(string(ps), "$defaultOrigin = '"+origin+"'") {
		t.Fatal("setup.ps1 的默认地址未替换")
	}
}

// TestRenderTrimsTrailingSlash 校验 `http://host:port/` 不会生成双斜杠地址。
func TestRenderTrimsTrailingSlash(t *testing.T) {
	sh, err := Render(ShName, "http://127.0.0.1:7864/")
	if err != nil {
		t.Fatalf("渲染失败：%v", err)
	}
	if strings.Contains(string(sh), "7864/'") {
		t.Fatal("末尾斜杠未去掉")
	}
}

// TestRenderRejectsEmptyOrigin 校验空地址被拒绝（生成空默认值的脚本等于发个坏工具）。
func TestRenderRejectsEmptyOrigin(t *testing.T) {
	if _, err := Render(ShName, "  "); err == nil {
		t.Fatal("空地址应报错")
	}
}

// TestRenderRejectsUnknown 校验未知脚本名不被当成可下发资源。
func TestRenderRejectsUnknown(t *testing.T) {
	if _, err := Render("setup.bat", "http://127.0.0.1:7864"); err == nil {
		t.Fatal("未知脚本名应报错")
	}
}
