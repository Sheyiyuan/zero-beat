package store

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// RecentPlayEntry 是「最近播放」查询条目：携带播放汇总、完整歌曲信息（缺失时回退快照）及历史总播次。
type RecentPlayEntry struct {
	PlayRun
	Song        Song   `json:"song"`
	CustomTitle string `json:"custom_title,omitempty"`
	PlayCount   int    `json:"play_count"`
}

// TopSongStat 是听歌统计中的热门歌曲项。
type TopSongStat struct {
	SongID      string `json:"song_id"`
	Title       string `json:"title"`
	CustomTitle string `json:"custom_title,omitempty"`
	Artist      string `json:"artist"`
	Source      string `json:"source"`
	PlayCount   int    `json:"play_count"`
	PlayedMS    int64  `json:"played_ms"`
	Completed   int    `json:"completed"`
}

// TopArtistStat 是听歌统计中的热门歌手/UP 主项。
type TopArtistStat struct {
	Artist    string `json:"artist"`
	PlayCount int    `json:"play_count"`
	PlayedMS  int64  `json:"played_ms"`
}

// ListeningStats 是指定时间窗口内的听歌与行为汇总统计。
type ListeningStats struct {
	SinceMS           int64           `json:"since_ms,omitempty"`
	UntilMS           int64           `json:"until_ms,omitempty"`
	TotalPlays        int             `json:"total_plays"`
	TotalPlayedMS     int64           `json:"total_played_ms"`
	CompletedCount    int             `json:"completed_count"`
	SkippedCount      int             `json:"skipped_count"`
	InterruptedCount  int             `json:"interrupted_count"`
	ReplayCount       int             `json:"replay_count"`
	RepeatOneSwitches int             `json:"repeat_one_switches"`
	UniqueSongs       int             `json:"unique_songs"`
	TopSongs          []TopSongStat   `json:"top_songs"`
	TopArtists        []TopArtistStat `json:"top_artists"`
	BySource          map[string]int  `json:"by_source"`
	ByEventType       map[string]int  `json:"by_event_type"`
}

// ListRecentPlays 返回最近播放记录（联表 songs 与歌名别名，缺失时回退 play_runs 快照）。
// dedupe=true 按 song_id 去重并附带历史总播放次数；dedupe=false 按 started_at DESC 返回完整流水。
func (s *Store) ListRecentPlays(limit, offset int, dedupe bool) ([]RecentPlayEntry, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 1000 {
		limit = 1000
	}
	if offset < 0 {
		offset = 0
	}

	var query string
	if dedupe {
		query = `
WITH ranked AS (
	SELECT r.play_id, r.session_id, r.device_id, r.song_id, r.playlist_id, r.origin,
	       r.started_at, r.ended_at, r.played_ms, r.duration_ms, r.end_reason,
	       r.pause_count, r.replay_count, r.seek_count, r.switched_repeat_one, r.after_restart,
	       r.song_title, r.song_artist, r.song_source,
	       ROW_NUMBER() OVER (PARTITION BY r.song_id ORDER BY r.started_at DESC, r.play_id DESC) AS rn,
	       COUNT(*) OVER (PARTITION BY r.song_id) AS play_count
	FROM play_runs r
)
SELECT rk.play_id, rk.session_id, rk.device_id, rk.song_id, rk.playlist_id, rk.origin,
       rk.started_at, rk.ended_at, rk.played_ms, rk.duration_ms, rk.end_reason,
       rk.pause_count, rk.replay_count, rk.seek_count, rk.switched_repeat_one, rk.after_restart,
       rk.song_title, rk.song_artist, rk.song_source, rk.play_count,
       s.id, s.source, s.remote_id, s.bvid, s.page, s.part_count, s.cid,
       s.title, s.artist, s.album, s.duration, s.cover, s.added_at
FROM ranked rk
LEFT JOIN songs s ON s.id = rk.song_id
WHERE rk.rn = 1
ORDER BY rk.started_at DESC, rk.play_id DESC
LIMIT ? OFFSET ?`
	} else {
		query = `
WITH counts AS (
	SELECT song_id, COUNT(*) AS play_count
	FROM play_runs
	GROUP BY song_id
)
SELECT r.play_id, r.session_id, r.device_id, r.song_id, r.playlist_id, r.origin,
       r.started_at, r.ended_at, r.played_ms, r.duration_ms, r.end_reason,
       r.pause_count, r.replay_count, r.seek_count, r.switched_repeat_one, r.after_restart,
       r.song_title, r.song_artist, r.song_source, COALESCE(c.play_count, 1) AS play_count,
       s.id, s.source, s.remote_id, s.bvid, s.page, s.part_count, s.cid,
       s.title, s.artist, s.album, s.duration, s.cover, s.added_at
FROM play_runs r
LEFT JOIN counts c ON c.song_id = r.song_id
LEFT JOIN songs s ON s.id = r.song_id
ORDER BY r.started_at DESC, r.play_id DESC
LIMIT ? OFFSET ?`
	}

	rows, err := s.db.Query(query, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("store: 查询最近播放: %w", err)
	}
	defer rows.Close()

	entries := make([]RecentPlayEntry, 0)
	songIDs := make([]string, 0)
	for rows.Next() {
		entry, err := scanRecentPlayEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
		songIDs = append(songIDs, entry.SongID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: 遍历最近播放: %w", err)
	}

	titles, err := s.CustomTitles(songIDs)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		if custom, ok := titles[entries[i].SongID]; ok {
			entries[i].CustomTitle = custom
			entries[i].Song.CustomTitle = custom
		}
	}
	return entries, nil
}

