//go:build windows

// securefile_windows.go —— 在 Windows 上把"私有权限"真正落到 DACL 上。
//
// 为什么需要这个文件：Go 的 `os.Chmod(0o600)` 在 Windows 上**几乎不做任何事**——
// 它只能翻转只读位，读写权限仍由继承来的 DACL 决定。也就是说"凭据文件 0600"这句话
// 在 Windows 上一直是**没兑现的**（见《设计文档》§9.1 的已知缺口与 RTM 的 UC-OPS-06）：
// `%APPDATA%\codefree2api\codefree-auth.json` 默认继承用户目录的 ACE，
// 同机其他账号、甚至某些以其他身份运行的服务，都可能读到 access/refresh/cf 令牌。
//
// 做法：把目标的 DACL 换成"受保护"（SE_DACL_PROTECTED，断开父目录继承）+ 三条
// FILE_ALL_ACCESS 的允许 ACE：
//
//	NT AUTHORITY\SYSTEM   —— 系统服务/备份要能读（断掉它会让某些运维动作莫名失败）
//	BUILTIN\Administrators —— 管理员要能修/删（否则出问题只能靠 takeown 硬抢）
//	当前登录用户            —— 程序自己读写
//
// 为什么用 SDDL 而不是手工拼 SECURITY_DESCRIPTOR：ACL/ACE 的自相对布局（偏移量、
// 对齐、AceSize）手写极易出错，而错了一半的表现是"设置成功但权限没变"，比报错更难查。
// `ConvertStringSecurityDescriptorToSecurityDescriptorW` 是系统自带解析器，SDDL 字符串
// 又能被 `icacls`/文档直接对照——测试里就是拿 `icacls` 读回来断言的。
//
// 目录用 `(OI)(CI)` 让新建的子对象继承同一套 ACE；文件不带继承标志。
package platform

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

const (
	// daclSecurityInformation / protectedDaclSecurityInformation：告诉
	// SetNamedSecurityInfoW 只动 DACL，并且把它标成"受保护"（不再从父目录继承）。
	daclSecurityInformation          = 0x00000004
	protectedDaclSecurityInformation = 0x80000000
	// seFileObject：SetNamedSecurityInfoW 的对象类型（文件与目录都用它）。
	seFileObject = 1
	// sddlRevision1：SDDL 的版本号，目前只有 1。
	sddlRevision1 = 1
)

var (
	modAdvapi32 = syscall.NewLazyDLL("advapi32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procConvertStringSDToSD      = modAdvapi32.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	procGetSecurityDescriptorDac = modAdvapi32.NewProc("GetSecurityDescriptorDacl")
	procSetNamedSecurityInfoW    = modAdvapi32.NewProc("SetNamedSecurityInfoW")
	procLocalFree                = modKernel32.NewProc("LocalFree")
)

// HardenFile 把文件的 DACL 收紧成"仅当前用户 + SYSTEM + 管理员可完全控制"。
//
// 幂等：重复调用只是把同一份 DACL 再写一遍；对已经是私有权限的文件也能安全调用。
// 失败一定返回错误——"以为收紧了其实没收紧"是这里最坏的结局，宁可让登录失败。
func HardenFile(path string) error { return hardenPrivateACL(path, false) }

// HardenDir 把目录的 DACL 收紧，并加上 OI/CI 继承标志，让后续在该目录里创建的文件/子目录
// 自动继承同一套私有 ACE。
//
// 注意顺序：目录必须先收紧，再在里面创建凭据文件；否则创建瞬间文件继承的是**父目录**的
// 旧 DACL，那个窗口里其他账号仍可打开它。
func HardenDir(dir string) error { return hardenPrivateACL(dir, true) }

// hardenPrivateACL 是 HardenFile / HardenDir 的共同实现（dir 只影响 ACE 的继承标志）。
func hardenPrivateACL(path string, dir bool) error {
	if path == "" {
		return errors.New("权限收紧失败：路径为空")
	}
	sid, err := currentUserSID()
	if err != nil {
		return fmt.Errorf("权限收紧失败：取当前用户 SID 失败：%w", err)
	}
	inherit := ""
	if dir {
		inherit = "OICI"
	}
	// D:P 表示"受保护的 DACL"（P = protected，不再继承父目录 ACE）；FA = FILE_ALL_ACCESS。
	sddl := fmt.Sprintf("D:P(A;%s;FA;;;SY)(A;%s;FA;;;BA)(A;%s;FA;;;%s)",
		inherit, inherit, inherit, sid)

	sd, err := sddlToSecurityDescriptor(sddl)
	if err != nil {
		return fmt.Errorf("权限收紧失败：解析 SDDL 失败：%w", err)
	}
	defer freeSecurityDescriptor(sd)

	dacl, err := daclOf(sd)
	if err != nil {
		return fmt.Errorf("权限收紧失败：取出 DACL 失败：%w", err)
	}
	pathPtr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return fmt.Errorf("权限收紧失败：路径 %q 不能转成 UTF-16：%w", path, err)
	}
	rc, _, callErr := procSetNamedSecurityInfoW.Call(
		uintptr(unsafe.Pointer(pathPtr)),
		seFileObject,
		daclSecurityInformation|protectedDaclSecurityInformation,
		0, // 不改 owner
		0, // 不改 group
		dacl,
		0, // 不改 SACL
	)
	if rc != 0 {
		return fmt.Errorf("设置 %s 的私有 ACL 失败（错误码 %d）：%w", path, rc, callErr)
	}
	return nil
}

