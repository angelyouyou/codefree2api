//go:build windows

// securefile_windows_test.go —— 用真实的 icacls 回读 DACL，证明"私有权限"真的落地了。
//
// 为什么不相信 Go 侧返回值：`SetNamedSecurityInfoW` 返回 0 只说明"调用成功"，
// 不代表最终生效的 DACL 就是我们要的三条 ACE（比如 SDDL 写错、或某种继承规则把它覆盖了）。
// 唯一的硬证据是拿系统自带的 `icacls` 把权限**读回来**逐条比对。
package platform

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

// aclEntry 是 icacls 输出里的一条 ACE。
type aclEntry struct {
	Principal string
	Perms     string
	Inherited bool
}

// readACL 跑 icacls 并把输出解析成 ACE 列表。
//
// icacls 的输出形如（每条 ACE 一行，首行前面带文件名）：
//
//	C:\path\to\file.txt CONSTANTINE\constantine:(F)
//	                    BUILTIN\Administrators:(F)
//	                    NT AUTHORITY\SYSTEM:(F)
//
// 解析规则：取最后一个 ":" 之前的部分作主体，之后括号里的内容作权限；
// 权限串里出现 "(I)" 表示这条 ACE 是从父目录**继承**来的。
func readACL(t *testing.T, path string) []aclEntry {
	t.Helper()
	out, err := exec.Command("icacls", path).CombinedOutput()
	if err != nil {
		t.Fatalf("icacls %s 失败：%v\n%s", path, err, out)
	}
	var entries []aclEntry
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Successfully") || strings.HasPrefix(line, "已处理") {
			continue
		}
		idx := strings.LastIndex(line, ":(")
		if idx < 0 {
			continue
		}
		principal := strings.TrimSpace(line[:idx])
		// 第一条 ACE 前面带着文件路径，且路径与主体之间只有一个空格——而主体本身
		// 也可能含空格（"NT AUTHORITY\SYSTEM"），所以不能按空格切，必须按"已知路径"切。
		if len(principal) >= len(path) && strings.EqualFold(principal[:len(path)], path) {
			principal = strings.TrimSpace(principal[len(path):])
		}
		entries = append(entries, aclEntry{
			Principal: principal,
			Perms:     line[idx+1:],
			Inherited: strings.Contains(line[idx+1:], "(I)"),
		})
	}
	return entries
}

// currentUserPrincipal 返回 icacls 输出里"当前用户"的样子（`域\用户名`）。
func currentUserPrincipal(t *testing.T) string {
	t.Helper()
	u, err := user.Current()
	if err != nil {
		t.Fatalf("取当前用户失败：%v", err)
	}
	return strings.ToLower(u.Username)
}

// aclViolations 检查 ACE 列表是否满足"仅 SYSTEM + 管理员 + 当前用户，且无继承".
//
// 它是本文件的"判据单一来源"：正向用例断言它返回空，负向对照断言它对一个故意放宽的
// 文件返回非空——否则"检查器永远返回空"也能让正向用例通过。
func aclViolations(entries []aclEntry, wantUser string, allowInherited bool) []string {
	allowed := map[string]bool{
		"nt authority\\system":    true,
		"builtin\\administrators": true,
		wantUser:                  true,
	}
	var bad []string
	seen := map[string]bool{}
	for _, e := range entries {
		principal := strings.ToLower(e.Principal)
		if e.Inherited && !allowInherited {
			bad = append(bad, "存在继承来的 ACE（应断开继承）："+e.Principal+e.Perms)
			continue
		}
		if !allowed[principal] {
			bad = append(bad, "不该出现的 ACE："+e.Principal+e.Perms)
			continue
		}
		seen[principal] = true
		if !strings.Contains(e.Perms, "F") && !strings.Contains(e.Perms, "FA") {
			bad = append(bad, "权限不是完全控制："+e.Principal+e.Perms)
		}
	}
	for principal := range allowed {
		if !seen[principal] {
			bad = append(bad, "缺少 ACE："+principal)
		}
	}
	return bad
}

// TestHardenFileSetsPrivateDACL 验证文件被收紧成三条非继承 ACE。
func TestHardenFileSetsPrivateDACL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "codefree-auth.json")
	if err := os.WriteFile(path, []byte(`{"access_token":"t"}`), 0o600); err != nil {
		t.Fatalf("准备文件失败：%v", err)
	}
	if err := HardenFile(path); err != nil {
		t.Fatalf("HardenFile 失败：%v", err)
	}
	entries := readACL(t, path)
	if len(entries) == 0 {
		t.Fatalf("icacls 没解析出任何 ACE")
	}
	for _, bad := range aclViolations(entries, currentUserPrincipal(t), false) {
		t.Errorf("%s", bad)
	}
}

