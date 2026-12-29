package tui

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sheyiyuan/zero-beat/core/app"
	corecontrol "github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/daemon"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/audio"
)

func openHistoryTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func seedHistoryTestData(t *testing.T, st *store.Store) (store.Song, store.Song, store.Song) {
	t.Helper()
	now := time.Now()
	s1 := store.NormalizeSong(store.Song{
		Source:   string(source.Bilibili),
		BVID:     "BV1histSong01",
		Page:     1,
		Title:    "深夜循环曲",
		Artist:   "阿哲UP",
		Duration: 210,
	})
	s2 := store.NormalizeSong(store.Song{
		Source:   string(source.NetEase),
		RemoteID: "200881",
		Title:    "雨夜电台",
		Artist:   "林夏",
		Duration: 180,
	})
	s3 := store.NormalizeSong(store.Song{
		Source:   "local",
		RemoteID: "/music/demo.flac",
		Title:    "本地无损测试",
		Artist:   "本地音乐人",
		Duration: 240,
	})
	for _, s := range []store.Song{s1, s2, s3} {
		if _, err := st.UpsertSong(s); err != nil {
			t.Fatalf("写入歌曲失败: %v", err)
		}
	}

	runs := []store.PlayRun{
		{
			PlayID:            "run-1",
			SessionID:         "sess-1",
			SongID:            s1.ID,
			StartedAt:         now.Add(-40 * time.Minute).UnixMilli(),
			EndedAt:           now.Add(-37 * time.Minute).UnixMilli(),
			PlayedMS:          205000,
			DurationMS:        210000,
			EndReason:         "completed",
			ReplayCount:       1,
			SwitchedRepeatOne: true,
			SongTitle:         s1.Title,
			SongArtist:        s1.Artist,
			SongSource:        s1.Source,
		},
		{
			PlayID:       "run-2",
			SessionID:    "sess-1",
			SongID:       s2.ID,
			StartedAt:    now.Add(-20 * time.Minute).UnixMilli(),
			EndedAt:      now.Add(-19 * time.Minute).UnixMilli(),
			PlayedMS:     45000,
			DurationMS:   180000,
			EndReason:    "interrupted",
			AfterRestart: true,
			SongTitle:    s2.Title,
			SongArtist:   s2.Artist,
			SongSource:   s2.Source,
		},
		{
			PlayID:     "run-3",
			SessionID:  "sess-2",
			SongID:     s1.ID,
			StartedAt:  now.Add(-5 * time.Minute).UnixMilli(),
			EndedAt:    now.Add(-2 * time.Minute).UnixMilli(),
			PlayedMS:   190000,
			DurationMS: 210000,
			EndReason:  "completed",
			SongTitle:  s1.Title,
			SongArtist: s1.Artist,
			SongSource: s1.Source,
		},
		{
			PlayID:     "run-4",
			SessionID:  "sess-2",
			SongID:     s3.ID,
			StartedAt:  now.Add(-2 * time.Minute).UnixMilli(),
			EndedAt:    now.Add(-1 * time.Minute).UnixMilli(),
			PlayedMS:   60000,
			DurationMS: 240000,
			EndReason:  "skipped",
			SongTitle:  s3.Title,
			SongArtist: s3.Artist,
			SongSource: s3.Source,
		},
	}
	for _, r := range runs {
		if err := st.UpsertPlayRun(r); err != nil {
			t.Fatalf("写入 play_run 失败: %v", err)
		}
	}

	events := []store.ActivityEvent{
		{
			ID: "ev-01", TS: now.Add(-30 * time.Minute).UnixMilli(), EventType: string(app.EventSessionInterrupted),
			SongID: s2.ID, SongTitle: s2.Title, SongArtist: s2.Artist, SongSource: s2.Source,
			PositionMS: 45000, Payload: `{"reason":"hard_exit","played_ms":45000}`,
		},
		{
			ID: "ev-02", TS: now.Add(-25 * time.Minute).UnixMilli(), EventType: string(app.EventSessionRestore),
			SongID: s2.ID, SongTitle: s2.Title, SongArtist: s2.Artist, SongSource: s2.Source,
			PositionMS: 45000, Payload: `{"after_restart":true,"paused_gap_ms":120000}`,
		},
		{
			ID: "ev-03", TS: now.Add(-15 * time.Minute).UnixMilli(), EventType: string(app.EventModeChange),
			SongID: s1.ID, SongTitle: s1.Title, SongArtist: s1.Artist, SongSource: s1.Source,
			Payload: `{"from":"list_loop","to":"repeat_one"}`,
		},
		{
			ID: "ev-04", TS: now.Add(-10 * time.Minute).UnixMilli(), EventType: string(app.EventQueueAdd),
			SongID: s2.ID, SongTitle: s2.Title, SongArtist: s2.Artist, SongSource: s2.Source,
			Payload: `{"action":"insert_next","index":1}`,
		},
		{
			ID: "ev-05", TS: now.Add(-8 * time.Minute).UnixMilli(), EventType: string(app.EventQueueRemove),
			SongID: s3.ID, SongTitle: s3.Title, SongArtist: s3.Artist, SongSource: s3.Source,
			Payload: `{"index":2,"was_current":false}`,
		},
		{
			ID: "ev-06", TS: now.Add(-6 * time.Minute).UnixMilli(), EventType: string(app.EventSongHide),
			SongID: s3.ID, SongTitle: s3.Title, SongArtist: s3.Artist, SongSource: s3.Source,
		},
		{
			ID: "ev-07", TS: now.Add(-4 * time.Minute).UnixMilli(), EventType: string(app.EventAliasSet),
			SongID: s1.ID, SongTitle: s1.Title, SongArtist: s1.Artist, SongSource: s1.Source,
			Payload: `{"custom_title":"深夜神曲"}`,
		},
		{
			ID: "ev-08", TS: now.Add(-1 * time.Minute).UnixMilli(), EventType: string(app.EventReplay),
			SongID: s1.ID, SongTitle: s1.Title, SongArtist: s1.Artist, SongSource: s1.Source,
			Payload: `{"from_ms":90000,"replay_count":2}`,
		},
	}
	if _, err := st.AppendActivityEvents(events); err != nil {
		t.Fatalf("写入 activity_events 失败: %v", err)
	}
	return s1, s2, s3
}

