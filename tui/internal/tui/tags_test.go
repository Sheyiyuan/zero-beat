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
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

func openTagsTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "tags.db"))
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

type tagsSeedFixture struct {
	plA   store.Playlist
	plB   store.Playlist
	songA store.Song // 深夜 + 治愈, vocal, low, 有歌词
	songB store.Song // 深夜 + 编程, instrumental, medium
	songC store.Song // 燃 + 运动, vocal, high (在 plB)
	songD store.Song // 未打标
}

func seedTagsTestData(t *testing.T, st *store.Store) tagsSeedFixture {
	t.Helper()
	plA, err := st.CreatePlaylist("夜猫歌单")
	if err != nil {
		t.Fatal(err)
	}
	plB, err := st.CreatePlaylist("跑步歌单")
	if err != nil {
		t.Fatal(err)
	}

	songA := store.NormalizeSong(store.Song{
		Source:   string(source.NetEase),
		RemoteID: "1001",
		Title:    "雨后长街",
		Artist:   "林夕乐队",
		Album:    "夜行记",
		Duration: 215,
	})
	songB := store.NormalizeSong(store.Song{
		Source:   string(source.Bilibili),
		BVID:     "BV1tagDemo02",
		Page:     1,
		Title:    "LoFi Rain Piano",
		Artist:   "夜色琴房",
		Duration: 190,
	})
	songC := store.NormalizeSong(store.Song{
		Source:   string(source.NetEase),
		RemoteID: "1003",
		Title:    "破晓冲刺",
		Artist:   "疾风",
		Duration: 200,
	})
	songD := store.NormalizeSong(store.Song{
		Source:   string(source.NetEase),
		RemoteID: "1004",
		Title:    "未打标曲目",
		Artist:   "佚名",
		Duration: 180,
	})

	for _, s := range []store.Song{songA, songB, songC, songD} {
		if _, err := st.UpsertSong(s); err != nil {
			t.Fatalf("写入歌曲失败: %v", err)
		}
	}
	for _, s := range []store.Song{songA, songB, songD} {
		if err := st.AddSongToPlaylist(plA.ID, s); err != nil {
			t.Fatalf("加入歌单 A 失败: %v", err)
		}
	}
	if err := st.AddSongToPlaylist(plB.ID, songC); err != nil {
		t.Fatalf("加入歌单 B 失败: %v", err)
	}

	vocal := false
	inst := true
	updatedAt := time.Date(2026, 12, 28, 12, 30, 0, 0, time.UTC)
	entries := []store.TrackTags{
		{
			SongID:       songA.ID,
			Tags:         []string{"深夜", "治愈"},
			Summary:      "温柔慢节奏女声，适合雨夜独处放空",
			Instrumental: &vocal,
			Energy:       "low",
			UpdatedAt:    updatedAt,
		},
		{
			SongID:       songB.ID,
			Tags:         []string{"深夜", "编程"},
			Summary:      "雨声与电钢琴交织的纯音乐，适合专注写代码",
			Instrumental: &inst,
			Energy:       "medium",
			UpdatedAt:    updatedAt,
		},
		{
			SongID:       songC.ID,
			Tags:         []string{"燃", "运动"},
			Summary:      "高能鼓点与电吉他，适合晨跑冲刺",
			Instrumental: &vocal,
			Energy:       "high",
			UpdatedAt:    updatedAt,
		},
	}
	if err := st.BatchSetTrackTags(entries); err != nil {
		t.Fatalf("写入 track_tags 失败: %v", err)
	}
	if err := st.SaveLyricCache(store.LyricCacheEntry{
		SongID:    songA.ID,
		Source:    "netease",
		Scope:     "auto",
		PlainText: "霓虹在积水里慢慢散开\n雨后的长街只剩微风轻吹\n把心事留在夜色尽头",
	}); err != nil {
		t.Fatalf("写入歌词缓存失败: %v", err)
	}

	return tagsSeedFixture{
		plA:   plA,
		plB:   plB,
		songA: songA,
		songB: songB,
		songC: songC,
		songD: songD,
	}
}

