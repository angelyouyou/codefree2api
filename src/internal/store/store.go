// store.go 提供留档库：Responses 留档与链式追问、请求摘要、用量聚合、过期清理。
//
// 为什么是 SQLite + modernc（纯 Go）：原版在 Windows 上就用 SQLite 留档，
// 字段语义要与之一致（§10）；而 macOS 上要求 CGO_ENABLED=0 单文件分发，
// 因此选 `modernc.org/sqlite`（翻译版 SQLite，无 C 依赖，ADR-0003）。
//
// 并发模型：WAL 模式 + `busy_timeout`。读不阻塞写、写之间靠 busy_timeout 排队，
// 对"本机 ≤8 并发请求"这种负载足够；不引入连接池调优，也不做应用层写锁。
//
// 错误处理原则（UC-OPS-02）：库文件损坏/不可写时**返回可操作的中文错误**，
// 明确告诉用户"改名后重启会重建"，绝不 panic、不进入重启循环。

package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // 纯 Go SQLite 驱动，注册 "sqlite" 方言
)

// 分页与清理的默认参数。
const (
	// DefaultPageSize 是分页默认条数（UC-STO-01 用 50 一页）。
	DefaultPageSize = 50
	// MaxPageSize 是单页上限，防止一次导出把库读爆。
	MaxPageSize = 200
	// busyTimeout 是写锁等待上限：并发写宁可等 5s，也不要立刻返回 SQLITE_BUSY。
	busyTimeout = 5 * time.Second
	// maxOpenConns 限制连接数：本机网关不需要更多，太多反而增加锁竞争。
	maxOpenConns = 4
)

// ErrCorrupt 表示库文件存在但不是可用的 SQLite 库（或结构损坏）。
var ErrCorrupt = errors.New("留档库文件损坏或不是 SQLite 数据库")

// Logger 是 store 需要的最小日志能力（与 api.Logger 同形，避免跨包耦合）。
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

// StoredResponse 是一条 Responses API 留档。
type StoredResponse struct {
	// ID 是上游/网关生成的 response id，也是链式追问的引用键。
	ID string
	// CreatedAt 是创建时间（库内以 Unix 毫秒存储）。
	CreatedAt time.Time
	// Model 是规范化后的模型名。
	Model string
	// RequestJSON 是原始请求体（已脱敏后的副本）。
	RequestJSON string
	// ResponseJSON 是完整响应体。
	ResponseJSON string
	// PreviousResponseID 指向父 response；空串表示链首。
	PreviousResponseID string
}

// RequestRecord 是一条上游请求摘要（不含提示词与响应正文）。
type RequestRecord struct {
	// ID 是请求 ID（与日志的 request_id 一致，便于对账）。
	ID string
	// TS 是请求发生时间。
	TS time.Time
	// API 是协议族：chat / responses / anthropic。
	API string
	// Model 是客户端请求的模型名。
	Model string
	// Status 是返回给客户端的状态码。
	Status int
	// LatencyMS 是端到端耗时（毫秒）。
	LatencyMS int64
	// PromptTokens 是上游报告的输入 token 数。
	PromptTokens int
	// CompletionTokens 是上游报告的输出 token 数。
	CompletionTokens int
	// Error 是失败摘要（成功时为空）。
	Error string
}

// ModelUsage 是按模型聚合的用量。
type ModelUsage struct {
	// Model 是模型名。
	Model string
	// Requests 是请求次数。
	Requests int
	// PromptTokens 是累计输入 token。
	PromptTokens int
	// CompletionTokens 是累计输出 token。
	CompletionTokens int
}

// Store 是留档库句柄，并发安全（底层 *sql.DB 即是）。
type Store struct {
	db   *sql.DB
	log  Logger
	path string
	// now 是可注入时钟，测试用它制造"过期数据"。
	now func() time.Time
	// legacyDB 非空表示"发现的原版留档库"，本连接实际用的是 -v2.db。
	legacyDB string
}