// TestHardenFileIsIdempotent 验证重复调用不会报错、也不会把 ACE 越加越多。
func TestHardenFileIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "codefree-auth.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatalf("准备文件失败：%v", err)
	}
	for i := 0; i < 3; i++ {
		if err := HardenFile(path); err != nil {
			t.Fatalf("第 %d 次 HardenFile 失败：%v", i+1, err)
		}
	}
	if got := len(readACL(t, path)); got != 3 {
		t.Errorf("重复收紧后 ACE 条数应为 3，实际 %d", got)
	}
}

// TestHardenDirSetsInheritablePrivateACL 验证目录的 ACE 带 (OI)(CI)，让新建子对象自动继承。
func TestHardenDirSetsInheritablePrivateACL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("准备目录失败：%v", err)
	}
	if err := HardenDir(dir); err != nil {
		t.Fatalf("HardenDir 失败：%v", err)
	}
	entries := readACL(t, dir)
	for _, bad := range aclViolations(entries, currentUserPrincipal(t), false) {
		t.Errorf("%s", bad)
	}
	for _, e := range entries {
		if !strings.Contains(e.Perms, "OI") || !strings.Contains(e.Perms, "CI") {
			t.Errorf("目录 ACE 缺少 (OI)(CI) 继承标志：%s%s", e.Principal, e.Perms)
		}
	}
	// 子文件应当继承目录的私有 ACE（而不是父目录那套）。
	child := filepath.Join(dir, "child.json")
	if err := os.WriteFile(child, []byte("{}"), 0o600); err != nil {
		t.Fatalf("写子文件失败：%v", err)
	}
	for _, bad := range aclViolations(readACL(t, child), currentUserPrincipal(t), true) {
		t.Errorf("子文件：%s", bad)
	}
}

// TestACLCheckerCatchesRelaxedFile 是负向对照：故意把文件放开给 Everyone，
// 判据必须报红——否则上面几个正向用例可能只是"检查器永远说 OK"。
func TestACLCheckerCatchesRelaxedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "relaxed.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatalf("准备文件失败：%v", err)
	}
	if err := HardenFile(path); err != nil {
		t.Fatalf("HardenFile 失败：%v", err)
	}
	// 打开给 Everyone 读（S-1-1-0），模拟"没收紧/被改宽"的文件。
	if out, err := exec.Command("icacls", path, "/grant", "*S-1-1-0:(R)").CombinedOutput(); err != nil {
		t.Fatalf("放开权限失败：%v\n%s", err, out)
	}
	bad := aclViolations(readACL(t, path), currentUserPrincipal(t), false)
	if len(bad) == 0 {
		t.Fatalf("负向对照失败：文件已放开给 Everyone，判据却没有报红")
	}
}

// TestACLCheckerCatchesInheritedFile 是第二个负向对照：继承来的 ACE 必须被判红
// （"断开继承"本身是收紧的一部分，否则父目录一改宽，凭据文件跟着变宽）。
//
// 构造方式必须是**自证**的：不能指望 `%TEMP%` 本身带着可继承 ACE——GitHub 的
// Windows runner 上 `D:\a\_temp` 是受保护 DACL，新建文件拿不到继承 ACE，于是
// "未收紧的文件一定有继承 ACE"这个前提不成立，用例会假红（v1.29 首次上 Actions
// 就红在这里）。改成先用我们自己的 HardenDir 造一个"可继承的私有父目录"，再让它
// 的子文件继承——这样无论环境默认 ACL 长什么样，继承都一定存在。
func TestACLCheckerCatchesInheritedFile(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "inheritable")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatalf("准备目录失败：%v", err)
	}
	if err := HardenDir(parent); err != nil {
		t.Fatalf("HardenDir 失败：%v", err)
	}
	child := filepath.Join(parent, "inherited.json")
	if err := os.WriteFile(child, []byte("{}"), 0o600); err != nil {
		t.Fatalf("准备文件失败：%v", err)
	}
	// 前置条件自检：子文件确实继承了 ACE，否则后面的断言没有意义。
	entries := readACL(t, child)
	inherited := 0
	for _, e := range entries {
		if e.Inherited {
			inherited++
		}
	}
	if inherited == 0 {
		t.Fatalf("前置条件不成立：子文件没有继承 ACE（entries=%v）", entries)
	}
	bad := aclViolations(entries, currentUserPrincipal(t), false)
	foundInherited := false
	for _, msg := range bad {
		if strings.Contains(msg, "继承") {
			foundInherited = true
		}
	}
	if !foundInherited {
		t.Fatalf("负向对照失败：子文件带 %d 条继承 ACE，判据却没提继承；实际判据输出：%v", inherited, bad)
	}
}
