// models.go 实现 `GET /v1/models` 与网关自身的鉴权检查。
//
// 这是第一个真正对外的兼容端点，因此顺便把"网关鉴权"落在这里（§6.1）：
// 配置了 `api_key` 时，除 `/healthz` 与控制台静态资源外，`/v1/*` 一律要求
// `Authorization: Bearer <api_key>` 或 `x-api-key: <api_key>`；未配置时按本机
// 单用户模式放行（启动横幅已警告"暴露到网络前请设置 api_key"）。
//
// 为什么模型列表不走上游：客户端（Claude Code / Codex）启动时先探测模型，
// 若这一步就要打上游，未授权/断网时客户端会直接判定网关不可用；目录由 store
// 缓存 + 内置兜底保证永远能应答（§7）。

package api

import (
	"context"
	"crypto/subtle"
	"net/http"
	"sort"
	"strings"
	"time"

	"codefree2api/internal/model"
)

// Catalog 是路由层需要的模型目录能力（由 model.Catalog 实现）。
type Catalog interface {
	// List 返回全部模型（按 ID 升序）。
	List() []model.Model
	// Resolve 解析别名/校验模型存在性。
	Resolve(name string) (model.Model, error)
	// UsingBuiltin 报告目录是否为内置兜底（前端据此提示"未同步"）。
	UsingBuiltin() bool
	// Aliases 返回别名表（小写 key）。
	Aliases() map[string]string
	// LastSyncedAt 返回最近一次成功同步上游模型目录的时间；尚未同步过则返回零值。
	LastSyncedAt() time.Time
}

// modelItem 是 `/v1/models` 的 data 元素。
//
// 字段命名对齐 OpenAI：`id`/`object`/`created`/`owned_by`；上下文与能力是
// 本项目对上游目录的透传扩展（客户端会读取它们判断能否塞长上下文）。
type modelItem struct {
	ID              string        `json:"id"`
	Object          string        `json:"object"`
	Created         int64         `json:"created"`
	OwnedBy         string        `json:"owned_by"`
	DisplayName     string        `json:"display_name,omitempty"`
	ContextWindow   int           `json:"context_window,omitempty"`
	MaxInputTokens  int           `json:"max_input_tokens,omitempty"`
	MaxOutputTokens int           `json:"max_output_tokens,omitempty"`
	Capabilities    *capabilities `json:"capabilities,omitempty"`
	Aliases         []string      `json:"aliases,omitempty"`
}

// capabilities 是能力标记（与 model.Capabilities 同形）。
type capabilities struct {
	Image     bool `json:"image"`
	Reasoning bool `json:"reasoning"`
	Tools     bool `json:"tools"`
}

// consoleAutoSyncIntervalSeconds 是控制台展示的模型目录自动同步周期（秒，与 cmd/server 的 1 小时周期一致）。
const consoleAutoSyncIntervalSeconds = 3600

// modelsResponse 是 `/v1/models` 与 `/console/api/models` 的响应体。
type modelsResponse struct {
	Object                 string      `json:"object"`
	Data                   []modelItem `json:"data"`
	LastSyncedAt           *string     `json:"last_synced_at,omitempty"`
	AutoSyncIntervalSecond int         `json:"auto_sync_interval_seconds,omitempty"`
}

// handleModels 返回目录列表。目录为空时也返回 200 + 空 data（不是 500）：
// "没有模型"是业务状态，客户端据此展示"暂无可用模型"，而不是报网关故障。
func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	if !s.requireGatewayAuth(w, r) {
		return
	}
	s.writeModelsList(w, false)
}

// handleConsoleModels 是控制台专用的模型列表：与 `/v1/models` 同构，但不校验网关凭据。
//
// 控制台页面由服务端内嵌、请求不带 Authorization（见 console_auth_test.go 的取舍说明），
// 所以在开了 api_key 的部署里，前端若直接请求 `/v1/models` 会拿到 401，
// 接入管理页与模型管理页的动态内容全部空白。控制台 API 一律开放，模型列表也走同一条规则。
func (s *Server) handleConsoleModels(w http.ResponseWriter, r *http.Request) {
	s.writeModelsList(w, true)
}

