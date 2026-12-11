//go:build !windows

// addrinuse_unix.go 判定监听失败是否由"端口被占用"引起，并找出占用者 PID（macOS / Linux 实现）。
//
// Unix 上 net.Listen 的底层 errno 就是 EADDRINUSE（macOS 48、Linux 98），
// 与 syscall.EADDRINUSE 一致，因此直接 errors.Is 即可；内层还有
// *net.OpError / *os.SyscallError 两层包装，errors.Is 会自动逐层展开。
//
// 找 PID 用 `lsof -t`：macOS 与多数 Linux 发行版自带 lsof，且 `-t` 只输出 PID，
// 不用解析列宽或标题行。取不到就返回错误——提示里少一行比给错 PID 好，
// 所以这里绝不做"猜一个"的兜底。**本机（Windows）无法执行这条分支**，属未实测代码。

package main

import (
	"errors"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// errListenerPIDUnavailable 表示没能确定占用端口的进程。
var errListenerPIDUnavailable = errors.New("无法获取占用端口的进程")

// isAddrInUse 判断错误链中是否含 EADDRINUSE。
func isAddrInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE)
}

// listenerPID 用 lsof 查监听指定端口的进程 PID。
func listenerPID(listenAddr string) (int, error) {
	_, portStr, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return 0, err
	}
	if _, err := strconv.Atoi(portStr); err != nil {
		return 0, errListenerPIDUnavailable
	}
	// -n 不做 DNS 反查、-P 不把端口换成服务名：两者都会拖慢且改变输出。
	out, err := exec.Command("lsof", "-nP", "-iTCP:"+portStr, "-sTCP:LISTEN", "-t").Output()
	if err != nil {
		return 0, errListenerPIDUnavailable
	}
	for _, line := range strings.Split(string(out), "\n") {
		if pid, convErr := strconv.Atoi(strings.TrimSpace(line)); convErr == nil && pid > 0 {
			return pid, nil
		}
	}
	return 0, errListenerPIDUnavailable
}
