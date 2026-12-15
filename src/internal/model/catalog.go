// catalog.go 维护模型目录与别名：解析客户端请求里的 model、给 /v1/models 提供数据、
// 把上游目录与本机别名持久化到留档库。
//
// 设计要点（§7）：
//   - **解析顺序**：别名（大小写不敏感）→ 目录内的 canonical ID → 原样透传?
//     不，未知模型必须报错（`unknown model`），否则会把拼写错误变成上游 404/400，
//     客户端看到的错误信息与真实原因对不上。
//   - **兜底**：目录为空时使用编译期内置列表，保证 `/v1/models` 始终可用。
//   - **并发**：全部状态都在 mu 之下；Resolve/List 是热路径（每请求一次），
//     因此只做 map 查找，不做 IO。
//   - **持久化失败不致命**：写库失败只 Warn，内存目录仍然生效——
//     重启后最多丢一次同步结果，不该让正在服务的请求失败。

package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"codefree2api/internal/store"
)

// ErrUnknownModel 表示请求了目录中不存在的模型（API 层按协议族映射 400/404）。
var ErrUnknownModel = errors.New("unknown model")

// defaultOwnedBy 是目录条目的默认归属方。
//
// 上游条目可能省略 owned_by；展示层与持久化回读都依赖这个值保持稳定，
// 因此不允许在 Sync 与 ParseModel 里各写一份字面量。
const defaultOwnedBy = "codefree"

// Logger 是 model 需要的最小日志能力（与 api/store 同形，避免跨包耦合）。
type Logger interface {
	// Debug 输出调试记录。
	Debug(msg string, kv ...any)
	// Info 输出常规记录。
	Info(msg string, kv ...any)
	// Warn 输出警告。
	Warn(msg string, kv ...any)
	// Error 输出错误。
	Error(msg string, kv ...any)
}

// Capabilities 是模型能力（决定前端是否显示图片/推理/工具标记）。
type Capabilities struct {
	// Image 表示支持图片输入。
	Image bool
	// Reasoning 表示支持推理内容（reasoning_content）。
	Reasoning bool
	// Tools 表示支持函数调用。
	Tools bool
}

// Model 是目录中的一个模型。
type Model struct {
	// ID 是 canonical 模型 ID（上游原样，含 -TokenPlan 之类后缀）。
	ID string
	// DisplayName 是展示名；上游未给时等于 ID。
	DisplayName string
	// ContextWindow 是总上下文窗口；未知为 0。
	ContextWindow int
	// MaxInputTokens 是输入上限；未知为 0。
	MaxInputTokens int
	// MaxOutputTokens 是输出上限；未知为 0。
	MaxOutputTokens int
	// OwnedBy 是归属方，上游固定为 "codefree"。
	OwnedBy string
	// Capabilities 是能力标记。
	Capabilities Capabilities
	// Raw 是上游原始条目 JSON，`/v1/models` 透传扩展字段时使用。
	Raw json.RawMessage
}

// Catalog 是目录 + 别名的并发安全视图。
type Catalog struct {
	mu      sync.RWMutex
	models  map[string]Model // key: normalizeKey(ID)
	aliases map[string]string
	log     Logger
	store   Persistence
	// usingBuiltin 标记目录是否来自内置兜底（控制台据此提示"未同步"）。
	// 只在 load/Sync 中于写锁内修改，读取走 UsingBuiltin()。
	usingBuiltin bool
	// lastSyncedAt 记录最近一次成功同步上游目录的时间；零值表示尚未同步。
	lastSyncedAt time.Time
}

// Persistence 是目录需要的持久化能力，由 *store.Store 实现。
//
// 直接复用 store 的记录类型而不是另立一套：设计 §7 的签名本来就是
// `NewCatalog(log, store *store.Store)`，多一层同形结构只会带来无谓的转换。
// 接口的存在是为了测试可以注入假实现（以及将来换后端），不是为了解耦类型。
type Persistence interface {
	// SupportedModels 读取已保存的目录条目（JSON 原样）。
	SupportedModels() ([]store.ModelSpec, error)
	// SetSupportedModels 全量替换目录。
	SetSupportedModels(specs []store.ModelSpec) error
	// Aliases 读取全部别名。
	Aliases() ([]store.Alias, error)
	// SetAlias 写入一条别名。
	SetAlias(alias, target string) error
	// DeleteAlias 删除一条别名，返回是否存在。
	DeleteAlias(alias string) (bool, error)
}