// LegacyDBPath 返回被保留未动的原版留档库路径；没有发现时为空。
//
// 存在的意义：冒烟与排障需要把"原库被原样保留、当前用的是哪个文件"讲清楚，
// 而不是让用户对着两个 .db 猜。
func (s *Store) LegacyDBPath() string { return s.legacyDB }

// Open 打开（必要时创建）留档库并应用迁移。
//
// path 为空、目录不可写、文件被占用或内容损坏时都返回带修复指引的错误。
func Open(path string, log Logger) (*Store, error) {
	return openWithClock(path, log, time.Now)
}

// openWithClock 是 Open 的可注入时钟版本（测试专用）。
func openWithClock(path string, log Logger, now func() time.Time) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("留档库路径不能为空")
	}
	if now == nil {
		now = time.Now
	}
	// 先建目录：用户把 sqlite_path 指到新目录时不该因为"目录不存在"而失败。
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("无法创建留档库目录 %s：%w；请检查路径权限", dir, err)
		}
	}

	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, fmt.Errorf("无法打开留档库 %s：%w", path, err)
	}
	db.SetMaxOpenConns(maxOpenConns)
	db.SetMaxIdleConns(maxOpenConns)
	db.SetConnMaxLifetime(time.Hour)

	s := &Store{db: db, log: log, now: now, path: path}
	// Ping 只能证明"能建立连接"，不能证明"是数据库文件"——损坏的文件要等第一条 SQL
	// 才会报 "file is not a database"，所以这里显式查一次 sqlite_master。
	if err := s.verify(path); err != nil {
		_ = db.Close()
		return nil, err
	}

	// 原版留档库的结构与本程序不同（responses 用 response_id 主键、没有请求摘要表），
	// 直接迁移会报 "no such column: id" 并让整个网关起不来。遇到这种库时**不动它**，
	// 改用同目录的 <名字>-v2.db 继续，用户回退旧版仍能读到原数据。
	if legacy, lerr := s.isLegacySchema(); lerr == nil && legacy {
		_ = db.Close()
		alt := legacySafePath(path)
		if log != nil {
			// 只记文件名，不记绝对路径。理由有两条：① 日志文件就在数据目录里，会跟着
			// 目录一起被搬到新机器，绝对路径会把旧机器的绑定带过去（跨机器迁移检查
			// 正是按"数据目录里不该出现旧绝对路径"判定的）；② 绝对路径里带用户名，
			// 贴进 issue 就泄露了。文件名足够定位，目录由 -data-dir 决定。
			log.Warn("检测到原版留档库，结构与本程序不同；已保留原文件不动，改用新库",
				"legacy", filepath.Base(path), "using", filepath.Base(alt))
		}
		db, err = sql.Open("sqlite", dsn(alt))
		if err != nil {
			return nil, fmt.Errorf("无法打开留档库 %s：%w", alt, err)
		}
		db.SetMaxOpenConns(maxOpenConns)
		db.SetMaxIdleConns(maxOpenConns)
		db.SetConnMaxLifetime(time.Hour)
		s = &Store{db: db, log: log, now: now, path: alt, legacyDB: path}
		if err := s.verify(alt); err != nil {
			_ = db.Close()
			return nil, err
		}
		path = alt
	}

	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if log != nil {
		// 同上：日志里只留文件名，不留绝对路径（跨机器搬目录时旧路径会被一起拷走）。
		log.Info("留档库已就绪", "file", filepath.Base(path), "schema_version", currentSchemaVersion)
	}
	return s, nil
}

