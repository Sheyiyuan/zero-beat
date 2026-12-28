package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sheyiyuan/zero-beat/core/daemon"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

func TestAliasDisplayEditorSaveClearAndLocalSearch(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	pl, err := st.CreatePlaylist("测试歌单")
	if err != nil {
		t.Fatal(err)
	}
	song := store.NormalizeSong(store.Song{
		Source:   string(source.Bilibili),
		RemoteID: "BV1alias00001",
		BVID:     "BV1alias00001",
		Page:     1,
		Title:    "【Hi-Res无损】稻香 - 周杰伦 (4K修复版)",
		Artist:   "搬运UP",
		Album:    "魔杰座",
		Duration: 223,
	})
	if err := st.AddSongToPlaylist(pl.ID, song); err != nil {
		t.Fatal(err)
	}

	m := New(source.NewRegistry(&fakeSource{id: source.Bilibili, name: "哔哩哔哩", mark: "B"}), st, nil, nil)
	m.width, m.height = 100, 28
	m.playlists = []store.Playlist{pl}
	m.playlistIdx = 0
	m.songs = []store.Song{song}
	m.queue = []store.Song{song}
	m.queueIdx = 0
	cur := song
	m.current = &cur
	m.libraryFocus = focusSongs

	// 1. 从歌曲右键菜单进入「设置歌名别名」。
	_, _ = m.openSongMenu(hitZone{target: hitLibrarySong, index: 0}, 10, 10)
	if !menuHasAct(m.menu, actEditAlias) {
		t.Fatalf("歌曲菜单应包含「设置歌名别名」: %+v", m.menu.items)
	}
	_, _ = m.runMenuAction(*m.menu, menuItem{act: actEditAlias})
	m.menu = nil
	if m.aliasEdit == nil {
		t.Fatal("触发 actEditAlias 后应打开别名编辑浮层")
	}
	if !m.textInputFocused() {
		t.Fatal("别名编辑浮层打开时 textInputFocused 应为 true")
	}
	modalView := ansi.Strip(m.View().Content)
	if !strings.Contains(modalView, "设置歌名别名") || !strings.Contains(modalView, "原标题："+song.Title) {
		t.Fatalf("别名编辑浮层应展示标题与原标题:\n%s", modalView)
	}

	// 2. 通过粘贴输入别名并按 Enter 保存。
	m.Update(tea.PasteMsg{Content: "稻香"})
	if m.aliasEdit.input != "稻香" {
		t.Fatalf("别名输入应为「稻香」，实际 %q", m.aliasEdit.input)
	}
	_, _ = m.Update(keyPress("", tea.KeyEnter))
	if m.aliasEdit != nil {
		t.Fatal("保存后应关闭别名编辑浮层")
	}
	if got := st.CustomTitle(song.ID); got != "稻香" {
		t.Fatalf("数据库中的别名 = %q，期望「稻香」", got)
	}
	if m.current.DisplayTitle() != "稻香" || m.songs[0].DisplayTitle() != "稻香" || m.queue[0].DisplayTitle() != "稻香" {
		t.Fatalf("内存状态未刷新别名: cur=%q song=%q queue=%q", m.current.DisplayTitle(), m.songs[0].DisplayTitle(), m.queue[0].DisplayTitle())
	}

	// 3. 验证曲库、队列、底栏、窗口标题、歌词底栏、歌曲菜单的展示与原标题可见性。
	if got := m.windowTitle(); got != "zero · 稻香" {
		t.Fatalf("windowTitle = %q，期望 zero · 稻香", got)
	}
	if got := m.nowPlayingTitle(); !strings.Contains(got, "稻香") || strings.Contains(got, "4K修复版") {
		t.Fatalf("底栏应优先展示别名: %q", got)
	}
	libView := ansi.Strip(m.View().Content)
	if !strings.Contains(libView, "稻香") {
		t.Fatalf("曲库页应展示别名:\n%s", libView)
	}

	m.view = viewQueue
	queueView := ansi.Strip(m.View().Content)
	if !strings.Contains(queueView, "稻香") {
		t.Fatalf("队列页应展示别名:\n%s", queueView)
	}

	m.view = viewLyrics
	m.lyricLines = []lyrics.Line{{StartMS: 0, Text: "对这个世界如果你有太多的抱怨"}}
	m.lyricSource = "LRCLIB"
	lyricsView := ansi.Strip(m.View().Content)
	if !strings.Contains(lyricsView, "原标题：") || !strings.Contains(lyricsView, "稻香") {
		t.Fatalf("歌词页应展示别名并保留原标题提示:\n%s", lyricsView)
	}

	m.view = viewLibrary
	_, _ = m.openSongMenu(hitZone{target: hitLibrarySong, index: 0}, 10, 10)
	menuView := ansi.Strip(strings.Join(m.menuLines(), "\n"))
	if !strings.Contains(menuView, "歌曲 · 稻香") || !strings.Contains(menuView, "原标题：") {
		t.Fatalf("歌曲菜单应展示别名标题与原标题:\n%s", menuView)
	}
	m.menu = nil

	// 4. 本地搜索支持命中歌名别名。
	if !songMatches(m.songs[0], "稻香") {
		t.Fatal("songMatches 应命中歌名别名")
	}

	// 5. 再次打开别名编辑器应预填当前别名；Ctrl+U 清空并 Enter 清除别名。
	m.openAliasEditor(m.songs[0])
	if m.aliasEdit == nil || m.aliasEdit.input != "稻香" {
		t.Fatalf("重新打开别名编辑应预填当前别名: %+v", m.aliasEdit)
	}
	_, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: 'u', Mod: tea.ModCtrl}))
	_, _ = m.Update(keyPress("", tea.KeyEnter))
	if got := st.CustomTitle(song.ID); got != "" {
		t.Fatalf("空输入提交后应清除别名，实际 %q", got)
	}
	if m.current.DisplayTitle() != song.Title || m.songs[0].DisplayTitle() != song.Title {
		t.Fatalf("清除别名后应恢复原标题: cur=%q song=%q", m.current.DisplayTitle(), m.songs[0].DisplayTitle())
	}
}

