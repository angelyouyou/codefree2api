// desktop_shell_enabled.go 保存"这次运行是否按桌面形态处理"的进程级开关。
//
// 默认值来自 internal/desktopapp 的构建标签；测试会临时改写它，覆盖无 GUI 分支。
// 它留在 cmd 层而不是 desktopapp：决定端口回退与设置页注入的是应用编排，不是外壳本身。
package bootstrap

import "codefree2api/internal/desktopapp"

var desktopShellEnabled = desktopapp.Built
