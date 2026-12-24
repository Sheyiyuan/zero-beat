package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/bili"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type pagedFakeSource struct {
	*baseFake
	mu          sync.Mutex
	order       source.PlaylistOrder
	pages       map[int]source.PlaylistTrackPage
	pageErrs    map[int]error
	onFetchPage func(ctx context.Context, page int)
	requested   []int
}

func (f *pagedFakeSource) PlaylistTrackOrder(string) source.PlaylistOrder {
	return f.order
}

func (f *pagedFakeSource) PlaylistTracksPage(ctx context.Context, _ string, page int) (source.PlaylistTrackPage, error) {
	if f.onFetchPage != nil {
		f.onFetchPage(ctx, page)
	}
	if err := ctx.Err(); err != nil {
		return source.PlaylistTrackPage{}, err
	}
	f.mu.Lock()
	f.requested = append(f.requested, page)
	err := f.pageErrs[page]
	res := f.pages[page]
	f.mu.Unlock()
	if err != nil {
		return source.PlaylistTrackPage{}, err
	}
	res.Page = page
	return res, nil
}

func (f *pagedFakeSource) requestedPages() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.requested...)
}

func fakeBiliTrack(n int, prefix string) source.Track {
	return source.Track{
		Source:     source.Bilibili,
		ExternalID: fmt.Sprintf("BV1%s%06d", prefix, n),
		Page:       1,
		Title:      fmt.Sprintf("%s-%d", prefix, n),
		Artist:     "UP",
		Duration:   180,
	}
}

