// anthropic_test.go 覆盖 Messages 兼容面（§6.3）：
// 入参转换（system/图片/tool_use/tool_result/tools/tool_choice）、
// 响应转换、流式状态机（块成对 start/stop）、错误体形状、count_tokens 估算。
//
// 断言刻意对齐 Anthropic SDK 的真实约束：缺 content_block_stop 或给未知
// stop_reason 都会让官方 SDK 直接报错，因此这些是"能不能用"的问题，不是风格问题。

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// postAnthropic 发一个 Messages 请求。
func postAnthropic(t *testing.T, s *Server, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
	req.Header.Set("anthropic-version", anthropicVersion)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

// anthropicEvent 是一条 Anthropic SSE 事件：event 名 + data 对象。
type anthropicEvent struct {
	// Event 是 SSE 的 event: 字段。
	Event string
	// Data 是 data: 字段解析出的 JSON 对象。
	Data map[string]any
}

// anthropicEvents 解析 Anthropic SSE 事件（event: + data: 成对）。
func anthropicEvents(t *testing.T, body string) []anthropicEvent {
	t.Helper()
	var out []anthropicEvent
	for _, block := range strings.Split(body, "\n\n") {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		var ev string
		var data string
		for _, line := range strings.Split(block, "\n") {
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				ev = v
			} else if v, ok := strings.CutPrefix(line, "data: "); ok {
				data = v
			}
		}
		if ev == "" || data == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(data), &m); err != nil {
			t.Fatalf("事件 %s 的数据不是合法 JSON: %v（%s）", ev, err, data)
		}
		out = append(out, anthropicEvent{Event: ev, Data: m})
	}
	return out
}

// anthropicEventNames 提取事件名序列，便于整体对拍顺序。
func anthropicEventNames(events []anthropicEvent) []string {
	names := make([]string, 0, len(events))
	for _, e := range events {
		names = append(names, e.Event)
	}
	return names
}

// assertAnthropicEventOrder 断言事件名序列与期望完全一致。
func assertAnthropicEventOrder(t *testing.T, events []anthropicEvent, want []string) {
	t.Helper()
	got := anthropicEventNames(events)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("事件顺序不符:\n实际 %v\n期望 %v", got, want)
	}
}

// assertAnthropicUsageValues 断言 input/output token 数。
func assertAnthropicUsageValues(t *testing.T, usage map[string]any, wantIn, wantOut float64) {
	t.Helper()
	if usage["input_tokens"].(float64) != wantIn || usage["output_tokens"].(float64) != wantOut {
		t.Errorf("usage 不符: %v", usage)
	}
}

// assertAnthropicFinalStopReason 断言倒数第二个事件（message_delta）的 stop_reason。
func assertAnthropicFinalStopReason(t *testing.T, events []anthropicEvent, want string) {
	t.Helper()
	md := events[len(events)-2].Data
	if md["delta"].(map[string]any)["stop_reason"] != want {
		t.Errorf("stop_reason 应为 %s: %v", want, md)
	}
}

// assertAnthropicMessageEnvelope 断言非流式响应的顶层形状与 id 前缀。
func assertAnthropicMessageEnvelope(t *testing.T, out map[string]any) {
	t.Helper()
	if out["type"] != "message" || out["role"] != "assistant" {
		t.Fatalf("形状不符: %v", out)
	}
	id, _ := out["id"].(string)
	if !strings.HasPrefix(id, "msg_") {
		t.Fatalf("id 应以 msg_ 开头: %q", id)
	}
}

// assertAnthropicNonStreamContent 断言内容块类型、thinking signature 与工具参数。
func assertAnthropicNonStreamContent(t *testing.T, out map[string]any) {
	t.Helper()
	content := out["content"].([]any)
	var kinds []string
	for _, b := range content {
		kinds = append(kinds, b.(map[string]any)["type"].(string))
	}
	if strings.Join(kinds, ",") != "thinking,tool_use" {
		t.Fatalf("内容块类型不符: %v", kinds)
	}
	// thinking 块必须带非空 signature：Claude 的 schema 把它当必填字段，
	// SDK 回传历史时也原样带着它。
	thinkingBlock := content[0].(map[string]any)
	if sig, _ := thinkingBlock["signature"].(string); sig == "" {
		t.Fatalf("thinking 块缺 signature: %v", thinkingBlock)
	}
	block := content[1].(map[string]any)
	if block["name"] != "get_weather" {
		t.Errorf("工具名不符: %v", block)
	}
	input, _ := block["input"].(map[string]any)
	if input["city"] != "北京" {
		t.Errorf("工具参数应解析成对象: %v", block["input"])
	}
}

