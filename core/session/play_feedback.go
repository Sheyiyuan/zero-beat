package session

import (
	"context"
	"errors"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/store"
)

// LikeTrack 将指定曲目（target 为 nil 时取当前曲目）标记为红心喜欢或取消喜欢。
// 远端 API 调用在串行循环外执行，不阻塞播放状态机。
func (s *Session) LikeTrack(ctx context.Context, target *store.Song, like bool) (store.Song, error) {
	if err := s.ready(ctx); err != nil {
		return store.Song{}, err
	}
	var song store.Song
	if err := s.call(ctx, func() error {
		resolved, _, err := s.resolveFeedbackSongLocked(target)
		if err != nil {
			return err
		}
		song = resolved
		return nil
	}); err != nil {
		return store.Song{}, err
	}
	if err := s.svc.LikeTrack(ctx, song, like); err != nil {
		return store.Song{}, err
	}
	if s.activity != nil {
		s.activity.RecordLibraryEvent(app.EventTrackLike, song, "", map[string]any{
			"liked": like,
		})
	}
	return song, nil
}

// IsTrackLiked 查询指定曲目（target 为 nil 时取当前曲目）的红心状态与支持情况。
func (s *Session) IsTrackLiked(ctx context.Context, target *store.Song) (store.Song, bool, bool, error) {
	if err := s.ready(ctx); err != nil {
		return store.Song{}, false, false, err
	}
	var song store.Song
	if err := s.call(ctx, func() error {
		resolved, _, err := s.resolveFeedbackSongLocked(target)
		if err != nil {
			return err
		}
		song = resolved
		return nil
	}); err != nil {
		return store.Song{}, false, false, err
	}
	liked, supported, err := s.svc.IsTrackLiked(ctx, song)
	return song, liked, supported, err
}

// TrashFMTrack 在私人 FM 中将曲目移入垃圾桶（不喜欢）。
// 远端反馈在串行循环外执行；失败时立即返回错误且不修改队列或切歌。
// 成功后若 skip 为 true 且该曲目仍在播放，会将其从队列移除并切到下一首或触发 FM 续播。
func (s *Session) TrashFMTrack(ctx context.Context, target *store.Song, skip bool) (FMTrashResult, error) {
	if err := s.ready(ctx); err != nil {
		return FMTrashResult{}, err
	}
	var (
		song          store.Song
		playedSeconds int
	)
	if err := s.call(ctx, func() error {
		resolved, isCurrent, err := s.resolveFeedbackSongLocked(target)
		if err != nil {
			return err
		}
		song = resolved
		if isCurrent {
			playedSeconds = int(s.currentPosMS() / 1000)
		}
		return nil
	}); err != nil {
		return FMTrashResult{}, err
	}

	if err := s.svc.TrashFMTrack(ctx, song, playedSeconds); err != nil {
		return FMTrashResult{}, err
	}

	var out FMTrashResult
	err := s.call(ctx, func() error {
		out = FMTrashResult{
			Song:     song,
			FMSource: s.fmSource,
		}
		if s.activity != nil {
			s.activity.RecordLibraryEvent(app.EventFMTrash, song, s.currentPlaylistID(), map[string]any{
				"fm_source":      string(s.fmSource),
				"played_seconds": playedSeconds,
				"skip":           skip,
			})
		}

		cur, hasCur := s.ctrl.Current()
		isCurrent := hasCur && cur.ID == song.ID

		if skip && isCurrent {
			out.Skipped = true
			s.onActivitySkip("next", "fm_trash")

			queue := s.ctrl.Queue()
			removeIdx := -1
			if curIdx := s.ctrl.Index(); curIdx >= 0 && curIdx < len(queue) && queue[curIdx].ID == song.ID {
				removeIdx = curIdx
			} else {
				for i, item := range queue {
					if item.ID == song.ID {
						removeIdx = i
						break
					}
				}
			}

			if removeIdx >= 0 {
				wasAtEnd := removeIdx >= len(queue)-1
				remRes, _ := s.ctrl.RemoveItem(removeIdx)
				if !remRes.Empty && !wasAtEnd {
					nextSong := s.ctrl.Queue()[s.ctrl.Index()]
					s.autoHold.Store(false)
					origin := "queue"
					if s.fmSource != "" {
						origin = "fm"
					}
					s.onActivityStartPlay(nextSong, s.currentPlaylistID(), origin, 0, false)
					req := s.startPlay(nextSong, 0, 0, PlayIntent{PlayWhenReady: true})
					out.Started = true
					out.RequestID = req
					s.ctrl.Persist()
					return nil
				}
				if s.fmSource != "" {
					s.stopCurrentForFMRefill()
					s.autoHold.Store(false)
					s.ctrl.Persist()
					s.maybeRefillFM(true)
					s.publish()
					return nil
				}
				if remRes.Empty || s.ctrl.Mode() == player.ModeOrdered {
					s.stopCurrentIdle(remRes.Empty)
					s.ctrl.Persist()
					s.publish()
					return nil
				}
				s.ctrl.SetIndex(0)
				nextSong := s.ctrl.Queue()[0]
				s.autoHold.Store(false)
				s.onActivityStartPlay(nextSong, s.currentPlaylistID(), "queue", 0, false)
				req := s.startPlay(nextSong, 0, 0, PlayIntent{PlayWhenReady: true})
				out.Started = true
				out.RequestID = req
				s.ctrl.Persist()
				return nil
			}

			if s.fmSource != "" {
				s.stopCurrentForFMRefill()
				s.autoHold.Store(false)
				s.ctrl.Persist()
				s.maybeRefillFM(true)
				s.publish()
				return nil
			}
			s.stopCurrentIdle(len(queue) == 0)
			s.ctrl.Persist()
			s.publish()
			return nil
		}

		if !isCurrent {
			queue := s.ctrl.Queue()
			removedAny := false
			for i := len(queue) - 1; i >= 0; i-- {
				if queue[i].ID == song.ID && i != s.ctrl.Index() {
					s.ctrl.RemoveItem(i)
					removedAny = true
				}
			}
			if removedAny {
				s.ctrl.Persist()
				s.publish()
			}
		}
		return nil
	})
	return out, err
}

