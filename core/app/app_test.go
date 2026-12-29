package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type baseFake struct {
	id         source.ID
	caps       source.Capability
	logged     bool
	search     source.SearchPage
	searchErr  error
	resolved   source.Resolved
	resolveErr error
	lyricLines []lyrics.Line
	lyricName  string
	playlists  []source.Playlist
	tracks     []source.Track
	accountErr error
}

func (f *baseFake) ID() source.ID { return f.id }
func (f *baseFake) Name() string  { return string(f.id) }
func (f *baseFake) Mark() string  { return "F" }

// baseFake 代表一个平台音源：账号类测试都需要 CapAccount 才会被遍历。
func (f *baseFake) Caps() source.Capability { return f.caps | source.CapAccount }
func (f *baseFake) LoggedIn() bool          { return f.logged }
func (f *baseFake) User() source.User       { return source.User{LoggedIn: f.logged} }
func (f *baseFake) Account(context.Context) (source.User, error) {
	if f.accountErr != nil {
		return source.User{}, f.accountErr
	}
	return f.User(), nil
}
func (f *baseFake) StartQRLogin(context.Context) (source.QRCode, error) {
	return source.QRCode{}, nil
}
func (f *baseFake) PollQRLogin(context.Context, string) (source.LoginStatus, error) {
	return source.LoginStatus{}, nil
}
func (f *baseFake) Search(context.Context, string, int) (source.SearchPage, error) {
	return f.search, f.searchErr
}
func (f *baseFake) Resolve(context.Context, source.Ref, source.Quality) (source.Resolved, error) {
	return f.resolved, f.resolveErr
}
func (f *baseFake) Lyrics(context.Context, source.Ref) ([]lyrics.Line, string, error) {
	return f.lyricLines, f.lyricName, nil
}
func (f *baseFake) RemotePlaylists(context.Context) ([]source.Playlist, error) {
	return f.playlists, nil
}
func (f *baseFake) PlaylistTracks(context.Context, string) ([]source.Track, error) {
	return f.tracks, nil
}
func (f *baseFake) Session() map[string]string   { return nil }
func (f *baseFake) SetSession(map[string]string) {}
func (f *baseFake) Logout()                      {}

type dailyFake struct {
	*baseFake
	daily []source.Track
}

func (f *dailyFake) DailyRecommendations(context.Context) ([]source.Track, error) {
	return f.daily, nil
}

// refreshFake 在 baseFake 上补一个可配置的续期实现，用来验证启动续期、
// 过期前救援和续期后的登录态落盘。
type refreshFake struct {
	*baseFake
	session    map[string]string
	refreshErr error
	refreshes  int
	accounts   int
	accountFns []error
}

func (f *refreshFake) Session() map[string]string { return f.session }

func (f *refreshFake) RefreshSession(context.Context) error {
	f.refreshes++
	return f.refreshErr
}

func (f *refreshFake) Account(context.Context) (source.User, error) {
	idx := f.accounts
	f.accounts++
	if idx < len(f.accountFns) && f.accountFns[idx] != nil {
		return source.User{}, f.accountFns[idx]
	}
	return source.User{LoggedIn: true}, nil
}

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestPlaylistsDoesNotAutoCreateDaily(t *testing.T) {
	st := openTestStore(t)
	src := &dailyFake{
		baseFake: &baseFake{id: source.NetEase, caps: source.CapDailyRecommendations, logged: true},
		daily:    []source.Track{{Source: source.NetEase, ExternalID: "1", Title: "日推"}},
	}
	svc := New(source.NewRegistry(src), st, nil)

	items, warn, err := svc.Playlists(context.Background())
	if err != nil || warn != nil {
		t.Fatalf("加载歌单失败: err=%v warn=%v", err, warn)
	}
	found := map[string]store.Playlist{}
	for _, p := range items {
		found[p.ID] = p
	}
	if _, ok := found["local-default"]; !ok {
		t.Fatalf("默认本地歌单缺失: %+v", items)
	}
	if _, ok := found[DailyPlaylistID(source.NetEase)]; ok {
		t.Fatalf("不应自动注入每日推荐入口: %+v", items)
	}

	// 手动导入后，每日推荐歌单仍能被识别并正常拉取曲目。
	daily, err := svc.ImportBrowsePlaylist(context.Background(), source.BrowseRef{
		Source: source.NetEase,
		Kind:   source.BrowseDaily,
	}, "")
	if err != nil {
		t.Fatalf("导入每日推荐失败: %v", err)
	}
	if daily.ID != DailyPlaylistID(source.NetEase) || daily.Source != string(source.NetEase) || daily.RemoteID != "daily" || daily.Title != "每日推荐" {
		t.Fatalf("每日推荐歌单字段不符: %+v", daily)
	}
	if !IsDailyPlaylist(daily) {
		t.Fatal("每日推荐歌单应被识别")
	}

	songs, warn, err := svc.PlaylistSongs(context.Background(), daily, false)
	if err != nil || warn != nil || len(songs) != 1 || songs[0].Title != "日推" {
		t.Fatalf("日推曲目不符: %+v err=%v warn=%v", songs, err, warn)
	}
}

func TestSearchPartialFailureKeepsResults(t *testing.T) {
	ok := &baseFake{
		id:     "ok",
		caps:   source.CapSearch,
		search: source.SearchPage{Page: 1, Pages: 2, Candidates: []source.Candidate{{Track: source.Track{Source: "ok", ExternalID: "1", Title: "A"}}}},
	}
	bad := &baseFake{id: "bad", caps: source.CapSearch, searchErr: errors.New("boom")}
	svc := New(source.NewRegistry(ok, bad), nil, nil)

	res, err := svc.Search(context.Background(), "x", 1, "")
	if err != nil || res.Warn == nil || len(res.Candidates) != 1 || res.Pages != 2 {
		t.Fatalf("部分失败结果不符: %+v err=%v", res, err)
	}
	if _, err := svc.Search(context.Background(), "x", 1, "missing"); err == nil {
		t.Fatal("未知音源应报错")
	}
}

func TestResolveMergesAndPersists(t *testing.T) {
	st := openTestStore(t)
	src := &baseFake{
		id:   "fake",
		caps: source.CapSearch,
		resolved: source.Resolved{
			Track:  source.Track{Source: "fake", ExternalID: "42", Page: 1, Title: "标题", Artist: "歌手", Duration: 120},
			Stream: source.Stream{URL: "https://example/a.mp3", Codec: "mp3", Duration: 2 * time.Minute},
		},
	}
	svc := New(source.NewRegistry(src), st, nil)

	song, stream, err := svc.Resolve(context.Background(), store.Song{Source: "fake", RemoteID: "42", Page: 1}, source.QualityAuto)
	if err != nil || stream.URL == "" || song.Title != "标题" || song.Artist != "歌手" {
		t.Fatalf("解析结果不符: song=%+v stream=%+v err=%v", song, stream, err)
	}
	stored, err := st.Song(song.ID)
	if err != nil || stored.Title != "标题" {
		t.Fatalf("解析结果未落库: %+v err=%v", stored, err)
	}
}

