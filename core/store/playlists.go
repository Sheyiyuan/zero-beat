package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/resource"
)

// Playlist 是一个歌单，Kind 为「remote」（某音源的远端歌单/收藏夹镜像）、
// 「local」、「mixin」或「folder」（本地文件夹，只读）。
// Frozen 只对远端镜像有意义：登录态失效或退出登录后停止刷新，但保留本地曲目，
// 混合歌单对它的引用也不会断。
//
// SyncExcluded 表示「仅本机」：不进同步仓库，同步导入也不删它。本地路径是
// 设备相关的，所以文件夹歌单和引用文件夹歌单的混合歌单必须是仅本机。
type Playlist struct {
	ID           string
	Source       string
	Title        string
	Kind         string
	RemoteID     string
	Count        int
	Frozen       bool
	SyncExcluded bool
	RootPath     string // folder 歌单的绝对路径，其他类型为空
	ScanStatus   string // ok / missing / error，仅 folder
	ScanError    string
	ScannedAt    int64
	CreatedAt    int64
}

// SyncExcludedPlaylistKinds 是允许「仅本机」的歌单类型；远端镜像始终参与同步。
const (
	PlaylistKindRemote = "remote"
	PlaylistKindLocal  = "local"
	PlaylistKindMixin  = "mixin"
	PlaylistKindFolder = "folder"

	// FolderPlaylistPrefix 是文件夹歌单的 ID 前缀。
	FolderPlaylistPrefix = "folder-"
)

// EnsurePlaylist 确保歌单存在（按 ID 幂等）。重新导入或登录后补齐远端歌单时
// 会顺带解冻，让镜像恢复刷新。
func (s *Store) EnsurePlaylist(p Playlist) (Playlist, error) {
	if p.ID == "" {
		return Playlist{}, fmt.Errorf("store: 歌单缺少 ID")
	}
	if p.Kind == "" {
		p.Kind = "local"
	}
	// 在同一个语句内核对归属，禁止另一个音源或远端歌单覆盖已有镜像。
	result, err := s.db.Exec(`
INSERT INTO playlists (id, source, title, kind, remote_id, frozen, created_at) VALUES (?, ?, ?, ?, ?, 0, ?)
ON CONFLICT(id) DO UPDATE SET title = excluded.title, kind = excluded.kind, frozen = 0
WHERE playlists.source = excluded.source AND playlists.remote_id = excluded.remote_id`,
		p.ID, p.Source, p.Title, p.Kind, p.RemoteID, time.Now().Unix())
	if err != nil {
		return Playlist{}, fmt.Errorf("store: 写入歌单: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return Playlist{}, err
	} else if n == 0 {
		return Playlist{}, fmt.Errorf("store: 歌单 ID %q 已被其他歌单占用", p.ID)
	}
	return s.Playlist(p.ID)
}

// CreatePlaylist 新建一个本地歌单（参与同步）。
func (s *Store) CreatePlaylist(title string) (Playlist, error) {
	return s.CreatePlaylistEx(title, false)
}

// CreatePlaylistEx 新建一个本地歌单；syncExcluded 为 true 时是「仅本机」歌单，
// 只有它和文件夹歌单可以容纳本地曲目。
func (s *Store) CreatePlaylistEx(title string, syncExcluded bool) (Playlist, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return Playlist{}, fmt.Errorf("store: 歌单名不能为空")
	}
	id := fmt.Sprintf("local-%d", time.Now().UnixNano())
	if _, err := s.db.Exec(`
INSERT INTO playlists (id, source, title, kind, remote_id, sync_excluded, created_at)
VALUES (?, '', ?, 'local', '', ?, ?)`,
		id, title, boolInt(syncExcluded), time.Now().Unix()); err != nil {
		return Playlist{}, fmt.Errorf("store: 新建歌单: %w", err)
	}
	return s.Playlist(id)
}

