package coreclient

import (
	"encoding/json"
	"strconv"
	"strings"
)

// CoreInfo matches Zero Core's `core.info` RPC response.
type CoreInfo struct {
	Version      string   `json:"version"`
	PID          int      `json:"pid"`
	DataDir      string   `json:"data_dir"`
	SocketPath   string   `json:"socket_path"`
	WSAddr       string   `json:"ws_addr,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// SongInfo describes the currently playing track from `player.state`.
type SongInfo struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	CustomTitle   string `json:"custom_title,omitempty"`
	OriginalTitle string `json:"original_title,omitempty"`
	Artist        string `json:"artist"`
	Album         string `json:"album,omitempty"`
	Duration      int    `json:"duration,omitempty"`
	Source        string `json:"source,omitempty"`
	CoverPath     string `json:"cover_path,omitempty"`
}

// DisplayTitle returns the preferred song title.
func (s *SongInfo) DisplayTitle() string {
	if s == nil {
		return ""
	}
	if t := strings.TrimSpace(s.CustomTitle); t != "" {
		return t
	}
	if t := strings.TrimSpace(s.Title); t != "" {
		return t
	}
	return strings.TrimSpace(s.OriginalTitle)
}

// PlayerState matches Zero Core's `player.state` RPC response.
type PlayerState struct {
	Current    *SongInfo `json:"current"`
	State      string    `json:"state"` // playing, paused, buffering, idle, ended, failed
	PositionMS int64     `json:"position_ms"`
	DurationMS int64     `json:"duration_ms"`
	Mode       string    `json:"mode"` // ordered, list_loop, loop_one, shuffle
	Volume     float64   `json:"volume"`
	Speed      float64   `json:"speed"`
	Muted      bool      `json:"muted"`
	PlaylistID string    `json:"playlist_id,omitempty"`
}

// RPCLyricLine matches one item inside Zero Core's `lyrics.get` response `lines` array.
type RPCLyricLine struct {
	StartMS     int64  `json:"start_ms"`
	Text        string `json:"text"`
	Translation string `json:"translation,omitempty"`
}

// LyricsResult matches Zero Core's `lyrics.get` (and legacy `library.lyrics.get`).
type LyricsResult struct {
	SongID    string         `json:"song_id"`
	Cached    bool           `json:"cached"`
	Synced    bool           `json:"synced"`
	OffsetMS  int            `json:"offset_ms"`
	Source    string         `json:"source,omitempty"`
	Scope     string         `json:"scope,omitempty"`
	Lines     []RPCLyricLine `json:"lines,omitempty"`
	PlainText string         `json:"plain_text,omitempty"`
	SyncedLRC string         `json:"synced_lrc,omitempty"`
}

// ParsedLines converts structured `lyrics.get` lines (or legacy `synced_lrc`) into sorted LyricLines.
func (r LyricsResult) ParsedLines() []LyricLine {
	if len(r.Lines) > 0 {
		out := make([]LyricLine, 0, len(r.Lines))
		for _, ln := range r.Lines {
			text := strings.TrimSpace(ln.Text)
			if text == "" {
				continue
			}
			out = append(out, LyricLine{
				TimeMS: ln.StartMS,
				Text:   text,
			})
		}
		if len(out) > 0 {
			return out
		}
	}
	if strings.TrimSpace(r.SyncedLRC) != "" {
		return ParseLRC(r.SyncedLRC)
	}
	return nil
}

// TagsResult matches `library.tags.get`.
type TagsResult struct {
	SongID       string   `json:"song_id"`
	Found        bool     `json:"found"`
	Tags         []string `json:"tags"`
	Summary      string   `json:"summary"`
	Instrumental *bool    `json:"instrumental,omitempty"`
	Energy       string   `json:"energy"`
}

// SettingsState matches Zero Core's `settings.get` RPC response fields relevant to playback.
type SettingsState struct {
	Volume               float64 `json:"volume"`
	Muted                bool    `json:"muted"`
	CompDB               float64 `json:"comp_db"`
	SongCompDB           float64 `json:"song_comp_db"`
	DesktopNotifications bool    `json:"desktop_notifications"`
	NotifySound          bool    `json:"notify_sound"`
	NotifyPetBubble      bool    `json:"notify_pet_bubble"`
	NotifyMusicCard      bool    `json:"notify_music_card"`
}

// LikeStatus matches Zero Core's `player.like_status` RPC response.
type LikeStatus struct {
	SongID    string `json:"song_id"`
	Liked     bool   `json:"liked"`
	Supported bool   `json:"supported"`
}

// Event matches a single pushed event item from Zero Core's `events.subscribe` stream.
type Event struct {
	ID   string          `json:"id,omitempty"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

// CoverEventData matches the `data` payload of a `playback.cover` event.
type CoverEventData struct {
	SongID    string `json:"song_id"`
	CoverPath string `json:"cover_path"`
}

// EventBatch matches Zero Core's `events.subscribe` initial reply and `events.batch` notifications.
type EventBatch struct {
	Cursor string  `json:"cursor"`
	Events []Event `json:"events"`
}

// ParseEnergyValue maps Zero Core's `tags.energy` string ("low"/"medium"/"high" or numeric) to [0, 1].
func ParseEnergyValue(raw string) (float64, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, false
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		if v > 1.0 && v <= 100.0 {
			v /= 100.0
		}
		if v < 0 {
			v = 0
		} else if v > 1 {
			v = 1
		}
		return v, true
	}
	switch s {
	case "low", "soft", "calm", "chill", "quiet", "slow", "ballad", "ambient", "轻柔", "舒缓", "低":
		return 0.16, true
	case "medium", "mid", "moderate", "normal", "pop", "balanced", "中等", "中", "常规":
		return 0.55, true
	case "high", "rock", "intense", "energetic", "upbeat", "fast", "dense", "高", "燃", "激烈":
		return 0.90, true
	default:
		return 0, false
	}
}