func scanRecentPlayEntry(r rowScanner) (RecentPlayEntry, error) {
	var (
		e            RecentPlayEntry
		switchedOne  int
		afterRestart int
		sID          sql.NullString
		sSource      sql.NullString
		sRemoteID    sql.NullString
		sBVID        sql.NullString
		sPage        sql.NullInt64
		sPartCount   sql.NullInt64
		sCID         sql.NullInt64
		sTitle       sql.NullString
		sArtist      sql.NullString
		sAlbum       sql.NullString
		sDuration    sql.NullInt64
		sCover       sql.NullString
		sAddedAt     sql.NullInt64
	)
	err := r.Scan(
		&e.PlayID, &e.SessionID, &e.DeviceID, &e.SongID, &e.PlaylistID, &e.Origin,
		&e.StartedAt, &e.EndedAt, &e.PlayedMS, &e.DurationMS, &e.EndReason,
		&e.PauseCount, &e.ReplayCount, &e.SeekCount, &switchedOne, &afterRestart,
		&e.SongTitle, &e.SongArtist, &e.SongSource, &e.PlayCount,
		&sID, &sSource, &sRemoteID, &sBVID, &sPage, &sPartCount, &sCID,
		&sTitle, &sArtist, &sAlbum, &sDuration, &sCover, &sAddedAt,
	)
	if err != nil {
		return RecentPlayEntry{}, fmt.Errorf("store: 解析最近播放条目: %w", err)
	}
	e.SwitchedRepeatOne = switchedOne != 0
	e.AfterRestart = afterRestart != 0

	if sID.Valid && sID.String != "" {
		e.Song = Song{
			ID:        sID.String,
			Source:    sSource.String,
			RemoteID:  sRemoteID.String,
			BVID:      sBVID.String,
			Page:      int(sPage.Int64),
			PartCount: int(sPartCount.Int64),
			CID:       sCID.Int64,
			Title:     sTitle.String,
			Artist:    sArtist.String,
			Album:     sAlbum.String,
			Duration:  int(sDuration.Int64),
			Cover:     sCover.String,
			AddedAt:   time.Unix(sAddedAt.Int64, 0),
		}
		if e.SongTitle == "" {
			e.SongTitle = e.Song.Title
		}
		if e.SongArtist == "" {
			e.SongArtist = e.Song.Artist
		}
		if e.SongSource == "" {
			e.SongSource = e.Song.Source
		}
	} else {
		e.Song = fallbackSongFromRun(e.PlayRun)
	}
	return e, nil
}