func TestAliasEditInDaemonClientModeCallsRPC(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	dir := t.TempDir()
	daemonCtx, daemonCancel := context.WithCancel(ctx)
	defer daemonCancel()

	d, err := daemon.New(daemonCtx, daemon.Options{
		DataDir:      dir,
		Version:      "1.0.0-tui-alias-test",
		DisableAudio: true,
		DisableTray:  true,
		DisableMPRIS: true,
	})
	if err != nil {
		t.Fatalf("daemon.New: %v", err)
	}
	song := store.NormalizeSong(store.Song{
		Source:   string(source.Bilibili),
		RemoteID: "BV1dmn000001",
		BVID:     "BV1dmn000001",
		Page:     1,
		Title:    "【搬运】超长原始标题",
		Artist:   "UP",
		Duration: 180,
	})
	if _, err := d.Session().Store().UpsertSong(song); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- d.Run(daemonCtx) }()
	t.Cleanup(func() {
		daemonCancel()
		_ = d.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	})

	client := NewDaemonClient(dir)
	defer client.Close()
	m := NewDaemonModel(nil, d.Session().Store(), nil, client)
	m.songs = []store.Song{song}
	cur := song
	m.current = &cur

	m.openAliasEditor(song)
	m.aliasEdit.input = "清爽歌名"
	cmd := m.commitAliasEdit()
	if cmd == nil {
		t.Fatal("daemon 模式提交别名应返回异步 RPC Cmd")
	}
	msg := cmd()
	m.Update(msg)

	if got := d.Session().Store().CustomTitle(song.ID); got != "清爽歌名" {
		t.Fatalf("daemon 存储别名 = %q，期望「清爽歌名」", got)
	}
	if m.current.DisplayTitle() != "清爽歌名" || m.songs[0].DisplayTitle() != "清爽歌名" {
		t.Fatalf("TUI 客户端未刷新别名: cur=%q song=%q", m.current.DisplayTitle(), m.songs[0].DisplayTitle())
	}
}

