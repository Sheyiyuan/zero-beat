package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/mobile/wire"
)

type fakeMobileFeedbackSource struct {
	mu        sync.Mutex
	fmBatches [][]source.Track
	fmCalls   int
	likedIDs  map[string]bool
	trashErr  error
}

func (s *fakeMobileFeedbackSource) ID() source.ID          { return source.NetEase }
func (s *fakeMobileFeedbackSource) Name() string           { return "网易云" }
func (s *fakeMobileFeedbackSource) Mark() string           { return "云" }
func (s *fakeMobileFeedbackSource) Caps() source.Capability { return source.CapSearch | source.CapAccount }
func (s *fakeMobileFeedbackSource) LoggedIn() bool         { return true }
func (s *fakeMobileFeedbackSource) User() source.User      { return source.User{ID: "1", Name: "Tester", LoggedIn: true} }
func (s *fakeMobileFeedbackSource) Account(context.Context) (source.User, error) {
	return s.User(), nil
}
func (s *fakeMobileFeedbackSource) StartQRLogin(context.Context) (source.QRCode, error) {
	return source.QRCode{}, nil
}
func (s *fakeMobileFeedbackSource) PollQRLogin(context.Context, string) (source.LoginStatus, error) {
	return source.LoginStatus{}, nil
}
func (s *fakeMobileFeedbackSource) Search(context.Context, string, int) (source.SearchPage, error) {
	return source.SearchPage{}, nil
}
func (s *fakeMobileFeedbackSource) Resolve(_ context.Context, ref source.Ref, _ source.Quality) (source.Resolved, error) {
	return source.Resolved{
		Track:  source.Track{Source: ref.Source, ExternalID: ref.ExternalID, Page: 1, Title: "Track " + ref.ExternalID, Artist: "Artist", Duration: 180},
		Stream: source.Stream{URL: "mem://" + ref.ExternalID, Duration: 180 * time.Second},
	}, nil
}
func (s *fakeMobileFeedbackSource) Lyrics(context.Context, source.Ref) ([]lyrics.Line, string, error) {
	return nil, "", nil
}
func (s *fakeMobileFeedbackSource) RemotePlaylists(context.Context) ([]source.Playlist, error) {
	return nil, nil
}
func (s *fakeMobileFeedbackSource) PlaylistTracks(context.Context, string) ([]source.Track, error) {
	return nil, nil
}
func (s *fakeMobileFeedbackSource) Session() map[string]string    { return map[string]string{"MUSIC_U": "tok"} }
func (s *fakeMobileFeedbackSource) SetSession(map[string]string)  {}
func (s *fakeMobileFeedbackSource) Logout()                       {}

func (s *fakeMobileFeedbackSource) PersonalFM(context.Context) ([]source.Track, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.fmCalls
	s.fmCalls++
	if idx < len(s.fmBatches) {
		return append([]source.Track(nil), s.fmBatches[idx]...), nil
	}
	return nil, nil
}

func (s *fakeMobileFeedbackSource) LikeTrack(_ context.Context, ref source.Ref, like bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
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

func (s *fakeMobileFeedbackSource) LikedTrackIDs(context.Context) (map[string]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]bool, len(s.likedIDs))
	for k, v := range s.likedIDs {
		out[k] = v
	}
	return out, nil
}

func (s *fakeMobileFeedbackSource) TrashFMTrack(_ context.Context, _ source.Ref, _ int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.trashErr
}

