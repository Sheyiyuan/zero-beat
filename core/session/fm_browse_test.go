package session

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type fmBrowseSource struct {
	*fakeSource
	id source.ID

	fmMu      sync.Mutex
	fmBatches [][]source.Track
	fmGates   []chan struct{}
	fmCalls   int
	fmErr     error

	browsePage source.BrowsePage
	typedRes   source.TypedSearchResult
}

func (s *fmBrowseSource) ID() source.ID { return s.id }
func (s *fmBrowseSource) Caps() source.Capability {
	return source.CapSearch | source.CapBrowse | source.CapRemotePlaylists | source.CapPlaylistWrite
}

func (s *fmBrowseSource) PersonalFM(ctx context.Context) ([]source.Track, error) {
	s.fmMu.Lock()
	idx := s.fmCalls
	s.fmCalls++
	var gate chan struct{}
	if idx < len(s.fmGates) {
		gate = s.fmGates[idx]
	}
	var batch []source.Track
	if idx < len(s.fmBatches) {
		batch = append([]source.Track(nil), s.fmBatches[idx]...)
	}
	err := s.fmErr
	s.fmMu.Unlock()

	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err != nil {
		return nil, err
	}
	return batch, nil
}

func (s *fmBrowseSource) fmCallCount() int {
	s.fmMu.Lock()
	defer s.fmMu.Unlock()
	return s.fmCalls
}

func (s *fmBrowseSource) BrowseRoots() []source.BrowseEntry { return nil }
func (s *fmBrowseSource) TrackProfiles(context.Context, source.Ref) ([]source.BrowseEntry, error) {
	return nil, nil
}
func (s *fmBrowseSource) Browse(context.Context, source.BrowseRef, int) (source.BrowsePage, error) {
	return s.browsePage, nil
}

func (s *fmBrowseSource) SearchTyped(context.Context, string, source.SearchKind, int) (source.TypedSearchResult, error) {
	return s.typedRes, nil
}

func fmTrack(src source.ID, id, title string) source.Track {
	return source.Track{
		Source:     src,
		ExternalID: id,
		Page:       1,
		Title:      title,
		Artist:     "FM歌手",
		Duration:   120,
	}
}

func TestStartFMProactiveAndEndOfQueueRefill(t *testing.T) {
	gate2 := make(chan struct{})
	src := &fmBrowseSource{
		fakeSource: newFakeSource(),
		id:         source.NetEase,
		fmBatches: [][]source.Track{
			// 首批 2 首：<=2 应立即触发主动预续播。
			{fmTrack(source.NetEase, "fm1", "FM-1"), fmTrack(source.NetEase, "fm2", "FM-2")},
			// 第二批含重复曲目 fm2，应去重后追加 fm3。
			{fmTrack(source.NetEase, "fm2", "FM-2"), fmTrack(source.NetEase, "fm3", "FM-3")},
			// 第三批通过 gate2 阻塞，用于测试队尾触发续播并在到达后自动起播。
			{fmTrack(source.NetEase, "fm4", "FM-4"), fmTrack(source.NetEase, "fm5", "FM-5")},
			// 第四批全部重复，仍应保留以便续播。
			{fmTrack(source.NetEase, "fm4", "FM-4")},
		},
		fmGates: []chan struct{}{nil, nil, gate2, nil},
	}
	eng := newFakeEngine()
	s := openTestSession(t, eng, src)
	ctx := context.Background()

	acc, err := s.StartFM(ctx, "")
	if err != nil {
		t.Fatalf("StartFM: %v", err)
	}
	if !acc.Started {
		t.Fatalf("StartFM 应标记 Started=true: %+v", acc)
	}

	// 等待首曲加载完成且主动续播把 fm3 去重追加到队列末尾（队列长度应为 3：fm1, fm2, fm3）。
	waitLoad(t, eng, 1)
	waitFor(t, 2*time.Second, func() bool {
		return len(s.Snapshot().Player.Queue) == 3
	})
	q := s.Snapshot().Player.Queue
	if q[0].RemoteID != "fm1" || q[1].RemoteID != "fm2" || q[2].RemoteID != "fm3" {
		t.Fatalf("主动续播队列顺序/去重异常: %+v", q)
	}

	// 切到 fm2 (index 1)，此时剩余 1 首，将启动第 3 批（被 gate2 阻塞）。
	if _, err := s.Next(ctx); err != nil {
		t.Fatal(err)
	}
	waitLoad(t, eng, 2)
	waitFor(t, 2*time.Second, func() bool {
		return src.fmCallCount() >= 3
	})

	// 再切到 fm3 (index 2)，它是当前队尾；第 3 批尚未返回。
	if _, err := s.Next(ctx); err != nil {
		t.Fatal(err)
	}
	load3 := waitLoad(t, eng, 3)
	if load3.url != "mem://fm3" {
		t.Fatalf("第 3 次加载应为 fm3，实际 %+v", load3)
	}

	// 在队尾触发播完事件（即使处于默认 ModeListLoop，也不应回绕到 fm1，而应等待续播）。
	eng.emit(EngineEvent{PlaybackID: load3.id, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying})
	waitState(t, s, media.StatePlaying)
	eng.emit(EngineEvent{PlaybackID: load3.id, Seq: 2, Type: media.EventEnded, State: media.StateEnded})

	waitFor(t, 2*time.Second, func() bool {
		return strings.Contains(s.Snapshot().Notice, "正在加载下一批私人漫游")
	})

	// 放行第 3 批：到达后应自动追加 fm4, fm5 并起播 fm4。
	close(gate2)
	load4 := waitLoad(t, eng, 4)
	if load4.url != "mem://fm4" {
		t.Fatalf("续播到达后应自动起播 fm4，实际 %+v", load4)
	}
	snap := s.Snapshot()
	if snap.Player.Current == nil || snap.Player.Current.RemoteID != "fm4" {
		t.Fatalf("当前曲目应为 fm4，实际 %+v", snap.Player.Current)
	}
	if len(snap.Player.Queue) < 5 {
		t.Fatalf("续播后队列应至少 5 首，实际 %d", len(snap.Player.Queue))
	}

	// 切到 fm5 并再按 Next，验证即使全部重复也仍会追加续播。
	if _, err := s.Next(ctx); err != nil {
		t.Fatal(err)
	}
	waitLoad(t, eng, 5)
	waitFor(t, 2*time.Second, func() bool {
		return len(s.Snapshot().Player.Queue) >= 6
	})
}

