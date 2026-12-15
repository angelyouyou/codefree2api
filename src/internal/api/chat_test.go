// chat_test.go 覆盖 `POST /v1/chat/completions` 的入站校验、别名解析、
// 流式归一化（N-01~N-07）与上游错误翻译。上游用假后端，不触网。

package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"codefree2api/internal/contract"
	"codefree2api/internal/model"
)

// fakeChat 是可控的 ChatBackend。
type fakeChat struct {
	// body 是上游响应体（流式时是 SSE 文本）。
	body string
	// reader 非空时直接用它作为响应体（模拟长流）。
	reader io.ReadCloser
	// ctxReader 为真时用一个"直到 ctx 取消才返回"的响应体，
	// 模拟真实上游连接在断开时报错的行为。
	ctxReader bool
	// started/closed 由 ctxReader 模式下的响应体回写。
	started chan struct{}
	closed  chan struct{}
	// err 非空时直接返回该错误。
	err error
	// gotPayload 记录实际收到的请求体，用于断言透传。
	gotPayload map[string]any
	// gotModel/gotSession/gotTrace 记录解析后的模型名、亲和头与追踪 ID。
	gotModel   string
	gotSession string
	gotTrace   string
	// calls 是调用次数。
	calls int
}

// Chat 实现 ChatBackend。
func (f *fakeChat) Chat(ctx context.Context, payload map[string]any, model, sessionID, traceID string) (io.ReadCloser, error) {
	f.calls++
	f.gotPayload = payload
	f.gotModel = model
	f.gotSession = sessionID
	f.gotTrace = traceID
	if f.err != nil {
		return nil, f.err
	}
	if f.ctxReader {
		// 渠道已由测试预先创建：测试侧要在 Chat 返回前就能等待它们。
		if f.started == nil {
			f.started = make(chan struct{})
		}
		if f.closed == nil {
			f.closed = make(chan struct{})
		}
		return &ctxBlockingBody{ctx: ctx, started: f.started, closed: f.closed}, nil
	}
	if f.reader != nil {
		return f.reader, nil
	}
	return io.NopCloser(strings.NewReader(f.body)), nil
}

// newChatServer 装配带目录与假后端的服务。
func newChatServer(t *testing.T, fc *fakeChat) *Server {
	t.Helper()
	return newTestServer(t, func(o *Options) {
		o.Chat = fc
		o.Catalog = model.NewCatalog(nil, nil)
	})
}

