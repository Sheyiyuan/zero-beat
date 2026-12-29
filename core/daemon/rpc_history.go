package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/store"
)

const (
	defaultHistoryRecentLimit = 50
	maxHistoryRecentLimit     = 200
	defaultHistoryEventsLimit = 100
	maxHistoryEventsLimit     = 500
	defaultHistoryTopLimit    = 10
	maxHistoryTopLimit        = 50
)

type rpcHistoryRecentParams struct {
	Limit  int   `json:"limit"`
	Offset int   `json:"offset"`
	Dedupe *bool `json:"dedupe"`
}

type rpcHistoryEventsParams struct {
	Limit     int    `json:"limit"`
	Offset    int    `json:"offset"`
	SongID    string `json:"song_id"`
	PlayID    string `json:"play_id"`
	EventType string `json:"event_type"`
	SinceMS   int64  `json:"since_ms"`
	UntilMS   int64  `json:"until_ms"`
}

type rpcHistoryStatsParams struct {
	SinceMS  int64 `json:"since_ms"`
	UntilMS  int64 `json:"until_ms"`
	TopLimit int   `json:"top_limit"`
}

type rpcHistorySong struct {
	ID            string         `json:"id"`
	Title         string         `json:"title"`
	CustomTitle   string         `json:"custom_title,omitempty"`
	OriginalTitle string         `json:"original_title,omitempty"`
	Artist        string         `json:"artist"`
	Album         string         `json:"album,omitempty"`
	Source        string         `json:"source"`
	RemoteID      string         `json:"remote_id,omitempty"`
	Page          int            `json:"page,omitempty"`
	PartCount     int            `json:"part_count,omitempty"`
	Duration      int            `json:"duration,omitempty"`
	DurationMS    int64          `json:"duration_ms,omitempty"`
	Cover         string         `json:"cover,omitempty"`
	TrackRef      rpcLibrarySong `json:"track_ref"`
}

type rpcRecentPlayEntry struct {
	PlayID            string         `json:"play_id"`
	SessionID         string         `json:"session_id,omitempty"`
	Song              rpcHistorySong `json:"song"`
	PlaylistID        string         `json:"playlist_id,omitempty"`
	Origin            string         `json:"origin,omitempty"`
	StartedAt         int64          `json:"started_at"`
	EndedAt           int64          `json:"ended_at,omitempty"`
	PlayedMS          int64          `json:"played_ms"`
	DurationMS        int64          `json:"duration_ms"`
	EndReason         string         `json:"end_reason,omitempty"`
	PlayCount         int            `json:"play_count"`
	ReplayCount       int            `json:"replay_count"`
	PauseCount        int            `json:"pause_count"`
	SeekCount         int            `json:"seek_count,omitempty"`
	SwitchedRepeatOne bool           `json:"switched_repeat_one"`
	AfterRestart      bool           `json:"after_restart"`
	DeviceID          string         `json:"device_id,omitempty"`
}

type rpcHistoryRecentResult struct {
	Items  []rpcRecentPlayEntry `json:"items"`
	Dedupe bool                 `json:"dedupe"`
	Total  int                  `json:"total"`
}

type rpcActivityEvent struct {
	ID         string         `json:"id"`
	TS         int64          `json:"ts"`
	SessionID  string         `json:"session_id,omitempty"`
	PlayID     string         `json:"play_id,omitempty"`
	DeviceID   string         `json:"device_id,omitempty"`
	Client     string         `json:"client,omitempty"`
	EventType  string         `json:"event_type"`
	SongID     string         `json:"song_id,omitempty"`
	PlaylistID string         `json:"playlist_id,omitempty"`
	PositionMS int64          `json:"position_ms,omitempty"`
	DurationMS int64          `json:"duration_ms,omitempty"`
	SongTitle  string         `json:"song_title,omitempty"`
	SongArtist string         `json:"song_artist,omitempty"`
	SongSource string         `json:"song_source,omitempty"`
	Payload    map[string]any `json:"payload,omitempty"`
}

type rpcHistoryEventsResult struct {
	Items []rpcActivityEvent `json:"items"`
	Total int                `json:"total"`
}

type rpcTopSongStat struct {
	SongID         string `json:"song_id"`
	Title          string `json:"title"`
	CustomTitle    string `json:"custom_title,omitempty"`
	Artist         string `json:"artist"`
	Source         string `json:"source"`
	PlayCount      int    `json:"play_count"`
	PlayedMS       int64  `json:"played_ms"`
	CompletedCount int    `json:"completed_count"`
}

type rpcTopArtistStat struct {
	Artist    string `json:"artist"`
	PlayCount int    `json:"play_count"`
	PlayedMS  int64  `json:"played_ms"`
}

