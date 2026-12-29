package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sheyiyuan/zero-beat/core/app"
	corecontrol "github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	syncpkg "github.com/sheyiyuan/zero-beat/core/sync"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

func TestViewRegistryCompleteness(t *testing.T) {
	if len(viewNames) != int(viewCount) {
		t.Fatalf("viewNames 长度 %d != viewCount %d", len(viewNames), viewCount)
	}
	m := fixtureModel()
	m.width, m.height = 100, 30
	m.mix = &mixState{
		items:    m.playlists,
		selected: map[string]bool{},
	}
	m.syncConflicts = syncpkg.ConflictIndex{
		TxID: "tx-1",
		Entities: []syncpkg.ConflictEntity{
			{Entity: "playlist:p1", Kind: syncpkg.KindPlaylist, Title: "歌单1"},
		},
	}
	m.syncChoices = map[string]syncpkg.Choice{}

	for v := view(0); v < viewCount; v++ {
		spec := viewSpecs[v]
		if strings.TrimSpace(spec.name) == "" {
			t.Fatalf("view %d 缺少 name", v)
		}
		if viewNames[v] != spec.name {
			t.Fatalf("viewNames[%d]=%q != viewSpecs[%d].name=%q", v, viewNames[v], v, spec.name)
		}
		if spec.renderBody == nil {
			t.Fatalf("view %s 缺少 renderBody", spec.name)
		}
		if spec.hintLine == nil {
			t.Fatalf("view %s 缺少 hintLine", spec.name)
		}
		if spec.handleKey == nil {
			t.Fatalf("view %s 缺少 handleKey", spec.name)
		}
		if spec.handleWheel == nil && !spec.wheelNoop {
			t.Fatalf("view %s 必须配置 handleWheel 或显式声明 wheelNoop", spec.name)
		}
		m.view = v
		frame := m.View().Content
		assertFrame(t, frame, m.width, m.height)
	}
}

