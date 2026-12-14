// anthropic_stream.go 实现 Anthropic Messages 的 SSE 流式状态机与事件写出。

package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// streamAnthropic 把上游流转换为 Anthropic SSE 事件。
func (s *Server) streamAnthropic(w http.ResponseWriter, body io.Reader, model string, trace *requestTrace) {
	flusher, ok := beginSSEStream(w)
	if !ok {
		s.writeAnthropicError(w, http.StatusInternalServerError, "api_error", "当前连接不支持流式输出")
		return
	}

	id := messageIDPrefix + newShortID()
	writeAnthropicMessageStart(w, flusher, id, model)

	state := &anthropicStreamState{w: w, f: flusher}
	reader := newChunkReader(body)
	var finish string
	var usage anthropicUsage

	for {
		chunk, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			abortAnthropicStream(w, flusher, trace, state, err)
			return
		}
		finish, usage = trackAnthropicChunk(chunk, finish, usage, trace)
		if err := state.delta(chunk); err != nil {
			return
		}
	}

	state.closeBlock()
	writeAnthropicStop(w, flusher, state.sawTool, finish, usage)
}

// writeAnthropicMessageStart 写 message_start 事件（必须是流的第一条）。
func writeAnthropicMessageStart(w io.Writer, flusher http.Flusher, id, model string) {
	_ = writeAnthropicEvent(w, flusher, "message_start", map[string]any{
		fieldType: "message_start",
		fieldMessage: map[string]any{
			fieldID: id, fieldType: "message", fieldRole: "assistant", fieldModel: model,
			fieldContent: []any{}, fieldStopReason: nil, fieldStopSequence: nil,
			fieldUsage: anthropicUsage{},
		},
	})
}

// trackAnthropicChunk 从上游分片累积 finish_reason 与 usage。
func trackAnthropicChunk(chunk *chatChunk, finish string, usage anthropicUsage, trace *requestTrace) (string, anthropicUsage) {
	if len(chunk.Usage) > 0 {
		usage = anthropicUsageFromRaw(chunk.Usage)
		trace.addAnthropicUsage(usage.InputTokens, usage.OutputTokens)
	}
	if chunk.Delta.FinishReason != "" {
		finish = chunk.Delta.FinishReason
	}
	return finish, usage
}

// abortAnthropicStream 在流中途失败时关闭当前块并发 error 事件（流内唯一的报错机制）。
func abortAnthropicStream(w io.Writer, flusher http.Flusher, trace *requestTrace, state *anthropicStreamState, err error) {
	trace.errText = err.Error()
	state.closeBlock()
	_ = writeAnthropicEvent(w, flusher, "error", map[string]any{
		fieldType:  "error",
		fieldError: map[string]any{fieldType: "api_error", fieldMessage: "上游流中断：" + err.Error()},
	})
}

// writeAnthropicStop 写 message_delta 与 message_stop 两条收尾事件。
func writeAnthropicStop(w io.Writer, flusher http.Flusher, sawTool bool, finish string, usage anthropicUsage) {
	stop := anthropicStopReason(finish)
	if finish == "" && sawTool {
		stop = "tool_use"
	}
	_ = writeAnthropicEvent(w, flusher, "message_delta", map[string]any{
		fieldType:  "message_delta",
		fieldDelta: map[string]any{fieldStopReason: stop, fieldStopSequence: nil},
		fieldUsage: usage,
	})
	_ = writeAnthropicEvent(w, flusher, "message_stop", map[string]any{fieldType: "message_stop"})
}

type anthropicStreamState struct {
	w         interface{ Write([]byte) (int, error) }
	f         http.Flusher
	index     int
	open      bool
	kind      string
	sawTool   bool
	think     strings.Builder
	toolIndex map[int]bool
}

// delta 处理一个上游分片。
func (st *anthropicStreamState) delta(chunk *chatChunk) error {
	if chunk.Delta.Reasoning != "" {
		if st.kind != "thinking" {
			st.closeBlock()
			if err := st.start("thinking", map[string]any{fieldType: "thinking", fieldThinking: ""}); err != nil {
				return err
			}
		}
		st.think.WriteString(chunk.Delta.Reasoning)
		return writeAnthropicEvent(st.w, st.f, "content_block_delta", map[string]any{
			fieldType: "content_block_delta", fieldIndex: st.index,
			fieldDelta: map[string]any{fieldType: "thinking_delta", fieldThinking: chunk.Delta.Reasoning},
		})
	}
	if chunk.Delta.Content != "" {
		if st.kind != "text" {
			st.closeBlock()
			if err := st.start("text", map[string]any{fieldType: "text", fieldText: ""}); err != nil {
				return err
			}
		}
		return writeAnthropicEvent(st.w, st.f, "content_block_delta", map[string]any{
			fieldType: "content_block_delta", fieldIndex: st.index,
			fieldDelta: map[string]any{fieldType: "text_delta", fieldText: chunk.Delta.Content},
		})
	}
	if len(chunk.Delta.ToolCalls) > 0 {
		return st.toolDelta(chunk.Delta.ToolCalls)
	}
	return nil
}

// toolDelta 把上游 tool_calls 增量转成 Anthropic tool_use 块事件。
func (st *anthropicStreamState) toolDelta(raw json.RawMessage) error {
	var calls []struct {
		Index    *int   `json:"index"`
		ID       string `json:"id"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	}
	if err := json.Unmarshal(raw, &calls); err != nil {
		return nil
	}
	for _, c := range calls {
		if c.Function.Name != "" {
			st.closeBlock()
			st.sawTool = true
			if err := st.start("tool_use", map[string]any{
				fieldType: "tool_use", fieldID: c.ID, fieldName: c.Function.Name, fieldInput: map[string]any{},
			}); err != nil {
				return err
			}
		} else if !st.sawTool {
			continue
		}
		if c.Function.Arguments != "" {
			if err := writeAnthropicEvent(st.w, st.f, "content_block_delta", map[string]any{
				fieldType: "content_block_delta", fieldIndex: st.index,
				fieldDelta: map[string]any{fieldType: "input_json_delta", "partial_json": c.Function.Arguments},
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// start 打开一个新块。
func (st *anthropicStreamState) start(kind string, block map[string]any) error {
	st.kind = kind
	st.open = true
	return writeAnthropicEvent(st.w, st.f, "content_block_start", map[string]any{
		fieldType: "content_block_start", fieldIndex: st.index, "content_block": block,
	})
}

// closeBlock 关闭当前块并递增序号。
func (st *anthropicStreamState) closeBlock() {
	if !st.open {
		return
	}
	if st.kind == "thinking" {
		_ = writeAnthropicEvent(st.w, st.f, "content_block_delta", map[string]any{
			fieldType: "content_block_delta", fieldIndex: st.index,
			fieldDelta: map[string]any{fieldType: "signature_delta", fieldSignature: thinkingSignature(st.think.String())},
		})
	}
	_ = writeAnthropicEvent(st.w, st.f, "content_block_stop", map[string]any{
		fieldType: "content_block_stop", fieldIndex: st.index,
	})
	st.open = false
	st.kind = ""
	st.think.Reset()
	st.index++
}

// thinkingSignature 生成 thinking 块的占位签名。
func thinkingSignature(thinking string) string {
	sum := sha256.Sum256([]byte(thinking))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// writeAnthropicEvent 写一条带 event: 名的 SSE 事件。
func writeAnthropicEvent(w io.Writer, flusher http.Flusher, event string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(sseEventPrefix + event + "\ndata: " + string(raw) + sseFrameSuffix)); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}