func TestHistoryVirtualSidebarEntryAndGuards(t *testing.T) {
	st := openHistoryTestStore(t)
	pl, err := st.CreatePlaylist("我的歌单")
	if err != nil {
		t.Fatal(err)
	}
	seedHistoryTestData(t, st)

	m := fixtureModel()
	m.store = st
	m.width, m.height = 120, 30
	m.playlists = []store.Playlist{pl}
	m.playlistIdx = 0
	m.libraryFocus = focusPlaylists

	// 1. 左侧歌单栏应渲染内置虚拟入口 [历] 最近播放，且不写入 SQLite playlists 表。
	rendered := ansi.Strip(strings.Join(m.renderLibrary(m.bodyHeight()), "\n"))
	if !strings.Contains(rendered, "[历]") || !strings.Contains(rendered, "最近播放") {
		t.Fatalf("侧栏应显示 [历] 最近播放:\n%s", rendered)
	}
	dbPlaylists, err := st.ListPlaylists()
	if err != nil || len(dbPlaylists) != 1 || dbPlaylists[0].ID != pl.ID {
		t.Fatalf("虚拟入口不应写入 playlists 表: %+v err=%v", dbPlaylists, err)
	}

	// 2. 向下移动到 [历] 最近播放，自动拉取去重后的最近播放。
	_, cmd := m.Update(keyPress("j", 'j'))
	runCmdMessages(m, cmd)
	if !m.inHistoryPlaylist() {
		t.Fatal("应已选中虚拟入口 [历] 最近播放")
	}
	if len(m.history.recent) != 3 || len(m.songs) != 3 {
		t.Fatalf("去重后应有 3 首最近播放，实际 recent=%d songs=%d", len(m.history.recent), len(m.songs))
	}
	// 确认按 started_at 倒序：s3 最新，其次 s1（累计 2 次），最后 s2（中断 + 续播）。
	if m.history.recent[0].Song.Title != "本地无损测试" || m.history.recent[1].PlayCount != 2 {
		t.Fatalf("最近播放排序或播次不符: %+v", m.history.recent)
	}

	// 3. 保护虚拟入口不可重命名、删除、解锁、合并、移除或进入歌单管理树。
	for _, tc := range []struct {
		name string
		key  tea.Key
		want string
	}{
		{"rename", tea.Key{Text: "R", Code: 'R'}, "不能重命名"},
		{"delete", tea.Key{Text: "D", Code: 'D'}, "不能删除"},
		{"unlock", tea.Key{Text: "U", Code: 'U'}, "不能解锁"},
		{"merge", tea.Key{Text: "S", Code: 'S'}, "不能作为引用源"},
	} {
		_, _ = m.Update(tea.KeyPressMsg(tc.key))
		if m.prompt != promptNone || m.picker != nil {
			t.Fatalf("%s 不应打开编辑提示或选择器: prompt=%v picker=%v", tc.name, m.prompt, m.picker)
		}
		if !strings.Contains(m.note.text, tc.want) {
			t.Fatalf("%s 提示不符: got %q want %q", tc.name, m.note.text, tc.want)
		}
	}

	// 在右栏按 d 移除歌曲应被阻止。
	m.libraryFocus = focusSongs
	_, _ = m.Update(keyPress("d", 'd'))
	if !strings.Contains(m.note.text, "不支持移除") {
		t.Fatalf("历史记录按 d 应提示只读: %q", m.note.text)
	}

	// 按 r 刷新应重新拉取而不报错。
	_, refreshCmd := m.Update(keyPress("r", 'r'))
	if refreshCmd == nil {
		t.Fatal("在最近播放按 r 应返回刷新命令")
	}
	runCmdMessages(m, refreshCmd)
	if m.history.err != "" {
		t.Fatalf("刷新不应报错: %s", m.history.err)
	}

	// 右键虚拟歌单入口不应提供删除/重命名/解锁。
	_, _ = m.openPlaylistMenu(hitZone{target: hitLibraryPlaylist, index: m.historySidebarIndex()}, 5, 5)
	if m.menu == nil {
		t.Fatal("右键 [历] 最近播放应打开菜单")
	}
	for _, forbidden := range []menuAct{actPlaylistRename, actPlaylistDelete, actPlaylistUnlock, actManagePlaylist} {
		if menuHasAct(m.menu, forbidden) {
			t.Fatalf("虚拟入口菜单不应包含 %v: %+v", forbidden, m.menu.items)
		}
	}
	m.menu = nil

	// 右键最近播放歌曲不应提供隐藏或从歌单移除。
	_, _ = m.openSongMenu(hitZone{target: hitLibrarySong, index: 0}, 30, 5)
	if m.menu == nil {
		t.Fatal("右键最近播放曲目应打开歌曲菜单")
	}
	if menuHasAct(m.menu, actHideSong) || menuHasAct(m.menu, actRemove) {
		t.Fatalf("最近播放歌曲菜单不应包含隐藏或移除: %+v", m.menu.items)
	}
}