// postChat 发一个 chat 请求。
func postChat(t *testing.T, s *Server, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

// assertChatCompletionNormalized 断言非流式响应的形状与 content/reasoning 归一化。
func assertChatCompletionNormalized(t *testing.T, out map[string]any) {
	t.Helper()
	if out["object"] != "chat.completion" {
		t.Errorf("object 不符: %v", out["object"])
	}
	id, _ := out["id"].(string)
	if !strings.HasPrefix(id, "chatcmpl-") || id == "chatcmpl-up" {
		t.Errorf("对外 id 应自行生成，实际 %q", id)
	}
	choices := out["choices"].([]any)
	msg := choices[0].(map[string]any)["message"].(map[string]any)
	if msg["content"] != "" {
		t.Errorf("null content 应为空串，实际 %v", msg["content"])
	}
	if msg["reasoning_content"] != "推理过程" {
		t.Errorf("思维链丢失: %v", msg)
	}
}

// assertChatNonStreamPassthrough 断言 usage 细节与请求参数透传，且不输出 fingerprint。
func assertChatNonStreamPassthrough(t *testing.T, out map[string]any, fc *fakeChat) {
	t.Helper()
	usage := out["usage"].(map[string]any)
	if _, ok := usage["prompt_tokens_details"]; !ok {
		t.Error("usage 细节应透传")
	}
	if _, ok := out["system_fingerprint"]; ok {
		t.Error("N-06：不得输出 system_fingerprint")
	}
	// 透传：temperature 必须原样送给上游。
	if fc.gotPayload["temperature"] != 0.3 {
		t.Errorf("未知字段未透传: %v", fc.gotPayload["temperature"])
	}
	if _, ok := fc.gotPayload["messages"]; !ok {
		t.Error("messages 未透传")
	}
}

// 非流式：上游 content=null + reasoning_content → 归一化为 content:"" + 思维链保留。
func TestChatNonStreamNormalizes(t *testing.T) {
	fc := &fakeChat{body: `{"id":"chatcmpl-up","created":1796821109,"choices":[{"message":{"role":"assistant","content":null,"reasoning_content":"推理过程"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7,"prompt_tokens_details":{"audio_tokens":0,"cached_tokens":0}}}`}
	s := newChatServer(t, fc)
	rec := postChat(t, s, `{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}],"temperature":0.3}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	assertChatCompletionNormalized(t, out)
	assertChatNonStreamPassthrough(t, out, fc)
}

// 模型别名/大小写 → canonical ID 才算真正发上游。
func TestChatResolvesAlias(t *testing.T) {
	cat := model.NewCatalog(nil, nil)
	models := cat.List()
	if len(models) == 0 {
		t.Skip("内置目录为空，跳过")
	}
	canonical := models[0].ID
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	s := newTestServer(t, func(o *Options) {
		o.Chat = fc
		o.Catalog = cat
	})
	upper := strings.ToUpper(canonical)
	rec := postChat(t, s, `{"model":"`+upper+`","messages":[{"role":"user","content":"hi"}]}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("大小写不同的模型名应被解析，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	if fc.gotModel != canonical {
		t.Fatalf("应发 canonical ID %q，实际 %q", canonical, fc.gotModel)
	}
	if fc.gotPayload["model"] != canonical {
		t.Fatalf("请求体 model 应被替换，实际 %v", fc.gotPayload["model"])
	}
}

// 目录里没有的模型 → 400 model_not_found + param=model（不浪费一次上游调用）。
//
// 与原版对齐（§18.3）：未知模型是"请求参数不合法"，不是"端点不存在"。
func TestChatUnknownModel(t *testing.T) {
	fc := &fakeChat{body: "{}"}
	s := newChatServer(t, fc)
	rec := postChat(t, s, `{"model":"no-such-model","messages":[{"role":"user","content":"hi"}]}`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("应为 400，实际 %d", rec.Code)
	}
	var out struct {
		Error struct {
			Code  string  `json:"code"`
			Param *string `json:"param"`
			Type  string  `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("错误体不是 JSON: %v", err)
	}
	if out.Error.Code != "model_not_found" {
		t.Fatalf("应带 model_not_found: %s", rec.Body.String())
	}
	if out.Error.Param == nil || *out.Error.Param != "model" {
		t.Fatalf("param 应为 model: %s", rec.Body.String())
	}
	if out.Error.Type != "invalid_request_error" {
		t.Fatalf("type 应为 invalid_request_error: %s", rec.Body.String())
	}
	if fc.calls != 0 {
		t.Fatalf("不该调用上游，实际 %d 次", fc.calls)
	}
}

// 入站校验：缺 model / 缺 messages / 非法 JSON / 空体。
//
// 用真实 canonical ID 而不是 "x"：模型解析排在 messages 校验之前（与原版同序），
// 拿一个不存在的模型会先撞上 model_not_found，测不到这里想测的分支。
func TestChatRequestValidation(t *testing.T) {
	model := modelsFirstID(t)
	cases := []struct{ name, body, want string }{
		{"缺 model", `{"messages":[{"role":"user","content":"hi"}]}`, "缺少 model"},
		{"缺 messages", `{"model":"` + model + `"}`, "缺少 messages"},
		{"messages 非数组", `{"model":"` + model + `","messages":"x"}`, "messages 必须是数组"},
		{"messages 空数组", `{"model":"` + model + `","messages":[]}`, "messages 不能为空"},
		{"非法 JSON", `{`, "不是合法 JSON"},
		{"空体", ``, "请求体为空"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fc := &fakeChat{body: "{}"}
			s := newChatServer(t, fc)
			rec := postChat(t, s, c.body, nil)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("应为 400，实际 %d", rec.Code)
			}
			if !strings.Contains(rec.Body.String(), c.want) {
				t.Fatalf("错误应说明 %q: %s", c.want, rec.Body.String())
			}
		})
	}
}

// 未装配 Chat → 501（控制台/健康检查仍可用）。
func TestChatUnavailable(t *testing.T) {
	s := newTestServer(t, nil)
	rec := postChat(t, s, `{"model":"x","messages":[]}`, nil)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("应为 501，实际 %d", rec.Code)
	}
}

// chatStreamEvents 解析 chat 出站 SSE 文本为事件对象序列（跳过 [DONE]）。
func chatStreamEvents(t *testing.T, body string) []map[string]any {
	t.Helper()
	var events []map[string]any
	for _, line := range strings.Split(body, "\n\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data: ") || strings.Contains(line, "[DONE]") {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
			t.Fatalf("事件不是合法 JSON: %v（%s）", err, line)
		}
		events = append(events, ev)
	}
	return events
}

// assertChatStreamEnvelope 断言每个分片的 object/model，并确认不含 fingerprint。
func assertChatStreamEnvelope(t *testing.T, events []map[string]any, wantModel string) {
	t.Helper()
	for _, ev := range events {
		if ev["object"] != "chat.completion.chunk" {
			t.Errorf("object 不符: %v", ev["object"])
		}
		if ev["model"] != wantModel {
			t.Errorf("model 应回填 canonical，实际 %v", ev["model"])
		}
		// N-06：不输出 system_fingerprint。
		if _, ok := ev["system_fingerprint"]; ok {
			t.Error("不得输出 system_fingerprint")
		}
	}
}

// aggregateChatDeltas 汇总 role 出现次数与 content/reasoning 增量。
func aggregateChatDeltas(events []map[string]any) (roles int, content, reasoning string) {
	for _, ev := range events {
		choices, _ := ev["choices"].([]any)
		for _, c := range choices {
			cm := c.(map[string]any)
			d := cm["delta"].(map[string]any)
			if r, ok := d["role"].(string); ok && r != "" {
				roles++
			}
			if v, ok := d["content"].(string); ok {
				content += v
			}
			if v, ok := d["reasoning_content"].(string); ok {
				reasoning += v
			}
		}
	}
	return roles, content, reasoning
}

// assertChatStreamTerminalUsage 断言最后一个分片带 usage 且 choices 为空数组。
func assertChatStreamTerminalUsage(t *testing.T, events []map[string]any) {
	t.Helper()
	last := events[len(events)-1]
	if _, ok := last["usage"]; !ok {
		t.Error("N-05：终片应带 usage")
	}
	if ch, _ := last["choices"].([]any); len(ch) != 0 {
		t.Errorf("终片 choices 应为空数组，实际 %v", ch)
	}
}

// 流式：事件序列正确、role 只发一次、[DONE] 收尾、usage 出现在终片。
func TestChatStreamSequence(t *testing.T) {
	fc := &fakeChat{body: "data: {\"id\":\"u1\",\"model\":\"upname\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"reasoning_content\":\"想\"},\"finish_reason\":\"\"}]}\n\n" +
		"data: {\"id\":\"u1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"你\"},\"finish_reason\":\"\"}]}\n\n" +
		"data: {\"id\":\"u1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"好\"},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: {\"id\":\"u1\",\"choices\":[],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":2,\"total_tokens\":4}}\n\n" +
		"data: [DONE]\n\n"}
	s := newChatServer(t, fc)
	wantModel := modelsFirstID(t)
	rec := postChat(t, s, `{"model":"`+wantModel+`","messages":[{"role":"user","content":"hi"}],"stream":true}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("应为 200，实际 %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type 不符: %q", ct)
	}
	body := rec.Body.String()
	if !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Fatalf("应以 [DONE] 结束: %q", body[len(body)-40:])
	}
	events := chatStreamEvents(t, body)
	if len(events) != 4 {
		t.Fatalf("应有 4 个事件（3 内容 + 1 usage），实际 %d: %s", len(events), body)
	}
	assertChatStreamEnvelope(t, events, wantModel)
	roles, content, reasoning := aggregateChatDeltas(events)
	if roles != 1 {
		t.Errorf("N-03：role 只应出现一次，实际 %d", roles)
	}
	if content != "你好" {
		t.Errorf("正文拼接不符: %q", content)
	}
	if reasoning != "想" {
		t.Errorf("思维链不符: %q", reasoning)
	}
	assertChatStreamTerminalUsage(t, events)
}

// TestChatArchivesFinalResponse 验证 Chat 非流式/流式响应都进入「响应历史」，
// 且流式正文由增量拼接、usage 保留。
func TestChatArchivesFinalResponse(t *testing.T) {
	fs := &fakeResponseStore{}
	fc := &fakeChat{body: `{"id":"up1","created":1796821109,"choices":[{"message":{"role":"assistant","content":"非流式正文"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`}
	s := newChatServer(t, fc)
	s.opts.ResponseStore = fs

	rec := postChat(t, s, `{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}]}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("非流式应为 200，实际 %d（%s）", rec.Code, rec.Body.String())
	}
	if fs.puts != 1 {
		t.Fatalf("非流式应留档 1 条，实际 %d", fs.puts)
	}
	var stored contract.StoredResponse
	for _, v := range fs.data {
		stored = v
	}
	if !strings.Contains(stored.ResponseJSON, "非流式正文") || !strings.Contains(stored.ResponseJSON, `"total_tokens":7`) {
		t.Fatalf("非流式留档缺少正文或 usage: %s", stored.ResponseJSON)
	}
}

// TestChatArchivesStreamResponse 覆盖流式 Chat 的最终消息拼接与 usage 留档。
func TestChatArchivesStreamResponse(t *testing.T) {
	fs := &fakeResponseStore{}
	fc := &fakeChat{body: "data: {\"id\":\"u1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"流\"},\"finish_reason\":\"\"}]}\n\n" +
		"data: {\"id\":\"u1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"式\"},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: {\"id\":\"u1\",\"choices\":[],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":2,\"total_tokens\":4}}\n\n" +
		"data: [DONE]\n\n"}
	s := newChatServer(t, fc)
	s.opts.ResponseStore = fs

	rec := postChat(t, s, `{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}],"stream":true}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("流式应为 200，实际 %d", rec.Code)
	}
	if fs.puts != 1 {
		t.Fatalf("流式应留档 1 条，实际 %d", fs.puts)
	}
	found := false
	for _, v := range fs.data {
		if strings.Contains(v.ResponseJSON, "流式") && strings.Contains(v.ResponseJSON, `"total_tokens":4`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("流式留档缺少拼接正文或 usage: %#v", fs.data)
	}
}

// 上游没发 [DONE] → 发一个 error 事件（不伪造 [DONE]）。
func TestChatStreamTruncated(t *testing.T) {
	fc := &fakeChat{body: "data: {\"choices\":[{\"delta\":{\"content\":\"半\"}}]}\n\n"}
	s := newChatServer(t, fc)
	rec := postChat(t, s, `{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}],"stream":true}`, nil)
	body := rec.Body.String()
	if strings.Contains(body, "data: [DONE]") {
		t.Fatalf("截断时不该补 [DONE]: %s", body)
	}
	if !strings.Contains(body, "upstream_stream_error") {
		t.Fatalf("应告知客户端流异常: %s", body)
	}
}

// 上游 401/403/406 → 502 + 提示重新登录；429 → 429；500 → 透传 500。
//
// 鉴权类错误按"本地有没有凭据"再分两个码（§18.3）：这里用默认 AuthInfo（未授权），
// 因此期望 upstream_auth_required；另一个分支由 TestChatUpstreamAuthRefreshFailed 覆盖。
func TestChatUpstreamErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
		code string
		// authStatus 是注入的授权快照；非空时覆盖默认的"已授权"。
		authStatus string
	}{
		{"未授权 406", &UpstreamError{Status: 406, Message: "认证失败", Unauthorized: true}, http.StatusBadGateway, "upstream_auth_required", "unauthenticated"},
		{"限流 429", &UpstreamError{Status: 429, Message: "too many", RateLimited: true}, http.StatusTooManyRequests, "upstream_rate_limited", ""},
		{"上游 500", &UpstreamError{Status: 500, Message: "boom"}, http.StatusInternalServerError, "upstream_error", ""},
		{"未知错误", errors.New("网络炸了"), http.StatusBadGateway, "upstream_error", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fc := &fakeChat{err: c.err}
			s := newChatServer(t, fc)
			status := c.authStatus
			if status == "" {
				status = "authorized"
			}
			s.opts.AuthInfo = func(context.Context) AuthInfo {
				return AuthInfo{Status: status, UserID: "12345"}
			}
			rec := postChat(t, s, `{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}]}`, nil)
			if rec.Code != c.want {
				t.Fatalf("应为 %d，实际 %d（%s）", c.want, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), c.code) {
				t.Fatalf("应带错误码 %s: %s", c.code, rec.Body.String())
			}
			// 两种鉴权失败都要给出"下一步做什么"：未登录→去控制台，凭据失效→重新登录。
			if strings.HasPrefix(c.code, "upstream_auth") &&
				!strings.Contains(rec.Body.String(), "控制台") && !strings.Contains(rec.Body.String(), "重新登录") {
				t.Errorf("鉴权失败应给出可操作提示: %s", rec.Body.String())
			}
			if strings.HasPrefix(c.code, "upstream_auth") && !strings.Contains(rec.Body.String(), `"type":"upstream_error"`) {
				t.Errorf("上游鉴权失败 type 应为 upstream_error: %s", rec.Body.String())
			}
		})
	}
}

