package tui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sheyiyuan/zero-beat/core/app"
	corecontrol "github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/daemon"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type fakeTUIFeedbackSource struct {
	mu        sync.Mutex
	loggedIn  bool
	fmTracks  []source.Track
	liked     map[string]bool
	likeCalls []struct {
		id   string
		like bool
	}
	trashCalls []struct {
		id  string
		sec int
	}
	likeErr      error
	trashErr     error
	likeStatusFn func() (map[string]bool, error)
}

func newFakeTUIFeedbackSource(fmTracks ...source.Track) *fakeTUIFeedbackSource {
	return &fakeTUIFeedbackSource{
		loggedIn: true,
		fmTracks: fmTracks,
		liked:    map[string]bool{},
	}
}

func (f *fakeTUIFeedbackSource) ID() source.ID { return source.NetEase }
func (f *fakeTUIFeedbackSource) Name() string  { return "网易云音乐" }
func (f *fakeTUIFeedbackSource) Mark() string  { return "网" }
func (f *fakeTUIFeedbackSource) Caps() source.Capability {
	return source.CapSearch | source.CapAccount | source.CapBrowse
}
func (f *fakeTUIFeedbackSource) LoggedIn() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loggedIn
}
func (f *fakeTUIFeedbackSource) User() source.User {
	if !f.LoggedIn() {
		return source.User{}
	}
	return source.User{ID: "u1", Name: "社老师", LoggedIn: true}
}
func (f *fakeTUIFeedbackSource) Account(context.Context) (source.User, error) { return f.User(), nil }
func (f *fakeTUIFeedbackSource) SetSession(map[string]string)                 {}
func (f *fakeTUIFeedbackSource) Session() map[string]string                   { return nil }
func (f *fakeTUIFeedbackSource) StartQRLogin(context.Context) (source.QRCode, error) {
	return source.QRCode{}, nil
}
func (f *fakeTUIFeedbackSource) PollQRLogin(context.Context, string) (source.LoginStatus, error) {
	return source.LoginStatus{}, nil
}
func (f *fakeTUIFeedbackSource) Logout() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loggedIn = false
}
func (f *fakeTUIFeedbackSource) Search(context.Context, string, int) (source.SearchPage, error) {
	return source.SearchPage{}, nil
}
func (f *fakeTUIFeedbackSource) Resolve(_ context.Context, ref source.Ref, _ source.Quality) (source.Resolved, error) {
	return source.Resolved{
		Track: source.Track{
			Source:     ref.Source,
			ExternalID: ref.ExternalID,
			Page:       max(1, ref.Page),
			Title:      "FM-" + ref.ExternalID,
			Artist:     "歌手",
			Duration:   180,
		},
		Stream: source.Stream{
			URL:      "http://example.invalid/" + ref.ExternalID + ".mp3",
			Codec:    "mp3",
			Duration: 3 * time.Minute,
			Quality:  "high",
		},
	}, nil
}
func (f *fakeTUIFeedbackSource) Lyrics(context.Context, source.Ref) ([]lyrics.Line, string, error) {
	return nil, "", nil
}
func (f *fakeTUIFeedbackSource) RemotePlaylists(context.Context) ([]source.Playlist, error) {
	return nil, nil
}
func (f *fakeTUIFeedbackSource) PlaylistTracks(context.Context, string) ([]source.Track, error) {
	return nil, nil
}
func (f *fakeTUIFeedbackSource) ParseTarget(string, int) (source.Ref, bool, error) {
	return source.Ref{}, false, nil
}

func (f *fakeTUIFeedbackSource) PersonalFM(context.Context) ([]source.Track, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.loggedIn {
		return nil, errors.New("请先登录网易云音乐")
	}
	return append([]source.Track(nil), f.fmTracks...), nil
}

func (f *fakeTUIFeedbackSource) LikeTrack(_ context.Context, ref source.Ref, like bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.loggedIn {
		return errors.New("请先登录网易云音乐")
	}
	if strings.HasPrefix(ref.ExternalID, "program:") {
		return errors.New("网易云播客节目不支持红心喜欢")
	}
	if f.likeErr != nil {
		return f.likeErr
	}
	f.likeCalls = append(f.likeCalls, struct {
		id   string
		like bool
	}{id: ref.ExternalID, like: like})
	if like {
		f.liked[ref.ExternalID] = true
	} else {
		delete(f.liked, ref.ExternalID)
	}
	return nil
}

