package rpc

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/mobile/wire"
)

const (
	defaultMobileHistoryRecentLimit = 50
	maxMobileHistoryRecentLimit     = 200
	defaultMobileHistoryEventsLimit = 100
	maxMobileHistoryEventsLimit     = 500
	defaultMobileHistoryTopLimit    = 10
	maxMobileHistoryTopLimit        = 50
)

type restartSession interface {
	Restart(context.Context) error
}

type wireRecentPlayEntry struct {
	PlayID            string    `json:"play_id"`
	SessionID         string    `json:"session_id,omitempty"`
	Song              wire.Song `json:"song"`
	PlaylistID        string    `json:"playlist_id,omitempty"`
	Origin            string    `json:"origin,omitempty"`
	StartedAt         int64     `json:"started_at"`
	EndedAt           int64     `json:"ended_at,omitempty"`
	PlayedMS          int64     `json:"played_ms"`
	DurationMS        int64     `json:"duration_ms"`
	EndReason         string    `json:"end_reason,omitempty"`
	PlayCount         int       `json:"play_count"`
	ReplayCount       int       `json:"replay_count"`
	PauseCount        int       `json:"pause_count"`
	SeekCount         int       `json:"seek_count,omitempty"`
	SwitchedRepeatOne bool      `json:"switched_repeat_one"`
	AfterRestart      bool      `json:"after_restart"`
	DeviceID          string    `json:"device_id,omitempty"`
}

type wireHistoryRecentResult struct {
	Items  []wireRecentPlayEntry `json:"items"`
	Dedupe bool                  `json:"dedupe"`
	Total  int                   `json:"total"`
}

