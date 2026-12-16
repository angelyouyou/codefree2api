// example_test.go 守住发布包里的 config.yaml.example：键覆盖、严格可解析、
// 关键默认值与结构体一致。示例从 package.ps1 的 here-string 挪成独立文件，
// 就是为了让这些断言能在 CI 里跑（见设计文档 §11.1.3 第 9 条）。

package config

import (
	"bytes"
	"os"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"codefree2api/internal/testutil"
)

// exampleRel 是仓库内 config.yaml.example 的位置（相对仓库根）。
// 该文件被 packaging/windows/package.ps1 原样打进 zip（不再内嵌 here-string），
// 所以这里读到什么，用户拿到的就是什么。绝对路径由 testutil.RepoPath 解析，
// 不再从包目录写 ../../../ 硬跳。
const exampleRel = "deploy/windows/config.yaml.example"

// yamlKeysOf 从 fileConfig 的结构标签里取出"这个程序认识的配置文件键"。
// 用反射而不是手抄列表：加字段忘了改这里，测试仍会覆盖到新键。
func yamlKeysOf(t *testing.T) map[string]bool {
	t.Helper()
	typ := reflect.TypeOf(fileConfig{})
	keys := make(map[string]bool, typ.NumField())
	for i := 0; i < typ.NumField(); i++ {
		tag := typ.Field(i).Tag.Get("yaml")
		if tag == "" || tag == "-" {
			continue
		}
		keys[strings.Split(tag, ",")[0]] = true
	}
	return keys
}

// documentedKey 判断示例里是否"提到了"某个键：无论是生效行（`key: v`）
// 还是注释掉的提示行（`# key: v`），都算写进了示例。
// 只要出现即可——示例的意图是"这个键存在、怎么填"，是否默认生效由注释决定。
func documentedKey(text, key string) bool {
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "#"))
		if strings.HasPrefix(trimmed, key+":") {
			return true
		}
	}
	return false
}

// TestConfigExampleDocumentsEveryKey 守住"示例覆盖全部键"这条以前只能靠人肉核对的验收。
//
// 之前的写法把示例内嵌在 package.ps1 的 here-string 里，Go 测试读不到，
// 文档只好如实标注"键覆盖率是人工检查、没有自动断言"（v1.21 已知缺口）。
// 把示例挪成独立文件后，这条缺口由本测试闭合。
func TestConfigExampleDocumentsEveryKey(t *testing.T) {
	raw, err := os.ReadFile(testutil.RepoPath(t, exampleRel))
	if err != nil {
		t.Fatalf("读不到发布包示例 %s：%v（它被打进 zip，路径不能随便挪）", testutil.RepoPath(t, exampleRel), err)
	}
	if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		t.Error("config.yaml.example 带 UTF-8 BOM：Windows 记事本之外的解析器可能把 BOM 当键名的一部分")
	}

	text := string(raw)
	for key := range yamlKeysOf(t) {
		if !documentedKey(text, key) {
			t.Errorf("config.yaml.example 没有提到键 %q：新增配置项时要同步示例，否则用户不知道它能配", key)
		}
	}
}

// TestConfigExampleParsesStrictly 保证示例本身能过我们的严格解析：
// 生效的键（未注释的行）不能有拼写错误，否则用户"照着示例改"会直接启动失败。
func TestConfigExampleParsesStrictly(t *testing.T) {
	raw, err := os.ReadFile(testutil.RepoPath(t, exampleRel))
	if err != nil {
		t.Fatalf("读不到发布包示例 %s：%v", testutil.RepoPath(t, exampleRel), err)
	}
	var fc fileConfig
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true) // 与 loadFile 一致：拼错的键报错
	if err := dec.Decode(&fc); err != nil {
		t.Fatalf("config.yaml.example 过不了严格解析（示例写错等于教用户写错）：%v", err)
	}
}

// TestConfigExampleDoesNotPinClientVersion 守住示例不复制 client_version 字面量：
// 默认值来自 src/internal/config/client_version.txt，示例只提示键名即可。
func TestConfigExampleDoesNotPinClientVersion(t *testing.T) {
	raw, err := os.ReadFile(testutil.RepoPath(t, exampleRel))
	if err != nil {
		t.Fatalf("读不到发布包示例 %s：%v", testutil.RepoPath(t, exampleRel), err)
	}
	var fc fileConfig
	if err := yaml.Unmarshal(raw, &fc); err != nil {
		t.Fatalf("解析示例失败：%v", err)
	}
	if fc.ClientVersion != nil {
		t.Fatalf("示例里出现生效的 client_version=%q；默认值只应来自 client_version.txt", *fc.ClientVersion)
	}
}

// TestConfigExampleImportLocalAuthOff 断言示例里 import_local_auth 显式写成 false，
// 与默认值、与原版 -help 的 flag 默认值三者一致。
// 示例若写成 true，用户复制后行为就和"默认"不同了——这种不一致最难查。
func TestConfigExampleImportLocalAuthOff(t *testing.T) {
	raw, err := os.ReadFile(testutil.RepoPath(t, exampleRel))
	if err != nil {
		t.Fatalf("读不到发布包示例 %s：%v", testutil.RepoPath(t, exampleRel), err)
	}
	var fc fileConfig
	if err := yaml.Unmarshal(raw, &fc); err != nil {
		t.Fatalf("解析示例失败：%v", err)
	}
	if fc.ImportLocalAuth == nil {
		t.Fatal("示例里没有生效的 import_local_auth 行：要么显式写 false，要么删掉这一行，别留半截")
	}
	if *fc.ImportLocalAuth {
		t.Error("示例里 import_local_auth 写成了 true，会与默认值（false）不一致")
	}
	if DefaultImportLocalAuth {
		t.Error("DefaultImportLocalAuth 应为 false（原版 -help 的 bool flag 未标 default true）")
	}
}