func TestNavMenuMatchesTabCycle(t *testing.T) {
	m := fixtureModel()
	m.width, m.height = 100, 30
	pages := m.activeNavPages()
	if len(pages) == 0 {
		t.Fatal("activeNavPages 不应为空")
	}

	m.openPageMenu(6, 1)
	if m.menu == nil || len(m.menu.items) != len(pages) {
		t.Fatalf("页面菜单项数 %d != activeNavPages %d", len(m.menu.items), len(pages))
	}
	for i, item := range m.menu.items {
		if item.label != pages[i].name {
			t.Fatalf("菜单项[%d] label=%q != navSpecs[%d]=%q", i, item.label, i, pages[i].name)
		}
		if len(item.hint) == 1 && item.hint[0] >= '1' && item.hint[0] <= '9' {
			t.Fatalf("菜单项[%d] 不应再显示 1-9 数字提示: %+v", i, item)
		}
	}
	m.menu = nil

	// 正向 Tab 完整一轮必须与 activeNavPages() 严格一致。
	_ = m.switchView(viewLibrary)
	for step := 1; step <= len(pages); step++ {
		want := pages[step%len(pages)]
		updated, _ := m.Update(keyPress("", tea.KeyTab))
		m = updated.(*Model)
		if m.view != want.view || (want.view == viewSearch && (m.searchMode == searchSource) != (want.mode == searchSource)) {
			t.Fatalf("第 %d 次 Tab: got view=%s mode=%v, want view=%s mode=%v", step, viewNames[m.view], m.searchMode, viewNames[want.view], want.mode)
		}
	}

	// 命令面板必须包含全部 activeNavPages() 的直达项。
	palItems := m.paletteItems()
	for i, nav := range pages {
		found := false
		for _, item := range palItems {
			if item.hasNav && item.navIdx == i {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("命令面板缺少页面直达项: %s", nav.name)
		}
	}
}

func TestOverlayStackConsistency(t *testing.T) {
	setupOverlay := func(name string) *Model {
		m := fixtureModel()
		m.width, m.height = 100, 30
		m.lyricLoaded = true
		m.lyricLines = []lyrics.Line{{StartMS: 0, Text: "测试歌词"}}
		switch name {
		case "daemonDisconnected":
			m.daemonDisconnected = true
		case "menu":
			m.openPageMenu(6, 1)
		case "content":
			m.content = &contentPopup{kind: contentRelated, song: m.songs[0], related: []source.Candidate{{Track: source.Track{Source: source.Bilibili, ExternalID: "BV1x", Title: "推荐1"}}}}
		case "browse":
			m.browse = &browseState{result: source.BrowsePage{Title: "浏览", Entries: []source.BrowseEntry{{Title: "栏目", Ref: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRanking, ID: "3"}}}}}
		case "tagsFilter":
			m.tagsFilter = &tagsFilterState{facets: tagFacetsData{Tags: []tagFacetItem{{Tag: "深夜", Count: 2}}, TaggedCount: 2, TotalCount: 2}, selected: map[string]string{}}
		case "trackTags":
			m.trackTags = &trackTagsState{song: m.songs[0], detail: trackTagsDetail{SongID: m.songs[0].ID, Found: true, Tags: []string{"深夜"}, Summary: "测试摘要"}}
		case "aliasEdit":
			m.openAliasEditor(m.songs[0])
		case "clip":
			m.clip = &clipState{songID: m.songs[0].ID, startMS: 1000, endMS: 5000}
		case "lyricBind":
			m.lyricBind = &lyricBindState{song: m.songs[0], query: "夜航星", cands: []app.LyricCandidate{{Kind: store.BindingKindLRCLIB, LRCLIBID: 1, Title: "夜航星", HasSynced: true, Known: true}}}
		case "picker":
			m.picker = &targetPickerState{mode: targetPickerAddSong, song: m.songs[0], items: []playlistTarget{{ID: "local-default", Title: "本地歌单", Kind: "local"}}}
		case "helpPopup":
			m.helpPopup = true
		case "aboutPopup":
			m.aboutPopup = true
		case "palette":
			m.openPalette()
		case "prompt":
			m.beginPrompt(promptNewPlaylist)
		default:
			t.Fatalf("未知浮层 %q", name)
		}
		return m
	}

	for _, spec := range overlaySpecs {
		t.Run(spec.name, func(t *testing.T) {
			m := setupOverlay(spec.name)
			if active := m.activeOverlay(); active == nil || active.name != spec.name {
				t.Fatalf("期望激活浮层 %s，实际 %+v", spec.name, active)
			}
			// 渲染不 panic
			assertFrame(t, m.View().Content, m.width, m.height)

			// 点击底部歌词条绝不能穿透到 viewLyrics。
			updated, _ := m.Update(tea.MouseClickMsg{X: 10, Y: m.height - 4, Button: tea.MouseLeft})
			mm := updated.(*Model)
			if mm.view == viewLyrics {
				t.Fatalf("浮层 %s 激活时点击穿透到了歌词页", spec.name)
			}

			// 按键不能泄漏到后台页面切换（如按 T 进入歌词页）。
			m2 := setupOverlay(spec.name)
			updated2, _ := m2.Update(tea.KeyPressMsg(tea.Key{Code: 't', Text: "T"}))
			mm2 := updated2.(*Model)
			if mm2.view == viewLyrics {
				t.Fatalf("浮层 %s 激活时按键 T 泄漏到了后台", spec.name)
			}
		})
	}

	// 验证滚轮与层级优先级：上层 aliasEdit 盖住下层 helpPopup 时，滚轮不会穿透滚动 helpPopup。
	m := fixtureModel()
	m.width, m.height = 100, 30
	m.helpPopup = true
	m.helpPopupOffset = 0
	m.openAliasEditor(m.songs[0])
	updated, _ := m.Update(tea.MouseWheelMsg{X: 50, Y: 15, Button: tea.MouseWheelDown})
	mm := updated.(*Model)
	if mm.helpPopupOffset != 0 {
		t.Fatalf("上层 aliasEdit 激活时滚轮不应穿透到 helpPopup: offset=%d", mm.helpPopupOffset)
	}

	// 验证 textInputFocused 与 handlePaste 覆盖 daemonDisconnected / lyricBind / picker。
	m = fixtureModel()
	m.daemonDisconnected = true
	m.palette = &paletteState{mode: paletteCommands}
	if m.textInputFocused() {
		t.Fatal("daemonDisconnected 位于最顶层时 textInputFocused 必须为 false")
	}

	m = fixtureModel()
	m.lyricBind = &lyricBindState{song: m.songs[0], stage: bindStageSearch, editing: false}
	if m.textInputFocused() {
		t.Fatal("lyricBind 列表态 textInputFocused 应为 false")
	}
	m.lyricBind.editing = true
	if !m.textInputFocused() {
		t.Fatal("lyricBind 搜索编辑态 textInputFocused 应为 true")
	}
	_ = m.handlePaste("晴天")
	if m.lyricBind.query != "晴天" {
		t.Fatalf("lyricBind 搜索编辑态粘贴失败: %q", m.lyricBind.query)
	}
	m.lyricBind.stage = bindStageInput
	m.lyricBind.editing = false
	if !m.textInputFocused() {
		t.Fatal("lyricBind 链接输入态 textInputFocused 应为 true")
	}
	_ = m.handlePaste("netease:12345")
	if m.lyricBind.input != "netease:12345" {
		t.Fatalf("lyricBind 链接输入态粘贴失败: %q", m.lyricBind.input)
	}

	m = fixtureModel()
	m.picker = &targetPickerState{mode: targetPickerAddSong, song: m.songs[0]}
	_ = m.handlePaste("通勤")
	if m.picker.filter != "通勤" {
		t.Fatalf("picker 粘贴过滤词失败: %q", m.picker.filter)
	}
}

