// wire.go 汇总三个兼容面共用的线上常量（SSE 头、事件分帧、错误文案、ID 前缀）。
//
// 为什么单独成文件：chat / responses / anthropic 三个适配器写的是同一条 SSE 线，
// header 名、事件分帧与错误前缀必须"一处定义、三面一致"；散在各文件里改一处忘一处，
// 客户端就会看到某个面少了 `X-Accel-Buffering` 而被反代攒成一整段输出。
//
// 只放跨函数复用的值：一次性出现的文案留在调用点，避免把常量表变成第二份代码。

package api

const (
	// headerContentType 是响应内容类型头；三个流式端点共用。
	headerContentType = "Content-Type"
	// contentTypeSSE 是 SSE 的 Content-Type，必须带 charset，部分客户端按字面值匹配。
	contentTypeSSE = "text/event-stream; charset=utf-8"
	// headerCacheControl 是缓存控制头；SSE 响应不能被任何中间层缓存。
	headerCacheControl = "Cache-Control"
	// cacheControlNoCache 是 SSE 响应的缓存策略。
	cacheControlNoCache = "no-cache"
	// headerAccelBuffering 是 nginx 系反代的缓冲开关头。
	headerAccelBuffering = "X-Accel-Buffering"
	// accelBufferingDisabled 关闭反代缓冲，否则流式会被攒成一次性输出。
	accelBufferingDisabled = "no"
	// headerConnection 是连接控制头；长连接需要显式声明 keep-alive。
	headerConnection = "Connection"
	// connectionKeepAlive 是长连接声明值。
	connectionKeepAlive = "keep-alive"
)

const (
	// sseDataLinePrefix 是 SSE data 行前缀（解析上游时不含冒号后的空格）。
	sseDataLinePrefix = "data:"
	// sseDataPrefix 是写出 SSE data 行时的前缀（含冒号后的空格）。
	sseDataPrefix = "data: "
	// sseEventPrefix 是带事件名的 SSE 行前缀。
	sseEventPrefix = "event: "
	// sseFrameSuffix 是一条 SSE 事件的结束标记（空行）。
	sseFrameSuffix = "\n\n"
	// sseDoneMarker 是上游流的终止标记，不当作一条 JSON 事件解析。
	sseDoneMarker = "[DONE]"
	// sseDoneFrame 是写给客户端的终止帧。
	sseDoneFrame = "data: [DONE]\n\n"
)

const (
	// responseIDPrefix 是 Responses 面 response id 的前缀。
	responseIDPrefix = "resp_"
	// messageIDPrefix 是 message 条目 id 的前缀（Responses 与 Anthropic 共用形状）。
	messageIDPrefix = "msg_"
	// functionCallIDPrefix 是 Responses 面 function_call 条目 id 的前缀。
	functionCallIDPrefix = "fc_"
	// reasoningIDPrefix 是 Responses 面 reasoning 条目 id 的前缀。
	reasoningIDPrefix = "rs_"
	// chatCompletionIDPrefix 是 chat 面 completion id 的前缀（N-07：本网关自生成）。
	chatCompletionIDPrefix = "chatcmpl-"
)

const (
	// maxUpstreamResponseBytes 是非流式上游响应体的读取上限。
	//
	// 8 MiB：与入站请求上限同量级，正常 completion（含思维链/工具参数）远小于它；
	// 不设限等于把内存交给上游决定。
	maxUpstreamResponseBytes = 8 << 20
	// upstreamReadFailedPrefix 是"读取上游响应失败"的统一文案前缀。
	upstreamReadFailedPrefix = "读取上游响应失败："
	// upstreamInvalidJSONMessage 是上游响应无法解析时的统一文案。
	upstreamInvalidJSONMessage = "上游响应不是合法 JSON"
)