func TestSemanticSearchInViewSearch(t *testing.T) {
	st := openTagsTestStore(t)
	fx := seedTagsTestData(t, st)

	m := fixtureModel()
	m.store = st
	m.width, m.height = 110, 26
	m.playlists = []store.Playlist{fx.plA, fx.plB}
	m.playlistIdx = 0
	m.songs = []store.Song{fx.songA, fx.songB, fx.songD}

	// 1. 进入本地搜索并确认输入态不会劫持普通字母（包括 t/c/a/e/i）。
	m.openLocalSearch(searchLocalAll)
	for _, ch := range []string{"t", "c", "a", "e", "i"} {
		updated, _ := m.Update(keyPress(ch, rune(ch[0])))
		m = updated.(*Model)
	}
	if m.searchInput != "tcaei" || m.tagsFilter != nil {
		t.Fatalf("输入态普通字母不应被劫持: input=%q tagsFilter=%v", m.searchInput, m.tagsFilter)
	}

	// 2. 关键词（命中缓存歌词）+ 标签过滤。
	m.tagFilter = tagSearchFilter{Tags: []string{"深夜"}}
	m.searchInput = "微风轻吹"
	updated, _ := m.Update(keyPress("", tea.KeyEnter))
	m = updated.(*Model)
	if m.searchEditing {
		t.Fatal("按 enter 提交搜索后应退出编辑态")
	}
	if len(m.localResults) != 1 || m.localResults[0].ID != fx.songA.ID {
		t.Fatalf("歌词语义 + 标签过滤应命中 songA，实际: %+v", m.localResults)
	}
	if len(m.localSearchHits) != 1 || !strings.Contains(m.localSearchHits[0].LyricSnippet, "微风轻吹") {
		t.Fatalf("应保留命中歌词片段: %+v", m.localSearchHits)
	}

	rendered := ansi.Strip(strings.Join(m.renderSearch(14), "\n"))
	for _, want := range []string{"#深夜", "AI 标签：", "#治愈", "歌词命中：", "微风轻吹", "温柔慢节奏女声"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("搜索视图应渲染 %q，实际：\n%s", want, rendered)
		}
	}

	// 3. 空关键词 + 仅标签筛选（本地全部 -> 命中 songA & songB）。
	m.searchInput = ""
	m.searchKeyword = ""
	m.tagFilter = tagSearchFilter{Tags: []string{"深夜"}}
	_ = m.runLocalSearch()
	if len(m.localResults) != 2 {
		t.Fatalf("空关键词 + #深夜 筛选应命中 2 首，实际: %+v", m.localResults)
	}
	renderedEmptyKw := ansi.Strip(strings.Join(m.renderSearch(14), "\n"))
	if !strings.Contains(renderedEmptyKw, "2 条结果") || !strings.Contains(renderedEmptyKw, "筛选：#深夜") {
		t.Fatalf("空关键词标签筛选应显示结果数与筛选条:\n%s", renderedEmptyKw)
	}

	// 4. 空关键词 + 纯音乐筛选（当前歌单 plA -> 命中 songB）。
	inst := true
	m.searchMode = searchLocalPlaylist
	m.tagFilter = tagSearchFilter{Instrumental: &inst}
	_ = m.runLocalSearch()
	if len(m.localResults) != 1 || m.localResults[0].ID != fx.songB.ID {
		t.Fatalf("当前歌单纯音乐筛选应命中 songB，实际: %+v", m.localResults)
	}

	// 5. ctrl+x 清空筛选条件。
	updated, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Mod: tea.ModCtrl}))
	m = updated.(*Model)
	if m.tagFilter.active() || len(m.localResults) != 0 {
		t.Fatalf("ctrl+x 应清空筛选与空关键词结果: filter=%+v len=%d", m.tagFilter, len(m.localResults))
	}
}

