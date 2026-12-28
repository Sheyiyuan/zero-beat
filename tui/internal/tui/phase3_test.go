package tui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/daemon"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type phase3SourceFake struct {
	*browseSourceFake
	roots     []source.BrowseEntry
	typedFn   func(context.Context, string, source.SearchKind, int) (source.TypedSearchResult, error)
	fmFn      func(context.Context) ([]source.Track, error)
	playlists []source.Playlist
	loggedIn  bool
	writeCap  bool
	searchCap bool
}

func (s *phase3SourceFake) Caps() source.Capability {
	c := s.browseSourceFake.Caps()
	if s.searchCap {
		c |= source.CapSearch
	}
	if s.writeCap {
		c |= source.CapPlaylistWrite | source.CapRemotePlaylists
	}
	return c
}

func (s *phase3SourceFake) LoggedIn() bool { return s.loggedIn }

func (s *phase3SourceFake) BrowseRoots() []source.BrowseEntry { return s.roots }

func (s *phase3SourceFake) SearchTyped(ctx context.Context, keyword string, kind source.SearchKind, page int) (source.TypedSearchResult, error) {
	if s.typedFn != nil {
		return s.typedFn(ctx, keyword, kind, page)
	}
	return source.TypedSearchResult{}, nil
}

func (s *phase3SourceFake) PersonalFM(ctx context.Context) ([]source.Track, error) {
	if s.fmFn != nil {
		return s.fmFn(ctx)
	}
	return nil, nil
}

func (s *phase3SourceFake) RemotePlaylists(context.Context) ([]source.Playlist, error) {
	return s.playlists, nil
}

func (s *phase3SourceFake) AddToPlaylist(context.Context, string, source.Ref) error { return nil }

func (s *phase3SourceFake) Resolve(_ context.Context, ref source.Ref, _ source.Quality) (source.Resolved, error) {
	return source.Resolved{
		Track: source.Track{
			Source:     ref.Source,
			ExternalID: ref.ExternalID,
			Page:       max(1, ref.Page),
			Title:      "resolved-" + ref.ExternalID,
			Duration:   180,
		},
		Stream: source.Stream{
			URL:      "http://example.invalid/audio.mp3",
			Codec:    "mp3",
			Duration: 3 * time.Minute,
			Quality:  "high",
		},
	}, nil
}

func newPhase3TestModel(t *testing.T, sources ...source.Source) (*Model, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "zero.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m := New(source.NewRegistry(sources...), st, nil, nil)
	m.width, m.height = 100, 30
	return m, st
}

