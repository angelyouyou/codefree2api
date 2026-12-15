// desktop_selftest_common.go 提供桌面端自检的公共记录器与汇总输出。
//
// 两个平台的检查项不同（AppKit 的 NSStatusItem 与 Win32 的 Shell_NotifyIcon），但
// "打印一行 OK/FAIL + 汇总 SELFTEST_JSON + 退出码"的契约必须一致：部署与发布脚本
// 按同一套字段解析两端的输出，契约一旦分叉，脚本就得为每个平台各写一份解析。
package desktopapp

import (
	"encoding/json"
	"fmt"
	"io"
)

// 自检共用的固定输入。
const (
	// selfTestConsoleURL 是自检用的控制台地址，端口取默认监听端口，保证与真实运行一致。
	selfTestConsoleURL = "http://127.0.0.1:7864/console/"
	// selfTestAuthStatus 是喂给菜单模型的授权状态：只要非空，菜单就会渲染出状态项，
	// 从而让"项数/文案"的比对覆盖到只读项。
	selfTestAuthStatus = "selftest"
)

// selfTestCheck 是一条自检结果，既打印给人看，也汇成 JSON 给脚本解析。
type selfTestCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// selfTestRecorder 收集并即时打印自检结果。
//
// 即时打印而不是最后统一打印：中途因"环境不具备"提前返回时，已经跑过的检查也必须
// 出现在输出里——否则用户只看到"跳过"，不知道前面几步是否正常。
type selfTestRecorder struct {
	stdout io.Writer
	checks []selfTestCheck
}

// newSelfTestRecorder 构造记录器。
func newSelfTestRecorder(stdout io.Writer) *selfTestRecorder {
	return &selfTestRecorder{stdout: stdout}
}

// record 记录一条结果并立刻打印；返回值便于调用方"失败即提前返回"。
func (r *selfTestRecorder) record(name string, ok bool, detail string) bool {
	r.checks = append(r.checks, selfTestCheck{Name: name, OK: ok, Detail: detail})
	mark := "OK  "
	if !ok {
		mark = "FAIL"
	}
	line := "  " + mark + " " + name
	if detail != "" {
		line += "  [" + detail + "]"
	}
	fmt.Fprintln(r.stdout, line)
	return ok
}

// summarizeSelfTest 统计失败条数，供两端的 JSON 载荷复用。
func summarizeSelfTest(checks []selfTestCheck) (failed int) {
	for _, c := range checks {
		if !c.OK {
			failed++
		}
	}
	return failed
}

// finishSelfTest 打印机器可解析的一行 JSON 与人读的汇总，并给出退出码。
//
// payload 由各平台自己拼（Windows 多 window_class/actions 字段），这里只负责
// "序列化 → 打印 → 计算退出码"这段两端完全相同的收尾。
func finishSelfTest(stdout io.Writer, payload any, checks []selfTestCheck) int {
	if raw, err := json.Marshal(payload); err == nil {
		fmt.Fprintf(stdout, "SELFTEST_JSON: %s\n", raw)
	}
	failed := summarizeSelfTest(checks)
	fmt.Fprintf(stdout, "\n通过 %d，失败 %d\n", len(checks)-failed, failed)
	if failed > 0 {
		return desktopSelfTestFailed
	}
	return desktopSelfTestOK
}