// assertAnthropicThinkingSignature 校验 signature_delta 非空且确定性可复现。
func assertAnthropicThinkingSignature(t *testing.T, events []anthropicEvent) {
	t.Helper()
	for _, e := range events {
		if e.Event != "content_block_delta" {
			continue
		}
		d, _ := e.Data["delta"].(map[string]any)
		if d["type"] != "signature_delta" {
			continue
		}
		sig, _ := d["signature"].(string)
		if sig == "" {
			t.Fatal("signature_delta 的 signature 不能为空")
		}
		if again := thinkingSignature("想"); sig != again {
			t.Fatalf("signature 应确定性可复现: %q vs %q", sig, again)
		}
	}
}

// assertAnthropicBlockPairs 断言 content_block_start/stop 成对且 index 递增。
func assertAnthropicBlockPairs(t *testing.T, events []anthropicEvent) {
	t.Helper()
	starts, stops := 0, 0
	lastIndex := -1
	for _, e := range events {
		switch e.Event {
		case "content_block_start":
			starts++
			if int(e.Data["index"].(float64)) != lastIndex+1 {
				t.Errorf("block index 应从 0 递增: %v", e.Data["index"])
			}
			lastIndex = int(e.Data["index"].(float64))
		case "content_block_stop":
			stops++
		}
	}
	if starts != 2 || stops != 2 {
		t.Fatalf("start/stop 应各 2 次，实际 %d/%d", starts, stops)
	}
}

// assertAnthropicConvertedMessages 断言 system 合并为单条、总消息数正确。
func assertAnthropicConvertedMessages(t *testing.T, fc *fakeChat) {
	t.Helper()
	msgs := fc.gotPayload["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("应为 1 system + 3 轮，实际 %d", len(msgs))
	}
	sys := msgs[0].(map[string]any)
	if sys["role"] != "system" || sys["content"] != "你是助手简洁。" {
		t.Fatalf("system 应合并为单条: %v", sys)
	}
}

// assertAnthropicSamplingParams 断言采样参数、stop、max_tokens 的透传。
func assertAnthropicSamplingParams(t *testing.T, fc *fakeChat) {
	t.Helper()
	if fc.gotPayload["temperature"] != 0.5 || fc.gotPayload["top_p"] != 0.9 {
		t.Errorf("采样参数未透传: %v", fc.gotPayload)
	}
	if fc.gotPayload["top_k"] != 20 {
		t.Errorf("top_k 未透传: %v", fc.gotPayload["top_k"])
	}
	if stops, ok := fc.gotPayload["stop"].([]string); !ok || len(stops) != 1 {
		t.Errorf("stop_sequences 未转成 stop: %v", fc.gotPayload["stop"])
	}
	if fc.gotPayload["max_tokens"] != 64 {
		t.Errorf("max_tokens 未透传: %v", fc.gotPayload["max_tokens"])
	}
}