// 有凭据但上游拒绝（刷新失败）→ 502 upstream_auth_refresh_failed + type=upstream_error。
func TestChatUpstreamAuthRefreshFailed(t *testing.T) {
	fc := &fakeChat{err: &UpstreamError{Status: 401, Message: "token expired", Unauthorized: true}}
	s := newChatServer(t, fc)
	s.opts.AuthInfo = func(context.Context) AuthInfo {
		return AuthInfo{Status: "authorized", UserID: "12345"}
	}
	rec := postChat(t, s, `{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}]}`, nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("应为 502，实际 %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "upstream_auth_refresh_failed") || !strings.Contains(body, `"type":"upstream_error"`) {
		t.Fatalf("应为 upstream_auth_refresh_failed/upstream_error: %s", body)
	}
}

// 会话亲和头透传给上游（上游据此粘会话）。
func TestChatSessionAffinity(t *testing.T) {
	fc := &fakeChat{body: `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`}
	s := newChatServer(t, fc)
	postChat(t, s, `{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}]}`,
		map[string]string{"x-session-affinity": "sess-42"})
	if fc.gotSession != "sess-42" {
		t.Fatalf("亲和头未透传: %q", fc.gotSession)
	}
}

// 上游返回非 JSON → 502 而不是把 HTML 当内容返回。
func TestChatNonStreamInvalidJSON(t *testing.T) {
	fc := &fakeChat{body: "<html>502 Bad Gateway</html>"}
	s := newChatServer(t, fc)
	rec := postChat(t, s, `{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}]}`, nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("应为 502，实际 %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "<html>") {
		t.Error("不该把上游 HTML 塞进错误体")
	}
}

// modelsFirstID 返回内置目录首个 canonical ID（用于断言 model 回填）。
func modelsFirstID(t *testing.T) string {
	t.Helper()
	models := model.NewCatalog(nil, nil).List()
	if len(models) == 0 {
		t.Fatal("内置目录为空")
	}
	return models[0].ID
}

// ctxBlockingBody 模拟"上游连接一直有数据但客户端断开后读失败"：
// ctx 取消后 Read 返回错误，与真实 http 传输层行为一致。
type ctxBlockingBody struct {
	// ctx 是请求上下文。
	ctx context.Context
	// started 在首次 Read 时关闭。
	started chan struct{}
	// closed 在 Close 时关闭。
	closed chan struct{}
}

// Read 阻塞到 ctx 结束后返回错误。
func (b *ctxBlockingBody) Read([]byte) (int, error) {
	select {
	case <-b.started:
	default:
		close(b.started)
	}
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

// Close 标记响应体已释放。
func (b *ctxBlockingBody) Close() error {
	select {
	case <-b.closed:
	default:
		close(b.closed)
	}
	return nil
}

// TC-SEC-03：入站请求体超过 8 MiB 时必须在 handler 层拒绝，且不打到上游。
// 限制写在 decodeChatPayload 里，但以前只有 decode 的单测，没有 HTTP 用例，
// 于是"限制被绕过/错误码变了"不会被发现。
func TestChatRejectsOversizeBody(t *testing.T) {
	fc := &fakeChat{body: `{}`}
	srv := newChatServer(t, fc)
	big := `{"model":"` + modelsFirstID(t) + `","messages":[{"role":"user","content":"` +
		strings.Repeat("a", chatRequestLimit) + `"}]}`
	rec := postChat(t, srv, big, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("超限请求应为 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "超过") {
		t.Errorf("错误信息应说明超出上限：%s", rec.Body.String())
	}
	if fc.calls != 0 {
		t.Errorf("超限请求不应调用上游，实际调用 %d 次", fc.calls)
	}
}

// TC-AUTH-01：本地没有可用凭据时先回 502 upstream_auth_required，不打上游。
// 顺序很重要：上游只会回含糊的签名错误，用户需要的是"去登录"。
func TestChatUpstreamAuthRequired(t *testing.T) {
	fc := &fakeChat{body: `{}`}
	srv := newTestServer(t, func(o *Options) {
		o.Chat = fc
		o.Catalog = model.NewCatalog(nil, nil)
		o.AuthInfo = func(context.Context) AuthInfo { return AuthInfo{Status: "missing"} }
	})
	rec := postChat(t, srv, `{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}]}`, nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("应回 502，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "upstream_auth_required") {
		t.Errorf("错误码应为 upstream_auth_required：%s", rec.Body.String())
	}
	if fc.calls != 0 {
		t.Errorf("无凭据时不应调用上游，实际调用 %d 次", fc.calls)
	}
}

// TC-OPS-03：并发闸门占满时回 503 server_busy + Retry-After，且不打上游。
func TestChatBusyReturns503(t *testing.T) {
	fc := &fakeChat{body: `{}`}
	lim := NewLimiter(1)
	release, err := lim.Acquire(context.Background())
	if err != nil {
		t.Fatalf("占位失败：%v", err)
	}
	defer release()
	srv := newTestServer(t, func(o *Options) {
		o.Chat = fc
		o.Catalog = model.NewCatalog(nil, nil)
		o.Limiter = lim
	})
	// Acquire 在闸门满时会一直等到请求上下文结束，必须给请求设超时，
	// 否则测试自己会挂死（handler 永远等不到名额）。
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"model":"`+modelsFirstID(t)+`","messages":[{"role":"user","content":"hi"}]}`)).WithContext(ctx)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("并发满应为 503，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "server_busy") {
		t.Errorf("错误码应为 server_busy：%s", rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "1" {
		t.Errorf("Retry-After 应为 1，实际 %q", got)
	}
	if fc.calls != 0 {
		t.Errorf("限流拒绝时不应调用上游，实际调用 %d 次", fc.calls)
	}
}

// TestChatErrorAndUnknownModelEdgeCases 覆盖未知模型 404、流式上游失败与 UpstreamError.Error()。
func TestChatErrorAndUnknownModelEdgeCases(t *testing.T) {
	ce := &UpstreamError{Status: http.StatusBadGateway, Message: "boom"}
	if !strings.Contains(ce.Error(), "502") || !strings.Contains(ce.Error(), "boom") {
		t.Fatalf("UpstreamError.Error() 格式异常: %q", ce.Error())
	}
	if empty := (&UpstreamError{Status: http.StatusBadGateway}).Error(); !strings.Contains(empty, "502") {
		t.Fatalf("无消息 UpstreamError.Error() 格式异常: %q", empty)
	}
	errSrv := newTestServer(t, func(o *Options) {
		o.Catalog = &fakeCatalog{models: []model.Model{{ID: modelsFirstID(t)}}}
		o.Chat = &fakeChat{err: ce}
	})
	if rec := postChat(t, errSrv, `{"model":"nonexistent-model","messages":[{"role":"user","content":"hi"}]}`, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("未知模型应返回 400，实际 %d", rec.Code)
	}
	if rec := postChat(t, errSrv, `{"model":"`+modelsFirstID(t)+`","stream":true,"messages":[{"role":"user","content":"hi"}]}`, nil); rec.Code < 400 && !strings.Contains(rec.Body.String(), "error") {
		t.Fatalf("流式上游失败应返回错误，实际 %d: %s", rec.Code, rec.Body.String())
	}
}
