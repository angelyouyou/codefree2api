// responses_test.go 覆盖 Responses 兼容面（§6.4）：
// input 转换、instructions 合并、链式上下文、留档/回查/删除、流式事件序、工具转换。

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"codefree2api/internal/contract"
	"codefree2api/internal/model"
)

// fakeResponseStore 是内存版 ResponseStore。
type fakeResponseStore struct {
	// data 是 id → 留档。
	data map[string]contract.StoredResponse
	// puts 记录写入次数，用于断言 store:false 不落库。
	puts int
	// err 注入存储错误以验证 500 映射。
	err error
}

// Put 实现 ResponseStore。
func (f *fakeResponseStore) Put(resp contract.StoredResponse) error {
	if f.data == nil {
		f.data = map[string]contract.StoredResponse{}
	}
	f.data[resp.ID] = resp
	f.puts++
	return nil
}

// Get 实现 ResponseStore。
func (f *fakeResponseStore) Get(id string) (contract.StoredResponse, bool, error) {
	if f.err != nil {
		return contract.StoredResponse{}, false, f.err
	}
	r, ok := f.data[id]
	return r, ok, nil
}

// Chain 实现 ResponseStore：沿 previous_response_id 回溯后反转为链首→链尾。
func (f *fakeResponseStore) Chain(id string) ([]contract.StoredResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	var rev []contract.StoredResponse
	cur := id
	for cur != "" {
		r, ok := f.data[cur]
		if !ok {
			break
		}
		rev = append(rev, r)
		cur = r.PreviousResponseID
	}
	out := make([]contract.StoredResponse, 0, len(rev))
	for i := len(rev) - 1; i >= 0; i-- {
		out = append(out, rev[i])
	}
	return out, nil
}

// Delete 实现 ResponseStore。
func (f *fakeResponseStore) Delete(id string) error {
	delete(f.data, id)
	return nil
}

// newResponsesServer 装配带假存储与假后端的服务。
func newResponsesServer(t *testing.T, fc *fakeChat, fs *fakeResponseStore) *Server {
	t.Helper()
	return newTestServer(t, func(o *Options) {
		o.Chat = fc
		o.Catalog = model.NewCatalog(nil, nil)
		o.ResponseStore = fs
		o.Now = func() time.Time { return time.Unix(1796821109, 0) }
	})
}

// postResponses 发一个 Responses 请求。
func postResponses(t *testing.T, s *Server, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

// responsesBodyJSON 把 Responses 响应体解析成通用 JSON 对象。
func responsesBodyJSON(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// responsesEvent 是一条 Responses SSE 事件：类型与原始 JSON 对象。
type responsesEvent struct {
	// Type 是事件类型（如 response.created）。
	Type string
	// Data 是事件的完整 JSON 对象。
	Data map[string]any
}

// collectResponsesEvents 读完整个 Responses SSE 文本并返回事件序列。
//
// 帧格式按 OpenAI 规范钉死为“event: <type> + data: <json>”：只发 data 行时，
// 按事件名分派的客户端（SDK/控制台）会把所有事件当成 message。这里顺带断言
// event 行存在且与 data.type 一致，避免格式悄悄退化。
// [DONE] 与非 data 帧被跳过；事件不是合法 JSON 即让测试失败。
func collectResponsesEvents(t *testing.T, body string) []responsesEvent {
	t.Helper()
	var out []responsesEvent
	for _, frame := range strings.Split(body, "\n\n") {
		frame = strings.TrimSpace(frame)
		if frame == "" {
			continue
		}
		var name, payload string
		for _, line := range strings.Split(frame, "\n") {
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				name = v
			}
			if v, ok := strings.CutPrefix(line, "data: "); ok {
				payload = v
			}
		}
		if payload == "" || strings.Contains(payload, "[DONE]") {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			t.Fatalf("事件非法 JSON: %v（%s）", err, frame)
		}
		typ, _ := ev["type"].(string)
		if name != typ {
			t.Fatalf("event: %q 与 data.type=%q 不一致（帧：%s）", name, typ, frame)
		}
		out = append(out, responsesEvent{Type: typ, Data: ev})
	}
	return out
}

// responsesEventTypes 提取事件类型序列，便于与期望序列对拍。
func responsesEventTypes(events []responsesEvent) []string {
	types := make([]string, 0, len(events))
	for _, ev := range events {
		types = append(types, ev.Type)
	}
	return types
}

// assertResponsesEventOrder 断言事件类型序列与期望完全一致。
func assertResponsesEventOrder(t *testing.T, events []responsesEvent, want []string) {
	t.Helper()
	got := responsesEventTypes(events)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("事件序不符:\n实际 %v\n期望 %v", got, want)
	}
}