func TestBilibiliMultiPartBadgesProfilesSeasonAndRoots(t *testing.T) {
	m, _ := browseFixture()
	biliSrc := &discoverSourceFake{
		browseSourceFake: &browseSourceFake{
			contentSource: &contentSource{
				fakeSource: &fakeSource{
					id:     source.Bilibili,
					name:   "哔哩哔哩",
					mark:   "B",
					logged: true,
				},
			},
		},
		roots: []source.BrowseEntry{
			{Title: "B 站音乐排行榜", Subtitle: "音乐区全站热榜", Ref: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRanking, ID: "3"}},
		},
	}
	biliSrc.profilesFn = func(_ context.Context, r source.Ref) ([]source.BrowseEntry, error) {
		return []source.BrowseEntry{
			{Title: "音乐UP", Subtitle: "UP 主主页", Ref: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUser, ID: "42"}},
			{Title: "查看全部分 P", Subtitle: "共 3 个分 P", Ref: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseVideoParts, ID: r.ExternalID}},
			{Title: "精选翻唱合集", Subtitle: "合集 · 共 8 集", Ref: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseSeason, ID: "42:777"}},
		}, nil
	}
	biliSrc.browseFn = func(_ context.Context, r source.BrowseRef, p int) (source.BrowsePage, error) {
		switch r.Kind {
		case source.BrowseVideoParts:
			p1 := source.Track{Source: source.Bilibili, ExternalID: r.ID, Page: 1, PartCount: 3, Title: "P1 开场", Artist: "音乐UP", Duration: 120}
			p2 := source.Track{Source: source.Bilibili, ExternalID: r.ID, Page: 2, PartCount: 3, Title: "P2 主歌", Artist: "音乐UP", Duration: 210}
			return source.BrowsePage{
				Title:   "分 P 列表",
				Page:    p,
				Entries: []source.BrowseEntry{{Title: p1.Title, Track: &p1}, {Title: p2.Title, Track: &p2}},
			}, nil
		case source.BrowseSeason:
			ep := source.Track{Source: source.Bilibili, ExternalID: "BV1ep00000001", Page: 1, PartCount: 4, Title: "合集第一首", Artist: "音乐UP", Duration: 200}
			return source.BrowsePage{
				Title:   "精选翻唱合集",
				Page:    p,
				Entries: []source.BrowseEntry{{Title: ep.Title, Track: &ep}},
			}, nil
		default:
			return source.BrowsePage{Title: "页面:" + r.String(), Page: p}, nil
		}
	}
	m.sources = source.NewRegistry(biliSrc)
	m.width, m.height = 100, 28

	// 1. 搜索结果显示 [3P] 徽标，且歌曲右键菜单提供「查看全部 3 个分 P」直达分 P 浏览。
	m.view = viewSearch
	m.searchMode = searchSource
	m.searchEditing = false
	m.searchResults = []source.Candidate{{
		Track: source.Track{
			Source:     source.Bilibili,
			ExternalID: "BV17x411w7KC",
			Page:       1,
			PartCount:  3,
			Title:      "多P现场合辑",
			Artist:     "音乐UP",
			Duration:   300,
		},
	}}
	searchView := ansi.Strip(m.View().Content)
	if !strings.Contains(searchView, "[3P] 多P现场合辑") {
		t.Fatalf("搜索结果行应显示 [3P] 徽标:\n%s", searchView)
	}
	_, _ = m.openSongMenu(hitZone{target: hitSearchResult, index: 0}, 10, 10)
	if !menuHasAct(m.menu, actVideoParts) {
		t.Fatalf("多 P 搜索结果右键菜单应包含「查看全部 3 个分 P」: %+v", m.menu.items)
	}
	_, partsCmd := m.runMenuAction(*m.menu, menuItem{act: actVideoParts})
	m.menu = nil
	if partsCmd == nil || m.browse == nil || m.browse.ref != (source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseVideoParts, ID: "BV17x411w7KC"}) {
		t.Fatalf("actVideoParts 未打开 video-parts 浏览页: %+v", m.browse)
	}
	m.Update(partsCmd())
	browseView := ansi.Strip(m.View().Content)
	if !strings.Contains(browseView, "[3P] P1 开场") || !strings.Contains(browseView, "S 加入曲库") {
		t.Fatalf("分 P 浏览页应显示 [3P] 与可导入提示:\n%s", browseView)
	}
	m.closeBrowse()

	// 2. TrackProfiles 返回 UP 主 + video-parts + season，可顺畅打开合集并从多 P 曲目按 P 跳转分 P。
	song := store.NormalizeSong(store.Song{Source: string(source.Bilibili), RemoteID: "BV17x411w7KC", Page: 1, Title: "多P现场合辑"})
	m.Update(m.openProfiles(song)())
	if len(m.browse.result.Entries) != 3 {
		t.Fatalf("TrackProfiles 应保留 3 个入口，实际 %d", len(m.browse.result.Entries))
	}
	// 选第 3 项（合集）并按 Enter 进入。
	contentKey(m, tea.Key{Code: tea.KeyDown})
	contentKey(m, tea.Key{Code: tea.KeyDown})
	seasonCmd := contentKey(m, tea.Key{Code: tea.KeyEnter})
	m.Update(seasonCmd())
	if m.browse.ref.Kind != source.BrowseSeason || m.browse.ref.ID != "42:777" {
		t.Fatalf("应进入合集页面，实际 %+v", m.browse.ref)
	}
	// 合集里第一首是 4P 视频，按 P 应进入其 video-parts。
	subPartsCmd := contentText(m, "P")
	if subPartsCmd == nil || m.browse.ref != (source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseVideoParts, ID: "BV1ep00000001"}) {
		t.Fatalf("按 P 应打开多 P 曲目的分 P 页: %+v", m.browse)
	}
	m.closeBrowse()

	// 3. 登录 B 站后，发现根入口与命令面板均包含「订阅的收藏夹与合集」（collected）与「稍后再看」（watch-later）。
	m.openBrowseRoots()
	if m.view != viewDiscover || m.discover == nil {
		t.Fatalf("openBrowseRoots 应切入发现页: view=%v discover=%v", m.view, m.discover)
	}
	var hasCollected, hasWatchLater bool
	for _, entry := range m.discover.result.Entries {
		if entry.Ref.Kind == source.BrowseCollected {
			hasCollected = true
		}
		if entry.Ref.Kind == source.BrowseWatchLater {
			hasWatchLater = true
		}
	}
	if !hasCollected || !hasWatchLater {
		t.Fatalf("登录 B 站后发现根入口应包含 collected 与 watch-later: %+v", m.discover.result.Entries)
	}
	_ = m.switchView(viewLibrary)
}