func (f *fakeTUIFeedbackSource) LikedTrackIDs(context.Context) (map[string]bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.likeStatusFn != nil {
		return f.likeStatusFn()
	}
	out := make(map[string]bool, len(f.liked))
	for k, v := range f.liked {
		out[k] = v
	}
	return out, nil
}

func (f *fakeTUIFeedbackSource) TrashFMTrack(_ context.Context, ref source.Ref, playedSeconds int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.loggedIn {
		return errors.New("请先登录网易云音乐")
	}
	if strings.HasPrefix(ref.ExternalID, "program:") {
		return errors.New("网易云播客节目不支持私人 FM 不喜欢")
	}
	if f.trashErr != nil {
		return f.trashErr
	}
	f.trashCalls = append(f.trashCalls, struct {
		id  string
		sec int
	}{id: ref.ExternalID, sec: playedSeconds})
	return nil
}

func runSingleCmd(m *Model, cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			if sub == nil {
				continue
			}
			if subMsg := sub(); subMsg != nil {
				_, _ = m.Update(subMsg)
			}
		}
		return nil
	}
	_, next := m.Update(msg)
	return next
}

func TestFeedbackLikeToggleAndErrors(t *testing.T) {
	ne := newFakeTUIFeedbackSource()
	bili := &testDaemonSource{id: source.Bilibili}
	reg := source.NewRegistry(ne, bili)
	m := New(reg, nil, nil, nil)
	m.width, m.height = 120, 30

	song := store.NormalizeSong(store.Song{
		Source:   string(source.NetEase),
		RemoteID: "1001",
		Title:    "夜航星",
		Artist:   "不才",
		Duration: 240,
	})
	m.current = &song
	m.view = viewLyrics

	// 1. 按 * 触发红心喜欢
	_, cmd := m.Update(keyPress("*", '*'))
	if cmd == nil {
		t.Fatal("按 * 应返回红心喜欢命令")
	}
	runSingleCmd(m, cmd)
	if !m.isSongLiked(song) {
		t.Fatal("红心喜欢成功后应写入 likedCache")
	}
	if m.note.isErr || !strings.Contains(m.note.text, "已红心喜欢：夜航星") {
		t.Fatalf("红心喜欢提示异常: %+v", m.note)
	}
	meta, _, _ := m.nowPlayingMeta()
	if !strings.Contains(meta, "♥") {
		t.Fatalf("已红心曲目底栏应包含 ♥，实际 %q", meta)
	}

	// 2. 再按 * 触发取消红心
	_, cmd = m.Update(keyPress("*", '*'))
	runSingleCmd(m, cmd)
	if m.isSongLiked(song) {
		t.Fatal("取消红心后 likedCache 应为 false")
	}
	if m.note.isErr || !strings.Contains(m.note.text, "已取消红心：夜航星") {
		t.Fatalf("取消红心提示异常: %+v", m.note)
	}
	meta, _, _ = m.nowPlayingMeta()
	if strings.Contains(meta, "♥") {
		t.Fatalf("取消红心后底栏不应再含 ♥，实际 %q", meta)
	}

	// 3. 播客节目 / B 站 / 未登录均优雅报错
	podcast := store.NormalizeSong(store.Song{
		Source:   string(source.NetEase),
		RemoteID: "program:77",
		Title:    "某播客",
	})
	m.current = &podcast
	_, cmd = m.Update(keyPress("*", '*'))
	runSingleCmd(m, cmd)
	if !m.note.isErr || !strings.Contains(m.note.text, "播客") {
		t.Fatalf("播客红心应返回优雅错误提示，实际 %+v", m.note)
	}

	biliSong := store.NormalizeSong(store.Song{
		Source:   string(source.Bilibili),
		RemoteID: "BV1abc",
		Title:    "B站视频",
	})
	m.current = &biliSong
	_, cmd = m.Update(keyPress("*", '*'))
	runSingleCmd(m, cmd)
	if !m.note.isErr || !strings.Contains(m.note.text, "不支持") {
		t.Fatalf("B 站曲目红心应返回不支持提示，实际 %+v", m.note)
	}

	ne.Logout()
	m.current = &song
	_, cmd = m.Update(keyPress("*", '*'))
	runSingleCmd(m, cmd)
	if !m.note.isErr || !strings.Contains(m.note.text, "登录") {
		t.Fatalf("未登录红心应返回登录提示，实际 %+v", m.note)
	}
}

