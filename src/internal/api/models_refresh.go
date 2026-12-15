// models_refresh.go 提供控制台的"同步模型目录"端点。
//
// 前端（§16.4 模型页）早就调用了 `POST /console/api/models/refresh`，此前没有对应路由，
// 点一下就是 404。这里补上，并把"上游同步"做成可注入的 ModelSync，
// 让 api 层不依赖 upstream 包（分层约束 §14.2）。

package api

import (
	"context"
	"net/http"
)

// ModelSync 拉取一次上游模型目录并写入本地目录，返回相对旧目录的新增条数。
//
// 由 cmd/server 注入（它持有 upstream.Client 与 model.Catalog）；
// nil 表示本进程不支持同步，端点返回 501。
type ModelSync func(ctx context.Context) (int, error)

// modelsRefreshResponse 是同步结果。
type modelsRefreshResponse struct {
	// Status 固定 "ok"。
	Status string `json:"status"`
	// Count 是本次相对旧目录新增的模型条数；0 表示目录已是最新。
	Count int `json:"count"`
	// Synced 表示是否真的与上游同步过（false 时 count 是本地现有条数）。
	Synced bool `json:"synced"`
	// LastSyncedAt 记录最近一次成功同步的时间（RFC3339）。
	LastSyncedAt *string `json:"last_synced_at,omitempty"`
}

// handleModelsRefresh 处理 `POST /console/api/models/refresh`。
//
// 同步失败返回 503 + `upstream_model_refresh_error`：与原版逐字段一致（§18.3），
// 前端据此提示"上游暂时不可用，仍在用本地目录"。503 而非 500/502 的语义是
// "本网关没坏，是上游这一侧的依赖暂时不可用"。
func (s *Server) handleModelsRefresh(w http.ResponseWriter, r *http.Request) {
	if s.opts.ModelSync == nil {
		s.writeError(w, http.StatusNotImplemented, "models_refresh_disabled", "本进程未启用模型同步")
		return
	}
	n, err := s.opts.ModelSync(r.Context())
	if err != nil {
		if s.opts.Logger != nil {
			s.opts.Logger.Warn("同步模型目录失败", "err", err)
		}
		s.writeErrorTyped(w, http.StatusServiceUnavailable, "server_error",
			"upstream_model_refresh_error", "同步模型目录失败："+err.Error())
		return
	}
	var lastSynced *string
	if s.opts.Catalog != nil {
		lastSynced = formatTimePtr(s.opts.Catalog.LastSyncedAt())
	}
	writeJSON(w, http.StatusOK, modelsRefreshResponse{Status: "ok", Count: n, Synced: true, LastSyncedAt: lastSynced})
}
