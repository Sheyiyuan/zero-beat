package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// CreateMixin 新建一个混合歌单；refIDs 按引用顺序保存。
func (s *Store) CreateMixin(title string, refIDs []string) (Playlist, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return Playlist{}, fmt.Errorf("store: 歌单名不能为空")
	}
	refs, err := s.validateMixinRefs(refIDs)
	if err != nil {
		return Playlist{}, err
	}
	id := fmt.Sprintf("mix-%d", time.Now().UnixNano())
	// 引用里只要有仅本机歌单，新混合歌单就必须也是仅本机的：同步仓库里不能出现
	// 指向 folder 的引用（那边没有这个歌单）。
	syncExcluded := anySyncExcluded(refs)
	tx, err := s.db.Begin()
	if err != nil {
		return Playlist{}, fmt.Errorf("store: 开启事务: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
INSERT INTO playlists (id, source, title, kind, remote_id, sync_excluded, created_at)
VALUES (?, '', ?, 'mixin', '', ?, ?)`,
		id, title, boolInt(syncExcluded), time.Now().Unix()); err != nil {
		return Playlist{}, fmt.Errorf("store: 新建混合歌单: %w", err)
	}
	for i, ref := range refs {
		if _, err := tx.Exec(`INSERT INTO playlist_refs (playlist_id, ref_id, position) VALUES (?, ?, ?)`, id, ref.ID, i); err != nil {
			return Playlist{}, fmt.Errorf("store: 写入歌单引用: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return Playlist{}, err
	}
	return s.Playlist(id)
}

// SetMixinRefs 按给定顺序替换混合歌单的引用列表。
func (s *Store) SetMixinRefs(playlistID string, refIDs []string) error {
	p, err := s.Playlist(playlistID)
	if err != nil {
		return err
	}
	if p.Kind != "mixin" {
		return fmt.Errorf("store: 不是混合歌单")
	}
	refs, err := s.validateMixinRefs(refIDs)
	if err != nil {
		return err
	}
	if err := ensureMixinSyncCompat(p, refs); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: 开启事务: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM playlist_refs WHERE playlist_id = ?`, playlistID); err != nil {
		return fmt.Errorf("store: 清空歌单引用: %w", err)
	}
	for i, ref := range refs {
		if _, err := tx.Exec(`INSERT INTO playlist_refs (playlist_id, ref_id, position) VALUES (?, ?, ?)`, playlistID, ref.ID, i); err != nil {
			return fmt.Errorf("store: 写入歌单引用: %w", err)
		}
	}
	return tx.Commit()
}