func TestStartFMErrorOnEmpty(t *testing.T) {
	src := &fmBrowseSource{
		fakeSource: newFakeSource(),
		id:         source.NetEase,
		fmBatches:  [][]source.Track{{}},
	}
	s := openTestSession(t, newFakeEngine(), src)
	_, err := s.StartFM(context.Background(), source.NetEase)
	if err == nil || !strings.Contains(err.Error(), "没有获取到私人漫游曲目") {
		t.Fatalf("空批次应返回错误，实际 %v", err)
	}
}

func TestFMModeClearedOnExplicitPlayAndClearUpcoming(t *testing.T) {
	src := &fmBrowseSource{
		fakeSource: newFakeSource(),
		id:         source.NetEase,
		fmBatches: [][]source.Track{
			{fmTrack(source.NetEase, "fm1", "FM-1"), fmTrack(source.NetEase, "fm2", "FM-2"), fmTrack(source.NetEase, "fm3", "FM-3")},
			{fmTrack(source.NetEase, "fm4", "FM-4")},
		},
	}
	eng := newFakeEngine()
	s := openTestSession(t, eng, src)
	ctx := context.Background()
	if err := s.SetMode(ctx, player.ModeOrdered); err != nil {
		t.Fatal(err)
	}

	if _, err := s.StartFM(ctx, source.NetEase); err != nil {
		t.Fatalf("StartFM: %v", err)
	}
	waitLoad(t, eng, 1)
	if src.fmCallCount() != 1 {
		t.Fatalf("3 首起步不应立刻续播，calls=%d", src.fmCallCount())
	}

	// 显式播放新队列应退出 FM 模式。
	manual := store.Song{Source: string(source.NetEase), RemoteID: "m1", Page: 1, Title: "手动歌", Duration: 100}
	if _, err := s.Play(ctx, PlayInput{Queue: []store.Song{manual}, QueueIndex: 0}); err != nil {
		t.Fatal(err)
	}
	waitLoad(t, eng, 2)

	// 在顺序模式队尾按 Next，不应触发 FM 续播。
	acc, err := s.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if acc.Started {
		t.Fatalf("退出 FM 后顺序队尾不应起播: %+v", acc)
	}
	if src.fmCallCount() != 1 {
		t.Fatalf("退出 FM 后不应再次调用 PersonalFM，calls=%d", src.fmCallCount())
	}

	// 重新进入 FM 后调用 ClearUpcoming，也应退出 FM 模式并丢弃在途续播。
	gate := make(chan struct{})
	src.fmMu.Lock()
	src.fmBatches = [][]source.Track{
		{fmTrack(source.NetEase, "fmA", "FM-A"), fmTrack(source.NetEase, "fmB", "FM-B")},
		{fmTrack(source.NetEase, "fmC", "FM-C")},
	}
	src.fmGates = []chan struct{}{nil, gate}
	src.fmCalls = 0
	src.fmMu.Unlock()

	if _, err := s.StartFM(ctx, source.NetEase); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool { return src.fmCallCount() >= 2 })

	if err := s.ClearUpcoming(ctx); err != nil {
		t.Fatal(err)
	}
	close(gate)
	// 放行旧续播后，确保它被 fmGeneration 丢弃而不会追加到队列。
	time.Sleep(40 * time.Millisecond)
	if got := len(s.Snapshot().Player.Queue); got != 1 {
		t.Fatalf("ClearUpcoming 后旧 FM 续播不应追加进队列，len=%d", got)
	}
}

