// config_edge_test.go 覆盖字段写入白名单、路径探测失败与 URL/端口边界。
//
// 这些分支大多只在"用户显式传了空值/坏 URL"或"平台目录探测失败"时触发；
// 直接调用内部函数比构造完整启动流程更能说明失败语义。

package config

import (
	"errors"
	"strings"
	"testing"
)

// 所有字符串字段都必须能通过 set 写入并留下来源；未知字段是编程错误。
func TestSetStringFieldsAndRejectUnknown(t *testing.T) {
	c := &Config{}
	fields := []string{
		FieldListenAddr, FieldAuthMode, FieldDataDir, FieldAuthFile, FieldLocalAuthFile,
		FieldAccessToken, FieldUserID, FieldProjectID, FieldBaseURL, FieldClientVersion,
		FieldSQLitePath, FieldAPIKey, FieldLogFile, FieldLogLevel,
	}
	for _, field := range fields {
		c.set(field, SourceFlag, "value-"+field)
		if c.Source(field) != SourceFlag {
			t.Fatalf("字段 %s 未记录来源", field)
		}
	}
	defer func() {
		if recover() == nil {
			t.Fatal("未知字段应 panic")
		}
	}()
	c.set("not_a_field", SourceFlag, "x")
}

// setBool 只接受 import_local_auth。
func TestSetBoolRejectsOtherFields(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("非布尔字段应 panic")
		}
	}()
	(&Config{}).setBool(FieldAPIKey, SourceFlag, true)
}

// 数据目录探测失败时，configBaseDir 与 resolveDataDir 都要原样返回错误。
func TestPathProbeErrors(t *testing.T) {
	want := errors.New("no home")
	deps := loadDeps{
		getenv:    func(string) string { return "" },
		dataDirOf: func() (string, bool, error) { return "", false, want },
	}
	c := &Config{}
	if _, err := c.configBaseDir(&flagValues{}, deps); !errors.Is(err, want) {
		t.Fatalf("configBaseDir 错误 = %v", err)
	}
	if err := c.resolveDataDir(deps.dataDirOf, func(string) error { return nil }); !errors.Is(err, want) {
		t.Fatalf("resolveDataDir 错误 = %v", err)
	}
	if got := c.preferExecutableConfig("missing.yaml", loadDeps{
		exeDirOf: func() (string, error) { return "", errors.New("no exe") },
	}); got != "missing.yaml" {
		t.Fatalf("exe 探测失败时应保留原路径，实际 %q", got)
	}
}

// URL 解析失败与端口非数字都要带拒绝语义。
func TestValidateURLEdgeCases(t *testing.T) {
	c := &Config{BaseURL: "http://[::1"}
	if err := c.validateBaseURL(); err == nil {
		t.Fatal("非法 URL 应被拒绝")
	}
	host, port, exposed := (&Config{ListenAddr: "127.0.0.1:not-a-port"}).ExposedToNetwork()
	if host != "127.0.0.1" || port != 0 || exposed {
		t.Fatalf("非法端口 = (%q, %d, %v)", host, port, exposed)
	}
}

// 校验顺序固定：核心项先失败时不再检查后面的 URL/路径。
func TestValidateStopsAtFirstFailure(t *testing.T) {
	c := &Config{DataDir: " ", BaseURL: "not a url"}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "data_dir") {
		t.Fatalf("应优先报 data_dir，实际 %v", err)
	}
}
