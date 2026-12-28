package store

import (
	"fmt"
	"strings"
	"time"
)

// VideoPart 表示多 P 视频单个分 P 的持久化缓存记录。
type VideoPart struct {
	Source     string `json:"source"`
	ExternalID string `json:"external_id"`
	Page       int    `json:"page"`
	CID        int64  `json:"cid"`
	Title      string `json:"title"`
	PartTitle  string `json:"part_title"`
	Duration   int    `json:"duration"`
	Artist     string `json:"artist"`
	Cover      string `json:"cover"`
	TotalParts int    `json:"total_parts"`
	FetchedAt  int64  `json:"fetched_at"`
}

// SaveVideoParts 持久化一个视频的全部分 P 缓存；当 len(parts) > 0 时同步回填 songs.part_count。
func (s *Store) SaveVideoParts(source, externalID string, parts []VideoPart) error {
	source = strings.TrimSpace(source)
	externalID = strings.TrimSpace(externalID)
	if source == "" || externalID == "" {
		return fmt.Errorf("store: 分 P 缓存缺少 source 或 external_id")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: 开启事务: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM video_parts WHERE source = ? AND external_id = ?`, source, externalID); err != nil {
		return fmt.Errorf("store: 清理旧分 P 缓存: %w", err)
	}
	now := time.Now().Unix()
	total := len(parts)
	for i, p := range parts {
		page := p.Page
		if page <= 0 {
			page = i + 1
		}
		totalParts := p.TotalParts
		if totalParts <= 0 {
			totalParts = total
		}
		fetchedAt := p.FetchedAt
		if fetchedAt <= 0 {
			fetchedAt = now
		}
		if _, err := tx.Exec(`
INSERT OR REPLACE INTO video_parts
	(source, external_id, page, cid, title, part_title, duration, artist, cover, total_parts, fetched_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			source, externalID, page, p.CID, p.Title, p.PartTitle, p.Duration, p.Artist, p.Cover, totalParts, fetchedAt); err != nil {
			return fmt.Errorf("store: 写入分 P 缓存: %w", err)
		}
	}
	if total > 0 {
		if _, err := tx.Exec(`
UPDATE songs SET part_count = ?
WHERE source = ? AND (remote_id = ? OR bvid = ?)`,
			total, source, externalID, externalID); err != nil {
			return fmt.Errorf("store: 回填歌曲分 P 数量: %w", err)
		}
	}
	return tx.Commit()
}

// VideoParts 读取单个视频的分 P 缓存及最近拉取时间。
func (s *Store) VideoParts(source, externalID string) ([]VideoPart, time.Time, error) {
	source = strings.TrimSpace(source)
	externalID = strings.TrimSpace(externalID)
	if source == "" || externalID == "" {
		return nil, time.Time{}, nil
	}
	rows, err := s.db.Query(`
SELECT source, external_id, page, cid, title, part_title, duration, artist, cover, total_parts, fetched_at
FROM video_parts
WHERE source = ? AND external_id = ?
ORDER BY page ASC`, source, externalID)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("store: 读取分 P 缓存: %w", err)
	}
	defer rows.Close()

	var (
		out       []VideoPart
		fetchedAt int64
	)
	for rows.Next() {
		var p VideoPart
		if err := rows.Scan(
			&p.Source, &p.ExternalID, &p.Page, &p.CID,
			&p.Title, &p.PartTitle, &p.Duration, &p.Artist, &p.Cover,
			&p.TotalParts, &p.FetchedAt,
		); err != nil {
			return nil, time.Time{}, err
		}
		if p.FetchedAt > fetchedAt {
			fetchedAt = p.FetchedAt
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, time.Time{}, err
	}
	var ts time.Time
	if fetchedAt > 0 {
		ts = time.Unix(fetchedAt, 0)
	}
	return out, ts, nil
}

// VideoPartsBatch 批量读取指定音源下多个 externalID 的分 P 缓存。
func (s *Store) VideoPartsBatch(source string, externalIDs []string) (map[string][]VideoPart, error) {
	source = strings.TrimSpace(source)
	out := make(map[string][]VideoPart)
	if source == "" || len(externalIDs) == 0 {
		return out, nil
	}
	seen := make(map[string]bool, len(externalIDs))
	uniq := make([]string, 0, len(externalIDs))
	for _, id := range externalIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		uniq = append(uniq, id)
	}
	const chunkSize = 400
	for start := 0; start < len(uniq); start += chunkSize {
		end := min(start+chunkSize, len(uniq))
		chunk := uniq[start:end]
		placeholders := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)+1)
		args = append(args, source)
		for i, id := range chunk {
			placeholders[i] = "?"
			args = append(args, id)
		}
		query := fmt.Sprintf(`
SELECT source, external_id, page, cid, title, part_title, duration, artist, cover, total_parts, fetched_at
FROM video_parts
WHERE source = ? AND external_id IN (%s)
ORDER BY external_id ASC, page ASC`, strings.Join(placeholders, ","))
		rows, err := s.db.Query(query, args...)
		if err != nil {
			return nil, fmt.Errorf("store: 批量读取分 P 缓存: %w", err)
		}
		for rows.Next() {
			var p VideoPart
			if err := rows.Scan(
				&p.Source, &p.ExternalID, &p.Page, &p.CID,
				&p.Title, &p.PartTitle, &p.Duration, &p.Artist, &p.Cover,
				&p.TotalParts, &p.FetchedAt,
			); err != nil {
				rows.Close()
				return nil, err
			}
			out[p.ExternalID] = append(out[p.ExternalID], p)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}