func TestFeaturesImportBrowseAndSearchTypedAndStartFM(t *testing.T) {
	track1 := source.Track{Source: source.Bilibili, ExternalID: "BV1001", Page: 1, Title: "热门1", Artist: "UP1", Duration: 90}
	track2 := source.Track{Source: source.Bilibili, ExternalID: "BV1002", Page: 1, Title: "热门2", Artist: "UP2", Duration: 120}
	src := &fmBrowseSource{
		fakeSource: newFakeSource(),
		id:         source.Bilibili,
		fmBatches: [][]source.Track{
			{fmTrack(source.Bilibili, "BVfm1", "FM-B1"), fmTrack(source.Bilibili, "BVfm2", "FM-B2"), fmTrack(source.Bilibili, "BVfm3", "FM-B3")},
		},
		browsePage: source.BrowsePage{
			Title: "综合热门",
			Entries: []source.BrowseEntry{
				{Title: "热门1", Track: &track1},
				{Title: "热门2", Track: &track2},
			},
			Page: 1,
		},
		typedRes: source.TypedSearchResult{
			Entries: []source.BrowseEntry{
				{
					Title:    "深夜电台",
					Subtitle: "主播A",
					Cover:    "https://img/radio.jpg",
					Ref:      source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadio, ID: "7788"},
				},
			},
			HasMore: true,
		},
	}
	eng := newFakeEngine()
	s := openTestSession(t, eng, src)
	f := s.Features()
	ctx := context.Background()

	events, unsub := f.Subscribe()
	defer unsub()

	ref := source.BrowseRef{Source: source.Bilibili, Kind: source.BrowsePopular}
	pl, err := f.ImportBrowse(ctx, ref, "")
	if err != nil {
		t.Fatalf("ImportBrowse: %v", err)
	}
	if pl.Title != "综合热门" || pl.Count != 2 || pl.RemoteID != "browse:popular" {
		t.Fatalf("ImportBrowse 返回异常: %+v", pl)
	}
	select {
	case ev := <-events:
		if ev != "library.changed" {
			t.Fatalf("期望 library.changed 事件，实际 %q", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("ImportBrowse 未发出 library.changed")
	}

	// 只读浏览歌单禁止通过 Batch 写入曲目。
	batchRes, err := f.Batch(ctx, "add", pl.ID, Selection{
		Songs: []store.Song{{Source: string(source.Bilibili), RemoteID: "BV9999", Page: 1, Title: "新歌"}},
	})
	if err != nil {
		t.Fatalf("Batch add: %v", err)
	}
	if len(batchRes.Succeeded) != 0 || len(batchRes.Failed) != 1 {
		t.Fatalf("只读动态歌单应拒绝写入: %+v", batchRes)
	}

	// SearchTyped 通过 Features 透传并返回结果。
	typed, err := f.SearchTyped(ctx, "深夜", source.SearchRadios, 1, string(source.Bilibili))
	if err != nil {
		t.Fatalf("SearchTyped: %v", err)
	}
	if len(typed.Entries) != 1 || typed.Entries[0].Title != "深夜电台" || !typed.HasMore {
		t.Fatalf("SearchTyped 结果异常: %+v", typed)
	}

	// Features.StartFM 启动私人漫游。
	acc, err := f.StartFM(ctx, " bilibili ")
	if err != nil || !acc.Started {
		t.Fatalf("Features.StartFM: %+v %v", acc, err)
	}
	waitLoad(t, eng, 1)
}