func TestSwitchViewCleanupAndLoginHeaderClick(t *testing.T) {
	m := fixtureModel()
	m.width, m.height = 100, 30
	_ = m.switchView(viewSync)
	m.syncEdit = "pass"
	m.syncInput = "secret-input"
	m.syncPass = "secret-passphrase"

	if !m.hardModal() || !m.textInputFocused() {
		t.Fatal("viewSync 编辑态应触发 hardModal 与 textInputFocused")
	}
	// 编辑态下点底栏歌词条不能切走。
	m.lyricLoaded = true
	m.lyricLines = []lyrics.Line{{StartMS: 0, Text: "歌词"}}
	updated, _ := m.Update(tea.MouseClickMsg{X: 10, Y: m.height - 4, Button: tea.MouseLeft})
	mm := updated.(*Model)
	if mm.view != viewSync {
		t.Fatalf("viewSync 编辑态点击歌词条不应切走，实际 %v", viewNames[mm.view])
	}

	// 退出编辑后经 switchView 切走，口令缓冲必须被自动清空。
	mm.syncEdit = ""
	_ = mm.switchView(viewLibrary)
	if mm.syncPass != "" || mm.syncEdit != "" || mm.syncInput != "" {
		t.Fatalf("离开 viewSync 后未清空同步敏感状态: edit=%q input=%q pass=%q", mm.syncEdit, mm.syncInput, mm.syncPass)
	}

	// 离开 viewMix 时 m.mix 自动清空。
	_ = mm.switchView(viewMix)
	mm.mix = &mixState{items: mm.playlists, selected: map[string]bool{}}
	_ = mm.switchView(viewQueue)
	if mm.mix != nil {
		t.Fatal("离开 viewMix 时 m.mix 应自动清空")
	}

	// 登录页顶栏「页面菜单」可点击，且内容区不误触。
	_ = mm.switchView(viewLogin)
	if mm.hardModal() {
		t.Fatal("viewLogin 本身不应阻塞顶栏点击")
	}
	pageZone := findZone(t, mm, hitPageMenu)
	updated, _ = mm.Update(tea.MouseClickMsg{X: pageZone.x + 1, Y: pageZone.y, Button: tea.MouseLeft})
	mm = updated.(*Model)
	if mm.menu == nil || mm.menu.kind != menuPage {
		t.Fatalf("登录页点击顶栏页面名应打开页面菜单，实际 %+v", mm.menu)
	}
}