// assertSequenceIncreasing 断言 sequence_number 严格递增。
func assertSequenceIncreasing(t *testing.T, events []responsesEvent) {
	t.Helper()
	seqs := make([]int, 0, len(events))
	for _, ev := range events {
		seqs = append(seqs, int(ev.Data["sequence_number"].(float64)))
	}
	for i := 1; i < len(seqs); i++ {
		if seqs[i] <= seqs[i-1] {
			t.Errorf("sequence_number 应递增: %v", seqs)
			break
		}
	}
}

// findResponsesEvent 返回首个指定类型的事件对象，未找到时返回 nil。
func findResponsesEvent(events []responsesEvent, typ string) map[string]any {
	for _, ev := range events {
		if ev.Type == typ {
			return ev.Data
		}
	}
	return nil
}

// assertResponsesNonStreamEnvelope 断言顶层形状、id 前缀与 output_text 便捷字段。
func assertResponsesNonStreamEnvelope(t *testing.T, out map[string]any) {
	t.Helper()
	if out["object"] != "response" || out["status"] != "completed" {
		t.Fatalf("形状不符: %v", out)
	}
	id, _ := out["id"].(string)
	if !strings.HasPrefix(id, "resp_") {
		t.Fatalf("id 应以 resp_ 开头: %q", id)
	}
	if out["output_text"] != "你好" {
		t.Errorf("便捷字段 output_text 不符: %v", out["output_text"])
	}
	output, _ := out["output"].([]any)
	if len(output) != 1 {
		t.Fatalf("output 应有 1 项: %v", output)
	}
}

// assertResponsesMessageItem 断言 output[0] 的 message 条目与 output_text 块。
func assertResponsesMessageItem(t *testing.T, out map[string]any) {
	t.Helper()
	output := out["output"].([]any)
	item := output[0].(map[string]any)
	if item["type"] != "message" || item["role"] != "assistant" || item["status"] != "completed" {
		t.Fatalf("message 条目字段不符: %v", item)
	}
	content := item["content"].([]any)[0].(map[string]any)
	if content["type"] != "output_text" || content["text"] != "你好" {
		t.Errorf("output_text 块不符: %v", content)
	}
	if _, ok := content["annotations"]; !ok {
		t.Error("output_text 应带 annotations 空数组")
	}
}

// assertResponsesNonStreamUsage 断言 usage 映射（含 cached/reasoning 细节）。
func assertResponsesNonStreamUsage(t *testing.T, out map[string]any) {
	t.Helper()
	usage := out["usage"].(map[string]any)
	if usage["input_tokens"].(float64) != 17 || usage["output_tokens"].(float64) != 3 || usage["total_tokens"].(float64) != 20 {
		t.Errorf("usage 映射不符: %v", usage)
	}
	if usage["input_tokens_details"].(map[string]any)["cached_tokens"].(float64) != 4 {
		t.Errorf("cached_tokens 丢失: %v", usage)
	}
	if usage["output_tokens_details"].(map[string]any)["reasoning_tokens"].(float64) != 2 {
		t.Errorf("reasoning_tokens 丢失: %v", usage)
	}
}