func TestPreferencesRoundTrip(t *testing.T) {
	st := openTestStore(t)
	svc := New(nil, st, nil)
	prefs := svc.Preferences()
	if prefs.Volume != 0.8 || prefs.Quality != source.QualityAuto {
		t.Fatalf("默认偏好不符: %+v", prefs)
	}
	svc.SaveVolume(0.5)
	svc.SaveCompDB(2)
	svc.SaveQuality(source.QualityLossless)
	svc.SaveMode(2)
	svc.SavePlayingPlaylist("local-default")

	got := New(nil, st, nil).Preferences()
	if got.Volume != 0.5 || got.CompDB != 2 || got.Quality != source.QualityLossless || got.Mode != 2 || got.PlayingPlaylist != "local-default" {
		t.Fatalf("偏好回读不符: %+v", got)
	}

	// 顺序（播完即停）是第 4 个模式值；越界值忽略，旧版本读到它也能回落默认。
	svc.SaveMode(3)
	if got := New(nil, st, nil).Preferences(); got.Mode != 3 {
		t.Fatalf("mode=3 应能读出，实际 %+v", got)
	}
	if err := st.SetSetting("mode", "4"); err != nil {
		t.Fatalf("写入越界 mode: %v", err)
	}
	if got := New(nil, st, nil).Preferences(); got.Mode != 0 {
		t.Fatalf("越界 mode 应回落到默认列表循环，实际 %d", got.Mode)
	}
}

func TestPreferencesAutoGainAndSongComp(t *testing.T) {
	st := openTestStore(t)
	svc := New(nil, st, nil)
	if svc.Preferences().AutoGain {
		t.Fatal("自动响度均衡默认应关闭")
	}
	svc.SaveAutoGain(true)
	if !New(nil, st, nil).Preferences().AutoGain {
		t.Fatal("自动响度均衡开关未持久化")
	}
	if got := svc.SongCompDB("song-1"); got != 0 {
		t.Fatalf("单曲补偿默认应为 0，实际 %v", got)
	}
	svc.SaveSongCompDB("song-1", -1.5)
	if got := New(nil, st, nil).SongCompDB("song-1"); got != -1.5 {
		t.Fatalf("单曲补偿未持久化，实际 %v", got)
	}
	if got := svc.PlaybackSpeed(); got != 1.0 {
		t.Fatalf("默认倍速应为 1.0，实际 %v", got)
	}
	svc.SaveSpeed(1.25)
	if got := New(nil, st, nil).PlaybackSpeed(); got != 1.25 {
		t.Fatalf("倍速未持久化，实际 %v", got)
	}
	svc.SaveSpeed(3.0)
	if got := New(nil, st, nil).Preferences().Speed; got != 2.0 {
		t.Fatalf("高越界倍速应夹断为 2.0，实际 %v", got)
	}
	svc.SaveSpeed(0.1)
	if got := New(nil, st, nil).Preferences().Speed; got != 0.5 {
		t.Fatalf("低越界倍速应夹断为 0.5，实际 %v", got)
	}
}

func TestPlaylistOpsAndQueueSave(t *testing.T) {
	st := openTestStore(t)
	svc := New(nil, st, nil)
	song := store.Song{Source: "fake", RemoteID: "1", Page: 1, Title: "A"}

	p, err := svc.CreatePlaylistWithSong("测试歌单", song)
	if err != nil {
		t.Fatalf("新建歌单失败: %v", err)
	}
	items, err := st.PlaylistSongs(p.ID)
	if err != nil || len(items) != 1 || items[0].Title != "A" {
		t.Fatalf("歌单曲目不符: %+v err=%v", items, err)
	}
	if err := svc.RemoveSongFromPlaylist(p.ID, items[0].ID); err != nil {
		t.Fatalf("移除歌曲失败: %v", err)
	}
	if err := svc.SaveQueue([]store.Song{song}, 0, 1234); err != nil {
		t.Fatalf("保存队列失败: %v", err)
	}
	q, err := st.LoadQueue()
	if err != nil || len(q.IDs) != 1 || q.Position != 1234 {
		t.Fatalf("队列回读不符: %+v err=%v", q, err)
	}
}

func TestUsersDetectsExpiredSessionAndLogoutFreezes(t *testing.T) {
	st := openTestStore(t)
	remote, err := st.EnsurePlaylist(store.Playlist{
		ID: "fake-fav-1", Source: "fake", Title: "收藏", Kind: "remote", RemoteID: "1",
	})
	if err != nil {
		t.Fatalf("建远端歌单失败: %v", err)
	}
	mix, err := st.CreateMixin("混合", []string{remote.ID})
	if err != nil {
		t.Fatalf("建混合歌单失败: %v", err)
	}
	if err := st.SaveAccount("fake", []byte(`{"token":"x"}`)); err != nil {
		t.Fatalf("保存登录态失败: %v", err)
	}
	src := &baseFake{id: "fake", logged: true, accountErr: source.ErrSessionExpired}
	svc := New(source.NewRegistry(src), st, nil)

	users, expired := svc.Users(context.Background())
	if len(expired) != 1 || expired[0] != "fake" {
		t.Fatalf("应检测到登录过期: expired=%+v", expired)
	}
	if u := users["fake"]; u.LoggedIn {
		t.Fatalf("过期音源不应继续显示已登录: %+v", u)
	}
	if _, err := st.LoadAccount("fake"); err != nil {
		t.Fatalf("检测阶段不应清理账号: %v", err)
	}

	svc.Logout("fake")
	if _, err := st.LoadAccount("fake"); err != store.ErrNotFound {
		t.Fatalf("登出后应清除账号: %v", err)
	}
	got, err := st.Playlist(remote.ID)
	if err != nil || !got.Frozen {
		t.Fatalf("登出后应冻结远端歌单: %+v err=%v", got, err)
	}
	refs, err := st.MixinRefs(mix.ID)
	if err != nil || len(refs) != 1 || refs[0].ID != remote.ID {
		t.Fatalf("登出后混合歌单引用不应丢失: %+v err=%v", refs, err)
	}
}

type memorySession struct {
	*baseFake
	session map[string]string
	sets    int
}

func (m *memorySession) Session() map[string]string {
	out := make(map[string]string, len(m.session))
	for key, value := range m.session {
		out[key] = value
	}
	return out
}

