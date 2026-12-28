package app

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/bili"
	"github.com/sheyiyuan/zero-beat/core/netguard"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type stubBiliBrowser struct {
	baseFake
	resolveFn   func(context.Context, source.Ref, source.Quality) (source.Resolved, error)
	mu          sync.Mutex
	pages       map[string]source.BrowsePage
	errByID     map[string]error
	calls       []string
	priorities  []bili.Priority
	inFlight    atomic.Int32
	maxInFlight atomic.Int32
	delay       time.Duration
	onBrowse    func(id string)
}

func (b *stubBiliBrowser) Resolve(ctx context.Context, ref source.Ref, q source.Quality) (source.Resolved, error) {
	if b.resolveFn != nil {
		return b.resolveFn(ctx, ref, q)
	}
	return b.baseFake.Resolve(ctx, ref, q)
}

func (b *stubBiliBrowser) BrowseRoots() []source.BrowseEntry { return nil }
func (b *stubBiliBrowser) TrackProfiles(context.Context, source.Ref) ([]source.BrowseEntry, error) {
	return nil, nil
}
func (b *stubBiliBrowser) Browse(ctx context.Context, ref source.BrowseRef, _ int) (source.BrowsePage, error) {
	cur := b.inFlight.Add(1)
	for {
		prev := b.maxInFlight.Load()
		if cur <= prev || b.maxInFlight.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer b.inFlight.Add(-1)

	if b.delay > 0 {
		select {
		case <-time.After(b.delay):
		case <-ctx.Done():
			return source.BrowsePage{}, ctx.Err()
		}
	}
	b.mu.Lock()
	b.calls = append(b.calls, ref.ID)
	b.priorities = append(b.priorities, bili.PriorityFromContext(ctx))
	err := b.errByID[ref.ID]
	page, ok := b.pages[ref.ID]
	cb := b.onBrowse
	b.mu.Unlock()
	if cb != nil {
		cb(ref.ID)
	}
	if err != nil {
		return source.BrowsePage{}, err
	}
	if !ok {
		return source.BrowsePage{}, fmt.Errorf("not found: %s", ref.ID)
	}
	return page, nil
}

func TestFormatPartSongTitle(t *testing.T) {
	cases := []struct {
		video, part string
		page, total int
		want        string
	}{
		{"宇宙冷漠", "Off Vocal", 2, 2, "宇宙冷漠 / Off Vocal"},
		{"宇宙冷漠", "Vocal", 1, 2, "宇宙冷漠 / Vocal"},
		{"宇宙冷漠", "宇宙冷漠", 1, 2, "宇宙冷漠"},
		{"宇宙冷漠", "宇宙冷漠", 2, 2, "宇宙冷漠 / P2"},
		{"宇宙冷漠", "", 2, 3, "宇宙冷漠 / P2"},
		{"宇宙冷漠", "", 1, 3, "宇宙冷漠"},
		{"单P视频", "分P名", 1, 1, "单P视频"},
		{"", "Off Vocal", 2, 2, "Off Vocal"},
		{"", "", 3, 3, "P3"},
	}
	for _, tc := range cases {
		if got := FormatPartSongTitle(tc.video, tc.part, tc.page, tc.total); got != tc.want {
			t.Errorf("FormatPartSongTitle(%q, %q, %d, %d) = %q, want %q", tc.video, tc.part, tc.page, tc.total, got, tc.want)
		}
	}
}

func TestPlaylistManageHideAndPartsMode(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "manage.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	bvid := "BV1manage001"
	browser := &stubBiliBrowser{
		baseFake: baseFake{id: source.Bilibili, caps: source.CapBrowse | source.CapMultiPart},
		pages: map[string]source.BrowsePage{
			bvid: {
				Title: "宇宙冷漠",
				Cover: "https://example.com/c.jpg",
				Entries: []source.BrowseEntry{
					{Track: &source.Track{Source: source.Bilibili, ExternalID: bvid, Page: 1, CID: 101, PartCount: 3, Title: "Vocal", Artist: "UP", Duration: 200}},
					{Track: &source.Track{Source: source.Bilibili, ExternalID: bvid, Page: 2, CID: 102, PartCount: 3, Title: "Off Vocal", Artist: "UP", Duration: 198}},
					{Track: &source.Track{Source: source.Bilibili, ExternalID: bvid, Page: 3, CID: 103, PartCount: 3, Title: "宇宙冷漠 · P3", Artist: "UP", Duration: 205}},
				},
			},
		},
	}
	svc := New(source.NewRegistry(browser), st, nil)
	defer svc.Close()

	pl, err := st.EnsurePlaylist(store.Playlist{ID: "bili-fav-1", Source: "bilibili", Title: "B站收藏", Kind: store.PlaylistKindRemote, RemoteID: "1"})
	if err != nil {
		t.Fatal(err)
	}
	single := store.Song{Source: "netease", RemoteID: "123", Page: 1, Title: "普通单曲", Artist: "歌手"}
	multiP1 := store.Song{Source: "bilibili", RemoteID: bvid, BVID: bvid, Page: 1, PartCount: 3, Title: "宇宙冷漠", Artist: "UP"}
	if err := st.ReplacePlaylistSongs(pl.ID, []store.Song{single, multiP1}); err != nil {
		t.Fatal(err)
	}

	// Before parts cache: multi-P entry shows PartsLoaded=false, PartCount=3.
	view, err := svc.PlaylistManage(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Entries) != 2 || view.TotalVisible != 2 || view.TotalHidden != 0 {
		t.Fatalf("initial view = %+v", view)
	}
	if !view.Entries[1].IsMultiPart || view.Entries[1].PartsLoaded || view.Entries[1].PartCount != 3 {
		t.Fatalf("multi entry before cache = %+v", view.Entries[1])
	}

	// Load parts cache via EnsureVideoParts (foreground).
	parts, err := svc.EnsureVideoParts(t.Context(), source.Bilibili, bvid, false, true)
	if err != nil || len(parts) != 3 {
		t.Fatalf("EnsureVideoParts = %+v, %v", parts, err)
	}
	if parts[2].PartTitle != "P3" {
		t.Fatalf("parts[2].PartTitle = %q, want P3", parts[2].PartTitle)
	}

	// Second call hits 7d TTL cache (no extra Browse call).
	if _, err := svc.EnsureVideoParts(t.Context(), source.Bilibili, bvid, false, true); err != nil {
		t.Fatal(err)
	}
	if len(browser.calls) != 1 {
		t.Fatalf("browser calls = %d, want 1 (TTL cache hit)", len(browser.calls))
	}

	// Now PlaylistManage expands all 3 parts: P1 visible/unlocked, P2 & P3 hidden/not unlocked.
	view, err = svc.PlaylistManage(pl.ID)
	if err != nil {
		t.Fatal(err)
	}
	multi := view.Entries[1]
	if !multi.PartsLoaded || len(multi.Parts) != 3 || multi.VisibleCount != 1 {
		t.Fatalf("multi entry after cache = %+v", multi)
	}
	if multi.Parts[0].Hidden || !multi.Parts[0].Unlocked {
		t.Fatalf("P1 = %+v, want visible & unlocked", multi.Parts[0])
	}
	if !multi.Parts[1].Hidden || multi.Parts[1].Unlocked || multi.Parts[1].Song.Title != "宇宙冷漠 / Off Vocal" {
		t.Fatalf("P2 = %+v, want hidden, not unlocked, canonical title", multi.Parts[1])
	}
	if !multi.Parts[2].Hidden || multi.Parts[2].Unlocked || multi.Parts[2].Song.Title != "宇宙冷漠 / P3" {
		t.Fatalf("P3 = %+v, want hidden, not unlocked, canonical title", multi.Parts[2])
	}

	// Unlock P2 via SetPlaylistSongHidden(hidden=false).
	if err := svc.SetPlaylistSongHidden(t.Context(), pl.ID, multi.Parts[1].Song, false); err != nil {
		t.Fatal(err)
	}
	visibleSongs, err := st.PlaylistSongs(pl.ID)
	if err != nil || len(visibleSongs) != 3 {
		t.Fatalf("visibleSongs after unlock P2 = %+v, %v", visibleSongs, err)
	}
	if visibleSongs[2].Title != "宇宙冷漠 / Off Vocal" || visibleSongs[2].Page != 2 {
		t.Fatalf("unlocked P2 = %+v", visibleSongs[2])
	}

	// Hide single track (non-origin).
	if err := svc.SetPlaylistSongHidden(t.Context(), pl.ID, single, true); err != nil {
		t.Fatal(err)
	}
	visibleSongs, _ = st.PlaylistSongs(pl.ID)
	if len(visibleSongs) != 2 {
		t.Fatalf("after hiding single track visible=%d, want 2", len(visibleSongs))
	}

	// SetVideoPartsMode: "all" -> P1, P2, P3 all visible.
	if err := svc.SetVideoPartsMode(t.Context(), pl.ID, "bilibili", bvid, "all"); err != nil {
		t.Fatal(err)
	}
	visibleSongs, _ = st.PlaylistSongs(pl.ID)
	if len(visibleSongs) != 3 {
		t.Fatalf("after mode=all visible=%d, want 3", len(visibleSongs))
	}

	// SetVideoPartsMode: "first_only" -> only P1 visible.
	if err := svc.SetVideoPartsMode(t.Context(), pl.ID, "bilibili", bvid, "first_only"); err != nil {
		t.Fatal(err)
	}
	visibleSongs, _ = st.PlaylistSongs(pl.ID)
	if len(visibleSongs) != 1 || visibleSongs[0].Page != 1 {
		t.Fatalf("after mode=first_only visible=%+v, want only P1", visibleSongs)
	}

	// SetVideoPartsMode: "none" -> all hidden.
	if err := svc.SetVideoPartsMode(t.Context(), pl.ID, "bilibili", bvid, "none"); err != nil {
		t.Fatal(err)
	}
	visibleSongs, _ = st.PlaylistSongs(pl.ID)
	if len(visibleSongs) != 0 {
		t.Fatalf("after mode=none visible=%d, want 0", len(visibleSongs))
	}
}

func TestPartsBackfillSerialCircuitOpenAndSelfHealOnResolve(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "backfill.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	doneCh := make(chan string, 10)
	browser := &stubBiliBrowser{
		baseFake: baseFake{
			id:   source.Bilibili,
			caps: source.CapBrowse | source.CapMultiPart,
		},
		resolveFn: func(_ context.Context, ref source.Ref, _ source.Quality) (source.Resolved, error) {
			return source.Resolved{
				Track:  source.Track{Source: source.Bilibili, ExternalID: ref.ExternalID, Page: 1, Title: "旧库歌"},
				Stream: source.Stream{URL: "https://example.com/a.m4s"},
			}, nil
		},
		pages: map[string]source.BrowsePage{
			"BV1heal00001": {
				Title: "旧库歌",
				Entries: []source.BrowseEntry{
					{Track: &source.Track{Source: source.Bilibili, ExternalID: "BV1heal00001", Page: 1, CID: 1, PartCount: 2, Title: "P1"}},
					{Track: &source.Track{Source: source.Bilibili, ExternalID: "BV1heal00001", Page: 2, CID: 2, PartCount: 2, Title: "P2"}},
				},
			},
			"BV1drop00003": {
				Title: "不应请求",
				Entries: []source.BrowseEntry{
					{Track: &source.Track{Source: source.Bilibili, ExternalID: "BV1drop00003", Page: 1, CID: 3, PartCount: 2, Title: "P1"}},
				},
			},
		},
		errByID: map[string]error{
			"BV1trip00002": netguard.ErrBackgroundCircuitOpen,
		},
		onBrowse: func(id string) {
			doneCh <- id
		},
	}

	svc := New(source.NewRegistry(browser), st, nil)
	defer svc.Close()

	// 1. Resolve on legacy bilibili song (PartCount==0) triggers background backfill & self-heals part_count.
	legacy := store.Song{Source: "bilibili", RemoteID: "BV1heal00001", Page: 1, PartCount: 0, Title: "旧库歌"}
	if _, _, err := svc.Resolve(t.Context(), legacy, source.QualityAuto); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-doneCh:
		if id != "BV1heal00001" {
			t.Fatalf("backfilled %q, want BV1heal00001", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for self-heal backfill")
	}
	// Wait briefly for SaveVideoParts commit.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if s, err := st.Song(store.SongID("bilibili", "BV1heal00001", 1)); err == nil && s.PartCount == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	healed, err := st.Song(store.SongID("bilibili", "BV1heal00001", 1))
	if err != nil || healed.PartCount != 2 {
		t.Fatalf("healed song = %+v, err=%v", healed, err)
	}

	// 2. Circuit open drops remaining queue immediately; single-part (PartCount==1) & non-bili are skipped.
	svc.SchedulePartsBackfill([]store.Song{
		{Source: "netease", RemoteID: "1", Page: 1, PartCount: 0},
		{Source: "bilibili", RemoteID: "BV1single001", Page: 1, PartCount: 1},
		{Source: "bilibili", RemoteID: "BV1trip00002", Page: 1, PartCount: 2},
		{Source: "bilibili", RemoteID: "BV1drop00003", Page: 1, PartCount: 2},
	})
	select {
	case id := <-doneCh:
		if id != "BV1trip00002" {
			t.Fatalf("got %q, want BV1trip00002", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for circuit trip")
	}
	svc.Close()

	browser.mu.Lock()
	calls := append([]string(nil), browser.calls...)
	priorities := append([]bili.Priority(nil), browser.priorities...)
	browser.mu.Unlock()

	if len(calls) != 2 || calls[0] != "BV1heal00001" || calls[1] != "BV1trip00002" {
		t.Fatalf("unexpected backfill calls = %v (BV1drop00003 should have been dropped)", calls)
	}
	for i, p := range priorities {
		if p != bili.PriorityBackground {
			t.Fatalf("call[%d] priority = %v, want PriorityBackground", i, p)
		}
	}
	if browser.maxInFlight.Load() > 1 {
		t.Fatalf("maxInFlight = %d, want 1 (strictly serial)", browser.maxInFlight.Load())
	}
}
