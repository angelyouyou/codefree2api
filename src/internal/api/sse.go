// sse.go 是上游 SSE 的**解读器**与下游 SSE 的**写出器**。
//
// 上游流的怪异之处（§5.1.1 N-01~N-07）全部集中在这一个文件里吸收掉，
// 让 chat/responses/anthropic 三个适配器只面对干净的事件：
//
//   - N-01 content 可能是 null（思维链在 reasoning_content 里）
//   - N-02 delta 同时给 reasoning_content / reasoning / reason_content，只取第一个
//   - N-03 每片都带 "role":"assistant"，只应在首片对外发一次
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
	"strings"
)

// ErrStreamTruncated 表示上游没发 `data: [DONE]` 就断了（连接中断或上游异常收尾）。
//
// 它必须与"正常结束"区分开：浏览器/CLI 客户端依赖 [DONE] 判断完整性，
// 静默补一个 [DONE] 会让截断的回答看起来是完整的。
var ErrStreamTruncated = errors.New("上游流在 [DONE] 之前结束")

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
// 单行上限设 1 MiB：工具调用参数可能很长，但再大就不是正常分片了，
// 不设限会让一个畸形上游把内存吃光。
func newChunkReader(r io.Reader) *chunkReader {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	return &chunkReader{sc: sc}
}

// Next 返回下一个事件；流正常结束返回 io.EOF。
//
// 上游没发 [DONE] 就断流时返回 ErrStreamTruncated（调用方据此告知客户端"回答不完整"）。
func (r *chunkReader) Next() (*chatChunk, error) {
	for {
		if !r.sc.Scan() {
			if err := r.sc.Err(); err != nil {
				return nil, err
			}
			if r.done {
				return nil, io.EOF
			}
			if !r.sawEvent {
				return nil, io.EOF
			}
			return nil, ErrStreamTruncated
		}
		line := strings.TrimRight(r.sc.Text(), "\r")
		if line == "" {
			continue
		}
		// 注释行（": keep-alive"）与 event:/id: 行对 chat 无用，跳过即可。
		// 注意不能跳过 "event:" 之后的 data：SSE 规范里 data 行独立出现。
		if strings.HasPrefix(line, ":") || strings.HasPrefix(line, "event:") || strings.HasPrefix(line, "id:") {
			continue
		}
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			// 非 SSE 行（例如上游直接返回 JSON）：当作脏数据跳过，
			// 若整条流都没有 data 行，调用方会看到"空流"从而报错。
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			r.done = true
			return nil, io.EOF
		}
		r.sawEvent = true
		return decodeChunk([]byte(data))
	}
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
	var uc upstreamChunk
	if err := json.Unmarshal(raw, &uc); err != nil {
		return nil, err
	}
	out := &chatChunk{
		ID:         uc.ID,
		Model:      uc.Model,
		Created:    uc.Created,
		Usage:      uc.Usage,
		HasChoices: len(uc.Choices) > 0,
	}
	if len(uc.Choices) == 0 {
		// N-05：只有 usage 的终片，Delta 保持零值。
		return out, nil
	}
	c := uc.Choices[0]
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