// NewCatalog 加载持久化目录与别名；库为空或读取失败时回落到内置列表。
func NewCatalog(log Logger, p Persistence) *Catalog {
	c := &Catalog{
		models:  map[string]Model{},
		aliases: map[string]string{},
		log:     log,
		store:   p,
	}
	c.load()
	return c
}

// load 从持久化恢复；任何错误都只告警（目录必须有可用内容才能对外服务）。
func (c *Catalog) load() {
	if c.store == nil {
		c.loadBuiltin()
		return
	}
	c.loadStoredModels()
	c.loadStoredAliases()
	if len(c.models) == 0 {
		c.loadBuiltin()
	}
}

// loadStoredModels 把持久化的目录条目读进内存；单条坏数据只跳过并告警。
func (c *Catalog) loadStoredModels() {
	recs, err := c.store.SupportedModels()
	if err != nil {
		c.warn("读取模型目录失败，使用内置列表", "err", err)
		return
	}
	var lastSynced time.Time
	for _, rec := range recs {
		c.loadModelRecord(rec)
		if rec.UpdatedAt.After(lastSynced) {
			lastSynced = rec.UpdatedAt
		}
	}
	// 目录写入时间是持久化事实：重启后控制台不能把"从库里恢复的目录"说成从未同步。
	// 旧库若没有可用时间（UpdatedAt 为零），保持零值，避免编造同步时间。
	if !lastSynced.IsZero() {
		c.lastSyncedAt = lastSynced
	}
}

// loadModelRecord 解析并登记一条持久化条目。
//
// 记录里的 ID 是兜底：老数据 JSON 可能缺 id，但数据库列里有；缺了就让条目
// 无法被 Resolve，等于白存。单条解析失败只跳过，不拖垮整个目录。
func (c *Catalog) loadModelRecord(rec store.ModelSpec) {
	m, err := ParseModel([]byte(rec.JSON))
	if err != nil {
		c.warn("跳过无法解析的目录条目", "id", rec.ID, "err", err)
		return
	}
	if m.ID == "" {
		m.ID = rec.ID
	}
	c.models[normalizeKey(m.ID)] = m
}

// loadStoredAliases 把持久化别名读进内存；读取失败只告警，别名可稍后重建。
func (c *Catalog) loadStoredAliases() {
	aliases, err := c.store.Aliases()
	if err != nil {
		c.warn("读取模型别名失败", "err", err)
		return
	}
	for _, a := range aliases {
		c.aliases[normalizeKey(a.Alias)] = a.Target
	}
}

// loadBuiltin 用编译期内置列表填充空目录，并标记"当前是兜底目录"。
func (c *Catalog) loadBuiltin() {
	for _, m := range builtinModels() {
		c.models[normalizeKey(m.ID)] = m
	}
	c.usingBuiltin = true
}

// List 返回按 ID 升序排列的目录副本。
func (c *Catalog) List() []Model {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Model, 0, len(c.models))
	for _, m := range c.models {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Len 返回目录条目数。
func (c *Catalog) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.models)
}

// UsingBuiltin 报告目录是否仍是内置兜底（未成功同步过）。
func (c *Catalog) UsingBuiltin() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.usingBuiltin
}

// Resolve 把客户端给的 model 解析成 canonical 模型。
//
// 先查别名（大小写不敏感），再查目录；两者都不中返回 ErrUnknownModel。
func (c *Catalog) Resolve(name string) (Model, error) {
	key := normalizeKey(name)
	if key == "" {
		return Model{}, fmt.Errorf("%w：模型名不能为空", ErrUnknownModel)
	}
	c.mu.RLock()
	defer c.mu.RUnlock()

	if target, ok := c.aliases[key]; ok {
		if m, ok := c.models[normalizeKey(target)]; ok {
			return m, nil
		}
		// 别名指向的模型已被下架：报错比"透传给上游再 404"更早、更清楚。
		return Model{}, fmt.Errorf("%w：别名 %s 指向的 %s 不在目录中", ErrUnknownModel, name, target)
	}
	if m, ok := c.models[key]; ok {
		return m, nil
	}
	return Model{}, fmt.Errorf("%w：%s", ErrUnknownModel, name)
}

// Aliases 返回别名副本（key 为小写）。
func (c *Catalog) Aliases() map[string]string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[string]string, len(c.aliases))
	for k, v := range c.aliases {
		out[k] = v
	}
	return out
}

