package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// ManagedPlaylistSong 是歌单管理视图中的底层曲目记录，包含隐藏与继承标记。
type ManagedPlaylistSong struct {
	Song      Song
	Hidden    bool
	Inherited bool
}

type videoPartKey struct {
	source     string
	externalID string
}

type extraPartItem struct {
	songID  string
	page    int
	addedAt int64
}

func loadExtraPartsTx(tx *sql.Tx, playlistID string) (map[videoPartKey][]extraPartItem, error) {
	rows, err := tx.Query(`
SELECT i.song_id, s.source, s.remote_id, s.bvid, s.page, i.added_at
FROM playlist_items i JOIN songs s ON s.id = i.song_id
WHERE i.playlist_id = ? AND s.page > 1
ORDER BY s.page ASC, i.position ASC`, playlistID)
	if err != nil {
		return nil, fmt.Errorf("store: 读取已解锁分 P: %w", err)
	}
	defer rows.Close()
	out := make(map[videoPartKey][]extraPartItem)
	for rows.Next() {
		var (
			songID, src, remoteID, bvid string
			page                        int
			addedAt                     int64
		)
		if err := rows.Scan(&songID, &src, &remoteID, &bvid, &page, &addedAt); err != nil {
			return nil, err
		}
		extID := remoteID
		if extID == "" {
			extID = bvid
		}
		if src == "" || extID == "" {
			continue
		}
		key := videoPartKey{source: src, externalID: extID}
		out[key] = append(out[key], extraPartItem{songID: songID, page: page, addedAt: addedAt})
	}
	return out, rows.Err()
}

// HidePlaylistSong 在任意歌单中本地隐藏指定曲目：仅写入 playlist_excludes，不删 playlist_items、绝不回源。
func (s *Store) HidePlaylistSong(playlistID, songID string) error {
	playlistID = strings.TrimSpace(playlistID)
	songID = strings.TrimSpace(songID)
	if playlistID == "" || songID == "" {
		return fmt.Errorf("store: 歌单 ID 与歌曲 ID 不能为空")
	}
	if _, err := s.Playlist(playlistID); err != nil {
		return err
	}
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO playlist_excludes (playlist_id, song_id) VALUES (?, ?)`, playlistID, songID); err != nil {
		return fmt.Errorf("store: 隐藏歌单曲目: %w", err)
	}
	return nil
}

// UnhidePlaylistSong 取消指定歌单中某首曲目的本地隐藏标记。
func (s *Store) UnhidePlaylistSong(playlistID, songID string) error {
	playlistID = strings.TrimSpace(playlistID)
	songID = strings.TrimSpace(songID)
	if playlistID == "" || songID == "" {
		return fmt.Errorf("store: 歌单 ID 与歌曲 ID 不能为空")
	}
	if _, err := s.Playlist(playlistID); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM playlist_excludes WHERE playlist_id = ? AND song_id = ?`, playlistID, songID); err != nil {
		return fmt.Errorf("store: 取消隐藏歌单曲目: %w", err)
	}
	return nil
}

// PlaylistExcludedIDs 返回歌单内全部被隐藏的 song_id（按字典序排序）。
func (s *Store) PlaylistExcludedIDs(playlistID string) ([]string, error) {
	playlistID = strings.TrimSpace(playlistID)
	if playlistID == "" {
		return nil, fmt.Errorf("store: 歌单 ID 不能为空")
	}
	if _, err := s.Playlist(playlistID); err != nil {
		return nil, err
	}
	ids, err := s.playlistExcludes(playlistID)
	if err != nil {
		return nil, err
	}
	if ids == nil {
		return []string{}, nil
	}
	return ids, nil
}

// PlaylistAllSongs 返回歌单全部曲目（含已隐藏项）；混合歌单同样展开所有继承项与自有项并标明状态。
func (s *Store) PlaylistAllSongs(playlistID string) ([]ManagedPlaylistSong, error) {
	p, err := s.Playlist(playlistID)
	if err != nil {
		return nil, err
	}
	excludedList, err := s.playlistExcludes(p.ID)
	if err != nil {
		return nil, err
	}
	excluded := make(map[string]bool, len(excludedList))
	for _, id := range excludedList {
		excluded[id] = true
	}

	if p.Kind != PlaylistKindMixin {
		songs, err := s.unfilteredPlaylistSongs(p.ID)
		if err != nil {
			return nil, err
		}
		out := make([]ManagedPlaylistSong, 0, len(songs))
		for _, song := range songs {
			out = append(out, ManagedPlaylistSong{
				Song:      song,
				Hidden:    excluded[song.ID],
				Inherited: false,
			})
		}
		return out, nil
	}

	refs, err := s.MixinRefs(p.ID)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	out := make([]ManagedPlaylistSong, 0)
	for _, ref := range refs {
		songs, err := s.playlistSongsFor(ref)
		if err != nil {
			return nil, err
		}
		for _, song := range songs {
			if seen[song.ID] {
				continue
			}
			seen[song.ID] = true
			out = append(out, ManagedPlaylistSong{
				Song:      song,
				Hidden:    excluded[song.ID],
				Inherited: true,
			})
		}
	}
	own, err := s.unfilteredPlaylistSongs(p.ID)
	if err != nil {
		return nil, err
	}
	for _, song := range own {
		if seen[song.ID] {
			continue
		}
		seen[song.ID] = true
		out = append(out, ManagedPlaylistSong{
			Song:      song,
			Hidden:    excluded[song.ID],
			Inherited: false,
		})
	}
	return out, nil
}

