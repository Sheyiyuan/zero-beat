package store

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func boolPtr(v bool) *bool { return &v }

func TestTrackTagsCRUDAndNormalization(t *testing.T) {
	st := openTestStore(t)

	if err := st.SetTrackTags(TrackTags{SongID: "  "}); err == nil {
		t.Fatal("空 song_id 应报错")
	}
	if _, ok, err := st.GetTrackTags("netease:none:1"); err != nil || ok {
		t.Fatalf("不存在的标签应返回 ok=false, err=nil: ok=%v err=%v", ok, err)
	}

	// Tags 去空白、去重（大小写不敏感）、保序；Instrumental nil -> -1
	if err := st.SetTrackTags(TrackTags{
		SongID:  "netease:1:1",
		Tags:    []string{" 深夜 ", "Lo-Fi", "", "lo-fi", "孤独", "深夜"},
		Summary: "  雨夜里适合放空的慢歌  ",
		Energy:  " low ",
	}); err != nil {
		t.Fatalf("写入标签失败: %v", err)
	}
	got, ok, err := st.GetTrackTags("netease:1:1")
	if err != nil || !ok {
		t.Fatalf("读取标签失败: ok=%v err=%v", ok, err)
	}
	wantTags := []string{"深夜", "Lo-Fi", "孤独"}
	if !slices.Equal(got.Tags, wantTags) {
		t.Fatalf("标签规范化不符: got=%v want=%v", got.Tags, wantTags)
	}
	if got.Summary != "雨夜里适合放空的慢歌" || got.Energy != "low" || got.Instrumental != nil {
		t.Fatalf("字段不符: %+v", got)
	}

	// BatchSetTrackTags 测试三态 Instrumental
	if err := st.BatchSetTrackTags([]TrackTags{
		{SongID: "netease:1:1", Tags: []string{"纯音乐", "钢琴"}, Instrumental: boolPtr(true), Energy: "low"},
		{SongID: "netease:2:1", Tags: []string{"华语流行"}, Instrumental: boolPtr(false), Energy: "medium"},
	}); err != nil {
		t.Fatalf("批量写入标签失败: %v", err)
	}
	got1, ok1, err1 := st.GetTrackTags("netease:1:1")
	if err1 != nil || !ok1 || got1.Instrumental == nil || !*got1.Instrumental {
		t.Fatalf("Instrumental=true 读取不符: %+v ok=%v err=%v", got1, ok1, err1)
	}
	got2, ok2, err2 := st.GetTrackTags("netease:2:1")
	if err2 != nil || !ok2 || got2.Instrumental == nil || *got2.Instrumental {
		t.Fatalf("Instrumental=false 读取不符: %+v ok=%v err=%v", got2, ok2, err2)
	}
}

