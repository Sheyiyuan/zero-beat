package session

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	coresync "github.com/sheyiyuan/zero-beat/core/sync"
)

// Activity 返回当前会话持有的统一行为事件记录器。
func (s *Session) Activity() *app.ActivityRecorder {
	if s == nil {
		return nil
	}
	return s.activity
}

// Restart 将当前曲目从头重播，并记录一条 replay 事件。
func (s *Session) Restart(ctx context.Context) error {
	return s.call(ctx, func() error {
		song, ok := s.resumeTarget()
		if !ok {
			return ErrNotFound
		}
		fromMS := s.currentPosMS()
		s.autoHold.Store(false)
		s.pendingResumeNotice = ""
		s.clearSavedProgress(song.ID)

		if s.activity != nil && s.activity.HasActivePlay() && s.activity.ActiveSongID() == song.ID {
			s.activity.RecordReplay(fromMS)
		} else {
			if s.activity != nil && s.activity.HasActivePlay() {
				s.activity.SkipPlay("switch", "restart", fromMS)
			}
			s.onActivityStartPlay(song, s.currentPlaylistID(), "queue", 0, false)
			if s.activity != nil {
				s.activity.RecordReplay(fromMS)
			}
		}

		if s.playbackID != "" && s.engine != nil && s.engine.State() != media.StateIdle && s.engine.CurrentStream().URL != "" {
			stream := s.engine.CurrentStream()
			if stream.ExpiresAt.IsZero() || s.now().Before(stream.ExpiresAt) {
				if err := s.engine.Seek(ctx, s.playbackID, 0); err == nil {
					if s.engine.State() == media.StatePaused {
						_ = s.engine.Resume(ctx, s.playbackID)
					}
					s.ctrl.SetPosition(0)
					s.setPlaybackState(media.StatePlaying)
					s.playWhenReady = true
					s.intent.PlayWhenReady = true
					s.ctrl.Persist()
					s.publish()
					return nil
				}
			}
		}

		s.startPlay(song, 0, 0, PlayIntent{PlayWhenReady: true})
		return nil
	})
}

func (s *Session) initActivity(opt OpenOptions) {
	if s == nil || s.store == nil {
		return
	}
	deviceID := strings.TrimSpace(opt.DeviceID)
	if deviceID == "" {
		deviceID = s.resolveActivityDeviceID()
	}
	client := strings.TrimSpace(opt.Client)
	if client == "" {
		if strings.EqualFold(opt.Platform, "android") {
			client = "mobile"
		} else {
			client = "daemon"
		}
	}
	rec := app.NewActivityRecorder(s.store, deviceID, client)
	if s.virtual {
		rec.SetClock(s.now)
	}
	s.activity = rec
	if s.svc != nil {
		s.svc.SetActivityRecorder(rec)
	}
	_ = rec.StartSession()
}

func (s *Session) resolveActivityDeviceID() string {
	if s.dir != "" {
		if st, err := coresync.LoadState(filepath.Join(s.dir, "sync", "state.json")); err == nil && strings.TrimSpace(st.Device) != "" {
			return strings.TrimSpace(st.Device)
		}
	}
	if s.store != nil {
		if existing := strings.TrimSpace(s.store.Setting("activity_device_id", "")); existing != "" {
			return existing
		}
		id := coresync.DeviceID()
		_ = s.store.SetSetting("activity_device_id", id)
		return id
	}
	return coresync.DeviceID()
}

func (s *Session) stopActivity() {
	if s == nil || s.activity == nil {
		return
	}
	s.activity.StopSession()
}

func (s *Session) onQueueRestored(song store.Song, pos time.Duration) {
	if s == nil || s.activity == nil {
		return
	}
	s.activity.RecordSessionRestore(song, s.currentPlaylistID(), pos.Milliseconds())
}

func (s *Session) onActivityTick() {
	if s == nil || s.activity == nil {
		return
	}
	s.activity.Heartbeat(s.currentPosMS())
}

func (s *Session) currentPosMS() int64 {
	if s == nil {
		return 0
	}
	if s.engine != nil && s.playbackID != "" {
		if pos := s.engine.Position(); pos > 0 {
			return pos.Milliseconds()
		}
	}
	if s.ctrl != nil {
		return s.ctrl.Position().Milliseconds()
	}
	return 0
}

func (s *Session) currentDurMS(song store.Song) int64 {
	if s != nil && s.ctrl != nil {
		if d := s.ctrl.Duration(); d > 0 {
			return d.Milliseconds()
		}
	}
	if song.Duration > 0 {
		return int64(song.Duration) * 1000
	}
	return 0
}