func TestBrowsePlayPageImportFMAndMouseDoubleClick(t *testing.T) {
	fmCalls := 0
	neSrc := &phase3SourceFake{
		browseSourceFake: &browseSourceFake{
			contentSource: &contentSource{fakeSource: &fakeSource{id: source.NetEase, name: "网易云", mark: "网"}},
		},
		fmFn: func(context.Context) ([]source.Track, error) {
			fmCalls++
			return []source.Track{
				{Source: source.NetEase, ExternalID: "901", Page: 1, Title: "漫游曲1", Artist: "歌手A"},
				{Source: source.NetEase, ExternalID: "902", Page: 1, Title: "漫游曲2", Artist: "歌手B"},
			}, nil
		},
	}
	biliSrc := &phase3SourceFake{
		browseSourceFake: &browseSourceFake{
			contentSource: &contentSource{fakeSource: &fakeSource{id: source.Bilibili, name: "哔哩哔哩", mark: "B"}},
		},
	}
	t1 := source.Track{Source: source.Bilibili, ExternalID: "BV1", Page: 1, Title: "热榜曲1", Artist: "UP1"}
	t2 := source.Track{Source: source.Bilibili, ExternalID: "BV2", Page: 1, Title: "热榜曲2", Artist: "UP2"}
	t3 := source.Track{Source: source.Bilibili, ExternalID: "BV3", Page: 1, Title: "热榜曲3", Artist: "UP3"}
	biliSrc.browseFn = func(_ context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
		return source.BrowsePage{
			Title: "B 站音乐排行榜",
			Page:  page,
			Entries: []source.BrowseEntry{
				{Title: t1.Title, Subtitle: t1.Artist, Track: &t1},
				{Title: t2.Title, Subtitle: t2.Artist, Track: &t2},
				{Title: t3.Title, Subtitle: t3.Artist, Track: &t3},
			},
		}, nil
	}
	neSrc.browseFn = func(_ context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
		fmTrack := source.Track{Source: source.NetEase, ExternalID: "901", Page: 1, Title: "漫游曲1", Artist: "歌手A"}
		return source.BrowsePage{
			Title:   "私人漫游 FM",
			Page:    page,
			Entries: []source.BrowseEntry{{Title: fmTrack.Title, Subtitle: fmTrack.Artist, Track: &fmTrack}},
		}, nil
	}

	m, st := newPhase3TestModel(t, neSrc, biliSrc)

	// 1. 打开可导入页面，验证底部提示和 S 加入曲库。
	rankRef := source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRanking, ID: "3"}
	m.Update(m.openBrowse(rankRef)())
	footer := strings.Join(m.browseLines(), "\n")
	if !strings.Contains(footer, "S 加入曲库") || !strings.Contains(footer, "p 播放整页") {
		t.Fatalf("可导入排行榜页缺少按键提示:\n%s", footer)
	}
	importCmd := contentText(m, "S")
	if importCmd == nil {
		t.Fatal("按 S 应触发加入曲库命令")
	}
	_, refreshCmd := m.Update(importCmd())
	if refreshCmd == nil {
		t.Fatal("加入曲库成功后应刷新曲库歌单")
	}
	m.Update(refreshCmd())
	if !strings.Contains(m.note.text, "已加入曲库") {
		t.Fatalf("加入曲库后状态提示异常: %q", m.note.text)
	}
	pls, err := st.ListPlaylists()
	if err != nil || len(pls) == 0 || pls[0].RemoteID != "browse:ranking:3" {
		t.Fatalf("曲库中未找到导入的动态歌单: %+v, %v", pls, err)
	}

	// 2. 选中第 2 首按 Enter：整页 3 首入队且从第 2 首起播。
	contentKey(m, tea.Key{Code: tea.KeyDown})
	playCmd := contentKey(m, tea.Key{Code: tea.KeyEnter})
	if playCmd == nil || m.browse != nil || len(m.queue) != 3 || m.queueIdx != 1 || m.queue[1].RemoteID != "BV2" {
		t.Fatalf("按 Enter 未以整页作为队列上下文播放: len=%d idx=%d queue=%+v", len(m.queue), m.queueIdx, m.queue)
	}

	// 3. 重新打开排行榜页，按 p 播放整页（从第 1 首起播）。
	m.Update(m.openBrowse(rankRef)())
	contentKey(m, tea.Key{Code: tea.KeyDown})
	playAllCmd := contentText(m, "p")
	if playAllCmd == nil || m.browse != nil || len(m.queue) != 3 || m.queueIdx != 0 || m.queue[0].RemoteID != "BV1" {
		t.Fatalf("按 p 未从首曲播放整页: len=%d idx=%d", len(m.queue), m.queueIdx)
	}

	// 4. 鼠标双击浏览行触发进入/播放。
	m.Update(m.openBrowse(rankRef)())
	lines := m.browseLines()
	left, top, _, _, ok := overlayBoxBounds(lines, m.width, m.height)
	if !ok {
		t.Fatal("overlayBoxBounds failed")
	}
	click := tea.MouseClickMsg{X: left + 3, Y: top + 3 + 2, Button: tea.MouseLeft}
	_, cmd1 := m.Update(click)
	if cmd1 != nil || m.browse == nil || m.browse.cursor != 2 {
		t.Fatalf("单击应只移动光标: browse=%+v", m.browse)
	}
	_, cmd2 := m.Update(click)
	if cmd2 == nil || m.browse != nil || m.queueIdx != 2 || m.queue[2].RemoteID != "BV3" {
		t.Fatalf("双击浏览行未触发播放: browse=%+v idx=%d", m.browse, m.queueIdx)
	}

	// 5. BrowseFM 页面：验证提示、p 触发 PersonalFM、r 换一批。
	fmRef := source.BrowseRef{Source: source.NetEase, Kind: source.BrowseFM}
	m.Update(m.openBrowse(fmRef)())
	fmView := strings.Join(m.browseLines(), "\n")
	if !strings.Contains(fmView, "开启漫游") || !strings.Contains(fmView, "换一批") || strings.Contains(fmView, "S 加入曲库") {
		t.Fatalf("FM 页提示异常:\n%s", fmView)
	}
	if refreshFM := contentText(m, "r"); refreshFM == nil {
		t.Fatal("FM 页按 r 应刷新下一批")
	} else {
		m.Update(refreshFM())
	}
	fmCmd := contentText(m, "p")
	if fmCmd == nil {
		t.Fatal("FM 页按 p 应触发 PersonalFM")
	}
	_, playFMCmd := m.Update(fmCmd())
	if fmCalls != 1 || playFMCmd == nil || m.browse != nil || len(m.queue) != 2 || m.queue[0].RemoteID != "901" {
		t.Fatalf("PersonalFM 执行结果异常: calls=%d len=%d queue=%+v", fmCalls, len(m.queue), m.queue)
	}
}

