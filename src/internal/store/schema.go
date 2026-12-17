// schema.go 定义留档库的表结构与迁移序列。
//
// 迁移策略（brute-force 但可靠）：`schema_migrations` 记录已应用的版本号，
// 启动时从当前版本逐条执行到最新。本项目是单机单进程应用，没有并发迁移问题，
// 因此不需要完整的迁移框架——一个版本号 + 一个 switch 就够，且行为完全可预测。
//
// **改表结构的唯一正确方式**：追加一个新版本号与对应 SQL，绝不修改已发布的旧版本，
// 否则老用户的库会因为"版本号已存在、SQL 没执行"而缺列。

package store

// currentSchemaVersion 是最新结构版本；每次追加迁移都要 +1。
//
// 用 var 而非 const，是为了让测试能临时注入一条"下一个版本"的迁移来演练前向升级路径
// （见 store_test.go 的 TestMigrateForwardAppliesNewVersion）。生产代码只读不写。
var currentSchemaVersion = 3

// migrations 按版本号升序排列；下标 0 对应版本 1。
//
// 表说明（对齐《设计文档》§10）：
//   - responses：Responses API 的留档，`previous_response_id` 支持链式追问；
//     外键 ON DELETE CASCADE 让"删父即删子孙"由数据库保证（TC-STO-02），
//     不依赖应用层递归，避免漏删造成孤儿行。
//   - supported_models / model_aliases：模型目录缓存与别名（M1 的 model 包使用，
//     此处先建表，避免后续再加一次迁移）。
//   - requests：每次转发上游的摘要（recordRequest），供控制台历史与用量聚合。
var migrations = []string{
	// ── v1：初始结构 ──
	`
CREATE TABLE IF NOT EXISTS responses (
    id                   TEXT    PRIMARY KEY,
    created_at           INTEGER NOT NULL,           -- Unix 毫秒，便于排序与区间清理
    model                TEXT    NOT NULL DEFAULT '',
    request_json         TEXT    NOT NULL DEFAULT '',
    response_json        TEXT    NOT NULL DEFAULT '',
    previous_response_id TEXT    REFERENCES responses(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_responses_created ON responses(created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_responses_prev    ON responses(previous_response_id);

CREATE TABLE IF NOT EXISTS supported_models (
    model_id   TEXT PRIMARY KEY,                      -- '__all__' 为目录汇总行
    model_json TEXT NOT NULL,
    updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS model_aliases (
    alias  TEXT PRIMARY KEY,
    target TEXT NOT NULL,                             -- 目标模型名，不得为空
    CHECK (length(trim(target)) > 0)
);

CREATE TABLE IF NOT EXISTS requests (
    id                TEXT    PRIMARY KEY,
    ts                INTEGER NOT NULL,               -- Unix 毫秒
    api               TEXT    NOT NULL DEFAULT '',    -- chat / responses / anthropic
    model             TEXT    NOT NULL DEFAULT '',
    status            INTEGER NOT NULL DEFAULT 0,
    latency_ms        INTEGER NOT NULL DEFAULT 0,
    prompt_tokens     INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    error             TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_requests_ts ON requests(ts DESC);
`,

	// ── v2：请求摘要关联响应留档 ──
	// 历史上 requests 与 responses 只有时间和模型上的巧合对应，控制台无法把
	// “一次请求”与“它的完整响应”放在同一条详情里。response_id 记录留档主键，
	// 空串表示该请求没有可查看的响应正文（Anthropic、失败请求或 store=false）。
	`
ALTER TABLE requests ADD COLUMN response_id TEXT NOT NULL DEFAULT '';
`,

	// ── v3：额度等级升级流水 ──
	// 每次升级尝试一行；PENDING_SYNC 轮询命中后按 id 更新为 APPLIED。
	`
CREATE TABLE IF NOT EXISTS quota_upgrades (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    ts         INTEGER NOT NULL,
    from_level TEXT    NOT NULL DEFAULT '',
    to_level   TEXT    NOT NULL DEFAULT '',
    status     TEXT    NOT NULL,
    reason     TEXT    NOT NULL DEFAULT '',
    code       TEXT    NOT NULL DEFAULT '',
    request_id TEXT    NOT NULL DEFAULT '',
    source     TEXT    NOT NULL DEFAULT 'console',
    message    TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_quota_upgrades_ts ON quota_upgrades(ts DESC);
`,
}