func TestNumberKeysRemovedAndCustomKeymapWorks(t *testing.T) {
	m := fixtureModel()
	m.view = viewLibrary
	for _, ch := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"} {
		updated, _ := m.Update(keyPress(ch, rune(ch[0])))
		m = updated.(*Model)
		if m.view != viewLibrary {
			t.Fatalf("默认配置下按裸数字键 %s 不应再切页，实际切到了 %s", ch, viewNames[m.view])
		}
	}

	// 用户在 keymap.toml 自定义数字键绑定应正常工作。
	dir := t.TempDir()
	kmPath := filepath.Join(dir, "keymap.toml")
	if err := os.WriteFile(kmPath, []byte("[keys]\ndiscover = [\"2\"]\nlibrary_view = [\"1\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	km, err := keymap.Load(kmPath)
	if err != nil {
		t.Fatal(err)
	}
	m.keys = km
	updated, _ := m.Update(keyPress("2", '2'))
	m = updated.(*Model)
	if m.view != viewDiscover {
		t.Fatalf("用户绑定 discover=2 应切到发现页，实际 %s", viewNames[m.view])
	}
	updated, _ = m.Update(keyPress("1", '1'))
	m = updated.(*Model)
	if m.view != viewLibrary {
		t.Fatalf("用户绑定 library_view=1 应切回曲库，实际 %s", viewNames[m.view])
	}
}

func TestOpenSourceAliasVideoPartsAndBadge(t *testing.T) {
	m, biliSrc := browseFixture()
	biliSrc.id = source.Bilibili
	biliSrc.name = "哔哩哔哩"
	biliSrc.mark = "B"
	biliSrc.browseFn = func(_ context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
		return source.BrowsePage{Title: "分P:" + ref.ID, Page: page}, nil
	}
	m.sources = source.NewRegistry(biliSrc)
	m.width, m.height = 100, 30

	biliMulti := store.NormalizeSong(store.Song{
		Source:    string(source.Bilibili),
		BVID:      "BV1multi001",
		Page:      1,
		PartCount: 4,
		Title:     "多P合集曲",
		Artist:    "UP主",
		Duration:  180,
	})
	biliUnknownParts := store.NormalizeSong(store.Song{
		Source: string(source.Bilibili),
		BVID:   "BV1single02",
		Page:   1,
		Title:  "未知分P数视频",
		Artist: "UP主",
	})
	m.songs = []store.Song{biliMulti, biliUnknownParts}
	m.queue = []store.Song{biliMulti}
	m.localResults = []store.Song{biliMulti}
	m.downloadItems = []downloadItem{{entry: store.DownloadEntry{Download: store.Download{SongID: biliMulti.ID, Size: 1024}, Song: biliMulti}}}
	m.libraryFocus = focusSongs
	m.songIdx = 0

	// 曲库 / 队列 / 本地搜索 / 下载均渲染 [4P] 徽标。
	for _, tc := range []struct {
		name string
		v    view
	}{
		{"library", viewLibrary},
		{"queue", viewQueue},
		{"localSearch", viewSearch},
		{"downloads", viewDownloads},
	} {
		m.view = tc.v
		if tc.v == viewSearch {
			m.searchMode = searchLocalAll
		}
		out := ansi.Strip(m.View().Content)
		if !strings.Contains(out, "[4P]") {
			t.Fatalf("%s 视图缺少 [4P] 徽标:\n%s", tc.name, out)
		}
	}

	// 曲库选中 PartCount==0 的 B 站歌曲，按 P 依然能打开分 P 列表。
	m.view = viewLibrary
	m.songIdx = 1
	cmd := contentText(m, "P")
	if cmd == nil || m.browse == nil || m.browse.ref != (source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseVideoParts, ID: "BV1single02"}) {
		t.Fatalf("PartCount==0 的 B 站曲目按 P 应打开分 P 浏览: %+v", m.browse)
	}
	m.closeBrowse()

	// 相关推荐浮层按 P 打开分 P。
	m.content = &contentPopup{
		kind: contentRelated,
		song: biliMulti,
		related: []source.Candidate{
			{Track: source.Track{Source: source.Bilibili, ExternalID: "BV1rel0003", Title: "推荐多P"}},
		},
	}
	cmd = contentText(m, "P")
	if cmd == nil || m.content != nil || m.browse == nil || m.browse.ref.ID != "BV1rel0003" {
		t.Fatalf("相关推荐按 P 应打开分 P 浏览: content=%v browse=%+v", m.content, m.browse)
	}
	m.closeBrowse()

	// F2 打开歌名别名编辑器，Ctrl+O 在来源打开（并兼容仅填 BVID）。
	updated, _ := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyF2}))
	m = updated.(*Model)
	if m.aliasEdit == nil || m.aliasEdit.song.ID != biliUnknownParts.ID {
		t.Fatalf("F2 应打开别名编辑器: %+v", m.aliasEdit)
	}
	m.aliasEdit = nil

	var opened []string
	prev := openExternalURL
	openExternalURL = func(raw string) error { opened = append(opened, raw); return nil }
	t.Cleanup(func() { openExternalURL = prev })
	_, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: 'o', Mod: tea.ModCtrl}))
	if len(opened) != 1 || opened[0] != "https://www.bilibili.com/video/BV1single02" {
		t.Fatalf("Ctrl+O 应通过 ExternalID 打开 B 站视频，实际: %v", opened)
	}
}

