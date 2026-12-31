package session

import (
	"context"
	"errors"

	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

// StartFM 启动私人漫游（Personal FM）：先在串行循环外拉取首批曲目，再替换队列起播并在余量不足时自动续播。
func (s *Session) StartFM(ctx context.Context, sourceID source.ID) (Accepted, error) {
	if err := s.ready(ctx); err != nil {
		return Accepted{}, err
	}
	songs, err := s.svc.PersonalFM(ctx, sourceID)
	if err != nil {
		return Accepted{}, err
	}
	if len(songs) == 0 {
		return Accepted{}, errors.New("没有获取到私人漫游曲目")
	}
	resolvedID := sourceID
	if resolvedID == "" {
		resolvedID = source.ID(songs[0].Source)
	}
	var out Accepted
	err = s.call(ctx, func() error {
		prepared := make([]store.Song, 0, len(songs))
		for _, song := range songs {
			prepared = append(prepared, s.remember(song))
		}
		s.fmSource = resolvedID
		s.fmGeneration++
		s.fmRefilling = false
		s.fmPlayOnArrival = false
		s.autoHold.Store(false)
		s.ctrl.LoadQueue(prepared, 0)
		queue := s.ctrl.Queue()
		if len(queue) == 0 {
			return errors.New("没有获取到私人漫游曲目")
		}
		current := queue[s.ctrl.Index()]
		s.saveCurrentProgress(true)
		s.onActivitySkip("switch", "start_fm")
		startAt := s.resolveAutoResume(current, 0)
		s.onActivityStartPlay(current, "", "fm", startAt, false)
		req := s.startPlay(current, startAt, 0, PlayIntent{PlayWhenReady: true})
		s.ctrl.Persist()
		out = Accepted{RequestID: req, Started: true}
		return nil
	})
	return out, err
}

func (s *Session) clearFMMode() {
	if s.fmSource == "" && !s.fmRefilling && !s.fmPlayOnArrival {
		return
	}
	s.fmSource = ""
	s.fmGeneration++
	s.fmRefilling = false
	s.fmPlayOnArrival = false
}

func (s *Session) maybeRefillFM(playNextOnArrival bool) {
	if s.fmSource == "" {
		return
	}
	if s.fmRefilling {
		if playNextOnArrival && !s.fmPlayOnArrival {
			s.fmPlayOnArrival = true
			s.setNotice("正在加载下一批私人漫游…", "info")
		}
		return
	}
	idx := s.ctrl.Index()
	qLen := len(s.ctrl.Queue())
	if !playNextOnArrival && qLen-1-idx > 1 {
		return
	}
	s.fmRefilling = true
	s.fmPlayOnArrival = playNextOnArrival
	gen := s.fmGeneration
	srcID := s.fmSource
	if playNextOnArrival {
		s.setNotice("正在加载下一批私人漫游…", "info")
	}
	s.resolveWG.Add(1)
	go func() {
		defer s.resolveWG.Done()
		songs, err := s.svc.PersonalFM(s.root, srcID)
		_ = s.call(s.root, func() error {
			if s.fmGeneration != gen || s.fmSource != srcID {
				return nil
			}
			playNext := s.fmPlayOnArrival
			s.fmRefilling = false
			s.fmPlayOnArrival = false
			if err != nil {
				if playNext {
					s.setNotice("私人漫游续播失败："+err.Error(), "warn")
				}
				return nil
			}
			if len(songs) == 0 {
				if playNext {
					s.setNotice("没有获取到更多私人漫游曲目", "warn")
				}
				return nil
			}
			existing := make(map[string]struct{}, len(s.ctrl.Queue()))
			for _, q := range s.ctrl.Queue() {
				existing[q.ID] = struct{}{}
			}
			normalized := make([]store.Song, 0, len(songs))
			unique := make([]store.Song, 0, len(songs))
			seenBatch := make(map[string]struct{}, len(songs))
			for _, raw := range songs {
				song := s.remember(raw)
				if _, dup := seenBatch[song.ID]; dup {
					continue
				}
				seenBatch[song.ID] = struct{}{}
				normalized = append(normalized, song)
				if _, dup := existing[song.ID]; !dup {
					unique = append(unique, song)
				}
			}
			toAppend := unique
			if len(toAppend) == 0 {
				toAppend = normalized
			}
			firstNewIdx := -1
			for _, song := range toAppend {
				addedIdx := s.ctrl.Enqueue(song)
				if firstNewIdx < 0 {
					firstNewIdx = addedIdx
				}
			}
			s.ctrl.Persist()
			if playNext && !s.autoHold.Load() && firstNewIdx >= 0 {
				s.ctrl.SetIndex(firstNewIdx)
				startAt := s.resolveAutoResume(toAppend[0], 0)
				s.onActivityStartPlay(toAppend[0], "", "fm", startAt, false)
				s.startPlay(toAppend[0], startAt, 0, PlayIntent{PlayWhenReady: true})
				return nil
			}
			s.publish()
			return nil
		})
	}()
}
