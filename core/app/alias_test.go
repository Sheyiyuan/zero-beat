package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/lrclib"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

func TestSaveCustomTitleInvalidatesLyricCachePreservesBindingAndBumpsRevision(t *testing.T) {
	st := openTestStore(t)
	svc := New(nil, st, nil)

	song, err := st.UpsertSong(store.Song{
		Source:   "bilibili",
		RemoteID: "BV1appalias",
		BVID:     "BV1appalias",
		Page:     1,
		Title:    "【无损搬运】晴天 (Live)",
		Artist:   "周杰伦",
		Duration: 269,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 边界：空 songID 与 nil store 返回错误。
	if err := svc.SaveCustomTitle("  ", "晴天"); err == nil {
		t.Fatal("空 songID 应返回错误")
	}
	if err := New(nil, nil, nil).SaveCustomTitle(song.ID, "晴天"); err == nil {
		t.Fatal("nil store 应返回错误")
	}
	if got := New(nil, nil, nil).CustomTitle(song.ID); got != "" {
		t.Fatalf("nil store CustomTitle 应为空，实际 %q", got)
	}

	// 预置歌词缓存 + 手动 portable 歌词绑定。
	if err := st.SaveLyricBinding(song.ID, store.LyricBinding{
		Kind:     store.BindingKindLRCLIB,
		LRCLIBID: 42,
		Title:    "晴天",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveLyricCache(store.LyricCacheEntry{
		SongID:    song.ID,
		PlainText: "旧缓存歌词",
		SyncedLRC: "[00:01.00]旧缓存歌词",
		Source:    "LRCLIB",
		Scope:     string(store.BindingAuto),
	}); err != nil {
		t.Fatal(err)
	}

	revBefore := LibraryRevision()
	if err := svc.SaveCustomTitle(song.ID, "  晴天  "); err != nil {
		t.Fatal(err)
	}
	if LibraryRevision() <= revBefore {
		t.Fatal("SaveCustomTitle 成功后应递增 LibraryRevision")
	}
	if got := svc.CustomTitle(song.ID); got != "晴天" {
		t.Fatalf("CustomTitle = %q, want %q", got, "晴天")
	}
	if _, ok, err := st.GetLyricCache(song.ID); err != nil || ok {
		t.Fatalf("更新别名后应清除 lyric_cache: ok=%v err=%v", ok, err)
	}
	if b, scope, err := st.LyricBinding(song.ID); err != nil || scope != store.BindingPortable || b.LRCLIBID != 42 {
		t.Fatalf("更新别名不应破坏用户手动歌词绑定: binding=%+v scope=%s err=%v", b, scope, err)
	}

	// 再次缓存歌词，然后清空别名，同样清缓存、递增 revision、保留绑定。
	if err := st.SaveLyricCache(store.LyricCacheEntry{
		SongID:    song.ID,
		PlainText: "新缓存歌词",
		SyncedLRC: "[00:01.00]新缓存歌词",
		Source:    "LRCLIB",
		Scope:     string(store.BindingAuto),
	}); err != nil {
		t.Fatal(err)
	}
	revBeforeClear := LibraryRevision()
	if err := svc.SaveCustomTitle(song.ID, "   "); err != nil {
		t.Fatal(err)
	}
	if LibraryRevision() <= revBeforeClear {
		t.Fatal("清除别名后应递增 LibraryRevision")
	}
	if got := svc.CustomTitle(song.ID); got != "" {
		t.Fatalf("清除后 CustomTitle 应为空，实际 %q", got)
	}
	if _, ok, err := st.GetLyricCache(song.ID); err != nil || ok {
		t.Fatalf("清除别名后应清除 lyric_cache: ok=%v err=%v", ok, err)
	}
	if b, scope, err := st.LyricBinding(song.ID); err != nil || scope != store.BindingPortable || b.LRCLIBID != 42 {
		t.Fatalf("清除别名不应破坏用户手动歌词绑定: binding=%+v scope=%s err=%v", b, scope, err)
	}
}

func TestLyricsLRCLIBFallbackAndCandidateSearchPreferCustomTitle(t *testing.T) {
	st := openTestStore(t)
	fake := &lyricFake{
		baseFake: &baseFake{id: "bilibili", caps: 0, logged: false},
		byRef:    map[string][]lyrics.Line{},
	}
	song := store.NormalizeSong(store.Song{
		Source:   "bilibili",
		RemoteID: "BV1lrcalias",
		BVID:     "BV1lrcalias",
		Page:     1,
		Title:    "【自制MV】超级难懂的B站标题_2025最终版",
		Artist:   "周杰伦",
		Duration: 269,
	})
	if _, err := st.UpsertSong(song); err != nil {
		t.Fatal(err)
	}
	if err := st.SetCustomTitle(song.ID, "晴天"); err != nil {
		t.Fatal(err)
	}

	var (
		mu         sync.Mutex
		trackNames []string
		freeQuery  []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if tn := r.URL.Query().Get("track_name"); tn != "" {
			trackNames = append(trackNames, tn)
		}
		if q := r.URL.Query().Get("q"); q != "" {
			freeQuery = append(freeQuery, q)
		}
		mu.Unlock()
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"id": 101, "trackName": "其他无关歌曲", "artistName": "其他歌手", "duration": 269,
				"syncedLyrics": "[00:01.00]无关歌词",
			},
			{
				"id": 102, "trackName": "晴天", "artistName": "周杰伦", "duration": 269,
				"syncedLyrics": "[00:01.00]故事的小黄花",
			},
		})
	}))
	defer srv.Close()

	svc := New(source.NewRegistry(fake), st, lrclib.NewWithBaseURL(srv.URL))

	// 即使传入的 song 结构体未预填 CustomTitle，也应查 store 兜底并优先用别名查 LRCLIB。
	songWithoutField := song
	songWithoutField.CustomTitle = ""
	res := svc.Lyrics(context.Background(), songWithoutField)
	if res.Source != "LRCLIB" || len(res.Lines) != 1 || res.Lines[0].Text != "故事的小黄花" {
		t.Fatalf("应优先用别名从 LRCLIB 查词: %+v", res)
	}

	mu.Lock()
	if len(trackNames) == 0 || trackNames[0] != "晴天" {
		t.Fatalf("LRCLIB Lookup 应使用别名查询，实际 trackNames=%v", trackNames)
	}
	mu.Unlock()

	// SearchLyricCandidates 未传 query 时默认使用别名，且 closeness 按别名排序让「晴天」排第一。
	cands, err := svc.SearchLyricCandidates(context.Background(), songWithoutField, "", "lrclib")
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 2 || cands[0].LRCLIBID != 102 {
		t.Fatalf("候选排序应优先命中别名「晴天」: %+v", cands)
	}
	mu.Lock()
	if len(freeQuery) == 0 || freeQuery[0] != "晴天" {
		t.Fatalf("SearchLyricCandidates 默认 query 应使用别名，实际 freeQuery=%v", freeQuery)
	}
	mu.Unlock()

	// closeness 直接调用也优先使用 CustomTitle。
	directSong := store.Song{Title: "怪异原标题", CustomTitle: "晴天", Artist: "周杰伦", Duration: 269}
	scoreAlias := closeness(directSong, LyricCandidate{Title: "晴天", Artist: "周杰伦", Duration: 269})
	scoreOrig := closeness(directSong, LyricCandidate{Title: "怪异原标题", Artist: "周杰伦", Duration: 269})
	if scoreAlias <= scoreOrig {
		t.Fatalf("closeness 应给别名匹配更高分: alias=%d orig=%d", scoreAlias, scoreOrig)
	}

	// 清除别名后，autoLyrics 回落使用原始 Title。
	if err := svc.SaveCustomTitle(song.ID, ""); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	trackNames = nil
	mu.Unlock()
	_ = svc.Lyrics(context.Background(), songWithoutField)
	mu.Lock()
	defer mu.Unlock()
	if len(trackNames) == 0 || trackNames[0] == "晴天" {
		t.Fatalf("清除别名后应回落原标题查词，实际 trackNames=%v", trackNames)
	}
}
