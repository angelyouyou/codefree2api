// reporoot_test.go 验证仓库根目录定位与相对路径解析辅助函数。

package testutil

import (
	"os"
	"testing"
)

// TestRepoRootAndRepoPath 验证 RepoRoot 与 RepoPath 能定位到仓库根目录及已知文件。
func TestRepoRootAndRepoPath(t *testing.T) {
	root := RepoRoot(t)
	if root == "" {
		t.Fatal("RepoRoot 不应返回空")
	}
	goMod := RepoPath(t, "src/go.mod")
	if _, err := os.Stat(goMod); err != nil {
		t.Fatalf("RepoPath 未定位到 src/go.mod: %v", err)
	}
}
