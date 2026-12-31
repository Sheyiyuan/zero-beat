package store

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Song 是一首歌的持久化形态。
//
// RemoteID 是音源内的稳定 ID（B 站 BV 号 / 网易云 song id）；BVID 是 v0.1 遗留的
// B 站专用字段，读写时保持兼容，新代码统一用 ExternalID()。
type Song struct {
	ID          string
	Source      string
	RemoteID    string
	BVID        string
	Page        int
	PartCount   int `json:"part_count,omitempty"`
	CID         int64
	Title       string
	CustomTitle string
	Artist      string
	Album       string
	Duration    int // 秒
	Cover       string
	AddedAt     time.Time
	Extra       map[string]any `json:"extra,omitempty"`
}

// DisplayTitle 返回面向展示的有效标题：设置了非空歌名别名时优先返回别名，否则返回原始标题。
func (s Song) DisplayTitle() string {
	if custom := strings.TrimSpace(s.CustomTitle); custom != "" {
		return custom
	}
	return s.Title
}

// ExternalID 返回音源内的稳定 ID。
func (s Song) ExternalID() string {
	if s.RemoteID != "" {
		return s.RemoteID
	}
	return s.BVID
}

// NormalizeSong 补齐派生字段。它不猜音源：Source 由调用方或数据库负责，
// 避免在通用层里写死某个平台。
func NormalizeSong(song Song) Song {
	if song.Page <= 0 {
		song.Page = 1
	}
	if song.RemoteID == "" {
		song.RemoteID = song.BVID
	}
	if song.ID == "" {
		song.ID = SongID(song.Source, song.ExternalID(), song.Page)
	}
	return song
}

// SongID 生成稳定的歌曲 ID：同一平台同一外部 ID 同一分 P 视为同一首。
func SongID(source, externalID string, page int) string {
	if page <= 0 {
		page = 1
	}
	return fmt.Sprintf("%s:%s:%d", source, externalID, page)
}

// All song projections use this order, followed by the song or playlist timestamp.
const songColumns = `s.id, s.source, s.remote_id, s.bvid, s.page, s.part_count, s.cid, s.title, s.artist, s.album, s.duration, s.cover, s.extra_json`

type songExtra map[string]any

func (e songExtra) Value() (driver.Value, error) {
	if len(e) == 0 {
		return "", nil
	}
	b, err := json.Marshal(e)
	return string(b), err
}

func (e *songExtra) Scan(value any) error {
	*e = nil
	if value == nil || value == "" { // absent song in a history LEFT JOIN
		return nil
	}
	raw, ok := value.(string)
	if !ok {
		return fmt.Errorf("store: invalid extra_json type %T", value)
	}
	return json.Unmarshal([]byte(raw), e)
}

const upsertSongSQL = `
INSERT INTO songs (id, source, remote_id, bvid, page, part_count, cid, title, artist, album, duration, cover, extra_json, added_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(source, remote_id, page) DO UPDATE SET
	title = excluded.title,
	artist = excluded.artist,
	album = excluded.album,
	duration = excluded.duration,
	cover = excluded.cover,
	extra_json = CASE WHEN excluded.extra_json <> '' THEN excluded.extra_json ELSE songs.extra_json END,
	bvid = CASE WHEN excluded.bvid <> '' THEN excluded.bvid ELSE songs.bvid END,
	part_count = CASE WHEN excluded.part_count > 0 THEN excluded.part_count ELSE songs.part_count END,
	cid = CASE WHEN excluded.cid > 0 THEN excluded.cid ELSE songs.cid END`

// UpsertSong 写入或更新一首歌，返回落库后的记录。
func (s *Store) UpsertSong(song Song) (Song, error) {
	song = NormalizeSong(song)
	if song.Source == "" || song.ExternalID() == "" {
		return Song{}, fmt.Errorf("store: 歌曲缺少来源或外部 ID")
	}
	if song.AddedAt.IsZero() {
		song.AddedAt = time.Now()
	}
	_, err := s.db.Exec(upsertSongSQL,
		song.ID, song.Source, song.RemoteID, song.BVID, song.Page, song.PartCount, song.CID, song.Title,
		song.Artist, song.Album, song.Duration, song.Cover, songExtra(song.Extra), song.AddedAt.Unix())
	if err != nil {
		return Song{}, fmt.Errorf("store: 写入歌曲: %w", err)
	}
	return s.Song(song.ID)
}

// Song 按 ID 取一首歌。
func (s *Store) Song(id string) (Song, error) {
	row := s.db.QueryRow(`SELECT `+songColumns+`, s.added_at FROM songs s WHERE id = ?`, id)
	song, err := scanSong(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Song{}, ErrNotFound
	}
	if err != nil {
		return Song{}, err
	}
	song.CustomTitle = s.CustomTitle(song.ID)
	return song, nil
}

func scanSong(r rowScanner) (Song, error) {
	var (
		song  Song
		added int64
	)
	err := r.Scan(&song.ID, &song.Source, &song.RemoteID, &song.BVID, &song.Page, &song.PartCount, &song.CID,
		&song.Title, &song.Artist, &song.Album, &song.Duration, &song.Cover, (*songExtra)(&song.Extra), &added)
	if err != nil {
		return Song{}, err
	}
	song.AddedAt = time.Unix(added, 0)
	return song, nil
}

// SongsByIDs 按给定顺序取歌，缺失的 ID 会被跳过。
func (s *Store) SongsByIDs(ids []string) ([]Song, error) {
	out := make([]Song, 0, len(ids))
	for _, id := range ids {
		song, err := s.Song(id)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, song)
	}
	return out, nil
}

// SearchSongs 在本地曲库中按标题/别名/歌手/专辑做子串搜索。
func (s *Store) SearchSongs(query string, limit int) ([]Song, error) {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	rows, err := s.db.Query(`
SELECT `+songColumns+`, s.added_at
FROM songs s
LEFT JOIN settings ct ON ct.key = 'custom_title:' || s.id
WHERE instr(lower(s.title), ?) > 0
   OR instr(lower(COALESCE(ct.value, '')), ?) > 0
   OR instr(lower(s.artist), ?) > 0
   OR instr(lower(s.album), ?) > 0
ORDER BY lower(s.title), lower(s.artist)
LIMIT ?`, query, query, query, query, limit)
	if err != nil {
		return nil, fmt.Errorf("store: 搜索本地歌曲: %w", err)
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
