package store

import (
	"fmt"
	"strings"
)

// RenameRemotePlaylistTitle 更新已确认云端重命名的远端歌单本地镜像标题。
// 不影响 RenamePlaylist 对本地/混合/文件夹歌单的校验契约。
func (s *Store) RenameRemotePlaylistTitle(playlistID, title string) error {
	playlistID = strings.TrimSpace(playlistID)
	title = strings.TrimSpace(title)
	if playlistID == "" {
		return fmt.Errorf("store: 歌单 ID 不能为空")
	}
	if title == "" {
		return fmt.Errorf("store: 歌单名不能为空")
	}
	p, err := s.Playlist(playlistID)
	if err != nil {
		return err
	}
	if p.Kind != PlaylistKindRemote {
		return fmt.Errorf("store: 只有远端歌单可以同步更新标题")
	}
	if _, err := s.db.Exec(`UPDATE playlists SET title = ? WHERE id = ? AND kind = 'remote'`, title, p.ID); err != nil {
		return fmt.Errorf("store: 更新远端歌单标题: %w", err)
	}
	return nil
}

// RemoveRemoteMirrorSong 在云端移出歌曲成功后，同步清理远端镜像中的曲目与隐藏标记。
func (s *Store) RemoveRemoteMirrorSong(playlistID, songID string) error {
	playlistID = strings.TrimSpace(playlistID)
	songID = strings.TrimSpace(songID)
	if playlistID == "" || songID == "" {
		return fmt.Errorf("store: 歌单 ID 与歌曲 ID 不能为空")
	}
	p, err := s.Playlist(playlistID)
	if err != nil {
		return err
	}
	if p.Kind != PlaylistKindRemote {
		return fmt.Errorf("store: 只有远端歌单支持清理镜像曲目")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: 开启事务: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM playlist_items WHERE playlist_id = ? AND song_id = ?`, p.ID, songID); err != nil {
		return fmt.Errorf("store: 移除远端镜像曲目: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM playlist_excludes WHERE playlist_id = ? AND song_id = ?`, p.ID, songID); err != nil {
		return fmt.Errorf("store: 清理远端镜像隐藏标记: %w", err)
	}
	return tx.Commit()
}

// RemotePlaylistIDs 返回匹配 (source, remoteID) 的全部远端歌单本地 ID。
func (s *Store) RemotePlaylistIDs(source, remoteID string) ([]string, error) {
	source = strings.TrimSpace(source)
	remoteID = strings.TrimSpace(remoteID)
	if source == "" || remoteID == "" {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT id FROM playlists WHERE kind = 'remote' AND source = ? AND remote_id = ?`, source, remoteID)
	if err != nil {
		return nil, fmt.Errorf("store: 查询远端镜像歌单: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