// assertAnthropicImageContent 断言首条消息保留文本 + 图片的多模态数组。
func assertAnthropicImageContent(t *testing.T, msgs []any) {
	t.Helper()
	first := msgs[0].(map[string]any)
	parts, ok := first["content"].([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("应转成多模态数组: %v", first["content"])
	}
	img := parts[1].(map[string]any)["image_url"].(map[string]any)["url"].(string)
	if !strings.HasPrefix(img, "data:image/jpeg;base64,") {
		t.Fatalf("图片应转成 data URL: %q", img)
	}
}

// assertAnthropicToolMessages 断言 tool_use → tool_calls 与 tool_result → role:tool。
func assertAnthropicToolMessages(t *testing.T, msgs []any) {
	t.Helper()
	asst := msgs[1].(map[string]any)
	calls, ok := asst["tool_calls"].([]any)
	if !ok || len(calls) != 1 {
		t.Fatalf("tool_use 应转成 tool_calls: %v", asst)
	}
	fn := calls[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "f" || fn["arguments"] != `{"a":"1"}` {
		t.Errorf("tool_calls 内容不符: %v", fn)
	}
	toolMsg := msgs[2].(map[string]any)
	if toolMsg["role"] != "tool" || toolMsg["tool_call_id"] != "t1" || toolMsg["content"] != "结果" {
		t.Fatalf("tool_result 转换不符: %v", toolMsg)
	}
}

// assertAnthropicToolsWire 断言 tools/tool_choice 转成 chat 嵌套形状。
func assertAnthropicToolsWire(t *testing.T, fc *fakeChat) {
	t.Helper()
	// tools / tool_choice：转一圈 JSON 再断言（payload 里的 schema 是 RawMessage）。
	raw, err := json.Marshal(fc.gotPayload)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Tools []struct {
			Function struct {
				Parameters map[string]any `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
		ToolChoice struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tool_choice"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("转换后的 payload 不是合法 JSON: %v", err)
	}
	if len(wire.Tools) != 1 || wire.Tools[0].Function.Parameters["type"] != "object" {
		t.Errorf("input_schema 未转成 parameters: %+v", wire.Tools)
	}
	if wire.ToolChoice.Function.Name != "f" {
		t.Errorf("tool_choice 映射不符: %+v", wire.ToolChoice)
	}
}

// scanAnthropicToolUse 扫描事件流，返回是否见到 tool_use 块与 input_json_delta。
func scanAnthropicToolUse(t *testing.T, events []anthropicEvent) (sawToolStart, sawJSONDelta bool) {
	t.Helper()
	for _, e := range events {
		if e.Event == "content_block_start" {
			cb := e.Data["content_block"].(map[string]any)
			if cb["type"] == "tool_use" {
				sawToolStart = true
				if cb["name"] != "f" || cb["id"] != "call_1" {
					t.Errorf("tool_use 块字段不符: %v", cb)
				}
			}
		}
		if e.Event == "content_block_delta" {
			if d := e.Data["delta"].(map[string]any); d["type"] == "input_json_delta" {
				sawJSONDelta = true
				if d["partial_json"] != `{"a":1}` {
					t.Errorf("参数增量不符: %v", d)
				}
			}
		}
	}
	return sawToolStart, sawJSONDelta
}

// 非流式：文本 + 思维链 + tool_use + usage 全部转对。
func TestAnthropicNonStream(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":null,"reasoning_content":"想了想","tool_calls":[{"id":"call_9","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"北京\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`}
	s := newChatServer(t, fc)
	rec := postAnthropic(t, s, `{"model":"`+modelsFirstID(t)+`","max_tokens":256,"messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	assertAnthropicMessageEnvelope(t, out)
	if out["stop_reason"] != "tool_use" {
		t.Errorf("有 tool_use 时 stop_reason 必须是 tool_use，实际 %v", out["stop_reason"])
	}
	assertAnthropicNonStreamContent(t, out)
	assertAnthropicUsageValues(t, out["usage"].(map[string]any), 11, 7)
}

// system（字符串/数组）+ 多轮 + top_k/stop 参数都转到上游。
func TestAnthropicRequestConversion(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`}
	s := newChatServer(t, fc)
	body := `{"model":"` + modelsFirstID(t) + `","max_tokens":64,"temperature":0.5,"top_p":0.9,"top_k":20,
		"stop_sequences":["\n\n"],
		"system":[{"type":"text","text":"你是助手"},{"type":"text","text":"简洁。"}],
		"messages":[
			{"role":"user","content":"你好"},
			{"role":"assistant","content":[{"type":"text","text":"在"}]},
			{"role":"user","content":[{"type":"text","text":"再说一次"}]}
		]}`
	rec := postAnthropic(t, s, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	assertAnthropicConvertedMessages(t, fc)
	assertAnthropicSamplingParams(t, fc)
}

// tool_use / tool_result / 图片块 / tools / tool_choice 的转换。
func TestAnthropicToolAndImageConversion(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	s := newChatServer(t, fc)
	body := `{"model":"` + modelsFirstID(t) + `","max_tokens":64,
		"tools":[{"name":"f","description":"d","input_schema":{"type":"object","properties":{"a":{"type":"string"}}}}],
		"tool_choice":{"type":"tool","name":"f"},
		"messages":[
			{"role":"user","content":[{"type":"text","text":"看图"},{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"QUJD"}}]},
			{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"f","input":{"a":"1"}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"结果"}]}]}
		]}`
	rec := postAnthropic(t, s, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	msgs := fc.gotPayload["messages"].([]any)
	// 第一条是多模态数组（文本 + 图片）。
	assertAnthropicImageContent(t, msgs)
	// 第二条是 assistant + tool_calls；第三条是 role:"tool"。
	assertAnthropicToolMessages(t, msgs)
	assertAnthropicToolsWire(t, fc)
}

// tool_choice 的 auto/any/none 映射。
func TestAnthropicToolChoiceMapping(t *testing.T) {
	cases := map[string]any{"auto": "auto", "any": "required", "none": "none"}
	for in, want := range cases {
		got := anthropicToolChoiceToChat(&anthropicToolChoice{Type: in})
		if got != want {
			t.Errorf("%s 应映射为 %v，实际 %v", in, want, got)
		}
	}
	if anthropicToolChoiceToChat(nil) != nil {
		t.Error("nil 应返回 nil")
	}
}

// 流式：块成对 start/stop、事件顺序、stop_reason 与 usage 收尾。
func TestAnthropicStream(t *testing.T) {
	fc := &fakeChat{body: "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"reasoning_content\":\"想\"},\"finish_reason\":\"\"}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"你好\"},\"finish_reason\":\"\"}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"世界\"},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":9,\"completion_tokens\":5}}\n\n" +
		"data: [DONE]\n\n"}
	s := newChatServer(t, fc)
	rec := postAnthropic(t, s, `{"model":"`+modelsFirstID(t)+`","max_tokens":128,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type 不符: %q", ct)
	}
	events := anthropicEvents(t, rec.Body.String())
	want := []string{
		"message_start",
		// thinking 块：delta 之后必须补 signature_delta（Claude schema 要求 thinking 带 signature）
		"content_block_start", "content_block_delta", "content_block_delta", "content_block_stop",
		"content_block_start", "content_block_delta", "content_block_delta", "content_block_stop", // text
		"message_delta", "message_stop",
	}
	assertAnthropicEventOrder(t, events, want)
	// thinking 块的 signature 不能为空，且必须与文本一致地可复现。
	assertAnthropicThinkingSignature(t, events)
	// start/stop 必须成对且 index 递增。
	assertAnthropicBlockPairs(t, events)
	// 思维链块类型。
	if events[1].Data["content_block"].(map[string]any)["type"] != "thinking" {
		t.Errorf("首块应为 thinking: %v", events[1].Data)
	}
	// message_delta 的 stop_reason 与 usage。
	assertAnthropicFinalStopReason(t, events, "end_turn")
	md := events[len(events)-2].Data
	assertAnthropicUsageValues(t, md["usage"].(map[string]any), 9, 5)
}

// 流式工具调用：tool_use 块 + input_json_delta + stop_reason=tool_use。
func TestAnthropicStreamToolUse(t *testing.T) {
	fc := &fakeChat{body: "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"function\":{\"name\":\"f\",\"arguments\":\"\"}}]},\"finish_reason\":\"\"}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"{\\\"a\\\":1}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n" +
		"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":4}}\n\ndata: [DONE]\n\n"}
	s := newChatServer(t, fc)
	rec := postAnthropic(t, s, `{"model":"`+modelsFirstID(t)+`","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	events := anthropicEvents(t, rec.Body.String())
	sawToolStart, sawJSONDelta := scanAnthropicToolUse(t, events)
	if !sawToolStart || !sawJSONDelta {
		t.Fatalf("工具调用事件缺失（start=%v delta=%v）", sawToolStart, sawJSONDelta)
	}
	assertAnthropicFinalStopReason(t, events, "tool_use")
}

// 上游中断：发 error 事件（Anthropic 唯一能在流中报错的机制）。
func TestAnthropicStreamUpstreamBroken(t *testing.T) {
	fc := &fakeChat{body: "data: {\"choices\":[{\"delta\":{\"content\":\"半\"}}]}\n\n"}
	s := newChatServer(t, fc)
	rec := postAnthropic(t, s, `{"model":"`+modelsFirstID(t)+`","max_tokens":16,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	events := anthropicEvents(t, rec.Body.String())
	last := events[len(events)-1]
	if last.Event != "error" {
		t.Fatalf("最后应是 error 事件，实际 %s", last.Event)
	}
	if last.Data["error"].(map[string]any)["type"] != "api_error" {
		t.Errorf("错误类型不符: %v", last.Data)
	}
}

// 入参校验：max_tokens 必填、messages 非空、model 必填、role 非法。
func TestAnthropicValidation(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"缺 model", `{"max_tokens":8,"messages":[{"role":"user","content":"x"}]}`, "缺少 model"},
		{"缺 max_tokens", `{"model":"x","messages":[{"role":"user","content":"x"}]}`, "max_tokens 必填"},
		{"messages 空", `{"model":"x","max_tokens":8,"messages":[]}`, "messages 不能为空"},
		{"role 非法", `{"model":"` + modelsFirstID(t) + `","max_tokens":8,"messages":[{"role":"system","content":"x"}]}`, "role 只能是"},
		{"块类型未知", `{"model":"` + modelsFirstID(t) + `","max_tokens":8,"messages":[{"role":"user","content":[{"type":"video"}]}]}`, "不支持的内容块类型"},
		{"非法 JSON", `{`, "不是合法 JSON"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fc := &fakeChat{body: "{}"}
			s := newChatServer(t, fc)
			rec := postAnthropic(t, s, c.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("应为 400，实际 %d（%s）", rec.Code, rec.Body.String())
			}
			var out map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatalf("错误体不是 JSON: %s", rec.Body.String())
			}
			if out["type"] != "error" {
				t.Errorf("Anthropic 错误体应以 type:error 开头: %v", out)
			}
			msg := out["error"].(map[string]any)["message"].(string)
			if !strings.Contains(msg, c.want) {
				t.Errorf("错误信息应含 %q，实际 %q", c.want, msg)
			}
		})
	}
}

// 上游错误按 Anthropic 类型映射。
func TestAnthropicUpstreamErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
		code string
	}{
		{"鉴权 406", &UpstreamError{Status: 406, Message: "认证失败", Unauthorized: true}, http.StatusBadGateway, "api_error"},
		{"限流 429", &UpstreamError{Status: 429, Message: "slow down", RateLimited: true}, http.StatusTooManyRequests, "rate_limit_error"},
		{"上游 400", &UpstreamError{Status: 400, Message: "bad"}, http.StatusBadRequest, "invalid_request_error"},
		{"上游 503", &UpstreamError{Status: 503, Message: "down"}, http.StatusServiceUnavailable, "api_error"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newChatServer(t, &fakeChat{err: c.err})
			rec := postAnthropic(t, s, `{"model":"`+modelsFirstID(t)+`","max_tokens":8,"messages":[{"role":"user","content":"x"}]}`)
			if rec.Code != c.want {
				t.Fatalf("应为 %d，实际 %d", c.want, rec.Code)
			}
			var out map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &out)
			if got := out["error"].(map[string]any)["type"]; got != c.code {
				t.Fatalf("错误类型应为 %s，实际 %v", c.code, got)
			}
		})
	}
}

// 未知模型 → 400 invalid_request_error（与原版一致，§18.3）。
func TestAnthropicUnknownModel(t *testing.T) {
	s := newChatServer(t, &fakeChat{body: "{}"})
	rec := postAnthropic(t, s, `{"model":"nope","max_tokens":8,"messages":[{"role":"user","content":"x"}]}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("应为 400，实际 %d", rec.Code)
	}
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out["error"].(map[string]any)["type"] != "invalid_request_error" {
		t.Errorf("错误类型不符: %v", out)
	}
}

// count_tokens：估算值、非零、随文本增长。
func TestAnthropicCountTokens(t *testing.T) {
	s := newChatServer(t, &fakeChat{})
	req := httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens",
		strings.NewReader(`{"model":"`+modelsFirstID(t)+`","system":"你是助手","messages":[{"role":"user","content":"hello world"}]}`))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	n := out["input_tokens"].(float64)
	if n <= 0 {
		t.Fatalf("估算值应大于 0: %v", n)
	}
	// 中文按 1 字 1 token、ASCII 按 4 字符 1 token：4 + 11/4 → 至少 6。
	if n < 6 {
		t.Errorf("估算偏低: %v", n)
	}
}

// stop_reason 映射表。
func TestAnthropicStopReason(t *testing.T) {
	cases := map[string]string{
		"stop": "end_turn", "tool_calls": "tool_use", "length": "max_tokens",
		"function_call": "tool_use", "": "end_turn", "weird": "end_turn",
	}
	for in, want := range cases {
		if got := anthropicStopReason(in); got != want {
			t.Errorf("%q 应映射为 %q，实际 %q", in, want, got)
		}
	}
}

// 未装配 Chat → 501 api_error（不是 500）。
func TestAnthropicUnavailable(t *testing.T) {
	s := newTestServer(t, nil)
	rec := postAnthropic(t, s, `{"model":"x","max_tokens":8,"messages":[{"role":"user","content":"x"}]}`)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("应为 501，实际 %d", rec.Code)
	}
}

// TestAnthropicCountTokensAndBlocks 覆盖 count_tokens、图片块、tool_result 与 tool_choice 分支。
func TestAnthropicCountTokensAndBlocks(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	s := newTestServer(t, func(o *Options) { o.Chat = fc })

	if code, _ := doJSON(t, s, http.MethodPost, "/v1/messages/count_tokens", `{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hello world"}]}`); code != http.StatusOK {
		t.Fatalf("count_tokens 应返回 200，实际 %d", code)
	}
	if code, _ := doJSON(t, s, http.MethodPost, "/v1/messages/count_tokens", `{bad`); code != http.StatusBadRequest {
		t.Fatalf("count_tokens 畸形 JSON 应返回 400，实际 %d", code)
	}

	reqBody := `{"model":"` + modelsFirstID(t) + `","max_tokens":32,"tool_choice":{"type":"any"},"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AQID"}},{"type":"tool_result","tool_use_id":"tu_1","content":"done"}]}]}`
	if rec := postAnthropic(t, s, reqBody); rec.Code != http.StatusOK {
		t.Fatalf("带图片与 tool_result 的消息应返回 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}

	urlBody := `{"model":"` + modelsFirstID(t) + `","max_tokens":32,"tool_choice":{"type":"tool","name":"fn"},"messages":[{"role":"user","content":[{"type":"image","source":{"type":"url","url":"https://example.com/a.png"}}]}]}`
	if rec := postAnthropic(t, s, urlBody); rec.Code != http.StatusOK {
		t.Fatalf("带 URL 图片与指定 tool_choice 应返回 200，实际 %d", rec.Code)
	}

	errS := newTestServer(t, func(o *Options) { o.Chat = &fakeChat{err: errors.New("upstream failed")} })
	if rec := postAnthropic(t, errS, `{"model":"`+modelsFirstID(t)+`","max_tokens":8,"messages":[{"role":"user","content":"x"}]}`); rec.Code < 400 {
		t.Fatalf("非流式上游失败应返回 4xx/5xx，实际 %d", rec.Code)
	}
}

// TestAnthropicStreamToolUseAndUsage 覆盖流式 tool_use 块起止、参数增量与 usage 映射。
func TestAnthropicStreamToolUseAndUsage(t *testing.T) {
	sse := "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"tu_1\",\"type\":\"function\",\"function\":{\"name\":\"search\",\"arguments\":\"\"}}]},\"finish_reason\":\"\"}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"{\\\"q\\\":\\\"go\\\"}\"}}]},\"finish_reason\":\"\"}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}],\"usage\":{\"prompt_tokens\":4,\"completion_tokens\":6}}\n\ndata: [DONE]\n\n"
	s := newTestServer(t, func(o *Options) { o.Chat = &fakeChat{body: sse} })
	rec := postAnthropic(t, s, `{"model":"`+modelsFirstID(t)+`","max_tokens":32,"stream":true,"messages":[{"role":"user","content":"x"}]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "input_json_delta") {
		t.Fatalf("流式 tool_use 响应异常: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

// TestAnthropicNonStreamToolUseBlocks 覆盖非流式 tool_calls → tool_use 块转换。
func TestAnthropicNonStreamToolUseBlocks(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"tu_2","type":"function","function":{"name":"calc","arguments":"{\"x\":1}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":3,"completion_tokens":4}}`}
	s := newTestServer(t, func(o *Options) { o.Chat = fc })
	rec := postAnthropic(t, s, `{"model":"`+modelsFirstID(t)+`","max_tokens":32,"messages":[{"role":"user","content":"calc"}]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"tool_use"`) {
		t.Fatalf("非流式 tool_use 响应异常: code=%d body=%s", rec.Code, rec.Body.String())
	}
}
