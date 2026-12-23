package store

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestLyricCacheCRUDAndEmptyHandling(t *testing.T) {
	st := openTestStore(t)

	// 空值与不存在记录
	if err := st.SaveLyricCache(LyricCacheEntry{SongID: "   "}); err == nil {
		t.Fatal("空 song_id 应报错")
	}
	if _, ok, err := st.GetLyricCache(""); err != nil || ok {
		t.Fatalf("空 song_id 查询应返回 ok=false, err=nil: ok=%v err=%v", ok, err)
	}
	if _, ok, err := st.GetLyricCache("netease:missing:1"); err != nil || ok {
		t.Fatalf("不存在的记录应返回 ok=false, err=nil: ok=%v err=%v", ok, err)
	}
	if err := st.DeleteLyricCache(""); err != nil {
		t.Fatalf("删除空 song_id 不应报错: %v", err)
	}
	if n, err := st.CountLyricCache(); err != nil || n != 0 {
		t.Fatalf("初始缓存数应为 0: n=%d err=%v", n, err)
	}

	// 写入与读取（FetchedAt 零值自动补齐）
	entry := LyricCacheEntry{
		SongID:    "netease:1001:1",
		PlainText: "故事的小黄花\n从出生那年就飘着",
		SyncedLRC: "[00:01.000]故事的小黄花\n[00:05.000]从出生那年就飘着",
		Source:    "网易云",
		Scope:     string(BindingAuto),
	}
	if err := st.SaveLyricCache(entry); err != nil {
		t.Fatalf("写入缓存失败: %v", err)
	}
	got, ok, err := st.GetLyricCache(entry.SongID)
	if err != nil || !ok {
		t.Fatalf("读取缓存失败: ok=%v err=%v", ok, err)
	}
	if got.PlainText != entry.PlainText || got.SyncedLRC != entry.SyncedLRC || got.Source != "网易云" || got.Scope != "auto" {
		t.Fatalf("缓存内容不符: %+v", got)
	}
	if got.FetchedAt.IsZero() {
		t.Fatal("FetchedAt 零值应自动填充")
	}
	if n, err := st.CountLyricCache(); err != nil || n != 1 {
		t.Fatalf("缓存数应为 1: n=%d err=%v", n, err)
	}

	// 覆盖更新
	fixedTime := time.Unix(1700000000, 0)
	entry.Source = "LRCLIB"
	entry.Scope = string(BindingPortable)
	entry.FetchedAt = fixedTime
	if err := st.SaveLyricCache(entry); err != nil {
		t.Fatalf("更新缓存失败: %v", err)
	}
	got, ok, err = st.GetLyricCache(entry.SongID)
	if err != nil || !ok || got.Source != "LRCLIB" || got.Scope != "portable" || !got.FetchedAt.Equal(fixedTime) {
		t.Fatalf("更新后内容不符: %+v ok=%v err=%v", got, ok, err)
	}
	if n, err := st.CountLyricCache(); err != nil || n != 1 {
		t.Fatalf("覆盖更新后缓存数仍应为 1: n=%d err=%v", n, err)
	}

	// 删除
	if err := st.DeleteLyricCache(entry.SongID); err != nil {
		t.Fatalf("删除缓存失败: %v", err)
	}
	if _, ok, err := st.GetLyricCache(entry.SongID); err != nil || ok {
		t.Fatalf("删除后不应命中: ok=%v err=%v", ok, err)
	}
	if n, err := st.CountLyricCache(); err != nil || n != 0 {
		t.Fatalf("删除后缓存数应为 0: n=%d err=%v", n, err)
	}
}