func (s *Store) unfilteredPlaylistSongs(playlistID string) ([]Song, error) {
	rows, err := s.db.Query(`
SELECT s.id, s.source, s.remote_id, s.bvid, s.page, s.part_count, s.cid, s.title, s.artist, s.album, s.duration, s.cover, s.added_at
FROM playlist_items i JOIN songs s ON s.id = i.song_id
WHERE i.playlist_id = ?
ORDER BY i.position`, playlistID)
	if err != nil {
		return nil, fmt.Errorf("store: 读取全部歌单曲目: %w", err)
	}
	var out []Song
	for rows.Next() {
		song, err := scanSong(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, song)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if err := s.attachCustomTitles(out); err != nil {
		return nil, err
	}
	return out, nil
}

// InsertSongNearParent 解锁多 P 额外分 P 时写入歌曲并尽量紧跟在同视频已有条目后按 page 升序排列，
// 若该曲目已在 playlist_items 中则不重复插入，同时清除其 playlist_excludes 记录。
func (s *Store) InsertSongNearParent(playlistID string, song Song) error {
	p, err := s.Playlist(playlistID)
	if err != nil {
		return err
	}
	if IsReadOnlyKind(p.Kind) {
		return fmt.Errorf("store: 文件夹歌单只读，不能手动加歌")
	}
	song = NormalizeSong(song)
	if song.Source == "local" && !p.SyncExcluded {
		return fmt.Errorf("store: 本地曲目只能加入仅本机歌单")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: 开启事务: %w", err)
	}
	defer tx.Rollback()

	now := time.Now()
	stored, addedUnix, err := upsertSongTx(tx, song, now)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM playlist_excludes WHERE playlist_id = ? AND song_id = ?`, playlistID, stored.ID); err != nil {
		return fmt.Errorf("store: 取消歌单隐藏: %w", err)
	}

	type existingItem struct {
		songID     string
		source     string
		externalID string
		page       int
		addedAt    int64
	}
	rows, err := tx.Query(`
SELECT i.song_id, s.source, s.remote_id, s.bvid, s.page, i.added_at
FROM playlist_items i JOIN songs s ON s.id = i.song_id
WHERE i.playlist_id = ?
ORDER BY i.position ASC`, playlistID)
	if err != nil {
		return fmt.Errorf("store: 读取歌单条目: %w", err)
	}
	var items []existingItem
	exists := false
	for rows.Next() {
		var (
			it             existingItem
			remoteID, bvid string
		)
		if err := rows.Scan(&it.songID, &it.source, &remoteID, &bvid, &it.page, &it.addedAt); err != nil {
			rows.Close()
			return err
		}
		if remoteID != "" {
			it.externalID = remoteID
		} else {
			it.externalID = bvid
		}
		if it.songID == stored.ID {
			exists = true
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	if exists {
		return tx.Commit()
	}

	targetExt := stored.ExternalID()
	insertAt := len(items)
	firstMatch := -1
	lastLower := -1
	for i, it := range items {
		if it.source != stored.Source || it.externalID != targetExt {
			continue
		}
		if firstMatch < 0 {
			firstMatch = i
		}
		if it.page < stored.Page {
			lastLower = i
		}
	}
	switch {
	case lastLower >= 0:
		insertAt = lastLower + 1
	case firstMatch >= 0:
		insertAt = firstMatch
	}

	newItem := existingItem{
		songID:     stored.ID,
		source:     stored.Source,
		externalID: targetExt,
		page:       stored.Page,
		addedAt:    addedUnix,
	}
	ordered := make([]existingItem, 0, len(items)+1)
	ordered = append(ordered, items[:insertAt]...)
	ordered = append(ordered, newItem)
	ordered = append(ordered, items[insertAt:]...)

	if _, err := tx.Exec(`DELETE FROM playlist_items WHERE playlist_id = ?`, playlistID); err != nil {
		return fmt.Errorf("store: 重写歌单条目: %w", err)
	}
	for i, it := range ordered {
		if _, err := tx.Exec(`INSERT INTO playlist_items (playlist_id, song_id, position, added_at) VALUES (?, ?, ?, ?)`,
			playlistID, it.songID, i+1, it.addedAt); err != nil {
			return fmt.Errorf("store: 写入歌单项: %w", err)
		}
	}
	return tx.Commit()
}