type rpcHistoryStatsResult struct {
	SinceMS           int64              `json:"since_ms,omitempty"`
	UntilMS           int64              `json:"until_ms,omitempty"`
	TotalPlays        int                `json:"total_plays"`
	TotalPlayedMS     int64              `json:"total_played_ms"`
	CompletedCount    int                `json:"completed_count"`
	SkippedCount      int                `json:"skipped_count"`
	InterruptedCount  int                `json:"interrupted_count"`
	ReplayCount       int                `json:"replay_count"`
	RepeatOneSwitches int                `json:"repeat_one_switches"`
	UniqueSongs       int                `json:"unique_songs"`
	TopSongs          []rpcTopSongStat   `json:"top_songs"`
	TopArtists        []rpcTopArtistStat `json:"top_artists"`
	BySource          map[string]int     `json:"by_source"`
	ByEventType       map[string]int     `json:"by_event_type"`
}

func (d *Daemon) handleHistoryRPC(req control.Invocation) {
	ctx := req.Context
	if ctx == nil {
		ctx = d.ctx
	}
	if err := ctx.Err(); err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	features := d.session.Features()
	if features == nil {
		req.Respond(nil, control.Failed(errors.New("历史记录查询不可用")))
		return
	}

	switch req.Method {
	case "history.recent":
		d.handleHistoryRecent(ctx, req)
	case "history.events":
		d.handleHistoryEvents(ctx, req)
	case "history.stats":
		d.handleHistoryStats(ctx, req)
	default:
		req.Respond(nil, &control.RPCError{Code: -32601, Message: "未知方法"})
	}
}

func (d *Daemon) handleHistoryRecent(ctx context.Context, req control.Invocation) {
	var p rpcHistoryRecentParams
	if err := control.DecodeParams(req.Params, &p); err != nil {
		req.Respond(nil, err)
		return
	}
	limit := clampLimit(p.Limit, defaultHistoryRecentLimit, maxHistoryRecentLimit)
	offset := max(0, p.Offset)
	dedupe := true
	if p.Dedupe != nil {
		dedupe = *p.Dedupe
	}

	entries, err := d.session.Features().HistoryRecent(ctx, limit, offset, dedupe)
	if err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	items := make([]rpcRecentPlayEntry, 0, len(entries))
	for _, entry := range entries {
		items = append(items, projectRecentPlayEntry(entry))
	}
	req.Respond(rpcHistoryRecentResult{
		Items:  items,
		Dedupe: dedupe,
		Total:  len(items),
	}, nil)
}

func (d *Daemon) handleHistoryEvents(ctx context.Context, req control.Invocation) {
	var p rpcHistoryEventsParams
	if err := control.DecodeParams(req.Params, &p); err != nil {
		req.Respond(nil, err)
		return
	}
	if p.SinceMS < 0 || p.UntilMS < 0 {
		req.Respond(nil, control.InvalidParams("since_ms 和 until_ms 不能为负数"))
		return
	}
	if p.UntilMS > 0 && p.SinceMS > p.UntilMS {
		req.Respond(nil, control.InvalidParams("since_ms 不能大于 until_ms"))
		return
	}

	q := store.ActivityQuery{
		Limit:     clampLimit(p.Limit, defaultHistoryEventsLimit, maxHistoryEventsLimit),
		Offset:    max(0, p.Offset),
		SongID:    strings.TrimSpace(p.SongID),
		PlayID:    strings.TrimSpace(p.PlayID),
		EventType: strings.TrimSpace(p.EventType),
		SinceMS:   p.SinceMS,
		UntilMS:   p.UntilMS,
	}
	events, err := d.session.Features().HistoryEvents(ctx, q)
	if err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	items := make([]rpcActivityEvent, 0, len(events))
	for _, ev := range events {
		items = append(items, projectActivityEvent(ev))
	}
	req.Respond(rpcHistoryEventsResult{
		Items: items,
		Total: len(items),
	}, nil)
}

func (d *Daemon) handleHistoryStats(ctx context.Context, req control.Invocation) {
	var p rpcHistoryStatsParams
	if err := control.DecodeParams(req.Params, &p); err != nil {
		req.Respond(nil, err)
		return
	}
	if p.SinceMS < 0 || p.UntilMS < 0 {
		req.Respond(nil, control.InvalidParams("since_ms 和 until_ms 不能为负数"))
		return
	}
	if p.UntilMS > 0 && p.SinceMS > p.UntilMS {
		req.Respond(nil, control.InvalidParams("since_ms 不能大于 until_ms"))
		return
	}
	topLimit := clampLimit(p.TopLimit, defaultHistoryTopLimit, maxHistoryTopLimit)

	stats, err := d.session.Features().HistoryStats(ctx, p.SinceMS, p.UntilMS, topLimit)
	if err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	req.Respond(projectHistoryStats(stats), nil)
}

