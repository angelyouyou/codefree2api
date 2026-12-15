// sse.go 是上游 SSE 的**解读器**与下游 SSE 的**写出器**。
//
// 上游流的怪异之处（§5.1.1 N-01~N-07）全部集中在这一个文件里吸收掉，
// 让 chat/responses/anthropic 三个适配器只面对干净的事件：
//
//   - N-01 content 可能是 null（思维链在 reasoning_content 里）
//   - N-02 delta 同时给 reasoning_content / reasoning / reason_content，只取第一个
//   - N-03 每片都带 fieldRole:"assistant"，只应在首片对外发一次
//   - N-04 中间片 finish_reason 是 ""（不是 null），不能据此判结束
//   - N-05 终帧是 choices:[] + usage 的独立分片，之后才是 data: [DONE]
//   - N-06 没有 system_fingerprint；usage 里的 audio_tokens 恒 0，不对外输出
//   - N-07 id 形如 chatcmpl-<16hex>，对外 id 由本网关自行生成

package api

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// ErrStreamTruncated 表示上游没发 `data: [DONE]` 就断了（连接中断或上游异常收尾）。
//
// 它必须与"正常结束"区分开：浏览器/CLI 客户端依赖 [DONE] 判断完整性，
// 静默补一个 [DONE] 会让截断的回答看起来是完整的。
var ErrStreamTruncated = errors.New("上游流在 [DONE] 之前结束")

const (
	// scannerInitialBuffer 是行扫描器的初始缓冲大小（一次典型分片远小于它）。
	scannerInitialBuffer = 64 << 10
	// scannerMaxLineBytes 是单行上限。工具调用参数可能很长，但再大就不是正常分片，
	// 不设限会让一个畸形上游把内存吃光。
	scannerMaxLineBytes = 1 << 20
)

// chatDelta 是归一化后的增量。
type chatDelta struct {
	// Role 只在首片非空（N-03）。
	Role string
	// Content 是正文增量；上游给 null 时为空串（N-01）。
	Content string
	// Reasoning 是思维链增量；只认 reasoning_content（N-02）。
	Reasoning string
	// ToolCalls 是工具调用增量的原始 JSON（形状由 OpenAI 定义，本层不改写）。
	ToolCalls json.RawMessage
	// FinishReason 仅在真正结束时非空（N-04）。
	FinishReason string
}

// chatChunk 是归一化后的一个流事件。
type chatChunk struct {
	// ID 沿用上游 id（同一会话内稳定，客户端用来区分）。
	ID string
	// Model 是上游回报的模型名（可能与请求的不同，如别名解析）。
	Model string
	// Created 是上游给的 Unix 秒。
	Created int64
	// Delta 是本片增量。
	Delta chatDelta
	// Usage 是终片的用量；非终片为 nil（N-05）。
	Usage json.RawMessage
	// HasChoices 标记上游是否给了 choices（终片为空数组）。
	HasChoices bool
}

// chunkReader 逐事件读取上游 SSE。
type chunkReader struct {
	sc  *bufio.Scanner
	err error
	// done 标记已收到 [DONE]。
	done bool
	// sawEvent 标记是否读到过任何 data 行（用于区分"空流"与"瞬时结束"）。
	sawEvent bool
}

// newChunkReader 包装上游响应体。
//
// 单行上限见 scannerMaxLineBytes：工具调用参数可能很长，但再大就不是正常分片了。
func newChunkReader(r io.Reader) *chunkReader {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, scannerInitialBuffer), scannerMaxLineBytes)
	return &chunkReader{sc: sc}
}

// beginSSEStream 设置 SSE 公共响应头并写出 200；返回 false 表示连接不支持流式。
//
// 三个兼容面的头必须完全一致（缺任何一个都可能被中间层缓冲），
// 因此集中在这里设置；各面只需在返回 false 时写自己形状的错误。
func beginSSEStream(w http.ResponseWriter) (http.Flusher, bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return nil, false
	}
	h := w.Header()
	h.Set(headerContentType, contentTypeSSE)
	h.Set(headerCacheControl, cacheControlNoCache)
	// 关掉 nginx 之类反代的缓冲，否则流式会被攒成一次性输出。
	h.Set(headerAccelBuffering, accelBufferingDisabled)
	// 长连接显式声明 keep-alive；三个兼容面必须一致。
	h.Set(headerConnection, connectionKeepAlive)
	w.WriteHeader(http.StatusOK)
	return flusher, true
}