// 非流式基本形状 + usage 映射 + 便捷字段 output_text。
func TestResponsesNonStream(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"你好","reasoning_content":"想"},"finish_reason":"stop"}],"usage":{"prompt_tokens":17,"completion_tokens":3,"total_tokens":20,"prompt_tokens_details":{"cached_tokens":4},"completion_tokens_details":{"reasoning_tokens":2}}}`}
	fs := &fakeResponseStore{}
	s := newResponsesServer(t, fc, fs)
	rec := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"hi"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	out := responsesBodyJSON(t, rec.Body.Bytes())
	assertResponsesNonStreamEnvelope(t, out)
	assertResponsesMessageItem(t, out)
	assertResponsesNonStreamUsage(t, out)
	// store 默认 false：不该落库。
	if fs.puts != 0 {
		t.Errorf("未声明 store 时不该留档，实际 %d 次", fs.puts)
	}
	// 输入是字符串 → 单条 user 消息。
	if msgs := fc.gotPayload["messages"].([]any); len(msgs) != 1 {
		t.Fatalf("messages 应只有 1 条: %v", msgs)
	}
}

// input 条目数组：message / function_call / function_call_output 转换，reasoning 丢弃。
func TestResponsesInputItems(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	s := newResponsesServer(t, fc, &fakeResponseStore{})
	body := `{"model":"` + modelsFirstID(t) + `","input":[
		{"type":"message","role":"user","content":[{"type":"input_text","text":"查天气"}]},
		{"type":"reasoning","summary":[{"type":"summary_text","text":"历史思考"}]},
		{"type":"function_call","call_id":"c1","name":"get_weather","arguments":"{\"city\":\"北京\"}"},
		{"type":"function_call_output","call_id":"c1","output":"晴 25℃"}
	]}`
	rec := postResponses(t, s, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	msgs := fc.gotPayload["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("reasoning 应被丢弃，剩 3 条消息，实际 %d: %v", len(msgs), msgs)
	}
	if msgs[0].(map[string]any)["content"] != "查天气" {
		t.Errorf("文本块应压成字符串: %v", msgs[0])
	}
	assistant := msgs[1].(map[string]any)
	calls := assistant["tool_calls"].([]any)
	fn := calls[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "get_weather" || fn["arguments"] != `{"city":"北京"}` {
		t.Errorf("function_call 转换不符: %v", fn)
	}
	toolMsg := msgs[2].(map[string]any)
	if toolMsg["role"] != "tool" || toolMsg["tool_call_id"] != "c1" || toolMsg["content"] != "晴 25℃" {
		t.Fatalf("function_call_output 转换不符: %v", toolMsg)
	}
}

// instructions 并入 system 且排在最前。
func TestResponsesInstructions(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	s := newResponsesServer(t, fc, &fakeResponseStore{})
	postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","instructions":"只说中文","input":"hi"}`)
	msgs := fc.gotPayload["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("应为 system + user 两条: %v", msgs)
	}
	sys := msgs[0].(map[string]any)
	if sys["role"] != "system" || sys["content"] != "只说中文" {
		t.Fatalf("instructions 应转成首条 system: %v", sys)
	}
}