func (s *Session) resolveFeedbackSongLocked(target *store.Song) (store.Song, bool, error) {
	if target == nil {
		song, ok := s.resumeTarget()
		if !ok {
			return store.Song{}, false, ErrNotFound
		}
		cur, hasCur := s.ctrl.Current()
		return store.NormalizeSong(song), hasCur && cur.ID == song.ID, nil
	}
	song := *target
	if song.Source == "" && song.ID != "" {
		found := false
		for _, item := range s.ctrl.Queue() {
			if item.ID == song.ID {
				song = item
				found = true
				break
			}
		}
		if !found {
			if s.store == nil {
				return store.Song{}, false, ErrNotFound
			}
			loaded, err := s.store.Song(song.ID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return store.Song{}, false, ErrNotFound
				}
				return store.Song{}, false, err
			}
			song = loaded
		}
	}
	song = store.NormalizeSong(song)
	if song.ID == "" || song.Source == "" {
		return store.Song{}, false, ErrNotFound
	}
	cur, hasCur := s.ctrl.Current()
	return song, hasCur && cur.ID == song.ID, nil
}

func (s *Session) stopCurrentForFMRefill() {
	s.cancelResolve()
	s.readyArmed = false
	s.invalidatePlayback(true)
	st := s.ctrl.Export()
	st.Current = nil
	st.Awaiting = false
	st.PlaybackState = media.StateIdle
	st.Position = 0
	st.ResumeAt = 0
	st.Retry = 0
	s.ctrl.Load(st)
}

func (s *Session) stopCurrentIdle(empty bool) {
	s.intent.PlayWhenReady = false
	s.playWhenReady = false
	s.cancelResolve()
	s.readyArmed = false
	s.invalidatePlayback(true)
	if empty {
		s.ctrl.Stop()
		return
	}
	st := s.ctrl.Export()
	st.Current = nil
	st.Awaiting = false
	st.PlaybackState = media.StateIdle
	st.Position = 0
	st.ResumeAt = 0
	st.Retry = 0
	s.ctrl.Load(st)
}