func fallbackSongFromRun(r PlayRun) Song {
	src := r.SongSource
	remoteID := ""
	page := 1
	parts := strings.Split(r.SongID, ":")
	if len(parts) >= 3 {
		if src == "" {
			src = parts[0]
		}
		if p, err := strconv.Atoi(parts[len(parts)-1]); err == nil && p > 0 {
			page = p
		}
		remoteID = strings.Join(parts[1:len(parts)-1], ":")
	} else if len(parts) == 2 {
		if src == "" {
			src = parts[0]
		}
		remoteID = parts[1]
	}
	durSec := 0
	if r.DurationMS > 0 {
		durSec = int(r.DurationMS / 1000)
	}
	return Song{
		ID:       r.SongID,
		Source:   src,
		RemoteID: remoteID,
		Page:     page,
		Title:    r.SongTitle,
		Artist:   r.SongArtist,
		Duration: durSec,
	}
}

// ListeningStats 聚合指定时间窗口内的听歌与操作统计。
func (s *Store) ListeningStats(sinceMS, untilMS int64, topLimit int) (ListeningStats, error) {
	if topLimit <= 0 {
		topLimit = 10
	}
	if topLimit > 200 {
		topLimit = 200
	}
	stats := ListeningStats{
		SinceMS:     sinceMS,
		UntilMS:     untilMS,
		TopSongs:    make([]TopSongStat, 0),
		TopArtists:  make([]TopArtistStat, 0),
		BySource:    make(map[string]int),
		ByEventType: make(map[string]int),
	}

	runWhere, runArgs := buildTimeRangeWhere("started_at", sinceMS, untilMS)
	row := s.db.QueryRow(`
SELECT COUNT(*),
       COALESCE(SUM(played_ms), 0),
       COALESCE(SUM(CASE WHEN end_reason = 'completed' THEN 1 ELSE 0 END), 0),
       COALESCE(SUM(CASE WHEN end_reason = 'skipped' THEN 1 ELSE 0 END), 0),
       COALESCE(SUM(CASE WHEN end_reason = 'interrupted' THEN 1 ELSE 0 END), 0),
       COALESCE(SUM(replay_count), 0),
       COALESCE(SUM(switched_repeat_one), 0),
       COUNT(DISTINCT song_id)
FROM play_runs`+runWhere, runArgs...)
	if err := row.Scan(
		&stats.TotalPlays,
		&stats.TotalPlayedMS,
		&stats.CompletedCount,
		&stats.SkippedCount,
		&stats.InterruptedCount,
		&stats.ReplayCount,
		&stats.RepeatOneSwitches,
		&stats.UniqueSongs,
	); err != nil {
		return ListeningStats{}, fmt.Errorf("store: 统计听歌概览: %w", err)
	}

	if err := s.fillTopSongs(&stats, sinceMS, untilMS, topLimit); err != nil {
		return ListeningStats{}, err
	}
	if err := s.fillTopArtists(&stats, sinceMS, untilMS, topLimit); err != nil {
		return ListeningStats{}, err
	}
	if err := s.fillBySource(&stats, sinceMS, untilMS); err != nil {
		return ListeningStats{}, err
	}
	if err := s.fillByEventType(&stats, sinceMS, untilMS); err != nil {
		return ListeningStats{}, err
	}
	return stats, nil
}