func TestMobileRPCFeedbackAndFMSource(t *testing.T) {
	for _, m := range []string{MethodPlayerFM, MethodPlayerLike, MethodPlayerLikeStatus, MethodPlayerFMTrash} {
		if !SlowMethods(m) {
			t.Fatalf("SlowMethods(%q) = false, want true", m)
		}
	}

	src := &fakeMobileFeedbackSource{
		fmBatches: [][]source.Track{
			{
				{Source: source.NetEase, ExternalID: "501", Page: 1, Title: "FM-501", Artist: "A", Duration: 120},
				{Source: source.NetEase, ExternalID: "502", Page: 1, Title: "FM-502", Artist: "B", Duration: 120},
				{Source: source.NetEase, ExternalID: "503", Page: 1, Title: "FM-503", Artist: "C", Duration: 120},
			},
		},
		likedIDs: map[string]bool{"502": true},
	}

	sess, err := session.Open(t.Context(), session.OpenOptions{
		DataDir: t.TempDir(),
		Sources: source.NewRegistry(src),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	c := &clientConn{srv: &Server{sess: sess}}
	ctx := t.Context()

	// 开启 FM 并确认 player.state 包含 fm_source
	if _, err := c.dispatch(ctx, MethodPlayerFM, json.RawMessage(`{"source":"netease"}`)); err != nil {
		t.Fatalf("player.fm: %v", err)
	}
	stateRaw, err := c.dispatch(ctx, MethodPlayerState, nil)
	if err != nil {
		t.Fatalf("player.state: %v", err)
	}
	encoded, err := json.Marshal(stateRaw)
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		FMSource string `json:"fm_source"`
	}
	if err := json.Unmarshal(encoded, &state); err != nil {
		t.Fatal(err)
	}
	if state.FMSource != "netease" {
		t.Fatalf("player.state fm_source = %q, want netease", state.FMSource)
	}

	// player.like_status 默认当前曲目（501）
	res, err := c.dispatch(ctx, MethodPlayerLikeStatus, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("player.like_status: %v", err)
	}
	m := res.(map[string]any)
	if m["song_id"] != "netease:501:1" || m["liked"] != false || m["supported"] != true {
		t.Fatalf("unexpected like_status: %+v", m)
	}

	// player.like 默认 like=true
	res, err = c.dispatch(ctx, MethodPlayerLike, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("player.like: %v", err)
	}
	m = res.(map[string]any)
	if m["song_id"] != "netease:501:1" || m["liked"] != true {
		t.Fatalf("unexpected player.like: %+v", m)
	}

	// 按 id 查 502（预置红心）
	res, err = c.dispatch(ctx, MethodPlayerLikeStatus, json.RawMessage(`{"id":"netease:502:1"}`))
	if err != nil {
		t.Fatalf("player.like_status by id: %v", err)
	}
	m = res.(map[string]any)
	if m["song_id"] != "netease:502:1" || m["liked"] != true || m["supported"] != true {
		t.Fatalf("unexpected like_status(502): %+v", m)
	}

	// 按 wire.Song 取消 502 红心
	unlikeRaw, _ := json.Marshal(map[string]any{
		"song": wire.Song{
			ID:       "netease:502:1",
			Source:   wire.SourceID(source.NetEase),
			RemoteID: "502",
			Page:     1,
			Title:    "FM-502",
		},
		"like": false,
	})
	res, err = c.dispatch(ctx, MethodPlayerLike, unlikeRaw)
	if err != nil {
		t.Fatalf("player.like unlike: %v", err)
	}
	m = res.(map[string]any)
	if m["liked"] != false {
		t.Fatalf("expected liked=false, got %+v", m)
	}

	// player.fm_trash 默认 skip=true：移走 501 并切到 502
	res, err = c.dispatch(ctx, MethodPlayerFMTrash, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("player.fm_trash: %v", err)
	}
	m = res.(map[string]any)
	if m["song_id"] != "netease:501:1" || m["trashed"] != true || m["skipped"] != true || m["started"] != true || m["fm_source"] != "netease" {
		t.Fatalf("unexpected fm_trash: %+v", m)
	}

	// 远端失败时返回 featureError 且不切歌
	src.mu.Lock()
	src.trashErr = errors.New("fm trash boom")
	src.mu.Unlock()
	if _, err := c.dispatch(ctx, MethodPlayerFMTrash, json.RawMessage(`{}`)); err == nil {
		t.Fatal("expected error from player.fm_trash")
	}
}
