// responses_stream.go 实现 OpenAI Responses API 的 SSE 流式状态机与事件写出。

package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// streamResponses 把上游流转换成 Responses 事件流（§6.4）。
func (s *Server) streamResponses(w http.ResponseWriter, body io.Reader, req *responsesRequest, model, respID string, payload map[string]any, trace *requestTrace) {
	flusher, ok := beginSSEStream(w)
	if !ok {
		s.writeError(w, http.StatusInternalServerError, "stream_unsupported", "当前连接不支持流式输出")
		return
	}
	state := newResponsesStreamState(s, w, flusher, req, model, respID, trace)
	state.writeCreated()
	state.run(newChunkReader(body))
	state.finish(payload)
}

// responsesStreamState 维护一次 Responses 流式输出的全部可变状态。
type responsesStreamState struct {
	srv          *Server
	w            http.ResponseWriter
	flusher      http.Flusher
	req          *responsesRequest
	model        string
	respID       string
	trace        *requestTrace
	created      int64
	itemID       string
	seq          int
	text         strings.Builder
	reasoning    strings.Builder
	itemOpen     bool
	toolStates   map[int]*responsesToolState
	usage        json.RawMessage
	finishReason string
}

// newResponsesStreamState 初始化流式状态；消息 id 在这里一次定好，保证 added/done 一致。
func newResponsesStreamState(s *Server, w http.ResponseWriter, flusher http.Flusher, req *responsesRequest, model, respID string, trace *requestTrace) *responsesStreamState {
	return &responsesStreamState{
		srv: s, w: w, flusher: flusher, req: req, model: model, respID: respID, trace: trace,
		created: s.now().Unix(), itemID: messageIDPrefix + newShortID(),
		toolStates: map[int]*responsesToolState{},
	}
}

// emit 写一条事件并递增序号。
func (st *responsesStreamState) emit(event map[string]any) {
	event["sequence_number"] = st.seq
	name, _ := event[fieldType].(string)
	_ = writeSSENamedEvent(st.w, st.flusher, name, event)
	st.seq++
}

// writeCreated 写 response.created（流的第一条事件）。
func (st *responsesStreamState) writeCreated() {
	st.emit(map[string]any{
		fieldType: "response.created",
		fieldResponse: map[string]any{
			fieldID: st.respID, fieldObject: "response", fieldCreatedAt: st.created, fieldStatus: "in_progress",
			fieldModel: st.model, fieldOutput: []any{}, fieldError: nil, "incomplete_details": nil,
			fieldParallelToolCalls: true, fieldPreviousResponseID: nullableString(st.req.PreviousResponseID),
			fieldStore: st.req.Store,
		},
	})
}

// run 读上游流直到结束；读失败时发 error 事件（流已开，无法再改状态码）。
func (st *responsesStreamState) run(reader *chunkReader) {
	for {
		chunk, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			st.emit(map[string]any{
				fieldType: "error", "code": "upstream_stream_error", fieldMessage: err.Error(),
			})
			return
		}
		st.absorb(chunk)
		st.emitChunk(chunk)
	}
}

// absorb 累积分片里的终态信息（用量、finish_reason），与事件写出解耦。
func (st *responsesStreamState) absorb(chunk *chatChunk) {
	if len(chunk.Usage) > 0 {
		st.usage = chunk.Usage
		st.trace.addUsage(chunk.Usage)
	}
	if chunk.Delta.FinishReason != "" {
		st.finishReason = chunk.Delta.FinishReason
	}
}

// emitChunk 按"思维链 → 工具调用 → 正文"的顺序写出一片的增量事件。
func (st *responsesStreamState) emitChunk(chunk *chatChunk) {
	if chunk.Delta.Reasoning != "" {
		st.emitReasoning(chunk.Delta.Reasoning)
	}
	if len(chunk.Delta.ToolCalls) > 0 {
		st.emitToolDeltas(chunk.Delta.ToolCalls)
	}
	if chunk.Delta.Content != "" {
		st.emitContent(chunk.Delta.Content)
	}
}

// emitReasoning 累积并写出一条 reasoning_text.delta。
func (st *responsesStreamState) emitReasoning(delta string) {
	st.reasoning.WriteString(delta)
	st.emit(map[string]any{
		fieldType: "response.reasoning_text.delta", fieldDelta: delta,
		fieldItemID: st.itemID, fieldOutputIndex: 0, fieldContentIndex: 0,
	})
}

// emitContent 按需先补 output_item.added，再写 output_text.delta。
func (st *responsesStreamState) emitContent(delta string) {
	if !st.itemOpen {
		st.emit(map[string]any{
			fieldType: "response.output_item.added", fieldOutputIndex: 0,
			fieldItem: map[string]any{
				fieldID: st.itemID, fieldType: "message", fieldRole: "assistant",
				fieldStatus: "in_progress", fieldContent: []any{},
			},
		})
		st.itemOpen = true
	}
	st.text.WriteString(delta)
	st.emit(map[string]any{
		fieldType: "response.output_text.delta", fieldDelta: delta,
		fieldItemID: st.itemID, fieldOutputIndex: 0, fieldContentIndex: 0,
	})
}