func TestDaemonMetadataEventsAndBypassFixes(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "daemon.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	m := fixtureModel()
	m.store = st
	client := NewDaemonClient(t.TempDir())
	t.Cleanup(client.Close)
	m.AttachDaemon(client)
	// 1. resolveDaemonSong 完整还原未入库曲目与清空别名。
	info := &daemonSongInfo{
		ID:            "bilibili:BV1meta99:2",
		Title:         "别名展示名",
		CustomTitle:   "别名展示名",
		OriginalTitle: "真实原标题",
		Artist:        "作者A",
		Album:         "专辑B",
		Duration:      245,
		Cover:         "https://example.invalid/c.jpg",
		Source:        "bilibili",
		RemoteID:      "BV1meta99",
		Page:          2,
		CID:           123456,
		PartCount:     6,
	}
	resolved := m.resolveDaemonSong(info)
	if resolved == nil || resolved.Title != "真实原标题" || resolved.CustomTitle != "别名展示名" ||
		resolved.RemoteID != "BV1meta99" || resolved.Page != 2 || resolved.CID != 123456 ||
		resolved.Album != "专辑B" || resolved.Duration != 245 || resolved.Cover != "https://example.invalid/c.jpg" ||
		resolved.PartCount != 6 {
		t.Fatalf("resolveDaemonSong 还原不完整: %+v", resolved)
	}
	// 清空别名同步：入库含别名曲目收到空 CustomTitle 时应同步清空。
	_, _ = st.UpsertSong(*resolved)
	_ = st.SetCustomTitle(resolved.ID, "旧别名")
	clearedInfo := *info
	clearedInfo.Title = "真实原标题"
	clearedInfo.CustomTitle = ""
	resolvedCleared := m.resolveDaemonSong(&clearedInfo)
	if resolvedCleared.CustomTitle != "" {
		t.Fatalf("清空后的 CustomTitle 未同步: %+v", resolvedCleared)
	}

	// 2. playback.failed 与 queue.ended 事件处理。
	_ = m.applyDaemonEvent(daemonEventMsg{event: corecontrol.Event{
		Type: corecontrol.EventPlaybackFailed,
		Data: json.RawMessage(`{"notice":"拉流超时"}`),
	}})
	if !m.note.isErr || !strings.Contains(m.note.text, "拉流超时") || m.state != media.StateFailed {
		t.Fatalf("playback.failed 未正确提示: state=%v note=%+v", m.state, m.note)
	}
	_ = m.applyDaemonEvent(daemonEventMsg{event: corecontrol.Event{
		Type: corecontrol.EventQueueEnded,
		Data: json.RawMessage(`{"length":2}`),
	}})
	if m.note.isErr || m.note.text != "已播放到队尾" {
		t.Fatalf("queue.ended 提示异常: %+v", m.note)
	}

	// 3. settings.get 解析 auto_gain_supported=false 反映到命令面板。
	unsupported := false
	_ = m.applyDaemonSnapshot(daemonSnapshotMsg{
		settings: daemonSettings{AutoGainSupported: &unsupported},
	})
	if m.autoGainSupported() {
		t.Fatal("Daemon 返回 auto_gain_supported=false 时 autoGainSupported 应为 false")
	}
	foundAutoGainUnavailable := false
	for _, item := range m.paletteItems() {
		if item.action == palAutoGain && strings.Contains(item.label, "不可用") {
			foundAutoGainUnavailable = true
		}
	}
	if !foundAutoGainUnavailable {
		t.Fatal("Daemon 模式下命令面板应显示「自动响度均衡：不可用」")
	}

	// 4. library.changed 在下载页触发刷新 & 异步拉取别名变化重拉歌词。
	m.current = resolved
	m.view = viewDownloads
	m.downloadsBusy = false
	cmd := m.applyDaemonEvent(daemonEventMsg{event: corecontrol.Event{Type: "library.changed"}})
	if cmd == nil || !m.downloadsBusy {
		t.Fatalf("library.changed 未刷新下载页: cmd=%v busy=%v", cmd != nil, m.downloadsBusy)
	}
	_, aliasCmd := m.Update(daemonAliasLoadedMsg{songID: resolved.ID, customTitle: "外部修改别名"})
	if aliasCmd == nil || m.current.CustomTitle != "外部修改别名" {
		t.Fatalf("daemonAliasLoadedMsg 未同步别名或触发歌词刷新: cmd=%v cur=%+v", aliasCmd != nil, m.current)
	}

	// 5. 相关推荐 Enter 在 Daemon 模式不覆写本地队列。
	m.queue = []store.Song{m.songs[0]}
	m.content = &contentPopup{
		kind: contentRelated,
		song: m.songs[0],
		related: []source.Candidate{
			{Track: source.Track{Source: source.Bilibili, ExternalID: "BV1newrec", Title: "新推荐"}},
		},
	}
	recCmd := m.playRelatedIndex(0)
	if recCmd == nil || len(m.queue) != 1 || m.content != nil {
		t.Fatalf("Daemon 模式播放相关推荐不应覆写本地队列: cmd=%v queue=%d", recCmd != nil, len(m.queue))
	}

	// 6. clipPosition 在 Daemon 模式走 daemonLivePosition，saveClip 返回重播命令。
	m.state = media.StatePlaying
	m.duration = 60 * time.Second
	m.daemonPosBase = 10 * time.Second
	m.daemonPosAt = time.Now().Add(-2 * time.Second)
	if pos := m.clipPosition(); pos < 11*time.Second {
		t.Fatalf("Daemon 模式 clipPosition 应走平滑插值位置，实际 %v", pos)
	}
	m.clip = &clipState{songID: m.current.ID, token: "1", startMS: 5000, endMS: 20000}
	if clipCmd := m.saveClip(); clipCmd == nil || !m.clip.busy {
		t.Fatalf("Daemon 模式保存片段应发 clip.edit 命令: cmd=%v clip=%+v", clipCmd != nil, m.clip)
	}
	m.Update(daemonClipSavedMsg{songID: m.current.ID, clip: store.Clip{StartMS: 5000, EndMS: 20000}, action: "save"})
	if m.clip != nil || !strings.Contains(m.note.text, "已保存片段") || m.activeClip().StartMS != 5000 {
		t.Fatalf("Daemon 模式保存片段回调异常: clip=%+v note=%+v active=%+v", m.clip, m.note, m.activeClip())
	}
}

