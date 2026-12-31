package session

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"time"

	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

const resolveRetryBackoff = 600 * time.Millisecond

func (s *Session) startPlay(song store.Song, at time.Duration, retry int, intent PlayIntent) int {
	if s.clipTarget != song.ID {
		s.clipTarget = song.ID
		s.clipEpoch++
	}
	if s.clipPreviewSong != song.ID {
		s.clipPreviewSong = ""
		s.clipPreviewClip = store.Clip{}
	}
	s.intent = intent
	s.playWhenReady = intent.PlayWhenReady
	req, song := s.begin(song, at, retry)
	s.launchResolve(req, song, at, retry)
	if s.fmSource != "" {
		s.maybeRefillFM(false)
	}
	return req
}

func (s *Session) begin(song store.Song, at time.Duration, retry int) (int, store.Song) {
	s.cancelResolve()
	s.readyArmed = false
	if retry == 0 {
		s.clearNotice()
	}
	s.invalidatePlayback(true)
	req, song := s.ctrl.BeginPlay(song, at, retry)
	s.publish()
	return req, song
}

func (s *Session) invalidatePlayback(stop bool) {
	id := s.playbackID
	s.playbackID = ""
	s.terminal = true
	if !stop || id == "" || s.engine == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.engine.Stop(ctx, id)
}

func (s *Session) launchResolve(req int, song store.Song, at time.Duration, retry int) {
	gen := s.playGen.Add(1)
	ctx, cancel := context.WithCancel(s.root)
	s.mu.Lock()
	s.resolveCancel = cancel
	s.mu.Unlock()
	quality := s.ctrl.Quality()
	s.invalidatePrefetch(source.ID(song.Source))
	cached, hasCached := s.prefetch.Take(song.ID, s.now())
	prefetched := s.prefetchSong
	hasCached = hasCached && reflect.DeepEqual(prefetched.Extra, song.Extra) && s.prefetchQuality == quality && s.prefetchLocal == s.svc.LocalFirstEnabled() && retry == 0
	s.resolveWG.Add(1)
	go func() {
		defer s.resolveWG.Done()
		if retry > 0 {
			closeIdleHTTPConnections()
			if !s.virtual {
				timer := time.NewTimer(resolveRetryBackoff)
				select {
				case <-timer.C:
				case <-ctx.Done():
					timer.Stop()
					return
				}
			}
		}
		resolved, stream, err := song, cached, error(nil)
		if hasCached {
			resolved = prefetched
		} else {
			resolved, stream, err = s.svc.Resolve(ctx, song, quality)
		}
		if err != nil {
			resolved = song
		} else if hasCached && s.svc.Sources().SupportsMultiPart(source.ID(resolved.Source)) {
			s.svc.SchedulePartsBackfill([]store.Song{resolved})
		}
		s.post(func() {
			s.finishResolve(gen, req, resolved, stream, at, retry, err)
		})
	}()
}

func closeIdleHTTPConnections() {
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
}

func (s *Session) finishResolve(gen uint64, req int, song store.Song, stream source.Stream, at time.Duration, retry int, err error) {
	defer s.resolvesDone.Add(1)
	if s.closed.Load() || s.autoHold.Load() || gen != s.playGen.Load() {
		return
	}
	if song.ID != "" {
		s.ctrl.SetSongCompDB(s.svc.SongCompDB(song.ID))
	}
	res := s.ctrl.CompletePlay(s.root, req, song, stream, at, retry, s.clipFor(song), false, err)
	if s.closed.Load() || s.autoHold.Load() || gen != s.playGen.Load() {
		s.abortFreshLoad()
		return
	}
	switch {
	case res.Stale:
		return
	case res.Retry:
		s.setNotice("正在重试…", "warn")
		s.startPlay(res.Song, res.StartAt, res.RetryCount, s.intent)
	case res.Err != nil:
		s.finishLoadError(res.Err)
	case res.Started:
		s.ctrl.SetBuffering(res.StartAt)
		s.armReady()
		s.publish()
	default:
		s.publish()
	}
}

func (s *Session) abortFreshLoad() {
	if s.playbackID == "" {
		return
	}
	s.invalidatePlayback(true)
	st := s.ctrl.Export()
	st.Awaiting = false
	if st.PlaybackState == media.StatePlaying || st.PlaybackState == media.StateBuffering {
		st.PlaybackState = media.StatePaused
	}
	s.ctrl.Load(st)
	s.playWhenReady = false
	s.publish()
}

func (s *Session) finishLoadError(err error) {
	s.readyArmed = false
	s.terminal = true
	ev := s.ctrl.HandleEvent(media.Event{Type: media.EventFailed, Err: err})
	s.applyEventResult(ev)
}