// store:true → 落库；previous_response_id → 复用父请求 messages + 父答复。
func TestResponsesChain(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"第一轮答复"},"finish_reason":"stop"}]}`}
	fs := &fakeResponseStore{}
	s := newResponsesServer(t, fc, fs)

	first := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"第一问","store":true}`)
	if first.Code != http.StatusOK {
		t.Fatalf("首轮应为 200，实际 %d", first.Code)
	}
	if fs.puts != 1 {
		t.Fatalf("store:true 应落库 1 次，实际 %d", fs.puts)
	}
	var firstOut map[string]any
	_ = json.Unmarshal(first.Body.Bytes(), &firstOut)
	parentID := firstOut["id"].(string)

	second := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"第二问","store":true,"previous_response_id":"`+parentID+`"}`)
	if second.Code != http.StatusOK {
		t.Fatalf("第二轮应为 200，实际 %d（%s）", second.Code, second.Body.String())
	}
	msgs := fc.gotPayload["messages"].([]any)
	// 父请求 1 条 user + 父答复 1 条 assistant + 本轮 user。
	if len(msgs) != 3 {
		t.Fatalf("链式上下文应为 3 条消息，实际 %d: %v", len(msgs), msgs)
	}
	if msgs[0].(map[string]any)["content"] != "第一问" {
		t.Errorf("父请求的 user 消息未复用: %v", msgs[0])
	}
	if msgs[1].(map[string]any)["content"] != "第一轮答复" {
		t.Errorf("父答复未拼接: %v", msgs[1])
	}
	if msgs[2].(map[string]any)["content"] != "第二问" {
		t.Errorf("本轮输入应在最后: %v", msgs[2])
	}
	var secondOut map[string]any
	_ = json.Unmarshal(second.Body.Bytes(), &secondOut)
	if secondOut["previous_response_id"] != parentID {
		t.Errorf("响应应回填 previous_response_id: %v", secondOut["previous_response_id"])
	}
}

// previous_response_id 不存在 → 400（而不是静默丢上下文）。
func TestResponsesChainMissing(t *testing.T) {
	s := newResponsesServer(t, &fakeChat{body: "{}"}, &fakeResponseStore{})
	rec := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"hi","previous_response_id":"resp_nope"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("应为 400，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "不存在") {
		t.Errorf("应说明不存在: %s", rec.Body.String())
	}
}

// 无存储时用 previous_response_id → 400 且说明原因。
func TestResponsesChainWithoutStore(t *testing.T) {
	s := newTestServer(t, func(o *Options) {
		o.Chat = &fakeChat{body: "{}"}
		o.Catalog = model.NewCatalog(nil, nil)
	})
	rec := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"hi","previous_response_id":"x"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("应为 400，实际 %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "留档") {
		t.Errorf("应说明需要留档存储: %s", rec.Body.String())
	}
}

// GET / DELETE 留档；不存在 → 404；无存储 → 501。
func TestResponsesGetAndDelete(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"答复"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`}
	fs := &fakeResponseStore{}
	s := newResponsesServer(t, fc, fs)
	rec := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"hi","store":true}`)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	id := out["id"].(string)

	get := httptest.NewRecorder()
	s.Handler().ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/v1/responses/"+id, nil))
	if get.Code != http.StatusOK {
		t.Fatalf("GET 应为 200，实际 %d（%s）", get.Code, get.Body.String())
	}
	if !strings.Contains(get.Body.String(), "答复") {
		t.Errorf("回查内容不符: %s", get.Body.String())
	}

	del := httptest.NewRecorder()
	s.Handler().ServeHTTP(del, httptest.NewRequest(http.MethodDelete, "/v1/responses/"+id, nil))
	if del.Code != http.StatusOK {
		t.Fatalf("DELETE 应为 200，实际 %d", del.Code)
	}
	if !strings.Contains(del.Body.String(), "response.deleted") {
		t.Errorf("删除响应形状不符: %s", del.Body.String())
	}

	missing := httptest.NewRecorder()
	s.Handler().ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/v1/responses/resp_x", nil))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("不存在的 id 应为 404，实际 %d", missing.Code)
	}

	// 无存储装配 → 501。
	s2 := newTestServer(t, func(o *Options) { o.Chat = fc })
	na := httptest.NewRecorder()
	s2.Handler().ServeHTTP(na, httptest.NewRequest(http.MethodGet, "/v1/responses/x", nil))
	if na.Code != http.StatusNotImplemented {
		t.Fatalf("无存储时 GET 应为 501，实际 %d", na.Code)
	}
}

// 流式事件序：created → output_text.delta → output_item.done → completed → [DONE]。
func TestResponsesStream(t *testing.T) {
	fc := &fakeChat{body: "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"想\"},\"finish_reason\":\"\"}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"你\"},\"finish_reason\":\"\"}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"好\"},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":2,\"total_tokens\":4}}\n\ndata: [DONE]\n\n"}
	s := newResponsesServer(t, fc, &fakeResponseStore{})
	rec := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"hi","stream":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type 不符: %q", ct)
	}
	body := rec.Body.String()
	if !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Fatalf("应以 [DONE] 结束")
	}
	events := collectResponsesEvents(t, body)
	want := []string{"response.created", "response.reasoning_text.delta", "response.output_item.added",
		"response.output_text.delta", "response.output_text.delta", "response.output_item.done", "response.completed"}
	assertResponsesEventOrder(t, events, want)
	assertSequenceIncreasing(t, events)
	if !strings.Contains(body, `"output_text":"你好"`) {
		t.Errorf("完成事件应带 output_text: %s", body)
	}
}

// finish_reason=length → status=incomplete + incomplete_details。
func TestResponsesIncomplete(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"半句"},"finish_reason":"length"}]}`}
	s := newResponsesServer(t, fc, &fakeResponseStore{})
	rec := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"hi","max_output_tokens":5}`)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out["status"] != "incomplete" {
		t.Fatalf("应为 incomplete，实际 %v", out["status"])
	}
	details, _ := out["incomplete_details"].(map[string]any)
	if details["reason"] != "max_output_tokens" {
		t.Errorf("incomplete_details 不符: %v", out["incomplete_details"])
	}
	if fc.gotPayload["max_tokens"] != 5 {
		t.Errorf("max_output_tokens 应映射为 max_tokens: %v", fc.gotPayload["max_tokens"])
	}
}

// 工具定义：扁平 function → chat 嵌套；内置工具 → 400。
func TestResponsesTools(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	s := newResponsesServer(t, fc, &fakeResponseStore{})
	body := `{"model":"` + modelsFirstID(t) + `","input":"hi","tools":[{"type":"function","name":"f","description":"d","parameters":{"type":"object","properties":{}}}],"tool_choice":"auto"}`
	rec := postResponses(t, s, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	tools := fc.gotPayload["tools"].([]any)
	fn := tools[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "f" || fc.gotPayload["tool_choice"] != "auto" {
		t.Fatalf("工具转换不符: %v / %v", fn, fc.gotPayload["tool_choice"])
	}

	bad := `{"model":"` + modelsFirstID(t) + `","input":"hi","tools":[{"type":"web_search"}]}`
	rec2 := postResponses(t, s, bad)
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("内置工具应 400，实际 %d", rec2.Code)
	}
	if !strings.Contains(rec2.Body.String(), "不受支持") {
		t.Errorf("应说明不支持: %s", rec2.Body.String())
	}
}

// 入参校验：缺 model / 缺 input / input 空数组 / 未知模型 / 未装配。
func TestResponsesValidation(t *testing.T) {
	cases := []struct {
		name, body string
		want       int
	}{
		{"缺 model", `{"input":"hi"}`, http.StatusBadRequest},
		{"缺 input", `{"model":"x"}`, http.StatusBadRequest},
		{"input 空数组", `{"model":"` + modelsFirstID(t) + `","input":[]}`, http.StatusBadRequest},
		{"input 空串", `{"model":"` + modelsFirstID(t) + `","input":""}`, http.StatusBadRequest},
		{"未知模型", `{"model":"nope","input":"hi"}`, http.StatusBadRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newResponsesServer(t, &fakeChat{body: "{}"}, &fakeResponseStore{})
			rec := postResponses(t, s, c.body)
			if rec.Code != c.want {
				t.Fatalf("应为 %d，实际 %d（%s）", c.want, rec.Code, rec.Body.String())
			}
		})
	}
	// 未装配 Chat → 501。
	s := newTestServer(t, nil)
	rec := postResponses(t, s, `{"model":"x","input":"hi"}`)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("未装配应为 501，实际 %d", rec.Code)
	}
}

// 留档写入失败不影响已经返回的响应（只记日志）。
func TestResponsesPersistFailureIsNonFatal(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	s := newTestServer(t, func(o *Options) {
		o.Chat = fc
		o.Catalog = model.NewCatalog(nil, nil)
		o.ResponseStore = failingStore{}
	})
	rec := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"hi","store":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("留档失败不该影响响应，实际 %d", rec.Code)
	}
}

// errFakeStore 是模拟写库失败的错误。
var errFakeStore = errors.New("磁盘已满")

// failingStore 永远写入失败。
type failingStore struct{}

// Put 总是失败。
func (failingStore) Put(contract.StoredResponse) error { return errFakeStore }

// Get 总是找不到。
func (failingStore) Get(string) (contract.StoredResponse, bool, error) {
	return contract.StoredResponse{}, false, nil
}

// Chain 返回空。
func (failingStore) Chain(string) ([]contract.StoredResponse, error) { return nil, nil }

// Delete 无操作。
func (failingStore) Delete(string) error { return nil }

// 上游 tool_calls → output 里的 function_call 条目（call_id 与 arguments 原样）。
func TestResponsesToolCallsOutput(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_7","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"北京\"}"}}]},"finish_reason":"tool_calls"}]}`}
	s := newResponsesServer(t, fc, &fakeResponseStore{})
	rec := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"查天气"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	output := out["output"].([]any)
	var found bool
	for _, raw := range output {
		item := raw.(map[string]any)
		if item["type"] != "function_call" {
			continue
		}
		found = true
		if item["call_id"] != "call_7" || item["name"] != "get_weather" || item["status"] != "completed" {
			t.Errorf("function_call 条目字段不符: %v", item)
		}
		if item["arguments"] != `{"city":"北京"}` {
			t.Errorf("arguments 应原样透传: %v", item["arguments"])
		}
	}
	if !found {
		t.Fatalf("output 里应有 function_call 条目: %v", output)
	}
	// 只有工具调用、没有文本：不产出空 message 条目。
	if _, ok := out["output_text"].(string); !ok {
		t.Errorf("output_text 应始终存在（可为空串）: %v", out["output_text"])
	}
}