// CreateFolderPlaylist 新建一个文件夹歌单：只读、仅本机，内容由扫描物化。
// 标题默认取目录名，用户可以随后改名。
func (s *Store) CreateFolderPlaylist(title, rootPath string) (Playlist, error) {
	rootPath = strings.TrimSpace(rootPath)
	if rootPath == "" {
		return Playlist{}, fmt.Errorf("store: 文件夹路径不能为空")
	}
	if !resource.Valid(rootPath) {
		return Playlist{}, fmt.Errorf("store: 文件夹路径必须是绝对路径")
	}
	rootPath = resource.Clean(rootPath)
	if title = strings.TrimSpace(title); title == "" {
		title = filepath.Base(rootPath)
	}
	id := fmt.Sprintf("%s%d", FolderPlaylistPrefix, time.Now().UnixNano())
	if _, err := s.db.Exec(`
INSERT INTO playlists (id, source, title, kind, remote_id, sync_excluded, root_path, created_at)
VALUES (?, '', ?, 'folder', '', 1, ?, ?)`,
		id, title, rootPath, time.Now().Unix()); err != nil {
		return Playlist{}, fmt.Errorf("store: 新建文件夹歌单: %w", err)
	}
	return s.Playlist(id)
}

// RenamePlaylist 重命名非远端歌单；远端收藏夹镜像不允许改名。
func (s *Store) RenamePlaylist(id, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return fmt.Errorf("store: 歌单名不能为空")
	}
	p, err := s.Playlist(id)
	if err != nil {
		return err
	}
	if !IsEditableKind(p.Kind) {
		return fmt.Errorf("store: 只有本地、混合或文件夹歌单可以重命名")
	}
	if _, err := s.db.Exec(`UPDATE playlists SET title = ? WHERE id = ?`, title, id); err != nil {
		return fmt.Errorf("store: 重命名歌单: %w", err)
	}
	return nil
}

// IsEditableKind 判断歌单类型是否允许改名/删除等本机操作；远端镜像由平台决定。
func IsEditableKind(kind string) bool {
	switch kind {
	case PlaylistKindLocal, PlaylistKindMixin, PlaylistKindFolder:
		return true
	}
	return false
}

// IsReadOnlyKind 判断歌单内容是否只读：文件夹歌单的内容来自磁盘扫描。
func IsReadOnlyKind(kind string) bool { return kind == PlaylistKindFolder }

// DeletePlaylist 删除本机新建的歌单及其条目；远端歌单不可删除。
// 删除文件夹歌单只删索引，不碰音频文件，也保留 songs 行与注释。
func (s *Store) DeletePlaylist(id string) error {
	p, err := s.Playlist(id)
	if err != nil {
		return err
	}
	if !IsEditableKind(p.Kind) {
		return fmt.Errorf("store: 远端歌单不能删除")
	}
	referenced, err := s.IsReferenced(id)
	if err != nil {
		return err
	}
	if referenced {
		return fmt.Errorf("store: 歌单被其他混合歌单引用，先移除引用")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: 开启事务: %w", err)
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM playlist_items WHERE playlist_id = ?`,
		`DELETE FROM playlist_refs WHERE playlist_id = ?`,
		`DELETE FROM playlist_excludes WHERE playlist_id = ?`,
		`DELETE FROM library_files WHERE playlist_id = ?`,
		`DELETE FROM playlists WHERE id = ?`,
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return fmt.Errorf("store: 删除歌单: %w", err)
		}
	}
	return tx.Commit()
}

// IsReferenced 判断歌单是否被其他混合歌单引用。
func (s *Store) IsReferenced(id string) (bool, error) {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM playlist_refs WHERE ref_id = ?`, id).Scan(&n); err != nil {
		return false, fmt.Errorf("store: 读取歌单引用: %w", err)
	}
	return n > 0, nil
}