func TestHistorySubmodesRenderSwitchAndClick(t *testing.T) {
	st := openHistoryTestStore(t)
	seedHistoryTestData(t, st)

	m := fixtureModel()
	m.store = st
	m.width, m.height = 128, 32
	m.playlists = []store.Playlist{{ID: "p1", Title: "普通歌单", Kind: "local"}}

	// 1. 命令面板直达「打开播放记录与听歌统计」。
	m.view = viewQueue
	m.openPalette()
	palFound := false
	for _, item := range m.paletteItems() {
		if item.action == palHistory && strings.Contains(item.label, "播放记录") {
			palFound = true
			break
		}
	}
	if !palFound {
		t.Fatal("命令面板应包含「打开播放记录与听歌统计」")
	}
	cmd := m.runPaletteAction(palHistory)
	runCmdMessages(m, cmd)
	if m.view != viewLibrary || !m.inHistoryPlaylist() || m.libraryFocus != focusSongs {
		t.Fatalf("命令面板应直达曲库并聚焦最近播放: view=%v hist=%v focus=%v", m.view, m.inHistoryPlaylist(), m.libraryFocus)
	}

	// 2. 验证最近播放去重渲染与切换流水（按 o）。
	recentView := ansi.Strip(strings.Join(m.renderLibrary(m.bodyHeight()), "\n"))
	for _, want := range []string{"[最近播放]", "[去重]", "深夜循环曲", "×2", "雨夜电台", "中断", "续播"} {
		if !strings.Contains(recentView, want) {
			t.Fatalf("最近播放视图缺少 %q:\n%s", want, recentView)
		}
	}

	_, dedupeCmd := m.Update(keyPress("o", 'o'))
	runCmdMessages(m, dedupeCmd)
	if m.historyDedupe() || len(m.history.recent) != 4 {
		t.Fatalf("按 o 应切为按次流水（4 条），实际 dedupe=%v len=%d", m.historyDedupe(), len(m.history.recent))
	}
	streamView := ansi.Strip(strings.Join(m.renderLibrary(m.bodyHeight()), "\n"))
	if !strings.Contains(streamView, "[流水]") || !strings.Contains(streamView, "单曲循环") {
		t.Fatalf("流水视图应标注 [流水] 与单曲循环标记:\n%s", streamView)
	}

	// 3. 按 ctrl+e 切到「操作时间线」，检查中文事件标签与筛选切换。
	_, tabCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'e', Mod: tea.ModCtrl}))
	runCmdMessages(m, tabCmd)
	if m.history.tab != historyTabTimeline {
		t.Fatalf("ctrl+e 应切到操作时间线，实际 %v", m.history.tab)
	}
	timelineView := ansi.Strip(strings.Join(m.renderLibrary(m.bodyHeight()), "\n"))
	for _, want := range []string{"[操作时间线]", "[筛选:全部]", "[硬退出中断]", "[重启续播]", "[切单曲循环]", "[加入队列]", "[移除队列]", "[本地隐藏]", "[设置别名]", "[重播]"} {
		if !strings.Contains(timelineView, want) {
			t.Fatalf("时间线视图缺少 %q:\n%s", want, timelineView)
		}
	}

	// 切换时间线筛选：全部 -> 仅播放 -> 仅队列 -> 仅曲库信号。
	_, _ = m.Update(keyPress("o", 'o'))
	if m.history.eventFilter != historyFilterPlayback {
		t.Fatalf("筛选应切到仅播放，实际 %v", m.history.eventFilter)
	}
	_, _ = m.Update(keyPress("o", 'o'))
	if m.history.eventFilter != historyFilterQueue || len(m.filteredHistoryEvents()) != 2 {
		t.Fatalf("筛选应切到仅队列（2 条），实际 filter=%v len=%d", m.history.eventFilter, len(m.filteredHistoryEvents()))
	}
	_, _ = m.Update(keyPress("o", 'o'))
	if m.history.eventFilter != historyFilterLibrary || len(m.filteredHistoryEvents()) != 2 {
		t.Fatalf("筛选应切到仅曲库信号（2 条），实际 filter=%v len=%d", m.history.eventFilter, len(m.filteredHistoryEvents()))
	}

	// 4. 按 Z 或 s 切到「听歌统计」，检查统计指标与 Top 曲目/歌手/来源占比。
	_, statsCmd := m.Update(keyPress("Z", 'Z'))
	runCmdMessages(m, statsCmd)
	if m.history.tab != historyTabStats || !m.history.statsLoaded {
		t.Fatalf("Z 应切到听歌统计，实际 tab=%v loaded=%v", m.history.tab, m.history.statsLoaded)
	}
	statsView := ansi.Strip(strings.Join(m.renderLibrary(m.bodyHeight()), "\n"))
	for _, want := range []string{"[听歌统计]", "总收听时长", "总播放 4 次", "独立曲目 3 首", "完播 2", "切歌 1", "硬退出 1", "重播 1", "切单曲循环 1", "深夜循环曲", "阿哲UP", "B 站", "网易云", "本地"} {
		if !strings.Contains(statsView, want) {
			t.Fatalf("听歌统计视图缺少 %q:\n%s", want, statsView)
		}
	}

	// 5. 顶栏点击切换回「最近播放」，并测试滚轮滚动。
	var recentTabZone hitZone
	foundTab := false
	for _, z := range m.hitZones() {
		if z.target == hitHistoryTab && z.index == int(historyTabRecent) {
			recentTabZone = z
			foundTab = true
			break
		}
	}
	if !foundTab {
		t.Fatal("顶栏应注册最近播放标签点击热区")
	}
	_, clickCmd := m.Update(tea.MouseClickMsg{X: recentTabZone.x + 1, Y: recentTabZone.y, Button: tea.MouseLeft})
	runCmdMessages(m, clickCmd)
	if m.history.tab != historyTabRecent {
		t.Fatalf("点击顶栏标签应切回最近播放，实际 %v", m.history.tab)
	}

	_, _ = m.Update(tea.MouseWheelMsg{X: m.librarySideWidth() + 5, Y: 5, Button: tea.MouseWheelDown})
	if m.songIdx == 0 {
		t.Fatal("滚轮下滚应移动最近播放游标")
	}

	// 6. 帮助文案应包含 [历] 最近播放说明。
	helpText := ansi.Strip(strings.Join(m.helpLines(100), "\n"))
	if !strings.Contains(helpText, "[历] 最近播放") || !strings.Contains(helpText, "听歌统计") {
		t.Fatalf("帮助文案应包含最近播放与听歌统计说明:\n%s", helpText)
	}
}

