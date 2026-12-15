// protocol_helpers_test.go 覆盖协议转换的边界形状：空候选、null 字段、非法 tool_calls
// 与留档还原。这些分支不经过 HTTP 路由，但直接决定客户端看到的 JSON 形状。

package api

import (
	"encoding/json"
	"testing"
)

// mergeChatToolCalls 按 index 累积分片；空/非法 JSON 必须被忽略。
func TestMergeChatToolCalls(t *testing.T) {
	calls := map[int]*chatArchivedToolCall{}
	mergeChatToolCalls(calls, nil)
	mergeChatToolCalls(calls, json.RawMessage(`not-json`))
	if len(calls) != 0 {
		t.Fatalf("空/非法输入不应产生调用：%+v", calls)
	}
	mergeChatToolCalls(calls, json.RawMessage(`[
		{"index":0,"id":"call_1","type":"function","function":{"name":"get_","arguments":"{\"city\":"}},
		{"index":0,"function":{"name":"weather","arguments":"\"SZ\"}"}},
		{"index":1,"id":"call_2","type":"function","function":{"name":"clock","arguments":"{}"}}
	]`))
	if len(calls) != 2 {
		t.Fatalf("调用数 = %d，期望 2", len(calls))
	}
	if calls[0].ID != "call_1" || calls[0].Type != "function" || calls[0].Name != "get_weather" {
		t.Fatalf("分片合并错误：%+v", calls[0])
	}
	if calls[0].Arguments.String() != `{"city":"SZ"}` {
		t.Fatalf("参数 = %q", calls[0].Arguments.String())
	}
	if calls[1].Name != "clock" || calls[1].Arguments.String() != "{}" {
		t.Fatalf("第二项 = %+v", calls[1])
	}
}

// chatCompletionMessage 要兼容缺候选、null content 与三种 reasoning 别名。
func TestChatCompletionMessage(t *testing.T) {
	empty, finish := chatCompletionMessage(&upstreamCompletion{})
	if empty[fieldContent] != "" || finish != "stop" {
		t.Fatalf("空候选 = (%+v, %q)", empty, finish)
	}

	content := "正文"
	reasoning := "推理"
	stop := "length"
	up := &upstreamCompletion{}
	up.Choices = append(up.Choices, struct {
		Message      upstreamMessageView `json:"message"`
		FinishReason *string             `json:"finish_reason"`
	}{Message: upstreamMessageView{Content: &content, Reasoning: &reasoning}, FinishReason: &stop})
	msg, finish := chatCompletionMessage(up)
	if msg[fieldContent] != content || msg["reasoning_content"] != reasoning || finish != stop {
		t.Fatalf("完整候选 = (%+v, %q)", msg, finish)
	}

	emptyFinish := ""
	up.Choices[0].FinishReason = &emptyFinish
	if _, finish := chatCompletionMessage(up); finish != "stop" {
		t.Fatalf("空 finish_reason 应回落 stop，实际 %q", finish)
	}
}

// chatDeltaForChunk 只在首片发 role；后续增量只带实际出现的字段。
func TestChatDeltaForChunk(t *testing.T) {
	roleSent := false
	first := chatDeltaForChunk(&chatChunk{Delta: chatDelta{Content: "a", Reasoning: "r", ToolCalls: json.RawMessage(`[{}]`)}}, &roleSent)
	if first["role"] != "assistant" || first["content"] != "a" || first["reasoning_content"] != "r" {
		t.Fatalf("首片 = %+v", first)
	}
	if _, ok := first["tool_calls"]; !ok {
		t.Fatalf("首片应带 tool_calls：%+v", first)
	}
	second := chatDeltaForChunk(&chatChunk{}, &roleSent)
	if _, ok := second["role"]; ok || len(second) != 0 {
		t.Fatalf("后续空片不应重复 role：%+v", second)
	}
}

// responsesBaseResponse 的 status/parallel/metadata 必须按入参落字段。
func TestResponsesBaseResponse(t *testing.T) {
	parallel := false
	req := &responsesRequest{Store: true, ParallelToolCalls: &parallel, Metadata: json.RawMessage(`{"k":"v"}`)}
	out := responsesBaseResponse(1, req, "m", "resp_1", "incomplete")
	if out[fieldStatus] != "incomplete" || out["incomplete_details"] == nil {
		t.Fatalf("incomplete 字段缺失：%+v", out)
	}
	if out[fieldParallelToolCalls] != false {
		t.Fatalf("parallel_tool_calls 未按入参覆盖：%+v", out)
	}
	if _, ok := out["metadata"]; !ok {
		t.Fatalf("metadata 丢失：%+v", out)
	}
	defaultOut := responsesBaseResponse(2, &responsesRequest{}, "m", "resp_2", "completed")
	if defaultOut["incomplete_details"] != nil {
		t.Fatalf("completed 不应带 incomplete_details：%+v", defaultOut)
	}
}