// UnlockPlaylist 把同步歌单解锁为本地歌单：保留 ID 与全部曲目，断开远端同步。
func (s *Store) UnlockPlaylist(id string) (Playlist, error) {
	p, err := s.Playlist(id)
	if err != nil {
		return Playlist{}, err
	}
	if p.Kind != "remote" {
		return Playlist{}, fmt.Errorf("store: 只有同步歌单可以解锁")
	}
	if _, err := s.db.Exec(`UPDATE playlists SET kind = 'local', source = '', remote_id = '', frozen = 0 WHERE id = ?`, id); err != nil {
		return Playlist{}, fmt.Errorf("store: 解锁歌单: %w", err)
	}
	return s.Playlist(id)
}

// Playlist 按 ID 取歌单（带曲目数；混合歌单为展开后的去重数量）。
func (s *Store) Playlist(id string) (Playlist, error) {
	row := s.db.QueryRow(`
SELECT p.id, p.source, p.title, p.kind, p.remote_id, p.frozen, p.created_at,
       p.sync_excluded, p.root_path, p.scan_status, p.scan_error, p.scanned_at,
       (SELECT COUNT(*) FROM playlist_items i WHERE i.playlist_id = p.id
         AND NOT EXISTS (SELECT 1 FROM playlist_excludes e WHERE e.playlist_id = i.playlist_id AND e.song_id = i.song_id))
FROM playlists p WHERE p.id = ?`, id)
	var p Playlist
	err := row.Scan(&p.ID, &p.Source, &p.Title, &p.Kind, &p.RemoteID, &p.Frozen, &p.CreatedAt,
		&p.SyncExcluded, &p.RootPath, &p.ScanStatus, &p.ScanError, &p.ScannedAt, &p.Count)
	if errors.Is(err, sql.ErrNoRows) {
		return Playlist{}, ErrNotFound
	}
	if err != nil {
		return Playlist{}, fmt.Errorf("store: 读歌单: %w", err)
	}
	if p.Kind == "mixin" {
		songs, err := s.mixinSongs(p)
		if err != nil {
			return Playlist{}, err
		}
		p.Count = len(songs)
	}
	return p, nil
}

