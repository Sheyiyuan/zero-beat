// Package store 负责持久化：歌单、歌曲、播放队列、设置与登录态。
//
// 设计约束见 docs/adr/0004-track-and-tracksource.md：
// 只存平台标识与元数据，播放直链不落库（会过期）。
package store

import (
	"database/sql"
	"errors"
	"fmt"

	_ "modernc.org/sqlite" // 纯 Go SQLite 驱动，免 cgo
)

// ErrNotFound 表示目标记录不存在。
var ErrNotFound = errors.New("store: 记录不存在")

// Store 是 SQLite 封装。
type Store struct {
	db *sql.DB
}

type rowScanner interface{ Scan(dest ...any) error }

// boolInt 把布尔值写成 SQLite 的 0/1。
func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

const schema = `
CREATE TABLE IF NOT EXISTS songs (
	id         TEXT PRIMARY KEY,
	source     TEXT NOT NULL,
	remote_id  TEXT NOT NULL DEFAULT '',
	bvid       TEXT NOT NULL DEFAULT '',
	page       INTEGER NOT NULL DEFAULT 1,
	part_count INTEGER NOT NULL DEFAULT 0,
	cid        INTEGER NOT NULL DEFAULT 0,
	title      TEXT NOT NULL,
	artist     TEXT NOT NULL DEFAULT '',
	album      TEXT NOT NULL DEFAULT '',
	duration   INTEGER NOT NULL DEFAULT 0,
	cover      TEXT NOT NULL DEFAULT '',
	extra_json TEXT NOT NULL DEFAULT '',
	added_at   INTEGER NOT NULL,
	UNIQUE(source, remote_id, page)
);
CREATE TABLE IF NOT EXISTS playlists (
	id            TEXT PRIMARY KEY,
	source        TEXT NOT NULL DEFAULT '',
	title         TEXT NOT NULL,
	kind          TEXT NOT NULL DEFAULT 'local',
	remote_id     TEXT NOT NULL DEFAULT '',
	frozen        INTEGER NOT NULL DEFAULT 0,
	sync_excluded INTEGER NOT NULL DEFAULT 0,
	root_path     TEXT NOT NULL DEFAULT '',
	scan_status   TEXT NOT NULL DEFAULT '',
	scan_error    TEXT NOT NULL DEFAULT '',
	scanned_at    INTEGER NOT NULL DEFAULT 0,
	created_at    INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS playlist_items (
	playlist_id TEXT NOT NULL,
	song_id     TEXT NOT NULL,
	position    INTEGER NOT NULL,
	added_at    INTEGER NOT NULL,
	PRIMARY KEY (playlist_id, song_id)
);
CREATE TABLE IF NOT EXISTS playlist_refs (
	playlist_id TEXT NOT NULL,
	ref_id      TEXT NOT NULL,
	position    INTEGER NOT NULL,
	PRIMARY KEY (playlist_id, ref_id)
);
CREATE TABLE IF NOT EXISTS playlist_excludes (
	playlist_id TEXT NOT NULL,
	song_id     TEXT NOT NULL,
	PRIMARY KEY (playlist_id, song_id)
);
CREATE TABLE IF NOT EXISTS queue (
	id          INTEGER PRIMARY KEY CHECK (id = 1),
	data        TEXT NOT NULL,
	position    INTEGER NOT NULL DEFAULT 0,
	queue_index INTEGER NOT NULL DEFAULT 0,
	updated     INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS accounts (
	source     TEXT PRIMARY KEY,
	payload    TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS downloads (
	song_id     TEXT PRIMARY KEY,
	path        TEXT NOT NULL,
	size        INTEGER NOT NULL DEFAULT 0,
	codec       TEXT NOT NULL DEFAULT '',
	duration_ms INTEGER NOT NULL DEFAULT 0,
	created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_downloads_path ON downloads(path);
CREATE TABLE IF NOT EXISTS library_files (
	playlist_id  TEXT    NOT NULL,
	path         TEXT    NOT NULL,
	song_id      TEXT    NOT NULL,
	size         INTEGER NOT NULL DEFAULT 0,
	mtime        INTEGER NOT NULL DEFAULT 0,
	content_hash TEXT    NOT NULL DEFAULT '',
	present      INTEGER NOT NULL DEFAULT 1,
	PRIMARY KEY (playlist_id, path)
);
CREATE INDEX IF NOT EXISTS idx_library_files_song ON library_files(song_id);
CREATE INDEX IF NOT EXISTS idx_library_files_hash ON library_files(content_hash);
CREATE TABLE IF NOT EXISTS lyric_cache (
	song_id    TEXT PRIMARY KEY,
	plain_text TEXT NOT NULL DEFAULT '',
	synced_lrc TEXT NOT NULL DEFAULT '',
	source     TEXT NOT NULL DEFAULT '',
	scope      TEXT NOT NULL DEFAULT '',
	fetched_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS track_tags (
	song_id      TEXT PRIMARY KEY,
	tags_json    TEXT NOT NULL DEFAULT '[]',
	summary      TEXT NOT NULL DEFAULT '',
	instrumental INTEGER NOT NULL DEFAULT -1,
	energy       TEXT NOT NULL DEFAULT '',
	updated_at   INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS video_parts (
	source      TEXT NOT NULL,
	external_id TEXT NOT NULL,
	page        INTEGER NOT NULL,
	cid         INTEGER NOT NULL DEFAULT 0,
	title       TEXT NOT NULL DEFAULT '',
	part_title  TEXT NOT NULL DEFAULT '',
	duration    INTEGER NOT NULL DEFAULT 0,
	artist      TEXT NOT NULL DEFAULT '',
	cover       TEXT NOT NULL DEFAULT '',
	total_parts INTEGER NOT NULL DEFAULT 0,
	fetched_at  INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (source, external_id, page)
);
CREATE TABLE IF NOT EXISTS activity_events (
	id          TEXT PRIMARY KEY,
	ts          INTEGER NOT NULL,
	session_id  TEXT NOT NULL DEFAULT '',
	play_id     TEXT NOT NULL DEFAULT '',
	device_id   TEXT NOT NULL DEFAULT '',
	client      TEXT NOT NULL DEFAULT '',
	event_type  TEXT NOT NULL,
	song_id     TEXT NOT NULL DEFAULT '',
	playlist_id TEXT NOT NULL DEFAULT '',
	position_ms INTEGER NOT NULL DEFAULT 0,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	song_title  TEXT NOT NULL DEFAULT '',
	song_artist TEXT NOT NULL DEFAULT '',
	song_source TEXT NOT NULL DEFAULT '',
	payload     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_activity_events_ts ON activity_events(ts DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_activity_events_song ON activity_events(song_id, ts DESC);
CREATE INDEX IF NOT EXISTS idx_activity_events_play ON activity_events(play_id, ts ASC);
CREATE INDEX IF NOT EXISTS idx_activity_events_type ON activity_events(event_type, ts DESC);
CREATE TABLE IF NOT EXISTS play_runs (
	play_id             TEXT PRIMARY KEY,
	session_id          TEXT NOT NULL DEFAULT '',
	device_id           TEXT NOT NULL DEFAULT '',
	song_id             TEXT NOT NULL,
	playlist_id         TEXT NOT NULL DEFAULT '',
	origin              TEXT NOT NULL DEFAULT '',
	started_at          INTEGER NOT NULL,
	ended_at            INTEGER NOT NULL DEFAULT 0,
	played_ms           INTEGER NOT NULL DEFAULT 0,
	duration_ms         INTEGER NOT NULL DEFAULT 0,
	end_reason          TEXT NOT NULL DEFAULT '',
	pause_count         INTEGER NOT NULL DEFAULT 0,
	replay_count        INTEGER NOT NULL DEFAULT 0,
	seek_count          INTEGER NOT NULL DEFAULT 0,
	switched_repeat_one INTEGER NOT NULL DEFAULT 0,
	after_restart       INTEGER NOT NULL DEFAULT 0,
	song_title          TEXT NOT NULL DEFAULT '',
	song_artist         TEXT NOT NULL DEFAULT '',
	song_source         TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_play_runs_started ON play_runs(started_at DESC);
CREATE INDEX IF NOT EXISTS idx_play_runs_song ON play_runs(song_id, started_at DESC);
CREATE TABLE IF NOT EXISTS session_checkpoint (
	id             INTEGER PRIMARY KEY CHECK (id = 1),
	session_id     TEXT NOT NULL DEFAULT '',
	play_id        TEXT NOT NULL DEFAULT '',
	song_id        TEXT NOT NULL DEFAULT '',
	playlist_id    TEXT NOT NULL DEFAULT '',
	state          TEXT NOT NULL DEFAULT '',
	position_ms    INTEGER NOT NULL DEFAULT 0,
	duration_ms    INTEGER NOT NULL DEFAULT 0,
	played_ms      INTEGER NOT NULL DEFAULT 0,
	updated_at     INTEGER NOT NULL DEFAULT 0,
	clean_shutdown INTEGER NOT NULL DEFAULT 1,
	song_title     TEXT NOT NULL DEFAULT '',
	song_artist    TEXT NOT NULL DEFAULT '',
	song_source    TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS playback_progress (
	song_id     TEXT PRIMARY KEY,
	position_ms INTEGER NOT NULL DEFAULT 0,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	updated_at  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_playback_progress_updated ON playback_progress(updated_at DESC);
`