func TestHistoryPlayFromRecentTimelineAndStats(t *testing.T) {
	st := openHistoryTestStore(t)
	s1, _, s3 := seedHistoryTestData(t, st)

	m := fixtureModel()
	m.store = st
	m.width, m.height = 120, 30
	runCmdMessages(m, m.openHistoryView(historyTabRecent))

	// 1. 最近播放按 Enter 直接播。
	m.songIdx = 0
	_, playCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if playCmd == nil || m.current == nil || m.current.ID != s3.ID {
		t.Fatalf("最近播放按 Enter 应播放第 1 首 %s，实际 current=%+v cmd=%v", s3.ID, m.current, playCmd != nil)
	}

	// 2. 操作时间线选中带 song_id 的事件按 Enter 播放。
	runCmdMessages(m, m.switchHistoryTab(historyTabTimeline))
	m.history.eventIdx = 0 // 最新一条为 ev-08 (s1)
	_, evPlayCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if evPlayCmd == nil || m.current == nil || m.current.ID != s1.ID {
		t.Fatalf("时间线按 Enter 应播放关联曲目 %s，实际 current=%+v", s1.ID, m.current)
	}

	// 3. 听歌统计默认聚焦热门曲目 #1，按 Enter 直接播。
	runCmdMessages(m, m.switchHistoryTab(historyTabStats))
	m.current = nil
	_, statPlayCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if statPlayCmd == nil || m.current == nil || m.current.ID != s1.ID {
		t.Fatalf("听歌统计 Top 曲目按 Enter 应播放 %s，实际 current=%+v", s1.ID, m.current)
	}

	// 4. 别名修改应同步反映到历史记录缓存。
	m.applySongAliasChange(s1.ID, "自定义神曲名")
	if m.history.stats.TopSongs[0].CustomTitle != "自定义神曲名" {
		t.Fatalf("别名修改应同步更新统计 TopSongs: %+v", m.history.stats.TopSongs[0])
	}
}

