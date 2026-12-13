// datadir_other.go 是交付范围之外的平台（含 Linux）的占位实现。
//
// 保留它的唯一理由是"让平台包在任意 GOOS 下仍能编译"——`go build ./...` 与
// `go list ./...` 在交叉编译、依赖图检查时都会遍历所有平台；某平台缺实现会变成
// "文件缺失"这类与代码无关的噪音。**能编译不等于支持**：这些平台的 DataDir 会
// 直接返回 ErrUnsupportedPlatform（见 datadir.go），启动即失败并说明原因。

//go:build !windows && !darwin

package platform

// platformSupported 表示本平台**不在**交付范围内（Linux 及其他）。
func platformSupported() bool { return false }

// platformDataDir 在非交付平台上一律返回空，由 DataDir 报"不支持"。
//
// 刻意不给 XDG 之类的路径：给了路径就意味着"能用"，而这条路径没有任何门禁、
// 没有打包脚本、没有真机验收背书。
func platformDataDir() string { return "" }