func TestKeymapPlayPauseMenusAndMouseUpgrades(t *testing.T) {
	// 1. 重绑 PlayPause 后生效。
	dir := t.TempDir()
	kmPath := filepath.Join(dir, "keymap.toml")
	if err := os.WriteFile(kmPath, []byte("[keys]\nplay_pause = [\"F9\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	km, err := keymap.Load(kmPath)
	if err != nil {
		t.Fatal(err)
	}
	m := fixtureModel()
	m.keys = km
	m.width, m.height = 100, 30
	m.state = media.StatePlaying
	m.engine = nil
	// 空格不再触发暂停，F9 触发。
	_, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	if m.state != media.StatePlaying {
		t.Fatal("重绑 play_pause=F9 后空格不应再触发暂停")
	}

	// 2. 静音提示使用配置键位（默认小写 m 而非大写 M）。
	m = fixtureModel()
	_ = m.toggleMute()
	if !strings.Contains(m.note.text, "m 恢复") {
		t.Fatalf("静音提示应使用 firstKey(Mute)=m，实际 %q", m.note.text)
	}

	// 3. 下载页按 a（加入歌单）与 e（下一首），队列页按 E（入队末尾），selectedViewSong 支持下载页。
	m = fixtureModel()
	m.width, m.height = 100, 30
	m.view = viewDownloads
	dlSong := store.NormalizeSong(store.Song{Source: "bilibili", BVID: "BV1dlonly99", Page: 1, Title: "下载曲目"})
	m.downloadItems = []downloadItem{{entry: store.DownloadEntry{Download: store.Download{SongID: dlSong.ID}, Song: dlSong}}}
	m.downloadIdx = 0
	if sel, ok := m.selectedViewSong(); !ok || sel.ID != dlSong.ID {
		t.Fatalf("selectedViewSong 在下载页应返回选中曲目: ok=%v sel=%+v", ok, sel)
	}
	_, _ = m.Update(keyPress("a", 'a'))
	if m.picker == nil {
		t.Fatal("下载页按 a 应打开加入歌单选择器")
	}
	m.picker = nil
	qBefore := len(m.queue)
	_, _ = m.Update(keyPress("e", 'e'))
	if len(m.queue) != qBefore+1 || m.queue[m.queueIdx+1].ID != dlSong.ID {
		t.Fatalf("下载页按 e 应插入下一首: %d -> %d (queue=%+v)", qBefore, len(m.queue), m.queue)
	}

	m.view = viewQueue
	m.queueCursor = 0
	qBefore = len(m.queue)
	_, _ = m.Update(keyPress("E", 'E'))
	if len(m.queue) != qBefore+1 {
		t.Fatalf("队列页按 E 应追加到队尾: %d -> %d", qBefore, len(m.queue))
	}

	// 4. 冻结歌单禁用 openPlaylistListMenu 刷新、actAddFolder 无 N 提示、非曲库页命令面板隐藏歌单动作。
	m = fixtureModel()
	m.playlists = []store.Playlist{{ID: "r1", Title: "冻结单", Kind: "remote", Frozen: true}}
	m.playlistIdx = 0
	_, _ = m.openPlaylistListMenu(4, 4)
	for _, item := range m.menu.items {
		if item.act == actPlaylistRefresh && !item.disabled {
			t.Fatal("冻结歌单在歌单列表菜单不应允许刷新")
		}
		if item.act == actAddFolder && item.hint != "" {
			t.Fatalf("actAddFolder 不应误标快捷键提示: %+v", item)
		}
	}
	m.menu = nil
	m.view = viewQueue
	for _, item := range m.paletteItems() {
		if item.action == palUnlock || item.action == palEditMix || item.action == palRescanFolder || item.action == palSetFolderRoot {
			t.Fatalf("非曲库页命令面板不应出现歌单管理命令: %+v", item)
		}
	}

	// 5. palette 滚轮 + 点击直接执行、daemonDisconnected 点击按钮。
	m = fixtureModel()
	m.width, m.height = 100, 16
	m.openPalette()
	lines := m.paletteLines()
	if len(lines) > m.height {
		t.Fatalf("窄高终端下 paletteLines 不应溢出高度: lines=%d height=%d", len(lines), m.height)
	}
	_, _ = m.Update(tea.MouseWheelMsg{X: 50, Y: 8, Button: tea.MouseWheelDown})
	if m.palette.idx != 1 {
		t.Fatalf("palette 滚轮下滚应移动光标，实际 %d", m.palette.idx)
	}
	m.palette.input = "关于"
	lines = m.paletteLines()
	left, top, _, _, ok := overlayBoxBounds(lines, m.width, m.height)
	if !ok {
		t.Fatal("palette overlayBoxBounds 失败")
	}
	updated, _ := m.Update(tea.MouseClickMsg{X: left + 4, Y: top + 2, Button: tea.MouseLeft})
	mm := updated.(*Model)
	if mm.palette != nil || !mm.aboutPopup {
		t.Fatalf("点击命令面板「关于」项应直接执行: palette=%v about=%v", mm.palette != nil, mm.aboutPopup)
	}

	m = fixtureModel()
	m.width, m.height = 100, 30
	m.daemonDisconnected = true
	dLines, optStart := m.daemonDisconnectLayout()
	dLeft, dTop, _, _, ok := overlayBoxBounds(dLines, m.width, m.height)
	if !ok {
		t.Fatal("daemonDisconnectLayout 失败")
	}
	_, quitCmd := m.Update(tea.MouseClickMsg{X: dLeft + 4, Y: dTop + optStart + 1, Button: tea.MouseLeft})
	if quitCmd == nil {
		t.Fatal("点击断连弹窗「关闭窗口」按钮应触发退出命令")
	}
}
