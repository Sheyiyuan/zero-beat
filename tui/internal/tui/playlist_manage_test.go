package tui

import (
	"context"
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
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

type manageTestBiliSource struct {
	id           source.ID
	browseCalls  int
	removeCalled bool
	partsByID    map[string][]source.Track
}

func (s *manageTestBiliSource) ID() source.ID           { return s.id }
func (s *manageTestBiliSource) Name() string            { return "哔哩哔哩" }
func (s *manageTestBiliSource) Mark() string            { return "B" }
func (s *manageTestBiliSource) Caps() source.Capability { return source.CapSearch | source.CapBrowse }
func (s *manageTestBiliSource) LoggedIn() bool          { return false }
func (s *manageTestBiliSource) User() source.User       { return source.User{} }
func (s *manageTestBiliSource) Account(context.Context) (source.User, error) {
	return source.User{}, nil
}
func (s *manageTestBiliSource) SetSession(map[string]string) {}
func (s *manageTestBiliSource) Session() map[string]string   { return nil }
func (s *manageTestBiliSource) StartQRLogin(context.Context) (source.QRCode, error) {
	return source.QRCode{}, nil
}
func (s *manageTestBiliSource) PollQRLogin(context.Context, string) (source.LoginStatus, error) {
	return source.LoginStatus{}, nil
}
func (s *manageTestBiliSource) Logout() {}
func (s *manageTestBiliSource) Search(context.Context, string, int) (source.SearchPage, error) {
	return source.SearchPage{}, nil
}
func (s *manageTestBiliSource) Resolve(_ context.Context, ref source.Ref, _ source.Quality) (source.Resolved, error) {
	return source.Resolved{
		Track: source.Track{
			Source:     ref.Source,
			ExternalID: ref.ExternalID,
			Page:       max(1, ref.Page),
			Title:      "Resolved " + ref.ExternalID,
			Artist:     "UP主",
			Duration:   193,
		},
		Stream: source.Stream{
			URL:      "http://example.invalid/audio.m4a",
			Codec:    "aac",
			Duration: 193 * time.Second,
			Quality:  "high",
		},
	}, nil
}
func (s *manageTestBiliSource) Lyrics(context.Context, source.Ref) ([]lyrics.Line, string, error) {
	return nil, "", nil
}
func (s *manageTestBiliSource) RemotePlaylists(context.Context) ([]source.Playlist, error) {
	return nil, nil
}
func (s *manageTestBiliSource) PlaylistTracks(context.Context, string) ([]source.Track, error) {
	return nil, nil
}
func (s *manageTestBiliSource) ParseTarget(string, int) (source.Ref, bool, error) {
	return source.Ref{}, false, nil
}
func (s *manageTestBiliSource) LoginAppName() string { return "哔哩哔哩" }
func (s *manageTestBiliSource) BrowseRoots() []source.BrowseEntry {
	return nil
}
func (s *manageTestBiliSource) TrackProfiles(context.Context, source.Ref) ([]source.BrowseEntry, error) {
	return nil, nil
}
func (s *manageTestBiliSource) Browse(_ context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
	if ref.Kind == source.BrowseVideoParts {
		s.browseCalls++
		tracks := s.partsByID[ref.ID]
		entries := make([]source.BrowseEntry, 0, len(tracks))
		title := ""
		for _, tr := range tracks {
			if title == "" {
				title = tr.Album
			}
			t := tr
			entries = append(entries, source.BrowseEntry{
				Title:    tr.Title,
				Subtitle: tr.Artist,
				Track:    &t,
			})
		}
		return source.BrowsePage{Title: title, Page: page, Entries: entries}, nil
	}
	return source.BrowsePage{Page: page}, nil
}

func runCmdMessages(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	if msg == nil {
		return
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			runCmdMessages(m, sub)
		}
		return
	}
	_, next := m.Update(msg)
	if next != nil {
		runCmdMessages(m, next)
	}
}