func TestListUntaggedSongsPaginationAndPlaylistScope(t *testing.T) {
	st := openTestStore(t)
	if _, err := st.EnsurePlaylist(Playlist{ID: "pl-1", Title: "歌单1", Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnsurePlaylist(Playlist{ID: "pl-2", Title: "歌单2", Kind: "local"}); err != nil {
		t.Fatal(err)
	}

	base := time.Unix(1700000000, 0)
	songs := []Song{
		{Source: "netease", RemoteID: "1", Page: 1, Title: "曲目1", AddedAt: base.Add(1 * time.Minute)},
		{Source: "netease", RemoteID: "2", Page: 1, Title: "曲目2", AddedAt: base.Add(2 * time.Minute)},
		{Source: "netease", RemoteID: "3", Page: 1, Title: "曲目3", AddedAt: base.Add(3 * time.Minute)},
		{Source: "netease", RemoteID: "4", Page: 1, Title: "曲目4", AddedAt: base.Add(4 * time.Minute)},
	}
	for i := range songs {
		s, err := st.UpsertSong(songs[i])
		if err != nil {
			t.Fatal(err)
		}
		songs[i] = s
	}
	for _, s := range songs[:3] {
		if err := st.AddSongToPlaylist("pl-1", s); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.AddSongToPlaylist("pl-2", songs[3]); err != nil {
		t.Fatal(err)
	}
	mix, err := st.CreateMixin("混合", []string{"pl-1", "pl-2"})
	if err != nil {
		t.Fatal(err)
	}

	// 给曲目2打标
	if err := st.SetTrackTags(TrackTags{SongID: songs[1].ID, Tags: []string{"已打标"}}); err != nil {
		t.Fatal(err)
	}

	// 全局未打标：应为 曲目4, 曲目3, 曲目1（added_at DESC）
	page1, total, err := st.ListUntaggedSongs("", 2, 0)
	if err != nil || total != 3 || len(page1) != 2 {
		t.Fatalf("第一页不符: total=%d len=%d err=%v", total, len(page1), err)
	}
	if page1[0].ID != songs[3].ID || page1[1].ID != songs[2].ID {
		t.Fatalf("第一页顺序不符: %+v", page1)
	}
	page2, total, err := st.ListUntaggedSongs("", 2, 2)
	if err != nil || total != 3 || len(page2) != 1 || page2[0].ID != songs[0].ID {
		t.Fatalf("第二页不符: total=%d page2=%+v err=%v", total, page2, err)
	}
	pageEmpty, total, err := st.ListUntaggedSongs("", 2, 10)
	if err != nil || total != 3 || len(pageEmpty) != 0 {
		t.Fatalf("越界分页不符: total=%d len=%d err=%v", total, len(pageEmpty), err)
	}

	// 按普通歌单限定：pl-1 内未打标为 曲目1, 曲目3
	plUntagged, plTotal, err := st.ListUntaggedSongs("pl-1", 10, 0)
	if err != nil || plTotal != 2 || len(plUntagged) != 2 {
		t.Fatalf("歌单范围未打标不符: total=%d got=%+v err=%v", plTotal, plUntagged, err)
	}

	// 按混合歌单限定：展开 pl-1 + pl-2，未打标为 3 首
	mixUntagged, mixTotal, err := st.ListUntaggedSongs(mix.ID, 2, 0)
	if err != nil || mixTotal != 3 || len(mixUntagged) != 2 {
		t.Fatalf("混合歌单未打标不符: total=%d len=%d err=%v", mixTotal, len(mixUntagged), err)
	}
}

func TestSearchTracksSemanticChineseLyricsAndSnippet(t *testing.T) {
	st := openTestStore(t)
	base := time.Unix(1700000000, 0)

	longLyrics := strings.Join([]string{
		"故事的小黄花 从出生那年就飘着 童年的荡秋千 随记忆一直晃到现在",
		"Re So So Si Do Si La So La Si Si Si Si La Si La So",
		"吹着前奏望着天空 我想起花瓣试着掉落",
		"为你翘课的那一天 花落的那一天 教室的那一间 我怎么看不见",
		"消失的下雨天 我好想再淋一遍 没想到失去的勇气我还留着",
		"好想再问一遍 你会等待还是离开 刮风这天我试过握着你手",
	}, "\n")

	s1, err := st.UpsertSong(Song{
		Source: "netease", RemoteID: "101", Page: 1,
		Title: "晴天", Artist: "周杰伦", Album: "叶惠美", AddedAt: base,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveLyricCache(LyricCacheEntry{
		SongID:    s1.ID,
		PlainText: longLyrics,
		SyncedLRC: "[00:01.000]故事的小黄花",
		Source:    "网易云",
		Scope:     string(BindingAuto),
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetTrackTags(TrackTags{
		SongID:       s1.ID,
		Tags:         []string{"青春", "怀旧", "华语流行"},
		Summary:      "关于校园回忆与雨天遗憾的吉他民谣",
		Instrumental: boolPtr(false),
		Energy:       "medium",
	}); err != nil {
		t.Fatal(err)
	}

	// 中文歌词片段多词 AND 检索（验证不因 unicode61 分词漏召回）
	hits, total, err := st.SearchTracksSemantic(SemanticSearchFilter{
		Query: "下雨天 勇气",
	})
	if err != nil || total != 1 || len(hits) != 1 {
		t.Fatalf("中文歌词片段检索失败: total=%d hits=%+v err=%v", total, hits, err)
	}
	hit := hits[0]
	if !hit.HasLyrics || !slices.Contains(hit.MatchedFields, "lyrics") {
		t.Fatalf("应标记命中 lyrics 且 HasLyrics=true: %+v", hit)
	}
	if !strings.Contains(hit.LyricSnippet, "下雨天") {
		t.Fatalf("LyricSnippet 应包含命中词「下雨天」: %q", hit.LyricSnippet)
	}
	runeLen := utf8.RuneCountInString(hit.LyricSnippet)
	if runeLen < 40 || runeLen > 125 {
		t.Fatalf("LyricSnippet 长度应在合理上下文区间，实际 %d: %q", runeLen, hit.LyricSnippet)
	}

	// 不存在的词组合应不命中（AND 语义）
	hits, total, err = st.SearchTracksSemantic(SemanticSearchFilter{
		Query: "下雨天 宇宙飞船",
	})
	if err != nil || total != 0 || len(hits) != 0 {
		t.Fatalf("AND 语义不应命中: total=%d hits=%+v err=%v", total, hits, err)
	}
}

func TestSearchTracksSemanticFiltersAndRanking(t *testing.T) {
	st := openTestStore(t)
	base := time.Unix(1700000000, 0)

	if _, err := st.EnsurePlaylist(Playlist{ID: "focus", Title: "专注", Kind: "local"}); err != nil {
		t.Fatal(err)
	}

	// sTitle: 标题精确命中「星空」
	sTitle, _ := st.UpsertSong(Song{Source: "netease", RemoteID: "1", Page: 1, Title: "星空", Artist: "五月天", AddedAt: base.Add(1 * time.Minute)})
	// sSummary: 摘要命中「星空」
	sSummary, _ := st.UpsertSong(Song{Source: "netease", RemoteID: "2", Page: 1, Title: "夜曲", Artist: "歌手B", AddedAt: base.Add(2 * time.Minute)})
	// sLyricOld: 歌词命中「星空」（较早加入）
	sLyricOld, _ := st.UpsertSong(Song{Source: "bilibili", RemoteID: "BV3", Page: 1, Title: "漫步", Artist: "歌手C", AddedAt: base.Add(3 * time.Minute)})
	// sLyricNew: 歌词命中「星空」（较晚加入，应排在 sLyricOld 前面）
	sLyricNew, _ := st.UpsertSong(Song{Source: "bilibili", RemoteID: "BV4", Page: 1, Title: "晚风", Artist: "歌手D", AddedAt: base.Add(4 * time.Minute)})
	// sInst: 纯音乐，在 focus 歌单里
	sInst, _ := st.UpsertSong(Song{Source: "local", RemoteID: "m:5", Page: 1, Title: "Rain Piano", Artist: "Solo", AddedAt: base.Add(5 * time.Minute)})

	for _, s := range []Song{sTitle, sInst} {
		// local 曲目只能进 sync_excluded 歌单，这里建一个仅本机歌单测试 PlaylistID
		_ = s
	}
	localPL, err := st.CreatePlaylistEx("仅本机精选", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddSongToPlaylist("focus", sTitle); err != nil {
		t.Fatal(err)
	}
	if err := st.AddSongToPlaylist(localPL.ID, sTitle); err != nil {
		t.Fatal(err)
	}
	if err := st.AddSongToPlaylist(localPL.ID, sInst); err != nil {
		t.Fatal(err)
	}

	if err := st.BatchSetTrackTags([]TrackTags{
		{SongID: sTitle.ID, Tags: []string{"治愈", "夜晚"}, Summary: "温暖摇滚", Instrumental: boolPtr(false), Energy: "medium"},
		{SongID: sSummary.ID, Tags: []string{"夜晚", "爵士"}, Summary: "仰望星空的温柔夜晚", Instrumental: boolPtr(false), Energy: "low"},
		{SongID: sLyricOld.ID, Tags: []string{"民谣"}, Summary: "轻松民谣", Instrumental: boolPtr(false), Energy: "low"},
		{SongID: sLyricNew.ID, Tags: []string{"民谣"}, Summary: "安静民谣", Instrumental: boolPtr(false), Energy: "low"},
		{SongID: sInst.ID, Tags: []string{"专注", "夜晚", "钢琴"}, Summary: "纯钢琴背景音", Instrumental: boolPtr(true), Energy: "low"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveLyricCache(LyricCacheEntry{SongID: sLyricOld.ID, PlainText: "我们在星空下歌唱", Scope: "auto"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveLyricCache(LyricCacheEntry{SongID: sLyricNew.ID, PlainText: "抬头看见漫天星空", Scope: "auto"}); err != nil {
		t.Fatal(err)
	}

	// 1. 排序验证：标题精确命中 > 摘要命中 > 歌词命中（同分按 added_at DESC）
	hits, total, err := st.SearchTracksSemantic(SemanticSearchFilter{Query: "星空"})
	if err != nil || total != 4 || len(hits) != 4 {
		t.Fatalf("排序检索数量不符: total=%d len=%d err=%v", total, len(hits), err)
	}
	gotOrder := []string{hits[0].Song.ID, hits[1].Song.ID, hits[2].Song.ID, hits[3].Song.ID}
	wantOrder := []string{sTitle.ID, sSummary.ID, sLyricNew.ID, sLyricOld.ID}
	if !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("相关度排序不符: got=%v want=%v", gotOrder, wantOrder)
	}

	// 2. 多标签 AND 过滤
	hits, total, err = st.SearchTracksSemantic(SemanticSearchFilter{
		Tags:        []string{"夜晚", "钢琴"},
		MatchAnyTag: false,
	})
	if err != nil || total != 1 || len(hits) != 1 || hits[0].Song.ID != sInst.ID {
		t.Fatalf("多标签 AND 过滤不符: total=%d hits=%+v err=%v", total, hits, err)
	}

	// 3. 多标签 OR 过滤
	hits, total, err = st.SearchTracksSemantic(SemanticSearchFilter{
		Tags:        []string{"治愈", "钢琴"},
		MatchAnyTag: true,
	})
	if err != nil || total != 2 || len(hits) != 2 {
		t.Fatalf("多标签 OR 过滤不符: total=%d hits=%+v err=%v", total, hits, err)
	}

	// 4. Instrumental 纯音乐过滤
	hits, total, err = st.SearchTracksSemantic(SemanticSearchFilter{
		Instrumental: boolPtr(true),
	})
	if err != nil || total != 1 || len(hits) != 1 || hits[0].Song.ID != sInst.ID {
		t.Fatalf("纯音乐过滤不符: total=%d hits=%+v err=%v", total, hits, err)
	}

	// 5. HasLyrics + Source + Energy 组合过滤
	hits, total, err = st.SearchTracksSemantic(SemanticSearchFilter{
		HasLyrics: boolPtr(true),
		Source:    "bilibili",
		Energy:    "low",
	})
	if err != nil || total != 2 || len(hits) != 2 {
		t.Fatalf("HasLyrics+Source+Energy 过滤不符: total=%d hits=%+v err=%v", total, hits, err)
	}

	// 6. PlaylistID 限定
	hits, total, err = st.SearchTracksSemantic(SemanticSearchFilter{
		PlaylistID: localPL.ID,
		Tags:       []string{"夜晚"},
	})
	if err != nil || total != 2 || len(hits) != 2 {
		t.Fatalf("PlaylistID 过滤不符: total=%d hits=%+v err=%v", total, hits, err)
	}

	// 7. 分页
	page, total, err := st.SearchTracksSemantic(SemanticSearchFilter{
		Query:  "星空",
		Limit:  2,
		Offset: 1,
	})
	if err != nil || total != 4 || len(page) != 2 || page[0].Song.ID != sSummary.ID || page[1].Song.ID != sLyricNew.ID {
		t.Fatalf("分页不符: total=%d page=%+v err=%v", total, page, err)
	}
}

func TestListSyncTrackTagsAndBatchGet(t *testing.T) {
	st := openTestStore(t)

	sNetease, err := st.UpsertSong(Song{Source: "netease", RemoteID: "2001", Page: 1, Title: "云村曲"})
	if err != nil {
		t.Fatal(err)
	}
	sBili, err := st.UpsertSong(Song{Source: "bilibili", RemoteID: "BV1tag001", Page: 1, Title: "B站曲"})
	if err != nil {
		t.Fatal(err)
	}
	sLocal, err := st.UpsertSong(Song{Source: "local", RemoteID: "hash:abc", Page: 1, Title: "本机曲"})
	if err != nil {
		t.Fatal(err)
	}

	ts := time.Unix(1700001234, 0)
	if err := st.BatchSetTrackTags([]TrackTags{
		{SongID: sNetease.ID, Tags: []string{"深夜", "民谣"}, Summary: "摘要A", Instrumental: boolPtr(false), Energy: "low", UpdatedAt: ts},
		{SongID: sBili.ID, Tags: []string{"专注", "钢琴"}, Summary: "摘要B", Instrumental: boolPtr(true), Energy: "medium", UpdatedAt: ts},
		{SongID: sLocal.ID, Tags: []string{"仅本地"}, Summary: "不应同步", Instrumental: boolPtr(true), Energy: "low", UpdatedAt: ts},
		{SongID: "local:orphan:1", Tags: []string{"孤儿本地"}, Summary: "不应同步", UpdatedAt: ts},
	}); err != nil {
		t.Fatal(err)
	}

	synced, err := st.ListSyncTrackTags()
	if err != nil {
		t.Fatalf("ListSyncTrackTags: %v", err)
	}
	if len(synced) != 2 {
		t.Fatalf("expected 2 synced track tags, got %d: %+v", len(synced), synced)
	}
	// Ordered by song_id ASC: bilibili:... < netease:...
	if synced[0].SongID != sBili.ID || synced[1].SongID != sNetease.ID {
		t.Fatalf("unexpected order: %+v", synced)
	}

	batch, err := st.GetTrackTagsBatch([]string{"", sNetease.ID, sNetease.ID, sLocal.ID, "netease:missing:1"})
	if err != nil {
		t.Fatalf("GetTrackTagsBatch: %v", err)
	}
	if len(batch) != 2 {
		t.Fatalf("expected 2 batch entries, got %d: %+v", len(batch), batch)
	}
	if got := batch[sNetease.ID]; got.Summary != "摘要A" || got.UpdatedAt.Unix() != ts.Unix() {
		t.Fatalf("unexpected netease batch entry: %+v", got)
	}
	if got := batch[sLocal.ID]; got.Summary != "不应同步" {
		t.Fatalf("unexpected local batch entry: %+v", got)
	}

	emptyBatch, err := st.GetTrackTagsBatch(nil)
	if err != nil || len(emptyBatch) != 0 {
		t.Fatalf("empty batch failed: %+v err=%v", emptyBatch, err)
	}
}

func TestListTagFacetsGlobalAndPlaylistScope(t *testing.T) {
	st := openTestStore(t)

	// Empty library returns initialized slices and zero counts.
	emptyFacets, err := st.ListTagFacets("", 10)
	if err != nil {
		t.Fatalf("ListTagFacets(empty): %v", err)
	}
	if emptyFacets.Tags == nil || emptyFacets.Energies == nil || emptyFacets.TotalCount != 0 || emptyFacets.TaggedCount != 0 {
		t.Fatalf("unexpected empty facets: %+v", emptyFacets)
	}

	s1, _ := st.UpsertSong(Song{Source: "netease", RemoteID: "1", Page: 1, Title: "曲1"})
	s2, _ := st.UpsertSong(Song{Source: "netease", RemoteID: "2", Page: 1, Title: "曲2"})
	s3, _ := st.UpsertSong(Song{Source: "netease", RemoteID: "3", Page: 1, Title: "曲3"})
	s4, _ := st.UpsertSong(Song{Source: "netease", RemoteID: "4", Page: 1, Title: "曲4-未打标"})

	pl1, err := st.CreatePlaylist("歌单1")
	if err != nil {
		t.Fatal(err)
	}
	pl2, err := st.CreatePlaylist("歌单2")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []Song{s1, s2, s4} {
		if err := st.AddSongToPlaylist(pl1.ID, s); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.AddSongToPlaylist(pl2.ID, s3); err != nil {
		t.Fatal(err)
	}
	mix, err := st.CreateMixin("混合", []string{pl1.ID, pl2.ID})
	if err != nil {
		t.Fatal(err)
	}
	// Hide s2 in pl1 to verify playlist scope excludes hidden songs just like SearchTracksSemantic.
	if err := st.HidePlaylistSong(pl1.ID, s2.ID); err != nil {
		t.Fatal(err)
	}

	if err := st.BatchSetTrackTags([]TrackTags{
		{SongID: s1.ID, Tags: []string{"深夜", "Lo-Fi", "民谣"}, Instrumental: boolPtr(false), Energy: "low"},
		{SongID: s2.ID, Tags: []string{"深夜", "lo-fi", "钢琴"}, Instrumental: boolPtr(true), Energy: "Low"},
		{SongID: s3.ID, Tags: []string{"Lo-Fi", "摇滚"}, Instrumental: nil, Energy: "high"},
	}); err != nil {
		t.Fatal(err)
	}

	// Global scope: all 4 songs in songs table, 3 tagged, 1 instrumental, 1 vocal.
	global, err := st.ListTagFacets("", 0)
	if err != nil {
		t.Fatalf("ListTagFacets(global): %v", err)
	}
	if global.TotalCount != 4 || global.TaggedCount != 3 || global.InstrumentalCount != 1 || global.VocalCount != 1 {
		t.Fatalf("unexpected global counts: %+v", global)
	}
	// "Lo-Fi" appears 3 times (2 "Lo-Fi", 1 "lo-fi" -> canonical "Lo-Fi"); "深夜" 2 times; ties sorted by tag ASC.
	if len(global.Tags) != 5 || global.Tags[0].Tag != "Lo-Fi" || global.Tags[0].Count != 3 ||
		global.Tags[1].Tag != "深夜" || global.Tags[1].Count != 2 {
		t.Fatalf("unexpected global tag facets: %+v", global.Tags)
	}
	if len(global.Energies) != 2 || global.Energies[0] != (EnergyFacet{Energy: "low", Count: 2}) ||
		global.Energies[1] != (EnergyFacet{Energy: "high", Count: 1}) {
		t.Fatalf("unexpected global energies: %+v", global.Energies)
	}

	// Limit caps Tags slice only.
	limited, err := st.ListTagFacets("", 2)
	if err != nil || len(limited.Tags) != 2 || limited.TaggedCount != 3 {
		t.Fatalf("unexpected limited facets: %+v err=%v", limited, err)
	}

	// Playlist scope (pl1): s2 is hidden -> only s1 (tagged) and s4 (untagged).
	plFacets, err := st.ListTagFacets(pl1.ID, 10)
	if err != nil {
		t.Fatalf("ListTagFacets(pl1): %v", err)
	}
	if plFacets.TotalCount != 2 || plFacets.TaggedCount != 1 || plFacets.VocalCount != 1 || plFacets.InstrumentalCount != 0 {
		t.Fatalf("unexpected pl1 facets: %+v", plFacets)
	}

	// Mixin scope: pl1 (s1, s4) + pl2 (s3) -> 3 visible songs, 2 tagged.
	mixFacets, err := st.ListTagFacets(mix.ID, 10)
	if err != nil {
		t.Fatalf("ListTagFacets(mixin): %v", err)
	}
	if mixFacets.TotalCount != 3 || mixFacets.TaggedCount != 2 {
		t.Fatalf("unexpected mixin facets: %+v", mixFacets)
	}

	// Missing playlist returns ErrNotFound.
	if _, err := st.ListTagFacets("local-does-not-exist", 10); err == nil {
		t.Fatal("expected error for missing playlist")
	}
}
