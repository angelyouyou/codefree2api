// args_test.go 守住 bootstrap 内的短名包装：实现已抽到 cliargs，
// 但调用点仍按旧签名使用；包装一旦错位，启动参数会在最前面静默丢失。

package bootstrap

import "testing"

// 三个包装必须与 cliargs 的行为一致。
func TestCLIArgWrappers(t *testing.T) {
	if value, hasValue, ok := matchFlag("--data-dir=/tmp/cf2", "data-dir"); !ok || !hasValue || value != "/tmp/cf2" {
		t.Fatalf("matchFlag = (%q, %v, %v)", value, hasValue, ok)
	}
	args := []string{"-data-dir", "/tmp/cf2"}
	if value, next := consumeNext(args, 0); value != "/tmp/cf2" || next != 1 {
		t.Fatalf("consumeNext = (%q, %d)", value, next)
	}
	i := 0
	if value, matched := takeFlagValue(args, &i, "data-dir"); !matched || value != "/tmp/cf2" || i != 1 {
		t.Fatalf("takeFlagValue = (%q, %v, i=%d)", value, matched, i)
	}
}