func seedManageFixture(t *testing.T) (*Model, *store.Store, *manageTestBiliSource, store.Playlist, store.Playlist, store.Song, store.Song) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "manage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	bvid := "BV1multi0001"
	biliSrc := &manageTestBiliSource{
		id: source.Bilibili,
		partsByID: map[string][]source.Track{
			bvid: {
				{Source: source.Bilibili, ExternalID: bvid, Page: 1, CID: 1001, PartCount: 3, Title: "宇宙冷漠 / Vocal", Album: "宇宙冷漠", Artist: "UP主", Duration: 193},
				{Source: source.Bilibili, ExternalID: bvid, Page: 2, CID: 1002, PartCount: 3, Title: "宇宙冷漠 / Off Vocal", Album: "宇宙冷漠", Artist: "UP主", Duration: 193},
				{Source: source.Bilibili, ExternalID: bvid, Page: 3, CID: 1003, PartCount: 3, Title: "宇宙冷漠 / Acoustic", Album: "宇宙冷漠", Artist: "UP主", Duration: 180},
			},
		},
	}
	reg := source.NewRegistry(biliSrc)

	pl1, err := st.CreatePlaylist("收藏主歌单")
	if err != nil {
		t.Fatal(err)
	}
	pl2, err := st.CreatePlaylist("第二歌单")
	if err != nil {
		t.Fatal(err)
	}
	multiP1 := store.NormalizeSong(store.Song{
		Source:    string(source.Bilibili),
		BVID:      bvid,
		Page:      1,
		CID:       1001,
		PartCount: 3,
		Title:     "宇宙冷漠",
		Album:     "宇宙冷漠",
		Artist:    "UP主",
		Duration:  193,
	})
	single := store.NormalizeSong(store.Song{
		Source:   string(source.Bilibili),
		BVID:     "BV1single001",
		Page:     1,
		Title:    "单曲测试",
		Artist:   "独立作者",
		Duration: 210,
	})
	if err := st.AddSongToPlaylist(pl1.ID, multiP1); err != nil {
		t.Fatal(err)
	}
	if err := st.AddSongToPlaylist(pl1.ID, single); err != nil {
		t.Fatal(err)
	}
	if err := st.AddSongToPlaylist(pl2.ID, single); err != nil {
		t.Fatal(err)
	}

	m := New(reg, st, nil, nil)
	m.width, m.height = 110, 30
	m.playlists = []store.Playlist{pl1, pl2}
	m.playlistIdx = 0
	m.songs, _ = st.PlaylistSongs(pl1.ID)
	m.libraryFocus = focusSongs
	return m, st, biliSrc, pl1, pl2, multiP1, single
}