func TestFeedbackFMTrashSkipAndBrowseFMNonCurrent(t *testing.T) {
	t1 := source.Track{Source: source.NetEase, ExternalID: "2001", Title: "FM曲一", Artist: "甲", Duration: 180}
	t2 := source.Track{Source: source.NetEase, ExternalID: "2002", Title: "FM曲二", Artist: "乙", Duration: 190}
	ne := newFakeTUIFeedbackSource(t1, t2)
	reg := source.NewRegistry(ne)
	m := New(reg, nil, nil, nil)
	m.width, m.height = 120, 30

	s1 := app.SongFromTrack(t1)
	s2 := app.SongFromTrack(t2)

	// 1. 收到 personalFMMsg 后进入 FM 模式，底栏展示「私人漫游」
	_, _ = m.Update(personalFMMsg{source: source.NetEase, songs: []store.Song{s1, s2}})
	if m.fmSource != string(source.NetEase) {
		t.Fatalf("personalFMMsg 后 fmSource=%q, want netease", m.fmSource)
	}
	meta, _, _ := m.nowPlayingMeta()
	if !strings.Contains(meta, "私人漫游") {
		t.Fatalf("FM 模式下底栏应展示「私人漫游」，实际 %q", meta)
	}
	if _, _, ok := m.modeZone(); !ok {
		t.Fatal("FM 模式下 modeZone 仍应有效")
	}
	if _, _, ok := m.qualityZone(); !ok {
		t.Fatal("FM 模式下 qualityZone 仍应有效")
	}

	// 2. 在 BrowseFM 选中非当前曲目 s2 按 ! -> 仅标记不喜欢、不打断当前曲目 s1
	m.view = viewDiscover
	m.discover = &browseState{
		ref: source.BrowseRef{Source: source.NetEase, Kind: source.BrowseFM},
		result: source.BrowsePage{
			Title: "私人漫游 FM",
			Entries: []source.BrowseEntry{
				{Title: t1.Title, Track: &t1},
				{Title: t2.Title, Track: &t2},
			},
		},
		cursor: 1,
	}
	m.current = &s1
	_, cmd := m.Update(keyPress("!", '!'))
	runSingleCmd(m, cmd)
	if m.note.isErr || m.note.text != "已标记不喜欢" {
		t.Fatalf("非当前 FM 曲目不喜欢提示异常: %+v", m.note)
	}
	if m.current == nil || m.current.ID != s1.ID {
		t.Fatalf("标记非当前曲目不应切歌，当前=%+v", m.current)
	}

	// 3. 在队列/常规视图按 ! -> 对当前曲目 s1 移出并跳过到 s2
	m.view = viewLibrary
	m.queue = []store.Song{s1, s2}
	m.queueIdx = 0
	m.current = &s1
	m.position = 15 * time.Second
	_, cmd = m.Update(keyPress("!", '!'))
	runSingleCmd(m, cmd)
	if m.note.isErr || m.note.text != "已移出私人漫游并跳过" {
		t.Fatalf("当前曲目不喜欢提示异常: %+v", m.note)
	}
	if len(m.queue) != 1 || m.queue[0].ID != s2.ID {
		t.Fatalf("s1 应已从队列移除并剩余 s2，实际 queue=%+v", m.queue)
	}

	// 4. 远端失败时不修改队列也不切歌
	ne.trashErr = errors.New("网络异常")
	m.queue = []store.Song{s1, s2}
	m.queueIdx = 0
	m.current = &s1
	_, cmd = m.Update(keyPress("!", '!'))
	runSingleCmd(m, cmd)
	if !m.note.isErr || !strings.Contains(m.note.text, "网络异常") {
		t.Fatalf("trash 失败应提示错误: %+v", m.note)
	}
	if len(m.queue) != 2 || m.current.ID != s1.ID {
		t.Fatalf("trash 失败不应改动队列或切歌: queue=%d cur=%+v", len(m.queue), m.current)
	}

	// 5. 切出 FM（加载普通歌单队列）后清除 fmSource
	m.loadQueue([]store.Song{s2}, 0)
	if m.fmSource != "" {
		t.Fatalf("loadQueue 后 fmSource 应清空，实际 %q", m.fmSource)
	}
	meta, _, _ = m.nowPlayingMeta()
	if strings.Contains(meta, "私人漫游") {
		t.Fatalf("退出 FM 后底栏不应再含「私人漫游」，实际 %q", meta)
	}
}