func (m *memorySession) SetSession(cookies map[string]string) {
	m.sets++
	m.session = make(map[string]string, len(cookies))
	for key, value := range cookies {
		m.session[key] = value
	}
}

func TestApplyStoredSessionsSkipsUnchangedLogin(t *testing.T) {
	st := openTestStore(t)
	payload := []byte(`{"MUSIC_U":"token-1"}`)
	if err := st.SaveAccount("netease", payload); err != nil {
		t.Fatalf("保存登录态失败: %v", err)
	}
	src := &memorySession{
		baseFake: &baseFake{id: "netease", logged: true},
		session:  map[string]string{"MUSIC_U": "token-1"},
	}
	svc := New(source.NewRegistry(src), st, nil)

	if got := svc.ApplyStoredSessions(); len(got) != 0 || src.sets != 0 {
		t.Fatalf("相同登录态不应再次写入音源: applied=%v sets=%d", got, src.sets)
	}

	if err := st.SaveAccount("netease", []byte(`{"MUSIC_U":"token-2"}`)); err != nil {
		t.Fatalf("更新登录态失败: %v", err)
	}
	got := svc.ApplyStoredSessions()
	if len(got) != 1 || got[0] != "netease" || src.sets != 1 || src.session["MUSIC_U"] != "token-2" {
		t.Fatalf("登录态变化后应回填: applied=%v sets=%d session=%v", got, src.sets, src.session)
	}
}

func TestRefreshSessionsPersistsRotatedSession(t *testing.T) {
	st := openTestStore(t)
	old := time.Now().Add(-24 * time.Hour).Unix()
	if err := st.SaveAccountAt("fake", []byte(`{"MUSIC_U":"old"}`), old); err != nil {
		t.Fatalf("保存登录态失败: %v", err)
	}
	src := &refreshFake{
		baseFake: &baseFake{id: "fake", logged: true},
		session:  map[string]string{"MUSIC_U": "new"},
	}
	svc := New(source.NewRegistry(src), st, nil)

	refreshed := svc.RefreshSessions(context.Background())
	if len(refreshed) != 1 || refreshed[0] != "fake" {
		t.Fatalf("应续期并记录 fake: %+v", refreshed)
	}
	if src.refreshes != 1 {
		t.Fatalf("应调用一次续期: %d", src.refreshes)
	}
	payload, err := st.LoadAccount("fake")
	if err != nil || !strings.Contains(string(payload), "new") {
		t.Fatalf("续期后的登录态应落盘: %s err=%v", payload, err)
	}
}

func TestRefreshSessionsSkipsFreshSession(t *testing.T) {
	st := openTestStore(t)
	if err := st.SaveAccount("fake", []byte(`{"MUSIC_U":"old"}`)); err != nil {
		t.Fatalf("保存登录态失败: %v", err)
	}
	src := &refreshFake{
		baseFake: &baseFake{id: "fake", logged: true},
		session:  map[string]string{"MUSIC_U": "new"},
	}
	svc := New(source.NewRegistry(src), st, nil)

	if got := svc.RefreshSessions(context.Background()); len(got) != 0 {
		t.Fatalf("刚存过的登录态不应立刻续期: %+v", got)
	}
	if src.refreshes != 0 {
		t.Fatalf("刚存过的登录态不应调用续期: %d", src.refreshes)
	}
}

func TestUsersRefreshesBeforeDeclaringSessionExpired(t *testing.T) {
	st := openTestStore(t)
	if err := st.SaveAccount("fake", []byte(`{"MUSIC_U":"old"}`)); err != nil {
		t.Fatalf("保存登录态失败: %v", err)
	}
	src := &refreshFake{
		baseFake:   &baseFake{id: "fake", logged: true},
		session:    map[string]string{"MUSIC_U": "new"},
		accountFns: []error{source.ErrSessionExpired, nil},
	}
	svc := New(source.NewRegistry(src), st, nil)

	users, expired := svc.Users(context.Background())
	if len(expired) != 0 {
		t.Fatalf("续期成功后不应判定过期: %+v", expired)
	}
	if !users["fake"].LoggedIn {
		t.Fatalf("续期成功后应保持已登录: %+v", users)
	}
	if src.refreshes != 1 {
		t.Fatalf("过期判定前应先续期一次: %d", src.refreshes)
	}
	payload, err := st.LoadAccount("fake")
	if err != nil || !strings.Contains(string(payload), "new") {
		t.Fatalf("救援后的登录态应落盘: %s err=%v", payload, err)
	}
}

func TestUsersKeepsExpiredWhenRefreshRejected(t *testing.T) {
	st := openTestStore(t)
	src := &refreshFake{
		baseFake:   &baseFake{id: "fake", logged: true},
		session:    map[string]string{"MUSIC_U": "new"},
		refreshErr: source.ErrSessionExpired,
		accountFns: []error{source.ErrSessionExpired, source.ErrSessionExpired},
	}
	svc := New(source.NewRegistry(src), st, nil)

	_, expired := svc.Users(context.Background())
	if len(expired) != 1 || expired[0] != "fake" {
		t.Fatalf("续期被拒时应判定过期: %+v", expired)
	}
}

func TestUsersDetectsUnloadableStoredSession(t *testing.T) {
	st := openTestStore(t)
	if err := st.SaveAccount("fake", []byte(`{"token":"x"}`)); err != nil {
		t.Fatalf("保存登录态失败: %v", err)
	}
	svc := New(source.NewRegistry(
		&baseFake{id: "fake", logged: false},
		&baseFake{id: "other", logged: false},
	), st, nil)

	_, expired := svc.Users(context.Background())
	if len(expired) != 1 || expired[0] != "fake" {
		t.Fatalf("库里有账号但装不进音源时应判定过期: %+v", expired)
	}
}