func TestPlaylistManageStandaloneTreeLazyLoadHideAndModes(t *testing.T) {
	m, st, biliSrc, pl1, _, multiP1, single := seedManageFixture(t)

	// 1. 按 ctrl+e 进入歌单管理树视图（不新增全局 Tab）。
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'e', Mod: tea.ModCtrl}))
	if !m.inPlaylistManage() || cmd == nil {
		t.Fatalf("ctrl+e 应进入歌单管理视图: inManage=%v cmd=%v", m.inPlaylistManage(), cmd != nil)
	}
	runCmdMessages(m, cmd)

	// 验证标题、折叠态多 P 目录、单曲可见状态。
	out := ansi.Strip(m.View().Content)
	if !strings.Contains(out, "收藏主歌单 · 管理视图（可见 2 · 隐藏 0）") {
		t.Fatalf("标题行应显示管理视图统计:\n%s", out)
	}
	if !strings.Contains(out, "▸ [B] 宇宙冷漠/") || !strings.Contains(out, "[3P · 1/3]") {
		t.Fatalf("应渲染收起态多 P 目录树:\n%s", out)
	}
	if !strings.Contains(out, "[可见]") || !strings.Contains(out, "单曲测试") {
		t.Fatalf("应渲染普通单曲的 [可见] 状态:\n%s", out)
	}
	assertFrame(t, m.View().Content, m.width, m.height)

	// 2. 在 PartsLoaded==false 的多 P 目录行按 →，应先显示「加载分 P 中…」，完成后原地展开全部分 P。
	m.manage.cursor = 0
	_, expandCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	if expandCmd == nil {
		t.Fatal("未加载分 P 时展开应触发前台加载命令")
	}
	loadingOut := ansi.Strip(m.View().Content)
	if !strings.Contains(loadingOut, "加载分 P 中…") {
		t.Fatalf("加载分 P 期间应显示占位提示:\n%s", loadingOut)
	}
	runCmdMessages(m, expandCmd)
	if biliSrc.browseCalls != 1 {
		t.Fatalf("EnsureVideoParts 应调用一次 BrowseVideoParts，实际 %d", biliSrc.browseCalls)
	}
	expandedOut := ansi.Strip(m.View().Content)
	if !strings.Contains(expandedOut, "▾ [B] 宇宙冷漠/") ||
		!strings.Contains(expandedOut, "├─ [可见] P1 Vocal") ||
		!strings.Contains(expandedOut, "├─ [隐藏] P2 Off Vocal") ||
		!strings.Contains(expandedOut, "└─ [隐藏] P3 Acoustic") {
		t.Fatalf("展开后应渲染多 P 目录树及各分 P 状态:\n%s", expandedOut)
	}

	// 3. 下移到 P2 子行，按 Space 解锁该分 P（严格不回源）。
	_, _ = m.Update(keyPress("j", 'j')) // P1
	_, _ = m.Update(keyPress("j", 'j')) // P2
	_, spaceCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	if spaceCmd == nil {
		t.Fatal("分 P 子行按 Space 应触发解锁命令")
	}
	runCmdMessages(m, spaceCmd)
	afterUnlock := ansi.Strip(m.View().Content)
	if !strings.Contains(afterUnlock, "├─ [可见] P2 Off Vocal") || !strings.Contains(afterUnlock, "[3P · 2/3]") {
		t.Fatalf("解锁 P2 后应更新为 [可见] 与 2/3:\n%s", afterUnlock)
	}

	// 4. 在子行按 ← / h 一键折叠并将光标锚回父目录行。
	_, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyLeft}))
	if m.manage.cursor != 0 || m.manage.rows[0].kind != manageRowGroup {
		t.Fatalf("子行按 ← 应折叠并锚回父目录行，实际 cursor=%d rows=%+v", m.manage.cursor, m.manage.rows)
	}

	// 5. 在多 P 目录行测试批量操作：a（全部解锁）→ 1（仅留 P1）→ x（全部隐藏）。
	_, allCmd := m.Update(keyPress("a", 'a'))
	runCmdMessages(m, allCmd)
	if m.manage.view.Entries[0].VisibleCount != 3 {
		t.Fatalf("按 a 应全部解锁（3 个可见），实际 %d", m.manage.view.Entries[0].VisibleCount)
	}
	_, firstCmd := m.Update(keyPress("1", '1'))
	runCmdMessages(m, firstCmd)
	if m.manage.view.Entries[0].VisibleCount != 1 {
		t.Fatalf("按 1 应仅留 P1 可见，实际 %d", m.manage.view.Entries[0].VisibleCount)
	}
	_, noneCmd := m.Update(keyPress("x", 'x'))
	runCmdMessages(m, noneCmd)
	if m.manage.view.Entries[0].VisibleCount != 0 {
		t.Fatalf("按 x 应全部隐藏（0 个可见），实际 %d", m.manage.view.Entries[0].VisibleCount)
	}
	// 再按 a 恢复全部解锁以便检验退出后的常规列表展示。
	_, allAgain := m.Update(keyPress("a", 'a'))
	runCmdMessages(m, allAgain)

	// 6. 移动到普通单曲行按 Space 本地隐藏（不回源）。
	_, _ = m.Update(keyPress("j", 'j'))
	if m.manage.rows[m.manage.cursor].kind != manageRowSingle {
		t.Fatalf("期望光标落在单曲行，实际 %+v", m.manage.rows[m.manage.cursor])
	}
	_, hideSingleCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	runCmdMessages(m, hideSingleCmd)
	if !m.manage.view.Entries[1].Hidden {
		t.Fatal("按 Space 后单曲应标记为隐藏")
	}

	// 7. 在已展开的 P2 子行按 Enter 直接试播该分 P。
	m.manage.cursor = 0
	_, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight})) // 已缓存，同步展开
	m.manage.cursor = 2                                           // P2
	_, playCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if playCmd == nil {
		t.Fatal("分 P 子行按 Enter 应触发试播命令")
	}
	if len(m.queue) == 0 || m.queue[m.queueIdx].Page != 2 || m.queue[m.queueIdx].ExternalID() != multiP1.ExternalID() {
		t.Fatalf("试播队列应包含 P2，实际 queue=%+v idx=%d", m.queue, m.queueIdx)
	}

	// 8. 按 Esc 退出管理视图，回到常规列表仅显示可见项（3 个多 P 分集，不含已隐藏单曲）。
	_, exitCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	if m.inPlaylistManage() {
		t.Fatal("按 Esc 应退出管理树视图")
	}
	runCmdMessages(m, exitCmd)
	if len(m.songs) != 3 {
		t.Fatalf("退出管理视图后常规列表应仅显示 3 个可见多 P 分集，实际 %d: %+v", len(m.songs), m.songs)
	}
	for _, s := range m.songs {
		if s.ID == single.ID {
			t.Fatal("已隐藏的单曲不应出现在常规歌曲列表中")
		}
	}
	// 验证已解锁的分 P 标题在常规列表正常渲染（标题 / 分P名 或别名）。
	normalView := ansi.Strip(m.View().Content)
	if !strings.Contains(normalView, "宇宙冷漠 / Off Vocal") {
		t.Fatalf("常规列表应清晰渲染已解锁分 P 标题:\n%s", normalView)
	}
	// 切歌单自动退出管理视图。
	_, reenterCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'z', Text: "Z"}))
	runCmdMessages(m, reenterCmd)
	if !m.inPlaylistManage() {
		t.Fatal("按 Z 应进入管理树视图")
	}
	_ = m.selectPlaylist(1)
	if m.inPlaylistManage() {
		t.Fatal("切换歌单后应自动退出管理树视图")
	}
	// 确认本地隐藏并未删除单曲的 playlist_songs 关系，仅写入排除表。
	all, err := st.PlaylistAllSongs(pl1.ID)
	if err != nil {
		t.Fatal(err)
	}
	foundHiddenSingle := false
	for _, item := range all {
		if item.Song.ID == single.ID && item.Hidden {
			foundHiddenSingle = true
		}
	}
	if !foundHiddenSingle {
		t.Fatalf("单曲应仍保留在歌单底层并仅标记 Hidden: %+v", all)
	}
}