func TestLyricCacheInvalidatedOnBindingChange(t *testing.T) {
	st := openTestStore(t)
	const (
		songA = "netease:1:1"
		songB = "netease:2:1"
	)
	for _, id := range []string{songA, songB} {
		if err := st.SaveLyricCache(LyricCacheEntry{
			SongID:    id,
			PlainText: "旧歌词",
			SyncedLRC: "[00:01.000]旧歌词",
			Source:    "网易云",
			Scope:     string(BindingAuto),
		}); err != nil {
			t.Fatal(err)
		}
	}

	// SaveLyricBinding 应使 songA 的缓存失效，不影响 songB
	if err := st.SaveLyricBinding(songA, LyricBinding{
		Kind:     BindingKindLRCLIB,
		LRCLIBID: 42,
	}); err != nil {
		t.Fatalf("保存绑定失败: %v", err)
	}
	if _, ok, err := st.GetLyricCache(songA); err != nil || ok {
		t.Fatalf("SaveLyricBinding 后 songA 缓存应失效: ok=%v err=%v", ok, err)
	}
	if _, ok, err := st.GetLyricCache(songB); err != nil || !ok {
		t.Fatalf("songB 缓存不应受影响: ok=%v err=%v", ok, err)
	}

	// 重新写入 songA 缓存，ClearLyricBinding 应再次使其失效
	if err := st.SaveLyricCache(LyricCacheEntry{
		SongID:    songA,
		PlainText: "绑定歌词",
		SyncedLRC: "[00:02.000]绑定歌词",
		Source:    "绑定 · LRCLIB",
		Scope:     string(BindingPortable),
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.ClearLyricBinding(songA); err != nil {
		t.Fatalf("解除绑定失败: %v", err)
	}
	if _, ok, err := st.GetLyricCache(songA); err != nil || ok {
		t.Fatalf("ClearLyricBinding 后 songA 缓存应失效: ok=%v err=%v", ok, err)
	}
	if _, ok, err := st.GetLyricCache(songB); err != nil || !ok {
		t.Fatalf("songB 缓存仍应保留: ok=%v err=%v", ok, err)
	}
}

func TestOpenLegacyV0DatabaseCreatesLyricCacheAndTrackTags(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v0.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("创建旧库失败: %v", err)
	}
	// 模拟 v0 数据库（不含 lyric_cache 和 track_tags）
	_, err = db.Exec(`
CREATE TABLE songs (
	id TEXT PRIMARY KEY, source TEXT NOT NULL, remote_id TEXT NOT NULL DEFAULT '',
	bvid TEXT NOT NULL DEFAULT '', page INTEGER NOT NULL DEFAULT 1, cid INTEGER NOT NULL DEFAULT 0,
	title TEXT NOT NULL, artist TEXT NOT NULL DEFAULT '', album TEXT NOT NULL DEFAULT '',
	duration INTEGER NOT NULL DEFAULT 0, cover TEXT NOT NULL DEFAULT '', added_at INTEGER NOT NULL,
	UNIQUE(source, remote_id, page)
);
CREATE TABLE playlists (
	id TEXT PRIMARY KEY, source TEXT NOT NULL DEFAULT '', title TEXT NOT NULL,
	kind TEXT NOT NULL DEFAULT 'local', remote_id TEXT NOT NULL DEFAULT '',
	frozen INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL
);
INSERT INTO songs (id, source, remote_id, title, artist, added_at)
VALUES ('netease:99:1', 'netease', '99', '旧曲目', '旧歌手', 1700000000);
`)
	if err != nil {
		t.Fatalf("初始化旧库失败: %v", err)
	}
	_ = db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatalf("打开旧 v0 数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// 确认旧数据完好
	song, err := st.Song("netease:99:1")
	if err != nil || song.Title != "旧曲目" {
		t.Fatalf("旧歌曲读取异常: %+v err=%v", song, err)
	}

	// 确认新表已自动创建且可正常读写
	if err := st.SaveLyricCache(LyricCacheEntry{
		SongID:    song.ID,
		PlainText: "风吹过旧时光",
		SyncedLRC: "[00:01.000]风吹过旧时光",
		Source:    "网易云",
		Scope:     string(BindingAuto),
	}); err != nil {
		t.Fatalf("旧库升级后写入 lyric_cache 失败: %v", err)
	}
	if err := st.SetTrackTags(TrackTags{
		SongID:  song.ID,
		Tags:    []string{"怀旧"},
		Summary: "经典老歌",
	}); err != nil {
		t.Fatalf("旧库升级后写入 track_tags 失败: %v", err)
	}
	hits, total, err := st.SearchTracksSemantic(SemanticSearchFilter{Query: "旧时光"})
	if err != nil || total != 1 || len(hits) != 1 || hits[0].Song.ID != song.ID {
		t.Fatalf("旧库升级后语义检索异常: hits=%+v total=%d err=%v", hits, total, err)
	}
}
