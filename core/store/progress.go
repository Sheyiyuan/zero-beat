package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const maxPlaybackProgressEntries = 500

// PlaybackProgress 记录单条曲目（播客/长音频）的断点续播进度。
type PlaybackProgress struct {
	SongID     string
	PositionMS int64
	DurationMS int64
	UpdatedAt  int64 // Unix 毫秒时间戳
}

// GetPlaybackProgress 读取指定曲目的续播进度；无记录或已清除墓碑（position_ms=0）时返回 ok=false, err=nil。
func (s *Store) GetPlaybackProgress(songID string) (PlaybackProgress, bool, error) {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return PlaybackProgress{}, false, nil
	}
	var p PlaybackProgress
	err := s.db.QueryRow(`
SELECT song_id, position_ms, duration_ms, updated_at
FROM playback_progress WHERE song_id = ? AND position_ms > 0`, songID).Scan(&p.SongID, &p.PositionMS, &p.DurationMS, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return PlaybackProgress{}, false, nil
	}
	if err != nil {
		return PlaybackProgress{}, false, fmt.Errorf("store: 读取续播进度: %w", err)
	}
	return p, true, nil
}

// SavePlaybackProgress 写入或更新曲目的续播进度，并轻量裁剪保留最新 500 条活跃记录。
func (s *Store) SavePlaybackProgress(songID string, positionMS, durationMS int64) error {
	return s.savePlaybackProgress(songID, positionMS, durationMS, time.Now().UnixMilli(), true)
}

func (s *Store) savePlaybackProgressAt(songID string, positionMS, durationMS, updatedAt int64) error {
	return s.savePlaybackProgress(songID, positionMS, durationMS, updatedAt, false)
}

func (s *Store) savePlaybackProgress(songID string, positionMS, durationMS, updatedAt int64, monotonic bool) error {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return fmt.Errorf("store: 续播进度缺少歌曲 ID")
	}
	if positionMS < 0 {
		positionMS = 0
	}
	if durationMS < 0 {
		durationMS = 0
	}
	if updatedAt <= 0 {
		updatedAt = time.Now().UnixMilli()
	}
	query := `
INSERT INTO playback_progress (song_id, position_ms, duration_ms, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(song_id) DO UPDATE SET
	position_ms = excluded.position_ms,
	duration_ms = excluded.duration_ms,
	updated_at  = excluded.updated_at`
	if monotonic {
		query = `
INSERT INTO playback_progress (song_id, position_ms, duration_ms, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(song_id) DO UPDATE SET
	position_ms = excluded.position_ms,
	duration_ms = excluded.duration_ms,
	updated_at  = CASE WHEN playback_progress.updated_at >= excluded.updated_at THEN playback_progress.updated_at + 1 ELSE excluded.updated_at END`
	}
	if _, err := s.db.Exec(query, songID, positionMS, durationMS, updatedAt); err != nil {
		return fmt.Errorf("store: 写入续播进度: %w", err)
	}
	return prunePlaybackProgressExec(s.db)
}

func prunePlaybackProgressExec(ex sqlExecer) error {
	if _, err := ex.Exec(`
DELETE FROM playback_progress
WHERE position_ms > 0
  AND song_id NOT IN (
	SELECT song_id FROM playback_progress
	WHERE position_ms > 0
	ORDER BY updated_at DESC, rowid DESC
	LIMIT ?
)`, maxPlaybackProgressEntries); err != nil {
		return fmt.Errorf("store: 裁剪续播进度: %w", err)
	}
	if _, err := ex.Exec(`
DELETE FROM playback_progress
WHERE position_ms = 0
  AND song_id NOT IN (
	SELECT song_id FROM playback_progress
	WHERE position_ms = 0
	ORDER BY updated_at DESC, rowid DESC
	LIMIT ?
)`, maxPlaybackProgressEntries); err != nil {
		return fmt.Errorf("store: 裁剪续播清除标记: %w", err)
	}
	return nil
}

// ClearPlaybackProgress 清除指定曲目的续播进度。
func (s *Store) ClearPlaybackProgress(songID string) error {
	_, err := s.ClearPlaybackProgressTracked(songID)
	return err
}

// ClearPlaybackProgressTracked 清除指定曲目的续播进度，并返回是否实际清除了活跃进度记录。
// 本地曲目（local:）直接物理删除；非本地曲目仅将已有活跃记录转为墓碑（position_ms=0），
// 避免普通短音乐播完产生无意义记录膨胀。
func (s *Store) ClearPlaybackProgressTracked(songID string) (bool, error) {
	return s.clearPlaybackProgressAt(songID, time.Now().UnixMilli())
}