// isLegacySchema 判断"这个库是原版建的"，而不是本程序的迁移序列建的。
//
// 判据：没有 schema_migrations 表，但 responses 表存在且用的是原版的 response_id 主键。
// 只读判断、不做任何写入——迁移失败一次就可能让用户的库半新半旧，代价太大。
func (s *Store) isLegacySchema() (bool, error) {
	var hasMigrations, hasResponses int
	if err := s.db.QueryRow(
		`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'`).Scan(&hasMigrations); err != nil {
		return false, err
	}
	if err := s.db.QueryRow(
		`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='responses'`).Scan(&hasResponses); err != nil {
		return false, err
	}
	if hasMigrations > 0 || hasResponses == 0 {
		return false, nil
	}
	rows, err := s.db.Query(`PRAGMA table_info(responses)`)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			cid       int
			name, typ string
			notNull   int
			dflt      any
			pk        int
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == "response_id" {
			return true, nil
		}
	}
	return false, rows.Err()
}

// legacySafePath 给出与原版库并存的替代文件名：同目录、同扩展名、加 -v2。
func legacySafePath(path string) string {
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	if ext == "" {
		return filepath.Join(dir, base+"-v2.db")
	}
	return filepath.Join(dir, strings.TrimSuffix(base, ext)+"-v2"+ext)
}

// verify 通过一次真实查询确认文件是可读的 SQLite 库。
//
// path 只用于把"该改哪个文件"写进错误信息——修复指引必须能直接照做，
// 而不是让用户猜库文件名。
func (s *Store) verify(path string) error {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master`).Scan(&n)
	if err == nil {
		return nil
	}
	if isCorrupt(err) {
		backup := filepath.Base(path) + ".bak"
		return fmt.Errorf("%w：%v；可将其改名为 %s 后重启，网关会重建空库（历史留档会丢失）", ErrCorrupt, err, backup)
	}
	return fmt.Errorf("留档库不可用：%w", err)
}

// isCorrupt 识别"文件不是数据库/已损坏"这一类错误。
//
// modernc 驱动把 SQLite 的英文消息原样带出，因此按关键字判断；
// 判断不出来时按普通错误处理（不影响启动判定的保守方向）。
func isCorrupt(err error) bool {
	msg := strings.ToLower(err.Error())
	for _, bad := range []string{"not a database", "malformed", "file is encrypted", "disk image is malformed"} {
		if strings.Contains(msg, bad) {
			return true
		}
	}
	return false
}

// dsn 拼出带 PRAGMA 的 DSN。
//
// 用 `url.URL` 而不是字符串拼接：Windows 路径含反斜杠与盘符冒号，
// 手拼容易生成驱动解析不了的 DSN（这是本项目双平台最容易踩的坑之一）。
func dsn(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	q := url.Values{}
	// WAL：读不阻塞写；NORMAL：WAL 下足够安全且快（掉电最多丢最后几条日志，不留档损坏）。
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "busy_timeout("+strconv.FormatInt(busyTimeout.Milliseconds(), 10)+")")
	// 外键必须显式打开：SQLite 默认关闭，否则 ON DELETE CASCADE 形同虚设（UC-STO-02）。
	q.Add("_pragma", "foreign_keys(1)")
	// 必须补上前导斜杠：Windows 的绝对路径是 "C:/…"，直接塞进 url.URL 会生成
	// "file://C:/…"，驱动会把 "C:" 当成 host 报 "invalid uri authority: C:"。
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: q.Encode()}
	return u.String()
}

// migrate 应用尚未执行的迁移，全过程在一个事务里完成。
func (s *Store) migrate() error {
	var hasTableCount int
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'`).Scan(&hasTableCount); err != nil {
		return fmt.Errorf("检查结构版本失败：%w", err)
	}
	hasTable := hasTableCount > 0
	current := 0
	if hasTable {
		if err := s.db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&current); err != nil {
			return fmt.Errorf("读取结构版本失败：%w", err)
		}
	}
	if current > currentSchemaVersion {
		return fmt.Errorf("留档库结构版本 %d 高于本程序支持的 %d；请升级程序或改用新的 sqlite_path", current, currentSchemaVersion)
	}
	if current == currentSchemaVersion {
		return nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("开始迁移事务失败：%w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if !hasTable {
		if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
			version    INTEGER PRIMARY KEY,
			applied_at INTEGER NOT NULL
		)`); err != nil {
			return fmt.Errorf("创建 schema_migrations 失败：%w", err)
		}
	}
	for v := current + 1; v <= currentSchemaVersion; v++ {
		if _, err := tx.Exec(migrations[v-1]); err != nil {
			return fmt.Errorf("应用结构版本 %d 失败：%w", v, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`,
			v, s.now().UnixMilli()); err != nil {
			return fmt.Errorf("记录结构版本 %d 失败：%w", v, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交迁移失败：%w", err)
	}
	if s.log != nil && current > 0 {
		s.log.Info("留档库结构已升级", "from", current, "to", currentSchemaVersion)
	}
	return nil
}