// SetAlias 写入别名（先落库，成功后再改内存，保证两边一致）。
func (c *Catalog) SetAlias(alias, target string) error {
	key := normalizeKey(alias)
	if key == "" {
		return errors.New("别名不能为空")
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return errors.New("别名目标模型不能为空")
	}
	// 目标必须是目录内的模型，否则别名一写就是死链。
	if _, err := c.Resolve(target); err != nil {
		return err
	}
	if c.store != nil {
		if err := c.store.SetAlias(key, target); err != nil {
			return err
		}
	}
	c.mu.Lock()
	c.aliases[key] = target
	c.mu.Unlock()
	return nil
}

// DeleteAlias 删除别名；返回是否真的存在。
func (c *Catalog) DeleteAlias(alias string) (bool, error) {
	key := normalizeKey(alias)
	if key == "" {
		return false, errors.New("别名不能为空")
	}
	c.mu.RLock()
	_, exists := c.aliases[key]
	c.mu.RUnlock()
	if !exists {
		return false, nil
	}
	if c.store != nil {
		if _, err := c.store.DeleteAlias(key); err != nil {
			return false, err
		}
	}
	c.mu.Lock()
	delete(c.aliases, key)
	c.mu.Unlock()
	return true, nil
}

// Sync 用上游目录全量替换本地目录，并持久化。
//
// 空列表不替换：上游偶发返回空 data 时保留旧目录，避免把客户端打成"无模型可用"。
func (c *Catalog) Sync(ctx context.Context, models []Model) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if len(models) == 0 {
		return 0, errors.New("上游目录为空，已保留现有目录")
	}

	next, records := buildCatalog(models)
	if len(next) == 0 {
		return 0, errors.New("上游目录没有有效模型，已保留现有目录")
	}

	added := c.countAdded(next)
	c.persistCatalog(records)
	c.mu.Lock()
	c.models = next
	c.usingBuiltin = false
	c.lastSyncedAt = time.Now()
	c.mu.Unlock()
	return added, nil
}

// LastSyncedAt 返回最近一次成功同步上游模型目录的时间；尚未同步过则返回零值。
func (c *Catalog) LastSyncedAt() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.lastSyncedAt
}

// buildCatalog 归一化上游条目，生成内存目录与待持久化的记录。
//
// 记录里的 Raw 优先用上游原始 JSON；调用方只给结构化字段时才按上游字段名重新
// 序列化。两条路径都必须让 ParseModel 能原样读回，否则重开库就丢上下文窗口。
func buildCatalog(models []Model) (map[string]Model, []store.ModelSpec) {
	next := make(map[string]Model, len(models))
	records := make([]store.ModelSpec, 0, len(models))
	for _, m := range models {
		m = normalizeModel(m)
		if m.ID == "" {
			continue
		}
		next[normalizeKey(m.ID)] = m
		raw := m.Raw
		if len(raw) == 0 {
			// 调用方只给了结构化字段时，按**上游字段名**序列化一份。
			// 不能用 json.Marshal(m)：那会写出 Go 字段名（ContextWindow…），
			// ParseModel 读不回来，重开库就丢上下文窗口（本用例抓到过一次）。
			raw = marshalModel(m)
		}
		records = append(records, store.ModelSpec{ID: m.ID, JSON: string(raw)})
	}
	return next, records
}

// normalizeModel 补齐条目的展示名与归属方，并去掉 ID 两侧空白。
//
// 空 ID 的条目由调用方过滤；这里只负责"有 ID 时其余字段可用"。
func normalizeModel(m Model) Model {
	m.ID = strings.TrimSpace(m.ID)
	if m.DisplayName == "" {
		m.DisplayName = m.ID
	}
	if m.OwnedBy == "" {
		m.OwnedBy = defaultOwnedBy
	}
	return m
}

// countAdded 统计本次同步相对旧目录新增的模型数（下架的不计入）。
func (c *Catalog) countAdded(next map[string]Model) int {
	added := 0
	c.mu.RLock()
	defer c.mu.RUnlock()
	for k := range next {
		if _, ok := c.models[k]; !ok {
			added++
		}
	}
	return added
}

// persistCatalog 落库；失败只告警，不回滚内存。
//
// 写库失败不该让正在服务的请求失败：本次会话用新目录，重启后回到旧目录，
// 最多丢一次同步结果（§7）。
func (c *Catalog) persistCatalog(records []store.ModelSpec) {
	if c.store == nil {
		return
	}
	if err := c.store.SetSupportedModels(records); err != nil {
		c.warn("模型目录落库失败", "err", err)
	}
}

