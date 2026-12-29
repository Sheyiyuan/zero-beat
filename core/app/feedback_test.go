package app

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type fakeFeedbackAppSource struct {
	mu           sync.Mutex
	loggedIn     bool
	cookies      map[string]string
	refreshCalls int
	likeCalls    int
	likedCalls   int
	trashCalls   int
	expireOnce   bool
	likedIDs     map[string]bool
}

func (s *fakeFeedbackAppSource) ID() source.ID           { return source.NetEase }
func (s *fakeFeedbackAppSource) Name() string            { return "网易云" }
func (s *fakeFeedbackAppSource) Mark() string            { return "云" }
func (s *fakeFeedbackAppSource) Caps() source.Capability { return source.CapAccount }
func (s *fakeFeedbackAppSource) LoggedIn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loggedIn
}
func (s *fakeFeedbackAppSource) User() source.User { return source.User{} }
func (s *fakeFeedbackAppSource) Account(context.Context) (source.User, error) {
	return source.User{}, nil
}
func (s *fakeFeedbackAppSource) StartQRLogin(context.Context) (source.QRCode, error) {
	return source.QRCode{}, nil
}
func (s *fakeFeedbackAppSource) PollQRLogin(context.Context, string) (source.LoginStatus, error) {
	return source.LoginStatus{}, nil
}
func (s *fakeFeedbackAppSource) Search(context.Context, string, int) (source.SearchPage, error) {
	return source.SearchPage{}, nil
}
func (s *fakeFeedbackAppSource) Resolve(context.Context, source.Ref, source.Quality) (source.Resolved, error) {
	return source.Resolved{}, nil
}
func (s *fakeFeedbackAppSource) Lyrics(context.Context, source.Ref) ([]lyrics.Line, string, error) {
	return nil, "", nil
}
func (s *fakeFeedbackAppSource) RemotePlaylists(context.Context) ([]source.Playlist, error) {
	return nil, nil
}
func (s *fakeFeedbackAppSource) PlaylistTracks(context.Context, string) ([]source.Track, error) {
	return nil, nil
}
func (s *fakeFeedbackAppSource) Session() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]string, len(s.cookies))
	for k, v := range s.cookies {
		out[k] = v
	}
	return out
}
func (s *fakeFeedbackAppSource) SetSession(c map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cookies = c
	s.loggedIn = len(c) > 0
}
func (s *fakeFeedbackAppSource) Logout() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loggedIn = false
	s.cookies = nil
}

func (s *fakeFeedbackAppSource) RefreshSession(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshCalls++
	s.cookies = map[string]string{"MUSIC_U": "refreshed"}
	return nil
}

func (s *fakeFeedbackAppSource) LikeTrack(_ context.Context, ref source.Ref, like bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.likeCalls++
	if s.expireOnce {
		s.expireOnce = false
		return source.ErrSessionExpired
	}
	if s.likedIDs == nil {
		s.likedIDs = map[string]bool{}
	}
	if like {
		s.likedIDs[ref.ExternalID] = true
	} else {
		delete(s.likedIDs, ref.ExternalID)
	}
	return nil
}

func (s *fakeFeedbackAppSource) LikedTrackIDs(context.Context) (map[string]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.likedCalls++
	if s.expireOnce {
		s.expireOnce = false
		return nil, source.ErrSessionExpired
	}
	out := make(map[string]bool, len(s.likedIDs))
	for k, v := range s.likedIDs {
		out[k] = v
	}
	return out, nil
}

func (s *fakeFeedbackAppSource) TrashFMTrack(context.Context, source.Ref, int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trashCalls++
	if s.expireOnce {
		s.expireOnce = false
		return source.ErrSessionExpired
	}
	return nil
}

func TestServiceFeedbackRefreshRetryAndCacheInvalidation(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	src := &fakeFeedbackAppSource{
		loggedIn:   true,
		cookies:    map[string]string{"MUSIC_U": "old"},
		expireOnce: true,
		likedIDs:   map[string]bool{},
	}
	svc := New(source.NewRegistry(src), st, nil)
	ctx := context.Background()
	song := store.NormalizeSong(store.Song{Source: string(source.NetEase), RemoteID: "123", Page: 1, Title: "Song"})

	// 1. LikeTrack 遇 ErrSessionExpired 应续期重试一次
	if err := svc.LikeTrack(ctx, song, true); err != nil {
		t.Fatalf("LikeTrack retry: %v", err)
	}
	if src.refreshCalls != 1 || src.likeCalls != 2 {
		t.Fatalf("refresh=%d like=%d, want 1/2", src.refreshCalls, src.likeCalls)
	}

	// 2. IsTrackLiked 遇 ErrSessionExpired 续期并缓存，播客返回 supported=false
	src.expireOnce = true
	liked, supported, err := svc.IsTrackLiked(ctx, song)
	if err != nil || !supported || !liked {
		t.Fatalf("IsTrackLiked = (%v, %v, %v)", liked, supported, err)
	}
	if src.refreshCalls != 2 || src.likedCalls != 2 {
		t.Fatalf("refresh=%d likedCalls=%d, want 2/2", src.refreshCalls, src.likedCalls)
	}
	podcast := store.NormalizeSong(store.Song{Source: string(source.NetEase), RemoteID: "program:77", Page: 1})
	if _, sup, err := svc.IsTrackLiked(ctx, podcast); err != nil || sup {
		t.Fatalf("podcast IsTrackLiked = (supported=%v, err=%v), want false/nil", sup, err)
	}

	// 3. TrashFMTrack 遇 ErrSessionExpired 续期重试一次
	src.expireOnce = true
	if err := svc.TrashFMTrack(ctx, song, 12); err != nil {
		t.Fatalf("TrashFMTrack retry: %v", err)
	}
	if src.refreshCalls != 3 || src.trashCalls != 2 {
		t.Fatalf("refresh=%d trashCalls=%d, want 3/2", src.refreshCalls, src.trashCalls)
	}

	// 4. Logout 清空缓存，IsTrackLiked 优雅返回 supported=false
	svc.Logout(source.NetEase)
	if liked, sup, err := svc.IsTrackLiked(ctx, song); err != nil || sup || liked {
		t.Fatalf("after Logout IsTrackLiked = (%v, %v, %v), want false/false/nil", liked, sup, err)
	}
	if err := svc.LikeTrack(ctx, store.Song{Source: "unknown", RemoteID: "1"}, true); err == nil || errors.Is(err, source.ErrSessionExpired) {
		t.Fatalf("unexpected error for unknown source: %v", err)
	}
}