func TestPlaylistManageNormalContextMenusAndPalette(t *testing.T) {
	m, _, _, _, _, _, single := seedManageFixture(t)

	// 1. 常规歌曲右键菜单包含「本地隐藏（不回源）」与「从歌单移除」，触发本地隐藏后生效。
	_, _ = m.openSongMenu(hitZone{target: hitLibrarySong, index: 1}, 30, 6)
	if m.menu == nil {
		t.Fatal("应打开常规歌曲右键菜单")
	}
	hideIdx, removeIdx := -1, -1
	for i, item := range m.menu.items {
		if item.act == actHideSong && strings.Contains(item.label, "本地隐藏（不回源）") {
			hideIdx = i
		}
		if item.act == actRemove {
			removeIdx = i
		}
	}
	if hideIdx < 0 || removeIdx < 0 {
		t.Fatalf("歌曲右键菜单应同时区分本地隐藏与移除: %+v", m.menu.items)
	}
	m.menu.idx = hideIdx
	_, hideCmd := m.applyMenu()
	runCmdMessages(m, hideCmd)
	for _, s := range m.songs {
		if s.ID == single.ID {
			t.Fatal("点击「本地隐藏（不回源）」后常规列表应立即隐藏该曲目")
		}
	}

	// 2. 歌单右键菜单包含「管理曲目与分 P（含隐藏）」并标注 ManagePlaylist 快捷键。
	_, _ = m.openPlaylistMenu(hitZone{target: hitLibraryPlaylist, index: 0}, 6, 4)
	if m.menu == nil {
		t.Fatal("应打开歌单右键菜单")
	}
	manageIdx := -1
	wantHint := m.firstKey(keymap.ManagePlaylist)
	for i, item := range m.menu.items {
		if item.act == actManagePlaylist {
			manageIdx = i
			if item.hint != wantHint || !strings.Contains(item.label, "管理曲目与分 P") {
				t.Fatalf("歌单管理菜单项异常: %+v (want hint=%q)", item, wantHint)
			}
		}
	}
	if manageIdx < 0 {
		t.Fatalf("歌单右键菜单缺少管理入口: %+v", m.menu.items)
	}
	m.menu.idx = manageIdx
	_, openCmd := m.applyMenu()
	runCmdMessages(m, openCmd)
	if !m.inPlaylistManage() {
		t.Fatal("从歌单右键菜单应进入管理树视图")
	}

	// 3. 管理树视图右键菜单支持隐藏/解锁与批量模式，滚轮/单击可移动光标。
	_, _ = m.Update(tea.MouseWheelMsg{X: 40, Y: 5, Button: tea.MouseWheelDown})
	if m.manage.cursor != 1 {
		t.Fatalf("管理树视图滚轮下滚应移动光标到 1，实际 %d", m.manage.cursor)
	}
	zones := m.hitZones()
	var manageZone hitZone
	for _, z := range zones {
		if z.target == hitManageRow && z.index == 0 {
			manageZone = z
			break
		}
	}
	if manageZone.target != hitManageRow {
		t.Fatal("管理树视图应注册 hitManageRow 命中区")
	}
	_, _ = m.Update(tea.MouseClickMsg{X: manageZone.x + 2, Y: manageZone.y, Button: tea.MouseRight})
	if m.menu == nil {
		t.Fatal("右键多 P 目录行应弹出管理菜单")
	}
	m.menu = nil

	// 4. 命令面板包含「管理当前歌单曲目与分 P（含隐藏）」可一键退出/切换。
	m.openPalette()
	foundPal := false
	for _, item := range m.paletteItems() {
		if item.action == palManagePlaylist {
			foundPal = true
			break
		}
	}
	if !foundPal {
		t.Fatal("曲库页命令面板应包含歌单管理视图入口")
	}
	cmd := m.runPaletteAction(palManagePlaylist)
	runCmdMessages(m, cmd)
	if m.inPlaylistManage() {
		t.Fatal("命令面板再次触发应退出管理树视图")
	}
}