func menuLabels(m *Model) []string {
	if m.menu == nil {
		return nil
	}
	out := make([]string, 0, len(m.menu.items))
	for _, it := range m.menu.items {
		out = append(out, it.label)
	}
	return out
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func TestFeedbackContextMenusPaletteAndHelp(t *testing.T) {
	ne := newFakeTUIFeedbackSource()
	bili := &testDaemonSource{id: source.Bilibili}
	reg := source.NewRegistry(ne, bili)
	m := New(reg, nil, nil, nil)
	m.width, m.height = 120, 30

	neSong := store.NormalizeSong(store.Song{Source: string(source.NetEase), RemoteID: "3001", Title: "云单曲"})
	neSong2 := store.NormalizeSong(store.Song{Source: string(source.NetEase), RemoteID: "3002", Title: "云单曲2"})
	podcast := store.NormalizeSong(store.Song{Source: string(source.NetEase), RemoteID: "program:88", Title: "播客"})
	biliSong := store.NormalizeSong(store.Song{Source: string(source.Bilibili), RemoteID: "BV1xyz", Title: "B站视频"})
	m.songs = []store.Song{neSong, neSong2, podcast, biliSong}
	m.current = &neSong

	// 1. 普通模式网易云歌曲：显示「红心喜欢」，不显示私人漫游不喜欢
	_, _ = m.openSongMenu(hitZone{target: hitLibrarySong, index: 0}, 10, 10)
	labels := menuLabels(m)
	if !containsString(labels, "红心喜欢") {
		t.Fatalf("网易云歌曲菜单缺少「红心喜欢」: %v", labels)
	}
	if containsString(labels, "不喜欢并跳过（私人漫游）") || containsString(labels, "不喜欢（移出私人漫游）") {
		t.Fatalf("非 FM 模式下不应显示私人漫游不喜欢: %v", labels)
	}

	// 2. 已红心 + FM 模式当前曲目：显示「取消红心」与「不喜欢并跳过（私人漫游）」
	m.setSongLiked(neSong, true)
	m.fmSource = string(source.NetEase)
	_, _ = m.openSongMenu(hitZone{target: hitLibrarySong, index: 0}, 10, 10)
	labels = menuLabels(m)
	if !containsString(labels, "取消红心") || !containsString(labels, "不喜欢并跳过（私人漫游）") {
		t.Fatalf("FM 当前已红心曲目菜单不符: %v", labels)
	}

	// 3. FM 模式下曲库中的非当前曲目：不显示私人漫游不喜欢
	_, _ = m.openSongMenu(hitZone{target: hitLibrarySong, index: 1}, 10, 10)
	labels = menuLabels(m)
	if !containsString(labels, "红心喜欢") || containsString(labels, "不喜欢并跳过（私人漫游）") || containsString(labels, "不喜欢（移出私人漫游）") {
		t.Fatalf("非当前曲库曲目菜单不应显示私人漫游不喜欢: %v", labels)
	}

	// 4. 播客与 B 站曲目不显示红心或 FM 不喜欢
	for _, idx := range []int{2, 3} {
		_, _ = m.openSongMenu(hitZone{target: hitLibrarySong, index: idx}, 10, 10)
		labels = menuLabels(m)
		if containsString(labels, "红心喜欢") || containsString(labels, "取消红心") || containsString(labels, "不喜欢并跳过（私人漫游）") {
			t.Fatalf("idx=%d 不应显示红心或 FM 不喜欢: %v", idx, labels)
		}
	}

	// 5. BrowseFM 浮层右键菜单：非当前曲目显示「不喜欢（移出私人漫游）」，当前曲目显示「不喜欢并跳过（私人漫游）」
	m.fmSource = ""
	m.browse = &browseState{ref: source.BrowseRef{Source: source.NetEase, Kind: source.BrowseFM}}
	_, _ = m.openBrowseSongMenu(neSong2, 1, 10, 10, true)
	labels = menuLabels(m)
	if !containsString(labels, "红心喜欢") || !containsString(labels, "不喜欢（移出私人漫游）") {
		t.Fatalf("BrowseFM 非当前曲目菜单不符: %v", labels)
	}
	_, _ = m.openBrowseSongMenu(neSong, 0, 10, 10, true)
	labels = menuLabels(m)
	if !containsString(labels, "取消红心") || !containsString(labels, "不喜欢并跳过（私人漫游）") {
		t.Fatalf("BrowseFM 当前曲目菜单不符: %v", labels)
	}
	m.browse = nil

	// 6. 歌词页右键菜单：FM 模式下含红心和不喜欢并跳过；B 站曲目不含
	m.fmSource = string(source.NetEase)
	m.openLyricsMenu(-1, 10, 10)
	labels = menuLabels(m)
	if !containsString(labels, "取消红心") || !containsString(labels, "不喜欢并跳过（私人漫游）") {
		t.Fatalf("FM 歌词菜单不符: %v", labels)
	}
	m.current = &biliSong
	m.openLyricsMenu(-1, 10, 10)
	labels = menuLabels(m)
	if containsString(labels, "红心喜欢") || containsString(labels, "不喜欢并跳过（私人漫游）") {
		t.Fatalf("B 站曲目歌词菜单不应含红心或 FM 不喜欢: %v", labels)
	}

	// 7. 仅支持反馈的曲目显示命令面板操作。
	for _, it := range m.paletteItems() {
		if it.action == palLikeTrack || it.action == palFMTrash {
			t.Fatalf("不支持反馈的曲目不应显示 %q", it.label)
		}
	}
	m.current = &neSong
	palLabels := make([]string, 0)
	for _, it := range m.paletteItems() {
		palLabels = append(palLabels, it.label)
	}
	for _, want := range []string{"开启私人漫游 FM", "红心喜欢 / 取消红心当前曲目", "私人漫游：不喜欢并跳过"} {
		if !containsString(palLabels, want) {
			t.Fatalf("命令面板缺少 %q: %v", want, palLabels)
		}
	}
	helpText := ansi.Strip(strings.Join(m.helpLines(100), "\n"))
	if !strings.Contains(helpText, "红心喜欢") || !strings.Contains(helpText, "不喜欢并跳过") {
		t.Fatalf("帮助页缺少红心/FM不喜欢说明:\n%s", helpText)
	}
}

func TestFeedbackLiveDaemonIntegration(t *testing.T) {
	dir := t.TempDir()
	eng := newTestDaemonEngine()
	t1 := source.Track{Source: source.NetEase, ExternalID: "4001", Title: "漫游曲A", Artist: "歌手A", Duration: 180}
	t2 := source.Track{Source: source.NetEase, ExternalID: "4002", Title: "漫游曲B", Artist: "歌手B", Duration: 190}
	ne := newFakeTUIFeedbackSource(t1, t2)
	reg := source.NewRegistry(ne)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	d, err := daemon.New(ctx, daemon.Options{
		DataDir:      dir,
		Engine:       eng,
		Sources:      reg,
		DisableTray:  true,
		DisableMPRIS: true,
	})
	if err != nil {
		t.Fatalf("daemon.New: %v", err)
	}
	runErr := make(chan error, 1)
	go func() { runErr <- d.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		_ = d.Close()
		select {
		case <-runErr:
		case <-time.After(3 * time.Second):
		}
	})

	client := NewDaemonClient(dir)
	t.Cleanup(client.Close)
	m := NewDaemonModel(reg, nil, nil, client)
	m.width, m.height = 120, 30

	// 1. 通过 DaemonClient 启动 FM
	rpcCtx, rpcCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer rpcCancel()
	if err := client.StartFM(rpcCtx, source.NetEase); err != nil {
		t.Fatalf("StartFM: %v", err)
	}

	// 等待 daemon 起播第一首 FM 曲目
	deadline := time.Now().Add(5 * time.Second)
	var snap daemonSnapshotMsg
	for time.Now().Before(deadline) {
		snap = client.FetchSnapshot(rpcCtx)
		if snap.err == nil && snap.state.Current != nil && snap.state.FMSource == "netease" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if snap.err != nil || snap.state.Current == nil || snap.state.FMSource != "netease" {
		t.Fatalf("FetchSnapshot 未同步到 FM 状态: err=%v state=%+v", snap.err, snap.state)
	}

	// 应用快照并执行异步 like_status 刷新
	cmd := m.applyDaemonSnapshot(snap)
	if m.fmSource != "netease" {
		t.Fatalf("applyDaemonSnapshot 后 fmSource=%q, want netease", m.fmSource)
	}
	if meta, _, _ := m.nowPlayingMeta(); !strings.Contains(meta, "私人漫游") {
		t.Fatalf("Daemon FM 模式底栏缺少「私人漫游」: %q", meta)
	}
	// 运行批处理里非阻塞的 like_status 命令
	if cmd != nil {
		// 直接调用 refreshLikeStatusCmd 验证 player.like_status RPC
		runSingleCmd(m, m.refreshLikeStatusCmd(*m.current))
	}
	if m.isSongLiked(*m.current) {
		t.Fatal("初始曲目应为未红心状态")
	}

	// 2. 通过按键 * 调用 player.like (like=true)
	m.view = viewLyrics
	_, likeCmd := m.Update(keyPress("*", '*'))
	runSingleCmd(m, likeCmd)
	if m.note.isErr || !strings.Contains(m.note.text, "已红心喜欢") {
		t.Fatalf("Daemon player.like(true) 失败: %+v", m.note)
	}
	if !m.isSongLiked(*m.current) {
		t.Fatal("Daemon player.like(true) 后本地 likedCache 应更新为 true")
	}
	if meta, _, _ := m.nowPlayingMeta(); !strings.Contains(meta, "♥") {
		t.Fatalf("Daemon 红心后底栏应显示 ♥: %q", meta)
	}

	// 3. 再次验证 player.like_status 返回 liked=true
	stRes, err := client.LikeStatus(rpcCtx, nil)
	if err != nil || !stRes.Supported || !stRes.Liked {
		t.Fatalf("Daemon player.like_status 应返回 liked=true: res=%+v err=%v", stRes, err)
	}

	// 4. 再次按 * 调用 player.like (like=false)
	_, unlikeCmd := m.Update(keyPress("*", '*'))
	runSingleCmd(m, unlikeCmd)
	if m.note.isErr || !strings.Contains(m.note.text, "已取消红心") || m.isSongLiked(*m.current) {
		t.Fatalf("Daemon player.like(false) 异常: note=%+v liked=%v", m.note, m.isSongLiked(*m.current))
	}

	// 5. 按 ! 调用 player.fm_trash (skip=true)，验证移出 4001 并切到 4002
	_, trashCmd := m.Update(keyPress("!", '!'))
	runSingleCmd(m, trashCmd)
	if m.note.isErr || m.note.text != "已移出私人漫游并跳过" {
		t.Fatalf("Daemon player.fm_trash 提示异常: %+v", m.note)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap = client.FetchSnapshot(rpcCtx)
		if snap.err == nil && snap.state.Current != nil && snap.state.Current.RemoteID == "4002" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if snap.state.Current == nil || snap.state.Current.RemoteID != "4002" {
		t.Fatalf("player.fm_trash 后应自动切到 4002，实际 current=%+v", snap.state.Current)
	}

	// 6. 验证事件推送携带 fm_source="" 时清除 m.fmSource
	_ = m.applyDaemonEvent(daemonEventMsg{event: corecontrol.Event{
		Type: "playback.state",
		Data: json.RawMessage(`{"state":"playing","position_ms":0,"duration_ms":1000,"playlist_id":"p1","fm_source":""}`),
	}})
	if m.fmSource != "" {
		t.Fatalf("收到 fm_source=\"\" 事件后应清空 fmSource，实际 %q", m.fmSource)
	}
}