// Close 关闭库连接；重复调用安全。
func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

// Ping 用一次轻量查询确认库仍可用，供 /healthz 使用。
func (s *Store) Ping(ctx context.Context) error {
	if s.db == nil {
		return errors.New("留档库已关闭")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&n); err != nil {
		return fmt.Errorf("留档库不可用：%w", err)
	}
	return nil
}

// Put 写入或覆盖一条留档（同 id 幂等，便于重试）。
func (s *Store) Put(resp StoredResponse) error {
	if strings.TrimSpace(resp.ID) == "" {
		return errors.New("留档 id 不能为空")
	}
	created := resp.CreatedAt
	if created.IsZero() {
		created = s.now()
	}
	var prev any
	if strings.TrimSpace(resp.PreviousResponseID) != "" {
		prev = resp.PreviousResponseID
	}
	_, err := s.db.Exec(`INSERT INTO responses(id, created_at, model, request_json, response_json, previous_response_id)
		VALUES(?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			created_at=excluded.created_at,
			model=excluded.model,
			request_json=excluded.request_json,
			response_json=excluded.response_json,
			previous_response_id=excluded.previous_response_id`,
		resp.ID, created.UnixMilli(), resp.Model, resp.RequestJSON, resp.ResponseJSON, prev)
	if err != nil {
		return fmt.Errorf("写入留档失败：%w", err)
	}
	return nil
}

// Get 读取一条留档；不存在返回 (零值, false, nil)——"没有"不是错误。
func (s *Store) Get(id string) (StoredResponse, bool, error) {
	var (
		out      StoredResponse
		created  int64
		prev     sql.NullString
		model    sql.NullString
		reqJSON  sql.NullString
		respJSON sql.NullString
	)
	err := s.db.QueryRow(`SELECT id, created_at, model, request_json, response_json, previous_response_id
		FROM responses WHERE id = ?`, id).
		Scan(&out.ID, &created, &model, &reqJSON, &respJSON, &prev)
	if errors.Is(err, sql.ErrNoRows) {
		return StoredResponse{}, false, nil
	}
	if err != nil {
		return StoredResponse{}, false, fmt.Errorf("读取留档失败：%w", err)
	}
	out.CreatedAt = time.UnixMilli(created)
	out.Model = model.String
	out.RequestJSON = reqJSON.String
	out.ResponseJSON = respJSON.String
	out.PreviousResponseID = prev.String
	return out, true, nil
}

// Chain 回溯 id 的完整链（从链首到 id，含 id 本身）。
//
// 用途：Responses API 的 `previous_response_id` 需要把历史轮次按时间顺序拼给上游。
// 防环：库里若因人为改写出现 A→B→A，这里最多回溯 1024 层后放弃，避免死循环。
func (s *Store) Chain(id string) ([]StoredResponse, error) {
	const maxDepth = 1024
	var reversed []StoredResponse
	seen := map[string]bool{}
	cur := id
	for depth := 0; cur != "" && depth < maxDepth; depth++ {
		if seen[cur] {
			if s.log != nil {
				s.log.Warn("留档链出现环，已截断", "id", id, "repeat", cur)
			}
			break
		}
		seen[cur] = true
		resp, ok, err := s.Get(cur)
		if err != nil {
			return nil, err
		}
		if !ok {
			if depth == 0 {
				return nil, nil // 链首就不存在：调用方按"未找到"处理
			}
			break // 父记录已被清理：保留已取到的部分，链式上下文不强求完整
		}
		reversed = append(reversed, resp)
		cur = resp.PreviousResponseID
	}
	// 反转成"由老到新"。
	out := make([]StoredResponse, len(reversed))
	for i, r := range reversed {
		out[len(reversed)-1-i] = r
	}
	return out, nil
}

