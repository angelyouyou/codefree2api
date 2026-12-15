// store_responses.go 实现 Responses 留档的写入、查询、链式回溯、keyset 分页与过期清理。

package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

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
	_, err := s.db.Exec(sqlInsertResponse,
		resp.ID, created.UnixMilli(), resp.Model, resp.RequestJSON, resp.ResponseJSON, prev)
	if err != nil {
		return fmt.Errorf("写入留档失败：%w", err)
	}
	return nil
}

// Get 读取一条留档；不存在返回 (零值, false, nil)——"没有"不是错误。
func (s *Store) Get(id string) (StoredResponse, bool, error) {
	out, err := scanStoredResponse(s.db.QueryRow(sqlSelectResponseByID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return StoredResponse{}, false, nil
	}
	if err != nil {
		return StoredResponse{}, false, fmt.Errorf("读取留档失败：%w", err)
	}
	return out, true, nil
}

// rowScanner 是 *sql.Row 与 *sql.Rows 共有的最小扫描能力。
type rowScanner interface {
	Scan(dest ...any) error
}

// scanStoredResponse 按 responseColumns 的顺序把一行扫成 StoredResponse。
func scanStoredResponse(row rowScanner) (StoredResponse, error) {
	var (
		out      StoredResponse
		created  int64
		prev     sql.NullString
		model    sql.NullString
		reqJSON  sql.NullString
		respJSON sql.NullString
	)
	if err := row.Scan(&out.ID, &created, &model, &reqJSON, &respJSON, &prev); err != nil {
		return StoredResponse{}, err
	}
	out.CreatedAt = time.UnixMilli(created)
	out.Model = model.String
	out.RequestJSON = reqJSON.String
	out.ResponseJSON = respJSON.String
	out.PreviousResponseID = prev.String
	return out, nil
}

// Chain 回溯 id 的完整链（从链首到 id，含 id 本身）。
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
				return nil, nil
			}
			break
		}
		reversed = append(reversed, resp)
		cur = resp.PreviousResponseID
	}
	out := make([]StoredResponse, len(reversed))
	for i, r := range reversed {
		out[len(reversed)-1-i] = r
	}
	return out, nil
}

// Delete 删除一条留档；子记录由外键 ON DELETE CASCADE 一并删除（TC-STO-02）。
func (s *Store) Delete(id string) error {
	if _, err := s.db.Exec(sqlDeleteResponse, id); err != nil {
		return fmt.Errorf("删除留档失败：%w", err)
	}
	return nil
}

// ErrInvalidCursor 是"请求参数错"：调用方要映射 400；ListResponses 的其余错误映射 500。
var ErrInvalidCursor = errors.New("分页游标无效")