// TestDeletePlaylistCompletely 验证同步歌单、每日推荐和浏览动态歌单都可以删除本地副本（先解锁再删），
// 被混合歌单引用的歌单则拒绝删除，且不能留下半套状态。
func TestDeletePlaylistCompletely(t *testing.T) {
	st := openTestStore(t)
	svc := New(nil, st, nil)

	remote, err := st.EnsurePlaylist(store.Playlist{
		ID: "fake-fav-1", Source: "fake", Title: "收藏", Kind: "remote", RemoteID: "1",
	})
	if err != nil {
		t.Fatalf("建同步歌单失败: %v", err)
	}
	if err := svc.DeletePlaylistCompletely(remote.ID); err != nil {
		t.Fatalf("删除同步歌单失败: %v", err)
	}
	if _, err := st.Playlist(remote.ID); err == nil {
		t.Fatal("同步歌单删除后不应还能读到")
	}

	daily, err := st.EnsurePlaylist(store.Playlist{
		ID: DailyPlaylistID(source.NetEase), Source: string(source.NetEase), Title: "每日推荐", Kind: "remote", RemoteID: "daily",
	})
	if err != nil {
		t.Fatalf("建每日推荐失败: %v", err)
	}
	if err := svc.DeletePlaylistCompletely(daily.ID); err != nil {
		t.Fatalf("每日推荐入口应允许删除: %v", err)
	}
	if _, err := st.Playlist(daily.ID); err == nil {
		t.Fatal("每日推荐删除后不应还能读到")
	}

	browsePl, err := st.EnsurePlaylist(store.Playlist{
		ID: "bilibili-browse-popular", Source: string(source.Bilibili), Title: "综合热门", Kind: "remote", RemoteID: "browse:popular",
	})
	if err != nil {
		t.Fatalf("建浏览动态歌单失败: %v", err)
	}
	if err := svc.DeletePlaylistCompletely(browsePl.ID); err != nil {
		t.Fatalf("浏览动态歌单应允许删除: %v", err)
	}
	if _, err := st.Playlist(browsePl.ID); err == nil {
		t.Fatal("浏览动态歌单删除后不应还能读到")
	}

	remote, err = st.EnsurePlaylist(store.Playlist{
		ID: "fake-fav-2", Source: "fake", Title: "收藏 2", Kind: "remote", RemoteID: "2",
	})
	if err != nil {
		t.Fatalf("建同步歌单失败: %v", err)
	}
	if _, err := st.CreateMixin("混合", []string{remote.ID}); err != nil {
		t.Fatalf("建混合歌单失败: %v", err)
	}
	if err := svc.DeletePlaylistCompletely(remote.ID); err == nil {
		t.Fatal("被混合歌单引用的歌单应拒绝删除")
	}
	p, err := st.Playlist(remote.ID)
	if err != nil || p.Kind != "remote" {
		t.Fatalf("删除失败后不应把歌单解锁成半套状态: %+v err=%v", p, err)
	}
}

func TestResolvePrefersLocalDownload(t *testing.T) {
	st := openTestStore(t)
	remote := source.Stream{URL: "https://example.invalid/remote.flac", Quality: "无损"}
	src := &baseFake{
		id: "fake",
		resolved: source.Resolved{
			Track:  source.Track{Source: "fake", ExternalID: "1", Title: "远程标题"},
			Stream: remote,
		},
	}
	svc := New(source.NewRegistry(src), st, nil)
	song := SongFromTrack(source.Track{Source: "fake", ExternalID: "1", Title: "本地标题", Duration: 120})

	path := filepath.Join(t.TempDir(), "song.flac")
	if err := os.WriteFile(path, []byte("audio"), 0o644); err != nil {
		t.Fatalf("写入临时音频失败: %v", err)
	}
	if err := svc.RecordDownload(song, path, 5, "flac", 2*time.Minute); err != nil {
		t.Fatalf("登记下载失败: %v", err)
	}

	got, stream, err := svc.Resolve(context.Background(), song, source.QualityAuto)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if stream.URL != path || stream.Quality != "本地" || stream.Duration != 2*time.Minute {
		t.Fatalf("应优先本地流: %+v", stream)
	}
	if got.ID != song.ID {
		t.Fatalf("本地解析不应改变歌曲 ID: %s", got.ID)
	}

	svc.SaveLocalFirst(false)
	if _, stream, _ = svc.Resolve(context.Background(), song, source.QualityAuto); stream.URL != remote.URL {
		t.Fatalf("关闭本地优先后应走远程: %+v", stream)
	}

	svc.SaveLocalFirst(true)
	if _, stream, _ = svc.ResolveWithLocal(context.Background(), song, source.QualityAuto, false); stream.URL != remote.URL {
		t.Fatalf("显式禁用本地后应走远程: %+v", stream)
	}

	if err := os.Remove(path); err != nil {
		t.Fatalf("删除临时音频失败: %v", err)
	}
	if _, stream, _ = svc.Resolve(context.Background(), song, source.QualityAuto); stream.URL != remote.URL {
		t.Fatalf("本地文件失效后应回落远程: %+v", stream)
	}

	entries, err := svc.Downloads()
	if err != nil || len(entries) != 1 || entries[0].Song.ID != song.ID {
		t.Fatalf("下载列表不符: %+v err=%v", entries, err)
	}
	if err := svc.DeleteDownload(song.ID); err != nil {
		t.Fatalf("删除下载记录失败: %v", err)
	}
	if entries, _ = svc.Downloads(); len(entries) != 0 {
		t.Fatalf("删除后应为空: %+v", entries)
	}
}

// TestCreatePlaylistWithSongsKeepsOrder 验证批量建单/加歌按传入顺序落库，
// 这条路径由曲库多选「加入歌单」直接使用。
func TestCreatePlaylistWithSongsKeepsOrder(t *testing.T) {
	st := openTestStore(t)
	svc := New(nil, st, nil)
	songs := []store.Song{
		{Source: "bilibili", BVID: "BV1", Page: 1, Title: "A"},
		{Source: "bilibili", BVID: "BV2", Page: 1, Title: "B"},
		{Source: "bilibili", BVID: "BV3", Page: 1, Title: "C"},
	}

	p, err := svc.CreatePlaylistWithSongs("批量建单", songs)
	if err != nil {
		t.Fatalf("批量建单失败: %v", err)
	}
	got, err := st.PlaylistSongs(p.ID)
	if err != nil {
		t.Fatalf("读歌单失败: %v", err)
	}
	if len(got) != len(songs) {
		t.Fatalf("应写入 %d 首，实际 %d", len(songs), len(got))
	}
	for i, want := range songs {
		if got[i].BVID != want.BVID {
			t.Fatalf("第 %d 首顺序不符: %+v", i, got)
		}
	}

	added, err := svc.AddSongsToPlaylist(p.ID, songs[:2])
	if err != nil || added != 2 {
		t.Fatalf("批量加歌失败: added=%d err=%v", added, err)
	}
	if got, _ = st.PlaylistSongs(p.ID); len(got) != 3 {
		t.Fatalf("重复歌曲不应增加条目: %+v", got)
	}
}

func TestRefreshSessionsUsesRefreshMarkerNotAccountUpdatedAt(t *testing.T) {
	st := openTestStore(t)
	now := time.Now().Unix()
	if err := st.SaveAccountAt("fake", []byte(`{"MUSIC_U":"old"}`), now); err != nil {
		t.Fatalf("保存登录态失败: %v", err)
	}
	if err := st.SetSetting(refreshMarkerPrefix+"fake", strconv.FormatInt(now-7*3600, 10)); err != nil {
		t.Fatalf("写入续期标记失败: %v", err)
	}
	src := &refreshFake{
		baseFake: &baseFake{id: "fake", logged: true},
		session:  map[string]string{"MUSIC_U": "new"},
	}
	svc := New(source.NewRegistry(src), st, nil)

	if got := svc.RefreshSessions(context.Background()); len(got) != 1 {
		t.Fatalf("续期标记已过期时应续期: %+v", got)
	}
	if src.refreshes != 1 {
		t.Fatalf("应调用一次续期: %d", src.refreshes)
	}
	if got := st.Setting(refreshMarkerPrefix+"fake", ""); got == "" {
		t.Fatal("续期成功后应更新续期标记")
	}
}

