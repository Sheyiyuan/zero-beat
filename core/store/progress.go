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

// GetPlaybackProgress 读取指定曲目的续播进度；无记录时返回 ok=false, err=nil。
func (s *Store) GetPlaybackProgress(songID string) (PlaybackProgress, bool, error) {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return PlaybackProgress{}, false, nil
	}
	var p PlaybackProgress
	err := s.db.QueryRow(`
SELECT song_id, position_ms, duration_ms, updated_at
FROM playback_progress WHERE song_id = ?`, songID).Scan(&p.SongID, &p.PositionMS, &p.DurationMS, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return PlaybackProgress{}, false, nil
	}
	if err != nil {
		return PlaybackProgress{}, false, fmt.Errorf("store: 读取续播进度: %w", err)
	}
	return p, true, nil
}

// SavePlaybackProgress 写入或更新曲目的续播进度，并轻量裁剪保留最新 500 条记录。
func (s *Store) SavePlaybackProgress(songID string, positionMS, durationMS int64) error {
	return s.savePlaybackProgressAt(songID, positionMS, durationMS, time.Now().UnixMilli())
}

func (s *Store) savePlaybackProgressAt(songID string, positionMS, durationMS, updatedAt int64) error {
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
	_, err := s.db.Exec(`
INSERT INTO playback_progress (song_id, position_ms, duration_ms, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(song_id) DO UPDATE SET
	position_ms = excluded.position_ms,
	duration_ms = excluded.duration_ms,
	updated_at  = excluded.updated_at`,
		songID, positionMS, durationMS, updatedAt)
	if err != nil {
		return fmt.Errorf("store: 写入续播进度: %w", err)
	}
	if _, err := s.db.Exec(`
DELETE FROM playback_progress
WHERE song_id NOT IN (
	SELECT song_id FROM playback_progress
	ORDER BY updated_at DESC, rowid DESC
	LIMIT ?
)`, maxPlaybackProgressEntries); err != nil {
		return fmt.Errorf("store: 裁剪续播进度: %w", err)
	}
	return nil
}

// ClearPlaybackProgress 删除指定曲目的续播进度。
func (s *Store) ClearPlaybackProgress(songID string) error {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return nil
	}
	if _, err := s.db.Exec(`DELETE FROM playback_progress WHERE song_id = ?`, songID); err != nil {
		return fmt.Errorf("store: 清除续播进度: %w", err)
	}
	return nil
}

// ListPlaybackProgress 按最近更新时间倒序列出续播进度。
func (s *Store) ListPlaybackProgress(limit int) ([]PlaybackProgress, error) {
	if limit <= 0 || limit > maxPlaybackProgressEntries {
		limit = maxPlaybackProgressEntries
	}
	rows, err := s.db.Query(`
SELECT song_id, position_ms, duration_ms, updated_at
FROM playback_progress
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