func TestTypedSearchCycleAndDispatch(t *testing.T) {
	var gotKind source.SearchKind
	radioRef := source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadio, ID: "777"}
	progTrack := source.Track{Source: source.NetEase, ExternalID: "program:888", Page: 1, Title: "深夜声音", Artist: "主播甲", Duration: 180}

	neSrc := &phase3SourceFake{
		browseSourceFake: &browseSourceFake{
			contentSource: &contentSource{fakeSource: &fakeSource{id: source.NetEase, name: "网易云", mark: "网"}},
		},
		searchCap: true,
		typedFn: func(_ context.Context, keyword string, kind source.SearchKind, page int) (source.TypedSearchResult, error) {
			gotKind = kind
			if kind == source.SearchRadios {
				return source.TypedSearchResult{
					Entries: []source.BrowseEntry{{Title: "深夜播客", Subtitle: "主播甲 · 12 期", Ref: radioRef}},
					HasMore: true,
				}, nil
			}
			return source.TypedSearchResult{
				Entries: []source.BrowseEntry{{Title: progTrack.Title, Subtitle: "主播甲", Track: &progTrack}},
			}, nil
		},
	}
	neSrc.browseFn = func(_ context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
		return source.BrowsePage{Title: "深夜播客", Page: page}, nil
	}
	// 纯 B 站源不实现 TypedSearcher。
	biliSrc := &fakeSource{id: source.Bilibili, name: "哔哩哔哩", mark: "B"}

	m, _ := newPhase3TestModel(t, neSrc, biliSrc)
	m.openSourceSearch()
	m.searchEditing = false
	m.searchKeyword = "深夜"

	// 初始为歌曲，渲染 [歌曲]。
	if m.activeSearchKind() != source.SearchTracks || !strings.Contains(m.View().Content, "[歌曲]") {
		t.Fatalf("初始搜索类型应为歌曲:\n%s", m.View().Content)
	}

	// ctrl+g 切换到播客并自动触发 SearchTyped(SearchRadios)。
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	if m.activeSearchKind() != source.SearchRadios || cmd == nil {
		t.Fatalf("ctrl+g 未切换到播客: kind=%s cmd=%v", m.activeSearchKind(), cmd)
	}
	m.Update(cmd())
	if gotKind != source.SearchRadios || len(m.searchTypedEntries) != 1 || !strings.Contains(m.View().Content, "[播客]") {
		t.Fatalf("播客搜索结果异常: gotKind=%s entries=%+v", gotKind, m.searchTypedEntries)
	}

	// 播客行按 Enter 打开对应电台的 Browse 浮层。
	openCmd := contentKey(m, tea.Key{Code: tea.KeyEnter})
	if openCmd == nil || m.browse == nil || m.browse.ref != radioRef {
		t.Fatalf("播客搜索结果按 Enter 未打开电台浮层: %+v", m.browse)
	}
	m.closeBrowse()

	// 再按 ctrl+g 切换到声音并搜索，按 Enter 播放声音单集。
	_, cmd = m.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	if m.activeSearchKind() != source.SearchPrograms || cmd == nil {
		t.Fatalf("ctrl+g 未切换到声音: kind=%s", m.activeSearchKind())
	}
	m.Update(cmd())
	if gotKind != source.SearchPrograms || len(m.searchTypedEntries) != 1 || !strings.Contains(m.View().Content, "[声音]") {
		t.Fatalf("声音搜索结果异常: gotKind=%s entries=%+v", gotKind, m.searchTypedEntries)
	}
	playCmd := contentKey(m, tea.Key{Code: tea.KeyEnter})
	if playCmd == nil || len(m.queue) == 0 || m.queue[m.queueIdx].RemoteID != "program:888" {
		t.Fatalf("声音搜索结果按 Enter 未播放节目: queue=%+v", m.queue)
	}

	// 切源到 B 站时自动重置为歌曲，且再按 ctrl+g 保持歌曲。
	m.searchSource = source.NetEase
	m.searchKind = source.SearchRadios
	m.searchKeyword = ""
	contentText(m, "s")
	if m.searchSource != source.Bilibili || m.activeSearchKind() != source.SearchTracks {
		t.Fatalf("切到 B 站未重置为歌曲: source=%s kind=%s", m.searchSource, m.activeSearchKind())
	}
	_, cmd = m.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	if cmd != nil || m.activeSearchKind() != source.SearchTracks {
		t.Fatalf("B 站源不应允许切换非歌曲搜索: kind=%s", m.activeSearchKind())
	}
}

