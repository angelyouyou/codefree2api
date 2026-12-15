// main.go 导出后端控制台 API 的 OpenAPI 3.0.3 规范 JSON，供 Orval 生成前端强类型客户端。
// 规范里的 components.schemas 由 internal/api 从 handler DTO 反射生成。

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"codefree2api/internal/api"
)

const (
	defaultOutPath = "web/console-src/openapi.json"
	filePerm0644   = 0o644
	dirPerm0755    = 0o755
)

func main() {
	out := flag.String("out", defaultOutPath, "OpenAPI JSON 输出路径")
	version := flag.String("version", "", "API 版本号")
	flag.Parse()

	if err := run(*out, *version); err != nil {
		fmt.Fprintf(os.Stderr, "导出 OpenAPI 规范失败：%v\n", err)
		os.Exit(1)
	}
}

// run 生成并写入 OpenAPI JSON 文件。
func run(outPath, version string) error {
	raw, err := api.OpenAPISpec(version)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), dirPerm0755); err != nil {
		return err
	}
	return os.WriteFile(outPath, append(raw, '\n'), filePerm0644)
}
