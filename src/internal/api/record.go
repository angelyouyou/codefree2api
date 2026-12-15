// record.go 把每次上游调用的摘要写入留档库，供控制台"用量/请求分布"卡片使用。
//
// 只记录**摘要**（模型、状态、耗时、token、错误码们），不记提示词与响应正文：
// 控制台图表不需要正文，而正文一旦落库就变成"用户对话被长期保存"的隐私问题。
//
// 记录失败绝不阻断请求：统计是旁路能力，把 200 变成 500 是本末倒置，
// 因此写库失败只打 Warn。
package api

import (
	"encoding/json"
	"net/http"
	"time"

	"codefree2api/internal/contract"
)

// maxRecordedErrorLen 是落库错误摘要的最大字符数。
//
// 上游错误文案可能带很长的 HTML/JSON 片段，截断后既够定位又不会把库撑大。
const maxRecordedErrorLen = 200

// RequestRecorder 记录一次上游请求摘要（由 *store.Store 实现）。
type RequestRecorder interface {
	// RecordRequest 写入一条摘要；实现应自己保证并发安全。
	RecordRequest(contract.RequestRecord) error
}

// requestTrace 是一次协议请求的统计状态，在 handler 结束时由 finishTrace 落库。
//
// 各协议 handler 持有它的指针，在"状态码确定/用量解析完成"的位置写入字段；
// 用可变结构而不是层层返回值，是为了不改动已经写成"边解析边输出"的流式函数签名。
type requestTrace struct {
	// started 是请求开始时间（用 Server.now，便于测试固定时钟）。
	started time.Time
	// status 是最终返回给客户端的状态码。
	status int
	// prompt / completion 是上游报告的 token 用量；未知时为 0。
	prompt, completion int
	// errText 是失败摘要（成功时为空）。
	errText string
	// responseID 是本次请求关联的响应留档主键；空串表示没有可查看的响应正文。
	responseID string
}

// linkResponse 在留档成功时记下响应主键；失败时保持空串，详情弹窗如实提示没有正文。
func (t *requestTrace) linkResponse(id string, stored bool) {
	if stored {
		t.responseID = id
	}
}

// beginTrace 开始一次请求统计，默认状态码 200（大多数请求会走成功路径）。
func (s *Server) beginTrace() *requestTrace {
	return &requestTrace{started: s.now(), status: http.StatusOK}
}

// fail 标记本次请求以失败结束。
func (t *requestTrace) fail(status int, msg string) {
	if t == nil {
		return
	}
	t.status = status
	t.errText = msg
}

// addUsage 从上游 usage 片段里提取 token 数（字段名兼容 OpenAI 风格）。
func (t *requestTrace) addUsage(raw json.RawMessage) {
	if t == nil || len(raw) == 0 {
		return
	}
	var u struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	}
	if err := json.Unmarshal(raw, &u); err != nil {
		return
	}
	t.prompt, t.completion = u.PromptTokens, u.CompletionTokens
}

// addAnthropicUsage 记录 Anthropic 形状的用量（input_tokens/output_tokens）。
func (t *requestTrace) addAnthropicUsage(input, output int) {
	if t == nil {
		return
	}
	t.prompt, t.completion = input, output
}

// finishTrace 在请求结束时把摘要写入留档库。
//
// 以 trace_id 作为记录主键：它同时出现在响应头与日志里，
// 用户报"某次请求失败"时能直接拿它对上记录，而 request_id 只在有日志时生成。
func (s *Server) finishTrace(r *http.Request, t *requestTrace, api, model string) {
	if t == nil || s.opts.Record == nil {
		return
	}
	errText := t.errText
	if len(errText) > maxRecordedErrorLen {
		errText = errText[:maxRecordedErrorLen] + "…"
	}
	rec := contract.RequestRecord{
		ID:               traceID(r),
		TS:               t.started,
		API:              api,
		Model:            model,
		Status:           t.status,
		LatencyMS:        s.now().Sub(t.started).Milliseconds(),
		PromptTokens:     t.prompt,
		CompletionTokens: t.completion,
		Error:            errText,
		ResponseID:       t.responseID,
	}
	if err := s.opts.Record.RecordRequest(rec); err != nil && s.opts.Logger != nil {
		// 统计是旁路：失败只告警，绝不改变已经发给客户端的响应。
		s.opts.Logger.Warn("请求摘要落库失败", "err", err)
	}
}
