package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// LyricCacheEntry 是一首歌在本机的持久化歌词缓存（不进 Git 同步）。
type LyricCacheEntry struct {
	SongID    string
	PlainText string
	SyncedLRC string
	Source    string
	Scope     string
	FetchedAt time.Time
}

// SaveLyricCache 写入或更新一首歌的本机歌词缓存。
func (s *Store) SaveLyricCache(entry LyricCacheEntry) error {
	entry.SongID = strings.TrimSpace(entry.SongID)
	if entry.SongID == "" {
		return fmt.Errorf("store: 歌词缓存缺少歌曲 ID")
	}
	if entry.FetchedAt.IsZero() {
		entry.FetchedAt = time.Now()
	}
	_, err := s.db.Exec(`
INSERT INTO lyric_cache (song_id, plain_text, synced_lrc, source, scope, fetched_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(song_id) DO UPDATE SET
	plain_text = excluded.plain_text,
	synced_lrc = excluded.synced_lrc,
	source     = excluded.source,
	scope      = excluded.scope,
	fetched_at = excluded.fetched_at`,
		entry.SongID, entry.PlainText, entry.SyncedLRC, entry.Source, entry.Scope, entry.FetchedAt.Unix())
	if err != nil {
		return fmt.Errorf("store: 写入歌词缓存: %w", err)
	}
	return nil
}

// GetLyricCache 读取一首歌的本机歌词缓存；不存在时返回 ok=false, err=nil。
func (s *Store) GetLyricCache(songID string) (LyricCacheEntry, bool, error) {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return LyricCacheEntry{}, false, nil
	}
	var (
		entry     LyricCacheEntry
		fetchedAt int64
	)
	err := s.db.QueryRow(`
SELECT song_id, plain_text, synced_lrc, source, scope, fetched_at
FROM lyric_cache WHERE song_id = ?`, songID).Scan(
		&entry.SongID, &entry.PlainText, &entry.SyncedLRC, &entry.Source, &entry.Scope, &fetchedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return LyricCacheEntry{}, false, nil
	}
	if err != nil {
		return LyricCacheEntry{}, false, fmt.Errorf("store: 读取歌词缓存: %w", err)
	}
	if fetchedAt > 0 {
		entry.FetchedAt = time.Unix(fetchedAt, 0)
	}
	return entry, true, nil
}

// DeleteLyricCache 删除一首歌的本机歌词缓存。
func (s *Store) DeleteLyricCache(songID string) error {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return nil
	}
	if _, err := s.db.Exec(`DELETE FROM lyric_cache WHERE song_id = ?`, songID); err != nil {
		return fmt.Errorf("store: 删除歌词缓存: %w", err)
	}
	return nil
}

// CountLyricCache 返回本机已缓存歌词的曲目数量。
func (s *Store) CountLyricCache() (int, error) {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM lyric_cache`).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: 统计歌词缓存: %w", err)
	}
	return n, nil
}
