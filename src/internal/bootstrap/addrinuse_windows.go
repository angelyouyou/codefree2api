//go:build windows

// addrinuse_windows.go 判定监听失败是否由"端口被占用"引起，并找出占用者 PID（Windows 实现）。
//
// 为什么不能复用 syscall.EADDRINUSE：Windows 上 net.Listen 返回的是 WSA 错误码
// （WSAEADDRINUSE = 10048，即 ERROR_ADDRESS_IN_USE 的 Winsock 版本），而 syscall 包
// 里那个 EADDRINUSE 是给 os 层用的 POSIX 风格常量，两者数值不同、errors.Is 不成立。
// 因此这里显式使用 10048，并在用例 TestRunReportsPortInUse 中实测覆盖。
//
// 找 PID 为什么用 iphlpapi 而不是 `netstat -ano`：netstat 的输出要按语言/版本猜列位置，
// 而 GetExtendedTcpTable 是同一份内核数据的结构化接口——直接遍历行即可，也不额外起进程。
// 用例 TestListenerPID_FindsSelf 会自己开一个监听再回头看 PID 是否等于当前进程，属于实测而非模拟。

package bootstrap

import (
	"errors"
	"net"
	"strconv"
	"syscall"
	"unsafe"
)

// wsaEADDRINUSE 是 Winsock 的"地址已被占用"错误码（对应 ERROR_ADDRESS_IN_USE=100）。
const wsaEADDRINUSE = syscall.Errno(10048)

// isAddrInUse 逐层剥开 *net.OpError / *os.SyscallError，比较最内层 errno。
func isAddrInUse(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == wsaEADDRINUSE
	}
	return false
}

// TCP 表查询的 Win32 常量。
const (
	// tcpTableOwnerPIDListener 对应 C 里的 TCP_TABLE_OWNER_PID_LISTENER（只列监听态套接字）。
	tcpTableOwnerPIDListener = 3
	// tcpTableSortByPort 是 GetExtendedTcpTable 的 bOrder=TRUE：按端口排序，便于人工核对。
	tcpTableSortByPort = 1
	// tcpTableHeaderSize 是表头 dwNumEntries 的字节数（一个 DWORD），行数据紧排在其后。
	tcpTableHeaderSize = 4
	// maxTCPPort 是合法端口上界（>0 且 ≤65535）；越界输入直接拒绝，不去查表。
	maxTCPPort = 65535
)

var (
	modIPHelperAPI            = syscall.NewLazyDLL("iphlpapi.dll")
	procGetExtendedTcpTable   = modIPHelperAPI.NewProc("GetExtendedTcpTable")
	errListenerPIDUnavailable = errors.New("无法获取占用端口的进程")
)

// mibTCPRowOwnerPID 对应 MIB_TCPROW_OWNER_PID（6 个 DWORD，顺序与 Win32 头文件一致）。
//
// 字段必须逐个声明而不是用数组：解析时靠偏移取值，顺序写错就会读到别的字段，
// 且这种错误在编译期看不出来，只能在 TestListenerPID_FindsSelf 里暴露。
type mibTCPRowOwnerPID struct {
	State      uint32
	LocalAddr  uint32
	LocalPort  uint32
	RemoteAddr uint32
	RemotePort uint32
	OwningPID  uint32
}

// listenerPID 返回在 listenAddr 对应端口上处于监听态的进程 PID。
//
// 只按端口匹配、不比对地址：用户给的地址可能是 ":7897"（绑定全部网卡），
// 也可能写成具体 IP，而记录里两种情况都会出现，比对地址反而会漏。
func listenerPID(listenAddr string) (int, error) {
	port, err := parseListenerPort(listenAddr)
	if err != nil {
		return 0, err
	}
	buf, err := readTCPListenerTable()
	if err != nil {
		return 0, err
	}
	return findListenerPID(buf, port)
}

// parseListenerPort 从 host:port 里取端口并做范围校验。
func parseListenerPort(listenAddr string) (int, error) {
	_, portStr, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return 0, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > maxTCPPort {
		return 0, errListenerPIDUnavailable
	}
	return port, nil
}

// readTCPListenerTable 读取"监听态套接字 → 拥有者 PID"表。
//
// 两次调用同一接口是 Win32 的固定用法：第一次传空缓冲区只为拿到所需大小
// （必然返回 ERROR_INSUFFICIENT_BUFFER=122），第二次才真正填表。
func readTCPListenerTable() ([]byte, error) {
	var size uint32
	_, _, _ = procGetExtendedTcpTable.Call(
		0, uintptr(unsafe.Pointer(&size)),
		tcpTableSortByPort, syscall.AF_INET, tcpTableOwnerPIDListener, 0,
	)
	if size == 0 {
		return nil, errListenerPIDUnavailable
	}
	buf := make([]byte, size)
	ret, _, _ := procGetExtendedTcpTable.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
		tcpTableSortByPort,
		syscall.AF_INET,
		tcpTableOwnerPIDListener,
		0,
	)
	if ret != 0 {
		return nil, errListenerPIDUnavailable
	}
	return buf, nil
}

// findListenerPID 在表里按端口找监听者；表头与越界行都要挡住，避免读到别的内存。
func findListenerPID(buf []byte, port int) (int, error) {
	if len(buf) < tcpTableHeaderSize {
		return 0, errListenerPIDUnavailable
	}
	// 表结构：DWORD dwNumEntries，随后是紧排的行数组。
	count := *(*uint32)(unsafe.Pointer(&buf[0]))
	rowSize := int(unsafe.Sizeof(mibTCPRowOwnerPID{}))
	for i := 0; i < int(count); i++ {
		off := tcpTableHeaderSize + i*rowSize
		if off+rowSize > len(buf) {
			break
		}
		row := (*mibTCPRowOwnerPID)(unsafe.Pointer(&buf[off]))
		// LocalPort 是网络字节序（大端）放在低 16 位，必须转回来再比。
		if int(ntohs(uint16(row.LocalPort))) == port && row.OwningPID != 0 {
			return int(row.OwningPID), nil
		}
	}
	return 0, errListenerPIDUnavailable
}

// ntohs 做 16 位字节序转换（等价于 C 的 ntohs）。
func ntohs(v uint16) uint16 {
	return v<<8 | v>>8
}