func TestPlaylistManageDaemonModeRPCFlow(t *testing.T) {
	dir := t.TempDir()
	eng := newTestDaemonEngine()
	bvid := "BV1daemonmp1"
	biliSrc := &manageTestBiliSource{
		id: source.Bilibili,
		partsByID: map[string][]source.Track{
			bvid: {
				{Source: source.Bilibili, ExternalID: bvid, Page: 1, CID: 2001, PartCount: 2, Title: "海风 / 原版", Album: "海风", Artist: "海鸥UP", Duration: 200},
				{Source: source.Bilibili, ExternalID: bvid, Page: 2, CID: 2002, PartCount: 2, Title: "海风 / 伴奏", Album: "海风", Artist: "海鸥UP", Duration: 200},
			},
		},
	}
	reg := source.NewRegistry(biliSrc)

	ctx, cancel := context.WithCancel(context.Background())
	d, err := daemon.New(ctx, daemon.Options{
		DataDir:      dir,
		Version:      "test-v1",
		Engine:       eng,
		Sources:      reg,
		DisableTray:  true,
		DisableMPRIS: true,
	})
	if err != nil {
		cancel()
		t.Fatalf("daemon.New: %v", err)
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

	st, err := store.Open(filepath.Join(dir, "zero-beat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	pl, err := st.CreatePlaylist("守护进程歌单")
	if err != nil {
		t.Fatal(err)
	}
	p1 := store.NormalizeSong(store.Song{
		Source:    string(source.Bilibili),
		BVID:      bvid,
		Page:      1,
		CID:       2001,
		PartCount: 2,
		Title:     "海风",
		Album:     "海风",
		Artist:    "海鸥UP",
		Duration:  200,
	})
	single := store.NormalizeSong(store.Song{
		Source:   string(source.Bilibili),
		BVID:     "BV1daemonsg1",
		Page:     1,
		Title:    "守护进程单曲",
		Artist:   "作者B",
		Duration: 150,
	})
	if err := st.AddSongToPlaylist(pl.ID, p1); err != nil {
		t.Fatal(err)
	}
	if err := st.AddSongToPlaylist(pl.ID, single); err != nil {
		t.Fatal(err)
	}

	// 等待 daemon socket 就绪后 attach TUI。
	client := NewDaemonClient(dir)
	t.Cleanup(client.Close)
	waitDeadline := time.Now().Add(3 * time.Second)
	for {
		callCtx, callCancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		_, err := client.PlaylistManage(callCtx, pl.ID)
		callCancel()
		if err == nil {
			break
		}
		if time.Now().After(waitDeadline) {
			t.Fatalf("daemon socket 未就绪: %v", err)
		}
		time.Sleep(15 * time.Millisecond)
	}

	m := NewDaemonModel(reg, st, nil, client)
	m.width, m.height = 110, 30
	m.playlists = []store.Playlist{pl}
	m.playlistIdx = 0
	m.songs, _ = st.PlaylistSongs(pl.ID)
	m.libraryFocus = focusSongs

	// 1. Daemon 模式进入管理视图（library.playlist.manage）。
	_, enterCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'e', Mod: tea.ModCtrl}))
	runCmdMessages(m, enterCmd)
	if !m.inPlaylistManage() || len(m.manage.view.Entries) != 2 || !m.manage.view.Entries[0].IsMultiPart {
		t.Fatalf("Daemon 模式应加载管理视图: manage=%+v", m.manage)
	}

	// 2. Daemon 模式展开未缓存的多 P（library.video_parts + library.playlist.manage）。
	m.manage.cursor = 0
	_, expandCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	runCmdMessages(m, expandCmd)
	if !m.manage.view.Entries[0].PartsLoaded || len(m.manage.view.Entries[0].Parts) != 2 {
		t.Fatalf("Daemon 模式展开分 P 失败: %+v", m.manage.view.Entries[0])
	}

	// 3. Daemon 模式按 a 全解锁（library.playlist.parts_mode）。
	_, allCmd := m.Update(keyPress("a", 'a'))
	runCmdMessages(m, allCmd)
	if m.manage.view.Entries[0].VisibleCount != 2 {
		t.Fatalf("Daemon 模式全解锁后 VisibleCount 应为 2，实际 %d", m.manage.view.Entries[0].VisibleCount)
	}

	// 4. Daemon 模式按 Space 隐藏单曲（library.playlist.hide）。
	// 行结构: 0=group, 1=P1, 2=P2, 3=single
	m.manage.cursor = 3
	_, hideCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	runCmdMessages(m, hideCmd)
	if !m.manage.view.Entries[1].Hidden {
		t.Fatalf("Daemon 模式隐藏单曲后应为 Hidden=true: %+v", m.manage.view.Entries[1])
	}

	// 退出回到常规列表仅剩 2 个可见分 P。
	_, exitCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	runCmdMessages(m, exitCmd)
	if len(m.songs) != 2 {
		t.Fatalf("Daemon 模式退出管理视图后常规列表应为 2 首可见曲目，实际 %d", len(m.songs))
	}
}

