package tui

import (
	"math"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

// ---- 独立模式 ActivityRecorder 生命周期与打点 ----

func (m *Model) initActivity() {
	if m.isDaemonClient() || m.store == nil || m.activity != nil {
		return
	}
	rec := app.NewActivityRecorder(m.store, "", "tui")
	m.activity = rec
	_ = rec.StartSession()
}

func (m *Model) stopActivity() {
	if m.activity == nil {
		return
	}
	m.activity.StopSession()
	m.activity = nil
}

func (m *Model) closeActivityIfAttached() {
	if m.activity == nil {
		return
	}
	m.activity.Close()
	m.activity = nil
}

func (m *Model) activityModeName(mode playMode) string {
	switch mode {
	case modeLoopOne:
		return "repeat_one"
	case modeShuffle:
		return "shuffle"
	case modeOrdered:
		return "ordered"
	default:
		return "list_loop"
	}
}

func (m *Model) activityOrigin() string {
	if m.playingPlaylistID != "" {
		return "playlist"
	}
	if m.inHistoryPlaylist() {
		return "history"
	}
	return "queue"
}

func (m *Model) activityStartPlay(song store.Song, startAt time.Duration, durMS int64) {
	if m.isDaemonClient() || m.activity == nil || (m.clip != nil && m.clip.previewing) {
		return
	}
	m.activity.StartPlay(song, m.playingPlaylistID, m.activityOrigin(), startAt.Milliseconds(), durMS)
}

func (m *Model) activityMarkPlaying(song store.Song, durMS int64) {
	if m.isDaemonClient() || m.activity == nil || (m.clip != nil && m.clip.previewing) {
		return
	}
	if !m.activity.HasActivePlay() || m.activity.ActiveSongID() != song.ID {
		m.activity.StartPlay(song, m.playingPlaylistID, m.activityOrigin(), m.position.Milliseconds(), durMS)
	}
	m.activity.MarkPlaying(m.position.Milliseconds(), durMS)
}

func (m *Model) activityPause(reason string) {
	if m.isDaemonClient() || m.activity == nil || (m.clip != nil && m.clip.previewing) {
		return
	}
	m.activity.RecordPause(m.position.Milliseconds(), reason)
}

func (m *Model) activityResume() {
	if m.isDaemonClient() || m.activity == nil || (m.clip != nil && m.clip.previewing) {
		return
	}
	m.activity.RecordResume(m.position.Milliseconds())
}

func (m *Model) activityReplay(fromMS int64) {
	if m.isDaemonClient() || m.activity == nil || (m.clip != nil && m.clip.previewing) {
		return
	}
	if m.current != nil && (!m.activity.HasActivePlay() || m.activity.ActiveSongID() != m.current.ID) {
		m.activity.StartPlay(*m.current, m.playingPlaylistID, m.activityOrigin(), 0, m.duration.Milliseconds())
	}
	m.activity.RecordReplay(fromMS)
}

func (m *Model) activitySeek(fromMS, toMS int64) {
	if m.isDaemonClient() || m.activity == nil || (m.clip != nil && m.clip.previewing) {
		return
	}
	m.activity.RecordSeek(fromMS, toMS)
}

func (m *Model) activityComplete(reason string) {
	if m.isDaemonClient() || m.activity == nil || (m.clip != nil && m.clip.previewing) {
		return
	}
	m.activity.CompletePlay(m.position.Milliseconds(), reason)
}

func (m *Model) activitySkip(direction, reason string) {
	if m.isDaemonClient() || m.activity == nil || (m.clip != nil && m.clip.previewing) {
		return
	}
	if m.activity.HasActivePlay() {
		m.activity.SkipPlay(direction, reason, m.position.Milliseconds())
	}
}

func (m *Model) activityStop(reason string) {
	if m.isDaemonClient() || m.activity == nil {
		return
	}
	m.activity.StopPlay(m.position.Milliseconds(), reason)
}

func (m *Model) activityFail(err error) {
	if m.isDaemonClient() || m.activity == nil {
		return
	}
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	m.activity.FailPlay(m.position.Milliseconds(), msg)
}

func (m *Model) activityModeChange(prev, next playMode) {
	if m.isDaemonClient() || m.activity == nil || prev == next {
		return
	}
	m.activity.RecordModeChange(m.activityModeName(prev), m.activityModeName(next))
}

func (m *Model) activityQualityChange(prev, next source.Quality) {
	if m.isDaemonClient() || m.activity == nil || prev == next {
		return
	}
	m.activity.RecordQualityChange(qualityName(prev), qualityName(next))
}

func (m *Model) activitySleepTimerSet(until time.Time) {
	if m.isDaemonClient() || m.activity == nil {
		return
	}
	mins := 0.0
	if !until.IsZero() {
		mins = math.Round(time.Until(until).Minutes())
	}
	m.activity.RecordSleepTimerSet(mins)
}

func (m *Model) activityQueueAdd(action string, song store.Song, idx int) {
	if m.isDaemonClient() || m.activity == nil {
		return
	}
	m.activity.RecordQueueEvent(app.EventQueueAdd, &song, map[string]any{
		"action": action,
		"index":  idx,
	})
}

func (m *Model) activityQueueRemove(song store.Song, idx int, wasCurrent bool) {
	if m.isDaemonClient() || m.activity == nil {
		return
	}
	m.activity.RecordQueueEvent(app.EventQueueRemove, &song, map[string]any{
		"index":       idx,
		"was_current": wasCurrent,
	})
}

func (m *Model) activityQueueReorder(song store.Song, fromIdx, delta, toIdx int) {
	if m.isDaemonClient() || m.activity == nil {
		return
	}
	m.activity.RecordQueueEvent(app.EventQueueReorder, &song, map[string]any{
		"from_index": fromIdx,
		"delta":      delta,
		"to_index":   toIdx,
	})
}

func (m *Model) activityQueueClear(removedCount int) {
	if m.isDaemonClient() || m.activity == nil {
		return
	}
	m.activity.RecordQueueEvent(app.EventQueueClear, nil, map[string]any{
		"removed_count": removedCount,
	})
}

func (m *Model) activityHeartbeat() {
	if m.isDaemonClient() || m.activity == nil {
		return
	}
	m.activity.Heartbeat(m.position.Milliseconds())
}

func (m *Model) activitySessionRestore(song store.Song, pos time.Duration) {
	if m.isDaemonClient() || m.activity == nil {
		return
	}
	m.activity.RecordSessionRestore(song, m.playingPlaylistID, pos.Milliseconds())
}