func TestTagsFilterOverlayWorkflowAndEmptyState(t *testing.T) {
	// 1. 空状态：曲库尚未打标。
	emptyStore := openTagsTestStore(t)
	mEmpty := fixtureModel()
	mEmpty.store = emptyStore
	mEmpty.width, mEmpty.height = 100, 28
	mEmpty.playlists = nil
	runCmdMessages(mEmpty, mEmpty.openTagsFilter(false))
	emptyText := ansi.Strip(strings.Join(mEmpty.tagsFilterLines(), "\n"))
	if !strings.Contains(emptyText, "暂无 AI 语义标签，可通过 MCP 为曲库打标") {
		t.Fatalf("无标签曲库应渲染空态引导:\n%s", emptyText)
	}

	// 2. 有标签曲库：从曲库按 ctrl+t 打开，多选标签、切换 AND/OR、能量与纯音乐后应用。
	st := openTagsTestStore(t)
	fx := seedTagsTestData(t, st)
	m := fixtureModel()
	m.store = st
	m.width, m.height = 100, 28
	m.view = viewLibrary
	m.playlists = []store.Playlist{fx.plA, fx.plB}
	m.playlistIdx = 0
	m.songs = []store.Song{fx.songA, fx.songB, fx.songD}

	updated, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 't', Mod: tea.ModCtrl}))
	m = updated.(*Model)
	runCmdMessages(m, cmd)
	if m.tagsFilter == nil || len(m.tagsFilter.facets.Tags) < 4 {
		t.Fatalf("应加载全局标签词频: %+v", m.tagsFilter)
	}

	// 第一个高频标签应为「深夜」(2 首)。
	if m.tagsFilter.facets.Tags[0].Tag != "深夜" || m.tagsFilter.facets.Tags[0].Count != 2 {
		t.Fatalf("高频标签排序不符: %+v", m.tagsFilter.facets.Tags)
	}

	// space 勾选第一个标签「深夜」，向下移动到第二个标签并再勾选，切 OR 模式(a)，循环能量(e)与纯音乐(i)。
	updated, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	m = updated.(*Model)
	updated, _ = m.Update(keyPress("j", 'j'))
	m = updated.(*Model)
	updated, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	m = updated.(*Model)
	updated, _ = m.Update(keyPress("a", 'a'))
	m = updated.(*Model)
	if !m.tagsFilter.matchAny || len(m.tagsFilter.selectedTags()) != 2 {
		t.Fatalf("多选与 OR 切换失败: matchAny=%v selected=%v", m.tagsFilter.matchAny, m.tagsFilter.selectedTags())
	}

	// c 清空后再测试仅按能量 high + 人声筛选（应命中 songC）。
	updated, _ = m.Update(keyPress("c", 'c'))
	m = updated.(*Model)
	if len(m.tagsFilter.selectedTags()) != 0 || m.tagsFilter.matchAny {
		t.Fatalf("c 应清空勾选与条件: %+v", m.tagsFilter)
	}
	// e: "" -> low -> medium -> high
	for i := 0; i < 3; i++ {
		updated, _ = m.Update(keyPress("e", 'e'))
		m = updated.(*Model)
	}
	// i: nil -> true(纯音乐) -> false(人声)
	for i := 0; i < 2; i++ {
		updated, _ = m.Update(keyPress("i", 'i'))
		m = updated.(*Model)
	}
	if m.tagsFilter.energy != "high" || m.tagsFilter.instrumental == nil || *m.tagsFilter.instrumental {
		t.Fatalf("能量/纯音乐循环状态不符: energy=%q inst=%v", m.tagsFilter.energy, m.tagsFilter.instrumental)
	}

	// enter 应用 -> 关闭浮层、跳转 viewSearch 并加载命中结果。
	updated, cmd = m.Update(keyPress("", tea.KeyEnter))
	m = updated.(*Model)
	runCmdMessages(m, cmd)
	if m.tagsFilter != nil {
		t.Fatal("按 enter 应用后应关闭标签筛选浮层")
	}
	if m.view != viewSearch || m.searchMode != searchLocalAll {
		t.Fatalf("应用后应进入本地全部搜索: view=%v mode=%v", m.view, m.searchMode)
	}
	if len(m.localResults) != 1 || m.localResults[0].ID != fx.songC.ID {
		t.Fatalf("高能量 + 人声应命中 songC，实际: %+v", m.localResults)
	}

	// 从当前歌单搜索按 ctrl+t 打开时，应限定到当前歌单 plA。
	m.searchMode = searchLocalPlaylist
	m.searchEditing = true
	updated, cmd = m.Update(tea.KeyPressMsg(tea.Key{Code: 't', Mod: tea.ModCtrl}))
	m = updated.(*Model)
	runCmdMessages(m, cmd)
	if m.tagsFilter == nil || m.tagsFilter.playlistID != fx.plA.ID {
		t.Fatalf("在当前歌单搜索输入态按 ctrl+t 应按当前歌单作用域打开: %+v", m.tagsFilter)
	}
	if m.tagsFilter.facets.TaggedCount != 2 || m.tagsFilter.facets.TotalCount != 3 {
		t.Fatalf("当前歌单 plA 标签覆盖率不符: %+v", m.tagsFilter.facets)
	}
}