func TestHistoryEventLabelFormattingCoverage(t *testing.T) {
	cases := []struct {
		ev        historyEventItem
		wantLabel string
		wantPart  string
	}{
		{
			ev:        historyEventItem{EventType: string(app.EventSessionInterrupted), PositionMS: 65000, Payload: map[string]any{"played_ms": float64(60000)}},
			wantLabel: "硬退出中断",
			wantPart:  "已听 1:00",
		},
		{
			ev:        historyEventItem{EventType: string(app.EventSessionRestore), PositionMS: 30000, Payload: map[string]any{"after_restart": true, "paused_gap_ms": float64(90000)}},
			wantLabel: "重启续播",
			wantPart:  "断点 0:30",
		},
		{
			ev:        historyEventItem{EventType: string(app.EventModeChange), Payload: map[string]any{"from": "list_loop", "to": "repeat_one"}},
			wantLabel: "切单曲循环",
			wantPart:  "列表循环 → 单曲循环",
		},
		{
			ev:        historyEventItem{EventType: string(app.EventQueueAdd), Payload: map[string]any{"action": "insert_next"}},
			wantLabel: "加入队列",
			wantPart:  "插到下一首",
		},
		{
			ev:        historyEventItem{EventType: string(app.EventQueueRemove), Payload: map[string]any{"was_current": true}},
			wantLabel: "移除队列",
			wantPart:  "当前曲目",
		},
		{
			ev:        historyEventItem{EventType: string(app.EventSongHide)},
			wantLabel: "本地隐藏",
		},
		{
			ev:        historyEventItem{EventType: string(app.EventAliasSet), Payload: map[string]any{"custom_title": "新名字"}},
			wantLabel: "设置别名",
			wantPart:  "→ 新名字",
		},
	}
	for _, tc := range cases {
		if got := historyEventLabel(tc.ev); got != tc.wantLabel {
			t.Errorf("event=%s label=%q, want %q", tc.ev.EventType, got, tc.wantLabel)
		}
		if tc.wantPart != "" {
			if detail := historyEventDetail(tc.ev); !strings.Contains(detail, tc.wantPart) {
				t.Errorf("event=%s detail=%q, want substring %q", tc.ev.EventType, detail, tc.wantPart)
			}
		}
	}
}