func (s *Session) onEngineEvent(ev EngineEvent) {
	defer s.eventsSeen.Add(1)
	if s.autoHold.Load() {
		return
	}
	if ev.PlaybackID == "" || ev.PlaybackID != s.playbackID {
		return
	}
	if ev.Seq <= s.lastSeq {
		return
	}
	if s.terminal {
		return
	}
	s.lastSeq = ev.Seq
	switch ev.Type {
	case media.EventEnded, media.EventFailed:
		s.terminal = true
		s.readyArmed = false
		res := s.ctrl.HandleEvent(media.Event{Type: ev.Type, State: ev.State, Err: ev.Err})
		s.applyEventResult(res)
	default:
		s.noteEngineState(ev.State)
	}
}

func (s *Session) applyEventResult(res player.EventResult) {
	switch {
	case res.Retry:
		if s.autoHold.Load() {
			s.setNotice("播放失败", "error")
			return
		}
		s.setNotice("正在重试…", "warn")
		s.startPlay(res.Song, res.StartAt, s.ctrl.Export().Retry, s.intent)
	case res.Ended:
		// A clip preview ends at its B point without advancing the queue. The
		// editor must stay pinned to the same song so it can save or cancel.
		if s.clipPreviewSong != "" {
			s.playWhenReady = false
			s.intent.PlayWhenReady = false
			s.setPlaybackState(media.StatePaused)
			s.publish()
			return
		}
		var endedTrack *store.Song
		reason := "natural_end"
		if cur, ok := s.ctrl.Current(); ok {
			cp := cur
			endedTrack = &cp
			s.clearSavedProgress(cur.ID)
			if clip := s.clipFor(cur); clip.Active() && clip.EndMS > 0 {
				reason = "clip_end"
			}
		}
		s.onActivityComplete(reason)
		s.advanceFromEnd(endedTrack, reason)
	case res.Err != nil:
		s.pendingResumeNotice = ""
		s.onActivityFail(res.Err)
		s.setNotice("播放失败："+res.Err.Error(), "error")
	default:
		s.publish()
	}
}

func (s *Session) recordTrackEnd(track *store.Song, reason string, queueEnded bool) {
	s.lastEnded = TrackEndRecord{
		Seq:        s.lastEnded.Seq + 1,
		Track:      track,
		Reason:     reason,
		QueueEnded: queueEnded,
	}
}

func (s *Session) advanceFromEnd(endedTrack *store.Song, reason string) {
	if s.autoHold.Load() {
		s.recordTrackEnd(endedTrack, reason, false)
		s.publish()
		return
	}
	if s.fmSource != "" && s.ctrl.Mode() != player.ModeLoopOne && s.ctrl.Index() >= len(s.ctrl.Queue())-1 {
		s.recordTrackEnd(endedTrack, reason, false)
		s.maybeRefillFM(true)
		return
	}
	song, _, ok := s.ctrl.Next()
	if !ok {
		if s.fmSource != "" {
			s.recordTrackEnd(endedTrack, reason, false)
			s.maybeRefillFM(true)
			return
		}
		s.recordTrackEnd(endedTrack, reason, true)
		s.publish()
		return
	}
	s.recordTrackEnd(endedTrack, reason, false)
	origin := "queue"
	if s.fmSource != "" {
		origin = "fm"
	}
	startAt := s.resolveAutoResume(song, 0)
	s.onActivityStartPlay(song, s.currentPlaylistID(), origin, startAt, false)
	s.startPlay(song, startAt, 0, PlayIntent{PlayWhenReady: true})
}

func (s *Session) noteEngineState(st media.State) {
	switch st {
	case media.StateBuffering, media.StatePlaying, media.StatePaused:
		s.setPlaybackState(st)
	}
	if s.reachedReady(st) {
		s.readyArmed = false
		s.clearNotice()
		if s.pendingResumeNotice != "" {
			s.notice = s.pendingResumeNotice
			s.noticeLevel = "info"
			s.pendingResumeNotice = ""
		}
	}
	s.onActivityEngineState(st)
	s.publish()
}

func (s *Session) reachedReady(st media.State) bool {
	if st == media.StatePlaying {
		return true
	}
	return st == media.StatePaused && !s.playWhenReady
}

func (s *Session) setPlaybackState(st media.State) {
	cur := s.ctrl.Export()
	if cur.PlaybackState == st {
		return
	}
	cur.PlaybackState = st
	s.ctrl.Load(cur)
}

func (s *Session) armReady() {
	s.readyArmed = true
	s.slowSent = false
	s.armedAt = s.now()
}

func (s *Session) checkDeadlines() {
	if !s.readyArmed || s.playbackID == "" {
		return
	}
	elapsed := s.now().Sub(s.armedAt)
	if !s.slowSent && elapsed >= s.slowWait {
		s.slowSent = true
		s.setNotice(slowNoticeText, "warn")
	}
	if elapsed < s.readyWait {
		return
	}
	s.readyArmed = false
	id := s.playbackID
	if s.engine != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = s.engine.Stop(ctx, id)
		cancel()
	}
	s.onEngineEvent(EngineEvent{
		PlaybackID: id,
		Seq:        s.lastSeq + 1,
		Type:       media.EventFailed,
		State:      media.StateFailed,
		Err:        errors.New("起播超时"),
	})
}
