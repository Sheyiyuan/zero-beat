package store

import (
	"database/sql"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"
)

// SampleSongs 从全库（playlistID 为空）或指定歌单（兼容 local/remote/folder/mixin）
// 中随机抽样最多 limit 首曲目，返回抽样结果与候选池总数。
func (s *Store) SampleSongs(playlistID string, limit int) ([]Song, int, error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > 200 {
		limit = 200
	}
	playlistID = strings.TrimSpace(playlistID)
	if playlistID == "" {
		var total int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM songs`).Scan(&total); err != nil {
			return nil, 0, fmt.Errorf("store: 统计曲库总数: %w", err)
		}
		if total == 0 {
			return nil, 0, nil
		}
		rows, err := s.db.Query(`
			SELECT id, source, remote_id, bvid, page, part_count, cid, title, artist, album, duration, cover, added_at
			FROM songs
			ORDER BY RANDOM()
			LIMIT ?`, limit)
		if err != nil {
			return nil, 0, fmt.Errorf("store: 随机抽样曲库: %w", err)
		}
		songs, err := scanSampleSongs(rows)
		rows.Close()
		if err != nil {
			return nil, 0, err
		}
		if err := s.attachCustomTitles(songs); err != nil {
			return nil, 0, err
		}
		return songs, total, nil
	}

	pl, err := s.Playlist(playlistID)
	if err != nil {
		return nil, 0, err
	}
	if pl.Kind != PlaylistKindMixin {
		total, err := s.CountPlaylistSongs(pl.ID)
		if err != nil {
			return nil, 0, err
		}
		if total == 0 {
			return nil, 0, nil
		}
		rows, err := s.db.Query(`
			SELECT s.id, s.source, s.remote_id, s.bvid, s.page, s.part_count, s.cid, s.title, s.artist, s.album, s.duration, s.cover, s.added_at
			FROM playlist_items pi
			JOIN songs s ON s.id = pi.song_id
			WHERE pi.playlist_id = ?
			  AND NOT EXISTS (SELECT 1 FROM playlist_excludes e WHERE e.playlist_id = pi.playlist_id AND e.song_id = pi.song_id)
			ORDER BY RANDOM()
			LIMIT ?`, pl.ID, limit)
		if err != nil {
			return nil, 0, fmt.Errorf("store: 随机抽样歌单: %w", err)
		}
		songs, err := scanSampleSongs(rows)
		rows.Close()
		if err != nil {
			return nil, 0, err
		}
		if err := s.attachCustomTitles(songs); err != nil {
			return nil, 0, err
		}
		return songs, total, nil
	}

	// mixin 歌单展开后在内存中洗牌取前 limit 首。
	all, err := s.PlaylistSongs(pl.ID)
	if err != nil {
		return nil, 0, err
	}
	total := len(all)
	if total == 0 {
		return nil, 0, nil
	}
	rand.Shuffle(total, func(i, j int) {
		all[i], all[j] = all[j], all[i]
	})
	if len(all) > limit {
		all = all[:limit]
	}
	return all, total, nil
}

func scanSampleSongs(rows *sql.Rows) ([]Song, error) {
	var out []Song
	for rows.Next() {
		var s Song
		var added int64
		if err := rows.Scan(&s.ID, &s.Source, &s.RemoteID, &s.BVID, &s.Page, &s.PartCount, &s.CID, &s.Title, &s.Artist, &s.Album, &s.Duration, &s.Cover, &added); err != nil {
			return nil, fmt.Errorf("store: 读取曲目: %w", err)
		}
		if added > 0 {
			s.AddedAt = time.Unix(added, 0)
		}
		out = append(out, NormalizeSong(s))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: 遍历曲目: %w", err)
	}
	return out, nil
}