// currentUserSID 返回当前进程用户 SID 的字符串形式（`S-1-5-21-…`），直接用于 SDDL。
//
// 为什么取"进程令牌"而不是环境变量 %USERNAME%：令牌里的 SID 才是 ACL 认的身份，
// 用户名可能带域前缀、也可能被重命名；SID 不会。
func currentUserSID() (string, error) {
	tok, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return "", err
	}
	defer tok.Close()
	user, err := tok.GetTokenUser()
	if err != nil {
		return "", err
	}
	if user == nil || user.User.Sid == nil {
		return "", errors.New("令牌里没有用户 SID")
	}
	sid, err := user.User.Sid.String()
	if err != nil {
		return "", err
	}
	if sid == "" {
		return "", errors.New("用户 SID 转字符串为空")
	}
	return sid, nil
}

// sddlToSecurityDescriptor 把 SDDL 字符串解析成自相对 SECURITY_DESCRIPTOR。
func sddlToSecurityDescriptor(sddl string) (uintptr, error) {
	ptr, err := syscall.UTF16PtrFromString(sddl)
	if err != nil {
		return 0, err
	}
	var sd uintptr
	rc, _, callErr := procConvertStringSDToSD.Call(
		uintptr(unsafe.Pointer(ptr)),
		sddlRevision1,
		uintptr(unsafe.Pointer(&sd)),
		0,
	)
	if rc == 0 {
		return 0, callErr
	}
	if sd == 0 {
		return 0, errors.New("系统返回了空的 SECURITY_DESCRIPTOR")
	}
	return sd, nil
}

// daclOf 从 SECURITY_DESCRIPTOR 里取出 DACL 指针（SetNamedSecurityInfoW 需要的是 DACL
// 而不是整个描述符）。
func daclOf(sd uintptr) (uintptr, error) {
	var (
		present   int32
		dacl      uintptr
		defaulted int32
	)
	rc, _, callErr := procGetSecurityDescriptorDac.Call(
		sd,
		uintptr(unsafe.Pointer(&present)),
		uintptr(unsafe.Pointer(&dacl)),
		uintptr(unsafe.Pointer(&defaulted)),
	)
	if rc == 0 {
		return 0, callErr
	}
	if present == 0 || dacl == 0 {
		return 0, errors.New("SDDL 里没有 DACL")
	}
	return dacl, nil
}

// freeSecurityDescriptor 释放系统分配的描述符内存（不释放会每次调用泄漏一小块）。
func freeSecurityDescriptor(sd uintptr) {
	if sd != 0 {
		procLocalFree.Call(sd)
	}
}
