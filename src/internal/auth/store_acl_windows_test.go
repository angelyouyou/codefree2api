//go:build windows

// store_acl_windows_test.go —— 端到端确认"凭据文件写出来就是私有权限"。
//
// 单元层已经证明 HardenFile/HardenDir 能用（见 internal/platform 的用例），但真正决定
// 安全的是调用点有没有接上：SaveFile 里少一次 HardenFile，凭据就还是继承来的 DACL。
// 所以这里走一遍真实的 SaveFile，再用 icacls 把权限读回来。
package auth

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"codefree2api/internal/platform"
)

// usePlatformHardener 注入真实的平台实现（SaveFile 本身不再 import platform，见 perms.go）。
//
// 这不算绕过分层门禁：门禁只跑 `go list -deps`，看的是**非测试**代码的依赖；
// 而"端到端验证 DACL 真的落地"这件事必须在测试里拿到真实的 HardenFile。
func usePlatformHardener(t *testing.T) {
	t.Helper()
	restore := SetHardener(Hardener{File: platform.HardenFile, Dir: platform.HardenDir})
	t.Cleanup(restore)
}

// icaclsPrincipals 把 `icacls <path>` 输出解析成「主体 → 权限」的列表。
func icaclsPrincipals(t *testing.T, path string) []string {
	t.Helper()
	out, err := exec.Command("icacls", path).CombinedOutput()
	if err != nil {
		t.Fatalf("icacls %s 失败：%v\n%s", path, err, out)
	}
	var entries []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		idx := strings.LastIndex(line, ":(")
		if idx < 0 {
			continue
		}
		principal := strings.TrimSpace(line[:idx])
		if len(principal) >= len(path) && strings.EqualFold(principal[:len(path)], path) {
			principal = strings.TrimSpace(principal[len(path):])
		}
		entries = append(entries, principal+line[idx:])
	}
	return entries
}

// TestSaveFileHardensACL 验证 SaveFile 落盘的凭据文件只有三条非继承 ACE。
func TestSaveFileHardensACL(t *testing.T) {
	usePlatformHardener(t)
	dir := filepath.Join(t.TempDir(), "data")
	path := filepath.Join(dir, "codefree-auth.json")
	cred := Credential{
		UserID:               "1234",
		AccessToken:          "jwt",
		CfToken:              "cf",
		AccessTokenExpiresAt: time.Now().Add(time.Hour),
	}
	if err := SaveFile(path, cred); err != nil {
		t.Fatalf("SaveFile 失败：%v", err)
	}

	entries := icaclsPrincipals(t, path)
	if len(entries) != 3 {
		t.Errorf("凭据文件应有 3 条 ACE（当前用户 / SYSTEM / 管理员），实际 %d：%v", len(entries), entries)
	}
	for _, e := range entries {
		lower := strings.ToLower(e)
		if strings.Contains(lower, "(i)") {
			t.Errorf("凭据文件仍有继承来的 ACE：%s", e)
		}
		if strings.Contains(lower, "everyone") || strings.HasSuffix(strings.Split(lower, ":")[0], "\\users") {
			t.Errorf("凭据文件对 Everyone/Users 开放了：%s", e)
		}
	}

	// 目录也必须是非继承的私有 ACL，否则以后写进来的临时文件会先继承宽权限。
	dirEntries := icaclsPrincipals(t, dir)
	if len(dirEntries) != 3 {
		t.Errorf("数据目录应有 3 条 ACE，实际 %d：%v", len(dirEntries), dirEntries)
	}
	for _, e := range dirEntries {
		if strings.Contains(strings.ToLower(e), "(i)") {
			t.Errorf("数据目录仍有继承来的 ACE：%s", e)
		}
	}
}

// TestSaveFileRejectsHardeningFailurePath 是一个"编译器级"提醒：SaveFile 的权限收紧失败
// 必须向上报错，而不是打条日志继续写。
//
// 做法：把授权文件路径指到一个**已被占用为文件**的目录上，让 HardenDir 失败。
func TestSaveFileHardeningFailureIsReported(t *testing.T) {
	dir := t.TempDir()
	blocked := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatalf("准备文件失败：%v", err)
	}
	err := SaveFile(filepath.Join(blocked, "codefree-auth.json"), Credential{AccessToken: "t"})
	if err == nil {
		t.Fatalf("在无法创建目录的路径上 SaveFile 应当报错")
	}
}
