package store

import (
	"database/sql"
	"fmt"
	"time"
)

// PlaylistSongIDs 按 position 升序返回歌单内 song_id 列表。
func (s *Store) PlaylistSongIDs(playlistID string) ([]string, error) {
	rows, err := s.db.Query(`SELECT song_id FROM playlist_items WHERE playlist_id = ? ORDER BY position ASC`, playlistID)
	if err != nil {
		return nil, fmt.Errorf("store: 读取歌单曲目 ID: %w", err)
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("store: 解析歌单曲目 ID: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: 遍历歌单曲目 ID: %w", err)
	}
	return out, nil
}

// MergeRemotePlaylistPrefix 在单事务内对 prefix 执行歌曲 upsert（不覆写用户别名），
// 将 prefix 去重后排在最前，原有其余曲目按原序接在后面，重写 position 为 0..N-1，返回最终总曲目数。
func (s *Store) MergeRemotePlaylistPrefix(playlistID string, prefix []Song) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("store: 开启事务: %w", err)
	}
	defer tx.Rollback()

	type itemEntry struct {
		songID  string
		addedAt int64
	}
	rows, err := tx.Query(`SELECT song_id, added_at FROM playlist_items WHERE playlist_id = ? ORDER BY position ASC`, playlistID)
	if err != nil {
		return 0, fmt.Errorf("store: 读取原歌单条目: %w", err)
	}
	existing := make([]itemEntry, 0)
	existingAdded := make(map[string]int64)
	for rows.Next() {
		var it itemEntry
		if err := rows.Scan(&it.songID, &it.addedAt); err != nil {
			rows.Close()
			return 0, fmt.Errorf("store: 解析原歌单条目: %w", err)
		}
		existing = append(existing, it)
		existingAdded[it.songID] = it.addedAt
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, fmt.Errorf("store: 遍历原歌单条目: %w", err)
	}
	rows.Close()

	now := time.Now()
	seen := make(map[string]bool, len(prefix)+len(existing))
	ordered := make([]itemEntry, 0, len(prefix)+len(existing))
	for _, raw := range prefix {
		song, addedUnix, err := upsertSongTx(tx, raw, now)
		if err != nil {
			return 0, err
		}
		if seen[song.ID] {
			continue
		}
		seen[song.ID] = true
		if oldAdded, ok := existingAdded[song.ID]; ok && raw.AddedAt.IsZero() {
			addedUnix = oldAdded
		}
		ordered = append(ordered, itemEntry{songID: song.ID, addedAt: addedUnix})
	}
	for _, old := range existing {
		if seen[old.songID] {
			continue
		}
		seen[old.songID] = true
		ordered = append(ordered, old)
	}

	if _, err := tx.Exec(`DELETE FROM playlist_items WHERE playlist_id = ?`, playlistID); err != nil {
		return 0, fmt.Errorf("store: 重写歌单条目: %w", err)
	}
	for i, it := range ordered {
		if _, err := tx.Exec(`INSERT INTO playlist_items (playlist_id, song_id, position, added_at) VALUES (?, ?, ?, ?)`,
			playlistID, it.songID, i, it.addedAt); err != nil {
			return 0, fmt.Errorf("store: 写入歌单项: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(ordered), nil
}

// AppendRemotePlaylistSongs 在单事务内对 pageSongs 执行歌曲 upsert（不覆写用户别名），
// 过滤掉已在 playlist_items 中的 song_id，按序追加到当前最大 position 之后，返回最终总曲目数。
func (s *Store) AppendRemotePlaylistSongs(playlistID string, pageSongs []Song) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("store: 开启事务: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.Query(`SELECT song_id, position FROM playlist_items WHERE playlist_id = ? ORDER BY position ASC`, playlistID)
	if err != nil {
		return 0, fmt.Errorf("store: 读取歌单条目: %w", err)
	}
	existing := make(map[string]bool)
	hasItems := false
	maxPos := -1
	total := 0
	for rows.Next() {
		var (
			id  string
			pos int
		)
		if err := rows.Scan(&id, &pos); err != nil {
			rows.Close()
			return 0, fmt.Errorf("store: 解析歌单条目: %w", err)
		}
		existing[id] = true
		if !hasItems || pos > maxPos {
			maxPos = pos
			hasItems = true
		}
		total++
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, fmt.Errorf("store: 遍历歌单条目: %w", err)
	}
	rows.Close()

	nextPos := 0
	if hasItems {
		nextPos = maxPos + 1
	}
	now := time.Now()
	for _, raw := range pageSongs {
		song, addedUnix, err := upsertSongTx(tx, raw, now)
		if err != nil {
			return 0, err
		}
		if existing[song.ID] {
			continue
		}
		existing[song.ID] = true
		if _, err := tx.Exec(`INSERT INTO playlist_items (playlist_id, song_id, position, added_at) VALUES (?, ?, ?, ?)`,
			playlistID, song.ID, nextPos, addedUnix); err != nil {
			return 0, fmt.Errorf("store: 追加歌单项: %w", err)
		}
		nextPos++
		total++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return total, nil
}

func upsertSongTx(tx *sql.Tx, song Song, fallbackAdded time.Time) (Song, int64, error) {
	song = NormalizeSong(song)
	if song.Source == "" || song.ExternalID() == "" {
		return Song{}, 0, fmt.Errorf("store: 歌曲缺少来源或外部 ID")
	}
	added := song.AddedAt
	if added.IsZero() {
		added = fallbackAdded
	}
	addedUnix := added.Unix()
	if _, err := tx.Exec(`
INSERT INTO songs (id, source, remote_id, bvid, page, cid, title, artist, album, duration, cover, added_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(source, remote_id, page) DO UPDATE SET
	title = excluded.title,
	artist = excluded.artist,
	album = excluded.album,
	duration = excluded.duration,
	cover = excluded.cover,
	bvid = CASE WHEN excluded.bvid <> '' THEN excluded.bvid ELSE songs.bvid END,
	cid = CASE WHEN excluded.cid > 0 THEN excluded.cid ELSE songs.cid END`,
		song.ID, song.Source, song.RemoteID, song.BVID, song.Page, song.CID, song.Title,
		song.Artist, song.Album, song.Duration, song.Cover, addedUnix); err != nil {
		return Song{}, 0, fmt.Errorf("store: 写入歌曲: %w", err)
	}
	return song, addedUnix, nil
}