type wireActivityEvent struct {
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

type wireHistoryEventsResult struct {
	Items []wireActivityEvent `json:"items"`
	Total int                 `json:"total"`
}

type wireTopSongStat struct {
	SongID         string `json:"song_id"`
	Title          string `json:"title"`
	CustomTitle    string `json:"custom_title,omitempty"`
	Artist         string `json:"artist"`
	Source         string `json:"source"`
	PlayCount      int    `json:"play_count"`
	PlayedMS       int64  `json:"played_ms"`
	CompletedCount int    `json:"completed_count"`
}

type wireTopArtistStat struct {
	Artist    string `json:"artist"`
	PlayCount int    `json:"play_count"`
	PlayedMS  int64  `json:"played_ms"`
}

type wireListeningStats struct {
	SinceMS           int64               `json:"since_ms,omitempty"`
	UntilMS           int64               `json:"until_ms,omitempty"`
	TotalPlays        int                 `json:"total_plays"`
	TotalPlayedMS     int64               `json:"total_played_ms"`
	CompletedCount    int                 `json:"completed_count"`
	SkippedCount      int                 `json:"skipped_count"`
	InterruptedCount  int                 `json:"interrupted_count"`
	ReplayCount       int                 `json:"replay_count"`
	RepeatOneSwitches int                 `json:"repeat_one_switches"`
	UniqueSongs       int                 `json:"unique_songs"`
	TopSongs          []wireTopSongStat   `json:"top_songs"`
	TopArtists        []wireTopArtistStat `json:"top_artists"`
	BySource          map[string]int      `json:"by_source"`
	ByEventType       map[string]int      `json:"by_event_type"`
}

func (c *clientConn) restart(ctx context.Context) (any, error) {
	rs, ok := c.srv.sess.(restartSession)
	if !ok {
		return nil, errMethod
	}
	return empty(rs.Restart(ctx))
}

func (c *clientConn) handleHistory(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	owner, ok := c.srv.sess.(featureSession)
	if !ok {
		return nil, errMethod
	}
	f := owner.Features()

	result, err := func() (any, error) {
		switch method {
		case MethodHistoryRecent:
			var p struct {
				Limit  int   `json:"limit"`
				Offset int   `json:"offset"`
				Dedupe *bool `json:"dedupe"`
			}
			if err := decodeParams(raw, &p); err != nil {
				return nil, errParams
			}
			limit := clampMobileLimit(p.Limit, defaultMobileHistoryRecentLimit, maxMobileHistoryRecentLimit)
			offset := max(0, p.Offset)
			dedupe := true
			if p.Dedupe != nil {
				dedupe = *p.Dedupe
			}
			entries, err := f.HistoryRecent(ctx, limit, offset, dedupe)
			if err != nil {
				return nil, err
			}
			items := make([]wireRecentPlayEntry, 0, len(entries))
			for _, e := range entries {
				items = append(items, projectMobileRecentPlay(e))
			}
			view := wireHistoryRecentResult{
				Items:  items,
				Dedupe: dedupe,
				Total:  len(items),
			}
			if _, err := wire.Marshal(view); err != nil {
				return nil, err
			}
			return view, nil

		case MethodHistoryEvents:
			var p struct {
				Limit     int    `json:"limit"`
				Offset    int    `json:"offset"`
				SongID    string `json:"song_id"`
				PlayID    string `json:"play_id"`
				EventType string `json:"event_type"`
				SinceMS   int64  `json:"since_ms"`
				UntilMS   int64  `json:"until_ms"`
			}
			if err := decodeParams(raw, &p); err != nil {
				return nil, errParams
			}
			if p.SinceMS < 0 || p.UntilMS < 0 || (p.UntilMS > 0 && p.SinceMS > p.UntilMS) {
				return nil, errParams
			}
			q := store.ActivityQuery{
				Limit:     clampMobileLimit(p.Limit, defaultMobileHistoryEventsLimit, maxMobileHistoryEventsLimit),
				Offset:    max(0, p.Offset),
				SongID:    strings.TrimSpace(p.SongID),
				PlayID:    strings.TrimSpace(p.PlayID),
				EventType: strings.TrimSpace(p.EventType),
				SinceMS:   p.SinceMS,
				UntilMS:   p.UntilMS,
			}
			events, err := f.HistoryEvents(ctx, q)
			if err != nil {
				return nil, err
			}
			items := make([]wireActivityEvent, 0, len(events))
			for _, ev := range events {
				items = append(items, projectMobileActivityEvent(ev))
			}
			return wireHistoryEventsResult{
				Items: items,
				Total: len(items),
			}, nil

		case MethodHistoryStats:
			var p struct {
				SinceMS  int64 `json:"since_ms"`
				UntilMS  int64 `json:"until_ms"`
				TopLimit int   `json:"top_limit"`
			}
			if err := decodeParams(raw, &p); err != nil {
				return nil, errParams
			}
			if p.SinceMS < 0 || p.UntilMS < 0 || (p.UntilMS > 0 && p.SinceMS > p.UntilMS) {
				return nil, errParams
			}
			topLimit := clampMobileLimit(p.TopLimit, defaultMobileHistoryTopLimit, maxMobileHistoryTopLimit)
			stats, err := f.HistoryStats(ctx, p.SinceMS, p.UntilMS, topLimit)
			if err != nil {
				return nil, err
			}
			return projectMobileListeningStats(stats), nil

		default:
			return nil, errMethod
		}
	}()
	if err != nil && err != errMethod && err != errParams {
		return nil, featureError{err}
	}
	return result, err
}

func clampMobileLimit(limit, def, maxVal int) int {
	if limit <= 0 {
		return def
	}
	if limit > maxVal {
		return maxVal
	}
	return limit
}

func projectMobileRecentPlay(e store.RecentPlayEntry) wireRecentPlayEntry {
	return wireRecentPlayEntry{
		PlayID:            e.PlayID,
		SessionID:         e.SessionID,
		Song:              wire.FromSong(e.Song),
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

func projectMobileActivityEvent(ev store.ActivityEvent) wireActivityEvent {
	return wireActivityEvent{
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
		Payload:    decodeMobilePayload(ev.Payload),
	}
}

func decodeMobilePayload(raw string) map[string]any {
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

func projectMobileListeningStats(stats store.ListeningStats) wireListeningStats {
	topSongs := make([]wireTopSongStat, 0, len(stats.TopSongs))
	for _, s := range stats.TopSongs {
		topSongs = append(topSongs, wireTopSongStat{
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
	topArtists := make([]wireTopArtistStat, 0, len(stats.TopArtists))
	for _, a := range stats.TopArtists {
		topArtists = append(topArtists, wireTopArtistStat{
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
	return wireListeningStats{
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
