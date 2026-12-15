// args_test.go 守住 cmd 层共享的参数消费规则：四种写法、缺值、重复参数与越界游标。
//
// 这些规则同时被 bootstrap 与 desktopapp 使用；一旦与旧行为分叉，
// `-print-autostart` 一类部署脚本会先坏在参数解析上。

package cliargs

import "testing"

// MatchFlag 只认 -name / --name / -name=value / --name=value 四种写法。
func TestMatchFlag(t *testing.T) {
	cases := []struct {
		name    string
		arg     string
		wantVal string
		wantHas bool
		wantOK  bool
	}{
		{name: "单横线无值", arg: "-data-dir", wantOK: true},
		{name: "双横线无值", arg: "--data-dir", wantOK: true},
		{name: "单横线带值", arg: "-data-dir=/tmp/cf2", wantVal: "/tmp/cf2", wantHas: true, wantOK: true},
		{name: "双横线带值", arg: "--data-dir=/tmp/cf2", wantVal: "/tmp/cf2", wantHas: true, wantOK: true},
		{name: "空值也算显式给值", arg: "-data-dir=", wantHas: true, wantOK: true},
		{name: "三横线不匹配", arg: "---data-dir", wantOK: false},
		{name: "短选项不匹配", arg: "-data", wantOK: false},
		{name: "名字前缀不匹配", arg: "-data-dir-extra", wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			value, hasValue, ok := MatchFlag(tc.arg, "data-dir")
			if value != tc.wantVal || hasValue != tc.wantHas || ok != tc.wantOK {
				t.Fatalf("MatchFlag(%q) = (%q, %v, %v)，期望 (%q, %v, %v)",
					tc.arg, value, hasValue, ok, tc.wantVal, tc.wantHas, tc.wantOK)
			}
		})
	}
}

// ConsumeNext 只在确实存在下一个参数时推进游标。
func TestConsumeNext(t *testing.T) {
	args := []string{"-data-dir", "/tmp/cf2"}
	if got, next := ConsumeNext(args, 0); got != "/tmp/cf2" || next != 1 {
		t.Fatalf("中间位置 = (%q, %d)，期望 (/tmp/cf2, 1)", got, next)
	}
	if got, next := ConsumeNext(args, 1); got != "" || next != 1 {
		t.Fatalf("末尾位置 = (%q, %d)，期望 (\"\", 1)", got, next)
	}
	if got, next := ConsumeNext(nil, 0); got != "" || next != 0 {
		t.Fatalf("空参数 = (%q, %d)，期望 (\"\", 0)", got, next)
	}
}

// TakeFlagValue 区分 -name=value 与 -name value，并把游标推进到值上。
func TestTakeFlagValue(t *testing.T) {
	args := []string{"-data-dir=/tmp/a", "-data-dir", "/tmp/b", "-other"}
	i := 0
	if value, matched := TakeFlagValue(args, &i, "data-dir"); value != "/tmp/a" || !matched || i != 0 {
		t.Fatalf("等号写法 = (%q, %v, i=%d)", value, matched, i)
	}
	i = 1
	if value, matched := TakeFlagValue(args, &i, "data-dir"); value != "/tmp/b" || !matched || i != 2 {
		t.Fatalf("分开写法 = (%q, %v, i=%d)", value, matched, i)
	}
	i = 3
	if value, matched := TakeFlagValue(args, &i, "data-dir"); value != "" || matched || i != 3 {
		t.Fatalf("不匹配 = (%q, %v, i=%d)", value, matched, i)
	}
}