// wireModel 是目录条目的序列化形态，字段名与上游一致（供 ParseModel 回读）。
type wireModel struct {
	ID              string `json:"id"`
	DisplayName     string `json:"display_name"`
	ContextWindow   int    `json:"context_window"`
	MaxInputTokens  int    `json:"max_input_tokens"`
	MaxOutputTokens int    `json:"max_output_tokens"`
	OwnedBy         string `json:"owned_by"`
	Capabilities    struct {
		Image     bool `json:"image"`
		Reasoning bool `json:"reasoning"`
		Tools     bool `json:"tools"`
	} `json:"capabilities"`
}

// marshalModel 把结构化模型编成上游字段名形态，确保 ParseModel 能原样读回。
func marshalModel(m Model) json.RawMessage {
	var w wireModel
	w.ID = m.ID
	w.DisplayName = m.DisplayName
	w.ContextWindow = m.ContextWindow
	w.MaxInputTokens = m.MaxInputTokens
	w.MaxOutputTokens = m.MaxOutputTokens
	w.OwnedBy = m.OwnedBy
	w.Capabilities.Image = m.Capabilities.Image
	w.Capabilities.Reasoning = m.Capabilities.Reasoning
	w.Capabilities.Tools = m.Capabilities.Tools
	b, err := json.Marshal(w)
	if err != nil {
		// 纯结构体编码不会失败；兜底成最小可用 JSON，避免同步整体失败。
		return json.RawMessage(`{"id":"` + w.ID + `"}`)
	}
	return b
}

// ParseModel 解析单个目录条目（兼容 camelCase/snake_case 两套字段名）。
func ParseModel(raw []byte) (Model, error) {
	var payload struct {
		ID             string `json:"id"`
		ModelID        string `json:"model_id"`
		Name           string `json:"name"`
		DisplayName    string `json:"display_name"`
		OwnedBy        string `json:"owned_by"`
		ContextWindow  int    `json:"context_window"`
		MaxInputTokens int    `json:"max_input_tokens"`
		MaxOutput      int    `json:"max_output_tokens"`
		Capabilities   struct {
			Image     bool `json:"image"`
			Reasoning bool `json:"reasoning"`
			Tools     bool `json:"tools"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return Model{}, fmt.Errorf("目录条目不是合法 JSON：%w", err)
	}
	id := firstNonEmpty(payload.ID, payload.ModelID, payload.Name)
	if id == "" {
		return Model{}, errors.New("目录条目缺少 id")
	}
	m := Model{
		ID: id,
		// name 在上游既可能是"展示名"也可能是"ID"（TeleXing 条目里 id 缺失、model_id 是 ID、
		// name 是展示名），因此 ID 优先取 id/model_id，展示名再退回 name。
		DisplayName:     firstNonEmpty(payload.DisplayName, payload.Name, id),
		ContextWindow:   payload.ContextWindow,
		MaxInputTokens:  payload.MaxInputTokens,
		MaxOutputTokens: payload.MaxOutput,
		OwnedBy:         firstNonEmpty(payload.OwnedBy, defaultOwnedBy),
		Capabilities: Capabilities{
			Image:     payload.Capabilities.Image,
			Reasoning: payload.Capabilities.Reasoning,
			Tools:     payload.Capabilities.Tools,
		},
		Raw: append(json.RawMessage(nil), raw...),
	}
	return m, nil
}

// ParseCatalog 解析上游目录响应：既支持 {"data":[...]}，也支持裸数组。
func ParseCatalog(raw []byte) ([]Model, error) {
	var envelope struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err == nil && len(envelope.Data) > 0 {
		return parseEntries(envelope.Data)
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("目录响应既不是 {\"data\":[…]} 也不是数组：%w", err)
	}
	return parseEntries(list)
}

// parseEntries 逐条解析并跳过坏条目（一条坏数据不该让整个目录同步失败）。
func parseEntries(entries []json.RawMessage) ([]Model, error) {
	out := make([]Model, 0, len(entries))
	var bad int
	for _, e := range entries {
		m, err := ParseModel(e)
		if err != nil {
			bad++
			continue
		}
		out = append(out, m)
	}
	if len(out) == 0 {
		if bad > 0 {
			return nil, fmt.Errorf("目录中 %d 条条目均无法解析", bad)
		}
		return nil, errors.New("目录为空")
	}
	return out, nil
}

// normalizeKey 统一比较键：去空格 + 小写。
func normalizeKey(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// firstNonEmpty 返回第一个非空字符串。
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// warn 在无 logger 时静默（测试常传 nil）。
func (c *Catalog) warn(msg string, kv ...any) {
	if c.log != nil {
		c.log.Warn(msg, kv...)
	}
}
