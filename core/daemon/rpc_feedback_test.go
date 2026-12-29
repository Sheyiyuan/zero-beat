package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/source"
)

type fakeFeedbackSource struct {
	fakeAccountSource

	fbMu       sync.Mutex
	fmBatches  [][]source.Track
	fmCalls    int
	likedIDs   map[string]bool
	trashCalls []string
	trashErr   error
}

func (s *fakeFeedbackSource) PersonalFM(_ context.Context) ([]source.Track, error) {
	s.fbMu.Lock()
	defer s.fbMu.Unlock()
	idx := s.fmCalls
	s.fmCalls++
	if idx < len(s.fmBatches) {
		return append([]source.Track(nil), s.fmBatches[idx]...), nil
	}
	return nil, nil
}

func (s *fakeFeedbackSource) LikeTrack(_ context.Context, ref source.Ref, like bool) error {
	s.fbMu.Lock()
	defer s.fbMu.Unlock()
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

func (s *fakeFeedbackSource) LikedTrackIDs(_ context.Context) (map[string]bool, error) {
	s.fbMu.Lock()
	defer s.fbMu.Unlock()
	out := make(map[string]bool, len(s.likedIDs))
	for k, v := range s.likedIDs {
		out[k] = v
	}
	return out, nil
}

func (s *fakeFeedbackSource) TrashFMTrack(_ context.Context, ref source.Ref, _ int) error {
	s.fbMu.Lock()
	defer s.fbMu.Unlock()
	s.trashCalls = append(s.trashCalls, ref.ExternalID)
	return s.trashErr
}

func TestDaemonPlayerFeedbackRPCs(t *testing.T) {
	src := &fakeFeedbackSource{
		fakeAccountSource: fakeAccountSource{
			fakeSource: fakeSource{id: source.NetEase},
			cookies:    map[string]string{"MUSIC_U": "tok"},
		},
		fmBatches: [][]source.Track{
			{
				{Source: source.NetEase, ExternalID: "1001", Page: 1, Title: "FM One", Artist: "A", Duration: 180},
				{Source: source.NetEase, ExternalID: "1002", Page: 1, Title: "FM Two", Artist: "B", Duration: 180},
				{Source: source.NetEase, ExternalID: "1003", Page: 1, Title: "FM Three", Artist: "C", Duration: 180},
			},
			{
				{Source: source.NetEase, ExternalID: "1004", Page: 1, Title: "FM Four", Artist: "D", Duration: 180},
			},
		},
		likedIDs: map[string]bool{"1002": true},
	}

	eng := newFakeEngine()
	d, dir, _ := startTestDaemon(t, Options{
		Engine:  eng,
		Sources: source.NewRegistry(src),
	})

	// 启动 FM，确认 player.state 返回 fm_source="netease"
	callJSONRPC(t, dir, "player.fm", map[string]any{"source": "netease"})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if snap := d.Session().Snapshot(); snap.Player.Current != nil && snap.Player.Current.RemoteID == "1001" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	rawState := callJSONRPC(t, dir, "player.state", nil)
	var state struct {
		FMSource string `json:"fm_source"`
	}
	if err := json.Unmarshal(rawState, &state); err != nil {
		t.Fatalf("unmarshal player.state: %v", err)
	}
	if state.FMSource != "netease" {
		t.Fatalf("player.state fm_source = %q, want netease", state.FMSource)
	}

	// player.like_status 默认当前曲目（1001）-> false, supported=true
	rawStatus := callJSONRPC(t, dir, "player.like_status", nil)
	var status struct {
		SongID    string `json:"song_id"`
		Liked     bool   `json:"liked"`
		Supported bool   `json:"supported"`
	}
	if err := json.Unmarshal(rawStatus, &status); err != nil {
		t.Fatalf("unmarshal player.like_status: %v", err)
	}
	if status.SongID != "netease:1001:1" || status.Liked || !status.Supported {
		t.Fatalf("unexpected like_status: %+v", status)
	}

	// player.like 默认 like=true
	rawLike := callJSONRPC(t, dir, "player.like", nil)
	var likeRes struct {
		SongID string          `json:"song_id"`
		Liked  bool            `json:"liked"`
		Track  *rpcControlSong `json:"track"`
	}
	if err := json.Unmarshal(rawLike, &likeRes); err != nil {
		t.Fatalf("unmarshal player.like: %v", err)
	}
	if likeRes.SongID != "netease:1001:1" || !likeRes.Liked || likeRes.Track == nil {
		t.Fatalf("unexpected player.like: %+v", likeRes)
	}

	// 再查 player.like_status -> liked=true
	rawStatus = callJSONRPC(t, dir, "player.like_status", nil)
	if err := json.Unmarshal(rawStatus, &status); err != nil {
		t.Fatalf("unmarshal second like_status: %v", err)
	}
	if !status.Liked {
		t.Fatalf("expected liked=true after player.like, got %+v", status)
	}

	// 取消红心喜欢指定 track_ref（1002）
	rawUnlike := callJSONRPC(t, dir, "player.like", map[string]any{
		"track_ref": map[string]any{"source": "netease", "external_id": "1002"},
		"like":      false,
	})
	if err := json.Unmarshal(rawUnlike, &likeRes); err != nil {
		t.Fatalf("unmarshal unlike: %v", err)
	}
	if likeRes.SongID != "netease:1002:1" || likeRes.Liked {
		t.Fatalf("unexpected unlike response: %+v", likeRes)
	}

	// player.fm_trash 默认 skip=true：移走 1001 并自动切到 1002
	rawTrash := callJSONRPC(t, dir, "player.fm_trash", nil)
	var trashRes struct {
		SongID    string          `json:"song_id"`
		Trashed   bool            `json:"trashed"`
		Skipped   bool            `json:"skipped"`
		Started   bool            `json:"started"`
		RequestID int             `json:"request_id"`
		Track     *rpcControlSong `json:"track"`
	}
	if err := json.Unmarshal(rawTrash, &trashRes); err != nil {
		t.Fatalf("unmarshal player.fm_trash: %v", err)
	}
	if trashRes.SongID != "netease:1001:1" || !trashRes.Trashed || !trashRes.Skipped || !trashRes.Started || trashRes.RequestID == 0 {
		t.Fatalf("unexpected player.fm_trash: %+v", trashRes)
	}
	if trashRes.Track == nil || trashRes.Track.ID != "netease:1002:1" {
		t.Fatalf("expected next track netease:1002:1, got %+v", trashRes.Track)
	}

	// 远端失败时返回 RPC 错误且不切歌
	src.fbMu.Lock()
	src.trashErr = errors.New("mock trash failed")
	src.fbMu.Unlock()
	errCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := control.CallRPC(errCtx, dir, "player.fm_trash", nil, func(json.RawMessage) error { return nil })
	if err == nil {
		t.Fatal("expected error from player.fm_trash")
	}
	if cur := d.Session().Snapshot().Player.Current; cur == nil || cur.ID != "netease:1002:1" {
		t.Fatalf("current track should remain netease:1002:1 after error, got %+v", cur)
	}
}
