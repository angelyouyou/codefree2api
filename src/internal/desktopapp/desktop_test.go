// desktop_test.go 覆盖 cmd 层与 GUI 无关的部分：控制台地址推导、菜单装配、空实现的安全性。
//
// 真正"图标有没有出现"必须人工验收；这里守住的是两件容易悄悄坏掉的事：
// 1) 监听在 0.0.0.0 时菜单里不能出现打不开的地址；
// 2) 无 GUI 构建里 Run 必须立刻返回，否则 run 会白起一个永不结束的 goroutine。
package desktopapp

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"codefree2api/internal/desktop"
)

// 控制台地址推导：通配监听地址必须换成回环地址，端口取实际监听值。
func TestConsoleURL_TC_WIN_01(t *testing.T) {
	cases := []struct {
		name       string
		listenAddr string
		advertised string
		want       string
	}{
		{"常规", "127.0.0.1:8787", "", "http://127.0.0.1:8787/console/"},
		{"通配地址换回环", "0.0.0.0:9000", "", "http://127.0.0.1:9000/console/"},
		{"IPv6 通配换回环", "[::]:9000", "", "http://127.0.0.1:9000/console/"},
		{"IPv6 具体地址保留", "[::1]:9000", "", "http://[::1]:9000/console/"},
		{"显式覆盖优先", "127.0.0.1:8787", "https://gw.example.com/console/", "https://gw.example.com/console/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := consoleURL(tc.listenAddr, tc.advertised); got != tc.want {
				t.Fatalf("consoleURL(%q, %q) = %q，期望 %q", tc.listenAddr, tc.advertised, got, tc.want)
			}
		})
	}
}

// 菜单内容来自 internal/desktop，cmd 层只负责把它和运行时状态拼起来。
func TestMenuFor_TC_MAC_01(t *testing.T) {
	cfg := desktopConfig{ConsoleURL: "http://127.0.0.1:8787/console/", Version: "1.2.3"}
	menu := menuFor(cfg, "authorized", true)
	if len(menu.Items) == 0 {
		t.Fatal("菜单不应为空")
	}
	// 菜单只写动作名、不拼 URL（地址在控制台页可查）；这里锁住「是哪一项」与「没把地址拼进来」。
	if menu.Items[0].ID != desktop.ActionOpenConsole {
		t.Fatalf("首项应是打开 CodeFree 2API 页面，实际 %q", menu.Items[0].ID)
	}
	if strings.Contains(menu.Items[0].Label, "://") {
		t.Fatalf("首项不应打印控制台地址：%q", menu.Items[0].Label)
	}
	// 状态行位置随菜单增项而变，按 ID 找而不是写死下标——否则每加一项都要改一串测试。
	statusLabel := ""
	for _, item := range menu.Items {
		if item.ID == desktop.IDStatus {
			statusLabel = item.Label
		}
	}
	if !strings.Contains(statusLabel, "已授权") {
		t.Fatalf("状态行应反映入参：%q", statusLabel)
	}
	// 未配置日志文件时，cmd 层必须把「打开日志」传成置灰（而不是让菜单层自己猜）。
	for _, item := range menu.Items {
		if item.ID == desktop.ActionOpenLog && !item.Disabled {
			t.Fatal("cfg 没给 LogPath 时「打开日志」应置灰")
		}
	}
}

// 无 GUI 构建里 Run 必须立即返回；带 GUI 的构建则跳过（它会阻塞跑消息循环）。
func TestStubDesktopRunReturnsImmediately_TC_BLD_04(t *testing.T) {
	shell := newDesktop(desktopConfig{Version: "test"})
	// 先判 Enabled 再动 setter：带桌面端的构建里 SetAuthStatus/SetAutostart 会去碰窗口系统
	// （macOS 上是 dispatch 到主线程改 NSMenu），从测试 goroutine 里调用属于越界使用。
	if shell.Enabled() {
		t.Skip("本构建带桌面端，Run 会阻塞，改由人工验收")
	}
	shell.SetAuthStatus("authorized")
	shell.SetAutostart(true)
	done := make(chan struct{})
	go func() {
		shell.Run(context.Background(), func() {})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("无 GUI 构建的 Run 必须立即返回")
	}
}

