package store

import (
	"slices"
	"testing"
)

func TestPlaylistSyncAppendAndDedup(t *testing.T) {
	st := openTestStore(t)
	if _, err := st.EnsurePlaylist(Playlist{
		ID:       "bili-fav-1",
		Source:   "bilibili",
		Title:    "测试收藏夹",
		Kind:     PlaylistKindRemote,
		RemoteID: "1",
	}); err != nil {
		t.Fatal(err)
	}

	// 空歌单 PlaylistSongIDs 返回空切片。
	ids, err := st.PlaylistSongIDs("bili-fav-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 0 {
		t.Fatalf("空歌单应返回 0 条，实际 %v", ids)
	}

	// 空歌单追加第 1 页（包含重复项）。
	page1 := []Song{
		{Source: "bilibili", RemoteID: "BV1000000001", BVID: "BV1000000001", Page: 1, Title: "曲1", Artist: "甲"},
		{Source: "bilibili", RemoteID: "BV1000000002", BVID: "BV1000000002", Page: 1, Title: "曲2", Artist: "乙"},
		{Source: "bilibili", RemoteID: "BV1000000001", BVID: "BV1000000001", Page: 1, Title: "曲1(重复)", Artist: "甲"},
	}
	total, err := st.AppendRemotePlaylistSongs("bili-fav-1", page1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Fatalf("第 1 页去重后应为 2 首，实际 %d", total)
	}

	// 为曲2设置用户自定义别名，验证后续追加 upsert 不影响别名。
	song2ID := SongID("bilibili", "BV1000000002", 1)
	if err := st.SetCustomTitle(song2ID, "我的自定义曲名"); err != nil {
		t.Fatal(err)
	}

	// 追加第 2 页：包含已在歌单中的曲2（标题变化）+ 新曲3、曲4 + 页内重复曲3。
	page2 := []Song{
		{Source: "bilibili", RemoteID: "BV1000000002", BVID: "BV1000000002", Page: 1, Title: "曲2-远端改名", Artist: "乙"},
		{Source: "bilibili", RemoteID: "BV1000000003", BVID: "BV1000000003", Page: 1, Title: "曲3", Artist: "丙"},
		{Source: "bilibili", RemoteID: "BV1000000004", BVID: "BV1000000004", Page: 1, Title: "曲4", Artist: "丁"},
		{Source: "bilibili", RemoteID: "BV1000000003", BVID: "BV1000000003", Page: 1, Title: "曲3(重复)", Artist: "丙"},
	}
	total, err = st.AppendRemotePlaylistSongs("bili-fav-1", page2)
	if err != nil {
		t.Fatal(err)
	}
	if total != 4 {
		t.Fatalf("第 2 页追加后应为 4 首，实际 %d", total)
	}

	wantIDs := []string{
		SongID("bilibili", "BV1000000001", 1),
		SongID("bilibili", "BV1000000002", 1),
		SongID("bilibili", "BV1000000003", 1),
		SongID("bilibili", "BV1000000004", 1),
	}
	gotIDs, err := st.PlaylistSongIDs("bili-fav-1")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("歌单顺序不符: got=%v want=%v", gotIDs, wantIDs)
	}

	songs, err := st.PlaylistSongs("bili-fav-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(songs) != 4 {
		t.Fatalf("歌单曲目数应为 4，实际 %d", len(songs))
	}
	if songs[1].Title != "曲2-远端改名" || songs[1].CustomTitle != "我的自定义曲名" || songs[1].DisplayTitle() != "我的自定义曲名" {
		t.Fatalf("upsert 应刷新原始标题且保留用户别名: %+v", songs[1])
	}
}

func TestMergeRemotePlaylistPrefixPreservesTailAndAlias(t *testing.T) {
	st := openTestStore(t)
	if _, err := st.EnsurePlaylist(Playlist{
		ID:       "bili-fav-2",
		Source:   "bilibili",
		Title:    "增量合并收藏夹",
		Kind:     PlaylistKindRemote,
		RemoteID: "2",
	}); err != nil {
		t.Fatal(err)
	}

	initial := []Song{
		{Source: "bilibili", RemoteID: "BV1old000001", BVID: "BV1old000001", Page: 1, Title: "旧1", Artist: "A"},
		{Source: "bilibili", RemoteID: "BV1old000002", BVID: "BV1old000002", Page: 1, Title: "旧2", Artist: "B"},
		{Source: "bilibili", RemoteID: "BV1old000003", BVID: "BV1old000003", Page: 1, Title: "旧3", Artist: "C"},
	}
	if err := st.ReplacePlaylistSongs("bili-fav-2", initial); err != nil {
		t.Fatal(err)
	}

	old1ID := SongID("bilibili", "BV1old000001", 1)
	if err := st.SetCustomTitle(old1ID, "旧1别名"); err != nil {
		t.Fatal(err)
	}

	// 前缀包含 2 首新歌 + 重复新歌 + 已存在的旧1（更新了远端标题）。
	prefix := []Song{
		{Source: "bilibili", RemoteID: "BV1new000001", BVID: "BV1new000001", Page: 1, Title: "新1", Artist: "N1"},
		{Source: "bilibili", RemoteID: "BV1new000002", BVID: "BV1new000002", Page: 1, Title: "新2", Artist: "N2"},
		{Source: "bilibili", RemoteID: "BV1new000001", BVID: "BV1new000001", Page: 1, Title: "新1-重复", Artist: "N1"},
		{Source: "bilibili", RemoteID: "BV1old000001", BVID: "BV1old000001", Page: 1, Title: "旧1-新标题", Artist: "A"},
	}
	total, err := st.MergeRemotePlaylistPrefix("bili-fav-2", prefix)
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 {
		t.Fatalf("前缀合并后应为 5 首，实际 %d", total)
	}

	wantIDs := []string{
		SongID("bilibili", "BV1new000001", 1),
		SongID("bilibili", "BV1new000002", 1),
		SongID("bilibili", "BV1old000001", 1),
		SongID("bilibili", "BV1old000002", 1),
		SongID("bilibili", "BV1old000003", 1),
	}
	gotIDs, err := st.PlaylistSongIDs("bili-fav-2")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("合并后顺序不符: got=%v want=%v", gotIDs, wantIDs)
	}

	// 校验 position 连续重写为 0..N-1。
	rows, err := st.db.Query(`SELECT position FROM playlist_items WHERE playlist_id = ? ORDER BY position ASC`, "bili-fav-2")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var positions []int
	for rows.Next() {
		var pos int
		if err := rows.Scan(&pos); err != nil {
			t.Fatal(err)
		}
		positions = append(positions, pos)
	}
	if !slices.Equal(positions, []int{0, 1, 2, 3, 4}) {
		t.Fatalf("position 应为 0..4，实际 %v", positions)
	}

	// 校验旧1的别名不受前缀 upsert 影响，且原标题已刷新。
	songs, err := st.PlaylistSongs("bili-fav-2")
	if err != nil {
		t.Fatal(err)
	}
	if songs[2].Title != "旧1-新标题" || songs[2].CustomTitle != "旧1别名" || songs[2].DisplayTitle() != "旧1别名" {
		t.Fatalf("合并后旧1别名应保留: %+v", songs[2])
	}
}