func TestTrackTagsDetailOverlayAndJumpToSearch(t *testing.T) {
	st := openTagsTestStore(t)
	fx := seedTagsTestData(t, st)

	m := fixtureModel()
	m.store = st
	m.width, m.height = 100, 28
	m.view = viewLibrary
	m.libraryFocus = focusSongs
	m.playlists = []store.Playlist{fx.plA, fx.plB}
	m.playlistIdx = 0
	m.songs = []store.Song{fx.songA, fx.songB, fx.songD}
	m.songIdx = 0
	m.current = &fx.songA

	// 1. 验证歌曲右键菜单包含「查看 AI 标签与摘要」并能触发加载。
	_, _ = m.openSongMenu(hitZone{target: hitLibrarySong, index: 0}, 12, 8)
	if m.menu == nil {
		t.Fatal("应打开歌曲右键菜单")
	}
	foundMenu := false
	for i, item := range m.menu.items {
		if item.act == actTrackTags {
			foundMenu = true
			m.menu.idx = i
			break
		}
	}
	if !foundMenu {
		t.Fatalf("歌曲右键菜单缺少「查看 AI 标签与摘要」: %+v", m.menu.items)
	}
	updated, cmd := m.applyMenu()
	m = updated.(*Model)
	runCmdMessages(m, cmd)
	if m.trackTags == nil || !m.trackTags.detail.Found {
		t.Fatalf("应加载 songA 的 AI 标签详情: %+v", m.trackTags)
	}

	detailText := ansi.Strip(strings.Join(m.trackTagsLines(), "\n"))
	for _, want := range []string{"AI 标签与摘要", "雨后长街", "人声", "低能量", "温柔慢节奏女声", "#深夜", "#治愈", "更新于"} {
		if !strings.Contains(detailText, want) {
			t.Fatalf("单曲标签详情浮层缺少 %q，实际：\n%s", want, detailText)
		}
	}

	// 2. 选中标签 #治愈 并按 enter -> 直接跳转到按该标签过滤的本地搜索。
	updated, _ = m.Update(keyPress("j", 'j'))
	m = updated.(*Model)
	updated, cmd = m.Update(keyPress("", tea.KeyEnter))
	m = updated.(*Model)
	runCmdMessages(m, cmd)
	if m.trackTags != nil {
		t.Fatal("按 enter 跳转检索后应关闭单曲标签详情浮层")
	}
	if m.view != viewSearch || m.searchMode != searchLocalAll {
		t.Fatalf("应跳转到本地全部搜索: view=%v mode=%v", m.view, m.searchMode)
	}
	if len(m.tagFilter.Tags) != 1 || m.tagFilter.Tags[0] != "治愈" {
		t.Fatalf("筛选标签应为 #治愈: %+v", m.tagFilter)
	}
	if len(m.localResults) != 1 || m.localResults[0].ID != fx.songA.ID {
		t.Fatalf("按 #治愈 检索应命中 songA，实际: %+v", m.localResults)
	}

	// 3. 验证歌词右键菜单和命令面板入口。
	m.openLyricsMenu(-1, 10, 10)
	hasLyricsMenu := false
	for _, item := range m.menu.items {
		if item.act == actTrackTags {
			hasLyricsMenu = true
			break
		}
	}
	m.menu = nil
	if !hasLyricsMenu {
		t.Fatal("歌词右键菜单缺少「查看 AI 标签与摘要」")
	}

	hasPalFilter, hasPalDetail := false, false
	for _, item := range m.paletteItems() {
		if item.action == palTagsFilter {
			hasPalFilter = true
		}
		if item.action == palTrackTags {
			hasPalDetail = true
		}
	}
	if !hasPalFilter || !hasPalDetail {
		t.Fatalf("命令面板缺少 AI 标签入口: filter=%v detail=%v", hasPalFilter, hasPalDetail)
	}

	// 4. 未打标曲目空态提示。
	runCmdMessages(m, m.openTrackTags(fx.songD))
	untaggedText := ansi.Strip(strings.Join(m.trackTagsLines(), "\n"))
	if !strings.Contains(untaggedText, "该曲目暂无 AI 语义标签") {
		t.Fatalf("未打标曲目应展示空态说明:\n%s", untaggedText)
	}
}