func (s *Store) clearPlaybackProgressAt(songID string, updatedAt int64) (bool, error) {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return false, nil
	}
	if strings.HasPrefix(songID, "local:") {
		res, err := s.db.Exec(`DELETE FROM playback_progress WHERE song_id = ?`, songID)
		if err != nil {
			return false, fmt.Errorf("store: 清除续播进度: %w", err)
		}
		n, _ := res.RowsAffected()
		return n > 0, nil
	}
	if updatedAt <= 0 {
		updatedAt = time.Now().UnixMilli()
	}
	res, err := s.db.Exec(`
UPDATE playback_progress
SET position_ms = 0,
    updated_at  = CASE WHEN updated_at >= ? THEN updated_at + 1 ELSE ? END
WHERE song_id = ? AND position_ms > 0`,
		updatedAt, updatedAt, songID)
	if err != nil {
		return false, fmt.Errorf("store: 清除续播进度: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return false, nil
	}
	if err := prunePlaybackProgressExec(s.db); err != nil {
		return true, err
	}
	return true, nil
}

// ListPlaybackProgress 按最近更新时间倒序列出活跃续播进度（跳过墓碑）。
func (s *Store) ListPlaybackProgress(limit int) ([]PlaybackProgress, error) {
	if limit <= 0 || limit > maxPlaybackProgressEntries {
		limit = maxPlaybackProgressEntries
	}
	rows, err := s.db.Query(`
SELECT song_id, position_ms, duration_ms, updated_at
FROM playback_progress
WHERE position_ms > 0
ORDER BY updated_at DESC, rowid DESC
LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: 列出续播进度: %w", err)
	}
	defer rows.Close()
	var out []PlaybackProgress
	for rows.Next() {
		var p PlaybackProgress
		if err := rows.Scan(&p.SongID, &p.PositionMS, &p.DurationMS, &p.UpdatedAt); err != nil {
			return nil, fmt.Errorf("store: 解析续播进度: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListSyncPlaybackProgress 列出所有非本地曲目的续播进度（含活跃记录与清除墓碑），按 song_id 升序返回。
func (s *Store) ListSyncPlaybackProgress() ([]PlaybackProgress, error) {
	rows, err := s.db.Query(`
SELECT song_id, position_ms, duration_ms, updated_at
FROM playback_progress
WHERE song_id NOT LIKE 'local:%'
ORDER BY song_id ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: 列出可同步续播进度: %w", err)
	}
	defer rows.Close()
	out := make([]PlaybackProgress, 0)
	for rows.Next() {
		var p PlaybackProgress
		if err := rows.Scan(&p.SongID, &p.PositionMS, &p.DurationMS, &p.UpdatedAt); err != nil {
			return nil, fmt.Errorf("store: 解析可同步续播进度: %w", err)
		}
		if strings.TrimSpace(p.SongID) == "" || strings.HasPrefix(p.SongID, "local:") {
			continue
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetPlaybackProgressSyncBatch 批量读取原始续播进度记录（含 position_ms=0 的墓碑），用于同步导入 LWW 比对。
func (s *Store) GetPlaybackProgressSyncBatch(songIDs []string) (map[string]PlaybackProgress, error) {
	out := make(map[string]PlaybackProgress)
	if len(songIDs) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(songIDs))
	seen := make(map[string]bool, len(songIDs))
	for _, raw := range songIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return out, nil
	}

	const batchSize = 500
	for start := 0; start < len(ids); start += batchSize {
		end := start + batchSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		placeholders := strings.Repeat("?,", len(chunk)-1) + "?"
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := s.db.Query(`
SELECT song_id, position_ms, duration_ms, updated_at
FROM playback_progress
WHERE song_id IN (`+placeholders+`)`, args...)
		if err != nil {
			return nil, fmt.Errorf("store: 批量读取续播进度: %w", err)
		}
		for rows.Next() {
			var p PlaybackProgress
			if err := rows.Scan(&p.SongID, &p.PositionMS, &p.DurationMS, &p.UpdatedAt); err != nil {
				rows.Close()
				return nil, fmt.Errorf("store: 解析批量续播进度: %w", err)
			}
			out[p.SongID] = p
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("store: 遍历批量续播进度: %w", err)
		}
		rows.Close()
	}
	return out, nil
}

// BatchUpsertPlaybackProgress 在单个事务中批量写入续播进度（保留原始字段，跳过空或 local: 曲目），
// 并对活跃记录与墓碑分别裁剪至上限。
func (s *Store) BatchUpsertPlaybackProgress(entries []PlaybackProgress) error {
	if len(entries) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: 开启事务: %w", err)
	}
	defer tx.Rollback()

	written := 0
	for _, entry := range entries {
		songID := strings.TrimSpace(entry.SongID)
		if songID == "" || strings.HasPrefix(songID, "local:") {
			continue
		}
		posMS := entry.PositionMS
		if posMS < 0 {
			posMS = 0
		}
		durMS := entry.DurationMS
		if durMS < 0 {
			durMS = 0
		}
		updatedAt := entry.UpdatedAt
		if updatedAt < 0 {
			updatedAt = 0
		}
		if _, err := tx.Exec(`
INSERT INTO playback_progress (song_id, position_ms, duration_ms, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(song_id) DO UPDATE SET
	position_ms = excluded.position_ms,
	duration_ms = excluded.duration_ms,
	updated_at  = excluded.updated_at`,
			songID, posMS, durMS, updatedAt); err != nil {
			return fmt.Errorf("store: 批量写入续播进度: %w", err)
		}
		written++
	}
	if written > 0 {
		if err := prunePlaybackProgressExec(tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}