func TestPlaylistPickerFiltersReadOnlyAndNetEaseProgram(t *testing.T) {
	neSrc := &phase3SourceFake{
		browseSourceFake: &browseSourceFake{
			contentSource: &contentSource{fakeSource: &fakeSource{id: source.NetEase, name: "网易云", mark: "网"}},
		},
		loggedIn: true,
		writeCap: true,
		playlists: []source.Playlist{
			{ID: "ne-daily", Source: source.NetEase, RemoteID: "daily", Title: "每日推荐"},
			{ID: "ne-browse", Source: source.NetEase, RemoteID: "browse:popular", Title: "热门榜单"},
			{ID: "ne-writable", Source: source.NetEase, RemoteID: "123456", Title: "我的云端歌单"},
		},
	}
	m, _ := newPhase3TestModel(t, neSrc)
	m.playlists = []store.Playlist{
		{ID: "local-1", Title: "本地歌单", Kind: "local"},
		{ID: "ne-daily", Title: "每日推荐", Kind: "remote", Source: string(source.NetEase), RemoteID: "daily"},
		{ID: "ne-browse", Title: "排行榜", Kind: "remote", Source: string(source.NetEase), RemoteID: "browse:ranking:3"},
		{ID: "ne-cloud", Title: "已导入云端", Kind: "remote", Source: string(source.NetEase), RemoteID: "654321"},
	}

	// 常规网易云歌曲：只读远端（daily / browse:*）必须被过滤，可写云端保留。
	song := store.Song{ID: "netease:100:1", Source: string(source.NetEase), RemoteID: "100", Page: 1, Title: "普通歌曲"}
	cmd := m.openAddSongPicker(song)
	if cmd == nil {
		t.Fatal("普通歌曲应拉取云端歌单")
	}
	for _, item := range m.picker.items {
		if item.RemoteID == "daily" || strings.HasPrefix(item.RemoteID, "browse:") {
			t.Fatalf("localTargets 未过滤只读远端歌单: %+v", item)
		}
	}
	m.Update(cmd())
	foundWritable := false
	for _, item := range m.picker.items {
		if item.RemoteID == "daily" || strings.HasPrefix(item.RemoteID, "browse:") {
			t.Fatalf("targetRemotesMsg 未过滤只读远端歌单: %+v", item)
		}
		if item.RemoteID == "123456" {
			foundWritable = true
		}
	}
	if !foundWritable {
		t.Fatalf("可写云端歌单缺失: %+v", m.picker.items)
	}

	// 网易云声音节目（program:*）：必须隐藏全部网易云云端歌单且不发远端请求。
	program := store.Song{ID: "netease:program:999:1", Source: string(source.NetEase), RemoteID: "program:999", Page: 1, Title: "播客节目"}
	if cmd := m.openAddSongPicker(program); cmd != nil {
		t.Fatal("网易云声音节目不应拉取云端歌单")
	}
	for _, item := range m.picker.items {
		if item.Cloud {
			t.Fatalf("网易云声音节目不应显示云端歌单: %+v", item)
		}
	}
}