// ListPlaylists 列出全部歌单，远端在前、混合次之、本地最后。
func (s *Store) ListPlaylists() ([]Playlist, error) {
	rows, err := s.db.Query(`
SELECT p.id, p.source, p.title, p.kind, p.remote_id, p.frozen, p.created_at,
       p.sync_excluded, p.root_path, p.scan_status, p.scan_error, p.scanned_at,
       (SELECT COUNT(*) FROM playlist_items i WHERE i.playlist_id = p.id
         AND NOT EXISTS (SELECT 1 FROM playlist_excludes e WHERE e.playlist_id = i.playlist_id AND e.song_id = i.song_id))
FROM playlists p
ORDER BY CASE p.kind WHEN 'remote' THEN 0 WHEN 'mixin' THEN 1 ELSE 2 END, p.created_at`)
	if err != nil {
		return nil, fmt.Errorf("store: 列出歌单: %w", err)
	}
	var out []Playlist
	for rows.Next() {
		var p Playlist
		if err := rows.Scan(&p.ID, &p.Source, &p.Title, &p.Kind, &p.RemoteID, &p.Frozen, &p.CreatedAt,
			&p.SyncExcluded, &p.RootPath, &p.ScanStatus, &p.ScanError, &p.ScannedAt, &p.Count); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	// 单连接 SQLite：先读完列表并关闭 rows，再计算混合歌单的展开数量。
	for i := range out {
		if out[i].Kind != "mixin" {
			continue
		}
		songs, err := s.mixinSongs(out[i])
		if err != nil {
			return nil, err
		}
		out[i].Count = len(songs)
	}
	return out, nil
}

// AddSongToPlaylist 把歌曲追加到歌单末尾（重复加入会移到末尾）。
// 文件夹歌单只读；本地曲目只能进入仅本机歌单，否则同步会把设备相关数据带出去。
func (s *Store) AddSongToPlaylist(playlistID string, song Song) error {
	p, err := s.Playlist(playlistID)
	if err != nil {
		return err
	}
	if IsReadOnlyKind(p.Kind) {
		return fmt.Errorf("store: 文件夹歌单只读，不能手动加歌")
	}
	if song.Source == "local" && !p.SyncExcluded {
		return fmt.Errorf("store: 本地曲目只能加入仅本机歌单")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: 开启事务: %w", err)
	}
	defer tx.Rollback()
	stored, addedUnix, err := upsertSongTx(tx, song, time.Now())
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM playlist_excludes WHERE playlist_id = ? AND song_id = ?`, playlistID, stored.ID); err != nil {
		return fmt.Errorf("store: 取消歌单隐藏: %w", err)
	}
	var maxPos sql.NullInt64
	if err := tx.QueryRow(`SELECT MAX(position) FROM playlist_items WHERE playlist_id = ?`, playlistID).Scan(&maxPos); err != nil {
		return fmt.Errorf("store: 读取歌单位置: %w", err)
	}
	pos := int(maxPos.Int64) + 1
	if _, err := tx.Exec(`
INSERT INTO playlist_items (playlist_id, song_id, position, added_at) VALUES (?, ?, ?, ?)
ON CONFLICT(playlist_id, song_id) DO UPDATE SET position = excluded.position`,
		playlistID, stored.ID, pos, addedUnix); err != nil {
		return fmt.Errorf("store: 加入歌单: %w", err)
	}
	return tx.Commit()
}

// RemoveSongFromPlaylist 从歌单移除一首歌；混合歌单中的继承曲目用 exclusion 隐藏，不修改源歌单。
func (s *Store) RemoveSongFromPlaylist(playlistID, songID string) error {
	p, err := s.Playlist(playlistID)
	if err != nil {
		return err
	}
	if IsReadOnlyKind(p.Kind) {
		return fmt.Errorf("store: 文件夹歌单只读，不能手动删歌")
	}
	if p.Kind != "mixin" {
		if _, err := s.db.Exec(`DELETE FROM playlist_items WHERE playlist_id = ? AND song_id = ?`, playlistID, songID); err != nil {
			return fmt.Errorf("store: 移除歌曲: %w", err)
		}
		return nil
	}
	var inherited int
	if err := s.db.QueryRow(`
SELECT COUNT(*) FROM playlist_items i
WHERE i.song_id = ? AND i.playlist_id IN (SELECT ref_id FROM playlist_refs WHERE playlist_id = ?)`,
		songID, playlistID).Scan(&inherited); err != nil {
		return fmt.Errorf("store: 检查继承曲目: %w", err)
	}
	if _, err := s.db.Exec(`DELETE FROM playlist_items WHERE playlist_id = ? AND song_id = ?`, playlistID, songID); err != nil {
		return fmt.Errorf("store: 移除歌曲: %w", err)
	}
	if inherited > 0 {
		if _, err := s.db.Exec(`INSERT OR IGNORE INTO playlist_excludes (playlist_id, song_id) VALUES (?, ?)`, playlistID, songID); err != nil {
			return fmt.Errorf("store: 隐藏继承曲目: %w", err)
		}
	}
	return nil
}

// PlaylistSongs 按顺序返回歌单内的歌曲；混合歌单实时展开引用。
func (s *Store) PlaylistSongs(playlistID string) ([]Song, error) {
	p, err := s.Playlist(playlistID)
	if err != nil {
		return nil, err
	}
	return s.playlistSongsFor(p)
}

func (s *Store) playlistSongsFor(p Playlist) ([]Song, error) {
	if p.Kind == "mixin" {
		return s.mixinSongs(p)
	}
	return s.rawPlaylistSongs(p.ID)
}

const playlistSongQuery = `
SELECT ` + songColumns + `, s.added_at
FROM playlist_items i JOIN songs s ON s.id = i.song_id
WHERE i.playlist_id = ?
  AND NOT EXISTS (SELECT 1 FROM playlist_excludes e WHERE e.playlist_id = i.playlist_id AND e.song_id = i.song_id)
ORDER BY i.position`

func (s *Store) rawPlaylistSongs(playlistID string) ([]Song, error) {
	rows, err := s.db.Query(playlistSongQuery, playlistID)
	if err != nil {
		return nil, fmt.Errorf("store: 读歌单歌曲: %w", err)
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

// CountPlaylistSongs 返回歌单自身可见条目数，不展开混合歌单。
func (s *Store) CountPlaylistSongs(playlistID string) (int, error) {
	var n int
	err := s.db.QueryRow(`
SELECT COUNT(*) FROM playlist_items i JOIN songs s ON s.id = i.song_id
WHERE i.playlist_id = ?
  AND NOT EXISTS (SELECT 1 FROM playlist_excludes e WHERE e.playlist_id = i.playlist_id AND e.song_id = i.song_id)`, playlistID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: 统计歌单曲目: %w", err)
	}
	return n, nil
}

// PlaylistSongsPage 按歌单顺序返回一页曲目。limit <= 0 时返回空列表。
func (s *Store) PlaylistSongsPage(playlistID string, offset, limit int) ([]Song, error) {
	if limit <= 0 {
		return []Song{}, nil
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.Query(playlistSongQuery+` LIMIT ? OFFSET ?`, playlistID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("store: 读歌单歌曲: %w", err)
	}
	out := []Song{}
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

// ReplacePlaylistSongs 用一个完整列表替换歌单内容（用于远端收藏夹镜像同步）。
// 严禁清空 playlist_excludes，并自动保留同视频已解锁的额外分 P（Page > 1）。
func (s *Store) ReplacePlaylistSongs(playlistID string, songs []Song) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: 开启事务: %w", err)
	}
	defer tx.Rollback()

	extraParts, err := loadExtraPartsTx(tx, playlistID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM playlist_items WHERE playlist_id = ?`, playlistID); err != nil {
		return fmt.Errorf("store: 清空歌单: %w", err)
	}
	incomingIDs := make(map[string]bool, len(songs))
	for _, raw := range songs {
		incomingIDs[NormalizeSong(raw).ID] = true
	}
	now := time.Now()
	inserted := make(map[string]bool, len(songs))
	attachedVideo := make(map[videoPartKey]bool)
	pos := 1
	for _, raw := range songs {
		song, addedUnix, err := upsertSongTx(tx, raw, now)
		if err != nil {
			return err
		}
		if !inserted[song.ID] {
			inserted[song.ID] = true
			if _, err := tx.Exec(`INSERT INTO playlist_items (playlist_id, song_id, position, added_at) VALUES (?, ?, ?, ?)`,
				playlistID, song.ID, pos, addedUnix); err != nil {
				return fmt.Errorf("store: 写入歌单项: %w", err)
			}
			pos++
		}
		key := videoPartKey{source: song.Source, externalID: song.ExternalID()}
		if song.Page == 1 && !attachedVideo[key] {
			attachedVideo[key] = true
			for _, extra := range extraParts[key] {
				if incomingIDs[extra.songID] || inserted[extra.songID] {
					continue
				}
				inserted[extra.songID] = true
				if _, err := tx.Exec(`INSERT INTO playlist_items (playlist_id, song_id, position, added_at) VALUES (?, ?, ?, ?)`,
					playlistID, extra.songID, pos, extra.addedAt); err != nil {
					return fmt.Errorf("store: 保留分 P 歌单项: %w", err)
				}
				pos++
			}
		}
	}
	return tx.Commit()
}

