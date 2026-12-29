package session

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type fmFeedbackSource struct {
	*fmBrowseSource

	fbMu        sync.Mutex
	loggedIn    bool
	likedIDs    map[string]bool
	likedCalls  int
	likeCalls   []likeCall
	trashCalls  []trashCall
	likeErr     error
	trashErr    error
	likedIDsErr error
}

type likeCall struct {
	ref  source.Ref
	like bool
}

type trashCall struct {
	ref     source.Ref
	seconds int
}

func (s *fmFeedbackSource) LoggedIn() bool {
	s.fbMu.Lock()
	defer s.fbMu.Unlock()
	return s.loggedIn
}

func (s *fmFeedbackSource) LikeTrack(_ context.Context, ref source.Ref, like bool) error {
	s.fbMu.Lock()
	defer s.fbMu.Unlock()
	s.likeCalls = append(s.likeCalls, likeCall{ref: ref, like: like})
	if s.likeErr != nil {
		return s.likeErr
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

func (s *fmFeedbackSource) LikedTrackIDs(_ context.Context) (map[string]bool, error) {
	s.fbMu.Lock()
	defer s.fbMu.Unlock()
	s.likedCalls++
	if s.likedIDsErr != nil {
		return nil, s.likedIDsErr
	}
	out := make(map[string]bool, len(s.likedIDs))
	for k, v := range s.likedIDs {
		out[k] = v
	}
	return out, nil
}

func (s *fmFeedbackSource) TrashFMTrack(_ context.Context, ref source.Ref, playedSeconds int) error {
	s.fbMu.Lock()
	defer s.fbMu.Unlock()
	s.trashCalls = append(s.trashCalls, trashCall{ref: ref, seconds: playedSeconds})
	return s.trashErr
}

func newFMFeedbackSource(batches [][]source.Track, gates []chan struct{}) *fmFeedbackSource {
	return &fmFeedbackSource{
		fmBrowseSource: &fmBrowseSource{
			fakeSource: newFakeSource(),
			id:         source.NetEase,
			fmBatches:  batches,
			fmGates:    gates,
		},
		loggedIn: true,
		likedIDs: map[string]bool{},
	}
}

func TestLikeTrackCurrentExplicitAndCachedStatus(t *testing.T) {
	src := newFMFeedbackSource([][]source.Track{
		{fmTrack(source.NetEase, "101", "FM-101"), fmTrack(source.NetEase, "102", "FM-102"), fmTrack(source.NetEase, "103", "FM-103")},
	}, nil)
	src.likedIDs["102"] = true

	eng := newFakeEngine()
	s := openTestSession(t, eng, src)
	ctx := context.Background()

	// 启动 FM 并确认 Snapshot.FMSource 暴露
	if _, err := s.StartFM(ctx, source.NetEase); err != nil {
		t.Fatalf("StartFM: %v", err)
	}
	waitLoad(t, eng, 1)
	if got := s.Snapshot().FMSource; got != source.NetEase {
		t.Fatalf("Snapshot.FMSource = %q, want %q", got, source.NetEase)
	}

	// 查询当前曲目（101）红心状态 -> false, supported=true
	song, liked, supported, err := s.IsTrackLiked(ctx, nil)
	if err != nil || !supported || liked || song.RemoteID != "101" {
		t.Fatalf("IsTrackLiked(101) = (%+v, liked=%v, supported=%v, err=%v)", song, liked, supported, err)
	}
	// 查询显式曲目（102）应命中缓存，不再重复拉取 LikedTrackIDs
	explicit := store.NormalizeSong(store.Song{Source: string(source.NetEase), RemoteID: "102", Page: 1, Title: "FM-102"})
	song2, liked2, supported2, err := s.IsTrackLiked(ctx, &explicit)
	if err != nil || !supported2 || !liked2 || song2.RemoteID != "102" {
		t.Fatalf("IsTrackLiked(102) = (%+v, liked=%v, supported=%v, err=%v)", song2, liked2, supported2, err)
	}
	if src.likedCalls != 1 {
		t.Fatalf("expected cached LikedTrackIDs (1 call), got %d", src.likedCalls)
	}

	// 红心喜欢当前曲目（101）并验证缓存同步更新
	likedSong, err := s.LikeTrack(ctx, nil, true)
	if err != nil || likedSong.RemoteID != "101" {
		t.Fatalf("LikeTrack(true): song=%+v err=%v", likedSong, err)
	}
	_, likedAfter, supportedAfter, err := s.IsTrackLiked(ctx, nil)
	if err != nil || !supportedAfter || !likedAfter {
		t.Fatalf("after LikeTrack(true): liked=%v supported=%v err=%v", likedAfter, supportedAfter, err)
	}
	if src.likedCalls != 1 {
		t.Fatalf("cache should have been updated incrementally, calls=%d", src.likedCalls)
	}

	// 取消红心喜欢显式曲目（102）
	if _, err := s.LikeTrack(ctx, &explicit, false); err != nil {
		t.Fatalf("LikeTrack(102, false): %v", err)
	}
	_, liked102After, _, err := s.IsTrackLiked(ctx, &explicit)
	if err != nil || liked102After {
		t.Fatalf("after unlike 102: liked=%v err=%v", liked102After, err)
	}

	// 切出 FM（显式播放新队列）后 Snapshot.FMSource 应清空
	manual := store.Song{Source: string(source.NetEase), RemoteID: "900", Page: 1, Title: "Manual", Duration: 100}
	if _, err := s.Play(ctx, PlayInput{Queue: []store.Song{manual}, QueueIndex: 0}); err != nil {
		t.Fatal(err)
	}
	waitLoad(t, eng, 2)
	if got := s.Snapshot().FMSource; got != "" {
		t.Fatalf("Snapshot.FMSource after leaving FM = %q, want empty", got)
	}
}

func TestTrashFMTrackRemovesCurrentAndAdvancesNext(t *testing.T) {
	src := newFMFeedbackSource([][]source.Track{
		{fmTrack(source.NetEase, "201", "FM-201"), fmTrack(source.NetEase, "202", "FM-202"), fmTrack(source.NetEase, "203", "FM-203")},
		{fmTrack(source.NetEase, "204", "FM-204")},
	}, nil)
	eng := newFakeEngine()
	s := openTestSession(t, eng, src)
	ctx := context.Background()

	if _, err := s.StartFM(ctx, source.NetEase); err != nil {
		t.Fatalf("StartFM: %v", err)
	}
	load1 := waitLoad(t, eng, 1)
	eng.emit(EngineEvent{PlaybackID: load1.id, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying, Position: 18 * time.Second})
	waitState(t, s, media.StatePlaying)

	res, err := s.TrashFMTrack(ctx, nil, true)
	if err != nil {
		t.Fatalf("TrashFMTrack: %v", err)
	}
	if res.Song.RemoteID != "201" || !res.Skipped || !res.Started || res.RequestID == 0 || res.FMSource != source.NetEase {
		t.Fatalf("unexpected FMTrashResult: %+v", res)
	}

	load2 := waitLoad(t, eng, 2)
	if load2.url != "mem://202" {
		t.Fatalf("expected next load mem://202, got %+v", load2)
	}
	snap := s.Snapshot()
	if snap.Player.Current == nil || snap.Player.Current.RemoteID != "202" {
		t.Fatalf("expected current 202, got %+v", snap.Player.Current)
	}
	for _, item := range snap.Player.Queue {
		if item.RemoteID == "201" {
			t.Fatalf("trashed track 201 should be removed from queue: %+v", snap.Player.Queue)
		}
	}
	if len(src.trashCalls) != 1 || src.trashCalls[0].ref.ExternalID != "201" {
		t.Fatalf("unexpected trashCalls: %+v", src.trashCalls)
	}
}

func TestTrashFMTrackAtEndTriggersRefillAndPlaysNextBatch(t *testing.T) {
	gate2 := make(chan struct{})
	src := newFMFeedbackSource([][]source.Track{
		{fmTrack(source.NetEase, "301", "FM-301")},
		{fmTrack(source.NetEase, "302", "FM-302"), fmTrack(source.NetEase, "303", "FM-303")},
	}, []chan struct{}{nil, gate2})
	eng := newFakeEngine()
	s := openTestSession(t, eng, src)
	ctx := context.Background()

	if _, err := s.StartFM(ctx, source.NetEase); err != nil {
		t.Fatalf("StartFM: %v", err)
	}
	waitLoad(t, eng, 1)
	// 等待第 2 批预续播进入 gate2
	waitFor(t, 2*time.Second, func() bool { return src.fmCallCount() >= 2 })

	// 在仅剩 1 首（队尾）时 trash，应移除 301 并把 fmPlayOnArrival 置 true
	res, err := s.TrashFMTrack(ctx, nil, true)
	if err != nil {
		t.Fatalf("TrashFMTrack at end: %v", err)
	}
	if res.Song.RemoteID != "301" || !res.Skipped || res.Started {
		t.Fatalf("unexpected result at end of FM queue: %+v", res)
	}
	if len(s.Snapshot().Player.Queue) != 0 {
		t.Fatalf("expected empty queue while waiting for refill, got %+v", s.Snapshot().Player.Queue)
	}

	// 放行第 2 批：应自动起播 302
	close(gate2)
	load2 := waitLoad(t, eng, 2)
	if load2.url != "mem://302" {
		t.Fatalf("expected refilled load mem://302, got %+v", load2)
	}
	snap := s.Snapshot()
	if snap.Player.Current == nil || snap.Player.Current.RemoteID != "302" {
		t.Fatalf("expected current 302 after refill, got %+v", snap.Player.Current)
	}
}

func TestTrashFMTrackFailureDoesNotMutateQueueOrSkip(t *testing.T) {
	src := newFMFeedbackSource([][]source.Track{
		{fmTrack(source.NetEase, "401", "FM-401"), fmTrack(source.NetEase, "402", "FM-402"), fmTrack(source.NetEase, "403", "FM-403")},
	}, nil)
	src.trashErr = errors.New("upstream unavailable")

	eng := newFakeEngine()
	s := openTestSession(t, eng, src)
	ctx := context.Background()

	if _, err := s.StartFM(ctx, source.NetEase); err != nil {
		t.Fatalf("StartFM: %v", err)
	}
	waitLoad(t, eng, 1)

	before := s.Snapshot()
	if _, err := s.TrashFMTrack(ctx, nil, true); err == nil {
		t.Fatal("expected TrashFMTrack error")
	}
	after := s.Snapshot()
	if after.Player.Current == nil || after.Player.Current.RemoteID != "401" {
		t.Fatalf("current track changed on failure: %+v", after.Player.Current)
	}
	if len(after.Player.Queue) != len(before.Player.Queue) {
		t.Fatalf("queue mutated on failure: before=%d after=%d", len(before.Player.Queue), len(after.Player.Queue))
	}
}