func TestReadOnlyRemoteFoldersMarkedAndExcludedFromCloudTargets(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	biliSrc := &fakeSource{id: source.Bilibili, name: "哔哩哔哩", mark: "B", logged: true}
	m := New(source.NewRegistry(biliSrc), st, nil, nil)
	m.width, m.height = 100, 24
	m.view = viewFolders
	m.folderSource = source.Bilibili
	m.folderItems = []source.Playlist{
		{ID: "bili-fav-1001", Source: source.Bilibili, RemoteID: "1001", Title: "自建收藏夹", Count: 12},
		{ID: "bili-fav-2002", Source: source.Bilibili, RemoteID: "2002", Title: "订阅他人收藏夹", Count: 20, ReadOnly: true},
		{ID: "bili-season-60-3003", Source: source.Bilibili, RemoteID: "season:60:3003", Title: "订阅合集", Count: 15, ReadOnly: true},
		{ID: "bili-watchlater", Source: source.Bilibili, RemoteID: "watchlater", Title: "稍后再看", Count: 8, ReadOnly: true},
	}

	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "订阅他人收藏夹 [只读]") ||
		!strings.Contains(view, "订阅合集 [只读]") ||
		!strings.Contains(view, "稍后再看 [只读]") {
		t.Fatalf("远端导入页应清晰标注只读收藏夹/合集/稍后再看 [只读]:\n%s", view)
	}
	if strings.Contains(view, "自建收藏夹 [只读]") {
		t.Fatalf("可写自建收藏夹不应标为 [只读]:\n%s", view)
	}

	// 已导入的合集/稍后再看在加歌选择器中不应作为可写云端目标出现。
	m.playlists = []store.Playlist{
		{ID: "bili-fav-1001", Title: "自建收藏夹", Kind: "remote", Source: string(source.Bilibili), RemoteID: "1001"},
		{ID: "bili-season-60-3003", Title: "订阅合集", Kind: "remote", Source: string(source.Bilibili), RemoteID: "season:60:3003"},
		{ID: "bili-watchlater", Title: "稍后再看", Kind: "remote", Source: string(source.Bilibili), RemoteID: "watchlater"},
	}
	song := store.NormalizeSong(store.Song{Source: string(source.Bilibili), RemoteID: "BV17x411w7KC", Page: 1, Title: "测试"})
	_ = m.openAddSongPicker(song)
	for _, target := range m.picker.items {
		if target.ID == "bili-season-60-3003" || target.ID == "bili-watchlater" {
			t.Fatalf("只读远端歌单不应出现在可写云端目标中: %+v", target)
		}
	}
}

