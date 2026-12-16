// envfile_test.go 覆盖 .env 解析、显式路径与数据目录补载。
package bootstrap

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// clearCIEnv 让本地用例不受 CI 环境变量影响，能显式验证 .env 加载。
func clearCIEnv(t *testing.T) {
	t.Helper()
	t.Setenv("CI", "")
	t.Setenv("GITHUB_ACTIONS", "")
}

// unsetEnvForTest 在用例期间移除变量，结束后恢复原值。
func unsetEnvForTest(t *testing.T, key string) {
	t.Helper()
	old, ok := os.LookupEnv(key)
	t.Cleanup(func() {
		if ok {
			_ = os.Setenv(key, old)
			return
		}
		_ = os.Unsetenv(key)
	})
	_ = os.Unsetenv(key)
}

// TestApplyEnvFileParsesAndKeepsRealEnv 验证注释/引号/export 解析，且真实环境变量优先。
func TestApplyEnvFileParsesAndKeepsRealEnv(t *testing.T) {
	keys := []string{"CODEFREE_TEST_A", "CODEFREE_TEST_B", "CODEFREE_TEST_C", "CODEFREE_TEST_D", "CODEFREE_TEST_E"}
	for _, key := range keys {
		unsetEnvForTest(t, key)
	}
	t.Setenv("CODEFREE_TEST_A", "from-env")

	path := filepath.Join(t.TempDir(), ".env")
	raw := []byte(`
# 注释
CODEFREE_TEST_A=from-file
CODEFREE_TEST_B=plain
export CODEFREE_TEST_C="quoted value"
CODEFREE_TEST_D='single quoted'
CODEFREE_TEST_E=value # inline comment
1BAD=ignored
BAD-LINE
`)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := applyEnvFile(path); err != nil {
		t.Fatalf("applyEnvFile: %v", err)
	}

	checks := map[string]string{
		"CODEFREE_TEST_A": "from-env",
		"CODEFREE_TEST_B": "plain",
		"CODEFREE_TEST_C": "quoted value",
		"CODEFREE_TEST_D": "single quoted",
		"CODEFREE_TEST_E": "value",
	}
	for key, want := range checks {
		if got := os.Getenv(key); got != want {
			t.Errorf("%s = %q，期望 %q", key, got, want)
		}
	}
	if got := os.Getenv("1BAD"); got != "" {
		t.Errorf("非法键名不应写入环境变量，实际 %q", got)
	}
}

// TestLoadDotEnvUsesExplicitPath 验证 CODEFREE_ENV_FILE 指定的 .env 会被加载。
func TestLoadDotEnvUsesExplicitPath(t *testing.T) {
	clearCIEnv(t)
	unsetEnvForTest(t, "CODEFREE_TEST_EXPLICIT")
	path := filepath.Join(t.TempDir(), "custom.env")
	if err := os.WriteFile(path, []byte("CODEFREE_TEST_EXPLICIT=ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvFile, path)
	var stderr bytes.Buffer

	loadDotEnv(&stderr)

	if got := os.Getenv("CODEFREE_TEST_EXPLICIT"); got != "ok" {
		t.Fatalf("显式 .env 未生效，实际 %q", got)
	}
	if stderr.Len() != 0 {
		t.Fatalf("显式 .env 正常时不应告警：%s", stderr.String())
	}
}

// TestLoadDotEnvSkippedInCI 验证 CI 下不读取 .env，只认环境变量。
func TestLoadDotEnvSkippedInCI(t *testing.T) {
	unsetEnvForTest(t, "CODEFREE_TEST_CI_SKIP")
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("CODEFREE_TEST_CI_SKIP=from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvFile, path)
	t.Setenv("CI", "true")
	t.Setenv("GITHUB_ACTIONS", "true")
	var stderr bytes.Buffer

	loadDotEnv(&stderr)
	loadDataDirEnvFile(filepath.Dir(path), &stderr)

	if got := os.Getenv("CODEFREE_TEST_CI_SKIP"); got != "" {
		t.Fatalf("CI 下不应加载 .env，实际 %q", got)
	}
	if stderr.Len() != 0 {
		t.Fatalf("CI 下跳过 .env 不应告警：%s", stderr.String())
	}
}

// TestLoadDataDirEnvFile 验证配置确定后补载数据目录下的 .env。
func TestLoadDataDirEnvFile(t *testing.T) {
	clearCIEnv(t)
	unsetEnvForTest(t, "CODEFREE_TEST_DATADIR")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("CODEFREE_TEST_DATADIR=ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer

	loadDataDirEnvFile(dir, &stderr)

	if got := os.Getenv("CODEFREE_TEST_DATADIR"); got != "ok" {
		t.Fatalf("数据目录 .env 未生效，实际 %q", got)
	}
	if stderr.Len() != 0 {
		t.Fatalf("数据目录 .env 正常时不应告警：%s", stderr.String())
	}
}