func TestDaemonClientImportBrowseStartFMAndTypedSearch(t *testing.T) {
	dir := t.TempDir()

	neTrack := source.Track{Source: source.NetEase, ExternalID: "501", Page: 1, Title: "FM曲目", Artist: "歌手"}
	neSrc := &phase3SourceFake{
		browseSourceFake: &browseSourceFake{
			contentSource: &contentSource{fakeSource: &fakeSource{id: source.NetEase, name: "网易云", mark: "网"}},
		},
		searchCap: true,
		typedFn: func(_ context.Context, keyword string, kind source.SearchKind, page int) (source.TypedSearchResult, error) {
			return source.TypedSearchResult{
				Entries: []source.BrowseEntry{{
					Title:    "播客:" + keyword,
					Subtitle: "电台",
					Cover:    "https://example.invalid/r.jpg",
					Ref:      source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadio, ID: "321"},
				}},
				HasMore: true,
			}, nil
		},
		fmFn: func(context.Context) ([]source.Track, error) {
			return []source.Track{neTrack}, nil
		},
	}
	neSrc.browseFn = func(_ context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
		return source.BrowsePage{
			Title:   "每日推荐",
			Page:    page,
			Entries: []source.BrowseEntry{{Title: neTrack.Title, Track: &neTrack}},
		}, nil
	}
	biliTrack := source.Track{Source: source.Bilibili, ExternalID: "BVrank1", Page: 1, Title: "热榜1", Artist: "UP"}
	biliSrc := &phase3SourceFake{
		browseSourceFake: &browseSourceFake{
			contentSource: &contentSource{fakeSource: &fakeSource{id: source.Bilibili, name: "哔哩哔哩", mark: "B"}},
		},
	}
	biliSrc.browseFn = func(_ context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
		return source.BrowsePage{
			Title:   "B 站音乐排行榜",
			Page:    page,
			Entries: []source.BrowseEntry{{Title: biliTrack.Title, Track: &biliTrack}},
		}, nil
	}

	reg := source.NewRegistry(neSrc, biliSrc)
	eng := newTestDaemonEngine()
	ctx, cancel := context.WithCancel(context.Background())
	d, err := daemon.New(ctx, daemon.Options{
		DataDir:      dir,
		Version:      "test",
		Engine:       eng,
		Sources:      reg,
		DisableTray:  true,
		DisableMPRIS: true,
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = d.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		_ = d.Close()
		<-done
	})

	client := NewDaemonClient(dir)
	defer client.Close()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := client.Call(ctx, "core.info", nil, nil); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 1. ImportBrowse
	imported, err := client.ImportBrowse(ctx, source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRanking, ID: "3"}, "音乐热榜")
	if err != nil || imported.RemoteID != "browse:ranking:3" || imported.Title != "音乐热榜" {
		t.Fatalf("ImportBrowse = %+v, %v", imported, err)
	}

	// 2. StartFM
	if err := client.StartFM(ctx, source.NetEase); err != nil {
		t.Fatalf("StartFM: %v", err)
	}

	// 3. Typed SearchQuery (kind="radio")
	res, err := client.SearchQuery(ctx, "夜谈", source.NetEase, source.SearchRadios, 1)
	if err != nil || res.Kind != "radio" || len(res.Entries) != 1 || res.Entries[0].BrowseRef == nil || res.Entries[0].BrowseRef.ID != "321" || res.Entries[0].Cover != "https://example.invalid/r.jpg" {
		t.Fatalf("SearchQuery(radio) = %+v, %v", res, err)
	}
}

