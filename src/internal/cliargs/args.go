// args.go 提供 cmd 层共享的"轻量参数扫描"工具。
//
// 为什么不用 flag 包：这些开关（`-print-autostart`、`-print-firewall-command` 等）
// 必须在 config.LoadWith 之前处理，而 config 已经用 flag 建了自己的 FlagSet；
// 再建一个会把"未知参数"变成两次报错，也会让 `-h` 的输出分成两套。
// 因此在最前面用"字符串匹配 + 手工消费下一个参数"扫一遍，规则与旧实现逐字一致：
//   - `-name value` 与 `-name=value` 等价；单独写成 `-data-dir` 而没有值时取空串。
//   - 同一个参数重复出现时以最后一次为准（顺序扫描、后写覆盖）。
//   - 值即使以 `-` 开头也照收（旧行为），只有 `-print-autostart` 例外——见 desktop.go。
package cliargs

import "strings"

// matchFlag 判断 arg 是否为 name 选项，并取出它的值。
//
// 只认 `-name` / `--name` / `-name=value` / `--name=value` 四种写法（与旧实现相同）：
// 多余的前导 `-` 或短选项缩写一律不匹配，避免把用户笔误当成合法开关。
func MatchFlag(arg, name string) (value string, hasValue, ok bool) {
	switch {
	case arg == "-"+name || arg == "--"+name:
		return "", false, true
	case strings.HasPrefix(arg, "-"+name+"="):
		return arg[len(name)+2:], true, true
	case strings.HasPrefix(arg, "--"+name+"="):
		return arg[len(name)+3:], true, true
	}
	return "", false, false
}

// consumeNext 取出 args[i] 后面那个参数并把游标前移一格。
//
// 没有下一个参数时返回空串且游标不动：调用方据此区分"没给值"与"给了空串"，
// 与旧实现里 value() 闭包的行为一致。
func ConsumeNext(args []string, i int) (string, int) {
	if i+1 >= len(args) {
		return "", i
	}
	return args[i+1], i + 1
}

// takeFlagValue 处理一个带值开关：命中时返回它的值，并推进调用方的游标。
//
// 单独抽出来是为了让"开关-值"的消费规则只有一处实现；调用方只写下开关名，
// 不用再为每个开关重复 `-name value` / `-name=value` 两套分支。
func TakeFlagValue(args []string, i *int, name string) (value string, matched bool) {
	value, hasValue, ok := MatchFlag(args[*i], name)
	if !ok {
		return "", false
	}
	if !hasValue {
		value, *i = ConsumeNext(args, *i)
	}
	return value, true
}