// emitToolDeltas 逐项处理上游 tool_calls 增量。
func (st *responsesStreamState) emitToolDeltas(raw json.RawMessage) {
	for _, tc := range parseResponseToolDeltas(raw) {
		st.applyToolDelta(tc)
	}
}

// applyToolDelta 处理单个工具增量的"首片建条目 / 后续补参数"。
func (st *responsesStreamState) applyToolDelta(tc responseToolDelta) {
	state, exists := st.toolStates[tc.Index]
	if !exists {
		state = &responsesToolState{
			itemID: functionCallIDPrefix + newShortID(), outputIndex: len(st.toolStates) + 1,
			callID: tc.ID, name: tc.Function.Name,
		}
		st.toolStates[tc.Index] = state
		st.writeToolAdded(state)
	}
	if tc.ID != "" {
		state.callID = tc.ID
	}
	if tc.Function.Name != "" {
		state.name = tc.Function.Name
	}
	if tc.Function.Arguments != "" {
		state.args.WriteString(tc.Function.Arguments)
		st.emit(map[string]any{
			fieldType: "response.function_call_arguments.delta", fieldItemID: state.itemID,
			fieldOutputIndex: state.outputIndex, fieldDelta: tc.Function.Arguments,
		})
	}
}

// writeToolAdded 写第一个工具调用增量对应的 output_item.added。
func (st *responsesStreamState) writeToolAdded(state *responsesToolState) {
	st.emit(map[string]any{
		fieldType: "response.output_item.added", fieldOutputIndex: state.outputIndex,
		fieldItem: map[string]any{
			fieldID: state.itemID, fieldType: "function_call", fieldStatus: "in_progress",
			fieldCallID: state.callID, fieldName: state.name, fieldArguments: "",
		},
	})
}

// finish 写出各条目的 done、response.completed 与 [DONE]，最后按需留档。
func (st *responsesStreamState) finish(payload map[string]any) {
	status := "completed"
	if st.finishReason == "length" {
		status = "incomplete"
	}
	items := st.completeItems()
	final := map[string]any{
		fieldID: st.respID, fieldObject: "response", fieldCreatedAt: st.created, fieldStatus: status,
		fieldModel: st.model, fieldOutput: items, fieldOutputText: st.text.String(),
		fieldError: nil, fieldParallelToolCalls: true,
		fieldPreviousResponseID: nullableString(st.req.PreviousResponseID), fieldStore: st.req.Store,
		fieldUsage: responsesUsage(st.usage),
	}
	if status == "incomplete" {
		final["incomplete_details"] = map[string]any{fieldReason: "max_output_tokens"}
	} else {
		final["incomplete_details"] = nil
	}
	st.emit(map[string]any{fieldType: "response.completed", fieldResponse: final})
	_, _ = st.w.Write([]byte(sseDoneFrame))
	st.flusher.Flush()

	if st.req.Store {
		st.trace.linkResponse(st.respID, st.srv.persistResponse(st.respID, st.model, st.req.PreviousResponseID, payload, final))
	}
}

// completeItems 收尾已打开的消息/思维链/工具条目，写各自的 output_item.done 并返回 output 数组。
func (st *responsesStreamState) completeItems() []any {
	var items []any
	if st.itemOpen || st.text.Len() > 0 {
		item := responsesMessageItem(st.text.String(), st.reasoning.String())
		item["id"] = st.itemID
		st.emit(map[string]any{
			fieldType: "response.output_item.done", fieldOutputIndex: 0, fieldItem: item,
		})
		items = append(items, item)
	}
	if st.reasoning.Len() > 0 {
		items = append(items, map[string]any{
			fieldID: reasoningIDPrefix + newShortID(), fieldType: "reasoning", fieldStatus: "completed",
			"summary": []any{map[string]any{fieldType: "summary_text", fieldText: st.reasoning.String()}},
		})
	}
	for _, idx := range sortedToolIndexes(st.toolStates) {
		state := st.toolStates[idx]
		item := map[string]any{
			fieldID: state.itemID, fieldType: "function_call", fieldStatus: "completed",
			fieldCallID: state.callID, fieldName: state.name, fieldArguments: state.args.String(),
		}
		st.emit(map[string]any{
			fieldType: "response.output_item.done", fieldOutputIndex: state.outputIndex, fieldItem: item,
		})
		items = append(items, item)
	}
	return items
}

type responsesToolState struct {
	itemID      string
	outputIndex int
	callID      string
	name        string
	args        strings.Builder
}

type responseToolDelta struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// parseResponseToolDeltas 解析上游 tool_calls 增量；形状异常时返回空切片。
func parseResponseToolDeltas(raw json.RawMessage) []responseToolDelta {
	var out []responseToolDelta
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// sortedToolIndexes 返回已出现的工具下标（升序）。
func sortedToolIndexes(states map[int]*responsesToolState) []int {
	out := make([]int, 0, len(states))
	for k := range states {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