// writeModelsList 写 `/v1/models` 形状的目录响应（两个入口共用）；控制台入口额外附带同步元信息。
func (s *Server) writeModelsList(w http.ResponseWriter, includeSyncMeta bool) {
	if s.opts.Catalog == nil {
		// 未装配目录：如实返回空列表 + 说明，避免客户端把 500 当成网关崩溃。
		resp := modelsResponse{Object: "list", Data: []modelItem{}}
		if includeSyncMeta {
			resp.AutoSyncIntervalSecond = consoleAutoSyncIntervalSeconds
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}

	models := s.opts.Catalog.List()
	aliases := s.opts.Catalog.Aliases()
	// 反向归组：canonical ID → 别名列表（前端"模型卡片"要显示别名）。
	byTarget := make(map[string][]string, len(aliases))
	for alias, target := range aliases {
		byTarget[strings.ToLower(target)] = append(byTarget[strings.ToLower(target)], alias)
	}

	created := s.now().Unix()
	items := make([]modelItem, 0, len(models))
	for _, m := range models {
		item := modelItem{
			ID:              m.ID,
			Object:          "model",
			Created:         created,
			OwnedBy:         m.OwnedBy,
			DisplayName:     m.DisplayName,
			ContextWindow:   m.ContextWindow,
			MaxInputTokens:  m.MaxInputTokens,
			MaxOutputTokens: m.MaxOutputTokens,
			Capabilities: &capabilities{
				Image:     m.Capabilities.Image,
				Reasoning: m.Capabilities.Reasoning,
				Tools:     m.Capabilities.Tools,
			},
		}
		if item.OwnedBy == "" {
			item.OwnedBy = "codefree"
		}
		if list := byTarget[strings.ToLower(m.ID)]; len(list) > 0 {
			sort.Strings(list)
			item.Aliases = list
		}
		items = append(items, item)
	}
	resp := modelsResponse{Object: "list", Data: items}
	if includeSyncMeta {
		resp.LastSyncedAt = formatTimePtr(s.opts.Catalog.LastSyncedAt())
		resp.AutoSyncIntervalSecond = consoleAutoSyncIntervalSeconds
	}
	writeJSON(w, http.StatusOK, resp)
}

// ctxKeyConsoleRequest 标记“由控制台内嵌页发起”的请求。
//
// 只由 consoleRoute 写入；requireGatewayAuth 见到它就跳过校验。这样做而不是让页面
// 自己带密钥：控制台页面由服务端内嵌、请求不带 Authorization（见 console_auth_test.go
// 的取舍），要求页面持有 api_key 等于把密钥再教一遍前端，收益低于“控制台与 /v1 分开”。
type ctxKeyConsoleRequest struct{}

// consoleRoute 把控制台路径交给同一个 handler，但跳过网关鉴权。
//
// 复用原 handler 而不是复制一份：聊天/Responses 的流式、留档、错误信封全部一致，
// 差异只有“要不要凭据”这一件事。
func (s *Server) consoleRoute(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h(w, r.WithContext(context.WithValue(r.Context(), ctxKeyConsoleRequest{}, true)))
	}
}

// requireGatewayAuth 在配置了 api_key 时校验请求；未通过时写好 401 并返回 false。
//
// 比较用 constant-time：即使是本机网关，也没有理由把密钥比较写成可计时侧信道。
func (s *Server) requireGatewayAuth(w http.ResponseWriter, r *http.Request) bool {
	if bypass, _ := r.Context().Value(ctxKeyConsoleRequest{}).(bool); bypass {
		return true
	}
	key := strings.TrimSpace(s.opts.Config.APIKey)
	if key == "" {
		return true
	}
	provided := bearerToken(r)
	if provided == "" {
		provided = strings.TrimSpace(r.Header.Get("x-api-key"))
	}
	if provided != "" && subtle.ConstantTimeCompare([]byte(provided), []byte(key)) == 1 {
		return true
	}
	writeJSON(w, http.StatusUnauthorized, errorResponse{
		Error: errorBody{
			Message: "网关鉴权失败：请提供正确的 api_key（Authorization: Bearer … 或 x-api-key）",
			Type:    "invalid_request_error",
			Code:    "invalid_api_key",
		},
	})
	return false
}

// bearerToken 提取 `Authorization: Bearer <token>` 中的 token（大小写不敏感）。
func bearerToken(r *http.Request) string {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "bearer "
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(h[len(prefix):])
}

// errorResponse / errorBody 是 OpenAI 风格错误信封（客户端按这个结构取 message）。
type errorResponse struct {
	Error errorBody `json:"error"`
}

// errorBody 是错误详情。
//
// Param 对齐原版：始终出现，值为 null 或出错的字段名（如 "model"）。
// 用指针是为了让"没有具体字段"能序列化成 null 而不是空串——两者的语义不同。
type errorBody struct {
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Code    string  `json:"code,omitempty"`
	Param   *string `json:"param"`
}
