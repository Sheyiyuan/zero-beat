package session

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

const (
	progressMinMS         int64 = 5_000
	progressNearEndRemMS  int64 = 15_000
	progressLongAudioMS   int64 = 10 * 60 * 1000
	progressLongAudioSec        = 600
	progressTickSaveEvery       = 5 * time.Second
	minPlaybackSpeed            = 0.5
	maxPlaybackSpeed            = 2.0
	defaultPlaybackSpeed        = 1.0
)

// ShouldRememberProgress 供无注册表的旧调用方判断单集及长音频的续播策略。
func ShouldRememberProgress(song store.Song, durationMS int64, clip store.Clip) bool {
	return shouldRememberProgress(nil, song, durationMS, clip)
}

func shouldRememberProgress(reg *source.Registry, song store.Song, durationMS int64, clip store.Clip) bool {
	if clip.Active() {
		return false
	}
	return durationMS >= progressLongAudioMS ||
		(durationMS == 0 && song.Duration >= progressLongAudioSec) || reg.IsEpisode(app.RefFromSong(song))
}

func isResumableProgress(posMS, durMS int64) bool {
	if posMS < progressMinMS {
		return false
	}
	if durMS > 0 && (posMS >= durMS*95/100 || durMS-posMS <= progressNearEndRemMS) {
		return false
	}
	return true
}

func formatMMSS(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	total := ms / 1000
	h := total / 3600
	m := (total % 3600) / 60
	sec := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, sec)
	}
	return fmt.Sprintf("%02d:%02d", m, sec)
}

func (s *Session) progressDurMS(song store.Song) int64 {
	if s.engine != nil && s.playbackID != "" {
		if d := s.engine.Duration(); d > 0 {
			return d.Milliseconds()
		}
	}
	return s.currentDurMS(song)
}

func (s *Session) notifyProgressSync(songID string) {
	if s == nil || s.features == nil {
		return
	}
	songID = strings.TrimSpace(songID)
	if songID == "" || strings.HasPrefix(songID, "local:") {
		return
	}
	s.features.notifyProgressChanged()
}

func (s *Session) saveCurrentProgress(notifySync bool) {
	if s == nil || s.store == nil || s.ctrl == nil {
		return
	}
	st := s.ctrl.Export()
	if st.PlaybackState == media.StateEnded || st.PlaybackState == media.StateIdle || st.PlaybackState == media.StateFailed {
		return
	}
	song, ok := s.ctrl.Current()
	if !ok {
		return
	}
	song = store.NormalizeSong(song)
	if song.ID == "" {
		return
	}
	// Throttle classification even when a short track has no progress to save.
	s.lastProgressSave = s.now()
	durMS := s.progressDurMS(song)
	if !shouldRememberProgress(s.svc.Sources(), song, durMS, s.clipFor(song)) {
		return
	}
	posMS := s.currentPosMS()
	if !isResumableProgress(posMS, durMS) {
		if cleared, err := s.store.ClearPlaybackProgressTracked(song.ID); err == nil && cleared {
			s.notifyProgressSync(song.ID)
		}
		return
	}
	if err := s.store.SavePlaybackProgress(song.ID, posMS, durMS); err == nil {
		if notifySync {
			s.notifyProgressSync(song.ID)
		}
	}
}

func (s *Session) clearSavedProgress(songID string) {
	if s == nil || s.store == nil || strings.TrimSpace(songID) == "" {
		return
	}
	if cleared, err := s.store.ClearPlaybackProgressTracked(songID); err == nil && cleared {
		s.notifyProgressSync(songID)
	}
}

func (s *Session) resolveAutoResume(song store.Song, requested time.Duration) time.Duration {
	s.pendingResumeNotice = ""
	if requested > 0 || s.store == nil {
		return requested
	}
	song = store.NormalizeSong(song)
	if song.ID == "" {
		return requested
	}
	prog, ok, err := s.store.GetPlaybackProgress(song.ID)
	if err != nil || !ok {
		return requested
	}
	durMS := int64(song.Duration) * 1000
	if durMS <= 0 && prog.DurationMS > 0 {
		durMS = prog.DurationMS
	}
	if !shouldRememberProgress(s.svc.Sources(), song, durMS, s.clipFor(song)) {
		return requested
	}
	if !isResumableProgress(prog.PositionMS, durMS) {
		return requested
	}
	s.pendingResumeNotice = fmt.Sprintf("已从 %s 继续播放", formatMMSS(prog.PositionMS))
	return time.Duration(prog.PositionMS) * time.Millisecond
}

func clampSessionSpeed(v float64) (float64, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return defaultPlaybackSpeed, fmt.Errorf("倍速数值无效")
	}
	if v < minPlaybackSpeed {
		return minPlaybackSpeed, nil
	}
	if v > maxPlaybackSpeed {
		return maxPlaybackSpeed, nil
	}
	return v, nil
}

// SetSpeed 将播放倍速夹到 0.5..2.0，持久化偏好并应用到当前引擎。
func (s *Session) SetSpeed(ctx context.Context, speed float64) error {
	return s.call(ctx, func() error {
		return s.applySpeed(ctx, speed)
	})
}

func (s *Session) applySpeed(ctx context.Context, raw float64) error {
	speed, err := clampSessionSpeed(raw)
	if err != nil {
		return err
	}
	if s.svc != nil {
		s.svc.SaveSpeed(speed)
	}

	cur, hasCur := s.ctrl.Current()
	st := s.ctrl.Export()
	st.Speed = speed
	s.ctrl.Load(st)

	if s.engine != nil {
		engState := s.engine.State()
		stream := s.engine.CurrentStream()
		active := s.playbackID != "" && stream.URL != "" &&
			(engState == media.StatePlaying || engState == media.StatePaused || engState == media.StateBuffering)
		nearExpiry := active && !stream.ExpiresAt.IsZero() && s.now().Add(5*time.Minute).After(stream.ExpiresAt)
		if nearExpiry && hasCur {
			pos := s.engine.Position()
			if pos <= 0 {
				pos = s.ctrl.Position()
			}
			paused := engState == media.StatePaused || st.PlaybackState == media.StatePaused
			s.invalidatePlayback(true)
			cctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = s.engine.SetSpeed(cctx, "", speed)
			cancel()
			s.startPlay(cur, pos, 0, PlayIntent{PlayWhenReady: !paused})
			return nil
		}

		cctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		engErr := s.engine.SetSpeed(cctx, s.playbackID, speed)
		cancel()
		if engErr != nil && !errors.Is(engErr, ErrStalePlayback) {
			if active && hasCur {
				pos := s.engine.Position()
				if pos <= 0 {
					pos = s.ctrl.Position()
				}
				paused := engState == media.StatePaused || st.PlaybackState == media.StatePaused
				s.invalidatePlayback(true)
				cctx2, cancel2 := context.WithTimeout(context.Background(), 3*time.Second)
				_ = s.engine.SetSpeed(cctx2, "", speed)
				cancel2()
				s.startPlay(cur, pos, 0, PlayIntent{PlayWhenReady: !paused})
				return nil
			}
			return engErr
		}
	}

	s.publish()
	return nil
}