// 以下常量是三个兼容面共用的 JSON 字段名。
//
// 为什么连 "type"/"id" 这种短键也提出来：这些键是**对外协议**的一部分，
// 客户端按字面值解析；只要有一处手滑改成 "Type"，该面的响应就会静默缺字段。
// 常量名统一加 field 前缀，避免与局部变量（model、status 等）重名。
const (
	// fieldType 是条目/事件的类型键。
	fieldType = "type"
	// fieldID 是对象标识键。
	fieldID = "id"
	// fieldRole 是消息角色键。
	fieldRole = "role"
	// fieldContent 是消息内容键。
	fieldContent = "content"
	// fieldModel 是模型名键。
	fieldModel = "model"
	// fieldMessages 是 chat 消息数组键。
	fieldMessages = "messages"
	// fieldStream 是流式开关键。
	fieldStream = "stream"
	// fieldText 是文本键。
	fieldText = "text"
	// fieldStatus 是状态键。
	fieldStatus = "status"
	// fieldObject 是对象类型键。
	fieldObject = "object"
	// fieldCreated 是 Unix 秒创建时间键（chat 面）。
	fieldCreated = "created"
	// fieldCreatedAt 是创建时间键（Responses 面）。
	fieldCreatedAt = "created_at"
	// fieldChoices 是候选数组键。
	fieldChoices = "choices"
	// fieldUsage 是用量键。
	fieldUsage = "usage"
	// fieldDelta 是增量键。
	fieldDelta = "delta"
	// fieldError 是错误对象键。
	fieldError = "error"
	// fieldMessage 是消息对象键。
	fieldMessage = "message"
	// fieldToolCalls 是工具调用数组键。
	fieldToolCalls = "tool_calls"
	// fieldFunction 是 function 定义/调用键。
	fieldFunction = "function"
	// fieldName 是函数名/工具名键。
	fieldName = "name"
	// fieldArguments 是工具参数 JSON 文本键。
	fieldArguments = "arguments"
	// fieldIndex 是候选/工具下标键。
	fieldIndex = "index"
	// fieldFinishReason 是结束原因键。
	fieldFinishReason = "finish_reason"
	// fieldOutput 是 Responses 输出数组键。
	fieldOutput = "output"
	// fieldOutputText 是 Responses 便捷正文键。
	fieldOutputText = "output_text"
	// fieldStopReason 是 Anthropic 结束原因键。
	fieldStopReason = "stop_reason"
	// fieldPreviousResponseID 是链式追问的父亲 id 键。
	fieldPreviousResponseID = "previous_response_id"
	// fieldStore 是留档开关键。
	fieldStore = "store"
	// fieldTools 是工具定义数组键。
	fieldTools = "tools"
	// fieldToolChoice 是工具选择策略键。
	fieldToolChoice = "tool_choice"
	// fieldTemperature 是采样温度键。
	fieldTemperature = "temperature"
	// fieldTopP 是 nucleus 采样键。
	fieldTopP = "top_p"
	// fieldMaxTokens 是输出上限键。
	fieldMaxTokens = "max_tokens"
	// fieldParallelToolCalls 是并行工具调用键。
	fieldParallelToolCalls = "parallel_tool_calls"
	// fieldMetadata 是附加元数据键。
	fieldMetadata = "metadata"
	// fieldInput 是 Responses 输入键。
	fieldInput = "input"
	// fieldInstructions 是 Responses 顶层系统提示键。
	fieldInstructions = "instructions"
	// fieldData 是列表数据键。
	fieldData = "data"
	// fieldCallID 是工具调用 id 键。
	fieldCallID = "call_id"
	// fieldParameters 是工具 JSON Schema 键。
	fieldParameters = "parameters"
	// fieldDescription 是工具说明键。
	fieldDescription = "description"
	// fieldOutputIndex 是事件里条目在 output 数组中的下标键。
	fieldOutputIndex = "output_index"
	// fieldContentIndex 是事件里内容块在条目中的下标键。
	fieldContentIndex = "content_index"
	// fieldItemID 是事件里条目 id 键。
	fieldItemID = "item_id"
	// fieldItem 是事件里条目对象键。
	fieldItem = "item"
	// fieldResponse 是事件里完整 response 对象键。
	fieldResponse = "response"
	// fieldStopSequence 是停止串键（本网关恒为 null）。
	fieldStopSequence = "stop_sequence"
	// fieldToolCallID 是 role:"tool" 消息对应的调用 id 键。
	fieldToolCallID = "tool_call_id"
	// fieldImageURL 是多模态图片地址键。
	fieldImageURL = "image_url"
	// fieldURL 是图片地址内层键。
	fieldURL = "url"
	// fieldThinking 是 Anthropic thinking 块文本键。
	fieldThinking = "thinking"
	// fieldSignature 是 Anthropic thinking 块签名键。
	fieldSignature = "signature"
	// fieldReason 是 incomplete_details 的原因键。
	fieldReason = "reason"
)

// roleSystem 是系统消息的 role 取值。
const roleSystem = "system"