func TestDaemonClientTagsRPCs(t *testing.T) {
	dir := t.TempDir()
	eng := newTestDaemonEngine()
	reg := source.NewRegistry()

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
	fx := seedTagsTestData(t, st)

	client := NewDaemonClient(dir)
	t.Cleanup(client.Close)

	deadline := time.Now().Add(3 * time.Second)
	for {
		callCtx, callCancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		_, err := client.LibraryTagsList(callCtx, "", 10)
		callCancel()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("daemon library.tags.list RPC 未就绪: %v", err)
		}
		time.Sleep(15 * time.Millisecond)
	}

	m := NewDaemonModel(reg, st, nil, client)
	m.width, m.height = 110, 28
	m.playlists = []store.Playlist{fx.plA, fx.plB}
	m.playlistIdx = 0
	m.songs = []store.Song{fx.songA, fx.songB, fx.songD}
	t.Cleanup(m.shutdown)

	// 1. Daemon 路径拉取 library.tags.list（全库与当前歌单）。
	runCmdMessages(m, m.openTagsFilter(false))
	if m.tagsFilter == nil || m.tagsFilter.err != "" || m.tagsFilter.facets.TaggedCount != 3 {
		t.Fatalf("Daemon library.tags.list(global) 失败: %+v", m.tagsFilter)
	}
	runCmdMessages(m, m.openTagsFilter(true))
	if m.tagsFilter == nil || m.tagsFilter.err != "" || m.tagsFilter.facets.TaggedCount != 2 {
		t.Fatalf("Daemon library.tags.list(playlist) 失败: %+v", m.tagsFilter)
	}
	m.tagsFilter = nil

	// 2. Daemon 路径拉取 library.tags.get（已打标与未打标）。
	runCmdMessages(m, m.openTrackTags(fx.songA))
	if m.trackTags == nil || m.trackTags.err != "" || !m.trackTags.detail.Found || len(m.trackTags.detail.Tags) != 2 {
		t.Fatalf("Daemon library.tags.get(songA) 失败: %+v", m.trackTags)
	}
	runCmdMessages(m, m.openTrackTags(fx.songD))
	if m.trackTags == nil || m.trackTags.err != "" || m.trackTags.detail.Found {
		t.Fatalf("Daemon library.tags.get(songD) 应返回 found=false: %+v", m.trackTags)
	}
	m.trackTags = nil

	// 3. Daemon 路径执行 search.semantic（空关键词纯标签筛选 + 歌词语义关键词筛选）。
	runCmdMessages(m, m.applyTagFilterAndSearch(tagSearchFilter{Tags: []string{"深夜"}}, searchLocalAll, true))
	if m.searchBusy || len(m.localResults) != 2 || len(m.localSearchHits) != 2 {
		t.Fatalf("Daemon search.semantic(tag-only) 失败: busy=%v results=%d hits=%d", m.searchBusy, len(m.localResults), len(m.localSearchHits))
	}

	m.searchKeyword = "微风轻吹"
	runCmdMessages(m, m.runLocalSearch())
	if len(m.localResults) != 1 || m.localResults[0].ID != fx.songA.ID || !strings.Contains(m.localSearchHits[0].LyricSnippet, "微风轻吹") {
		t.Fatalf("Daemon search.semantic(lyric+tag) 失败: results=%+v hits=%+v", m.localResults, m.localSearchHits)
	}
}