func ensureRemotePlaylist(t *testing.T, st *store.Store, id, remoteID string) store.Playlist {
	t.Helper()
	p, err := st.EnsurePlaylist(store.Playlist{
		ID:       id,
		Source:   string(source.Bilibili),
		Title:    "远端歌单-" + id,
		Kind:     store.PlaylistKindRemote,
		RemoteID: remoteID,
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSyncRemotePlaylistInitialPageAndContinue(t *testing.T) {
	st := openTestStore(t)
	pl := ensureRemotePlaylist(t, st, "bili-fav-10", "10")

	t1, t2 := fakeBiliTrack(1, "init"), fakeBiliTrack(2, "init")
	t3, t4 := fakeBiliTrack(3, "init"), fakeBiliTrack(4, "init")
	t5 := fakeBiliTrack(5, "init")

	src := &pagedFakeSource{
		baseFake: &baseFake{id: source.Bilibili, caps: source.CapRemotePlaylists, logged: true},
		order:    source.PlaylistOrderNewest,
		pages: map[int]source.PlaylistTrackPage{
			1: {Tracks: []source.Track{t1, t2}, HasMore: true, Total: 5},
			2: {Tracks: []source.Track{t3, t4}, HasMore: true, Total: 5},
			3: {Tracks: []source.Track{t5}, HasMore: false, Total: 5},
		},
	}
	svc := New(source.NewRegistry(src), st, nil)

	revBefore := LibraryRevision()
	var events []RemoteSyncProgress
	p1, err := svc.SyncRemotePlaylist(context.Background(), pl, RemoteSyncOptions{
		InitialPages: 1,
		OnProgress:   func(pr RemoteSyncProgress) { events = append(events, pr) },
	})
	if err != nil {
		t.Fatalf("首屏同步失败: %v", err)
	}
	if p1.Page != 1 || p1.FetchedCount != 2 || p1.TotalCount != 5 || !p1.HasMore || p1.EarlyStopped {
		t.Fatalf("首屏进度不符: %+v", p1)
	}
	if LibraryRevision() <= revBefore {
		t.Fatal("首屏落库后应递增 LibraryRevision")
	}
	if !slices.Equal(src.requestedPages(), []int{1}) {
		t.Fatalf("首屏只应请求第 1 页，实际 %v", src.requestedPages())
	}
	ids, err := st.PlaylistSongIDs(pl.ID)
	if err != nil || len(ids) != 2 {
		t.Fatalf("首屏后应已落库 2 首: ids=%v err=%v", ids, err)
	}

	// 从第 2 页后台续拉剩余全部页。
	pRest, err := svc.SyncRemotePlaylist(context.Background(), pl, RemoteSyncOptions{
		StartPage:  2,
		OnProgress: func(pr RemoteSyncProgress) { events = append(events, pr) },
	})
	if err != nil {
		t.Fatalf("续拉失败: %v", err)
	}
	if pRest.Page != 3 || pRest.FetchedCount != 5 || pRest.TotalCount != 5 || pRest.HasMore || pRest.EarlyStopped {
		t.Fatalf("续拉最终进度不符: %+v", pRest)
	}
	if !slices.Equal(src.requestedPages(), []int{1, 2, 3}) {
		t.Fatalf("请求页序列不符: %v", src.requestedPages())
	}
	if len(events) != 3 || events[1].Page != 2 || events[1].FetchedCount != 4 || !events[1].HasMore {
		t.Fatalf("进度回调不符: %+v", events)
	}

	gotIDs, err := st.PlaylistSongIDs(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := []string{t1.Key(), t2.Key(), t3.Key(), t4.Key(), t5.Key()}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("完整歌单顺序不符: got=%v want=%v", gotIDs, wantIDs)
	}
}

func TestSyncRemotePlaylistIncrementalEarlyStop(t *testing.T) {
	st := openTestStore(t)
	pl := ensureRemotePlaylist(t, st, "bili-fav-20", "20")

	old1, old2, old3, old4 := fakeBiliTrack(1, "old0"), fakeBiliTrack(2, "old0"), fakeBiliTrack(3, "old0"), fakeBiliTrack(4, "old0")
	if err := st.ReplacePlaylistSongs(pl.ID, []store.Song{
		SongFromTrack(old1), SongFromTrack(old2), SongFromTrack(old3), SongFromTrack(old4),
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetCustomTitle(old1.Key(), "旧歌1自定义名"); err != nil {
		t.Fatal(err)
	}

	new1, new2 := fakeBiliTrack(1, "new0"), fakeBiliTrack(2, "new0")
	src := &pagedFakeSource{
		baseFake: &baseFake{id: source.Bilibili, caps: source.CapRemotePlaylists, logged: true},
		order:    source.PlaylistOrderNewest,
		pages: map[int]source.PlaylistTrackPage{
			1: {Tracks: []source.Track{new1, new2, old1}, HasMore: true, Total: 6},
			2: {Tracks: []source.Track{old2, old3, old4}, HasMore: false, Total: 6},
		},
	}
	svc := New(source.NewRegistry(src), st, nil)

	var progressCalls []RemoteSyncProgress
	res, err := svc.SyncRemotePlaylist(context.Background(), pl, RemoteSyncOptions{
		OnProgress: func(pr RemoteSyncProgress) { progressCalls = append(progressCalls, pr) },
	})
	if err != nil {
		t.Fatalf("增量同步失败: %v", err)
	}
	if !res.EarlyStopped || res.HasMore || res.Page != 1 || res.TotalCount != 6 {
		t.Fatalf("应在首屏触发增量早停: %+v", res)
	}
	if !slices.Equal(src.requestedPages(), []int{1}) {
		t.Fatalf("增量早停不应请求第 2 页，实际请求 %v", src.requestedPages())
	}
	if len(progressCalls) != 1 || !progressCalls[0].EarlyStopped {
		t.Fatalf("早停回调异常: %+v", progressCalls)
	}

	gotIDs, err := st.PlaylistSongIDs(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantIDs := []string{new1.Key(), new2.Key(), old1.Key(), old2.Key(), old3.Key(), old4.Key()}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("增量合并后应保留旧歌顺序: got=%v want=%v", gotIDs, wantIDs)
	}
	if alias := st.CustomTitle(old1.Key()); alias != "旧歌1自定义名" {
		t.Fatalf("增量合并后用户别名丢失: %q", alias)
	}
}

func TestSyncRemotePlaylistDeletionFallbackToFullResync(t *testing.T) {
	st := openTestStore(t)
	pl := ensureRemotePlaylist(t, st, "bili-fav-30", "30")

	s1, s2, s3, s4, s5 := fakeBiliTrack(1, "del0"), fakeBiliTrack(2, "del0"), fakeBiliTrack(3, "del0"), fakeBiliTrack(4, "del0"), fakeBiliTrack(5, "del0")
	if err := st.ReplacePlaylistSongs(pl.ID, []store.Song{
		SongFromTrack(s1), SongFromTrack(s2), SongFromTrack(s3), SongFromTrack(s4), SongFromTrack(s5),
	}); err != nil {
		t.Fatal(err)
	}

	// 远端删除了 s4、s5，总数 3 < 本地 5；第 1 页虽全在本地，也必须自动退回全量对齐。
	src := &pagedFakeSource{
		baseFake: &baseFake{id: source.Bilibili, caps: source.CapRemotePlaylists, logged: true},
		order:    source.PlaylistOrderNewest,
		pages: map[int]source.PlaylistTrackPage{
			1: {Tracks: []source.Track{s1, s2}, HasMore: true, Total: 3},
			2: {Tracks: []source.Track{s3}, HasMore: false, Total: 3},
		},
	}
	svc := New(source.NewRegistry(src), st, nil)

	res, err := svc.SyncRemotePlaylist(context.Background(), pl, RemoteSyncOptions{})
	if err != nil {
		t.Fatalf("远端删歌全量回退失败: %v", err)
	}
	if res.EarlyStopped || res.HasMore || res.TotalCount != 3 {
		t.Fatalf("删歌回退结果不符: %+v", res)
	}
	if !slices.Equal(src.requestedPages(), []int{1, 2}) {
		t.Fatalf("删歌回退应拉完全部页，实际请求 %v", src.requestedPages())
	}
	gotIDs, err := st.PlaylistSongIDs(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gotIDs, []string{s1.Key(), s2.Key(), s3.Key()}) {
		t.Fatalf("已删曲目应被移除: got=%v", gotIDs)
	}
}

func TestSyncRemotePlaylistFullResyncAndTruncation(t *testing.T) {
	st := openTestStore(t)
	pl := ensureRemotePlaylist(t, st, "bili-fav-40", "40")

	s1, s2, s3 := fakeBiliTrack(1, "full"), fakeBiliTrack(2, "full"), fakeBiliTrack(3, "full")
	if err := st.ReplacePlaylistSongs(pl.ID, []store.Song{
		SongFromTrack(s1), SongFromTrack(s2), SongFromTrack(s3),
	}); err != nil {
		t.Fatal(err)
	}

	s4 := fakeBiliTrack(4, "full")
	src := &pagedFakeSource{
		baseFake: &baseFake{id: source.Bilibili, caps: source.CapRemotePlaylists, logged: true},
		order:    source.PlaylistOrderNewest,
		pages: map[int]source.PlaylistTrackPage{
			1: {Tracks: []source.Track{s1, s2}, HasMore: true, Total: 3},
			2: {Tracks: []source.Track{s4}, HasMore: false, Total: 3},
		},
	}
	svc := New(source.NewRegistry(src), st, nil)

	// FullResync=true 时不触发早停，全量对齐替换 s3 为 s4。
	res, err := svc.SyncRemotePlaylist(context.Background(), pl, RemoteSyncOptions{FullResync: true})
	if err != nil {
		t.Fatalf("FullResync 失败: %v", err)
	}
	if res.EarlyStopped || res.HasMore || res.FetchedCount != 3 || res.TotalCount != 3 {
		t.Fatalf("FullResync 结果不符: %+v", res)
	}
	if !slices.Equal(src.requestedPages(), []int{1, 2}) {
		t.Fatalf("FullResync 应拉取全部页，实际 %v", src.requestedPages())
	}
	gotIDs, err := st.PlaylistSongIDs(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gotIDs, []string{s1.Key(), s2.Key(), s4.Key()}) {
		t.Fatalf("FullResync 曲目不符: %v", gotIDs)
	}

	// 非空歌单在 FullResync=true 时即使传入 InitialPages/StartPage，也始终从第 1 页全量拉完再原子替换，
	// 避免分段写入导致乱序或漏删旧歌。
	n0 := fakeBiliTrack(9, "full")
	src2 := &pagedFakeSource{
		baseFake: &baseFake{id: source.Bilibili, caps: source.CapRemotePlaylists, logged: true},
		order:    source.PlaylistOrderNewest,
		pages: map[int]source.PlaylistTrackPage{
			1: {Tracks: []source.Track{n0, s1}, HasMore: true, Total: 3},
			2: {Tracks: []source.Track{s4}, HasMore: false, Total: 3},
		},
	}
	svc2 := New(source.NewRegistry(src2), st, nil)
	fullAtom, err := svc2.SyncRemotePlaylist(context.Background(), pl, RemoteSyncOptions{
		FullResync:   true,
		InitialPages: 1,
		StartPage:    2,
	})
	if err != nil {
		t.Fatalf("FullResync 原子对齐失败: %v", err)
	}
	if fullAtom.HasMore || fullAtom.EarlyStopped || fullAtom.Page != 2 || fullAtom.FetchedCount != 3 || fullAtom.TotalCount != 3 {
		t.Fatalf("FullResync 原子对齐进度不符: %+v", fullAtom)
	}
	if !slices.Equal(src2.requestedPages(), []int{1, 2}) {
		t.Fatalf("FullResync 应忽略 StartPage/InitialPages 从第 1 页拉完全部页，实际 %v", src2.requestedPages())
	}
	gotAtom, err := st.PlaylistSongIDs(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gotAtom, []string{n0.Key(), s1.Key(), s4.Key()}) {
		t.Fatalf("FullResync 原子对齐后应清除已删曲目 s2 并按远端顺序落库: %v", gotAtom)
	}

	// 非 FullResync 且不触发早停时，InitialPages=1 才截断并合并已拉取前缀。
	n1 := fakeBiliTrack(10, "full")
	src3 := &pagedFakeSource{
		baseFake: &baseFake{id: source.Bilibili, caps: source.CapRemotePlaylists, logged: true},
		order:    source.PlaylistOrderUnknown,
		pages: map[int]source.PlaylistTrackPage{
			1: {Tracks: []source.Track{n1, n0}, HasMore: true, Total: 4},
			2: {Tracks: []source.Track{s1, s4}, HasMore: false, Total: 4},
		},
	}
	svc3 := New(source.NewRegistry(src3), st, nil)
	trunc, err := svc3.SyncRemotePlaylist(context.Background(), pl, RemoteSyncOptions{
		InitialPages: 1,
	})
	if err != nil {
		t.Fatalf("截断同步失败: %v", err)
	}
	if !trunc.HasMore || trunc.EarlyStopped || trunc.Page != 1 {
		t.Fatalf("截断进度不符: %+v", trunc)
	}
	gotTrunc, err := st.PlaylistSongIDs(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gotTrunc, []string{n1.Key(), n0.Key(), s1.Key(), s4.Key()}) {
		t.Fatalf("截断前缀合并结果不符: %v", gotTrunc)
	}
}

func TestSyncRemotePlaylistPartialLocalDoesNotEarlyStop(t *testing.T) {
	st := openTestStore(t)
	pl := ensureRemotePlaylist(t, st, "bili-fav-partial", "41")

	allTracks := make([]source.Track, 60)
	allWant := make([]string, 60)
	for i := 0; i < 60; i++ {
		allTracks[i] = fakeBiliTrack(i+1, "part")
		allWant[i] = allTracks[i].Key()
	}

	// 本地仅同步过前 20 首，远端共有 60 首（3 页）。
	localSongs := make([]store.Song, 20)
	for i := 0; i < 20; i++ {
		localSongs[i] = SongFromTrack(allTracks[i])
	}
	if err := st.ReplacePlaylistSongs(pl.ID, localSongs); err != nil {
		t.Fatal(err)
	}

	src := &pagedFakeSource{
		baseFake: &baseFake{id: source.Bilibili, caps: source.CapRemotePlaylists, logged: true},
		order:    source.PlaylistOrderNewest,
		pages: map[int]source.PlaylistTrackPage{
			1: {Tracks: allTracks[0:20], HasMore: true, Total: 60},
			2: {Tracks: allTracks[20:40], HasMore: true, Total: 60},
			3: {Tracks: allTracks[40:60], HasMore: false, Total: 60},
		},
	}
	svc := New(source.NewRegistry(src), st, nil)

	res, err := svc.SyncRemotePlaylist(context.Background(), pl, RemoteSyncOptions{})
	if err != nil {
		t.Fatalf("部分同步歌单增量拉取失败: %v", err)
	}
	if res.EarlyStopped || res.HasMore || res.FetchedCount != 60 || res.TotalCount != 60 {
		t.Fatalf("部分同步歌单不应在首屏早停截断: %+v", res)
	}
	if !slices.Equal(src.requestedPages(), []int{1, 2, 3}) {
		t.Fatalf("应拉齐全部 3 页，实际请求 %v", src.requestedPages())
	}
	gotIDs, err := st.PlaylistSongIDs(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gotIDs, allWant) {
		t.Fatalf("部分同步补全后曲目不符: got=%d want=%d", len(gotIDs), len(allWant))
	}
}

func TestSyncRemotePlaylistHeadAddTailDeleteFallsBackToFullResync(t *testing.T) {
	st := openTestStore(t)
	pl := ensureRemotePlaylist(t, st, "bili-fav-swap", "42")

	s1, s2, s3, s4 := fakeBiliTrack(1, "swap"), fakeBiliTrack(2, "swap"), fakeBiliTrack(3, "swap"), fakeBiliTrack(4, "swap")
	if err := st.ReplacePlaylistSongs(pl.ID, []store.Song{
		SongFromTrack(s1), SongFromTrack(s2), SongFromTrack(s3), SongFromTrack(s4),
	}); err != nil {
		t.Fatal(err)
	}

	// 远端头增 1 首 new1、尾删 1 首 s4，总数仍为 4（Total == prevCount）。
	new1 := fakeBiliTrack(9, "swap")
	src := &pagedFakeSource{
		baseFake: &baseFake{id: source.Bilibili, caps: source.CapRemotePlaylists, logged: true},
		order:    source.PlaylistOrderNewest,
		pages: map[int]source.PlaylistTrackPage{
			1: {Tracks: []source.Track{new1, s1}, HasMore: true, Total: 4},
			2: {Tracks: []source.Track{s2, s3}, HasMore: false, Total: 4},
		},
	}
	svc := New(source.NewRegistry(src), st, nil)

	res, err := svc.SyncRemotePlaylist(context.Background(), pl, RemoteSyncOptions{})
	if err != nil {
		t.Fatalf("头增尾删同步失败: %v", err)
	}
	if res.EarlyStopped || res.HasMore || res.FetchedCount != 4 || res.TotalCount != 4 {
		t.Fatalf("头增尾删不应触发早停: %+v", res)
	}
	if !slices.Equal(src.requestedPages(), []int{1, 2}) {
		t.Fatalf("头增尾删应退回全量拉取全部页，实际请求 %v", src.requestedPages())
	}
	gotIDs, err := st.PlaylistSongIDs(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gotIDs, []string{new1.Key(), s1.Key(), s2.Key(), s3.Key()}) {
		t.Fatalf("头增尾删后应清除被删旧歌 s4: got=%v", gotIDs)
	}
}

func TestSyncRemotePlaylistEmptyInvalidPages(t *testing.T) {
	t.Run("第一页全失效不清空歌单也不误早停", func(t *testing.T) {
		st := openTestStore(t)
		pl := ensureRemotePlaylist(t, st, "bili-fav-empty1", "43")

		old1, old2 := fakeBiliTrack(1, "emp1"), fakeBiliTrack(2, "emp1")
		if err := st.ReplacePlaylistSongs(pl.ID, []store.Song{
			SongFromTrack(old1), SongFromTrack(old2),
		}); err != nil {
			t.Fatal(err)
		}
		new1 := fakeBiliTrack(3, "emp1")
		src := &pagedFakeSource{
			baseFake: &baseFake{id: source.Bilibili, caps: source.CapRemotePlaylists, logged: true},
			order:    source.PlaylistOrderNewest,
			pages: map[int]source.PlaylistTrackPage{
				1: {Tracks: nil, HasMore: true, Total: 4},
				2: {Tracks: []source.Track{new1, old1, old2}, HasMore: false, Total: 4},
			},
		}
		svc := New(source.NewRegistry(src), st, nil)

		res, err := svc.SyncRemotePlaylist(context.Background(), pl, RemoteSyncOptions{})
		if err != nil {
			t.Fatalf("同步失败: %v", err)
		}
		if res.EarlyStopped || res.HasMore || res.FetchedCount != 3 {
			t.Fatalf("进度不符: %+v", res)
		}
		if !slices.Equal(src.requestedPages(), []int{1, 2}) {
			t.Fatalf("应继续拉取第 2 页，实际 %v", src.requestedPages())
		}
		gotIDs, err := st.PlaylistSongIDs(pl.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(gotIDs, []string{new1.Key(), old1.Key(), old2.Key()}) {
			t.Fatalf("第 2 页有效曲目应正常落库: %v", gotIDs)
		}
	})

	t.Run("中间页全失效不提前截断", func(t *testing.T) {
		st := openTestStore(t)
		pl := ensureRemotePlaylist(t, st, "bili-fav-empty2", "44")

		s1, s2, s3, s4 := fakeBiliTrack(1, "emp2"), fakeBiliTrack(2, "emp2"), fakeBiliTrack(3, "emp2"), fakeBiliTrack(4, "emp2")
		if err := st.ReplacePlaylistSongs(pl.ID, []store.Song{
			SongFromTrack(s1), SongFromTrack(s2),
		}); err != nil {
			t.Fatal(err)
		}
		src := &pagedFakeSource{
			baseFake: &baseFake{id: source.Bilibili, caps: source.CapRemotePlaylists, logged: true},
			order:    source.PlaylistOrderNewest,
			pages: map[int]source.PlaylistTrackPage{
				1: {Tracks: []source.Track{s1, s2}, HasMore: true, Total: 6},
				2: {Tracks: nil, HasMore: true, Total: 6},
				3: {Tracks: []source.Track{s3, s4}, HasMore: false, Total: 6},
			},
		}
		svc := New(source.NewRegistry(src), st, nil)

		res, err := svc.SyncRemotePlaylist(context.Background(), pl, RemoteSyncOptions{})
		if err != nil {
			t.Fatalf("同步失败: %v", err)
		}
		if res.EarlyStopped || res.HasMore || res.FetchedCount != 4 {
			t.Fatalf("进度不符: %+v", res)
		}
		if !slices.Equal(src.requestedPages(), []int{1, 2, 3}) {
			t.Fatalf("中间空页不应截断，实际请求 %v", src.requestedPages())
		}
		gotIDs, err := st.PlaylistSongIDs(pl.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(gotIDs, []string{s1.Key(), s2.Key(), s3.Key(), s4.Key()}) {
			t.Fatalf("后续有效页曲目应正常落库: %v", gotIDs)
		}
	})

	t.Run("连续空页达到上限强行终止防无限循环", func(t *testing.T) {
		st := openTestStore(t)
		pl := ensureRemotePlaylist(t, st, "bili-fav-empty3", "45")

		s1 := fakeBiliTrack(1, "emp3")
		src := &pagedFakeSource{
			baseFake: &baseFake{id: source.Bilibili, caps: source.CapRemotePlaylists, logged: true},
			order:    source.PlaylistOrderNewest,
			pages: map[int]source.PlaylistTrackPage{
				1: {Tracks: []source.Track{s1}, HasMore: true, Total: 10},
				2: {Tracks: nil, HasMore: true, Total: 10},
				3: {Tracks: nil, HasMore: true, Total: 10},
				4: {Tracks: nil, HasMore: true, Total: 10},
				5: {Tracks: nil, HasMore: true, Total: 10},
			},
		}
		svc := New(source.NewRegistry(src), st, nil)

		res, err := svc.SyncRemotePlaylist(context.Background(), pl, RemoteSyncOptions{})
		if err != nil {
			t.Fatalf("同步失败: %v", err)
		}
		if res.HasMore || res.FetchedCount != 1 {
			t.Fatalf("连续 3 页空后应强行终止: %+v", res)
		}
		if !slices.Equal(src.requestedPages(), []int{1, 2, 3, 4}) {
			t.Fatalf("应在连续 3 个空页后终止，实际请求 %v", src.requestedPages())
		}
		gotIDs, err := st.PlaylistSongIDs(pl.ID)
		if err != nil || !slices.Equal(gotIDs, []string{s1.Key()}) {
			t.Fatalf("已落库的有效曲目应保留: got=%v err=%v", gotIDs, err)
		}
	})
}

func TestSyncRemotePlaylistEmptyCancelPreservesFetchedPages(t *testing.T) {
	st := openTestStore(t)
	pl := ensureRemotePlaylist(t, st, "bili-fav-50", "50")

	t1, t2 := fakeBiliTrack(1, "strm"), fakeBiliTrack(2, "strm")
	t3, t4 := fakeBiliTrack(3, "strm"), fakeBiliTrack(4, "strm")
	t5 := fakeBiliTrack(5, "strm")

	ctx, cancel := context.WithCancel(context.Background())
	src := &pagedFakeSource{
		baseFake: &baseFake{id: source.Bilibili, caps: source.CapRemotePlaylists, logged: true},
		order:    source.PlaylistOrderNewest,
		pages: map[int]source.PlaylistTrackPage{
			1: {Tracks: []source.Track{t1, t2}, HasMore: true, Total: 5},
			2: {Tracks: []source.Track{t3, t4}, HasMore: true, Total: 5},
			3: {Tracks: []source.Track{t5}, HasMore: false, Total: 5},
		},
		onFetchPage: func(_ context.Context, page int) {
			if page == 3 {
				cancel()
			}
		},
	}
	svc := New(source.NewRegistry(src), st, nil)

	prog, err := svc.SyncRemotePlaylist(ctx, pl, RemoteSyncOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("期望返回 context.Canceled，实际 %v", err)
	}
	if prog.Page != 2 || prog.FetchedCount != 4 || !prog.HasMore {
		t.Fatalf("取消时应保留前两页进度: %+v", prog)
	}

	gotIDs, err := st.PlaylistSongIDs(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gotIDs, []string{t1.Key(), t2.Key(), t3.Key(), t4.Key()}) {
		t.Fatalf("空歌单流式拉取中途取消应保留已落库的前两页，实际 %v", gotIDs)
	}
}

func TestSyncRemotePlaylistNonEmptyErrorNeverClearsLocal(t *testing.T) {
	st := openTestStore(t)
	pl := ensureRemotePlaylist(t, st, "bili-fav-60", "60")

	old1, old2, old3 := fakeBiliTrack(1, "keep"), fakeBiliTrack(2, "keep"), fakeBiliTrack(3, "keep")
	if err := st.ReplacePlaylistSongs(pl.ID, []store.Song{
		SongFromTrack(old1), SongFromTrack(old2), SongFromTrack(old3),
	}); err != nil {
		t.Fatal(err)
	}
	wantKeep := []string{old1.Key(), old2.Key(), old3.Key()}

	// 场景 1：第 2 页遭遇风控/网络错误。
	new1 := fakeBiliTrack(9, "keep")
	srcErr := &pagedFakeSource{
		baseFake: &baseFake{id: source.Bilibili, caps: source.CapRemotePlaylists, logged: true},
		order:    source.PlaylistOrderNewest,
		pages: map[int]source.PlaylistTrackPage{
			1: {Tracks: []source.Track{new1}, HasMore: true, Total: 4},
		},
		pageErrs: map[int]error{
			2: errors.New("code=-352 风控拦截"),
		},
	}
	svc := New(source.NewRegistry(srcErr), st, nil)
	prog, err := svc.SyncRemotePlaylist(context.Background(), pl, RemoteSyncOptions{FullResync: true})
	if err == nil {
		t.Fatal("第 2 页报错时应返回错误")
	}
	if prog.Page != 1 || prog.FetchedCount != 1 {
		t.Fatalf("报错时应返回已收集进度: %+v", prog)
	}
	gotIDs, err := st.PlaylistSongIDs(pl.ID)
	if err != nil || !slices.Equal(gotIDs, wantKeep) {
		t.Fatalf("风控/网络报错后绝不能清空或破坏本地旧歌: got=%v err=%v", gotIDs, err)
	}

	// 场景 2：第 2 页中途 ctx 取消。
	ctx, cancel := context.WithCancel(context.Background())
	srcCancel := &pagedFakeSource{
		baseFake: &baseFake{id: source.Bilibili, caps: source.CapRemotePlaylists, logged: true},
		order:    source.PlaylistOrderNewest,
		pages: map[int]source.PlaylistTrackPage{
			1: {Tracks: []source.Track{new1}, HasMore: true, Total: 4},
			2: {Tracks: []source.Track{old1, old2, old3}, HasMore: false, Total: 4},
		},
		onFetchPage: func(_ context.Context, page int) {
			if page == 2 {
				cancel()
			}
		},
	}
	svc2 := New(source.NewRegistry(srcCancel), st, nil)
	if _, err := svc2.SyncRemotePlaylist(ctx, pl, RemoteSyncOptions{FullResync: true}); !errors.Is(err, context.Canceled) {
		t.Fatalf("期望返回 context.Canceled，实际 %v", err)
	}
	gotIDs, err = st.PlaylistSongIDs(pl.ID)
	if err != nil || !slices.Equal(gotIDs, wantKeep) {
		t.Fatalf("全量刷新中途取消后绝不能清空本地旧歌: got=%v err=%v", gotIDs, err)
	}
}

func TestRefreshMixinRefsUsesIncrementalEarlyStop(t *testing.T) {
	st := openTestStore(t)
	remote := ensureRemotePlaylist(t, st, "bili-fav-70", "70")

	old1, old2, old3 := fakeBiliTrack(1, "mix0"), fakeBiliTrack(2, "mix0"), fakeBiliTrack(3, "mix0")
	if err := st.ReplacePlaylistSongs(remote.ID, []store.Song{
		SongFromTrack(old1), SongFromTrack(old2), SongFromTrack(old3),
	}); err != nil {
		t.Fatal(err)
	}
	mixin, err := st.CreateMixin("混合歌单", []string{remote.ID})
	if err != nil {
		t.Fatal(err)
	}

	new1 := fakeBiliTrack(9, "mix0")
	src := &pagedFakeSource{
		baseFake: &baseFake{id: source.Bilibili, caps: source.CapRemotePlaylists, logged: true},
		order:    source.PlaylistOrderNewest,
		pages: map[int]source.PlaylistTrackPage{
			1: {Tracks: []source.Track{new1, old1}, HasMore: true, Total: 4},
			2: {Tracks: []source.Track{old2, old3}, HasMore: false, Total: 4},
		},
	}
	svc := New(source.NewRegistry(src), st, nil)

	if _, warn := svc.PreparePlaylist(context.Background(), mixin, false); warn != nil {
		t.Fatalf("混合歌单刷新不应出错: %v", warn)
	}
	if !slices.Equal(src.requestedPages(), []int{1}) {
		t.Fatalf("refreshMixinRefs 应走增量早停只拉第 1 页，实际请求 %v", src.requestedPages())
	}
	gotIDs, err := st.PlaylistSongIDs(remote.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gotIDs, []string{new1.Key(), old1.Key(), old2.Key(), old3.Key()}) {
		t.Fatalf("混合歌单引用增量合并后顺序不符: %v", gotIDs)
	}
}

type pagedBrowserFake struct {
	mu           sync.Mutex
	pages        map[int]source.BrowsePage
	requested    []int
	priorities   []bili.Priority
	onBrowsePage func(ctx context.Context, page int)
}

func (b *pagedBrowserFake) BrowseRoots() []source.BrowseEntry { return nil }
func (b *pagedBrowserFake) TrackProfiles(context.Context, source.Ref) ([]source.BrowseEntry, error) {
	return nil, nil
}
func (b *pagedBrowserFake) Browse(ctx context.Context, _ source.BrowseRef, page int) (source.BrowsePage, error) {
	if b.onBrowsePage != nil {
		b.onBrowsePage(ctx, page)
	}
	if err := ctx.Err(); err != nil {
		return source.BrowsePage{}, err
	}
	b.mu.Lock()
	b.requested = append(b.requested, page)
	b.priorities = append(b.priorities, bili.PriorityFromContext(ctx))
	res := b.pages[page]
	b.mu.Unlock()
	res.Page = page
	return res, nil
}

func browseEntriesOf(tracks ...source.Track) []source.BrowseEntry {
	out := make([]source.BrowseEntry, 0, len(tracks))
	for _, tr := range tracks {
		tCopy := tr
		out = append(out, source.BrowseEntry{Title: tCopy.Title, Track: &tCopy})
	}
	return out
}

func TestFetchBrowseTracksFullPaginationAndCancel(t *testing.T) {
	// 1. 多页 BrowseSeason 完整拉取所有页，且 B 站使用后台优先级。
	t1, t2 := fakeBiliTrack(1, "seas"), fakeBiliTrack(2, "seas")
	t3, t4 := fakeBiliTrack(3, "seas"), fakeBiliTrack(4, "seas")
	t5 := fakeBiliTrack(5, "seas")
	seasonBrowser := &pagedBrowserFake{
		pages: map[int]source.BrowsePage{
			1: {Entries: browseEntriesOf(t1, t2), HasMore: true},
			2: {Entries: browseEntriesOf(t3, t4), HasMore: true},
			3: {Entries: browseEntriesOf(t5), HasMore: false},
		},
	}
	seasonRef := source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseSeason, ID: "123:456"}
	got, err := fetchBrowseTracks(context.Background(), seasonBrowser, seasonRef)
	if err != nil {
		t.Fatalf("BrowseSeason 完整拉取失败: %v", err)
	}
	if len(got) != 5 {
		t.Fatalf("BrowseSeason 应拉取全部 5 首，实际 %d", len(got))
	}
	if !slices.Equal(seasonBrowser.requested, []int{1, 2, 3}) {
		t.Fatalf("BrowseSeason 请求页序不符: %v", seasonBrowser.requested)
	}
	for i, pr := range seasonBrowser.priorities {
		if pr != bili.PriorityBackground {
			t.Fatalf("B 站多页 BrowseSeason 第 %d 页应使用 PriorityBackground，实际 %v", i+1, pr)
		}
	}

	// 2. 多页 BrowseFavorite 在第 3 页中途取消，正确中止并返回错误与已收集曲目。
	ctx, cancel := context.WithCancel(context.Background())
	favBrowser := &pagedBrowserFake{
		pages: map[int]source.BrowsePage{
			1: {Entries: browseEntriesOf(t1, t2), HasMore: true},
			2: {Entries: browseEntriesOf(t3, t4), HasMore: true},
			3: {Entries: browseEntriesOf(t5), HasMore: false},
		},
		onBrowsePage: func(_ context.Context, page int) {
			if page == 3 {
				cancel()
			}
		},
	}
	favRef := source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseFavorite, ID: "999"}
	partial, err := fetchBrowseTracks(ctx, favBrowser, favRef)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("BrowseFavorite 中途取消应返回 context.Canceled，实际 %v", err)
	}
	if len(partial) != 4 {
		t.Fatalf("取消前应已收集前两页 4 首，实际 %d", len(partial))
	}

	// 3. 无限分页榜（如 BrowsePopular）保持最多 2 页轻量拉取，避免拉爆。
	popBrowser := &pagedBrowserFake{
		pages: map[int]source.BrowsePage{
			1: {Entries: browseEntriesOf(t1, t2), HasMore: true},
			2: {Entries: browseEntriesOf(t3, t4), HasMore: true},
			3: {Entries: browseEntriesOf(t5), HasMore: true},
		},
	}
	popRef := source.BrowseRef{Source: source.Bilibili, Kind: source.BrowsePopular}
	popTracks, err := fetchBrowseTracks(context.Background(), popBrowser, popRef)
	if err != nil {
		t.Fatalf("BrowsePopular 拉取失败: %v", err)
	}
	if len(popTracks) != 4 || !slices.Equal(popBrowser.requested, []int{1, 2}) {
		t.Fatalf("BrowsePopular 应保持最多拉取 2 页，实际 tracks=%d pages=%v", len(popTracks), popBrowser.requested)
	}
}