// autostartPrintCase 是一条 -print-autostart / -apply-autostart 的期望：
// handled 表示是否由该分支接管，code 是期望退出码，wantOut/wantErr 是必须出现的片段。
type autostartPrintCase struct {
	name        string
	args        []string
	wantHandled bool
	wantCode    int
	wantOut     []string
	wantErr     []string
}

// autostartPrintCases 是 TestPrintAutostartIfRequested_TC_MAC_03 的用例表。
// 放到包级是为了让用例函数只表达"逐项断言"，不被几十行数据淹没。
var autostartPrintCases = []autostartPrintCase{
	{
		name:        "plist 含标签与可执行路径",
		args:        []string{"-print-autostart", "plist", "-data-dir", `C:\data\cf2api`, "-exe", `C:\app\gateway.exe`},
		wantHandled: true,
		wantOut:     []string{"com.codefree2api.agent", "gateway.exe", "RunAtLoad"},
	},
	{
		name:        "schtasks 含登录触发与删除命令",
		args:        []string{"--print-autostart=schtasks", "-data-dir", `C:\data\cf2api`},
		wantHandled: true,
		wantOut:     []string{"/SC ONLOGON", "schtasks.exe /Delete", "codefree2api"},
	},
	{
		name:        "status 输出中文状态",
		args:        []string{"-print-autostart", "status", "-data-dir", `C:\data\cf2api`},
		wantHandled: true,
		wantOut:     []string{"开机自启："},
	},
	{
		name:        "未知格式报错并退出 2",
		args:        []string{"-print-autostart", "registry"},
		wantHandled: true,
		wantCode:    2,
		wantErr:     []string{"只支持 plist / schtasks / run / status"},
	},
	{
		name:        "run 输出注册表写入与删除命令",
		args:        []string{"-print-autostart", "run", "-exe", `C:\Program Files\CodeFree\codefree2api-server.exe`, "-data-dir", `C:\data\cf2api`},
		wantHandled: true,
		wantOut: []string{
			`reg add "HKCU\Software\Microsoft\Windows\CurrentVersion\Run" /v CodeFree2API`,
			`/d "\"C:\Program Files\CodeFree\codefree2api-server.exe\" -desktop"`,
			`reg delete "HKCU\Software\Microsoft\Windows\CurrentVersion\Run" /v CodeFree2API /f`,
		},
	},
	{
		name:        "非法 on/off 值报错",
		args:        []string{"-apply-autostart", "yes"},
		wantHandled: true,
		wantCode:    2,
		wantErr:     []string{"只接受 on / off"},
	},
	{
		name:        "不带参数不接管进程",
		args:        []string{"-listen-addr", "127.0.0.1:8787"},
		wantHandled: false,
	},
}

// -print-autostart 的输出就是部署脚本写进系统的内容，因此必须逐项断言：
// 包脚本一旦拿到空配置，用户看到的是"开机自启已开启"但系统里什么都没有。
func TestPrintAutostartIfRequested_TC_MAC_03(t *testing.T) {
	for _, tc := range autostartPrintCases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			handled, code := printAutostartIfRequested(tc.args, &out, &errOut)
			if handled != tc.wantHandled {
				t.Fatalf("handled = %v，期望 %v", handled, tc.wantHandled)
			}
			if code != tc.wantCode {
				t.Fatalf("code = %d，期望 %d（stderr=%q）", code, tc.wantCode, errOut.String())
			}
			for _, want := range tc.wantOut {
				if !strings.Contains(out.String(), want) {
					t.Fatalf("stdout 缺少 %q：\n%s", want, out.String())
				}
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(errOut.String(), want) {
					t.Fatalf("stderr 缺少 %q：\n%s", want, errOut.String())
				}
			}
		})
	}
}
