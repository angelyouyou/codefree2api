// builtin.go 是模型目录的编译期内置兜底列表。
//
// 为什么需要兜底：`/v1/models` 是客户端启动时的第一个调用（Claude Code / Codex 都会先探测
// 能力），如果此时网络不通或未授权就返回空列表，客户端会直接判定"网关不可用"并退出。
// 因此目录拉取失败时必须仍能给出一个可用列表（§7 "兜底"）。
//
// **数据来源**：`docs/analysis/reverse-engineering-report.md` 里对上游 v1.3 目录的 live 实测，
// canonical ID 原样保留（含 `-TokenPlan` 后缀）。窗口/上限类数值在上游未探明时保持 0，
// 由前端显示 "—"、由客户端使用自身默认值——**不编造数字**，因为错误的 context_window
// 会让客户端提前截断上下文，比没有更糟。

package model

// builtin 是兜底目录；顺序无意义（List 会排序）。
var builtin = []Model{
	{
		ID:           "GLM-5.3-TokenPlan",
		OwnedBy:      defaultOwnedBy,
		Capabilities: Capabilities{Tools: true, Reasoning: true, Image: false},
	},
	{
		ID:           "DeepSeek-V4.1-Flash-1017-TokenPlan",
		OwnedBy:      defaultOwnedBy,
		Capabilities: Capabilities{Tools: true, Reasoning: true, Image: false},
	},
	{
		ID:           "Qwen3.8-27B-TokenPlan",
		OwnedBy:      defaultOwnedBy,
		Capabilities: Capabilities{Tools: true, Reasoning: false, Image: true},
	},
	{
		ID:           "TeleXing4.0-29B-A4B",
		OwnedBy:      defaultOwnedBy,
		Capabilities: Capabilities{Tools: true, Reasoning: false, Image: false},
	},
}

// builtinModels 返回兜底列表的副本（调用方改不动共享状态）。
func builtinModels() []Model {
	out := make([]Model, len(builtin))
	copy(out, builtin)
	return out
}
