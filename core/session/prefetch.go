package session

import (
	"context"
	"fmt"
	"time"

	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

// Called on the playback loop. The generation also protects against a late
// completion after a new request for the same song has started.
func (s *Session) invalidatePrefetch(id source.ID) {
	if s.prefetchSource != id {
		return
	}
	_, gen := s.svc.Sources().Lookup(id)
	if gen == s.prefetchGen {
		return
	}
	if s.prefetchCancel != nil {
		s.prefetchCancel()
		s.prefetchCancel = nil
	}
	s.prefetchKey = ""
	s.prefetch.Clear()
	s.prefetchSong = store.Song{}
	s.prefetchSource = ""
	s.prefetchGen = 0
}

// Prefetch follows the controller's rules: do not guess shuffle or loop-one.
func (s *Session) prefetchNext() {
	state := s.ctrl.Export()
	index := player.NextPlayableIndex(state.Mode, state.Index, len(state.Queue))
	if index < 0 || state.Awaiting || state.PlaybackState != media.StatePlaying || s.autoHold.Load() {
		if s.prefetchCancel != nil {
			s.prefetchCancel()
			s.prefetchCancel = nil
		}
		s.prefetchKey = ""
		return
	}
	song := store.NormalizeSong(state.Queue[index])
	id := source.ID(song.Source)
	_, gen := s.svc.Sources().Lookup(id)
	key := fmt.Sprintf("%s:%s:%d:%t:%d", s.playbackID, song.ID, state.Quality, s.svc.LocalFirstEnabled(), gen)
	if key == s.prefetchKey {
		return
	}
	if s.prefetchCancel != nil {
		s.prefetchCancel()
	}
	s.prefetchSource, s.prefetchGen = id, gen
	s.prefetchKey = key
	s.prefetch.Clear()
	localFirst := s.svc.LocalFirstEnabled()
	ctx, cancel := context.WithTimeout(s.root, 20*time.Second)
	s.prefetchCancel = cancel
	s.resolveWG.Add(1)
	go func() {
		defer s.resolveWG.Done()
		defer cancel()
		resolved, stream, err := s.svc.Resolve(ctx, song, state.Quality)
		s.post(func() {
			_, current := s.svc.Sources().Lookup(id)
			if err == nil && gen == current && s.prefetchKey == key && s.ctrl.NextSongID() == song.ID {
				s.prefetch.Set(song.ID, stream)
				s.prefetchSong = resolved
				s.prefetchQuality = state.Quality
				s.prefetchLocal = localFirst
			}
		})
	}()
}
