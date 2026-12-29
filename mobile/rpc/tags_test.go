package rpc

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

func mobileBoolPtr(v bool) *bool { return &v }

func TestMobileRPCTagsAndSemanticSearch(t *testing.T) {
	sess, err := session.Open(t.Context(), session.OpenOptions{
		DataDir: t.TempDir(),
		Client:  "mobile",
		Sources: source.NewRegistry(&manageTestSource{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	st := sess.Store()
	s1 := store.NormalizeSong(store.Song{
		Source:    "bilibili",
		RemoteID:  "BV1mobtag01",
		BVID:      "BV1mobtag01",
		Page:      1,
		PartCount: 2,
		CID:       202,
		Title:     "深夜雨声",
		Artist:    "雨夜乐队",
		Album:     "城市夜话",
		Duration:  240,
	})
	s2 := store.NormalizeSong(store.Song{
		Source:   "netease",
		RemoteID: "8801",
		Page:     1,
		Title:    "晨光钢琴",
		Artist:   "白噪音",
		Album:    "专注集",
		Duration: 180,
	})
	s3 := store.NormalizeSong(store.Song{
		Source:   "netease",
		RemoteID: "8802",
		Page:     1,
		Title:    "未打标",
		Artist:   "独立人",
		Duration: 150,
	})
	for _, song := range []store.Song{s1, s2, s3} {
		if _, err := st.UpsertSong(song); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetCustomTitle(s1.ID, "雨声别名"); err != nil {
		t.Fatal(err)
	}
	pl, err := st.CreatePlaylist("夜间筛选")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddSongToPlaylist(pl.ID, s1); err != nil {
		t.Fatal(err)
	}
	if err := st.AddSongToPlaylist(pl.ID, s3); err != nil {
		t.Fatal(err)
	}

	ts := time.Unix(1700000123, 0)
	if err := sess.Features().BatchSetTrackTags(t.Context(), []store.TrackTags{
		{
			SongID:       s1.ID,
			Tags:         []string{"深夜", "民谣"},
			Summary:      "雨夜散步听的温柔歌曲",
			Instrumental: mobileBoolPtr(false),
			Energy:       "low",
			UpdatedAt:    ts,
		},
		{
			SongID:       s2.ID,
			Tags:         []string{"深夜", "钢琴", "专注"},
			Summary:      "专注学习的纯钢琴曲",
			Instrumental: mobileBoolPtr(true),
			Energy:       "medium",
			UpdatedAt:    ts,
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveLyricCache(store.LyricCacheEntry{
		SongID:    s1.ID,
		PlainText: "细雨打湿了窗前的霓虹",
		Source:    "bilibili",
		Scope:     string(store.BindingAuto),
	}); err != nil {
		t.Fatal(err)
	}

	c := &clientConn{srv: &Server{sess: sess}}
	call := func(method string, params any) []byte {
		t.Helper()
		raw, _ := json.Marshal(params)
		res, err := c.dispatch(t.Context(), method, raw)
		if err != nil {
			t.Fatalf("%s failed: %v", method, err)
		}
		out, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 1. library.tags.list (global & playlist scoped)
	globalBytes := call(MethodTagsList, map[string]any{"limit": 10})
	var facets wireTagFacetsResult
	if err := json.Unmarshal(globalBytes, &facets); err != nil {
		t.Fatal(err)
	}
	if facets.TotalCount != 3 || facets.TaggedCount != 2 || facets.InstrumentalCount != 1 || facets.VocalCount != 1 {
		t.Fatalf("unexpected global facets: %+v", facets)
	}
	if len(facets.Tags) != 4 || facets.Tags[0].Tag != "深夜" || facets.Tags[0].Count != 2 {
		t.Fatalf("unexpected global tag counts: %+v", facets.Tags)
	}

	plBytes := call(MethodTagsList, map[string]any{"playlist_id": pl.ID, "limit": 1})
	if err := json.Unmarshal(plBytes, &facets); err != nil {
		t.Fatal(err)
	}
	if facets.TotalCount != 2 || facets.TaggedCount != 1 || facets.VocalCount != 1 || facets.InstrumentalCount != 0 || len(facets.Tags) != 1 {
		t.Fatalf("unexpected playlist facets: %+v", facets)
	}

	// 2. library.tags.get (tagged, untagged, omitted song_id without playing, omitted song_id with playing)
	tagBytes := call(MethodTagsGet, map[string]any{"song_id": s1.ID})
	var info wireTrackTagsInfo
	if err := json.Unmarshal(tagBytes, &info); err != nil {
		t.Fatal(err)
	}
	if !info.Found || info.SongID != s1.ID || info.Energy != "low" || info.Instrumental == nil || *info.Instrumental != false ||
		!slices.Equal(info.Tags, []string{"深夜", "民谣"}) || info.UpdatedAt == "" {
		t.Fatalf("unexpected tags.get for s1: %+v", info)
	}

	untaggedBytes := call(MethodTagsGet, map[string]any{"song_id": s3.ID})
	if err := json.Unmarshal(untaggedBytes, &info); err != nil {
		t.Fatal(err)
	}
	if info.Found || info.SongID != s3.ID || len(info.Tags) != 0 {
		t.Fatalf("expected found=false for s3: %+v", info)
	}

	if _, err := c.dispatch(t.Context(), MethodTagsGet, []byte(`{}`)); err == nil {
		t.Fatal("expected error when song_id omitted and nothing is playing")
	}

	// Play s1 so omitted song_id resolves current playing song.
	call(MethodPlay, map[string]any{"song_id": s1.ID})
	curTagBytes := call(MethodTagsGet, map[string]any{})
	if err := json.Unmarshal(curTagBytes, &info); err != nil {
		t.Fatal(err)
	}
	if !info.Found || info.SongID != s1.ID {
		t.Fatalf("expected current playing song tags for s1, got %+v", info)
	}

	// 3. search.semantic projects wire.Song cleanly and respects filters
	semBytes := call(MethodSearchSemantic, map[string]any{
		"query":      "窗前的霓虹",
		"tags":       []string{"深夜"},
		"energy":     "low",
		"has_lyrics": true,
		"limit":      10,
		"offset":     0,
	})
	var sem wireSemanticSearchResult
	if err := json.Unmarshal(semBytes, &sem); err != nil {
		t.Fatal(err)
	}
	if sem.Total != 1 || len(sem.Items) != 1 || sem.Limit != 10 {
		t.Fatalf("unexpected semantic search result: %+v", sem)
	}
	hit := sem.Items[0]
	if hit.Song.ID != s1.ID || hit.Song.CustomTitle != "雨声别名" || hit.Song.CID != "202" || hit.Song.DurationMS != 240000 || hit.Song.PartCount != 2 {
		t.Fatalf("unexpected wire.Song projection in semantic hit: %+v", hit.Song)
	}
	if !hit.HasLyrics || !slices.Contains(hit.MatchedFields, "lyrics") || !strings.Contains(hit.LyricSnippet, "霓虹") {
		t.Fatalf("unexpected semantic hit match metadata: %+v", hit)
	}

	// Instrumental filter matches s2.
	instBytes := call(MethodSearchSemantic, map[string]any{
		"instrumental": true,
	})
	if err := json.Unmarshal(instBytes, &sem); err != nil {
		t.Fatal(err)
	}
	if sem.Total != 1 || len(sem.Items) != 1 || sem.Items[0].Song.ID != s2.ID {
		t.Fatalf("expected s2 for instrumental=true, got %+v", sem)
	}

	// Invalid negative limit/offset rejected.
	if _, err := c.dispatch(t.Context(), MethodTagsList, []byte(`{"limit":-1}`)); err == nil {
		t.Fatal("expected error for negative limit in library.tags.list")
	}
	if _, err := c.dispatch(t.Context(), MethodSearchSemantic, []byte(`{"offset":-1}`)); err == nil {
		t.Fatal("expected error for negative offset in search.semantic")
	}
}
