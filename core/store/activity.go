package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ActivityEvent 是追加式原始操作流水记录（唯一真源）。
type ActivityEvent struct {
	ID         string `json:"id"`
	TS         int64  `json:"ts"`
	SessionID  string `json:"session_id,omitempty"`
	PlayID     string `json:"play_id,omitempty"`
	DeviceID   string `json:"device_id,omitempty"`
	Client     string `json:"client,omitempty"`
	EventType  string `json:"event_type"`
	SongID     string `json:"song_id,omitempty"`
	PlaylistID string `json:"playlist_id,omitempty"`
	PositionMS int64  `json:"position_ms,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	SongTitle  string `json:"song_title,omitempty"`
	SongArtist string `json:"song_artist,omitempty"`
	SongSource string `json:"song_source,omitempty"`
	Payload    string `json:"payload,omitempty"`
}

// PlayRun 是单次播放汇总记录，每个 play_id 一行，供最近播放与统计毫秒查询。
type PlayRun struct {
	PlayID            string `json:"play_id"`
	SessionID         string `json:"session_id,omitempty"`
	DeviceID          string `json:"device_id,omitempty"`
	SongID            string `json:"song_id"`
	PlaylistID        string `json:"playlist_id,omitempty"`
	Origin            string `json:"origin,omitempty"`
	StartedAt         int64  `json:"started_at"`
	EndedAt           int64  `json:"ended_at,omitempty"`
	PlayedMS          int64  `json:"played_ms"`
	DurationMS        int64  `json:"duration_ms,omitempty"`
	EndReason         string `json:"end_reason,omitempty"`
	PauseCount        int    `json:"pause_count,omitempty"`
	ReplayCount       int    `json:"replay_count,omitempty"`
	SeekCount         int    `json:"seek_count,omitempty"`
	SwitchedRepeatOne bool   `json:"switched_repeat_one,omitempty"`
	AfterRestart      bool   `json:"after_restart,omitempty"`
	SongTitle         string `json:"song_title,omitempty"`
	SongArtist        string `json:"song_artist,omitempty"`
	SongSource        string `json:"song_source,omitempty"`
}

// SessionCheckpoint 是单行会话心跳哨兵，用于识别硬退出中断与暂停退出续播。
type SessionCheckpoint struct {
	SessionID     string `json:"session_id"`
	PlayID        string `json:"play_id,omitempty"`
	SongID        string `json:"song_id,omitempty"`
	PlaylistID    string `json:"playlist_id,omitempty"`
	State         string `json:"state"`
	PositionMS    int64  `json:"position_ms"`
	DurationMS    int64  `json:"duration_ms"`
	PlayedMS      int64  `json:"played_ms"`
	UpdatedAt     int64  `json:"updated_at"`
	CleanShutdown bool   `json:"clean_shutdown"`
	SongTitle     string `json:"song_title,omitempty"`
	SongArtist    string `json:"song_artist,omitempty"`
	SongSource    string `json:"song_source,omitempty"`
}

// ActivityQuery 描述原始行为流水的查询过滤条件。
type ActivityQuery struct {
	Limit     int
	Offset    int
	SongID    string
	PlayID    string
	EventType string
	SinceMS   int64
	UntilMS   int64
}

// AppendActivityEvents 在单事务内幂等追加原始行为事件（按主键 INSERT OR IGNORE）。
func (s *Store) AppendActivityEvents(events []ActivityEvent) (int, error) {
	inserted, _, err := s.AppendActivityEventsTracked(events)
	return inserted, err
}

// AppendActivityEventsTracked 幂等追加事件，并返回实际新插入条数及受影响的 play_id 列表。
func (s *Store) AppendActivityEventsTracked(events []ActivityEvent) (int, []string, error) {
	if len(events) == 0 {
		return 0, nil, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, nil, fmt.Errorf("store: 开启活动事件事务: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
INSERT OR IGNORE INTO activity_events (
	id, ts, session_id, play_id, device_id, client, event_type,
	song_id, playlist_id, position_ms, duration_ms,
	song_title, song_artist, song_source, payload
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return 0, nil, fmt.Errorf("store: 准备活动事件写入: %w", err)
	}
	defer stmt.Close()

	inserted := 0
	var playIDs []string
	seenPlay := make(map[string]bool)
	for _, ev := range events {
		if strings.TrimSpace(ev.ID) == "" || strings.TrimSpace(ev.EventType) == "" {
			return 0, nil, fmt.Errorf("store: 活动事件缺少 id 或 event_type")
		}
		res, err := stmt.Exec(
			ev.ID, ev.TS, ev.SessionID, ev.PlayID, ev.DeviceID, ev.Client, ev.EventType,
			ev.SongID, ev.PlaylistID, ev.PositionMS, ev.DurationMS,
			ev.SongTitle, ev.SongArtist, ev.SongSource, ev.Payload,
		)
		if err != nil {
			return 0, nil, fmt.Errorf("store: 写入活动事件 %s: %w", ev.ID, err)
		}
		n, _ := res.RowsAffected()
		if n > 0 {
			inserted += int(n)
			if ev.PlayID != "" && !seenPlay[ev.PlayID] {
				seenPlay[ev.PlayID] = true
				playIDs = append(playIDs, ev.PlayID)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, nil, fmt.Errorf("store: 提交活动事件事务: %w", err)
	}
	return inserted, playIDs, nil
}

const upsertPlayRunSQL = `
INSERT INTO play_runs (
	play_id, session_id, device_id, song_id, playlist_id, origin,
	started_at, ended_at, played_ms, duration_ms, end_reason,
	pause_count, replay_count, seek_count, switched_repeat_one, after_restart,
	song_title, song_artist, song_source
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(play_id) DO UPDATE SET
	session_id = CASE WHEN excluded.session_id <> '' THEN excluded.session_id ELSE play_runs.session_id END,
	device_id = CASE WHEN excluded.device_id <> '' THEN excluded.device_id ELSE play_runs.device_id END,
	song_id = CASE WHEN excluded.song_id <> '' THEN excluded.song_id ELSE play_runs.song_id END,
	playlist_id = CASE WHEN excluded.playlist_id <> '' THEN excluded.playlist_id ELSE play_runs.playlist_id END,
	origin = CASE WHEN excluded.origin <> '' THEN excluded.origin ELSE play_runs.origin END,
	started_at = CASE WHEN excluded.started_at > 0 AND (play_runs.started_at = 0 OR excluded.started_at < play_runs.started_at) THEN excluded.started_at ELSE play_runs.started_at END,
	ended_at = CASE WHEN excluded.ended_at > play_runs.ended_at THEN excluded.ended_at ELSE play_runs.ended_at END,
	played_ms = CASE WHEN excluded.played_ms > play_runs.played_ms THEN excluded.played_ms ELSE play_runs.played_ms END,
	duration_ms = CASE WHEN excluded.duration_ms > play_runs.duration_ms THEN excluded.duration_ms ELSE play_runs.duration_ms END,
	end_reason = CASE WHEN excluded.end_reason <> '' THEN excluded.end_reason ELSE play_runs.end_reason END,
	pause_count = CASE WHEN excluded.pause_count > play_runs.pause_count THEN excluded.pause_count ELSE play_runs.pause_count END,
	replay_count = CASE WHEN excluded.replay_count > play_runs.replay_count THEN excluded.replay_count ELSE play_runs.replay_count END,
	seek_count = CASE WHEN excluded.seek_count > play_runs.seek_count THEN excluded.seek_count ELSE play_runs.seek_count END,
	switched_repeat_one = CASE WHEN excluded.switched_repeat_one <> 0 THEN 1 ELSE play_runs.switched_repeat_one END,
	after_restart = CASE WHEN excluded.after_restart <> 0 THEN 1 ELSE play_runs.after_restart END,
	song_title = CASE WHEN excluded.song_title <> '' THEN excluded.song_title ELSE play_runs.song_title END,
	song_artist = CASE WHEN excluded.song_artist <> '' THEN excluded.song_artist ELSE play_runs.song_artist END,
	song_source = CASE WHEN excluded.song_source <> '' THEN excluded.song_source ELSE play_runs.song_source END`

// UpsertPlayRun 写入或更新一条单次播放汇总记录。
func (s *Store) UpsertPlayRun(run PlayRun) error {
	if strings.TrimSpace(run.PlayID) == "" || strings.TrimSpace(run.SongID) == "" {
		return fmt.Errorf("store: play_run 缺少 play_id 或 song_id")
	}
	_, err := s.db.Exec(upsertPlayRunSQL,
		run.PlayID, run.SessionID, run.DeviceID, run.SongID, run.PlaylistID, run.Origin,
		run.StartedAt, run.EndedAt, run.PlayedMS, run.DurationMS, run.EndReason,
		run.PauseCount, run.ReplayCount, run.SeekCount,
		boolInt(run.SwitchedRepeatOne), boolInt(run.AfterRestart),
		run.SongTitle, run.SongArtist, run.SongSource,
	)
	if err != nil {
		return fmt.Errorf("store: 写入 play_run: %w", err)
	}
	return nil
}

// MarkPlayRunInterrupted 将硬退出未结算的 play_run 标记为 interrupted（保留原有计数与开始时间）。
func (s *Store) MarkPlayRunInterrupted(playID string, endedAt, playedMS int64, fallback PlayRun) error {
	if strings.TrimSpace(playID) == "" {
		return nil
	}
	res, err := s.db.Exec(`
UPDATE play_runs
SET end_reason = 'interrupted',
    ended_at = CASE WHEN ? > ended_at THEN ? ELSE ended_at END,
    played_ms = CASE WHEN ? > played_ms THEN ? ELSE played_ms END
WHERE play_id = ?`, endedAt, endedAt, playedMS, playedMS, playID)
	if err != nil {
		return fmt.Errorf("store: 标记中断 play_run: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	if strings.TrimSpace(fallback.SongID) == "" {
		return nil
	}
	fallback.PlayID = playID
	fallback.EndReason = "interrupted"
	if fallback.EndedAt == 0 {
		fallback.EndedAt = endedAt
	}
	if fallback.StartedAt == 0 {
		fallback.StartedAt = endedAt
	}
	if playedMS > fallback.PlayedMS {
		fallback.PlayedMS = playedMS
	}
	return s.UpsertPlayRun(fallback)
}

// ReconcilePlayRunsFromEvents 从 activity_events 幂等重建/更新指定 play_id 集合对应的 play_runs。
func (s *Store) ReconcilePlayRunsFromEvents(playIDs []string) error {
	if len(playIDs) == 0 {
		return nil
	}
	unique := make([]string, 0, len(playIDs))
	seen := make(map[string]bool, len(playIDs))
	for _, raw := range playIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: 开启重建 play_runs 事务: %w", err)
	}
	defer tx.Rollback()

	upsertStmt, err := tx.Prepare(upsertPlayRunSQL)
	if err != nil {
		return fmt.Errorf("store: 准备重建 play_runs 语句: %w", err)
	}
	defer upsertStmt.Close()

	for _, playID := range unique {
		rows, err := tx.Query(`
SELECT id, ts, session_id, play_id, device_id, client, event_type,
       song_id, playlist_id, position_ms, duration_ms,
       song_title, song_artist, song_source, payload
FROM activity_events
WHERE play_id = ?
ORDER BY ts ASC, id ASC`, playID)
		if err != nil {
			return fmt.Errorf("store: 查询 play_id=%s 事件: %w", playID, err)
		}
		var events []ActivityEvent
		for rows.Next() {
			ev, err := scanActivityEvent(rows)
			if err != nil {
				rows.Close()
				return err
			}
			events = append(events, ev)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		run, ok := derivePlayRun(playID, events)
		if !ok {
			continue
		}
		if _, err := upsertStmt.Exec(
			run.PlayID, run.SessionID, run.DeviceID, run.SongID, run.PlaylistID, run.Origin,
			run.StartedAt, run.EndedAt, run.PlayedMS, run.DurationMS, run.EndReason,
			run.PauseCount, run.ReplayCount, run.SeekCount,
			boolInt(run.SwitchedRepeatOne), boolInt(run.AfterRestart),
			run.SongTitle, run.SongArtist, run.SongSource,
		); err != nil {
			return fmt.Errorf("store: 重建 play_run %s: %w", playID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: 提交重建 play_runs 事务: %w", err)
	}
	return nil
}

func derivePlayRun(playID string, events []ActivityEvent) (PlayRun, bool) {
	if len(events) == 0 {
		return PlayRun{}, false
	}
	run := PlayRun{PlayID: playID, EndReason: "playing"}
	var (
		playing       bool
		playingFromTS int64
		derivedPlayed int64
		maxPayloadMS  int64
		hasStart      bool
	)
	settle := func(ts int64) {
		if playing && ts > playingFromTS {
			derivedPlayed += ts - playingFromTS
		}
		playing = false
		playingFromTS = 0
	}

	for _, ev := range events {
		if run.SessionID == "" && ev.SessionID != "" {
			run.SessionID = ev.SessionID
		}
		if run.DeviceID == "" && ev.DeviceID != "" {
			run.DeviceID = ev.DeviceID
		}
		if run.SongID == "" && ev.SongID != "" {
			run.SongID = ev.SongID
		}
		if run.PlaylistID == "" && ev.PlaylistID != "" {
			run.PlaylistID = ev.PlaylistID
		}
		if run.SongTitle == "" && ev.SongTitle != "" {
			run.SongTitle = ev.SongTitle
		}
		if run.SongArtist == "" && ev.SongArtist != "" {
			run.SongArtist = ev.SongArtist
		}
		if run.SongSource == "" && ev.SongSource != "" {
			run.SongSource = ev.SongSource
		}
		if ev.DurationMS > run.DurationMS {
			run.DurationMS = ev.DurationMS
		}
		if run.StartedAt == 0 && ev.TS > 0 {
			run.StartedAt = ev.TS
		}

		meta := parsePayloadMap(ev.Payload)
		if pms := payloadInt64(meta, "played_ms"); pms > maxPayloadMS {
			maxPayloadMS = pms
		}
		if payloadBool(meta, "after_restart") {
			run.AfterRestart = true
		}

		switch ev.EventType {
		case "play_start":
			if !hasStart {
				run.StartedAt = ev.TS
				hasStart = true
			}
			if origin := payloadString(meta, "origin"); origin != "" && run.Origin == "" {
				run.Origin = origin
			}
			playing = true
			playingFromTS = ev.TS
		case "pause":
			settle(ev.TS)
			run.PauseCount++
		case "resume":
			if !playing {
				playing = true
				playingFromTS = ev.TS
			}
		case "replay":
			settle(ev.TS)
			run.ReplayCount++
			playing = true
			playingFromTS = ev.TS
		case "seek":
			if playing {
				settle(ev.TS)
				playing = true
				playingFromTS = ev.TS
			}
			run.SeekCount++
		case "mode_change":
			to := payloadString(meta, "to")
			if to == "" {
				to = payloadString(meta, "mode")
			}
			if to == "repeat_one" || to == "loop_one" {
				run.SwitchedRepeatOne = true
			}
		case "track_complete":
			settle(ev.TS)
			run.EndReason = "completed"
			run.EndedAt = ev.TS
		case "track_skip":
			settle(ev.TS)
			run.EndReason = "skipped"
			run.EndedAt = ev.TS
		case "play_stop":
			settle(ev.TS)
			run.EndReason = "stopped"
			run.EndedAt = ev.TS
		case "session_interrupted":
			settle(ev.TS)
			run.EndReason = "interrupted"
			run.EndedAt = ev.TS
		case "play_failed":
			settle(ev.TS)
			run.EndReason = "failed"
			run.EndedAt = ev.TS
		case "session_stop":
			settle(ev.TS)
			if run.EndReason == "playing" {
				run.EndReason = "stopped"
				run.EndedAt = ev.TS
			}
		}
	}

	if run.SongID == "" {
		return PlayRun{}, false
	}
	if maxPayloadMS > derivedPlayed {
		run.PlayedMS = maxPayloadMS
	} else {
		run.PlayedMS = derivedPlayed
	}
	return run, true
}

func parsePayloadMap(raw string) map[string]any {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw[0] != '{' {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil
	}
	return m
}

func payloadString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return v
}

func payloadBool(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	v, _ := m[key].(bool)
	return v
}

func payloadInt64(m map[string]any, key string) int64 {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case json.Number:
		n, _ := v.Int64()
		return n
	}
	return 0
}

// SaveSessionCheckpoint 保存或覆盖单行会话心跳哨兵。
func (s *Store) SaveSessionCheckpoint(cp SessionCheckpoint) error {
	_, err := s.db.Exec(`
INSERT INTO session_checkpoint (
	id, session_id, play_id, song_id, playlist_id, state,
	position_ms, duration_ms, played_ms, updated_at, clean_shutdown,
	song_title, song_artist, song_source
) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	session_id = excluded.session_id,
	play_id = excluded.play_id,
	song_id = excluded.song_id,
	playlist_id = excluded.playlist_id,
	state = excluded.state,
	position_ms = excluded.position_ms,
	duration_ms = excluded.duration_ms,
	played_ms = excluded.played_ms,
	updated_at = excluded.updated_at,
	clean_shutdown = excluded.clean_shutdown,
	song_title = excluded.song_title,
	song_artist = excluded.song_artist,
	song_source = excluded.song_source`,
		cp.SessionID, cp.PlayID, cp.SongID, cp.PlaylistID, cp.State,
		cp.PositionMS, cp.DurationMS, cp.PlayedMS, cp.UpdatedAt, boolInt(cp.CleanShutdown),
		cp.SongTitle, cp.SongArtist, cp.SongSource,
	)
	if err != nil {
		return fmt.Errorf("store: 保存会话检查点: %w", err)
	}
	return nil
}

// LoadSessionCheckpoint 读取单行会话心跳哨兵；不存在时返回 (zero, false, nil)。
func (s *Store) LoadSessionCheckpoint() (SessionCheckpoint, bool, error) {
	row := s.db.QueryRow(`
SELECT session_id, play_id, song_id, playlist_id, state,
       position_ms, duration_ms, played_ms, updated_at, clean_shutdown,
       song_title, song_artist, song_source
FROM session_checkpoint
WHERE id = 1`)
	var (
		cp    SessionCheckpoint
		clean int
	)
	err := row.Scan(
		&cp.SessionID, &cp.PlayID, &cp.SongID, &cp.PlaylistID, &cp.State,
		&cp.PositionMS, &cp.DurationMS, &cp.PlayedMS, &cp.UpdatedAt, &clean,
		&cp.SongTitle, &cp.SongArtist, &cp.SongSource,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionCheckpoint{}, false, nil
	}
	if err != nil {
		return SessionCheckpoint{}, false, fmt.Errorf("store: 读取会话检查点: %w", err)
	}
	cp.CleanShutdown = clean != 0
	return cp, true, nil
}

// ListActivityEvents 按过滤条件倒序查询原始行为事件。
func (s *Store) ListActivityEvents(q ActivityQuery) ([]ActivityEvent, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 5000 {
		limit = 5000
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}

	var (
		conds []string
		args  []any
	)
	if v := strings.TrimSpace(q.SongID); v != "" {
		conds = append(conds, "song_id = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(q.PlayID); v != "" {
		conds = append(conds, "play_id = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(q.EventType); v != "" {
		conds = append(conds, "event_type = ?")
		args = append(args, v)
	}
	if q.SinceMS > 0 {
		conds = append(conds, "ts >= ?")
		args = append(args, q.SinceMS)
	}
	if q.UntilMS > 0 {
		conds = append(conds, "ts <= ?")
		args = append(args, q.UntilMS)
	}

	query := `
SELECT id, ts, session_id, play_id, device_id, client, event_type,
       song_id, playlist_id, position_ms, duration_ms,
       song_title, song_artist, song_source, payload
FROM activity_events`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY ts DESC, id DESC LIMIT ? OFFSET ?"
	args = append(args, limit, offset)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: 查询活动事件: %w", err)
	}
	defer rows.Close()

	out := make([]ActivityEvent, 0)
	for rows.Next() {
		ev, err := scanActivityEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: 遍历活动事件: %w", err)
	}
	return out, nil
}

// ListActivityMonths 返回库中所有原始事件覆盖的 UTC 月份列表（YYYY-MM 升序）。
func (s *Store) ListActivityMonths() ([]string, error) {
	rows, err := s.db.Query(`
SELECT DISTINCT strftime('%Y-%m', ts / 1000, 'unixepoch') AS m
FROM activity_events
WHERE ts > 0
ORDER BY m ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: 查询活动月份列表: %w", err)
	}
	defer rows.Close()

	var months []string
	for rows.Next() {
		var m sql.NullString
		if err := rows.Scan(&m); err != nil {
			return nil, fmt.Errorf("store: 解析活动月份: %w", err)
		}
		if m.Valid && m.String != "" {
			months = append(months, m.String)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: 遍历活动月份: %w", err)
	}
	return months, nil
}

// ListActivityEventsByMonth 按 UTC 月份（YYYY-MM）升序返回全部事件，供同步导出。
func (s *Store) ListActivityEventsByMonth(monthUTC string) ([]ActivityEvent, error) {
	start, err := time.Parse("2006-01", strings.TrimSpace(monthUTC))
	if err != nil {
		return nil, fmt.Errorf("store: 无效月份 %q: %w", monthUTC, err)
	}
	startUTC := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC)
	endUTC := startUTC.AddDate(0, 1, 0)

	rows, err := s.db.Query(`
SELECT id, ts, session_id, play_id, device_id, client, event_type,
       song_id, playlist_id, position_ms, duration_ms,
       song_title, song_artist, song_source, payload
FROM activity_events
WHERE ts >= ? AND ts < ?
ORDER BY ts ASC, id ASC`, startUTC.UnixMilli(), endUTC.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("store: 按月查询活动事件 %s: %w", monthUTC, err)
	}
	defer rows.Close()

	out := make([]ActivityEvent, 0)
	for rows.Next() {
		ev, err := scanActivityEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: 遍历月度活动事件: %w", err)
	}
	return out, nil
}

func scanActivityEvent(r rowScanner) (ActivityEvent, error) {
	var ev ActivityEvent
	err := r.Scan(
		&ev.ID, &ev.TS, &ev.SessionID, &ev.PlayID, &ev.DeviceID, &ev.Client, &ev.EventType,
		&ev.SongID, &ev.PlaylistID, &ev.PositionMS, &ev.DurationMS,
		&ev.SongTitle, &ev.SongArtist, &ev.SongSource, &ev.Payload,
	)
	if err != nil {
		return ActivityEvent{}, fmt.Errorf("store: 解析活动事件: %w", err)
	}
	return ev, nil
}
