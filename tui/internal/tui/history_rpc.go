package tui

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

// ---- Daemon RPC 历史记录查询 ----

type daemonHistorySong struct {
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

func (s daemonHistorySong) toSong() store.Song {
	title := strings.TrimSpace(s.OriginalTitle)
	if title == "" {
		title = s.Title
	}
	extID := strings.TrimSpace(s.RemoteID)
	if extID == "" {
		extID = strings.TrimSpace(s.TrackRef.ExternalID)
	}
	if extID == "" {
		extID = strings.TrimSpace(s.TrackRef.RemoteID)
	}
	page := s.Page
	if page <= 0 {
		page = s.TrackRef.Page
	}
	bvid := ""
	if s.Source == string(source.Bilibili) {
		bvid = extID
	}
	dur := s.Duration
	if dur <= 0 && s.DurationMS > 0 {
		dur = int(s.DurationMS / 1000)
	}
	return store.NormalizeSong(store.Song{
		ID:          s.ID,
		Source:      s.Source,
		RemoteID:    extID,
		BVID:        bvid,
		Page:        page,
		CID:         int64(s.TrackRef.CID),
		PartCount:   s.PartCount,
		Title:       title,
		CustomTitle: strings.TrimSpace(s.CustomTitle),
		Artist:      s.Artist,
		Album:       s.Album,
		Duration:    dur,
		Cover:       s.Cover,
	})
}

type daemonRecentPlayEntry struct {
	PlayID            string            `json:"play_id"`
	SessionID         string            `json:"session_id,omitempty"`
	Song              daemonHistorySong `json:"song"`
	PlaylistID        string            `json:"playlist_id,omitempty"`
	Origin            string            `json:"origin,omitempty"`
	StartedAt         int64             `json:"started_at"`
	EndedAt           int64             `json:"ended_at,omitempty"`
	PlayedMS          int64             `json:"played_ms"`
	DurationMS        int64             `json:"duration_ms"`
	EndReason         string            `json:"end_reason,omitempty"`
	PlayCount         int               `json:"play_count"`
	ReplayCount       int               `json:"replay_count"`
	PauseCount        int               `json:"pause_count"`
	SeekCount         int               `json:"seek_count,omitempty"`
	SwitchedRepeatOne bool              `json:"switched_repeat_one"`
	AfterRestart      bool              `json:"after_restart"`
	DeviceID          string            `json:"device_id,omitempty"`
}

type daemonHistoryRecentResult struct {
	Items  []daemonRecentPlayEntry `json:"items"`
	Dedupe bool                    `json:"dedupe"`
	Total  int                     `json:"total"`
}

type daemonActivityEvent struct {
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

type daemonHistoryEventsResult struct {
	Items []daemonActivityEvent `json:"items"`
	Total int                   `json:"total"`
}

type daemonTopSongStat struct {
	SongID         string `json:"song_id"`
	Title          string `json:"title"`
	CustomTitle    string `json:"custom_title,omitempty"`
	Artist         string `json:"artist"`
	Source         string `json:"source"`
	PlayCount      int    `json:"play_count"`
	PlayedMS       int64  `json:"played_ms"`
	CompletedCount int    `json:"completed_count"`
}

type daemonTopArtistStat struct {
	Artist    string `json:"artist"`
	PlayCount int    `json:"play_count"`
	PlayedMS  int64  `json:"played_ms"`
}

type daemonHistoryStatsResult struct {
	SinceMS           int64                 `json:"since_ms,omitempty"`
	UntilMS           int64                 `json:"until_ms,omitempty"`
	TotalPlays        int                   `json:"total_plays"`
	TotalPlayedMS     int64                 `json:"total_played_ms"`
	CompletedCount    int                   `json:"completed_count"`
	SkippedCount      int                   `json:"skipped_count"`
	InterruptedCount  int                   `json:"interrupted_count"`
	ReplayCount       int                   `json:"replay_count"`
	RepeatOneSwitches int                   `json:"repeat_one_switches"`
	UniqueSongs       int                   `json:"unique_songs"`
	TopSongs          []daemonTopSongStat   `json:"top_songs"`
	TopArtists        []daemonTopArtistStat `json:"top_artists"`
	BySource          map[string]int        `json:"by_source"`
	ByEventType       map[string]int        `json:"by_event_type"`
}

// HistoryRecent 通过 daemon RPC history.recent 拉取最近播放列表。
func (c *DaemonClient) HistoryRecent(ctx context.Context, limit, offset int, dedupe bool) ([]historyRecentItem, error) {
	var res daemonHistoryRecentResult
	if err := c.Call(ctx, "history.recent", map[string]any{
		"limit":  limit,
		"offset": offset,
		"dedupe": dedupe,
	}, &res); err != nil {
		return nil, err
	}
	out := make([]historyRecentItem, 0, len(res.Items))
	for _, it := range res.Items {
		out = append(out, historyRecentItem{
			PlayID:            it.PlayID,
			SessionID:         it.SessionID,
			Song:              it.Song.toSong(),
			PlaylistID:        it.PlaylistID,
			Origin:            it.Origin,
			StartedAt:         it.StartedAt,
			EndedAt:           it.EndedAt,
			PlayedMS:          it.PlayedMS,
			DurationMS:        it.DurationMS,
			EndReason:         it.EndReason,
			PlayCount:         it.PlayCount,
			ReplayCount:       it.ReplayCount,
			PauseCount:        it.PauseCount,
			SeekCount:         it.SeekCount,
			SwitchedRepeatOne: it.SwitchedRepeatOne,
			AfterRestart:      it.AfterRestart,
			DeviceID:          it.DeviceID,
		})
	}
	return out, nil
}

// HistoryEvents 通过 daemon RPC history.events 拉取完整操作时间线。
func (c *DaemonClient) HistoryEvents(ctx context.Context, limit, offset int) ([]historyEventItem, error) {
	var res daemonHistoryEventsResult
	if err := c.Call(ctx, "history.events", map[string]any{
		"limit":  limit,
		"offset": offset,
	}, &res); err != nil {
		return nil, err
	}
	out := make([]historyEventItem, 0, len(res.Items))
	for _, ev := range res.Items {
		out = append(out, historyEventItem{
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
			Payload:    ev.Payload,
		})
	}
	return out, nil
}

// HistoryStats 通过 daemon RPC history.stats 拉取听歌统计汇总。
func (c *DaemonClient) HistoryStats(ctx context.Context, topLimit int) (store.ListeningStats, error) {
	var res daemonHistoryStatsResult
	if err := c.Call(ctx, "history.stats", map[string]any{
		"top_limit": topLimit,
	}, &res); err != nil {
		return store.ListeningStats{}, err
	}
	topSongs := make([]store.TopSongStat, 0, len(res.TopSongs))
	for _, s := range res.TopSongs {
		topSongs = append(topSongs, store.TopSongStat{
			SongID:      s.SongID,
			Title:       s.Title,
			CustomTitle: s.CustomTitle,
			Artist:      s.Artist,
			Source:      s.Source,
			PlayCount:   s.PlayCount,
			PlayedMS:    s.PlayedMS,
			Completed:   s.CompletedCount,
		})
	}
	topArtists := make([]store.TopArtistStat, 0, len(res.TopArtists))
	for _, a := range res.TopArtists {
		topArtists = append(topArtists, store.TopArtistStat{
			Artist:    a.Artist,
			PlayCount: a.PlayCount,
			PlayedMS:  a.PlayedMS,
		})
	}
	bySource := res.BySource
	if bySource == nil {
		bySource = map[string]int{}
	}
	byEvent := res.ByEventType
	if byEvent == nil {
		byEvent = map[string]int{}
	}
	return store.ListeningStats{
		SinceMS:           res.SinceMS,
		UntilMS:           res.UntilMS,
		TotalPlays:        res.TotalPlays,
		TotalPlayedMS:     res.TotalPlayedMS,
		CompletedCount:    res.CompletedCount,
		SkippedCount:      res.SkippedCount,
		InterruptedCount:  res.InterruptedCount,
		ReplayCount:       res.ReplayCount,
		RepeatOneSwitches: res.RepeatOneSwitches,
		UniqueSongs:       res.UniqueSongs,
		TopSongs:          topSongs,
		TopArtists:        topArtists,
		BySource:          bySource,
		ByEventType:       byEvent,
	}, nil
}

func (m *Model) loadHistoryCmd(silent bool) tea.Cmd {
	m.history.gen++
	gen := m.history.gen
	tab := m.history.tab
	dedupe := m.historyDedupe()
	if !silent {
		m.history.busy = true
		m.history.err = ""
	}
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
			defer cancel()
			msg := historyLoadedMsg{gen: gen, tab: tab, dedupe: dedupe}
			switch tab {
			case historyTabTimeline:
				msg.events, msg.err = client.HistoryEvents(ctx, historyEventsFetchLimit, 0)
			case historyTabStats:
				msg.stats, msg.err = client.HistoryStats(ctx, historyStatsTopLimit)
			default:
				msg.recent, msg.err = client.HistoryRecent(ctx, historyRecentFetchLimit, 0, dedupe)
			}
			return msg
		}
	}
	st := m.store
	rec := m.activity
	return func() tea.Msg {
		msg := historyLoadedMsg{gen: gen, tab: tab, dedupe: dedupe}
		if st == nil {
			return msg
		}
		if rec != nil {
			rec.Flush()
		}
		switch tab {
		case historyTabTimeline:
			raw, err := st.ListActivityEvents(store.ActivityQuery{Limit: historyEventsFetchLimit})
			if err != nil {
				msg.err = err
				return msg
			}
			items := make([]historyEventItem, 0, len(raw))
			for _, ev := range raw {
				items = append(items, historyEventItem{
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
					Payload:    decodeEventPayload(ev.Payload),
				})
			}
			msg.events = items
		case historyTabStats:
			msg.stats, msg.err = st.ListeningStats(0, 0, historyStatsTopLimit)
		default:
			raw, err := st.ListRecentPlays(historyRecentFetchLimit, 0, dedupe)
			if err != nil {
				msg.err = err
				return msg
			}
			items := make([]historyRecentItem, 0, len(raw))
			for _, e := range raw {
				items = append(items, historyRecentItem{
					PlayID:            e.PlayID,
					SessionID:         e.SessionID,
					Song:              store.NormalizeSong(e.Song),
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
				})
			}
			msg.recent = items
		}
		return msg
	}
}