func TestUsersKeepsSessionOnTransientRefreshFailure(t *testing.T) {
	st := openTestStore(t)
	src := &refreshFake{
		baseFake:   &baseFake{id: "fake", logged: true},
		session:    map[string]string{"MUSIC_U": "old"},
		refreshErr: errors.New("network unavailable"),
		accountFns: []error{source.ErrSessionExpired},
	}
	svc := New(source.NewRegistry(src), st, nil)

	_, expired := svc.Users(context.Background())
	if len(expired) != 0 {
		t.Fatalf("续期网络失败不应冻结账号: %+v", expired)
	}
}

func TestPersistSessionsWritesRotatedCookies(t *testing.T) {
	st := openTestStore(t)
	if err := st.SaveAccount("fake", []byte(`{"MUSIC_U":"old"}`)); err != nil {
		t.Fatalf("保存登录态失败: %v", err)
	}
	src := &refreshFake{
		baseFake: &baseFake{id: "fake", logged: true},
		session:  map[string]string{"MUSIC_U": "new"},
	}
	svc := New(source.NewRegistry(src), st, nil)

	svc.PersistSessions()
	payload, err := st.LoadAccount("fake")
	if err != nil || !strings.Contains(string(payload), "new") {
		t.Fatalf("普通请求轮换后的 Cookie 应落盘: %s err=%v", payload, err)
	}
}

type resolveRefreshFake struct {
	*refreshFake
	resolveCalls int
}

func (f *resolveRefreshFake) Resolve(context.Context, source.Ref, source.Quality) (source.Resolved, error) {
	f.resolveCalls++
	if f.resolveCalls == 1 {
		return source.Resolved{}, source.ErrSessionExpired
	}
	return source.Resolved{
		Track:  source.Track{Source: "fake", ExternalID: "1", Title: "song"},
		Stream: source.Stream{URL: "https://example.test/audio"},
	}, nil
}

func TestStreamRefreshesAndRetriesExpiredSession(t *testing.T) {
	st := openTestStore(t)
	if err := st.SaveAccount("fake", []byte(`{"MUSIC_U":"old"}`)); err != nil {
		t.Fatalf("保存登录态失败: %v", err)
	}
	src := &resolveRefreshFake{refreshFake: &refreshFake{
		baseFake: &baseFake{id: "fake", logged: true},
		session:  map[string]string{"MUSIC_U": "new"},
	}}
	svc := New(source.NewRegistry(src), st, nil)

	_, stream, err := svc.Stream(context.Background(), store.Song{
		Source: "fake", RemoteID: "1", Title: "song",
	}, source.QualityLossless)
	if err != nil || stream.URL == "" {
		t.Fatalf("续期后应重试取流: stream=%+v err=%v", stream, err)
	}
	if src.refreshes != 1 || src.resolveCalls != 2 {
		t.Fatalf("应续期一次并重试一次: refreshes=%d resolveCalls=%d", src.refreshes, src.resolveCalls)
	}
	payload, err := st.LoadAccount("fake")
	if err != nil || !strings.Contains(string(payload), "new") {
		t.Fatalf("重试前的续期 Cookie 应落盘: %s err=%v", payload, err)
	}
}

type browseFake struct {
	*baseFake
	pages     map[string]map[int]source.BrowsePage
	browseErr error
	calls     []string
}

func (f *browseFake) BrowseRoots() []source.BrowseEntry { return nil }
func (f *browseFake) TrackProfiles(context.Context, source.Ref) ([]source.BrowseEntry, error) {
	return nil, nil
}
func (f *browseFake) Browse(_ context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
	f.calls = append(f.calls, ref.String()+"#"+strconv.Itoa(page))
	if f.browseErr != nil {
		return source.BrowsePage{}, f.browseErr
	}
	if byPage, ok := f.pages[ref.String()]; ok {
		if p, ok := byPage[page]; ok {
			return p, nil
		}
	}
	return source.BrowsePage{}, nil
}

type writerFake struct {
	*baseFake
	writes int
}

func (f *writerFake) AddToPlaylist(context.Context, string, source.Ref) error {
	f.writes++
	return nil
}

type typedSearchFake struct {
	*baseFake
	res source.TypedSearchResult
	err error
}

func (f *typedSearchFake) SearchTyped(context.Context, string, source.SearchKind, int) (source.TypedSearchResult, error) {
	return f.res, f.err
}

type fmFake struct {
	*baseFake
	tracks []source.Track
	err    error
}

func (f *fmFake) PersonalFM(context.Context) ([]source.Track, error) {
	return f.tracks, f.err
}

func TestBrowsePlaylistHelpers(t *testing.T) {
	if !IsReadOnlyRemoteID("daily") {
		t.Fatal("daily 应被判定为只读远端 ID")
	}
	if !IsReadOnlyRemoteID("browse:popular") || !IsReadOnlyRemoteID("browse:radio:123") {
		t.Fatal("browse: 前缀应被判定为只读远端 ID")
	}
	if IsReadOnlyRemoteID("12345") {
		t.Fatal("普通云端歌单 ID 不应被判定为只读")
	}

	if !IsBrowsePlaylist(store.Playlist{Kind: "remote", RemoteID: "browse:popular"}) {
		t.Fatal("remote + browse: 应识别为浏览歌单")
	}
	if IsBrowsePlaylist(store.Playlist{Kind: "local", RemoteID: "browse:popular"}) {
		t.Fatal("local 歌单不应识别为浏览歌单")
	}
	if IsBrowsePlaylist(store.Playlist{Kind: "remote", RemoteID: "daily"}) {
		t.Fatal("daily 不应识别为 browse: 歌单")
	}

	ref, ok := ParseBrowseRemoteID(string(source.Bilibili), "browse:popular")
	if !ok || ref.Source != source.Bilibili || ref.Kind != source.BrowsePopular || ref.ID != "" {
		t.Fatalf("解析无 ID browse remoteID 失败: ref=%+v ok=%v", ref, ok)
	}
	ref, ok = ParseBrowseRemoteID(string(source.Bilibili), "browse:ranking:0")
	if !ok || ref.Source != source.Bilibili || ref.Kind != source.BrowseRanking || ref.ID != "0" {
		t.Fatalf("解析带 0 ID 的 ranking remoteID 失败: ref=%+v ok=%v", ref, ok)
	}
	ref, ok = ParseBrowseRemoteID(string(source.NetEase), "browse:radio:9876")
	if !ok || ref.Source != source.NetEase || ref.Kind != source.BrowseRadio || ref.ID != "9876" {
		t.Fatalf("解析带 ID browse remoteID 失败: ref=%+v ok=%v", ref, ok)
	}
	for _, bad := range []struct{ src, rid string }{
		{"netease", "daily"},
		{"netease", "browse:"},
		{"netease", "browse:radio:"},
		{"netease", "browse:radio:abc"},
		{"bilibili", "browse:popular:1"},
		{"unknown", "browse:popular"},
	} {
		if got, ok := ParseBrowseRemoteID(bad.src, bad.rid); ok {
			t.Fatalf("非法 remoteID (%s, %s) 不应解析成功: %+v", bad.src, bad.rid, got)
		}
	}
}