func TestNowPlayingPartBadgeClickAndBrowseCursorPosition(t *testing.T) {
	m, _, _, _, _, multiP1, _ := seedManageFixture(t)
	m.width, m.height = 110, 30

	// 1. Page <= 0 时按 1 计，底栏渲染 [P1/3]。
	p0 := multiP1
	p0.Page = 0
	m.current = &p0
	if got := m.nowPlayingPartBadge(); got != "[P1/3]" {
		t.Fatalf("Page=0 时徽标应为 [P1/3]，实际 %q", got)
	}
	if out := ansi.Strip(m.renderNowPlaying()); !strings.Contains(out, "P1/3") {
		t.Fatalf("底栏应渲染 P1/3 徽标: %q", out)
	}

	// 2. 正在播放 P2 时底栏渲染 [P2/3]，命中区不与音质/模式重叠；点击徽标打开分 P 且光标定位到 P2。
	p2 := multiP1
	p2.Page = 2
	p2.CID = 1002
	p2.ID = store.SongID(p2.Source, p2.ExternalID(), 2)
	p2.Title = "宇宙冷漠 / Off Vocal"
	m.current = &p2

	if out := ansi.Strip(m.renderNowPlaying()); !strings.Contains(out, "P2/3") {
		t.Fatalf("底栏应渲染 P2/3 徽标: %q", out)
	}
	partZone := findZone(t, m, hitNowPlayingPart)
	playZone := findZone(t, m, hitPlayPause)
	qualZone := findZone(t, m, hitQuality)
	if partZone.x < playZone.x+playZone.w || partZone.x+partZone.w > qualZone.x {
		t.Fatalf("多 P 徽标命中区异常: play=%+v part=%+v qual=%+v", playZone, partZone, qualZone)
	}

	_, clickCmd := m.Update(tea.MouseClickMsg{X: partZone.x + 1, Y: partZone.y, Button: tea.MouseLeft})
	if clickCmd == nil || m.browse == nil || m.browse.ref.Kind != source.BrowseVideoParts {
		t.Fatalf("点击底栏 P2/3 徽标应打开视频分 P 浏览: browse=%+v", m.browse)
	}
	runCmdMessages(m, clickCmd)
	if m.browse.cursor != 1 {
		t.Fatalf("打开正在播放视频的分 P 列表时初始光标应定位到 P2（index=1），实际 %d", m.browse.cursor)
	}
	browseText := ansi.Strip(strings.Join(m.browseLines(), "\n"))
	if !strings.Contains(browseText, "▶ [B]") {
		t.Fatalf("当前正在播放的分 P 应标注播放标记 ▶:\n%s", browseText)
	}
	assertFrame(t, m.View().Content, m.width, m.height)

	// 3. 帮助文案包含管理树视图说明。
	help := ansi.Strip(strings.Join(m.helpLines(100), "\n"))
	if !strings.Contains(help, "管理树视图") || !strings.Contains(help, "ctrl+e") {
		t.Fatalf("帮助文档应包含管理树视图及 ctrl+e 快捷键说明:\n%s", help)
	}
}
