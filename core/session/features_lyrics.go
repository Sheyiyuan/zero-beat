package session

import (
	"context"
	"errors"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/store"
)

func (f *Features) Lyrics(ctx context.Context, song store.Song) (app.LyricsResult, error) {
	return feature(f, ctx, func(ctx context.Context) (app.LyricsResult, error) {
		return f.s.svc.Lyrics(ctx, store.NormalizeSong(song)), nil
	})
}

// LyricProviders 返回可用于歌词来源筛选的提供方及其能力。
func (f *Features) LyricProviders(ctx context.Context) ([]lyrics.ProviderInfo, error) {
	return feature(f, ctx, func(context.Context) ([]lyrics.ProviderInfo, error) {
		return f.s.svc.LyricProviders(), nil
	})
}

func (f *Features) LyricCandidates(ctx context.Context, song store.Song, query, filter string) ([]app.LyricCandidate, error) {
	return feature(f, ctx, func(ctx context.Context) ([]app.LyricCandidate, error) {
		return f.s.svc.SearchLyricCandidates(ctx, song, query, filter)
	})
}

func (f *Features) PreviewLyrics(ctx context.Context, song store.Song, c app.LyricCandidate) (app.LyricPreview, error) {
	return feature(f, ctx, func(ctx context.Context) (app.LyricPreview, error) { return f.s.svc.PreviewLyricBinding(ctx, song, c) })
}

func (f *Features) BindLyrics(ctx context.Context, song store.Song, c app.LyricCandidate) error {
	_, err := feature(f, ctx, func(ctx context.Context) (bool, error) {
		_, _, err := f.s.svc.BindLyrics(ctx, song, c)
		if err == nil {
			f.changed("lyrics.changed")
		}
		return true, err
	})
	return err
}

func (f *Features) UnbindLyrics(ctx context.Context, id string) error {
	_, err := feature(f, ctx, func(context.Context) (bool, error) {
		err := f.s.svc.ClearLyricBinding(id)
		if err == nil {
			f.changed("lyrics.changed")
		}
		return true, err
	})
	return err
}

func (f *Features) LyricOffset(ctx context.Context, id string, scope store.BindingScope, ms int) error {
	_, err := feature(f, ctx, func(context.Context) (bool, error) {
		if scope != store.BindingAuto && scope != store.BindingLocal && scope != store.BindingPortable {
			return false, errors.New("歌词来源无效")
		}
		f.s.svc.SaveLyricOffset(id, scope, ms)
		f.changed("lyrics.changed")
		return true, nil
	})
	return err
}

// CustomTitle 返回一首歌的用户自定义歌名别名。
func (f *Features) CustomTitle(songID string) string {
	if f == nil || f.s == nil || f.s.svc == nil {
		return ""
	}
	f.gate.RLock()
	defer f.gate.RUnlock()
	if f.s.closed.Load() {
		return ""
	}
	return f.s.svc.CustomTitle(songID)
}

// SetCustomTitle 保存或清除一首歌的歌名别名（空串视为清除），
// 成功后刷新播放队列中的内存副本并触发 library.changed 通知。
func (f *Features) SetCustomTitle(songID, title string) error {
	if f == nil || f.s == nil || f.s.svc == nil {
		return ErrClosed
	}
	f.gate.RLock()
	defer f.gate.RUnlock()
	if f.s.closed.Load() {
		return ErrClosed
	}
	if err := f.s.svc.SaveCustomTitle(songID, title); err != nil {
		return err
	}
	f.s.applyCustomTitle(strings.TrimSpace(songID), strings.TrimSpace(title))
	f.changed("library.changed")
	return nil
}

func (s *Session) applyCustomTitle(songID, title string) {
	if s == nil || songID == "" {
		return
	}
	_ = s.call(s.root, func() error {
		st := s.ctrl.Export()
		changed := false
		if st.Current != nil && st.Current.ID == songID && st.Current.CustomTitle != title {
			cur := *st.Current
			cur.CustomTitle = title
			st.Current = &cur
			changed = true
		}
		queueCopied := false
		for i := range st.Queue {
			if st.Queue[i].ID == songID && st.Queue[i].CustomTitle != title {
				if !queueCopied {
					st.Queue = append([]store.Song(nil), st.Queue...)
					queueCopied = true
				}
				st.Queue[i].CustomTitle = title
				changed = true
			}
		}
		baseCopied := false
		for i := range st.ShuffleBase {
			if st.ShuffleBase[i].ID == songID && st.ShuffleBase[i].CustomTitle != title {
				if !baseCopied {
					st.ShuffleBase = append([]store.Song(nil), st.ShuffleBase...)
					baseCopied = true
				}
				st.ShuffleBase[i].CustomTitle = title
				changed = true
			}
		}
		if s.prefetchSong.ID == songID {
			s.prefetchSong.CustomTitle = title
		}
		if changed {
			s.ctrl.Load(st)
			s.publish()
		}
		return nil
	})
}