// DeleteRemotePlaylists 清空所有远端收藏夹镜像及其条目；只给显式清理用。
// 退出登录不再删镜像，而是按音源冻结（见 FreezeRemotePlaylistsBySource）。
func (s *Store) DeleteRemotePlaylists() error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: 开启事务: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM playlist_refs WHERE ref_id IN (SELECT id FROM playlists WHERE kind = 'remote')`); err != nil {
		return fmt.Errorf("store: 删除远端歌单引用: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM playlist_excludes WHERE playlist_id IN (SELECT id FROM playlists WHERE kind = 'remote')`); err != nil {
		return fmt.Errorf("store: 删除远端歌单隐藏项: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM playlist_items WHERE playlist_id IN (SELECT id FROM playlists WHERE kind = 'remote')`); err != nil {
		return fmt.Errorf("store: 删除远端歌单条目: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM playlists WHERE kind = 'remote'`); err != nil {
		return fmt.Errorf("store: 删除远端歌单: %w", err)
	}
	return tx.Commit()
}

// CleanRemotePlaylistsOnce 是一次性维护：清空所有远端歌单镜像，保留本地歌单。
// marker 已存在时直接返回 false，因此升级后只清一次。
func (s *Store) CleanRemotePlaylistsOnce(marker string) (bool, error) {
	if marker == "" || s.Setting(marker, "") == "1" {
		return false, nil
	}
	if err := s.DeleteRemotePlaylists(); err != nil {
		return false, err
	}
	if err := s.SetSetting(marker, "1"); err != nil {
		return false, err
	}
	return true, nil
}

// FreezeRemotePlaylistsBySource 冻结某音源的远端歌单镜像：保留歌单、曲目、
// 隐藏项与混合歌单引用，只停止刷新。登录态过期或用户退出登录时调用。
func (s *Store) FreezeRemotePlaylistsBySource(source string) (int, error) {
	return s.setSourcePlaylistsFrozen(source, true)
}

// UnfreezeRemotePlaylistsBySource 解冻某音源的远端歌单镜像，重新登录后调用。
func (s *Store) UnfreezeRemotePlaylistsBySource(source string) (int, error) {
	return s.setSourcePlaylistsFrozen(source, false)
}

func (s *Store) unfreezeSource(source string) {
	_, _ = s.setSourcePlaylistsFrozen(source, false)
}

func (s *Store) setSourcePlaylistsFrozen(source string, frozen bool) (int, error) {
	value := 0
	if frozen {
		value = 1
	}
	res, err := s.db.Exec(`UPDATE playlists SET frozen = ? WHERE kind = 'remote' AND source = ? AND frozen <> ?`,
		value, source, value)
	if err != nil {
		return 0, fmt.Errorf("store: 更新歌单冻结状态: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: 读取冻结数量: %w", err)
	}
	return int(n), nil
}

// DeleteRemotePlaylistsBySource 显式清空指定音源的远端歌单镜像。
// 退出登录不走这里：那会连同混合歌单的引用一起删掉，改为冻结。
func (s *Store) DeleteRemotePlaylistsBySource(source string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: 开启事务: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM playlist_refs WHERE ref_id IN
		(SELECT id FROM playlists WHERE kind = 'remote' AND source = ?)`, source); err != nil {
		return fmt.Errorf("store: 删除远端歌单引用: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM playlist_excludes WHERE playlist_id IN
		(SELECT id FROM playlists WHERE kind = 'remote' AND source = ?)`, source); err != nil {
		return fmt.Errorf("store: 删除远端歌单隐藏项: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM playlist_items WHERE playlist_id IN
		(SELECT id FROM playlists WHERE kind = 'remote' AND source = ?)`, source); err != nil {
		return fmt.Errorf("store: 删除远端歌单条目: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM playlists WHERE kind = 'remote' AND source = ?`, source); err != nil {
		return fmt.Errorf("store: 删除远端歌单: %w", err)
	}
	return tx.Commit()
}