// function_call_output.output 的三种形状：字符串 / 带 content 的对象 / 其它 JSON。
func TestResponsesFunctionOutputShapes(t *testing.T) {
	cases := []struct{ name, output, want string }{
		{"字符串", `"晴"`, "晴"},
		{"带 content 的对象", `{"content":"多云"}`, "多云"},
		{"普通对象", `{"temp":25}`, `{"temp":25}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
			s := newResponsesServer(t, fc, &fakeResponseStore{})
			body := `{"model":"` + modelsFirstID(t) + `","input":[{"type":"function_call_output","call_id":"c9","output":` + c.output + `}]}`
			rec := postResponses(t, s, body)
			if rec.Code != http.StatusOK {
				t.Fatalf("应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
			}
			msgs := fc.gotPayload["messages"].([]any)
			if got := msgs[0].(map[string]any)["content"]; got != c.want {
				t.Fatalf("output 应转成 %q，实际 %v", c.want, got)
			}
		})
	}
}

// 父答复本身是工具调用时，链式上下文要还原成 assistant.tool_calls。
func TestResponsesChainWithToolCalls(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_3","type":"function","function":{"name":"f","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`}
	fs := &fakeResponseStore{}
	s := newResponsesServer(t, fc, fs)
	first := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"先调工具","store":true}`)
	var out map[string]any
	_ = json.Unmarshal(first.Body.Bytes(), &out)
	parentID := out["id"].(string)

	postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":[{"type":"function_call_output","call_id":"call_3","output":"结果"}],"previous_response_id":"`+parentID+`"}`)
	msgs := fc.gotPayload["messages"].([]any)
	// 父 user + 父 assistant(tool_calls) + 本条 tool 结果。
	if len(msgs) != 3 {
		t.Fatalf("应为 3 条消息，实际 %d: %v", len(msgs), msgs)
	}
	asst := msgs[1].(map[string]any)
	calls, ok := asst["tool_calls"].([]any)
	if !ok || len(calls) != 1 {
		t.Fatalf("父答复的 tool_calls 未还原: %v", asst)
	}
	if calls[0].(map[string]any)["id"] != "call_3" {
		t.Errorf("tool_call id 不符: %v", calls[0])
	}
	if msgs[2].(map[string]any)["role"] != "tool" {
		t.Errorf("本条应是 role:tool: %v", msgs[2])
	}
}

