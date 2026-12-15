// args.go 保留 bootstrap 内的短名调用；解析规则已抽到 internal/cliargs，
// 让桌面壳（internal/desktopapp）与命令行共用同一套参数消费语义。
package bootstrap

import "codefree2api/internal/cliargs"

func matchFlag(arg, name string) (value string, hasValue, ok bool) {
	return cliargs.MatchFlag(arg, name)
}

func consumeNext(args []string, i int) (string, int) {
	return cliargs.ConsumeNext(args, i)
}

func takeFlagValue(args []string, i *int, name string) (value string, matched bool) {
	return cliargs.TakeFlagValue(args, i, name)
}
