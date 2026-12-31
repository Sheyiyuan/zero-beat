package tui

import (
	"encoding/json"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	corecontrol "github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

// ---- 状态同步与事件应用 ----

func parseDaemonPlaybackState(s string) media.State {
	switch s {
	case "buffering":
		return media.StateBuffering
	case "playing":
		return media.StatePlaying
	case "paused":
		return media.StatePaused
	case "ended":
		return media.StateEnded
	case "failed":
		return media.StateFailed
	default:
		return media.StateIdle
	}
}

func parseDaemonPlayMode(s string) playMode {
	switch s {
	case "loop_one":
		return modeLoopOne
	case "shuffle":
		return modeShuffle
	case "ordered":
		return modeOrdered
	default:
		return modeListLoop
	}
}

func parseDaemonQuality(s string) source.Quality {
	switch s {
	case "high":
		return source.QualityHigh
	case "lossless":
		return source.QualityLossless
	default:
		return source.QualityAuto
	}
}

func mergeDaemonSongFields(base store.Song, info *daemonSongInfo) store.Song {
	origTitle := strings.TrimSpace(info.OriginalTitle)
	if origTitle == "" {
		origTitle = info.Title
	}
	if base.Title == "" {
		base.Title = origTitle
	}
	if info.OriginalTitle != "" || info.CustomTitle != "" || info.Title == base.Title {
		base.CustomTitle = strings.TrimSpace(info.CustomTitle)
	}
	if base.Artist == "" {
		base.Artist = info.Artist
	}
	if base.Album == "" {
		base.Album = info.Album
	}
	if base.Duration == 0 {
		base.Duration = info.Duration
	}
	if base.Cover == "" {
		base.Cover = info.Cover
	}
	if base.Source == "" {
		base.Source = info.Source
	}
	if base.RemoteID == "" {
		base.RemoteID = info.RemoteID
	}
	if base.Page == 0 {
		base.Page = info.Page
	}
	if base.CID == 0 {
		base.CID = info.CID
	}
	if len(info.Extra) > 0 {
		base.Extra = info.Extra
	}
	if info.PartCount > base.PartCount {
		base.PartCount = info.PartCount
	}
	return store.NormalizeSong(base)
}

func (m *Model) resolveDaemonSong(info *daemonSongInfo) *store.Song {
	if info == nil || info.ID == "" {
		return nil
	}
	for i := range m.queue {
		if m.queue[i].ID == info.ID {
			merged := mergeDaemonSongFields(m.queue[i], info)
			return &merged
		}
	}
	origTitle := strings.TrimSpace(info.OriginalTitle)
	if origTitle == "" {
		origTitle = info.Title
	}
	s := store.NormalizeSong(store.Song{
		ID:          info.ID,
		Title:       origTitle,
		CustomTitle: strings.TrimSpace(info.CustomTitle),
		Artist:      info.Artist,
		Album:       info.Album,
		Duration:    info.Duration,
		Cover:       info.Cover,
		Source:      info.Source,
		RemoteID:    info.RemoteID,
		Page:        info.Page,
		CID:         info.CID,
		Extra:       info.Extra,
		PartCount:   info.PartCount,
	})
	return &s
}

func (m *Model) resolveDaemonQueue(items []daemonSongInfo) []store.Song {
	songs := make([]store.Song, 0, len(items))
	for i := range items {
		if s := m.resolveDaemonSong(&items[i]); s != nil {
			songs = append(songs, *s)
		}
	}
	return songs
}

func (m *Model) syncLyricIndex() {
	if len(m.lyricLines) == 0 {
		return
	}
	m.lyricIdx = lyrics.ActiveIndex(m.lyricLines, int(m.position/time.Millisecond))
	if m.lyricFollow {
		m.lyricFocus = m.lyricIdx
	}
}

func (m *Model) onDaemonTrackChanged(next *store.Song) tea.Cmd {
	prevID := ""
	if m.current != nil {
		prevID = m.current.ID
	}
	nextID := ""
	if next != nil {
		nextID = next.ID
	}
	m.current = next
	if prevID == nextID {
		return nil
	}
	if m.lyricBind != nil && m.lyricBind.song.ID != nextID {
		m.lyricBind = nil
	}
	m.clip = nil
	m.clipSongID = ""
	m.clipCache = store.Clip{}
	m.clearLyrics()
	if next == nil {
		if m.inHistoryPlaylist() {
			return m.loadHistoryCmd(true)
		}
		return nil
	}
	cmds := []tea.Cmd{m.lyricsCmd(*next)}
	if clipCmd := m.daemonLoadClipCmd(*next); clipCmd != nil {
		cmds = append(cmds, clipCmd)
	}
	if likeCmd := m.refreshLikeStatusCmd(*next); likeCmd != nil {
		cmds = append(cmds, likeCmd)
	}
	if m.inHistoryPlaylist() {
		cmds = append(cmds, m.loadHistoryCmd(true))
	}
	return tea.Batch(cmds...)
}

func (m *Model) applyDaemonSnapshot(msg daemonSnapshotMsg) tea.Cmd {
	if msg.err != nil {
		m.setError(msg.err)
		return nil
	}
	m.queue = m.resolveDaemonQueue(msg.queue)
	m.queueIdx = clampInt(msg.queueIdx, 0, max(0, len(m.queue)-1))
	if len(m.queue) == 0 {
		m.queueIdx = 0
	}
	if m.queueCursor >= len(m.queue) {
		m.queueCursor = max(0, len(m.queue)-1)
	}
	m.daemonQueueRev = msg.queueRev

	m.state = parseDaemonPlaybackState(msg.state.State)
	m.position = time.Duration(msg.state.PositionMS) * time.Millisecond
	m.duration = time.Duration(msg.state.DurationMS) * time.Millisecond
	m.daemonPosBase = m.position
	if !msg.fetchedAt.IsZero() {
		m.daemonPosAt = msg.fetchedAt
	} else {
		m.daemonPosAt = time.Now()
	}
	m.mode = parseDaemonPlayMode(msg.state.Mode)
	m.volume = msg.state.Volume
	if msg.state.Speed > 0 {
		m.speed = normalizePlaybackSpeed(msg.state.Speed)
	}
	m.muted = msg.state.Muted
	m.playingPlaylistID = msg.state.PlaylistID
	m.fmSource = strings.TrimSpace(msg.state.FMSource)
	m.awaitingStream = m.state == media.StateBuffering

	m.applyDaemonSettings(msg.settings)
	if msg.state.DesktopNotifications != nil {
		m.desktopNotifications = *msg.state.DesktopNotifications
	}
	if msg.state.NotifySound != nil {
		m.notifySound = *msg.state.NotifySound
	}
	if msg.state.NotifyPetBubble != nil {
		m.notifyPetBubble = *msg.state.NotifyPetBubble
	}
	if msg.state.NotifyMusicCard != nil {
		m.notifyMusicCard = *msg.state.NotifyMusicCard
	}

	var cmds []tea.Cmd
	if cmd := m.onDaemonTrackChanged(m.resolveDaemonSong(msg.state.Current)); cmd != nil {
		cmds = append(cmds, cmd)
	}
	m.syncLyricIndex()

	if m.daemon != nil && m.daemon.StartSubscribe(msg.state.Cursor) {
		cmds = append(cmds, waitDaemonEventCmd(m.daemon))
	}
	return tea.Batch(cmds...)
}

func (m *Model) applyDaemonQueue(msg daemonQueueMsg) tea.Cmd {
	if msg.err != nil {
		return nil
	}
	m.queue = m.resolveDaemonQueue(msg.items)
	if len(m.queue) == 0 {
		m.queueIdx = 0
		m.queueCursor = 0
	} else {
		m.queueIdx = clampInt(msg.index, 0, len(m.queue)-1)
		m.queueCursor = clampInt(m.queueCursor, 0, len(m.queue)-1)
	}
	if msg.queueRev != "" {
		m.daemonQueueRev = msg.queueRev
	}
	return nil
}

func (m *Model) applyDaemonEvent(msg daemonEventMsg) tea.Cmd {
	ev := msg.event
	now := msg.receivedAt
	if now.IsZero() {
		now = time.Now()
	}

	switch ev.Type {
	case "playback.track", "playback.track_changed":
		var data struct {
			Track      *daemonSongInfo `json:"track"`
			PlaylistID string          `json:"playlist_id"`
			DurationMS int64           `json:"duration_ms"`
			FMSource   *string         `json:"fm_source"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			return nil
		}
		m.playingPlaylistID = data.PlaylistID
		if data.FMSource != nil {
			m.fmSource = strings.TrimSpace(*data.FMSource)
		}
		if data.DurationMS >= 0 {
			m.duration = time.Duration(data.DurationMS) * time.Millisecond
		}
		m.position = 0
		m.daemonPosBase = 0
		m.daemonPosAt = now
		return m.onDaemonTrackChanged(m.resolveDaemonSong(data.Track))

	case "playback.state":
		var data struct {
			State      string          `json:"state"`
			PositionMS int64           `json:"position_ms"`
			DurationMS int64           `json:"duration_ms"`
			Track      *daemonSongInfo `json:"track"`
			PlaylistID string          `json:"playlist_id"`
			FMSource   *string         `json:"fm_source"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			return nil
		}
		m.state = parseDaemonPlaybackState(data.State)
		m.awaitingStream = m.state == media.StateBuffering
		m.position = time.Duration(maxInt64(0, data.PositionMS)) * time.Millisecond
		if data.DurationMS >= 0 {
			m.duration = time.Duration(data.DurationMS) * time.Millisecond
		}
		m.daemonPosBase = m.position
		m.daemonPosAt = now
		m.playingPlaylistID = data.PlaylistID
		if data.FMSource != nil {
			m.fmSource = strings.TrimSpace(*data.FMSource)
		}
		cmd := m.onDaemonTrackChanged(m.resolveDaemonSong(data.Track))
		m.syncLyricIndex()
		return cmd

	case corecontrol.EventPlaybackSeeked:
		var data struct {
			Track      *daemonSongInfo `json:"track"`
			PositionMS int64           `json:"position_ms"`
			DurationMS int64           `json:"duration_ms"`
			State      string          `json:"state"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			return nil
		}
		m.position = time.Duration(maxInt64(0, data.PositionMS)) * time.Millisecond
		m.daemonPosBase = m.position
		m.daemonPosAt = now
		if data.DurationMS > 0 {
			m.duration = time.Duration(data.DurationMS) * time.Millisecond
		}
		if data.State != "" {
			m.state = parseDaemonPlaybackState(data.State)
			m.awaitingStream = m.state == media.StateBuffering
		}
		cmd := m.onDaemonTrackChanged(m.resolveDaemonSong(data.Track))
		m.syncLyricIndex()
		return cmd

	case "queue.updated":
		var data struct {
			Length        int     `json:"length"`
			Index         int     `json:"index"`
			QueueRevision string  `json:"queue_revision"`
			FMSource      *string `json:"fm_source"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			return nil
		}
		if data.FMSource != nil {
			m.fmSource = strings.TrimSpace(*data.FMSource)
		}
		if data.QueueRevision != "" {
			m.daemonQueueRev = data.QueueRevision
		}
		if data.Length == 0 {
			m.queue = nil
			m.queueIdx = 0
			m.queueCursor = 0
			return nil
		}
		if data.Index >= 0 {
			m.queueIdx = data.Index
		}
		return m.daemonFetchQueueCmd()

	case "playback.mode":
		var data struct {
			Mode string `json:"mode"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			return nil
		}
		if data.Mode != "" {
			m.mode = parseDaemonPlayMode(data.Mode)
		}
		return nil

	case "playback.settings":
		var data struct {
			Changes map[string]json.RawMessage `json:"changes"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			return nil
		}
		m.applyDaemonSettingsChanges(data.Changes)
		return nil

	case "active_playlist_changed":
		var data struct {
			PlaylistID string `json:"playlist_id"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			return nil
		}
		m.playingPlaylistID = data.PlaylistID
		return nil

	case corecontrol.EventPlaybackFailed:
		var data struct {
			Notice  string `json:"notice"`
			Error   string `json:"error"`
			Message string `json:"message"`
			Reason  string `json:"reason"`
		}
		_ = json.Unmarshal(ev.Data, &data)
		m.state = media.StateFailed
		m.awaitingStream = false
		text := strings.TrimSpace(data.Notice)
		if text == "" {
			text = strings.TrimSpace(data.Error)
		}
		if text == "" {
			text = strings.TrimSpace(data.Message)
		}
		if text == "" {
			text = strings.TrimSpace(data.Reason)
		}
		if text == "" {
			text = "播放失败"
		}
		m.setNotice(text, true)
		return nil

	case corecontrol.EventQueueEnded:
		m.setNotice("已播放到队尾", false)
		return nil

	case corecontrol.EventAuthChanged:
		m.clearLikedCache()
		return tea.Batch(m.daemonFetchSourcesCmd(), m.loadUsersCmd())

	case corecontrol.EventLyricsChanged:
		if m.current == nil {
			return nil
		}
		cmds := []tea.Cmd{m.lyricsCmd(*m.current)}
		if clipCmd := m.daemonLoadClipCmd(*m.current); clipCmd != nil {
			cmds = append(cmds, clipCmd)
		}
		return tea.Batch(cmds...)

	case corecontrol.EventSettingsChanged:
		return m.daemonFetchSettingsCmd()

	case corecontrol.EventDownloadChanged:
		if m.view == viewDownloads {
			return m.loadDownloadsCmd()
		}
		return tea.Batch(m.daemonFetchDownloadTasksCmd(), m.loadDownloadedSetCmd())

	case corecontrol.EventSyncChanged:
		return m.syncStatusCmd()

	case "library.changed":
		cmds := []tea.Cmd{m.loadLocalPlaylistsCmd()}
		if m.current != nil {
			if aliasCmd := m.daemonFetchAliasCmd(m.current.ID); aliasCmd != nil {
				cmds = append(cmds, aliasCmd)
			}
		}
		if m.view == viewDownloads {
			m.downloadsBusy = true
			cmds = append(cmds, m.loadDownloadsCmd())
		} else {
			cmds = append(cmds, m.loadDownloadedSetCmd())
		}
		if m.inPlaylistManage() {
			cmds = append(cmds, m.reloadPlaylistManageCmd())
		}
		if m.inHistoryPlaylist() {
			cmds = append(cmds, m.loadHistoryCmd(true))
		}
		return tea.Batch(cmds...)
	}
	return nil
}

func (m *Model) applyDaemonSettings(settings daemonSettings) {
	if settings.Speed > 0 {
		m.reanchorDaemonPosition()
		m.speed = normalizePlaybackSpeed(settings.Speed)
	}
	m.quality = parseDaemonQuality(settings.Quality)
	m.autoGain = settings.AutoGain
	if settings.AutoGainSupported != nil {
		v := *settings.AutoGainSupported
		m.daemonAutoGainSupported = &v
	}
	m.localFirst = settings.LocalFirst
	m.desktopNotifications = settings.DesktopNotifications
	m.notifySound = settings.NotifySound
	if settings.NotifyPetBubble != nil {
		m.notifyPetBubble = *settings.NotifyPetBubble
	}
	if settings.NotifyMusicCard != nil {
		m.notifyMusicCard = *settings.NotifyMusicCard
	}
	m.compDB = settings.CompDB
	m.songCompDB = settings.SongCompDB
	if settings.SleepUntil != nil && strings.TrimSpace(*settings.SleepUntil) != "" {
		if t, err := time.Parse(time.RFC3339Nano, *settings.SleepUntil); err == nil {
			m.sleepUntil = t
		}
	} else {
		m.sleepUntil = time.Time{}
	}
	if settings.LastAddPlaylist != "" {
		m.lastAddPlaylistID = settings.LastAddPlaylist
	}
	if m.playingPlaylistID == "" && settings.PlayingPlaylist != "" {
		m.playingPlaylistID = settings.PlayingPlaylist
	}
	m.applyDaemonTheme(settings.Theme, settings.ThemePalette)
}

func (m *Model) applyDaemonTheme(modeStr, paletteStr string) {
	modeStr = strings.TrimSpace(modeStr)
	paletteStr = strings.TrimSpace(paletteStr)
	if modeStr == "" && paletteStr == "" {
		return
	}
	if modeStr == m.daemonThemeMode && paletteStr == m.daemonThemePalette {
		return
	}
	m.daemonThemeMode = modeStr
	m.daemonThemePalette = paletteStr
	p, err := resolveThemeValues(modeStr, paletteStr)
	applyTheme(p)
	if err != nil {
		m.setNotice("主题配置无效，已回退："+err.Error(), true)
	}
}

func (m *Model) applyDaemonSettingsChanges(changes map[string]json.RawMessage) {
	for k, raw := range changes {
		switch k {
		case "volume":
			var v float64
			if json.Unmarshal(raw, &v) == nil {
				m.volume = clamp01(v)
			}
		case "speed":
			var v float64
			if json.Unmarshal(raw, &v) == nil && v > 0 {
				m.reanchorDaemonPosition()
				m.speed = normalizePlaybackSpeed(v)
			}
		case "muted":
			var v bool
			if json.Unmarshal(raw, &v) == nil {
				m.muted = v
			}
		case "quality":
			var v string
			if json.Unmarshal(raw, &v) == nil {
				m.quality = parseDaemonQuality(v)
			}
		case "auto_gain":
			var v bool
			if json.Unmarshal(raw, &v) == nil {
				m.autoGain = v
			}
		case "local_first":
			var v bool
			if json.Unmarshal(raw, &v) == nil {
				m.localFirst = v
			}
		case "desktop_notifications":
			var v bool
			if json.Unmarshal(raw, &v) == nil {
				m.desktopNotifications = v
			}
		case "notify_sound":
			var v bool
			if json.Unmarshal(raw, &v) == nil {
				m.notifySound = v
			}
		case "notify_pet_bubble":
			var v bool
			if json.Unmarshal(raw, &v) == nil {
				m.notifyPetBubble = v
			}
		case "notify_music_card":
			var v bool
			if json.Unmarshal(raw, &v) == nil {
				m.notifyMusicCard = v
			}
		case "comp_db":
			var v float64
			if json.Unmarshal(raw, &v) == nil {
				m.compDB = v
			}
		case "song_comp_db":
			var v float64
			if json.Unmarshal(raw, &v) == nil {
				m.songCompDB = v
			}
		case "sleep_until":
			var v *string
			if json.Unmarshal(raw, &v) == nil {
				if v == nil || strings.TrimSpace(*v) == "" {
					m.sleepUntil = time.Time{}
				} else if t, err := time.Parse(time.RFC3339Nano, *v); err == nil {
					m.sleepUntil = t
				}
			}
		}
	}
}

// daemonLivePosition 返回薄客户端按本地时钟平滑插值后的当前播放位置。
func (m *Model) daemonLivePosition() time.Duration {
	if m.daemonDisconnected || m.state != media.StatePlaying || m.daemonPosAt.IsZero() {
		return m.position
	}
	elapsed := time.Duration(float64(time.Since(m.daemonPosAt)) * m.playbackSpeed())
	pos := m.daemonPosBase + elapsed
	if pos < 0 {
		pos = 0
	}
	if m.duration > 0 && pos > m.duration {
		pos = m.duration
	}
	return pos
}

func (m *Model) reanchorDaemonPosition() {
	if !m.isDaemonClient() || m.daemonDisconnected || m.state != media.StatePlaying || m.daemonPosAt.IsZero() {
		return
	}
	m.position = m.daemonLivePosition()
	m.daemonPosBase = m.position
	m.daemonPosAt = time.Now()
}

func (m *Model) tickDaemonPosition() {
	if m.daemonDisconnected {
		return
	}
	if m.state == media.StatePlaying && !m.daemonPosAt.IsZero() {
		m.position = m.daemonLivePosition()
	}
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