func TestStandaloneActivityRecorderLifecycleAndEvents(t *testing.T) {
	st := openHistoryTestStore(t)
	songA := store.NormalizeSong(store.Song{
		Source: string(source.Bilibili), BVID: "BV1standaloneA", Page: 1, Title: "独立曲A", Artist: "作者A", Duration: 180,
	})
	songB := store.NormalizeSong(store.Song{
		Source: string(source.NetEase), RemoteID: "9001", Title: "独立曲B", Artist: "作者B", Duration: 200,
	})
	_, _ = st.UpsertSong(songA)
	_, _ = st.UpsertSong(songB)

	// 预埋上次未优雅退出的 playing 检查点，验证 Init() 自动补录硬退出中断。
	if err := st.SaveSessionCheckpoint(store.SessionCheckpoint{
		SessionID:     "prev-crash-sess",
		PlayID:        "prev-crash-play",
		SongID:        songB.ID,
		State:         "playing",
		PositionMS:    42000,
		DurationMS:    200000,
		PlayedMS:      40000,
		UpdatedAt:     time.Now().Add(-10 * time.Minute).UnixMilli(),
		CleanShutdown: false,
		SongTitle:     songB.Title,
		SongArtist:    songB.Artist,
		SongSource:    songB.Source,
	}); err != nil {
		t.Fatal(err)
	}

	m := New(nil, st, nil, nil)
	m.width, m.height = 110, 28
	_ = m.Init()
	if m.activity == nil {
		t.Fatal("独立模式 Init() 应初始化 ActivityRecorder")
	}

	// 模拟播放、切单曲循环、重播、队列增删与别名设置。
	m.queue = []store.Song{songA}
	m.queueIdx = 0
	m.current = &songA
	m.state = audio.StatePlaying
	m.position = 35 * time.Second
	m.duration = 180 * time.Second
	m.activityStartPlay(songA, 0, 180000)
	m.activityMarkPlaying(songA, 180000)
	_ = m.setMode(modeLoopOne)
	_ = m.restartCurrentTrack()
	_ = m.enqueueSong(songB)
	m.queueCursor = 1
	_ = m.removeQueueItem()
	_ = m.service().SaveCustomTitle(songA.ID, "独立别名A")

	// 打开历史视图验证 flush 后即可读到记录。
	runCmdMessages(m, m.openHistoryView(historyTabTimeline))
	seen := map[string]bool{}
	for _, ev := range m.history.events {
		seen[ev.EventType] = true
	}
	for _, want := range []app.ActivityEventType{
		app.EventSessionInterrupted,
		app.EventSessionStart,
		app.EventPlayStart,
		app.EventModeChange,
		app.EventReplay,
		app.EventQueueAdd,
		app.EventQueueRemove,
		app.EventAliasSet,
	} {
		if !seen[string(want)] {
			t.Fatalf("独立模式时间线缺少事件 %s，实际已有 %+v", want, seen)
		}
	}

	// shutdown 应调用 StopSession 并停止后台 goroutine，写入 clean_shutdown=true。
	m.shutdown()
	if m.activity != nil {
		t.Fatal("shutdown 后 activity 应置空")
	}
	cp, ok, err := st.LoadSessionCheckpoint()
	if err != nil || !ok || !cp.CleanShutdown {
		t.Fatalf("shutdown 后检查点应为 clean_shutdown=true: ok=%v cp=%+v err=%v", ok, cp, err)
	}
}