func TestOpenLinkBrowseRoutingFromSearchPasteAndRPC(t *testing.T) {
	m, src := browseFixture()
	src.browseFn = func(_ context.Context, r source.BrowseRef, p int) (source.BrowsePage, error) {
		return source.BrowsePage{Title: "打开:" + r.String(), Page: p}, nil
	}

	// 1. 音源搜索框输入 B 站合集链接按 Enter 直接打开 Browse。
	m.openSourceSearch()
	m.searchInput = "https://space.bilibili.com/123/channel/collectiondetail?sid=456"
	_, cmd := m.Update(keyPress("", tea.KeyEnter))
	if cmd == nil || m.browse == nil || m.browse.ref != (source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseSeason, ID: "123:456"}) {
		t.Fatalf("搜索框输入合集链接应直接打开 Browse: browse=%+v", m.browse)
	}
	m.closeBrowse()

	// 2. 非输入状态下直接粘贴 B 站稍后再看链接，打开 Browse。
	m.view = viewLibrary
	_, pasteCmd := m.Update(tea.PasteMsg{Content: "https://www.bilibili.com/list/watchlater"})
	if pasteCmd == nil || m.browse == nil || m.browse.ref != (source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseWatchLater}) {
		t.Fatalf("粘贴稍后再看链接应直接打开 Browse: browse=%+v", m.browse)
	}
	m.closeBrowse()

	// 3. 嵌入式 TUI RPC source.open_link 返回 kind=browse 与 browse_ref。
	res, err := queryLibrary(context.Background(), "source.open_link", rpcLibraryParams{
		Text: "https://www.bilibili.com/medialist/detail/ml98765",
	}, m.service())
	if err != nil {
		t.Fatalf("source.open_link failed: %v", err)
	}
	raw, _ := json.Marshal(res)
	if !strings.Contains(string(raw), `"kind":"browse"`) || !strings.Contains(string(raw), `"kind":"favorite"`) || !strings.Contains(string(raw), `"id":"98765"`) {
		t.Fatalf("嵌入式 source.open_link 应返回 browse_ref: %s", raw)
	}
}