func TestImportBrowsePlaylist(t *testing.T) {
	st := openTestStore(t)
	ne := &browseFake{
		baseFake: &baseFake{id: source.NetEase, caps: source.CapBrowse | source.CapDailyRecommendations, logged: true},
		pages: map[string]map[int]source.BrowsePage{
			"netease:radio:100": {
				1: {Title: "晚安电台"},
			},
		},
	}
	bili := &browseFake{
		baseFake: &baseFake{id: source.Bilibili, caps: source.CapBrowse},
		pages: map[string]map[int]source.BrowsePage{
			"bilibili:popular": {
				1: {Title: "综合热门"},
			},
		},
	}
	svc := New(source.NewRegistry(ne, bili), st, nil)

	cases := []struct {
		name     string
		ref      source.BrowseRef
		title    string
		wantID   string
		wantRID  string
		wantName string
	}{
		{
			name:     "daily 默认标题",
			ref:      source.BrowseRef{Source: source.NetEase, Kind: source.BrowseDaily},
			wantID:   "netease-daily",
			wantRID:  "daily",
			wantName: "每日推荐",
		},
		{
			name:     "playlist 雷达或榜单",
			ref:      source.BrowseRef{Source: source.NetEase, Kind: source.BrowsePlaylist, ID: "3778678"},
			title:    "热歌榜",
			wantID:   "netease-pl-3778678",
			wantRID:  "3778678",
			wantName: "热歌榜",
		},
		{
			name:     "radio 回落拉取第一页标题",
			ref:      source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadio, ID: "100"},
			wantID:   "netease-browse-radio-100",
			wantRID:  "browse:radio:100",
			wantName: "晚安电台",
		},
		{
			name:     "user",
			ref:      source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUser, ID: "42"},
			title:    "某 UP 主",
			wantID:   "bilibili-browse-user-42",
			wantRID:  "browse:user:42",
			wantName: "某 UP 主",
		},
		{
			name:     "artist 回落 ref.String",
			ref:      source.BrowseRef{Source: source.NetEase, Kind: source.BrowseArtist, ID: "6452"},
			wantID:   "netease-browse-artist-6452",
			wantRID:  "browse:artist:6452",
			wantName: "netease:artist:6452",
		},
		{
			name:     "user-programs",
			ref:      source.BrowseRef{Source: source.NetEase, Kind: source.BrowseUserPrograms, ID: "99"},
			title:    "主播声音",
			wantID:   "netease-browse-user-programs-99",
			wantRID:  "browse:user-programs:99",
			wantName: "主播声音",
		},
		{
			name:     "ranking",
			ref:      source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRanking, ID: "3"},
			title:    "音乐区排行榜",
			wantID:   "bilibili-browse-ranking-3",
			wantRID:  "browse:ranking:3",
			wantName: "音乐区排行榜",
		},
		{
			name:     "region",
			ref:      source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRegion, ID: "28"},
			title:    "原创音乐",
			wantID:   "bilibili-browse-region-28",
			wantRID:  "browse:region:28",
			wantName: "原创音乐",
		},
		{
			name:     "popular 回落第一页标题",
			ref:      source.BrowseRef{Source: source.Bilibili, Kind: source.BrowsePopular},
			wantID:   "bilibili-browse-popular",
			wantRID:  "browse:popular",
			wantName: "综合热门",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := svc.ImportBrowsePlaylist(context.Background(), tc.ref, tc.title)
			if err != nil {
				t.Fatalf("导入失败: %v", err)
			}
			if p.ID != tc.wantID || p.RemoteID != tc.wantRID || p.Title != tc.wantName || p.Kind != "remote" {
				t.Fatalf("导入结果不符: got=%+v want=(id=%s rid=%s title=%s)", p, tc.wantID, tc.wantRID, tc.wantName)
			}
		})
	}

	rejects := []source.BrowseRef{
		{Source: source.NetEase, Kind: source.BrowseRadios},
		{Source: source.NetEase, Kind: source.BrowseRadar},
		{Source: source.NetEase, Kind: source.BrowseFM},
		{Source: source.NetEase, Kind: source.BrowseToplist},
		{Source: source.Bilibili, Kind: source.BrowseRegions},
		{Source: source.Bilibili, Kind: source.BrowseRegion, ID: "3"},
		{Source: source.NetEase, Kind: source.BrowseRadio, ID: "not-a-number"},
	}
	for _, ref := range rejects {
		if _, err := svc.ImportBrowsePlaylist(context.Background(), ref, "无效"); err == nil {
			t.Fatalf("不可导入页面 %s 应被拒绝", ref.String())
		}
	}
}