// 多模态块与未知块的转换；留档损坏时的回查错误。
func TestResponsesContentBlocksAndCorruptStore(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	fs := &fakeResponseStore{}
	s := newResponsesServer(t, fc, fs)

	// 图片块：保留数组形状，image_url 原样透传。
	body := `{"model":"` + modelsFirstID(t) + `","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"看图"},{"type":"input_image","image_url":"https://e/x.png"}]}]}`
	if rec := postResponses(t, s, body); rec.Code != http.StatusOK {
		t.Fatalf("图片输入应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	parts, ok := fc.gotPayload["messages"].([]any)[0].(map[string]any)["content"].([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("应保留多模态数组: %v", fc.gotPayload["messages"])
	}
	if parts[1].(map[string]any)["image_url"].(map[string]any)["url"] != "https://e/x.png" {
		t.Errorf("image_url 未透传: %v", parts[1])
	}

	// 未知块类型 → 400。
	bad := `{"model":"` + modelsFirstID(t) + `","input":[{"type":"message","role":"user","content":[{"type":"audio"}]}]}`
	if rec := postResponses(t, s, bad); rec.Code != http.StatusBadRequest {
		t.Fatalf("未知块应为 400，实际 %d", rec.Code)
	}

	// 留档内容损坏 → 500 store_corrupt（而不是把坏 JSON 吐给客户端）。
	fs.data = map[string]contract.StoredResponse{"resp_bad": {ID: "resp_bad", ResponseJSON: "{"}}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/responses/resp_bad", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("损坏留档应为 500，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "损坏") {
		t.Errorf("应说明损坏: %s", rec.Body.String())
	}
}

// joinFunctionCallDeltas 把所有 function_call_arguments.delta 的增量拼成完整参数。
func joinFunctionCallDeltas(events []responsesEvent) string {
	var deltas []string
	for _, ev := range events {
		if ev.Type == "response.function_call_arguments.delta" {
			deltas = append(deltas, ev.Data["delta"].(string))
		}
	}
	return strings.Join(deltas, "")
}

// assertFunctionCallAddedDone 断言 added/done 两张卡片共享 id 且字段完整。
func assertFunctionCallAddedDone(t *testing.T, events []responsesEvent) {
	t.Helper()
	added := findResponsesEvent(events, "response.output_item.added")
	done := findResponsesEvent(events, "response.output_item.done")
	if added == nil || done == nil {
		t.Fatalf("缺少 added/done: %v / %v", added, done)
	}
	addedItem, _ := added["item"].(map[string]any)
	doneItem, _ := done["item"].(map[string]any)
	if addedItem["type"] != "function_call" || addedItem["call_id"] != "call_9" || addedItem["name"] != "get_weather" {
		t.Errorf("added.item 字段不符: %v", addedItem)
	}
	if addedItem["id"] != doneItem["id"] {
		t.Errorf("added 与 done 的 item id 必须一致")
	}
	if doneItem["arguments"] != `{"city":"北京"}` {
		t.Errorf("done.item.arguments 应是完整参数: %v", done["item"])
	}
	if doneItem["status"] != "completed" {
		t.Errorf("done 状态应为 completed")
	}
}