func clampLimit(limit, def, maxVal int) int {
	if limit <= 0 {
		return def
	}
	if limit > maxVal {
		return maxVal
	}
	return limit
}

func historySong(song store.Song) rpcHistorySong {
	song = store.NormalizeSong(song)
	base := libraryTrack(song)
	remoteID := song.RemoteID
	if remoteID == "" {
		remoteID = song.ExternalID()
	}
	return rpcHistorySong{
		ID:            base.ID,
		Title:         base.Title,
		CustomTitle:   base.CustomTitle,
		OriginalTitle: base.OriginalTitle,
		Artist:        base.Artist,
		Album:         base.Album,
		Source:        base.Source,
		RemoteID:      remoteID,
		Page:          song.Page,
		PartCount:     base.PartCount,
		Duration:      song.Duration,
		DurationMS:    base.DurationMS,
		Cover:         song.Cover,
		TrackRef:      base.TrackRef,
	}
}

func projectRecentPlayEntry(e store.RecentPlayEntry) rpcRecentPlayEntry {
	return rpcRecentPlayEntry{
		PlayID:            e.PlayID,
		SessionID:         e.SessionID,
		Song:              historySong(e.Song),
		PlaylistID:        e.PlaylistID,
		Origin:            e.Origin,
		StartedAt:         e.StartedAt,
		EndedAt:           e.EndedAt,
		PlayedMS:          e.PlayedMS,
		DurationMS:        e.DurationMS,
		EndReason:         e.EndReason,
		PlayCount:         e.PlayCount,
		ReplayCount:       e.ReplayCount,
		PauseCount:        e.PauseCount,
		SeekCount:         e.SeekCount,
		SwitchedRepeatOne: e.SwitchedRepeatOne,
		AfterRestart:      e.AfterRestart,
		DeviceID:          e.DeviceID,
	}
}

func projectActivityEvent(ev store.ActivityEvent) rpcActivityEvent {
	return rpcActivityEvent{
		ID:         ev.ID,
		TS:         ev.TS,
		SessionID:  ev.SessionID,
		PlayID:     ev.PlayID,
		DeviceID:   ev.DeviceID,
		Client:     ev.Client,
		EventType:  ev.EventType,
		SongID:     ev.SongID,
		PlaylistID: ev.PlaylistID,
		PositionMS: ev.PositionMS,
		DurationMS: ev.DurationMS,
		SongTitle:  ev.SongTitle,
		SongArtist: ev.SongArtist,
		SongSource: ev.SongSource,
		Payload:    decodeActivityPayload(ev.Payload),
	}
}

func decodeActivityPayload(raw string) map[string]any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err == nil && m != nil {
		return m
	}
	return map[string]any{"raw": raw}
}

func projectHistoryStats(stats store.ListeningStats) rpcHistoryStatsResult {
	topSongs := make([]rpcTopSongStat, 0, len(stats.TopSongs))
	for _, s := range stats.TopSongs {
		topSongs = append(topSongs, rpcTopSongStat{
			SongID:         s.SongID,
			Title:          s.Title,
			CustomTitle:    s.CustomTitle,
			Artist:         s.Artist,
			Source:         s.Source,
			PlayCount:      s.PlayCount,
			PlayedMS:       s.PlayedMS,
			CompletedCount: s.Completed,
		})
	}
	topArtists := make([]rpcTopArtistStat, 0, len(stats.TopArtists))
	for _, a := range stats.TopArtists {
		topArtists = append(topArtists, rpcTopArtistStat{
			Artist:    a.Artist,
			PlayCount: a.PlayCount,
			PlayedMS:  a.PlayedMS,
		})
	}
	bySource := stats.BySource
	if bySource == nil {
		bySource = make(map[string]int)
	}
	byEvent := stats.ByEventType
	if byEvent == nil {
		byEvent = make(map[string]int)
	}
	return rpcHistoryStatsResult{
		SinceMS:           stats.SinceMS,
		UntilMS:           stats.UntilMS,
		TotalPlays:        stats.TotalPlays,
		TotalPlayedMS:     stats.TotalPlayedMS,
		CompletedCount:    stats.CompletedCount,
		SkippedCount:      stats.SkippedCount,
		InterruptedCount:  stats.InterruptedCount,
		ReplayCount:       stats.ReplayCount,
		RepeatOneSwitches: stats.RepeatOneSwitches,
		UniqueSongs:       stats.UniqueSongs,
		TopSongs:          topSongs,
		TopArtists:        topArtists,
		BySource:          bySource,
		ByEventType:       byEvent,
	}
}