func TestPreparePlaylistPopulatesBrowseTracksAndMultiPage(t *testing.T) {
	st := openTestStore(t)
	track := func(id, title string) source.BrowseEntry {
		tr := source.Track{Source: source.Bilibili, ExternalID: id, Title: title}
		return source.BrowseEntry{Title: title, Track: &tr}
	}
	bili := &browseFake{
		baseFake: &baseFake{id: source.Bilibili, caps: source.CapBrowse, logged: false},
		pages: map[string]map[int]source.BrowsePage{
			"bilibili:popular": {
				1: {
					Title:   "综合热门",
					HasMore: true,
					Entries: []source.BrowseEntry{
						{Title: "非曲目入口", Ref: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRanking, ID: "3"}},
						track("BV1", "热门 1"),
						track("BV2", "热门 2"),
					},
				},
				2: {
					Title:   "综合热门",
					HasMore: false,
					Entries: []source.BrowseEntry{
						track("BV3", "热门 3"),
					},
				},
			},
			"bilibili:ranking:3": {
				1: {
					Title:   "音乐榜",
					HasMore: true,
					Entries: func() []source.BrowseEntry {
						out := make([]source.BrowseEntry, 40)
						for i := range out {
							out[i] = track("BV-rank-"+strconv.Itoa(i), "排行 "+strconv.Itoa(i))
						}
						return out
					}(),
				},
				2: {
					Title: "音乐榜",
					Entries: []source.BrowseEntry{
						track("BV-rank-40", "不应拉取的第 41 首"),
					},
				},
			},
		},
	}
	svc := New(source.NewRegistry(bili), st, nil)

	p, err := svc.ImportBrowsePlaylist(context.Background(), source.BrowseRef{
		Source: source.Bilibili,
		Kind:   source.BrowsePopular,
	}, "综合热门")
	if err != nil {
		t.Fatalf("导入热门失败: %v", err)
	}
	songs, warn, err := svc.PlaylistSongs(context.Background(), p, false)
	if err != nil || warn != nil {
		t.Fatalf("拉取热门曲目失败: err=%v warn=%v", err, warn)
	}
	if len(songs) != 3 || songs[0].Title != "热门 1" || songs[2].Title != "热门 3" {
		t.Fatalf("应拉取两页并忽略非曲目条目: %+v", songs)
	}
	if len(bili.calls) != 2 || bili.calls[0] != "bilibili:popular#1" || bili.calls[1] != "bilibili:popular#2" {
		t.Fatalf("调用页码不符: %+v", bili.calls)
	}

	// 已有缓存曲目且未强制刷新时，不应重复请求远端。
	reloaded, err := st.Playlist(p.ID)
	if err != nil || reloaded.Count != 3 {
		t.Fatalf("回读歌单计数不符: %+v err=%v", reloaded, err)
	}
	bili.calls = nil
	if _, warn, err := svc.PlaylistSongs(context.Background(), reloaded, false); err != nil || warn != nil {
		t.Fatalf("复用缓存失败: err=%v warn=%v", err, warn)
	}
	if len(bili.calls) != 0 {
		t.Fatalf("未强制刷新时不应重复请求 Browse: %+v", bili.calls)
	}

	// 混合歌单引用 browse: 歌单时，未登录也应能刷新。
	mix, err := st.CreateMixin("发现合集", []string{p.ID})
	if err != nil {
		t.Fatalf("建混合歌单失败: %v", err)
	}
	if _, warn := svc.PreparePlaylist(context.Background(), mix, false); warn != nil {
		t.Fatalf("混合歌单刷新 browse 引用失败: %v", warn)
	}
	if len(bili.calls) != 2 {
		t.Fatalf("混合歌单应刷新引用的 browse 歌单: %+v", bili.calls)
	}

	// 第一页已满 40 首时，即使 HasMore=true 也不再补拉第二页。
	bili.calls = nil
	rankPl, err := svc.ImportBrowsePlaylist(context.Background(), source.BrowseRef{
		Source: source.Bilibili,
		Kind:   source.BrowseRanking,
		ID:     "3",
	}, "音乐榜")
	if err != nil {
		t.Fatalf("导入排行榜失败: %v", err)
	}
	rankSongs, warn, err := svc.PlaylistSongs(context.Background(), rankPl, false)
	if err != nil || warn != nil || len(rankSongs) != 40 {
		t.Fatalf("满 40 首时应止于第一页: len=%d err=%v warn=%v", len(rankSongs), err, warn)
	}
	if len(bili.calls) != 1 || bili.calls[0] != "bilibili:ranking:3#1" {
		t.Fatalf("满 40 首不应请求第二页: %+v", bili.calls)
	}
}

func TestCloudPlaylistsAndAddRejectReadOnlyRemoteID(t *testing.T) {
	src := &writerFake{
		baseFake: &baseFake{
			id:     source.NetEase,
			caps:   source.CapPlaylistWrite,
			logged: true,
			playlists: []source.Playlist{
				{ID: "netease-pl-1", Source: source.NetEase, RemoteID: "1", Title: "我喜欢的音乐"},
				{ID: "netease-daily", Source: source.NetEase, RemoteID: "daily", Title: "每日推荐"},
				{ID: "netease-browse-radio-9", Source: source.NetEase, RemoteID: "browse:radio:9", Title: "电台"},
			},
		},
	}
	svc := New(source.NewRegistry(src), nil, nil)

	lists, err := svc.CloudPlaylists(context.Background(), source.NetEase)
	if err != nil {
		t.Fatalf("读取可写云端歌单失败: %v", err)
	}
	if len(lists) != 1 || lists[0].RemoteID != "1" {
		t.Fatalf("应过滤只读动态歌单: %+v", lists)
	}

	song := store.Song{Source: string(source.NetEase), RemoteID: "100", Title: "歌"}
	if err := svc.AddToCloudPlaylist(context.Background(), song, "daily"); err == nil {
		t.Fatal("写入 daily 应报错")
	}
	if err := svc.AddToCloudPlaylist(context.Background(), song, "browse:radio:9"); err == nil {
		t.Fatal("写入 browse: 歌单应报错")
	}
	if src.writes != 0 {
		t.Fatalf("只读校验拦截前不应调用写入接口: writes=%d", src.writes)
	}
	if err := svc.AddToCloudPlaylist(context.Background(), song, "1"); err != nil || src.writes != 1 {
		t.Fatalf("写入普通云端歌单应成功: err=%v writes=%d", err, src.writes)
	}
}