// ListResponses 按时间倒序分页；cursor 为空表示第一页。
func (s *Store) ListResponses(limit int, cursor string) ([]StoredResponse, string, error) {
	limit = clampPageLimit(limit)
	bound, err := parseResponsePageBound(cursor)
	if err != nil {
		return nil, "", fmt.Errorf("%w：%v", ErrInvalidCursor, err)
	}
	query, args := responsePageQuery(bound, limit)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, "", fmt.Errorf("查询留档列表失败：%w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]StoredResponse, 0, limit)
	for rows.Next() {
		r, err := scanStoredResponse(rows)
		if err != nil {
			return nil, "", fmt.Errorf("扫描留档行失败：%w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("遍历留档行失败：%w", err)
	}
	out, next := trimResponsePage(out, limit)
	return out, next, nil
}

// SearchResponses 按 ID/模型子串过滤留档，按时间倒序返回最近 limit 条。
//
// 控制台搜索框是"包含"语义，不是前缀匹配；`%` 与 `_` 按普通字符处理，
// 否则用户搜 "resp_1" 会意外命中 "respX1"。
func (s *Store) SearchResponses(limit int, query string) ([]StoredResponse, error) {
	limit = clampPageLimit(limit)
	pattern := "%" + escapeLike(strings.TrimSpace(query)) + "%"
	rows, err := s.db.Query(sqlSearchResponses, pattern, pattern, limit)
	if err != nil {
		return nil, fmt.Errorf("搜索留档失败：%w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]StoredResponse, 0, limit)
	for rows.Next() {
		r, err := scanStoredResponse(rows)
		if err != nil {
			return nil, fmt.Errorf("扫描留档行失败：%w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历留档行失败：%w", err)
	}
	return out, nil
}

// escapeLike 转义 SQL LIKE 的通配符；配合 SQL 里的 `ESCAPE '\'` 使用。
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

type responsePageBound struct {
	created int64
	id      string
	ok      bool
}

// clampPageLimit 把调用方传入的条数夹到 (0, MaxPageSize]，非正数用默认页大小。
func clampPageLimit(limit int) int {
	if limit <= 0 {
		return DefaultPageSize
	}
	if limit > MaxPageSize {
		return MaxPageSize
	}
	return limit
}

// parseResponsePageBound 解析游标；空游标表示首页，格式错误由调用方转成 400。
func parseResponsePageBound(cursor string) (responsePageBound, error) {
	if cursor == "" {
		return responsePageBound{}, nil
	}
	decoded, err := decodeCursor(cursor)
	if err != nil {
		return responsePageBound{}, err
	}
	return responsePageBound{created: decoded.created, id: decoded.id, ok: true}, nil
}

// responsePageQuery 拼出列表查询与参数。
func responsePageQuery(bound responsePageBound, limit int) (string, []any) {
	if !bound.ok {
		return sqlSelectResponsePage + sqlResponsePageOrder, []any{limit + 1}
	}
	return sqlSelectResponsePage + sqlResponseKeysetWhere + sqlResponsePageOrder,
		[]any{bound.created, bound.created, bound.id, limit + 1}
}

// trimResponsePage 去掉多取的那一条，并用最后一条生成下一页游标。
func trimResponsePage(page []StoredResponse, limit int) ([]StoredResponse, string) {
	if len(page) <= limit {
		return page, ""
	}
	page = page[:limit]
	last := page[len(page)-1]
	return page, encodeCursor(last.CreatedAt.UnixMilli(), last.ID)
}

type cursorPayload struct {
	created int64
	id      string
}

// encodeCursor 生成 "<UnixMilli>|<id>" 的 base64url 编码。
func encodeCursor(createdMS int64, id string) string {
	raw := strconv.FormatInt(createdMS, 10) + cursorSeparator + id
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// decodeCursor 解析游标，格式不符或 base64 损坏都返回错误（由调用方转成 400）。
func decodeCursor(c string) (cursorPayload, error) {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return cursorPayload{}, errors.New("不是合法的 base64url 串")
	}
	parts := strings.SplitN(string(raw), cursorSeparator, 2)
	if len(parts) != 2 {
		return cursorPayload{}, errors.New("缺少分隔符")
	}
	ms, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return cursorPayload{}, errors.New("时间戳不是整数")
	}
	return cursorPayload{created: ms, id: parts[1]}, nil
}

// Cleanup 删除早于 retention 的留档（子记录随外键级联删除），返回删除条数。
func (s *Store) Cleanup(ctx context.Context, retention time.Duration) (int64, error) {
	if retention <= 0 {
		return 0, fmt.Errorf("留档保留时长必须为正，当前 %s", retention)
	}
	cutoff := s.now().Add(-retention).UnixMilli()
	res, err := s.db.ExecContext(ctx, sqlDeleteExpiredResponses, cutoff)
	if err != nil {
		return 0, fmt.Errorf("清理过期留档失败：%w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, nil
	}
	if n > 0 && s.log != nil {
		s.log.Info("已清理过期留档", "deleted", n, "retention", retention.String())
	}
	return n, nil
}