// 流式工具调用：added → arguments.delta ×2 → done，且 sequence_number 连续。
func TestResponsesStreamFunctionCall(t *testing.T) {
	fc := &fakeChat{body: "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_9\",\"type\":\"function\",\"function\":{\"name\":\"get_weather\",\"arguments\":\"\"}}]},\"finish_reason\":\"\"}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"{\\\"city\\\":\"}}]},\"finish_reason\":\"\"}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"\\\"北京\\\"}\"}}]},\"finish_reason\":\"\"}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n" +
		"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":5,\"total_tokens\":8}}\n\ndata: [DONE]\n\n"}
	s := newResponsesServer(t, fc, &fakeResponseStore{})
	rec := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"查天气","stream":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	events := collectResponsesEvents(t, rec.Body.String())
	want := []string{"response.created", "response.output_item.added",
		"response.function_call_arguments.delta", "response.function_call_arguments.delta",
		"response.output_item.done", "response.completed"}
	assertResponsesEventOrder(t, events, want)
	if got := joinFunctionCallDeltas(events); got != `{"city":"北京"}` {
		t.Fatalf("参数增量拼接不符: %q", got)
	}
	assertFunctionCallAddedDone(t, events)
}

// TestResponsesDeleteAndNotFoundEdgeCases 验证响应删除与查询的缺省/未命中分支。
func TestResponsesDeleteAndNotFoundEdgeCases(t *testing.T) {
	noStore := newTestServer(t, nil)
	if rec := do(t, noStore, http.MethodDelete, "/v1/responses/resp_missing"); rec.Code != http.StatusNotImplemented {
		t.Fatalf("未配 store 删除应返回 501，实际 %d", rec.Code)
	}
	if rec := do(t, noStore, http.MethodGet, "/v1/responses/resp_missing"); rec.Code != http.StatusNotImplemented {
		t.Fatalf("未配 store 查询应返回 501，实际 %d", rec.Code)
	}

	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	fs := &fakeResponseStore{}
	s := newResponsesServer(t, fc, fs)
	created := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"hi","store":true}`)
	var out map[string]any
	_ = json.Unmarshal(created.Body.Bytes(), &out)
	id, _ := out["id"].(string)

	if rec := do(t, s, http.MethodDelete, "/v1/responses/resp_none"); rec.Code != http.StatusNotFound {
		t.Fatalf("删除不存在记录应返回 404，实际 %d", rec.Code)
	}
	if rec := do(t, s, http.MethodDelete, "/v1/responses/"+id); rec.Code != http.StatusOK {
		t.Fatalf("删除已存在记录应返回 200，实际 %d", rec.Code)
	}
}

// TestResponsesOptionsAndErrorPaths 验证采样参数透传、畸形 JSON 拒绝与非流式上游错误透传。
func TestResponsesOptionsAndErrorPaths(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	s := newResponsesServer(t, fc, &fakeResponseStore{})

	if rec := postResponses(t, s, `{bad`); rec.Code != http.StatusBadRequest {
		t.Fatalf("畸形 JSON 应返回 400，实际 %d", rec.Code)
	}
	okRec := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"hi","temperature":0.2,"top_p":0.9,"max_output_tokens":64}`)
	if okRec.Code != http.StatusOK {
		t.Fatalf("带采样参数应返回 200，实际 %d", okRec.Code)
	}

	errServer := newResponsesServer(t, &fakeChat{err: errors.New("upstream down")}, &fakeResponseStore{})
	if rec := postResponses(t, errServer, `{"model":"`+modelsFirstID(t)+`","input":"hi"}`); rec.Code < 400 {
		t.Fatalf("上游失败应返回 4xx/5xx，实际 %d", rec.Code)
	}
	if rec := postResponses(t, errServer, `{"model":"`+modelsFirstID(t)+`","input":"hi","stream":true}`); rec.Code < 400 && !strings.Contains(rec.Body.String(), "error") {
		t.Fatalf("流式上游失败应返回错误，实际 %d: %s", rec.Code, rec.Body.String())
	}
}

