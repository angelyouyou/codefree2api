// models.go 提供模型目录与别名的持久化（store 的 supported_models / model_aliases 两张表）。
//
// 为什么让 store 存"整段 JSON"而不是拆字段：上游目录的字段会随版本增删
// （capabilities、modalities、api_capabilities…），拆成列意味着每次上游变更都要迁移。
// 这里只把 model_id 当键、原始 JSON 当值，解析责任交给 model 包——
// 升级解析逻辑不需要改库结构。

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// 模型目录与别名的 SQL 集中声明：表名/列名在读写两侧重复，抽成常量后
// 改列只需改一处；每条语句保持完整，便于排障时直接搜索。
const (
	tableSupportedModels = "supported_models"
	tableModelAliases    = "model_aliases"

	sqlDeleteSupportedModels = `DELETE FROM ` + tableSupportedModels
	sqlInsertSupportedModel  = `INSERT INTO ` + tableSupportedModels + `(model_id, model_json, updated_at) VALUES(?, ?, ?)`
	sqlSelectSupportedModels = `SELECT model_id, model_json, updated_at FROM ` + tableSupportedModels + `
		WHERE model_id <> ? ORDER BY updated_at DESC, model_id ASC`

	sqlUpsertModelAlias = `INSERT INTO ` + tableModelAliases + `(alias, target) VALUES(?, ?)
		ON CONFLICT(alias) DO UPDATE SET target=excluded.target`
	sqlSelectModelAliases = `SELECT alias, target FROM ` + tableModelAliases + ` ORDER BY alias ASC`
	sqlDeleteModelAlias   = `DELETE FROM ` + tableModelAliases + ` WHERE alias = ?`
)

// ModelSpec 是目录条目在库中的形态：ID 作键，JSON 为上游原始条目。
type ModelSpec struct {
	// ID 是模型 ID（`__all__` 是目录汇总行，不参与业务解析）。
	ID string
	// JSON 是上游返回的原始条目 JSON。
	JSON string
	// UpdatedAt 是该条目的写入时间（零值表示由库侧填当前时间）。
	UpdatedAt time.Time
}

// SummaryModelID 是目录汇总行的保留 ID（对齐原版语义，便于与原库共存）。
const SummaryModelID = "__all__"

// SetSupportedModels 全量替换目录（单事务：要么全成功，要么旧目录保持不变）。
//
// 全量替换而非增量合并：目录是上游的"当前真相"，残留旧模型会让 /v1/models
// 列出已被下架的模型，客户端随后收到上游 404——比缺模型更难排查。
func (s *Store) SetSupportedModels(specs []ModelSpec) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("开始写入模型目录失败：%w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := replaceSupportedModels(tx, specs, s.now()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交模型目录失败：%w", err)
	}
	return nil
}

// replaceSupportedModels 在同一事务里清空并重写目录，最后补一行 __all__ 汇总。
//
// 全量替换的顺序不能反：先清空再写，任何一步失败都由外层事务回滚回旧目录；
// 若先写后删，失败时会出现"新旧混在一起"的中间态。
func replaceSupportedModels(tx *sql.Tx, specs []ModelSpec, now time.Time) error {
	if _, err := tx.Exec(sqlDeleteSupportedModels); err != nil {
		return fmt.Errorf("清空模型目录失败：%w", err)
	}
	stmt, err := tx.Prepare(sqlInsertSupportedModel)
	if err != nil {
		return fmt.Errorf("准备写入模型目录失败：%w", err)
	}
	defer func() { _ = stmt.Close() }()

	ids, err := insertModelSpecs(stmt, specs, now)
	if err != nil {
		return err
	}
	// 汇总行：值为 ID 数组，便于控制台一次拿到目录规模（对齐原版 "__all__" 行）。
	if _, err := stmt.Exec(SummaryModelID, jsonArray(ids), now.UnixMilli()); err != nil {
		return fmt.Errorf("写入目录汇总行失败：%w", err)
	}
	return nil
}

