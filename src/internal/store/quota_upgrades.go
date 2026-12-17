// quota_upgrades.go 持久化额度升级尝试（表 quota_upgrades，schema v3）。
package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

const (
	sqlInsertQuotaUpgrade = `INSERT INTO quota_upgrades
		(ts, from_level, to_level, status, reason, code, request_id, source, message)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`
	sqlUpdateQuotaUpgrade = `UPDATE quota_upgrades
		SET status = ?, to_level = ?, message = ? WHERE id = ?`
	sqlSelectQuotaUpgrades = `SELECT ts, from_level, to_level, status, reason, code, request_id, source, message
		FROM quota_upgrades ORDER BY ts DESC, id DESC LIMIT ?`
)

// QuotaUpgradeEntry 是一次升级尝试。
type QuotaUpgradeEntry struct {
	// At 是尝试发生的时刻；为零值时由 RecordQuotaUpgrade 补当前时间。
	At time.Time
	// FromLevel 是升级前等级，如 `L4`。
	FromLevel string
	// ToLevel 是目标等级，如 `L5`。
	ToLevel string
	// Status 是升级状态，如 PENDING_SYNC / APPLIED / FAILED。
	Status string
	// Reason 是失败或不满足条件的原因，正常时为空。
	Reason string
	// Code 是上游返回的错误码，正常时为空。
	Code string
	// RequestID 是上游请求 id，便于排障对齐。
	RequestID string
	// Source 是发起方，如 `console`；为空时落库补 `console`。
	Source string
	// Message 是附加说明，正常时可为空。
	Message string
}

// RecordQuotaUpgrade 写入一次尝试并返回自增 id。
func (s *Store) RecordQuotaUpgrade(e QuotaUpgradeEntry) (int64, error) {
	at := e.At
	if at.IsZero() {
		at = s.now()
	}
	source := strings.TrimSpace(e.Source)
	if source == "" {
		source = "console"
	}
	res, err := s.db.Exec(sqlInsertQuotaUpgrade,
		at.UnixMilli(), e.FromLevel, e.ToLevel, e.Status, e.Reason, e.Code, e.RequestID, source, e.Message)
	if err != nil {
		return 0, fmt.Errorf("写入升级流水失败：%w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("读取升级流水 id 失败：%w", err)
	}
	return id, nil
}

// UpdateQuotaUpgradeResult 按 id 回填最终结果。
func (s *Store) UpdateQuotaUpgradeResult(id int64, status, toLevel, message string) error {
	res, err := s.db.Exec(sqlUpdateQuotaUpgrade, status, toLevel, message, id)
	if err != nil {
		return fmt.Errorf("更新升级流水失败：%w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// RecentQuotaUpgrades 返回最近 limit 条，limit 默认 10、上限 50。
func (s *Store) RecentQuotaUpgrades(limit int) ([]QuotaUpgradeEntry, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	rows, err := s.db.Query(sqlSelectQuotaUpgrades, limit)
	if err != nil {
		return nil, fmt.Errorf("读取升级流水失败：%w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []QuotaUpgradeEntry
	for rows.Next() {
		var (
			e  QuotaUpgradeEntry
			ts int64
		)
		if err := rows.Scan(&ts, &e.FromLevel, &e.ToLevel, &e.Status, &e.Reason, &e.Code, &e.RequestID, &e.Source, &e.Message); err != nil {
			return nil, fmt.Errorf("扫描升级流水失败：%w", err)
		}
		e.At = time.UnixMilli(ts)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历升级流水失败：%w", err)
	}
	return out, nil
}