// AddMixinRef 往混合歌单追加一个引用；已存在时返回 false，不重复写入。
// 源歌单不能是另一个混合歌单，保持「引用不嵌套」的约束。
func (s *Store) AddMixinRef(playlistID, refID string) (bool, error) {
	playlistID = strings.TrimSpace(playlistID)
	refID = strings.TrimSpace(refID)
	if playlistID == "" || refID == "" {
		return false, fmt.Errorf("store: 歌单 ID 不能为空")
	}
	if playlistID == refID {
		return false, fmt.Errorf("store: 歌单不能引用自己")
	}
	target, err := s.Playlist(playlistID)
	if err != nil {
		return false, err
	}
	if target.Kind != "mixin" {
		return false, fmt.Errorf("store: 只有混合歌单可以添加引用")
	}
	ref, err := s.Playlist(refID)
	if err != nil {
		return false, err
	}
	if ref.Kind == "mixin" {
		return false, fmt.Errorf("store: 混合歌单不能再引用混合歌单")
	}
	if err := ensureMixinSyncCompat(target, []Playlist{ref}); err != nil {
		return false, err
	}
	var exists int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM playlist_refs WHERE playlist_id = ? AND ref_id = ?`, playlistID, refID).Scan(&exists); err != nil {
		return false, fmt.Errorf("store: 检查歌单引用: %w", err)
	}
	if exists > 0 {
		return false, nil
	}
	var maxPos sql.NullInt64
	if err := s.db.QueryRow(`SELECT MAX(position) FROM playlist_refs WHERE playlist_id = ?`, playlistID).Scan(&maxPos); err != nil {
		return false, fmt.Errorf("store: 读取引用位置: %w", err)
	}
	if _, err := s.db.Exec(`INSERT INTO playlist_refs (playlist_id, ref_id, position) VALUES (?, ?, ?)`,
		playlistID, refID, int(maxPos.Int64)+1); err != nil {
		return false, fmt.Errorf("store: 追加歌单引用: %w", err)
	}
	return true, nil
}

// anySyncExcluded 判断引用里是否有仅本机歌单。
func anySyncExcluded(refs []Playlist) bool {
	for _, ref := range refs {
		if ref.SyncExcluded {
			return true
		}
	}
	return false
}

// ensureMixinSyncCompat 拦住「已同步的混合歌单引用仅本机歌单」这条会破坏
// 同步边界的路径：仓库里没有那个歌单，导入时引用会断，导出又会漏掉内容。
// 反过来（仅本机引用仅本机）始终允许。已同步的混合歌单要引用文件夹，只能新建。
func ensureMixinSyncCompat(target Playlist, refs []Playlist) error {
	if target.SyncExcluded {
		return nil
	}
	for _, ref := range refs {
		if ref.SyncExcluded {
			return fmt.Errorf("store: 已同步的混合歌单不能引用仅本机歌单 %q，请新建仅本机混合歌单", ref.Title)
		}
	}
	return nil
}

func (s *Store) validateMixinRefs(refIDs []string) ([]Playlist, error) {
	if len(refIDs) == 0 {
		return nil, fmt.Errorf("store: 混合歌单至少引用一个歌单")
	}
	seen := map[string]bool{}
	refs := make([]Playlist, 0, len(refIDs))
	for _, id := range refIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		p, err := s.Playlist(id)
		if err != nil {
			return nil, fmt.Errorf("store: 读取引用歌单 %q: %w", id, err)
		}
		if p.Kind == "mixin" {
			return nil, fmt.Errorf("store: 混合歌单不能再引用混合歌单")
		}
		refs = append(refs, p)
	}
	if len(refs) == 0 {
		return nil, fmt.Errorf("store: 混合歌单至少引用一个歌单")
	}
	return refs, nil
}

// MixinRefs 按顺序返回混合歌单引用的歌单。
func (s *Store) MixinRefs(playlistID string) ([]Playlist, error) {
	rows, err := s.db.Query(`
SELECT p.id, p.source, p.title, p.kind, p.remote_id, p.frozen, p.created_at,
       p.sync_excluded, p.root_path, p.scan_status, p.scan_error, p.scanned_at,
       (SELECT COUNT(*) FROM playlist_items i WHERE i.playlist_id = p.id
         AND NOT EXISTS (SELECT 1 FROM playlist_excludes e WHERE e.playlist_id = i.playlist_id AND e.song_id = i.song_id))
FROM playlist_refs r JOIN playlists p ON p.id = r.ref_id
WHERE r.playlist_id = ? ORDER BY r.position`, playlistID)
	if err != nil {
		return nil, fmt.Errorf("store: 读取歌单引用: %w", err)
	}
	defer rows.Close()
	var out []Playlist
	for rows.Next() {
		var p Playlist
		if err := rows.Scan(&p.ID, &p.Source, &p.Title, &p.Kind, &p.RemoteID, &p.Frozen, &p.CreatedAt,
			&p.SyncExcluded, &p.RootPath, &p.ScanStatus, &p.ScanError, &p.ScannedAt, &p.Count); err != nil {
			return nil, err
		}
		if p.Kind == "mixin" {
			return nil, fmt.Errorf("store: 混合歌单存在嵌套引用")
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) mixinSongs(p Playlist) ([]Song, error) {
	refs, err := s.MixinRefs(p.ID)
	if err != nil {
		return nil, err
	}
	excluded := map[string]bool{}
	rows, err := s.db.Query(`SELECT song_id FROM playlist_excludes WHERE playlist_id = ?`, p.ID)
	if err != nil {
		return nil, fmt.Errorf("store: 读取歌单隐藏项: %w", err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		excluded[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	out := make([]Song, 0)
	for _, ref := range refs {
		songs, err := s.playlistSongsFor(ref)
		if err != nil {
			return nil, err
		}
		for _, song := range songs {
			if seen[song.ID] || excluded[song.ID] {
				continue
			}
			seen[song.ID] = true
			out = append(out, song)
		}
	}
	own, err := s.rawPlaylistSongs(p.ID)
	if err != nil {
		return nil, err
	}
	for _, song := range own {
		if seen[song.ID] {
			continue
		}
		seen[song.ID] = true
		out = append(out, song)
	}
	return out, nil
}