func (s *Session) currentPlaylistID() string {
	if s == nil || s.svc == nil {
		return ""
	}
	return s.svc.Preferences().PlayingPlaylist
}

func (s *Session) onActivityStartPlay(song store.Song, playlistID, origin string, startAt time.Duration, preserveRun bool) {
	if s == nil || s.activity == nil || preserveRun {
		return
	}
	s.activity.StartPlay(song, playlistID, origin, startAt.Milliseconds(), s.currentDurMS(song))
}

func (s *Session) onActivityEngineState(st media.State) {
	if s == nil || s.activity == nil {
		return
	}
	if st == media.StatePlaying {
		var durMS int64
		if s.engine != nil {
			durMS = s.engine.Duration().Milliseconds()
		}
		if durMS <= 0 && s.ctrl != nil {
			durMS = s.ctrl.Duration().Milliseconds()
		}
		s.activity.MarkPlaying(s.currentPosMS(), durMS)
	}
}

func (s *Session) onActivityPause(reason string) {
	if s == nil || s.activity == nil {
		return
	}
	s.activity.RecordPause(s.currentPosMS(), reason)
}

func (s *Session) onActivityResume() {
	if s == nil || s.activity == nil {
		return
	}
	s.activity.RecordResume(s.currentPosMS())
}

func (s *Session) onActivitySeek(fromMS, toMS int64) {
	if s == nil || s.activity == nil {
		return
	}
	s.activity.RecordSeek(fromMS, toMS)
}

func (s *Session) onActivityComplete(reason string) {
	if s == nil || s.activity == nil {
		return
	}
	s.activity.CompletePlay(s.currentPosMS(), reason)
}

func (s *Session) onActivitySkip(direction, reason string) {
	if s == nil || s.activity == nil {
		return
	}
	s.activity.SkipPlay(direction, reason, s.currentPosMS())
}

func (s *Session) onActivityStop(reason string) {
	if s == nil || s.activity == nil {
		return
	}
	s.activity.StopPlay(s.currentPosMS(), reason)
}

func (s *Session) onActivityFail(err error) {
	if s == nil || s.activity == nil {
		return
	}
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	s.activity.FailPlay(s.currentPosMS(), msg)
}

func (s *Session) onActivityModeChange(prev, next player.Mode) {
	if s == nil || s.activity == nil {
		return
	}
	s.activity.RecordModeChange(modeActivityName(prev), modeActivityName(next))
}

func (s *Session) onActivityQualityChange(prev, next source.Quality) {
	if s == nil || s.activity == nil {
		return
	}
	s.activity.RecordQualityChange(qualityActivityName(prev), qualityActivityName(next))
}

func (s *Session) onActivitySleepTimerSet(minutes float64) {
	if s == nil || s.activity == nil {
		return
	}
	s.activity.RecordSleepTimerSet(minutes)
}

func (s *Session) onActivityQueueAdd(action string, song store.Song, index int) {
	if s == nil || s.activity == nil {
		return
	}
	s.activity.RecordQueueEvent(app.EventQueueAdd, &song, map[string]any{
		"action": action,
		"index":  index,
	})
}

func (s *Session) onActivityQueueRemove(song store.Song, index int, wasCurrent bool) {
	if s == nil || s.activity == nil {
		return
	}
	s.activity.RecordQueueEvent(app.EventQueueRemove, &song, map[string]any{
		"index":       index,
		"was_current": wasCurrent,
	})
}

func (s *Session) onActivityQueueReorder(song store.Song, fromIndex, delta, toIndex int) {
	if s == nil || s.activity == nil {
		return
	}
	s.activity.RecordQueueEvent(app.EventQueueReorder, &song, map[string]any{
		"from_index": fromIndex,
		"delta":      delta,
		"to_index":   toIndex,
	})
}

func (s *Session) onActivityQueueClear(removedCount int) {
	if s == nil || s.activity == nil {
		return
	}
	s.activity.RecordQueueEvent(app.EventQueueClear, nil, map[string]any{
		"removed_count": removedCount,
	})
}

func modeActivityName(m player.Mode) string {
	switch m {
	case player.ModeLoopOne:
		return "repeat_one"
	case player.ModeShuffle:
		return "shuffle"
	case player.ModeOrdered:
		return "ordered"
	default:
		return "list_loop"
	}
}

func qualityActivityName(q source.Quality) string {
	switch q {
	case source.QualityHigh:
		return "high"
	case source.QualityLossless:
		return "lossless"
	default:
		return "auto"
	}
}
