package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestPlaylistSongsPageDoesNotReturnTheWholeList(t *testing.T) {
	st := openTestStore(t)
	if _, err := st.EnsurePlaylist(Playlist{ID: "page", Title: "分页", Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		song, err := st.UpsertSong(Song{Source: "bilibili", BVID: "BV" + string(rune('a'+i)), Page: 1, Title: string(rune('A' + i))})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.AddSongToPlaylist("page", song); err != nil {
			t.Fatal(err)
		}
	}
	total, err := st.CountPlaylistSongs("page")
	if err != nil || total != 5 {
		t.Fatalf("count %d %v", total, err)
	}
	page, err := st.PlaylistSongsPage("page", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 2 || page[0].Title != "C" || page[1].Title != "D" {
		t.Fatalf("page %+v", page)
	}
	all, err := st.PlaylistSongs("page")
	if err != nil || len(all) != 5 || all[2].ID != page[0].ID {
		t.Fatalf("full list drifted: %+v", all)
	}
}

func TestUpsertSongIsIdempotent(t *testing.T) {
	st := openTestStore(t)

	first, err := st.UpsertSong(Song{Source: "bilibili", BVID: "BV1xx411c7mD", Page: 1, Title: "旧标题", Artist: "UP"})
	if err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	second, err := st.UpsertSong(Song{Source: "bilibili", BVID: "BV1xx411c7mD", Page: 1, Title: "新标题", Artist: "UP"})
	if err != nil {
		t.Fatalf("二次写入失败: %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("同一 BV 同一分 P 应得到同一 ID: %s vs %s", first.ID, second.ID)
	}
	if second.Title != "新标题" {
		t.Fatalf("标题未更新: %q", second.Title)
	}

	// 不同分 P 是不同条目
	third, err := st.UpsertSong(Song{Source: "bilibili", BVID: "BV1xx411c7mD", Page: 2, Title: "P2"})
	if err != nil {
		t.Fatalf("写入 P2 失败: %v", err)
	}
	if third.ID == first.ID {
		t.Fatal("不同分 P 的 ID 不应相同")
	}
}

// TestUpsertSongKeepsBVIDWhenMissing 验证缺少 BVID 的更新不会清空旧行的 bvid；
// B 站条目以 bvid 为主键来源，清空后无法再解析播放地址。
func TestUpsertSongKeepsBVIDWhenMissing(t *testing.T) {
	st := openTestStore(t)

	first, err := st.UpsertSong(Song{Source: "bilibili", BVID: "BV1xx411c7mD", Page: 1, Title: "夜航星", Artist: "不才"})
	if err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	if first.BVID != "BV1xx411c7mD" {
		t.Fatalf("旧行 BVID 未落库: %q", first.BVID)
	}

	// 同 ID、但本次只有 remote_id 没有 bvid 的更新。
	updated, err := st.UpsertSong(Song{Source: "bilibili", RemoteID: first.RemoteID, Page: 1, Title: "夜航星（新版）", Artist: "不才"})
	if err != nil {
		t.Fatalf("无 BVID 的更新失败: %v", err)
	}
	if updated.ID != first.ID {
		t.Fatalf("应更新同一行: %s vs %s", updated.ID, first.ID)
	}
	if updated.BVID != "BV1xx411c7mD" {
		t.Fatalf("无 BVID 的更新不应清空旧 bvid，实际 %q", updated.BVID)
	}
	if updated.Title != "夜航星（新版）" {
		t.Fatalf("其他字段仍应更新: %q", updated.Title)
	}

	// 新行带了 BVID 时仍应覆盖旧值。
	replaced, err := st.UpsertSong(Song{Source: "bilibili", RemoteID: first.RemoteID, BVID: "BV1xx411c7mE", Page: 1, Title: "夜航星（补）"})
	if err != nil {
		t.Fatalf("带 BVID 的更新失败: %v", err)
	}
	if replaced.BVID != "BV1xx411c7mE" {
		t.Fatalf("带 BVID 的更新应覆盖旧值，实际 %q", replaced.BVID)
	}
}

func TestPlaylistLifecycle(t *testing.T) {
	st := openTestStore(t)

	if _, err := st.EnsurePlaylist(Playlist{ID: "local-default", Title: "本地歌单", Kind: "local"}); err != nil {
		t.Fatalf("建歌单失败: %v", err)
	}
	songs := []Song{
		{Source: "bilibili", BVID: "BV1", Page: 1, Title: "A", Duration: 100},
		{Source: "bilibili", BVID: "BV2", Page: 1, Title: "B", Duration: 200},
	}
	for _, s := range songs {
		if err := st.AddSongToPlaylist("local-default", s); err != nil {
			t.Fatalf("加入歌单失败: %v", err)
		}
	}
	// 重复加入不应产生两条
	if err := st.AddSongToPlaylist("local-default", songs[0]); err != nil {
		t.Fatalf("重复加入失败: %v", err)
	}

	got, err := st.PlaylistSongs("local-default")
	if err != nil {
		t.Fatalf("读取歌单失败: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("期望 2 首，实际 %d", len(got))
	}

	p, err := st.Playlist("local-default")
	if err != nil {
		t.Fatalf("读取歌单元信息失败: %v", err)
	}
	if p.Count != 2 {
		t.Fatalf("歌单计数应为 2，实际 %d", p.Count)
	}

	if err := st.RemoveSongFromPlaylist("local-default", got[0].ID); err != nil {
		t.Fatalf("移除失败: %v", err)
	}
	got, _ = st.PlaylistSongs("local-default")
	if len(got) != 1 {
		t.Fatalf("移除后期望 1 首，实际 %d", len(got))
	}
}

func TestReplacePlaylistSongs(t *testing.T) {
	st := openTestStore(t)
	if _, err := st.EnsurePlaylist(Playlist{ID: "fav", Title: "收藏夹", Kind: "remote", RemoteID: "123"}); err != nil {
		t.Fatalf("建歌单失败: %v", err)
	}
	first := []Song{{Source: "bilibili", BVID: "BV1", Page: 1, Title: "A"}}
	if err := st.ReplacePlaylistSongs("fav", first); err != nil {
		t.Fatalf("替换失败: %v", err)
	}
	second := []Song{
		{Source: "bilibili", BVID: "BV2", Page: 1, Title: "B"},
		{Source: "bilibili", BVID: "BV3", Page: 1, Title: "C"},
	}
	if err := st.ReplacePlaylistSongs("fav", second); err != nil {
		t.Fatalf("二次替换失败: %v", err)
	}
	got, _ := st.PlaylistSongs("fav")
	if len(got) != 2 || got[0].BVID != "BV2" || got[1].BVID != "BV3" {
		t.Fatalf("替换结果不符: %+v", got)
	}
}

func TestQueueRoundTrip(t *testing.T) {
	st := openTestStore(t)
	for _, bv := range []string{"BV1", "BV2", "BV3"} {
		if _, err := st.UpsertSong(Song{Source: "bilibili", BVID: bv, Page: 1, Title: bv}); err != nil {
			t.Fatalf("写入失败: %v", err)
		}
	}
	ids := []string{SongID("bilibili", "BV2", 1), SongID("bilibili", "BV3", 1)}
	if err := st.SaveQueue(QueueState{IDs: ids, Index: 1, Position: 1234}); err != nil {
		t.Fatalf("保存队列失败: %v", err)
	}
	state, err := st.LoadQueue()
	if err != nil {
		t.Fatalf("读取队列失败: %v", err)
	}
	if len(state.IDs) != 2 || state.IDs[0] != ids[0] || state.Index != 1 || state.Position != 1234 {
		t.Fatalf("队列状态不符: %+v", state)
	}
	songs, err := st.SongsByIDs(state.IDs)
	if err != nil || len(songs) != 2 {
		t.Fatalf("按 ID 取歌失败: %v %+v", err, songs)
	}
}

func TestSettingsAndAccount(t *testing.T) {
	st := openTestStore(t)

	if got := st.Setting("volume", "0.8"); got != "0.8" {
		t.Fatalf("默认值未生效: %q", got)
	}
	if err := st.SetSetting("volume", "0.5"); err != nil {
		t.Fatalf("写设置失败: %v", err)
	}
	if got := st.Setting("volume", "0.8"); got != "0.5" {
		t.Fatalf("设置未持久化: %q", got)
	}

	if _, err := st.LoadAccount("bilibili"); err != ErrNotFound {
		t.Fatalf("未登录时应返回 ErrNotFound，实际 %v", err)
	}
	if err := st.SaveAccount("bilibili", []byte(`{"SESSDATA":"x"}`)); err != nil {
		t.Fatalf("保存登录态失败: %v", err)
	}
	payload, err := st.LoadAccount("bilibili")
	if err != nil || string(payload) != `{"SESSDATA":"x"}` {
		t.Fatalf("登录态读取不符: %v %q", err, payload)
	}
}

func TestPlaylistCRUD(t *testing.T) {
	st := openTestStore(t)
	if _, err := st.EnsurePlaylist(Playlist{ID: "local-default", Title: "本地歌单", Kind: "local"}); err != nil {
		t.Fatalf("建内置歌单失败: %v", err)
	}
	p, err := st.CreatePlaylist("  通勤  ")
	if err != nil {
		t.Fatalf("新建歌单失败: %v", err)
	}
	if p.Title != "通勤" || p.Kind != "local" || p.Count != 0 {
		t.Fatalf("新歌单字段不符: %+v", p)
	}
	song := Song{Source: "bilibili", BVID: "BV1", Page: 1, Title: "A"}
	if err := st.AddSongToPlaylist(p.ID, song); err != nil {
		t.Fatalf("加入新歌单失败: %v", err)
	}
	if err := st.RenamePlaylist(p.ID, "上班路上"); err != nil {
		t.Fatalf("重命名失败: %v", err)
	}
	got, err := st.Playlist(p.ID)
	if err != nil || got.Title != "上班路上" || got.Count != 1 {
		t.Fatalf("重命名后不符: %+v %v", got, err)
	}
	if err := st.DeletePlaylist(p.ID); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if _, err := st.Playlist(p.ID); err != ErrNotFound {
		t.Fatalf("删除后应不存在，实际 %v", err)
	}
	if err := st.DeletePlaylist("local-default"); err != nil {
		t.Fatalf("默认本地歌单应允许删除: %v", err)
	}
	if _, err := st.Playlist("local-default"); err != ErrNotFound {
		t.Fatalf("删除后应不存在，实际 %v", err)
	}
	if _, err := st.CreatePlaylist("   "); err == nil {
		t.Fatal("空歌单名应报错")
	}
}

func TestRemotePlaylistCannotBeRenamedOrDeleted(t *testing.T) {
	st := openTestStore(t)
	if _, err := st.EnsurePlaylist(Playlist{ID: "bili-fav-1", Title: "收藏夹", Kind: "remote", RemoteID: "1"}); err != nil {
		t.Fatalf("建远端歌单失败: %v", err)
	}
	if err := st.RenamePlaylist("bili-fav-1", "改名"); err == nil {
		t.Fatal("远端歌单不应允许重命名")
	}
	if err := st.DeletePlaylist("bili-fav-1"); err == nil {
		t.Fatal("远端歌单不应允许删除")
	}
}

func TestDeleteRemotePlaylists(t *testing.T) {
	st := openTestStore(t)
	if _, err := st.EnsurePlaylist(Playlist{ID: "bili-fav-1", Title: "收藏夹", Kind: "remote", RemoteID: "1"}); err != nil {
		t.Fatalf("建远端歌单失败: %v", err)
	}
	if _, err := st.EnsurePlaylist(Playlist{ID: "local-default", Title: "本地歌单", Kind: "local"}); err != nil {
		t.Fatalf("建本地歌单失败: %v", err)
	}
	song := Song{Source: "bilibili", BVID: "BV1", Page: 1, Title: "A"}
	if err := st.AddSongToPlaylist("bili-fav-1", song); err != nil {
		t.Fatalf("加入远端歌单失败: %v", err)
	}
	if err := st.DeleteRemotePlaylists(); err != nil {
		t.Fatalf("清理远端歌单失败: %v", err)
	}
	items, err := st.ListPlaylists()
	if err != nil {
		t.Fatalf("列出歌单失败: %v", err)
	}
	if len(items) != 1 || items[0].ID != "local-default" {
		t.Fatalf("应只剩本地歌单: %+v", items)
	}
}

func TestFreezeRemotePlaylistsKeepsMirrorAndRefs(t *testing.T) {
	st := openTestStore(t)
	if _, err := st.EnsurePlaylist(Playlist{ID: "bili-fav-1", Source: "bilibili", Title: "收藏夹", Kind: "remote", RemoteID: "1"}); err != nil {
		t.Fatalf("建远端歌单失败: %v", err)
	}
	if _, err := st.EnsurePlaylist(Playlist{ID: "netease-pl-1", Source: "netease", Title: "云歌单", Kind: "remote", RemoteID: "1"}); err != nil {
		t.Fatalf("建远端歌单失败: %v", err)
	}
	if err := st.AddSongToPlaylist("bili-fav-1", Song{Source: "bilibili", BVID: "BV1", Page: 1, Title: "A"}); err != nil {
		t.Fatalf("加入远端歌单失败: %v", err)
	}
	mix, err := st.CreateMixin("混合", []string{"bili-fav-1"})
	if err != nil {
		t.Fatalf("建混合歌单失败: %v", err)
	}

	n, err := st.FreezeRemotePlaylistsBySource("bilibili")
	if err != nil || n != 1 {
		t.Fatalf("冻结结果不符: n=%d err=%v", n, err)
	}
	remote, err := st.Playlist("bili-fav-1")
	if err != nil || !remote.Frozen {
		t.Fatalf("B 站镜像应被冻结: %+v err=%v", remote, err)
	}
	other, err := st.Playlist("netease-pl-1")
	if err != nil || other.Frozen {
		t.Fatalf("其他音源不应被冻结: %+v err=%v", other, err)
	}
	songs, err := st.PlaylistSongs(remote.ID)
	if err != nil || len(songs) != 1 {
		t.Fatalf("冻结后应保留缓存曲目: %+v err=%v", songs, err)
	}
	refs, err := st.MixinRefs(mix.ID)
	if err != nil || len(refs) != 1 || refs[0].ID != remote.ID || !refs[0].Frozen {
		t.Fatalf("混合歌单引用与冻结状态应保留: %+v err=%v", refs, err)
	}
	mixSongs, err := st.PlaylistSongs(mix.ID)
	if err != nil || len(mixSongs) != 1 || mixSongs[0].Title != "A" {
		t.Fatalf("冻结后混合歌单仍应展开缓存曲目: %+v err=%v", mixSongs, err)
	}
	if _, err := st.EnsurePlaylist(Playlist{ID: "bili-fav-1", Source: "bilibili", Title: "收藏夹", Kind: "remote", RemoteID: "1"}); err != nil {
		t.Fatalf("重新导入失败: %v", err)
	}
	remote, err = st.Playlist("bili-fav-1")
	if err != nil || remote.Frozen {
		t.Fatalf("重新导入应解冻: %+v err=%v", remote, err)
	}
	if _, err := st.FreezeRemotePlaylistsBySource("bilibili"); err != nil {
		t.Fatalf("再次冻结失败: %v", err)
	}
	if err := st.SaveAccount("bilibili", []byte(`{"SESSDATA":"x"}`)); err != nil {
		t.Fatalf("保存登录态失败: %v", err)
	}
	remote, err = st.Playlist("bili-fav-1")
	if err != nil || remote.Frozen {
		t.Fatalf("保存登录态后应解冻: %+v err=%v", remote, err)
	}
}

func TestMigrateLegacyBilibiliSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("打开旧库失败: %v", err)
	}
	_, err = db.Exec(`
CREATE TABLE songs (
	id TEXT PRIMARY KEY, source TEXT NOT NULL, bvid TEXT NOT NULL,
	page INTEGER NOT NULL DEFAULT 1, cid INTEGER NOT NULL DEFAULT 0,
	title TEXT NOT NULL, artist TEXT NOT NULL DEFAULT '',
	duration INTEGER NOT NULL DEFAULT 0, cover TEXT NOT NULL DEFAULT '',
	added_at INTEGER NOT NULL, UNIQUE(source, bvid, page)
);
CREATE TABLE playlists (
	id TEXT PRIMARY KEY, title TEXT NOT NULL, kind TEXT NOT NULL DEFAULT 'local',
	remote_id TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL
);
CREATE TABLE playlist_items (
	playlist_id TEXT NOT NULL, song_id TEXT NOT NULL,
	position INTEGER NOT NULL, added_at INTEGER NOT NULL,
	PRIMARY KEY (playlist_id, song_id)
);
INSERT INTO songs (id,source,bvid,page,cid,title,artist,duration,cover,added_at)
VALUES ('bilibili:BV1:1','bilibili','BV1',1,123,'旧歌','UP',100,'',1);
INSERT INTO playlists (id,title,kind,remote_id,created_at)
VALUES ('bili-fav-9','旧收藏夹','remote','9',1);
INSERT INTO playlist_items (playlist_id,song_id,position,added_at)
VALUES ('bili-fav-9','bilibili:BV1:1',1,1);
`)
	if err != nil {
		t.Fatalf("准备旧库失败: %v", err)
	}
	_ = db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	song, err := st.Song("bilibili:BV1:1")
	if err != nil {
		t.Fatalf("迁移后读歌失败: %v", err)
	}
	if song.RemoteID != "BV1" || song.BVID != "BV1" || song.CID != 123 {
		t.Fatalf("迁移后字段不符: %+v", song)
	}
	p, err := st.Playlist("bili-fav-9")
	if err != nil || p.Source != "bilibili" {
		t.Fatalf("歌单来源未回填: %+v %v", p, err)
	}

	// 新表必须允许 BVID 为空的网易云歌曲，且不同来源可共用 page=1。
	ne, err := st.UpsertSong(Song{Source: "netease", RemoteID: "1431292823", Page: 1, Title: "夜航星", Artist: "不才"})
	if err != nil {
		t.Fatalf("写入网易云歌曲失败: %v", err)
	}
	if ne.ID != "netease:1431292823:1" || ne.BVID != "" {
		t.Fatalf("网易云歌曲 ID 不符: %+v", ne)
	}
}

func TestCleanRemotePlaylistsOnce(t *testing.T) {
	st := openTestStore(t)
	for _, p := range []Playlist{
		{ID: "local-default", Title: "本地歌单", Kind: "local"},
		{ID: "netease-pl-1", Title: "云歌单", Kind: "remote", Source: "netease", RemoteID: "1"},
	} {
		if _, err := st.EnsurePlaylist(p); err != nil {
			t.Fatalf("建歌单失败: %v", err)
		}
	}
	cleaned, err := st.CleanRemotePlaylistsOnce("cleanup-test")
	if err != nil || !cleaned {
		t.Fatalf("首次清理应执行: cleaned=%v err=%v", cleaned, err)
	}
	items, err := st.ListPlaylists()
	if err != nil {
		t.Fatalf("列出歌单失败: %v", err)
	}
	if len(items) != 1 || items[0].ID != "local-default" {
		t.Fatalf("远端歌单应被清空，本地保留: %+v", items)
	}
	cleaned, err = st.CleanRemotePlaylistsOnce("cleanup-test")
	if err != nil || cleaned {
		t.Fatalf("第二次清理不应再执行: cleaned=%v err=%v", cleaned, err)
	}
}

func TestMixinPlaylistAndUnlock(t *testing.T) {
	st := openTestStore(t)
	for _, p := range []Playlist{
		{ID: "a", Title: "A", Kind: "local"},
		{ID: "b", Title: "B", Kind: "remote", Source: "netease", RemoteID: "2"},
	} {
		if _, err := st.EnsurePlaylist(p); err != nil {
			t.Fatalf("建歌单失败: %v", err)
		}
	}
	s1 := Song{Source: "bilibili", BVID: "BV1", Page: 1, Title: "共同"}
	s2 := Song{Source: "bilibili", BVID: "BV2", Page: 1, Title: "A 独有"}
	s3 := Song{Source: "netease", RemoteID: "3", Page: 1, Title: "B 独有"}
	for _, add := range []struct {
		id   string
		song Song
	}{{"a", s1}, {"a", s2}, {"b", s1}, {"b", s3}} {
		if err := st.AddSongToPlaylist(add.id, add.song); err != nil {
			t.Fatalf("加歌失败: %v", err)
		}
	}

	mix, err := st.CreateMixin("混合", []string{"a", "b"})
	if err != nil {
		t.Fatalf("建混合歌单失败: %v", err)
	}
	if mix.Kind != "mixin" || mix.Count != 3 {
		t.Fatalf("混合歌单初始状态不符: %+v", mix)
	}
	songs, err := st.PlaylistSongs(mix.ID)
	if err != nil {
		t.Fatalf("读混合歌单失败: %v", err)
	}
	if len(songs) != 3 || songs[0].Title != "共同" || songs[1].Title != "A 独有" || songs[2].Title != "B 独有" {
		t.Fatalf("混合顺序/去重不符: %+v", songs)
	}

	own := Song{Source: "bilibili", BVID: "BV4", Page: 1, Title: "自己加的"}
	if err := st.AddSongToPlaylist(mix.ID, own); err != nil {
		t.Fatalf("混合歌单加歌失败: %v", err)
	}
	songs, _ = st.PlaylistSongs(mix.ID)
	if len(songs) != 4 || songs[3].Title != "自己加的" {
		t.Fatalf("自己加的应排在末尾: %+v", songs)
	}

	// 删除继承曲目只在混合歌单里隐藏，源歌单不变。
	if err := st.RemoveSongFromPlaylist(mix.ID, SongID("bilibili", "BV1", 1)); err != nil {
		t.Fatalf("隐藏继承曲目失败: %v", err)
	}
	songs, _ = st.PlaylistSongs(mix.ID)
	if len(songs) != 3 {
		t.Fatalf("隐藏后数量不符: %+v", songs)
	}
	srcSongs, _ := st.PlaylistSongs("a")
	if len(srcSongs) != 2 {
		t.Fatalf("源歌单不应被修改: %+v", srcSongs)
	}

	// 被引用的歌单不能删除；移除引用后可以。
	if err := st.DeletePlaylist("a"); err == nil {
		t.Fatal("被引用的歌单不应允许删除")
	}
	if err := st.SetMixinRefs(mix.ID, []string{"b"}); err != nil {
		t.Fatalf("更新引用失败: %v", err)
	}
	if err := st.DeletePlaylist("a"); err != nil {
		t.Fatalf("移除引用后应可删除: %v", err)
	}

	// 解锁远端歌单：保留曲目，变成普通本地歌单，混合歌单继续引用。
	unlocked, err := st.UnlockPlaylist("b")
	if err != nil {
		t.Fatalf("解锁失败: %v", err)
	}
	if unlocked.Kind != "local" || unlocked.Source != "" || unlocked.Count != 2 {
		t.Fatalf("解锁结果不符: %+v", unlocked)
	}
	songs, _ = st.PlaylistSongs(mix.ID)
	if len(songs) != 2 {
		t.Fatalf("解锁后混合歌单应继续可用: %+v", songs)
	}

	if _, err := st.CreateMixin("嵌套", []string{mix.ID}); err == nil {
		t.Fatal("混合歌单不应允许嵌套引用")
	}
}

func TestSearchSongs(t *testing.T) {
	st := openTestStore(t)
	for _, s := range []Song{
		{Source: "bilibili", BVID: "BV1", Page: 1, Title: "夜航星", Artist: "不才"},
		{Source: "netease", RemoteID: "2", Page: 1, Title: "Night Voyager", Artist: "蔡明希", Album: "夜航"},
	} {
		if _, err := st.UpsertSong(s); err != nil {
			t.Fatalf("写入歌曲失败: %v", err)
		}
	}
	got, err := st.SearchSongs("夜航", 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("本地搜索不符: %+v err=%v", got, err)
	}
	got, err = st.SearchSongs("night", 10)
	if err != nil || len(got) != 1 || got[0].Title != "Night Voyager" {
		t.Fatalf("大小写搜索不符: %+v err=%v", got, err)
	}
}

func TestDownloadLifecycle(t *testing.T) {
	st := openTestStore(t)
	song, err := st.UpsertSong(Song{Source: "bilibili", BVID: "BV1", Page: 1, Title: "夜航星", Duration: 287})
	if err != nil {
		t.Fatalf("写入歌曲失败: %v", err)
	}
	first := Download{SongID: song.ID, Path: "/music/夜航星.flac", Size: 10, Codec: "flac", DurationMS: 287000}
	if err := st.UpsertDownload(first); err != nil {
		t.Fatalf("写入下载记录失败: %v", err)
	}
	got, err := st.Download(song.ID)
	if err != nil {
		t.Fatalf("读取下载记录失败: %v", err)
	}
	if got.Path != first.Path || got.Codec != "flac" || got.DurationMS != 287000 {
		t.Fatalf("下载记录不符: %+v", got)
	}
	created := got.CreatedAt

	second := first
	second.Path = "/music/夜航星.m4a"
	second.Codec = "aac"
	if err := st.UpsertDownload(second); err != nil {
		t.Fatalf("更新下载记录失败: %v", err)
	}
	got, _ = st.Download(song.ID)
	if got.Path != second.Path || got.Codec != "aac" {
		t.Fatalf("更新结果不符: %+v", got)
	}
	if !got.CreatedAt.Equal(created) {
		t.Fatalf("重复下载应保留 created_at: %v -> %v", created, got.CreatedAt)
	}

	entries, err := st.DownloadEntries()
	if err != nil || len(entries) != 1 || entries[0].Song.Title != "夜航星" {
		t.Fatalf("下载条目不符: %+v err=%v", entries, err)
	}

	if err := st.DeleteDownload(song.ID); err != nil {
		t.Fatalf("删除下载记录失败: %v", err)
	}
	if _, err := st.Download(song.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("删除后应返回 ErrNotFound: %v", err)
	}
}

func TestSongCompDBPersistsAndFeedsAnnotation(t *testing.T) {
	st := openTestStore(t)
	const songID = "netease:1:1"
	if v, err := st.SongCompDB(songID); err != nil || v != 0 {
		t.Fatalf("默认单曲补偿应为 0: v=%v err=%v", v, err)
	}
	if err := st.SetSongCompDB(songID, -2.5); err != nil {
		t.Fatalf("写入单曲补偿失败: %v", err)
	}
	if v, err := st.SongCompDB(songID); err != nil || v != -2.5 {
		t.Fatalf("单曲补偿读取不符: v=%v err=%v", v, err)
	}
	annotations, err := st.ListAnnotations()
	if err != nil || len(annotations) != 1 || annotations[0].CompDB != -2.5 {
		t.Fatalf("单曲补偿应进入同步注释: %+v err=%v", annotations, err)
	}
	if err := st.SetSongCompDB(songID, 0); err != nil {
		t.Fatalf("清除单曲补偿失败: %v", err)
	}
	annotations, err = st.ListAnnotations()
	if err != nil || len(annotations) != 0 {
		t.Fatalf("补偿归零后不应再导出注释: %+v err=%v", annotations, err)
	}
}

func TestDownloadEntriesKeepOrphanRows(t *testing.T) {
	st := openTestStore(t)
	if err := st.UpsertDownload(Download{SongID: "missing", Path: "/tmp/x"}); err != nil {
		t.Fatalf("写入孤立下载记录失败: %v", err)
	}
	entries, err := st.DownloadEntries()
	if err != nil || len(entries) != 1 {
		t.Fatalf("孤立记录应保留: %+v err=%v", entries, err)
	}
	if entries[0].Song.ID != "" {
		t.Fatalf("孤立记录不应有歌曲元数据: %+v", entries[0].Song)
	}
}

func TestPartCountPersistenceAndPreservePositive(t *testing.T) {
	st := openTestStore(t)

	saved, err := st.UpsertSong(Song{
		Source:    "bilibili",
		BVID:      "BV1multi",
		Page:      1,
		PartCount: 4,
		Title:     "多 P 歌曲",
		Artist:    "UP",
	})
	if err != nil {
		t.Fatalf("写入多 P 歌曲失败: %v", err)
	}
	if saved.PartCount != 4 {
		t.Fatalf("PartCount = %d, want 4", saved.PartCount)
	}

	// 新值 <= 0 时不覆盖库里已有的正值。
	kept, err := st.UpsertSong(Song{
		Source:    "bilibili",
		RemoteID:  "BV1multi",
		Page:      1,
		PartCount: 0,
		Title:     "多 P 歌曲（更新标题）",
		Artist:    "UP",
	})
	if err != nil {
		t.Fatalf("零 PartCount 更新失败: %v", err)
	}
	if kept.PartCount != 4 || kept.Title != "多 P 歌曲（更新标题）" {
		t.Fatalf("应保留已有正 PartCount 并更新标题: %+v", kept)
	}

	// 通过 ReplacePlaylistSongs / MergeRemotePlaylistPrefix / ImportPlaylistSnapshot 更新且新值为 0 时同样保留。
	if _, err := st.EnsurePlaylist(Playlist{ID: "local-pc", Title: "分 P 测试", Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplacePlaylistSongs("local-pc", []Song{{Source: "bilibili", RemoteID: "BV1multi", Page: 1, Title: "替换后"}}); err != nil {
		t.Fatalf("ReplacePlaylistSongs 失败: %v", err)
	}
	got, err := st.PlaylistSongs("local-pc")
	if err != nil || len(got) != 1 || got[0].PartCount != 4 {
		t.Fatalf("PlaylistSongs 应保留 PartCount=4: %+v err=%v", got, err)
	}

	// 新的正值应覆盖旧值。
	updated, err := st.UpsertSong(Song{
		Source:    "bilibili",
		RemoteID:  "BV1multi",
		Page:      1,
		PartCount: 6,
		Title:     "新增分 P 后",
	})
	if err != nil {
		t.Fatalf("正 PartCount 更新失败: %v", err)
	}
	if updated.PartCount != 6 {
		t.Fatalf("正 PartCount 应更新为 6，实际 %d", updated.PartCount)
	}

	// SearchSongs / SampleSongs / PlaylistSnapshot 也应读出 PartCount。
	found, err := st.SearchSongs("新增分 P", 10)
	if err != nil || len(found) != 1 || found[0].PartCount != 6 {
		t.Fatalf("SearchSongs PartCount 不符: %+v err=%v", found, err)
	}
	sampled, _, err := st.SampleSongs("local-pc", 10)
	if err != nil || len(sampled) != 1 || sampled[0].PartCount != 6 {
		t.Fatalf("SampleSongs PartCount 不符: %+v err=%v", sampled, err)
	}
	snap, err := st.PlaylistSnapshot("local-pc")
	if err != nil || len(snap.Songs) != 1 || snap.Songs[0].PartCount != 6 {
		t.Fatalf("PlaylistSnapshot PartCount 不符: %+v err=%v", snap.Songs, err)
	}
}

func TestMigrateAddsPartCountColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pre_part_count.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("打开旧库失败: %v", err)
	}
	_, err = db.Exec(`
CREATE TABLE songs (
	id TEXT PRIMARY KEY,
	source TEXT NOT NULL,
	remote_id TEXT NOT NULL DEFAULT '',
	bvid TEXT NOT NULL DEFAULT '',
	page INTEGER NOT NULL DEFAULT 1,
	cid INTEGER NOT NULL DEFAULT 0,
	title TEXT NOT NULL,
	artist TEXT NOT NULL DEFAULT '',
	album TEXT NOT NULL DEFAULT '',
	duration INTEGER NOT NULL DEFAULT 0,
	cover TEXT NOT NULL DEFAULT '',
	added_at INTEGER NOT NULL,
	UNIQUE(source, remote_id, page)
);
INSERT INTO songs (id, source, remote_id, bvid, page, cid, title, artist, album, duration, cover, added_at)
VALUES ('bilibili:BV1old:1', 'bilibili', 'BV1old', 'BV1old', 1, 99, '旧库曲目', 'UP', '', 120, '', 1000);
`)
	if err != nil {
		t.Fatalf("构造旧库失败: %v", err)
	}
	_ = db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatalf("迁移旧库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	oldSong, err := st.Song("bilibili:BV1old:1")
	if err != nil {
		t.Fatalf("迁移后读旧歌失败: %v", err)
	}
	if oldSong.PartCount != 0 || oldSong.Title != "旧库曲目" {
		t.Fatalf("旧歌默认 PartCount 应为 0: %+v", oldSong)
	}

	updated, err := st.UpsertSong(Song{
		Source:    "bilibili",
		RemoteID:  "BV1old",
		Page:      1,
		PartCount: 3,
		Title:     "旧库曲目",
	})
	if err != nil || updated.PartCount != 3 {
		t.Fatalf("迁移后写入 PartCount 失败: %+v err=%v", updated, err)
	}
}

func TestSongExtraMigrationAndPartialUpserts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old, err := st.UpsertSong(Song{Source: "radio", RemoteID: "42", Title: "Demo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.db.Exec("ALTER TABLE songs DROP COLUMN extra_json"); err != nil {
		t.Fatal(err)
	}
	if err = st.Close(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		st, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		song, err := st.Song(old.ID)
		if err != nil || song.Extra != nil {
			t.Fatalf("legacy row: %+v %v", song, err)
		}
		var raw string
		if err = st.db.QueryRow("SELECT extra_json FROM songs").Scan(&raw); err != nil || raw != "" {
			t.Fatalf("default %q %v", raw, err)
		}
		if i == 0 {
			if err = st.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
	defer st.Close()
	if _, err := st.EnsurePlaylist(Playlist{ID: "list", Title: "List", Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	track := old
	track.Extra = map[string]any{"variant": "live", "details": map[string]any{"available": true}}
	if err = st.AddSongToPlaylist("list", track); err != nil {
		t.Fatal(err)
	}
	for _, extra := range []map[string]any{nil, {}, {"variant": "studio"}} {
		old.Extra = extra
		got, err := st.UpsertSong(old)
		want := "live"
		if len(extra) > 0 {
			want = "studio"
		}
		if err != nil || got.ID != "radio:42:1" || got.Extra["variant"] != want {
			t.Fatalf("upsert: %+v %v", got, err)
		}
	}
	for _, read := range []func() ([]Song, error){
		func() ([]Song, error) { return st.SearchSongs("Demo", 10) },
		func() ([]Song, error) { return st.PlaylistSongs("list") },
		func() ([]Song, error) { return st.PlaylistSongsPage("list", 0, 1) },
		func() ([]Song, error) { snap, e := st.PlaylistSnapshot("list"); return snap.Songs, e },
		func() ([]Song, error) { rows, _, e := st.SampleSongs("", 10); return rows, e },
	} {
		rows, err := read()
		if err != nil || len(rows) != 1 || rows[0].Extra["variant"] != "studio" {
			t.Fatalf("projection: %+v %v", rows, err)
		}
	}
	old.Extra = map[string]any{"bad": make(chan int)}
	if _, err = st.UpsertSong(old); err == nil {
		t.Fatal("non-JSON metadata accepted")
	}
}
