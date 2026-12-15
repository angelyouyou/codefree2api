// desktop_selftest_fixtures.go 提供两个平台自检共用的固定输入。
//
// 这些常量只被带 desktop 标签的自检实现引用；单独成文件并加同款构建约束，
// 避免无 GUI 构建里出现"编译进来却没人用"的常量。
//
//go:build desktop && (windows || (darwin && cgo))

package desktopapp

// 自检共用的固定输入。
const (
	// selfTestConsoleURL 是自检用的控制台地址，端口取默认监听端口，保证与真实运行一致。
	selfTestConsoleURL = "http://127.0.0.1:7864/console/"
	// selfTestAuthStatus 是喂给菜单模型的授权状态：只要非空，菜单就会渲染出状态项，
	// 从而让"项数/文案"的比对覆盖到只读项。
	selfTestAuthStatus = "selftest"
)
