// console.go 输出内嵌控制台：从 embed.FS 读资源并在内存中直接写出。
//
// 为什么不用 http.FileServer：① 资源在二进制内，FileServer 需要额外拼接子 FS；
// ② 需要精确控制 Content-Type、缓存头与安全头（§16.7）；③ 需要把未知资源变成
// 干净的 404 而不是目录列表——目录列表会把包内文件名暴露出去。
//
// 与前端契约（§16.9）：页面通过 /console/app.css、/console/app.js 绝对路径引用资源，
// 因此这几条路由必须存在且路径完全一致。

package api

import (
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
)

const (
	viteAssetPrefix    = "assets/"
	assetPathParam     = "asset"
	indexAssetName     = "index.html"
	parentTraversalSeq = ".."
	nosniffHeaderVal   = "nosniff"
	noStoreCacheVal    = "no-store"
	corpSameOriginVal  = "same-origin"
)

// contentTypes 显式声明控制台资源的 MIME 类型。
//
// 不依赖 mime.TypeByExtension 的宿主注册表：Windows 上 .js 的注册值历史上是
// "text/plain"，浏览器会以纯文本渲染脚本，页面直接白屏。写死更可控。
var contentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".svg":   "image/svg+xml",
	".json":  "application/json; charset=utf-8",
	".woff2": "font/woff2",
	".png":   "image/png",
	".ico":   "image/x-icon",
}

// handleConsoleRedirect 把 "/console" 补成 "/console/"。
//
// 这是必需的：index.html 里用相对路径引用资源时，缺少结尾斜杠会让浏览器把
// 基准路径解析成根目录，导致 /app.css 404。
func (s *Server) handleConsoleRedirect(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/console/", http.StatusFound)
}

// handleConsoleIndex 输出控制台入口页。
func (s *Server) handleConsoleIndex(w http.ResponseWriter, r *http.Request) {
	serveAsset(w, r, s.opts.Console, indexAssetName)
}

// handleConsoleAsset 输出 /console/{asset}；未知资源返回 404。
func (s *Server) handleConsoleAsset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue(assetPathParam)
	if name == "" {
		http.NotFound(w, r)
		return
	}
	serveAsset(w, r, s.opts.Console, name)
}

// handleConsoleViteAsset 输出 Vite 打包生成的 /console/assets/{asset}；未知资源返回 404。
func (s *Server) handleConsoleViteAsset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue(assetPathParam)
	if name == "" {
		http.NotFound(w, r)
		return
	}
	serveAsset(w, r, s.opts.Console, viteAssetPrefix+name)
}

// serveAsset 是唯一的资源输出函数：读嵌入 FS → 设头 → 写出。
//
// 安全约束：名字先经白名单校验（单段文件名 + 允许的扩展名），含 ".."、分隔符或
// 绝对路径的请求一律 404。当前 FS 里只有四个文件，但机制上不应依赖"恰好没有"。
func serveAsset(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) {
	if !isSafeAssetName(name) {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	h := w.Header()
	h.Set("Content-Type", contentTypes[strings.ToLower(path.Ext(name))])
	h.Set("X-Content-Type-Options", nosniffHeaderVal)
	// 静态资源随二进制发布，但开发期会频繁替换：不缓存可避免"改了代码还是旧页面"。
	h.Set("Cache-Control", noStoreCacheVal)
	// 控制台只服务本机，禁止被跨站当作资源嵌入（与 §16.7 的 CORP 要求一致）。
	h.Set("Cross-Origin-Resource-Policy", corpSameOriginVal)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

// isSafeAssetName 校验资源名：仅允许根下或 assets/ 下的单段文件名 + 白名单扩展名。
func isSafeAssetName(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") {
		return false
	}
	// path.Clean 后必须与原值相同：拦掉 "./x"、"a/../b"、"a//b" 等变体。
	if path.Clean(name) != name {
		return false
	}
	rel := strings.TrimPrefix(name, viteAssetPrefix)
	if rel == "" || strings.Contains(rel, parentTraversalSeq) || strings.ContainsAny(rel, `/\`) {
		return false
	}
	_, ok := contentTypes[strings.ToLower(path.Ext(name))]
	return ok
}