// Next 返回下一个事件；流正常结束返回 io.EOF。
//
// 上游没发 [DONE] 就断流时返回 ErrStreamTruncated（调用方据此告知客户端"回答不完整"）。
func (r *chunkReader) Next() (*chatChunk, error) {
	for {
		data, err := r.nextDataLine()
		if err != nil {
			return nil, err
		}
		if data == sseDoneMarker {
			r.done = true
			return nil, io.EOF
		}
		r.sawEvent = true
		return decodeChunk([]byte(data))
	}
}

// nextDataLine 读到下一条 data 行的内容，跳过空行与对 chat 无用的 SSE 控制行。
//
// 注释行（": keep-alive"）与 event:/id: 行都要跳过，但**不能**连带跳过其后的 data：
// SSE 规范里 data 行独立出现，跳过整组会把一条完整事件丢掉。
func (r *chunkReader) nextDataLine() (string, error) {
	for {
		if !r.sc.Scan() {
			return "", r.endError()
		}
		line := strings.TrimRight(r.sc.Text(), "\r")
		if isIgnorableSSELine(line) {
			continue
		}
		data, ok := strings.CutPrefix(line, sseDataLinePrefix)
		if !ok {
			// 非 SSE 行（例如上游直接返回 JSON）：当作脏数据跳过，
			// 若整条流都没有 data 行，调用方会看到"空流"从而报错。
			continue
		}
		return strings.TrimSpace(data), nil
	}
}

// endError 把扫描结束翻译成"正常 EOF / 空流 / 截断"三种错误。
//
// 截断必须与正常结束区分开：浏览器/CLI 客户端依赖 [DONE] 判断完整性，
// 静默当成 EOF 会让截断的回答看起来是完整的。
func (r *chunkReader) endError() error {
	if err := r.sc.Err(); err != nil {
		return err
	}
	if r.done || !r.sawEvent {
		return io.EOF
	}
	return ErrStreamTruncated
}

// isIgnorableSSELine 判断一行是否不承载 chat 事件体（空行、注释、event:/id:/非 data 行）。
func isIgnorableSSELine(line string) bool {
	if line == "" || strings.HasPrefix(line, ":") {
		return true
	}
	return strings.HasPrefix(line, "event:") || strings.HasPrefix(line, "id:") ||
		!strings.HasPrefix(line, sseDataLinePrefix)
}

// upstreamChunk 是上游分片的线上形状。
type upstreamChunk struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Created int64  `json:"created"`
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Role             string  `json:"role"`
			Content          *string `json:"content"`
			ReasoningContent *string `json:"reasoning_content"`
			// N-02 的两个别名只在 reasoning_content 缺席时兜底。
			Reasoning     *string         `json:"reasoning"`
			ReasonContent *string         `json:"reason_content"`
			ToolCalls     json.RawMessage `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage json.RawMessage `json:"usage"`
}

// decodeChunk 把一片线上 JSON 归一化。
//
// 只读 choices[0]：上游只支持单候选（n=1）；多候选透传会引出我们未验证的语义。
func decodeChunk(raw []byte) (*chatChunk, error) {
	var tc upstreamChunk
	if err := json.Unmarshal(raw, &tc); err != nil {
		return nil, err
	}
	out := &chatChunk{
		ID:         tc.ID,
		Model:      tc.Model,
		Created:    tc.Created,
		Usage:      tc.Usage,
		HasChoices: len(tc.Choices) > 0,
	}
	if len(tc.Choices) == 0 {
		// N-05：只有 usage 的终片，Delta 保持零值。
		return out, nil
	}
	c := tc.Choices[0]
	if c.Delta.Content != nil {
		out.Delta.Content = *c.Delta.Content
	}
	out.Delta.Reasoning = firstNonNil(c.Delta.ReasoningContent, c.Delta.Reasoning, c.Delta.ReasonContent)
	out.Delta.Role = c.Delta.Role
	out.Delta.ToolCalls = c.Delta.ToolCalls
	// N-04：空串与 null 都表示"还没结束"。
	if c.FinishReason != nil {
		out.Delta.FinishReason = *c.FinishReason
	}
	return out, nil
}

// firstNonNil 返回第一个非 nil 指针指向的值。
func firstNonNil(vals ...*string) string {
	for _, v := range vals {
		if v != nil {
			return *v
		}
	}
	return ""
}
