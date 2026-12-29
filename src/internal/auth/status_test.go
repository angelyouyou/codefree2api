// status_test.go 验证授权状态判断的单一真源：Ready 覆盖有效授权与环境变量两种可用状态。
package auth

import "testing"

// TestStatusReady 验证只有有效授权与环境变量凭据被视为就绪。
func TestStatusReady(t *testing.T) {
	cases := map[Status]bool{
		StatusAuthorized:      true,
		StatusEnvironment:     true,
		StatusExpired:         false,
		StatusUnauthenticated: false,
		"":                    false,
	}
	for status, want := range cases {
		if got := status.Ready(); got != want {
			t.Fatalf("Status(%q).Ready() = %v，期望 %v", status, got, want)
		}
	}
}
