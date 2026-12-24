package store

import (
	"fmt"
	"slices"
	"testing"
)

func TestCustomTitleCRUDAndDisplayTitle(t *testing.T) {
	st := openTestStore(t)

	song, err := st.UpsertSong(Song{
		Source:   "bilibili",
		RemoteID: "BV1alias001",
		BVID:     "BV1alias001",
		Page:     1,
		Title:    "【Hi-Res】夜曲 - 周杰伦 (4K修复版)",
		Artist:   "音乐搬运UP",
		Album:    "十一月的萧邦",
		Duration: 226,
	})
	if err != nil {
		t.Fatal(err)
	}
	if song.CustomTitle != "" || song.DisplayTitle() != song.Title {
		t.Fatalf("未设置别名时 DisplayTitle 应返回原始标题: %+v", song)
	}

	// 边界值：空 songID 拒绝写入，读取返回空串。
	if err := st.SetCustomTitle("", "夜曲"); err == nil {
		t.Fatal("空 songID 应返回错误")
	}
	if err := st.SetCustomTitle("   ", "夜曲"); err == nil {
		t.Fatal("空白 songID 应返回错误")
	}
	if got := st.CustomTitle("   "); got != "" {
		t.Fatalf("空白 songID 读取应为空，实际 %q", got)
	}

	// 设置别名自动去除首尾空白。
	if err := st.SetCustomTitle(song.ID, "  夜曲  "); err != nil {
		t.Fatal(err)
	}
	if got := st.CustomTitle(song.ID); got != "夜曲" {
		t.Fatalf("CustomTitle = %q, want %q", got, "夜曲")
	}
	loaded, err := st.Song(song.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Title != "【Hi-Res】夜曲 - 周杰伦 (4K修复版)" {
		t.Fatalf("原始 Title 不应被改写: %q", loaded.Title)
	}
	if loaded.CustomTitle != "夜曲" || loaded.DisplayTitle() != "夜曲" {
		t.Fatalf("Song 未填充别名: %+v", loaded)
	}

	// 更新别名。
	if err := st.SetCustomTitle(song.ID, "Nocturne"); err != nil {
		t.Fatal(err)
	}
	if got := st.CustomTitle(song.ID); got != "Nocturne" {
		t.Fatalf("更新后 CustomTitle = %q, want %q", got, "Nocturne")
	}

	// DisplayTitle 对纯空白别名回落到 Title。
	ws := Song{Title: "原始标题", CustomTitle: "   \t  "}
	if ws.DisplayTitle() != "原始标题" {
		t.Fatalf("纯空白别名应回落原始标题，实际 %q", ws.DisplayTitle())
	}

	// 空串或纯空白清除别名并删除 settings 行。
	if err := st.SetCustomTitle(song.ID, "   "); err != nil {
		t.Fatal(err)
	}
	if got := st.CustomTitle(song.ID); got != "" {
		t.Fatalf("清除后 CustomTitle 应为空，实际 %q", got)
	}
	if got := st.Setting("custom_title:"+song.ID, "MISSING"); got != "MISSING" {
		t.Fatalf("清除别名应删除 settings 行，实际残留 %q", got)
	}
}

func TestCustomTitlesBatchRead(t *testing.T) {
	st := openTestStore(t)

	// 超过单批 500 限制，验证分批查询与去重。
	ids := make([]string, 0, 560)
	for i := 0; i < 550; i++ {
		id := fmt.Sprintf("netease:%d:1", i+1)
		ids = append(ids, id)
		if i%2 == 0 {
			if err := st.SetCustomTitle(id, fmt.Sprintf("别名-%d", i+1)); err != nil {
				t.Fatal(err)
			}
		}
	}
	ids = append(ids, "", "  ", "netease:1:1", "netease:549:1")

	got, err := st.CustomTitles(ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 275 {
		t.Fatalf("批量读取数量不符: got %d, want 275", len(got))
	}
	if got["netease:1:1"] != "别名-1" || got["netease:549:1"] != "别名-549" {
		t.Fatalf("批量读取值不符: %+v", got)
	}
	if _, ok := got["netease:2:1"]; ok {
		t.Fatal("未设置别名的曲目不应出现在结果中")
	}
}

func TestCustomTitleSurvivesUpsertAndReplacePlaylistSongs(t *testing.T) {
	st := openTestStore(t)

	pl, err := st.EnsurePlaylist(Playlist{
		ID:       "bili-fav-1",
		Source:   "bilibili",
		Title:    "B站收藏",
		Kind:     PlaylistKindRemote,
		RemoteID: "1",
	})
	if err != nil {
		t.Fatal(err)
	}
	orig := Song{
		Source:   "bilibili",
		RemoteID: "BV1keepalias",
		BVID:     "BV1keepalias",
		Page:     1,
		Title:    "平台原标题 v1",
		Artist:   "UP主",
	}
	stored, err := st.UpsertSong(orig)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetCustomTitle(stored.ID, "用户自定义名"); err != nil {
		t.Fatal(err)
	}

	// UpsertSong 刷新平台元数据后，原始 Title 更新，用户别名不变。
	updated, err := st.UpsertSong(Song{
		Source:   "bilibili",
		RemoteID: "BV1keepalias",
		BVID:     "BV1keepalias",
		Page:     1,
		Title:    "平台原标题 v2",
		Artist:   "UP主",
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "平台原标题 v2" || updated.CustomTitle != "用户自定义名" || updated.DisplayTitle() != "用户自定义名" {
		t.Fatalf("UpsertSong 不应覆盖用户别名: %+v", updated)
	}

	// ReplacePlaylistSongs（远端歌单刷新）同样不覆盖用户别名。
	if err := st.ReplacePlaylistSongs(pl.ID, []Song{{
		Source:   "bilibili",
		RemoteID: "BV1keepalias",
		BVID:     "BV1keepalias",
		Page:     1,
		Title:    "平台原标题 v3",
		Artist:   "UP主",
	}}); err != nil {
		t.Fatal(err)
	}
	songs, err := st.PlaylistSongs(pl.ID)
	if err != nil || len(songs) != 1 {
		t.Fatalf("PlaylistSongs: %+v %v", songs, err)
	}
	if songs[0].Title != "平台原标题 v3" || songs[0].CustomTitle != "用户自定义名" {
		t.Fatalf("ReplacePlaylistSongs 覆盖了用户别名: %+v", songs[0])
	}
}

func TestCustomTitlePopulatedAcrossQueriesAndSearch(t *testing.T) {
	st := openTestStore(t)

	localPl, err := st.CreatePlaylist("本地歌单")
	if err != nil {
		t.Fatal(err)
	}
	s1 := Song{Source: "bilibili", RemoteID: "BV1q1", BVID: "BV1q1", Page: 1, Title: "【搬运】BV原始怪标题", Artist: "甲", Album: "专辑A", Duration: 200}
	s2 := Song{Source: "netease", RemoteID: "200", Page: 1, Title: "普通歌曲", Artist: "乙", Album: "专辑B", Duration: 180}
	if err := st.AddSongToPlaylist(localPl.ID, s1); err != nil {
		t.Fatal(err)
	}
	if err := st.AddSongToPlaylist(localPl.ID, s2); err != nil {
		t.Fatal(err)
	}
	s1ID := SongID("bilibili", "BV1q1", 1)
	s2ID := SongID("netease", "200", 1)

	if err := st.SetCustomTitle(s1ID, "星晴 Acoustic"); err != nil {
		t.Fatal(err)
	}

	mixPl, err := st.CreateMixin("混合歌单", []string{localPl.ID})
	if err != nil {
		t.Fatal(err)
	}

	// PlaylistSongs (local + mixin) & PlaylistSongsPage
	for _, pid := range []string{localPl.ID, mixPl.ID} {
		list, err := st.PlaylistSongs(pid)
		if err != nil || len(list) != 2 || list[0].CustomTitle != "星晴 Acoustic" || list[1].CustomTitle != "" {
			t.Fatalf("PlaylistSongs(%s) 别名填充失败: %+v %v", pid, list, err)
		}
	}
	page, err := st.PlaylistSongsPage(localPl.ID, 0, 1)
	if err != nil || len(page) != 1 || page[0].CustomTitle != "星晴 Acoustic" {
		t.Fatalf("PlaylistSongsPage 别名填充失败: %+v %v", page, err)
	}

	// SongsByIDs & LoadQueue 恢复路径
	if err := st.SaveQueue(QueueState{IDs: []string{s1ID, s2ID}, Index: 0, Position: 500}); err != nil {
		t.Fatal(err)
	}
	qState, err := st.LoadQueue()
	if err != nil {
		t.Fatal(err)
	}
	qSongs, err := st.SongsByIDs(qState.IDs)
	if err != nil || len(qSongs) != 2 || qSongs[0].CustomTitle != "星晴 Acoustic" {
		t.Fatalf("队列曲目别名填充失败: %+v %v", qSongs, err)
	}

	// SampleSongs (全库 / 普通歌单 / mixin 歌单)
	for _, pid := range []string{"", localPl.ID, mixPl.ID} {
		sampled, total, err := st.SampleSongs(pid, 10)
		if err != nil || total != 2 {
			t.Fatalf("SampleSongs(%q): total=%d err=%v", pid, total, err)
		}
		found := false
		for _, s := range sampled {
			if s.ID == s1ID && s.CustomTitle == "星晴 Acoustic" {
				found = true
			}
		}
		if !found {
			t.Fatalf("SampleSongs(%q) 缺失别名: %+v", pid, sampled)
		}
	}

	// ListUntaggedSongs (全库 & 歌单范围)
	for _, pid := range []string{"", localPl.ID} {
		untagged, total, err := st.ListUntaggedSongs(pid, 10, 0)
		if err != nil || total != 2 {
			t.Fatalf("ListUntaggedSongs(%q): total=%d err=%v", pid, total, err)
		}
		found := false
		for _, s := range untagged {
			if s.ID == s1ID && s.CustomTitle == "星晴 Acoustic" {
				found = true
			}
		}
		if !found {
			t.Fatalf("ListUntaggedSongs(%q) 缺失别名: %+v", pid, untagged)
		}
	}

	// SearchSongs 同时命中 custom_title（大小写不敏感）与原始 title
	gotAlias, err := st.SearchSongs("acoustic", 10)
	if err != nil || len(gotAlias) != 1 || gotAlias[0].ID != s1ID || gotAlias[0].CustomTitle != "星晴 Acoustic" {
		t.Fatalf("SearchSongs 未命中 custom_title: %+v %v", gotAlias, err)
	}
	gotOrig, err := st.SearchSongs("原始怪标题", 10)
	if err != nil || len(gotOrig) != 1 || gotOrig[0].ID != s1ID || gotOrig[0].CustomTitle != "星晴 Acoustic" {
		t.Fatalf("SearchSongs 未命中原始 title: %+v %v", gotOrig, err)
	}

	// SearchTracksSemantic 同时命中 custom_title 并返回 title 字段命中及填充 CustomTitle
	hits, total, err := st.SearchTracksSemantic(SemanticSearchFilter{Query: "星晴 acoustic"})
	if err != nil || total != 1 || len(hits) != 1 {
		t.Fatalf("SearchTracksSemantic 未命中 custom_title: total=%d hits=%+v err=%v", total, hits, err)
	}
	if hits[0].Song.ID != s1ID || hits[0].Song.CustomTitle != "星晴 Acoustic" || !slices.Contains(hits[0].MatchedFields, "title") {
		t.Fatalf("SearchTracksSemantic 命中结果不符: %+v", hits[0])
	}

	// LocalSongByMetaKey & LocalSongs
	localSong, err := st.UpsertSong(Song{
		Source:   "local",
		RemoteID: "meta-key-1",
		Page:     1,
		Title:    "01_track_raw.flac",
		Artist:   "本地歌手",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetCustomTitle(localSong.ID, "本地曲目别名"); err != nil {
		t.Fatal(err)
	}
	byKey, err := st.LocalSongByMetaKey("meta-key-1")
	if err != nil || byKey.CustomTitle != "本地曲目别名" {
		t.Fatalf("LocalSongByMetaKey 缺失别名: %+v %v", byKey, err)
	}
	locals, err := st.LocalSongs(10)
	if err != nil || len(locals) != 1 || locals[0].CustomTitle != "本地曲目别名" {
		t.Fatalf("LocalSongs 缺失别名: %+v %v", locals, err)
	}
}

func TestSongAnnotationCustomTitle(t *testing.T) {
	st := openTestStore(t)

	songID := "bilibili:BV1ann1:1"
	if _, err := st.UpsertSong(Song{Source: "bilibili", RemoteID: "BV1ann1", BVID: "BV1ann1", Page: 1, Title: "原名"}); err != nil {
		t.Fatal(err)
	}
	localSong, err := st.UpsertSong(Song{Source: "local", RemoteID: "loc1", Page: 1, Title: "本地原名"})
	if err != nil {
		t.Fatal(err)
	}

	// 仅包含 CustomTitle 的注释应判定 Active。
	ann := SongAnnotation{SongID: songID, CustomTitle: "  晴天  "}
	if !ann.Active() {
		t.Fatal("包含 CustomTitle 的注释应为 Active")
	}
	if (SongAnnotation{SongID: songID, CustomTitle: "   "}).Active() {
		t.Fatal("纯空白 CustomTitle 的注释不应为 Active")
	}

	if err := st.SaveAnnotation(ann); err != nil {
		t.Fatal(err)
	}
	if err := st.SetCustomTitle(localSong.ID, "本地别名"); err != nil {
		t.Fatal(err)
	}

	// ListAnnotations 包含全部，ListSyncAnnotations 排除 local: 曲目。
	all, err := st.ListAnnotations()
	if err != nil || len(all) != 2 {
		t.Fatalf("ListAnnotations: %+v %v", all, err)
	}
	syncable, err := st.ListSyncAnnotations()
	if err != nil || len(syncable) != 1 || syncable[0].SongID != songID || syncable[0].CustomTitle != "晴天" {
		t.Fatalf("ListSyncAnnotations: %+v %v", syncable, err)
	}

	// SaveAnnotation 将 CustomTitle 置空但保留其他字段时，清除 custom_title key。
	if err := st.SaveAnnotation(SongAnnotation{SongID: songID, LyricOffsetMS: 300}); err != nil {
		t.Fatal(err)
	}
	if got := st.CustomTitle(songID); got != "" {
		t.Fatalf("SaveAnnotation 置空别名应删除 key，实际 %q", got)
	}

	// DeleteAnnotation 同时清理 custom_title。
	if err := st.SetCustomTitle(songID, "待删别名"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteAnnotation(songID); err != nil {
		t.Fatal(err)
	}
	if got := st.CustomTitle(songID); got != "" {
		t.Fatalf("DeleteAnnotation 后别名应已清除，实际 %q", got)
	}
}