// Delete 删除一条留档；子记录由外键 ON DELETE CASCADE 一并删除（UC-STO-02）。
func (s *Store) Delete(id string) error {
	if _, err := s.db.Exec(`DELETE FROM responses WHERE id = ?`, id); err != nil {
		return fmt.Errorf("删除留档失败：%w", err)
	}
	return nil
}

// ListResponses 按时间倒序分页；cursor 为空表示第一页。
//
// 采用 keyset 分页（(created_at, id) 严格小于游标），而不是 OFFSET：
// 分页过程中有新留档写入时，OFFSET 会出现重复/漏项，keyset 不会（UC-STO-01）。
func (s *Store) ListResponses(limit int, cursor string) ([]StoredResponse, string, error) {
	if limit <= 0 {
		limit = DefaultPageSize
	}
	if limit > MaxPageSize {
		limit = MaxPageSize
	}
	type bound struct {
		created int64
		id      string
		ok      bool
	}
	var b bound
	if cursor != "" {
		decoded, err := decodeCursor(cursor)
		if err != nil {
			return nil, "", fmt.Errorf("分页游标无效：%w", err)
		}
		b = bound{created: decoded.created, id: decoded.id, ok: true}
	}

	query := `SELECT id, created_at, model, request_json, response_json, previous_response_id FROM responses`
	args := []any{}
	if b.ok {
		query += ` WHERE (created_at < ?) OR (created_at = ? AND id < ?)`
		args = append(args, b.created, b.created, b.id)
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit+1) // 多取一条用于判断"还有下一页"

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, "", fmt.Errorf("查询留档列表失败：%w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]StoredResponse, 0, limit)
	for rows.Next() {
		var (
			r        StoredResponse
			created  int64
			model    sql.NullString
			reqJSON  sql.NullString
			respJSON sql.NullString
			prev     sql.NullString
		)
		if err := rows.Scan(&r.ID, &created, &model, &reqJSON, &respJSON, &prev); err != nil {
			return nil, "", fmt.Errorf("扫描留档行失败：%w", err)
		}
		r.CreatedAt = time.UnixMilli(created)
		r.Model = model.String
		r.RequestJSON = reqJSON.String
		r.ResponseJSON = respJSON.String
		r.PreviousResponseID = prev.String
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("遍历留档行失败：%w", err)
	}

	next := ""
	if len(out) > limit {
		out = out[:limit]
		last := out[len(out)-1]
		next = encodeCursor(last.CreatedAt.UnixMilli(), last.ID)
	}
	return out, next, nil
}

// cursorPayload 是游标的明文结构；对客户端不透明（base64），但格式故意可读，便于排障。
type cursorPayload struct {
	created int64
	id      string
}

// encodeCursor 生成 "<UnixMilli>|<id>" 的 base64url 编码。
func encodeCursor(createdMS int64, id string) string {
	raw := strconv.FormatInt(createdMS, 10) + "|" + id
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// decodeCursor 解析游标，格式不符或 base64 损坏都返回错误（由调用方转成 400）。
func decodeCursor(c string) (cursorPayload, error) {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return cursorPayload{}, errors.New("不是合法的 base64url 串")
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 {
		return cursorPayload{}, errors.New("缺少分隔符")
	}
	ms, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return cursorPayload{}, errors.New("时间戳不是整数")
	}
	return cursorPayload{created: ms, id: parts[1]}, nil
}

// RecordRequest 记录一次上游请求摘要。
func (s *Store) RecordRequest(rec RequestRecord) error {
	if strings.TrimSpace(rec.ID) == "" {
		return errors.New("请求记录 id 不能为空")
	}
	ts := rec.TS
	if ts.IsZero() {
		ts = s.now()
	}
	_, err := s.db.Exec(`INSERT INTO requests(id, ts, api, model, status, latency_ms, prompt_tokens, completion_tokens, error)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			ts=excluded.ts, api=excluded.api, model=excluded.model, status=excluded.status,
			latency_ms=excluded.latency_ms, prompt_tokens=excluded.prompt_tokens,
			completion_tokens=excluded.completion_tokens, error=excluded.error`,
		rec.ID, ts.UnixMilli(), rec.API, rec.Model, rec.Status, rec.LatencyMS,
		rec.PromptTokens, rec.CompletionTokens, rec.Error)
	if err != nil {
		return fmt.Errorf("写入请求记录失败：%w", err)
	}
	return nil
}

// RequestHistory 返回最近 limit 条请求记录（时间倒序）。
func (s *Store) RequestHistory(limit int) ([]RequestRecord, error) {
	if limit <= 0 {
		limit = DefaultPageSize
	}
	if limit > MaxPageSize {
		limit = MaxPageSize
	}
	rows, err := s.db.Query(`SELECT id, ts, api, model, status, latency_ms, prompt_tokens, completion_tokens, error
		FROM requests ORDER BY ts DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("查询请求历史失败：%w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]RequestRecord, 0, limit)
	for rows.Next() {
		var (
			r   RequestRecord
			ts  int64
			err sql.NullString
		)
		if err := rows.Scan(&r.ID, &ts, &r.API, &r.Model, &r.Status, &r.LatencyMS,
			&r.PromptTokens, &r.CompletionTokens, &err); err != nil {
			return nil, fmt.Errorf("扫描请求记录失败：%w", err)
		}
		r.TS = time.UnixMilli(ts)
		r.Error = err.String
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历请求记录失败：%w", err)
	}
	return out, nil
}

// ModelUsage 按模型聚合请求次数与 token 总量（控制台"用量"卡片用）。
func (s *Store) ModelUsage() ([]ModelUsage, error) {
	rows, err := s.db.Query(`SELECT model, count(*) AS n,
		COALESCE(sum(prompt_tokens), 0), COALESCE(sum(completion_tokens), 0)
		FROM requests GROUP BY model ORDER BY n DESC, model ASC`)
	if err != nil {
		return nil, fmt.Errorf("聚合模型用量失败：%w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []ModelUsage
	for rows.Next() {
		var u ModelUsage
		if err := rows.Scan(&u.Model, &u.Requests, &u.PromptTokens, &u.CompletionTokens); err != nil {
			return nil, fmt.Errorf("扫描用量行失败：%w", err)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历用量行失败：%w", err)
	}
	return out, nil
}

// Cleanup 删除早于 retention 的留档（子记录随外键级联删除），返回删除条数。
//
// 上游只对"最近若干轮"的链式追问有意义，长期留档既占空间也无价值，
// 因此默认 168h（7 天，与 cfg.ResponseRetention 一致）。
func (s *Store) Cleanup(ctx context.Context, retention time.Duration) (int64, error) {
	if retention <= 0 {
		return 0, fmt.Errorf("留档保留时长必须为正，当前 %s", retention)
	}
	cutoff := s.now().Add(-retention).UnixMilli()
	res, err := s.db.ExecContext(ctx, `DELETE FROM responses WHERE created_at < ?`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("清理过期留档失败：%w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		// 驱动不支持 RowsAffected 时不算失败：清理本身已执行。
		return 0, nil
	}
	if n > 0 && s.log != nil {
		s.log.Info("已清理过期留档", "deleted", n, "retention", retention.String())
	}
	return n, nil
}

// Path 返回打开时使用的库文件路径。
func (s *Store) Path() string { return s.path }
