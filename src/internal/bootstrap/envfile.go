// envfile.go 负责在启动早期加载 .env：让本地开发和打包后的程序都不必每次 export。
//
// 规则（与主流 dotenv 一致）：
//   - 真实环境变量永远优先，.env 只补缺，不覆盖；
//   - 支持注释、空行、export 前缀与单/双引号；不执行 shell，不做变量展开；
//   - 找不到文件是正常的，解析失败只告警，不阻止网关启动。
//
// 搜索顺序：CODEFREE_ENV_FILE > 当前目录 > 仓库根 > 可执行文件目录；
// 数据目录下的 .env 在配置加载后补载（那里通常放打包后的运行时密钥）。
package bootstrap

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// EnvFile 是显式指定 .env 路径的环境变量名。
const EnvFile = "CODEFREE_ENV_FILE"

var envKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// runningInCI 判断当前是否 CI：CI 只用环境变量，不读取工作区 .env。
func runningInCI() bool {
	return truthyEnv("CI") || truthyEnv("GITHUB_ACTIONS")
}

// truthyEnv 把常见的布尔环境变量写法归一。
func truthyEnv(key string) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	return v != "" && v != "0" && v != "false" && v != "no"
}

// loadDotEnv 按优先级加载第一个存在的 .env（CI 下跳过）。
func loadDotEnv(stderr io.Writer) {
	if runningInCI() {
		return
	}
	if explicit := strings.TrimSpace(os.Getenv(EnvFile)); explicit != "" {
		if !fileExists(explicit) {
			fmt.Fprintf(stderr, "警告：%s 指向的 .env 不存在：%s\n", EnvFile, explicit)
			return
		}
		if err := applyEnvFile(explicit); err != nil {
			fmt.Fprintf(stderr, "警告：读取 %s 失败：%v\n", explicit, err)
		}
		return
	}

	for _, path := range dotEnvSearchPaths() {
		if !fileExists(path) {
			continue
		}
		if err := applyEnvFile(path); err != nil {
			fmt.Fprintf(stderr, "警告：读取 %s 失败：%v\n", path, err)
		}
		return
	}
}

// loadDataDirEnvFile 加载数据目录下的 .env（配置加载后调用，主要服务打包后的程序；CI 下跳过）。
func loadDataDirEnvFile(dataDir string, stderr io.Writer) {
	if runningInCI() {
		return
	}
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		return
	}
	path := filepath.Join(dataDir, ".env")
	if !fileExists(path) {
		return
	}
	if err := applyEnvFile(path); err != nil {
		fmt.Fprintf(stderr, "警告：读取 %s 失败：%v\n", path, err)
	}
}

// dotEnvSearchPaths 返回当前目录、仓库根、可执行文件目录下的 .env 路径。
func dotEnvSearchPaths() []string {
	var paths []string
	if wd, err := os.Getwd(); err == nil {
		paths = append(paths, filepath.Join(wd, ".env"))
		if root := findRepoRoot(wd); root != "" && root != wd {
			paths = append(paths, filepath.Join(root, ".env"))
		}
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, lerr := filepath.EvalSymlinks(exe); lerr == nil {
			exe = resolved
		}
		paths = append(paths, filepath.Join(filepath.Dir(exe), ".env"))
	}
	return paths
}

// findRepoRoot 向上查找 go.work 优先、go.mod 兜底的仓库根。
func findRepoRoot(start string) string {
	dir := filepath.Clean(start)
	var moduleRoot string
	for {
		if fileExists(filepath.Join(dir, "go.work")) {
			return dir
		}
		if moduleRoot == "" && fileExists(filepath.Join(dir, "go.mod")) {
			moduleRoot = dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return moduleRoot
		}
		dir = parent
	}
}

// applyEnvFile 解析 .env 并写入进程环境变量；已存在的变量不覆盖。
func applyEnvFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if !envKeyPattern.MatchString(key) {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		if err := os.Setenv(key, parseEnvValue(strings.TrimSpace(value))); err != nil {
			return fmt.Errorf("第 %d 行设置 %s 失败：%w", lineNo, key, err)
		}
	}
	return scanner.Err()
}

// parseEnvValue 去掉包裹引号；未加引号时截断行尾注释。
func parseEnvValue(value string) string {
	if value == "" {
		return ""
	}
	if value[0] == '"' || value[0] == '\'' {
		quote := value[0]
		if end := strings.IndexByte(value[1:], quote); end >= 0 {
			return value[1 : 1+end]
		}
		return value[1:]
	}
	if idx := strings.IndexByte(value, '#'); idx >= 0 {
		value = value[:idx]
	}
	return strings.TrimSpace(value)
}

// fileExists 判断路径是否存在且不是目录。
func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}
