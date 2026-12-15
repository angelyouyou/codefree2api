// store_metrics.go 实现请求摘要记录、近期请求历史查询与模型用量聚合。

package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// RecordRequest 记录一次上游请求摘要。
func (s *Store) RecordRequest(rec RequestRecord) error {
	if strings.TrimSpace(rec.ID) == "" {
		return errors.New("请求记录 id 不能为空")
	}
	ts := rec.TS
	if ts.IsZero() {
		ts = s.now()
	}
	_, err := s.db.Exec(sqlUpsertRequest,
		rec.ID, ts.UnixMilli(), rec.API, rec.Model, rec.Status, rec.LatencyMS,
		rec.PromptTokens, rec.CompletionTokens, rec.Error, rec.ResponseID)
	if err != nil {
		return fmt.Errorf("写入请求记录失败：%w", err)
	}
	return nil
}

// RequestHistory 返回最近 limit 条请求记录（时间倒序）。
func (s *Store) RequestHistory(limit int) ([]RequestRecord, error) {
	limit = clampPageLimit(limit)
	rows, err := s.db.Query(sqlSelectRequestHistory, limit)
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
			&r.PromptTokens, &r.CompletionTokens, &err, &r.ResponseID); err != nil {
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

// DeleteRequest 删除一条请求摘要及其关联的响应留档。
//
// 返回 false 表示请求摘要不存在。删除放在同一事务里：控制台的一条历史记录
// 对用户是一个整体，不能出现“摘要删了、正文还在”或相反的半截状态。
func (s *Store) DeleteRequest(id string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, fmt.Errorf("开始删除请求事务失败：%w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var responseID string
	err = tx.QueryRow(sqlSelectRequestResponseID, id).Scan(&responseID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("查询请求记录失败：%w", err)
	}
	if responseID != "" {
		if _, err := tx.Exec(sqlDeleteResponse, responseID); err != nil {
			return false, fmt.Errorf("删除关联响应失败：%w", err)
		}
	}
	if _, err := tx.Exec(sqlDeleteRequest, id); err != nil {
		return false, fmt.Errorf("删除请求记录失败：%w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("提交删除请求事务失败：%w", err)
	}
	return true, nil
}

// ModelUsage 按模型聚合请求次数与 token 总量（控制台"用量"卡片用）。
func (s *Store) ModelUsage() ([]ModelUsage, error) {
	rows, err := s.db.Query(sqlModelUsage)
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