type pagedRemoteFakeSource struct {
	*fakeSource
	pages map[int]source.PlaylistTrackPage
}

func (s *pagedRemoteFakeSource) PlaylistTracksPage(_ context.Context, _ string, page int) (source.PlaylistTrackPage, error) {
	if res, ok := s.pages[page]; ok {
		return res, nil
	}
	return source.PlaylistTrackPage{Page: page, HasMore: false}, nil
}

func (s *pagedRemoteFakeSource) PlaylistTrackOrder(string) source.PlaylistOrder {
	return source.PlaylistOrderNewest
}

func TestPagedRemotePlaylistSyncShowsProgressAndContinuesNonBlocking(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	makeTrack := func(n int) source.Track {
		return source.Track{
			Source:     source.Bilibili,
			ExternalID: fmt.Sprintf("BV1pg00000%03d", n),
			Page:       1,
			Title:      fmt.Sprintf("分页歌曲 %d", n),
			Artist:     "UP",
			Duration:   120,
		}
	}
	src := &pagedRemoteFakeSource{
		fakeSource: &fakeSource{id: source.Bilibili, name: "哔哩哔哩", mark: "B", logged: true},
		pages: map[int]source.PlaylistTrackPage{
			1: {Page: 1, HasMore: true, Total: 6, Tracks: []source.Track{makeTrack(1), makeTrack(2)}},
			2: {Page: 2, HasMore: true, Total: 6, Tracks: []source.Track{makeTrack(3), makeTrack(4)}},
			3: {Page: 3, HasMore: false, Total: 6, Tracks: []source.Track{makeTrack(5), makeTrack(6)}},
		},
	}

	m := New(source.NewRegistry(src), st, nil, nil)
	pl, err := st.EnsurePlaylist(store.Playlist{
		ID:       "bili-fav-big",
		Title:    "大收藏夹",
		Kind:     "remote",
		Source:   string(source.Bilibili),
		RemoteID: "big",
	})
	if err != nil {
		t.Fatal(err)
	}
	m.width, m.height = 100, 24
	m.playlists = []store.Playlist{pl}
	m.playlistIdx = 0

	// 首批加载前 2 页（4 首），不阻塞 UI，并在曲库头部展示同步进度。
	cmd1 := m.loadSongsCmdFor(pl, false)
	_, nextCmd := m.Update(cmd1())
	if len(m.songs) != 4 {
		t.Fatalf("首批应先载入 4 首曲目，实际 %d", len(m.songs))
	}
	if m.remoteSyncProgress == nil || !m.remoteSyncProgress.HasMore || m.remoteSyncProgress.FetchedCount != 4 || m.remoteSyncProgress.TotalCount != 6 {
		t.Fatalf("应记录同步进度 4/6: %+v", m.remoteSyncProgress)
	}
	if nextCmd == nil {
		t.Fatal("HasMore=true 时应返回续拉下一页的 Cmd")
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "同步中 4/6") {
		t.Fatalf("曲库页应展示非阻塞同步进度「同步中 4/6」:\n%s", view)
	}

	// 执行续拉 Cmd，完成第 3 页并清除同步中状态。
	msg2 := runBatchForSongsMsg(nextCmd)
	if msg2 == nil {
		t.Fatal("续拉批次未产生 songsMsg")
	}
	m.Update(*msg2)
	if len(m.songs) != 6 {
		t.Fatalf("全部同步完成后应有 6 首，实际 %d", len(m.songs))
	}
	if m.remoteSyncProgress != nil {
		t.Fatalf("同步完成后应清除进度状态: %+v", m.remoteSyncProgress)
	}
}

func runBatchForSongsMsg(cmd tea.Cmd) *songsMsg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	switch v := msg.(type) {
	case songsMsg:
		return &v
	case tea.BatchMsg:
		for _, c := range v {
			if found := runBatchForSongsMsg(c); found != nil {
				return found
			}
		}
	}
	return nil
}