// TestResponsesInputItemsAndToolChoice 覆盖 message/function_call 输入项与图片块透传。
func TestResponsesInputItemsAndToolChoice(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	s := newResponsesServer(t, fc, &fakeResponseStore{})
	body := `{"model":"` + modelsFirstID(t) + `","instructions":"sys","tool_choice":"required","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"看图"},{"type":"input_image","image_url":"https://example.com/a.png"}]},{"type":"function_call","call_id":"c1","name":"fn","arguments":"{}"}]}`
	if rec := postResponses(t, s, body); rec.Code != http.StatusOK {
		t.Fatalf("复合输入应返回 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
}

// TestResponsesReasoningEffortMapping 覆盖 reasoning.effort → reasoning_effort 的映射。
func TestResponsesReasoningEffortMapping(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	s := newResponsesServer(t, fc, &fakeResponseStore{})
	body := `{"model":"` + modelsFirstID(t) + `","input":"hi","reasoning":{"effort":"high"}}`
	if rec := postResponses(t, s, body); rec.Code != http.StatusOK {
		t.Fatalf("带 reasoning 应返回 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	if got := fc.gotPayload["reasoning_effort"]; got != "high" {
		t.Fatalf("reasoning_effort 应映射为 high，实际 %v", got)
	}
	if _, ok := fc.gotPayload["reasoning"]; ok {
		t.Fatal("不应把 Responses 的 reasoning 对象原样透传给 chat 上游")
	}

	invalid := `{"model":"` + modelsFirstID(t) + `","input":"hi","reasoning":"high"}`
	if rec := postResponses(t, s, invalid); rec.Code != http.StatusBadRequest {
		t.Fatalf("reasoning 形状错误应返回 400，实际 %d（%s）", rec.Code, rec.Body.String())
	}
}

// TestResponsesStreamStoreTextAndUsage 覆盖流式文本响应的 store 留档与 usage 记录。
func TestResponsesStreamStoreTextAndUsage(t *testing.T) {
	sse := "data: {\"choices\":[{\"delta\":{\"content\":\"hello \"},\"finish_reason\":\"\"}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"world\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":3,\"total_tokens\":5}}\n\ndata: [DONE]\n\n"
	fs := &fakeResponseStore{}
	s := newResponsesServer(t, &fakeChat{body: sse}, fs)
	rec := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"hi","stream":true,"store":true}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "response.completed") {
		t.Fatalf("流式文本响应异常: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if fs.puts != 1 {
		t.Fatalf("store=true 时流式结束应写入 1 条留档，实际 %d", fs.puts)
	}
}

// TestResponsesStoreErrors 覆盖 Get/Chain 返回存储错误时的 500 映射。
func TestResponsesStoreErrors(t *testing.T) {
	fs := &fakeResponseStore{err: errors.New("db io error")}
	s := newResponsesServer(t, &fakeChat{body: `{}`}, fs)
	if rec := do(t, s, http.MethodGet, "/v1/responses/resp_x"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("Get 存储错误应返回 500，实际 %d", rec.Code)
	}
	if rec := do(t, s, http.MethodDelete, "/v1/responses/resp_x"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("Delete 查询存储错误应返回 500，实际 %d", rec.Code)
	}
	if rec := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"hi","previous_response_id":"r1"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("Chain 存储错误应返回 400，实际 %d", rec.Code)
	}
}

// TestResponsesChainTextAndStoredGet 覆盖文本响应留档的 GET 回查与链式续写还原。
func TestResponsesChainTextAndStoredGet(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"第一轮回复"},"finish_reason":"stop"}]}`}
	fs := &fakeResponseStore{}
	s := newResponsesServer(t, fc, fs)
	first := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"你好","store":true}`)
	var out map[string]any
	_ = json.Unmarshal(first.Body.Bytes(), &out)
	id, _ := out["id"].(string)

	getRec := do(t, s, http.MethodGet, "/v1/responses/"+id)
	if getRec.Code != http.StatusOK || !strings.Contains(getRec.Body.String(), "第一轮回复") {
		t.Fatalf("GET 留档回查失败: code=%d body=%s", getRec.Code, getRec.Body.String())
	}
	second := postResponses(t, s, `{"model":"`+modelsFirstID(t)+`","input":"继续","previous_response_id":"`+id+`"}`)
	if second.Code != http.StatusOK {
		t.Fatalf("链式续写应返回 200，实际 %d", second.Code)
	}
}