// Open 打开（或创建）数据库并建表。
func Open(path string) (*Store, error) {
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: 打开数据库: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: 建表: %w", err)
	}
	st := &Store{db: db}
	if err := st.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return st, nil
}

// Close 关闭数据库。
func (s *Store) Close() error { return s.db.Close() }

// migrate 把 v0.1 的 B 站单源表升级到多源结构并按需补齐后续新增列；可重复执行。
func (s *Store) migrate() error {
	hasRemote, err := s.hasColumn("songs", "remote_id")
	if err != nil {
		return err
	}
	hasAlbum, err := s.hasColumn("songs", "album")
	if err != nil {
		return err
	}
	hasPartCount, err := s.hasColumn("songs", "part_count")
	if err != nil {
		return err
	}
	if !hasRemote || !hasAlbum {
		if err := s.rebuildSongs(hasRemote, hasAlbum, hasPartCount); err != nil {
			return err
		}
		hasPartCount = true
	}
	if !hasPartCount {
		if _, err := s.db.Exec(`ALTER TABLE songs ADD COLUMN part_count INTEGER NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("store: 升级歌曲分 P 数量字段: %w", err)
		}
	}
	hasExtra, err := s.hasColumn("songs", "extra_json")
	if err != nil {
		return err
	}
	if !hasExtra {
		if _, err := s.db.Exec(`ALTER TABLE songs ADD COLUMN extra_json TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("store: 升级歌曲扩展字段: %w", err)
		}
	}
	hasPlaylistSource, err := s.hasColumn("playlists", "source")
	if err != nil {
		return err
	}
	if !hasPlaylistSource {
		if _, err := s.db.Exec(`ALTER TABLE playlists ADD COLUMN source TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("store: 升级歌单表: %w", err)
		}
	}
	hasPlaylistFrozen, err := s.hasColumn("playlists", "frozen")
	if err != nil {
		return err
	}
	if !hasPlaylistFrozen {
		if _, err := s.db.Exec(`ALTER TABLE playlists ADD COLUMN frozen INTEGER NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("store: 升级歌单冻结字段: %w", err)
		}
	}
	if _, err := s.db.Exec(`UPDATE songs SET remote_id = bvid WHERE remote_id = '' AND bvid <> ''`); err != nil {
		return fmt.Errorf("store: 回填歌曲 ID: %w", err)
	}
	if _, err := s.db.Exec(`UPDATE playlists SET source = 'bilibili' WHERE source = '' AND id LIKE 'bili-fav-%'`); err != nil {
		return fmt.Errorf("store: 回填 B 站歌单来源: %w", err)
	}
	if _, err := s.db.Exec(`UPDATE playlists SET source = 'netease' WHERE source = '' AND id LIKE 'netease-%'`); err != nil {
		return fmt.Errorf("store: 回填网易云歌单来源: %w", err)
	}
	// v0.7.0 的本地库字段：旧库用 ALTER 补列，新库建表时已经带上。
	columns := []struct{ name, ddl string }{
		{"sync_excluded", `ALTER TABLE playlists ADD COLUMN sync_excluded INTEGER NOT NULL DEFAULT 0`},
		{"root_path", `ALTER TABLE playlists ADD COLUMN root_path TEXT NOT NULL DEFAULT ''`},
		{"scan_status", `ALTER TABLE playlists ADD COLUMN scan_status TEXT NOT NULL DEFAULT ''`},
		{"scan_error", `ALTER TABLE playlists ADD COLUMN scan_error TEXT NOT NULL DEFAULT ''`},
		{"scanned_at", `ALTER TABLE playlists ADD COLUMN scanned_at INTEGER NOT NULL DEFAULT 0`},
	}
	for _, col := range columns {
		has, err := s.hasColumn("playlists", col.name)
		if err != nil {
			return err
		}
		if has {
			continue
		}
		if _, err := s.db.Exec(col.ddl); err != nil {
			return fmt.Errorf("store: 升级歌单 %s 字段: %w", col.name, err)
		}
	}
	return nil
}