// responsesNonStreamOutput 覆盖无候选、length 截断与工具调用三种收尾。
func TestResponsesNonStreamOutput(t *testing.T) {
	if items, text, status := responsesNonStreamOutput(&upstreamCompletion{}); items != nil || text != "" || status != "completed" {
		t.Fatalf("无候选 = (%v, %q, %q)", items, text, status)
	}
	content := "你好"
	length := "length"
	up := &upstreamCompletion{}
	up.Choices = append(up.Choices, struct {
		Message      upstreamMessageView `json:"message"`
		FinishReason *string             `json:"finish_reason"`
	}{Message: upstreamMessageView{Content: &content, ToolCalls: json.RawMessage(`[{"id":"c1","function":{"name":"f","arguments":"{}"}}]`)}, FinishReason: &length})
	items, text, status := responsesNonStreamOutput(up)
	if text != content || status != "incomplete" || len(items) != 2 {
		t.Fatalf("完整候选 = (%v, %q, %q)", items, text, status)
	}
}

// message / function 条目要跳过空内容并保留 call_id。
func TestResponsesOutputItems(t *testing.T) {
	if responsesMessageItem("", "") != nil {
		t.Fatal("空正文与空推理不应生成 message 条目")
	}
	if item := responsesMessageItem("", "思考"); item == nil || len(item[fieldContent].([]any)) != 0 {
		t.Fatalf("只有推理时仍应生成空 content 的 message：%+v", item)
	}
	if items := responsesFunctionItems(nil); items != nil {
		t.Fatalf("空 tool_calls 应返回 nil：%v", items)
	}
	if items := responsesFunctionItems(json.RawMessage(`bad`)); items != nil {
		t.Fatalf("非法 tool_calls 应返回 nil：%v", items)
	}
	items := responsesFunctionItems(json.RawMessage(`[{"id":"call_1","function":{"name":"f","arguments":"{}"}}]`))
	if len(items) != 1 || items[0].(map[string]any)[fieldCallID] != "call_1" {
		t.Fatalf("function 条目 = %+v", items)
	}
}

// usage 缺 total_tokens 时用输入+输出回填，details 缺失按 0 输出。
func TestResponsesUsage(t *testing.T) {
	empty := responsesUsage(nil)
	if empty["total_tokens"] != 0 {
		t.Fatalf("空 usage = %+v", empty)
	}
	raw := json.RawMessage(`{"prompt_tokens":3,"completion_tokens":4,"prompt_tokens_details":{"cached_tokens":2},"completion_tokens_details":{"reasoning_tokens":1}}`)
	usage := responsesUsage(raw)
	if usage["total_tokens"] != 7 || usage["input_tokens"] != 3 || usage["output_tokens"] != 4 {
		t.Fatalf("usage 回填 = %+v", usage)
	}
}

// 留档还原要能处理非法 JSON、空消息、正文块与 function_call。
func TestStoredResponseHelpers(t *testing.T) {
	if decodeStoredMessages("{oops") != nil {
		t.Fatal("非法请求 JSON 应返回 nil")
	}
	if msgs := decodeStoredMessages(`{"messages":[{"role":"user"}]}`); len(msgs) != 1 {
		t.Fatalf("messages = %v", msgs)
	}
	if storedAssistantMessage("{oops") != nil {
		t.Fatal("非法响应 JSON 应返回 nil")
	}
	if storedAssistantMessage(`{"output":[]}`) != nil {
		t.Fatal("空响应不应还原 assistant 消息")
	}
	withCalls := storedAssistantMessage(`{"output":[{"type":"message","content":[{"type":"output_text","text":"答复"}]},{"type":"function_call","call_id":"c1","name":"f","arguments":"{}"}]}`)
	if withCalls[fieldContent] != "答复" || len(withCalls["tool_calls"].([]any)) != 1 {
		t.Fatalf("还原消息 = %+v", withCalls)
	}
}

// rawToText 接受字符串、对象 content 与其他 JSON 值（压缩成文本）。
func TestRawToText(t *testing.T) {
	cases := []struct {
		raw     string
		want    string
		wantErr bool
	}{
		{raw: "", want: ""},
		{raw: `"直接文本"`, want: "直接文本"},
		{raw: `{"content":"对象文本"}`, want: "对象文本"},
		{raw: `42`, want: "42"},
		{raw: `{bad`, wantErr: true},
	}
	for _, tc := range cases {
		got, err := rawToText(json.RawMessage(tc.raw))
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Fatalf("rawToText(%q) = (%q, %v)，期望 (%q, err=%v)", tc.raw, got, err, tc.want, tc.wantErr)
		}
	}
}