// insertModelSpecs 逐条写入目录条目，返回实际写入的 ID（供 __all__ 汇总行使用）。
//
// 空 ID 与 __all__ 行在这里跳过：汇总行由调用方最后单独写，避免同一条记录
// 既出现在遍历里又被覆盖，导致汇总内容与目录不一致。
func insertModelSpecs(stmt *sql.Stmt, specs []ModelSpec, now time.Time) ([]string, error) {
	ids := make([]string, 0, len(specs))
	for _, spec := range specs {
		id := strings.TrimSpace(spec.ID)
		if id == "" || id == SummaryModelID {
			continue
		}
		at := spec.UpdatedAt
		if at.IsZero() {
			at = now
		}
		if _, err := stmt.Exec(id, spec.JSON, at.UnixMilli()); err != nil {
			return nil, fmt.Errorf("写入模型 %s 失败：%w", id, err)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// jsonArray 把 ID 列表编成 JSON 数组；手工拼接即可（ID 已由调用方保证非空，
// 但仍做引号转义，避免模型名里出现 `"` 把 JSON 弄坏）。
func jsonArray(ids []string) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('"')
		for _, r := range id {
			switch r {
			case '"', '\\':
				b.WriteByte('\\')
				b.WriteRune(r)
			default:
				b.WriteRune(r)
			}
		}
		b.WriteByte('"')
	}
	b.WriteByte(']')
	return b.String()
}

// SupportedModels 读取目录（不含 `__all__` 汇总行），按写入时间倒序。
func (s *Store) SupportedModels() ([]ModelSpec, error) {
	rows, err := s.db.Query(sqlSelectSupportedModels, SummaryModelID)
	if err != nil {
		return nil, fmt.Errorf("读取模型目录失败：%w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []ModelSpec
	for rows.Next() {
		var (
			spec ModelSpec
			at   int64
		)
		if err := rows.Scan(&spec.ID, &spec.JSON, &at); err != nil {
			return nil, fmt.Errorf("扫描模型目录失败：%w", err)
		}
		spec.UpdatedAt = time.UnixMilli(at)
		out = append(out, spec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历模型目录失败：%w", err)
	}
	return out, nil
}

// Alias 是一条别名映射。
type Alias struct {
	// Alias 是用户输入的名字（大小写不敏感，落库统一小写）。
	Alias string
	// Target 是 canonical 模型 ID。
	Target string
}

// SetAlias 写入/覆盖一条别名；alias 与 target 都会做 trim，空值拒绝。
func (s *Store) SetAlias(alias, target string) error {
	a := normalizeAliasKey(alias)
	t := strings.TrimSpace(target)
	if a == "" {
		return errors.New("别名不能为空")
	}
	if t == "" {
		return errors.New("别名目标模型不能为空")
	}
	_, err := s.db.Exec(sqlUpsertModelAlias, a, t)
	if err != nil {
		return fmt.Errorf("写入别名 %s 失败：%w", a, err)
	}
	return nil
}

// Aliases 读取全部别名。
func (s *Store) Aliases() ([]Alias, error) {
	rows, err := s.db.Query(sqlSelectModelAliases)
	if err != nil {
		return nil, fmt.Errorf("读取别名失败：%w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Alias
	for rows.Next() {
		var a Alias
		if err := rows.Scan(&a.Alias, &a.Target); err != nil {
			return nil, fmt.Errorf("扫描别名失败：%w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历别名失败：%w", err)
	}
	return out, nil
}

// DeleteAlias 删除一条别名；返回是否真的删掉了（用于 API 的 404 判定）。
func (s *Store) DeleteAlias(alias string) (bool, error) {
	a := normalizeAliasKey(alias)
	if a == "" {
		return false, errors.New("别名不能为空")
	}
	res, err := s.db.Exec(sqlDeleteModelAlias, a)
	if err != nil {
		return false, fmt.Errorf("删除别名 %s 失败：%w", a, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		// 驱动不支持时无法判定，按"已处理"返回更安全（避免把成功的删除报成 404）。
		return true, nil
	}
	return n > 0, nil
}

// normalizeAliasKey 统一别名键：去空格 + 小写（上游模型名大小写混用，见 §7）。
func normalizeAliasKey(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