func buildTimeRangeWhere(col string, sinceMS, untilMS int64) (string, []any) {
	var (
		conds []string
		args  []any
	)
	if sinceMS > 0 {
		conds = append(conds, col+" >= ?")
		args = append(args, sinceMS)
	}
	if untilMS > 0 {
		conds = append(conds, col+" <= ?")
		args = append(args, untilMS)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

func (s *Store) fillTopSongs(stats *ListeningStats, sinceMS, untilMS int64, limit int) error {
	where, args := buildTimeRangeWhere("r.started_at", sinceMS, untilMS)
	args = append(args, limit)
	rows, err := s.db.Query(`
SELECT r.song_id,
       COALESCE(NULLIF(MAX(s.title), ''), NULLIF(MAX(r.song_title), ''), '') AS title,
       COALESCE(NULLIF(MAX(s.artist), ''), NULLIF(MAX(r.song_artist), ''), '') AS artist,
       COALESCE(NULLIF(MAX(s.source), ''), NULLIF(MAX(r.song_source), ''), '') AS source,
       COUNT(*) AS play_count,
       COALESCE(SUM(r.played_ms), 0) AS played_ms,
       COALESCE(SUM(CASE WHEN r.end_reason = 'completed' THEN 1 ELSE 0 END), 0) AS completed
FROM play_runs r
LEFT JOIN songs s ON s.id = r.song_id`+where+`
GROUP BY r.song_id
ORDER BY play_count DESC, played_ms DESC, r.song_id ASC
LIMIT ?`, args...)
	if err != nil {
		return fmt.Errorf("store: 统计热门歌曲: %w", err)
	}
	defer rows.Close()

	ids := make([]string, 0)
	for rows.Next() {
		var item TopSongStat
		if err := rows.Scan(&item.SongID, &item.Title, &item.Artist, &item.Source, &item.PlayCount, &item.PlayedMS, &item.Completed); err != nil {
			return fmt.Errorf("store: 解析热门歌曲: %w", err)
		}
		stats.TopSongs = append(stats.TopSongs, item)
		ids = append(ids, item.SongID)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("store: 遍历热门歌曲: %w", err)
	}
	titles, err := s.CustomTitles(ids)
	if err != nil {
		return err
	}
	for i := range stats.TopSongs {
		if custom, ok := titles[stats.TopSongs[i].SongID]; ok {
			stats.TopSongs[i].CustomTitle = custom
		}
	}
	return nil
}

func (s *Store) fillTopArtists(stats *ListeningStats, sinceMS, untilMS int64, limit int) error {
	where, args := buildTimeRangeWhere("r.started_at", sinceMS, untilMS)
	args = append(args, limit)
	rows, err := s.db.Query(`
SELECT artist, COUNT(*) AS play_count, COALESCE(SUM(played_ms), 0) AS played_ms
FROM (
	SELECT COALESCE(NULLIF(s.artist, ''), NULLIF(r.song_artist, ''), '') AS artist,
	       r.played_ms
	FROM play_runs r
	LEFT JOIN songs s ON s.id = r.song_id`+where+`
)
WHERE artist <> ''
GROUP BY artist
ORDER BY play_count DESC, played_ms DESC, artist ASC
LIMIT ?`, args...)
	if err != nil {
		return fmt.Errorf("store: 统计热门歌手: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var item TopArtistStat
		if err := rows.Scan(&item.Artist, &item.PlayCount, &item.PlayedMS); err != nil {
			return fmt.Errorf("store: 解析热门歌手: %w", err)
		}
		stats.TopArtists = append(stats.TopArtists, item)
	}
	return rows.Err()
}

func (s *Store) fillBySource(stats *ListeningStats, sinceMS, untilMS int64) error {
	where, args := buildTimeRangeWhere("r.started_at", sinceMS, untilMS)
	rows, err := s.db.Query(`
SELECT COALESCE(NULLIF(s.source, ''), NULLIF(r.song_source, ''), 'unknown') AS src,
       COUNT(*)
FROM play_runs r
LEFT JOIN songs s ON s.id = r.song_id`+where+`
GROUP BY src`, args...)
	if err != nil {
		return fmt.Errorf("store: 统计音源分布: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			src   string
			count int
		)
		if err := rows.Scan(&src, &count); err != nil {
			return fmt.Errorf("store: 解析音源分布: %w", err)
		}
		stats.BySource[src] = count
	}
	return rows.Err()
}

func (s *Store) fillByEventType(stats *ListeningStats, sinceMS, untilMS int64) error {
	where, args := buildTimeRangeWhere("ts", sinceMS, untilMS)
	rows, err := s.db.Query(`
SELECT event_type, COUNT(*)
FROM activity_events`+where+`
GROUP BY event_type`, args...)
	if err != nil {
		return fmt.Errorf("store: 统计事件类型分布: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			evType string
			count  int
		)
		if err := rows.Scan(&evType, &count); err != nil {
			return fmt.Errorf("store: 解析事件类型分布: %w", err)
		}
		stats.ByEventType[evType] = count
	}
	return rows.Err()
}