func TestDaemonClientHistoryRPCsAndEventRefresh(t *testing.T) {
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
	s1, _, _ := seedHistoryTestData(t, st)

	client := NewDaemonClient(dir)
	t.Cleanup(client.Close)

	// 等待 daemon Unix socket 就绪。
	deadline := time.Now().Add(3 * time.Second)
	for {
		callCtx, callCancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		_, err := client.HistoryStats(callCtx, 5)
		callCancel()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("daemon history RPC 未就绪: %v", err)
		}
		time.Sleep(15 * time.Millisecond)
	}

	m := NewDaemonModel(reg, st, nil, client)
	m.width, m.height = 120, 30
	_ = m.Init()
	t.Cleanup(m.shutdown)
	if m.activity != nil {
		t.Fatal("Daemon 客户端模式不应启动本地 ActivityRecorder")
	}

	// 1. 拉取 history.recent（去重 & 流水）。
	runCmdMessages(m, m.openHistoryView(historyTabRecent))
	if m.history.err != "" || len(m.history.recent) != 3 {
		t.Fatalf("Daemon history.recent(dedupe=true) 失败: err=%q len=%d", m.history.err, len(m.history.recent))
	}
	runCmdMessages(m, m.toggleHistoryDedupe())
	if m.history.err != "" || len(m.history.recent) != 4 {
		t.Fatalf("Daemon history.recent(dedupe=false) 失败: err=%q len=%d", m.history.err, len(m.history.recent))
	}

	// 2. 拉取 history.events。
	runCmdMessages(m, m.switchHistoryTab(historyTabTimeline))
	if m.history.err != "" || len(m.history.events) < 8 {
		t.Fatalf("Daemon history.events 失败: err=%q len=%d", m.history.err, len(m.history.events))
	}

	// 3. 拉取 history.stats。
	runCmdMessages(m, m.switchHistoryTab(historyTabStats))
	if m.history.err != "" || !m.history.statsLoaded || m.history.stats.TotalPlays != 4 || len(m.history.stats.TopSongs) == 0 {
		t.Fatalf("Daemon history.stats 失败: err=%q stats=%+v", m.history.err, m.history.stats)
	}
	if m.history.stats.TopSongs[0].SongID != s1.ID || m.history.stats.TopSongs[0].Completed != 2 {
		t.Fatalf("Daemon TopSongs 映射不符: %+v", m.history.stats.TopSongs[0])
	}

	// 4. 处于 [历] 最近播放时收到 playback.track_changed / library.changed 应触发按需刷新。
	rawTrack, _ := json.Marshal(map[string]any{
		"track": map[string]any{"id": s1.ID, "title": s1.Title, "source": s1.Source},
	})
	if cmd := m.applyDaemonEvent(daemonEventMsg{event: corecontrol.Event{Type: "playback.track_changed", Data: rawTrack}}); cmd == nil {
		t.Fatal("处于最近播放时收到 playback.track_changed 应返回刷新命令")
	}
	if cmd := m.applyDaemonEvent(daemonEventMsg{event: corecontrol.Event{Type: "library.changed"}}); cmd == nil {
		t.Fatal("处于最近播放时收到 library.changed 应返回刷新命令")
	}
}