func (s *Store) hasColumn(table, column string) (bool, error) {
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, fmt.Errorf("store: 读取表结构: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid     int
			name    string
			ctype   string
			notNull int
			dflt    any
			pk      int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			return false, fmt.Errorf("store: 解析表结构: %w", err)
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (s *Store) rebuildSongs(hasRemote, hasAlbum, hasPartCount bool) error {
	remoteExpr := `CASE WHEN bvid <> '' THEN bvid ELSE '' END`
	if hasRemote {
		remoteExpr = `CASE WHEN remote_id <> '' THEN remote_id ELSE bvid END`
	}
	albumExpr := `''`
	if hasAlbum {
		albumExpr = `album`
	}
	partCountExpr := `0`
	if hasPartCount {
		partCountExpr = `part_count`
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: 开启迁移事务: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DROP TABLE IF EXISTS songs_migrating`); err != nil {
		return fmt.Errorf("store: 清理迁移临时表: %w", err)
	}
	if _, err := tx.Exec(`
CREATE TABLE songs_migrating (
	id         TEXT PRIMARY KEY,
	source     TEXT NOT NULL,
	remote_id  TEXT NOT NULL DEFAULT '',
	bvid       TEXT NOT NULL DEFAULT '',
	page       INTEGER NOT NULL DEFAULT 1,
	part_count INTEGER NOT NULL DEFAULT 0,
	cid        INTEGER NOT NULL DEFAULT 0,
	title      TEXT NOT NULL,
	artist     TEXT NOT NULL DEFAULT '',
	album      TEXT NOT NULL DEFAULT '',
	duration   INTEGER NOT NULL DEFAULT 0,
	cover      TEXT NOT NULL DEFAULT '',
	extra_json TEXT NOT NULL DEFAULT '',
	added_at   INTEGER NOT NULL,
	UNIQUE(source, remote_id, page)
)`); err != nil {
		return fmt.Errorf("store: 创建新歌曲表: %w", err)
	}
	if _, err := tx.Exec(`
INSERT INTO songs_migrating (id, source, remote_id, bvid, page, part_count, cid, title, artist, album, duration, cover, added_at)
SELECT id, source, ` + remoteExpr + `, bvid, page, ` + partCountExpr + `, cid, title, artist, ` + albumExpr + `, duration, cover, added_at FROM songs`); err != nil {
		return fmt.Errorf("store: 迁移歌曲数据: %w", err)
	}
	if _, err := tx.Exec(`DROP TABLE songs`); err != nil {
		return fmt.Errorf("store: 删除旧歌曲表: %w", err)
	}
	if _, err := tx.Exec(`ALTER TABLE songs_migrating RENAME TO songs`); err != nil {
		return fmt.Errorf("store: 重命名歌曲表: %w", err)
	}
	return tx.Commit()
}