func TestOpenBilibiliVideoURLAndMenu(t *testing.T) {
	biliSong := store.Song{ID: "bili:BV1xx411c7mD:2", Source: string(source.Bilibili), RemoteID: "BV1xx411c7mD", Page: 2, Title: "测试视频"}
	neSong := store.Song{ID: "netease:123", Source: string(source.NetEase), RemoteID: "123", Title: "网易云曲目"}
	neProg := store.Song{ID: "netease:program:987:1", Source: string(source.NetEase), RemoteID: "program:987", Title: "网易云播客"}
	localSong := store.Song{ID: "local:/tmp/demo.flac:1", Source: "local", RemoteID: "/tmp/demo.flac", Title: "本地无损"}
	unknownSong := store.Song{ID: "unknown:1", Source: "unknown", Title: "无来源"}

	if got, ok := bilibiliVideoURL(biliSong, 45); !ok || got != "https://www.bilibili.com/video/BV1xx411c7mD?p=2&t=45" {
		t.Fatalf("bilibiliVideoURL(bili) = %q, %v", got, ok)
	}
	if _, ok := bilibiliVideoURL(neSong, 10); ok {
		t.Fatal("网易云曲目不应生成 B 站视频链接")
	}

	m, _ := newPhase3TestModel(t)
	m.current = &biliSong
	m.position = 45 * time.Second

	var opened []string
	prev := openExternalURL
	openExternalURL = func(raw string) error {
		opened = append(opened, raw)
		return nil
	}
	t.Cleanup(func() { openExternalURL = prev })

	var revealed []string
	prevReveal := revealLocalFile
	revealLocalFile = func(path string) error {
		revealed = append(revealed, path)
		return nil
	}
	t.Cleanup(func() { revealLocalFile = prevReveal })

	_ = m.openBilibiliVideo(biliSong)
	if len(opened) != 1 || opened[0] != "https://www.bilibili.com/video/BV1xx411c7mD?p=2&t=45" {
		t.Fatalf("openBilibiliVideo 打开链接异常: %v", opened)
	}
	_ = m.openInSource(neSong)
	_ = m.openInSource(neProg)
	if len(opened) != 3 || opened[1] != "https://music.163.com/#/song?id=123" || opened[2] != "https://music.163.com/#/program?id=987" {
		t.Fatalf("openInSource 网易云链接异常: %v", opened)
	}
	_ = m.openInSource(localSong)
	if len(revealed) != 1 || revealed[0] != "/tmp/demo.flac" {
		t.Fatalf("openInSource 本地文件定位异常: %v", revealed)
	}

	hasOpenSource := func(song store.Song) bool {
		for _, item := range m.contentMenuItems(song) {
			if item.act == actOpenSource {
				return true
			}
		}
		return false
	}
	if !hasOpenSource(biliSong) || !hasOpenSource(neSong) || !hasOpenSource(neProg) || !hasOpenSource(localSong) {
		t.Fatal("B 站 / 网易云 / 本地歌曲右键菜单均应包含「在来源打开」")
	}
	if hasOpenSource(unknownSong) {
		t.Fatal("无来源歌曲菜单不应包含「在来源打开」")
	}
}