func TestCloudPlaylistsExcludesReadOnlyWhileRemoteFoldersKeepsAll(t *testing.T) {
	biliSrc := &writerFake{
		baseFake: &baseFake{
			id:     source.Bilibili,
			caps:   source.CapRemotePlaylists | source.CapPlaylistWrite,
			logged: true,
			playlists: []source.Playlist{
				{ID: "bili-fav-1001", Source: source.Bilibili, RemoteID: "1001", Title: "自建收藏夹", Count: 10},
				{ID: "bili-fav-2002", Source: source.Bilibili, RemoteID: "2002", Title: "订阅他人收藏夹", Count: 20, ReadOnly: true},
				{ID: "bili-season-60-3003", Source: source.Bilibili, RemoteID: "season:60:3003", Title: "订阅合集", Count: 15, ReadOnly: true},
				{ID: "bili-series-60-4004", Source: source.Bilibili, RemoteID: "series:60:4004", Title: "视频系列", Count: 8},
				{ID: "bili-watchlater", Source: source.Bilibili, RemoteID: "watchlater", Title: "稍后再看", Count: 0, ReadOnly: true},
			},
		},
	}
	st := openTestStore(t)
	svc := New(source.NewRegistry(biliSrc), st, nil)

	// CloudPlaylists 仅返回自建可写收藏夹，排除订阅收藏夹、合集、系列与稍后再看。
	writable, err := svc.CloudPlaylists(context.Background(), source.Bilibili)
	if err != nil {
		t.Fatalf("CloudPlaylists 失败: %v", err)
	}
	if len(writable) != 1 || writable[0].ID != "bili-fav-1001" {
		t.Fatalf("CloudPlaylists 应只返回自建收藏夹，实际 %+v", writable)
	}

	// RemoteFolders 仍完整返回所有只读列表供导入。
	folders, err := svc.RemoteFolders(context.Background(), source.Bilibili)
	if err != nil {
		t.Fatalf("RemoteFolders 失败: %v", err)
	}
	if len(folders) != 5 {
		t.Fatalf("RemoteFolders 应完整返回 5 个列表供导入，实际 %d: %+v", len(folders), folders)
	}

	// IsReadOnlyRemoteID 保持原语义（不拦截 import_remote 导入合集与稍后再看），
	// IsNonWritableRemoteID 额外覆盖 season:/series:/watchlater。
	for _, rid := range []string{"season:60:3003", "series:60:4004", "watchlater"} {
		if IsReadOnlyRemoteID(rid) {
			t.Fatalf("IsReadOnlyRemoteID(%q) 应为 false 以允许 import_remote 导入", rid)
		}
		if !IsNonWritableRemoteID(rid) {
			t.Fatalf("IsNonWritableRemoteID(%q) 应为 true", rid)
		}
	}

	song := store.Song{Source: string(source.Bilibili), RemoteID: "BV17x411w7KC", Title: "视频"}
	for _, rid := range []string{"season:60:3003", "series:60:4004", "watchlater"} {
		if err := svc.AddToCloudPlaylist(context.Background(), song, rid); err == nil {
			t.Fatalf("AddToCloudPlaylist(%q) 应被拒绝", rid)
		}
	}
	if biliSrc.writes != 0 {
		t.Fatalf("不可写校验拦截前不应调用写入接口: writes=%d", biliSrc.writes)
	}
	if err := svc.AddToCloudPlaylist(context.Background(), song, "1001"); err != nil || biliSrc.writes != 1 {
		t.Fatalf("写入自建收藏夹应成功: err=%v writes=%d", err, biliSrc.writes)
	}
}

func TestSearchTyped(t *testing.T) {
	okSrc := &typedSearchFake{
		baseFake: &baseFake{id: source.NetEase, caps: source.CapSearch},
		res: source.TypedSearchResult{
			Entries: []source.BrowseEntry{
				{Title: "声音 1", Ref: source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadio, ID: "10"}},
			},
			HasMore: true,
		},
	}
	badSrc := &typedSearchFake{
		baseFake: &baseFake{id: source.Bilibili, caps: source.CapSearch},
		err:      errors.New("timeout"),
	}
	plainSrc := &baseFake{id: "plain", caps: source.CapSearch}
	svc := New(source.NewRegistry(okSrc, badSrc, plainSrc), nil, nil)

	got, err := svc.SearchTyped(context.Background(), "播客", source.SearchRadios, 1, "")
	if err != nil || got.Warn == nil || !got.HasMore || len(got.Entries) != 1 || got.Entries[0].Title != "声音 1" {
		t.Fatalf("部分失败结果不符: %+v err=%v", got, err)
	}

	single, err := svc.SearchTyped(context.Background(), "播客", source.SearchRadios, 1, source.NetEase)
	if err != nil || single.Warn != nil || !single.HasMore || len(single.Entries) != 1 {
		t.Fatalf("单源结果不符: %+v err=%v", single, err)
	}

	if _, err := svc.SearchTyped(context.Background(), "播客", source.SearchRadios, 1, "plain"); err == nil {
		t.Fatal("不支持 TypedSearcher 的音源应报错")
	}
	if _, err := svc.SearchTyped(context.Background(), "播客", source.SearchRadios, 1, "missing"); err == nil {
		t.Fatal("未知音源应报错")
	}
	if _, err := svc.SearchTyped(context.Background(), "播客", source.SearchRadios, 1, source.Bilibili); err == nil {
		t.Fatal("指定源失败时应返回错误")
	}
}

func TestPersonalFM(t *testing.T) {
	plain := &baseFake{id: source.Bilibili}
	fmSrc := &fmFake{
		baseFake: &baseFake{id: source.NetEase, logged: true},
		tracks: []source.Track{
			{Source: source.NetEase, ExternalID: "101", Title: "漫游 1", Artist: "歌手 A", Duration: 210},
			{Source: source.NetEase, ExternalID: "102", Title: "漫游 2", Artist: "歌手 B", Duration: 180},
		},
	}
	svc := New(source.NewRegistry(plain, fmSrc), nil, nil)

	// id 为空时自动回落到首个实现 FMProvider 的音源。
	songs, err := svc.PersonalFM(context.Background(), "")
	if err != nil || len(songs) != 2 || songs[0].Title != "漫游 1" || songs[1].ID != "netease:102:1" {
		t.Fatalf("默认私人 FM 结果不符: %+v err=%v", songs, err)
	}

	songs, err = svc.PersonalFM(context.Background(), source.NetEase)
	if err != nil || len(songs) != 2 {
		t.Fatalf("指定音源私人 FM 结果不符: %+v err=%v", songs, err)
	}

	if _, err := svc.PersonalFM(context.Background(), source.Bilibili); err == nil {
		t.Fatal("不支持私人 FM 的音源应报错")
	}
	if _, err := svc.PersonalFM(context.Background(), "missing"); err == nil {
		t.Fatal("未知音源应报错")
	}

	fmSrc.err = source.ErrSessionExpired
	if _, err := svc.PersonalFM(context.Background(), source.NetEase); !errors.Is(err, source.ErrSessionExpired) {
		t.Fatalf("应透传底层错误: %v", err)
	}
}

func TestPartCountPropagationInSongFromTrackAndMergeResolved(t *testing.T) {
	song := SongFromTrack(source.Track{
		Source:     source.Bilibili,
		ExternalID: "BV1part",
		Page:       1,
		PartCount:  5,
		Title:      "多 P 视频",
		Artist:     "UP",
	})
	if song.PartCount != 5 {
		t.Fatalf("SongFromTrack PartCount = %d, want 5", song.PartCount)
	}

	// MergeResolved 在新 PartCount <= 0 时保留原值。
	kept := MergeResolved(song, source.Track{Title: "新标题", PartCount: 0})
	if kept.PartCount != 5 || kept.Title != "新标题" {
		t.Fatalf("MergeResolved 应保留正 PartCount: %+v", kept)
	}

	// MergeResolved 在新 PartCount > 0 时更新。
	updated := MergeResolved(kept, source.Track{PartCount: 8})
	if updated.PartCount != 8 {
		t.Fatalf("MergeResolved 应更新为 8，实际 %d", updated.PartCount)
	}
}
