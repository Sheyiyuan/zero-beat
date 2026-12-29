package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

const (
	virtualHistoryPlaylistID = "virtual:history"
	historyRecentFetchLimit  = 100
	historyEventsFetchLimit  = 200
	historyStatsTopLimit     = 10
)

type historyTab int

const (
	historyTabRecent historyTab = iota
	historyTabTimeline
	historyTabStats
	historyTabCount
)

func (t historyTab) label() string {
	switch t {
	case historyTabTimeline:
		return "操作时间线"
	case historyTabStats:
		return "听歌统计"
	default:
		return "最近播放"
	}
}

type historyRecentItem struct {
	PlayID            string
	SessionID         string
	Song              store.Song
	PlaylistID        string
	Origin            string
	StartedAt         int64
	EndedAt           int64
	PlayedMS          int64
	DurationMS        int64
	EndReason         string
	PlayCount         int
	ReplayCount       int
	PauseCount        int
	SeekCount         int
	SwitchedRepeatOne bool
	AfterRestart      bool
	DeviceID          string
}

type historyEventItem struct {
	ID         string
	TS         int64
	SessionID  string
	PlayID     string
	DeviceID   string
	Client     string
	EventType  string
	SongID     string
	PlaylistID string
	PositionMS int64
	DurationMS int64
	SongTitle  string
	SongArtist string
	SongSource string
	Payload    map[string]any
}

type historyState struct {
	tab         historyTab
	dedupeOff   bool // false = 按 song_id 去重（默认），true = 按次流水
	eventFilter historyEventFilter

	recent      []historyRecentItem
	events      []historyEventItem
	stats       store.ListeningStats
	statsLoaded bool

	eventIdx int
	statsIdx int

	busy bool
	err  string
	gen  int
}

type historyLoadedMsg struct {
	gen    int
	tab    historyTab
	dedupe bool
	recent []historyRecentItem
	events []historyEventItem
	stats  store.ListeningStats
	err    error
}

// ---- 虚拟歌单入口与状态切换 ----

func (m *Model) sidebarPlaylistCount() int {
	return len(m.playlists) + 1
}

func (m *Model) historySidebarIndex() int {
	return len(m.playlists)
}

func (m *Model) sidebarPlaylistCursor() int {
	if m.historySelected {
		return len(m.playlists)
	}
	if len(m.playlists) == 0 {
		return -1
	}
	return clampInt(m.playlistIdx, 0, len(m.playlists)-1)
}

func (m *Model) inHistoryPlaylist() bool {
	return m.view == viewLibrary && m.historySelected
}

func (m *Model) historyDedupe() bool {
	return !m.history.dedupeOff
}

// openHistoryView 从命令面板或外部入口直达曲库内的 [历] 最近播放。
func (m *Model) openHistoryView(tab historyTab) tea.Cmd {
	if m.view != viewLibrary {
		_ = m.switchView(viewLibrary)
	}
	m.clearSelection()
	m.closePlaylistManage()
	m.historySelected = true
	m.playlistIdx = len(m.playlists)
	m.libraryFocus = focusSongs
	m.history.tab = tab
	m.history.err = ""
	return m.loadHistoryCmd(false)
}

func (m *Model) selectHistoryEntry() tea.Cmd {
	m.clearSelection()
	m.closePlaylistManage()
	m.historySelected = true
	m.playlistIdx = len(m.playlists)
	m.songsBusy = false
	m.history.err = ""
	m.syncHistorySongs()
	return m.loadHistoryCmd(false)
}

func (m *Model) switchHistoryTab(tab historyTab) tea.Cmd {
	if tab < 0 || tab >= historyTabCount {
		tab = historyTabRecent
	}
	if !m.historySelected {
		return m.openHistoryView(tab)
	}
	if m.history.tab != tab {
		m.clearSelection()
		m.history.tab = tab
		m.history.err = ""
		m.syncHistorySongs()
	}
	return m.loadHistoryCmd(false)
}

func (m *Model) cycleHistoryTab(delta int) tea.Cmd {
	n := int(historyTabCount)
	next := (int(m.history.tab) + delta%n + n) % n
	cmd := m.switchHistoryTab(historyTab(next))
	m.setNotice("播放记录视图："+m.history.tab.label(), false)
	return cmd
}

func (m *Model) toggleHistoryDedupe() tea.Cmd {
	m.history.dedupeOff = !m.history.dedupeOff
	m.clearSelection()
	m.songIdx = 0
	label := "按曲目去重"
	if m.history.dedupeOff {
		label = "按次播放流水"
	}
	m.setNotice("最近播放："+label, false)
	return m.loadHistoryCmd(false)
}

func (m *Model) cycleHistoryEventFilter() {
	m.history.eventFilter = (m.history.eventFilter + 1) % historyFilterCount
	m.history.eventIdx = 0
	m.setNotice("时间线筛选："+m.history.eventFilter.label(), false)
}

func (m *Model) handleHistoryMsg(msg tea.Msg) (tea.Cmd, bool) {
	hm, ok := msg.(historyLoadedMsg)
	if !ok {
		return nil, false
	}
	if hm.gen != 0 && hm.gen != m.history.gen {
		return nil, true
	}
	m.history.busy = false
	if hm.err != nil {
		m.history.err = hm.err.Error()
		m.setError(hm.err)
		return nil, true
	}
	m.history.err = ""
	switch hm.tab {
	case historyTabTimeline:
		m.history.events = hm.events
		filtered := m.filteredHistoryEvents()
		m.history.eventIdx = clampInt(m.history.eventIdx, 0, max(0, len(filtered)-1))
	case historyTabStats:
		m.history.stats = hm.stats
		m.history.statsLoaded = true
		rows := m.historyStatsRows(max(40, m.width-m.librarySideWidth()-1))
		if m.history.statsIdx == 0 {
			for i, r := range rows {
				if r.song != nil {
					m.history.statsIdx = i
					break
				}
			}
		}
		m.history.statsIdx = clampInt(m.history.statsIdx, 0, max(0, len(rows)-1))
	default:
		m.history.recent = hm.recent
		m.syncHistorySongs()
		if m.pendingPlayPlaylist && m.historySelected {
			m.pendingPlayPlaylist = false
			if len(m.songs) == 0 {
				m.setNotice("还没有播放记录", false)
			} else {
				return m.playPlaylistFromStart(), true
			}
		}
	}
	return nil, true
}

func (m *Model) syncHistorySongs() {
	if !m.historySelected {
		return
	}
	if m.history.tab != historyTabRecent {
		m.songs = nil
		m.songIdx = 0
		return
	}
	songs := make([]store.Song, 0, len(m.history.recent))
	for _, e := range m.history.recent {
		songs = append(songs, store.NormalizeSong(e.Song))
	}
	m.songs = songs
	if m.songIdx >= len(m.songs) {
		m.songIdx = max(0, len(m.songs)-1)
	}
	if m.songIdx < 0 {
		m.songIdx = 0
	}
	m.pruneSelection()
}

func (m *Model) filteredHistoryEvents() []historyEventItem {
	if m.history.eventFilter == historyFilterAll {
		return m.history.events
	}
	out := make([]historyEventItem, 0, len(m.history.events))
	for _, ev := range m.history.events {
		if m.history.eventFilter.matches(ev.EventType) {
			out = append(out, ev)
		}
	}
	return out
}

func (m *Model) resolveHistorySong(songID, title, artist, src string, durMS int64) (store.Song, bool) {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return store.Song{}, false
	}
	if !m.isDaemonClient() && m.store != nil {
		if s, err := m.store.Song(songID); err == nil && s.ID != "" {
			return store.NormalizeSong(s), true
		}
	}
	for _, e := range m.history.recent {
		if e.Song.ID == songID {
			return store.NormalizeSong(e.Song), true
		}
	}
	s := fallbackSongByID(songID, title, artist, src, durMS)
	if !m.isDaemonClient() && m.store != nil {
		if custom := m.store.CustomTitle(songID); custom != "" {
			s.CustomTitle = custom
		}
	}
	return s, true
}

func fallbackSongByID(songID, title, artist, src string, durMS int64) store.Song {
	remoteID := ""
	page := 1
	parts := strings.Split(songID, ":")
	if len(parts) >= 3 {
		if src == "" {
			src = parts[0]
		}
		remoteID = strings.Join(parts[1:len(parts)-1], ":")
		fmt.Sscanf(parts[len(parts)-1], "%d", &page)
		if page <= 0 {
			page = 1
		}
	} else if len(parts) == 2 {
		if src == "" {
			src = parts[0]
		}
		remoteID = parts[1]
	}
	bvid := ""
	if src == string(source.Bilibili) {
		bvid = remoteID
	}
	dur := 0
	if durMS > 0 {
		dur = int(durMS / 1000)
	}
	return store.NormalizeSong(store.Song{
		ID:       songID,
		Source:   src,
		RemoteID: remoteID,
		BVID:     bvid,
		Page:     page,
		Title:    title,
		Artist:   artist,
		Duration: dur,
	})
}

func (m *Model) historySelectedSong() (store.Song, bool) {
	if !m.inHistoryPlaylist() || m.libraryFocus != focusSongs {
		return store.Song{}, false
	}
	switch m.history.tab {
	case historyTabRecent:
		if m.songIdx >= 0 && m.songIdx < len(m.songs) {
			return m.songs[m.songIdx], true
		}
	case historyTabTimeline:
		events := m.filteredHistoryEvents()
		if m.history.eventIdx >= 0 && m.history.eventIdx < len(events) {
			ev := events[m.history.eventIdx]
			return m.resolveHistorySong(ev.SongID, ev.SongTitle, ev.SongArtist, ev.SongSource, ev.DurationMS)
		}
	case historyTabStats:
		rows := m.historyStatsRows(max(40, m.width-m.librarySideWidth()-1))
		if m.history.statsIdx >= 0 && m.history.statsIdx < len(rows) && rows[m.history.statsIdx].song != nil {
			return *rows[m.history.statsIdx].song, true
		}
	}
	return store.Song{}, false
}

func (m *Model) playHistorySingleSong(song store.Song) tea.Cmd {
	song = store.NormalizeSong(song)
	if song.ID == "" {
		return nil
	}
	if m.isDaemonClient() {
		return m.daemonPlaySong(song, 0)
	}
	song = m.ensureStored(song)
	m.setPlayingPlaylist("")
	m.loadQueue([]store.Song{song}, 0)
	return m.playSong(song)
}

func (m *Model) handleHistoryKey(key tea.Key) (tea.Model, tea.Cmd) {
	switch {
	case m.match(keymap.Left, key):
		m.libraryFocus = focusPlaylists
		return m, nil
	case m.match(keymap.Right, key):
		m.libraryFocus = focusSongs
		return m, nil
	case m.match(keymap.Source, key):
		return m, m.cycleHistoryTab(1)
	case isKey(key, "1"):
		return m, m.switchHistoryTab(historyTabRecent)
	case isKey(key, "2"):
		return m, m.switchHistoryTab(historyTabTimeline)
	case isKey(key, "3"):
		return m, m.switchHistoryTab(historyTabStats)
	case isKey(key, "o") || isCtrl(key, 'g'):
		if m.history.tab == historyTabRecent {
			return m, m.toggleHistoryDedupe()
		}
		if m.history.tab == historyTabTimeline {
			m.cycleHistoryEventFilter()
			return m, nil
		}
		return m, nil
	case m.match(keymap.Refresh, key):
		return m, m.loadHistoryCmd(false)
	case m.match(keymap.Folders, key):
		return m, m.openFolders(m.defaultFolderSource())
	case m.match(keymap.Rename, key):
		m.setNotice("「最近播放」是内置视图，不能重命名", true)
		return m, nil
	case m.match(keymap.Delete, key):
		m.setNotice("「最近播放」是内置视图，不能删除", true)
		return m, nil
	case m.match(keymap.Unlock, key):
		m.setNotice("「最近播放」是内置视图，不能解锁", true)
		return m, nil
	case m.match(keymap.MixEdit, key):
		m.setNotice("只有混合歌单可以编辑引用", true)
		return m, nil
	case m.match(keymap.Remove, key):
		m.setNotice("播放记录为只读历史，不支持移除", true)
		return m, nil
	case m.match(keymap.Up, key):
		if m.libraryFocus == focusPlaylists {
			return m, m.movePlaylist(-1)
		}
		m.moveHistoryCursor(-1)
		return m, nil
	case m.match(keymap.Down, key):
		if m.libraryFocus == focusPlaylists {
			return m, m.movePlaylist(1)
		}
		m.moveHistoryCursor(1)
		return m, nil
	case key.Code == tea.KeyEnter || m.match(keymap.PlaySelected, key):
		if m.libraryFocus == focusPlaylists {
			if m.history.tab == historyTabRecent && len(m.songs) > 0 {
				return m, m.playPlaylistFromStart()
			}
			m.libraryFocus = focusSongs
			return m, nil
		}
		return m, m.activateHistoryRow()
	case m.match(keymap.Enqueue, key):
		if m.libraryFocus == focusPlaylists {
			return m, m.needSongFocus()
		}
		if m.history.tab == historyTabRecent && m.selectionCount() > 0 {
			return m, m.enqueueSelectedSongs()
		}
		if song, ok := m.historySelectedSong(); ok {
			return m, m.enqueueSong(song)
		}
		return m, nil
	case m.match(keymap.PlayNext, key):
		if m.libraryFocus == focusPlaylists {
			return m, m.needSongFocus()
		}
		if m.history.tab == historyTabRecent && m.selectionCount() > 0 {
			return m, m.insertSelectedNext()
		}
		if song, ok := m.historySelectedSong(); ok {
			return m, m.insertNext(song)
		}
		return m, nil
	}
	return m.handleCommonPlaybackKey(key)
}

func (m *Model) moveHistoryCursor(delta int) {
	switch m.history.tab {
	case historyTabTimeline:
		n := len(m.filteredHistoryEvents())
		m.history.eventIdx = clampInt(m.history.eventIdx+delta, 0, max(0, n-1))
	case historyTabStats:
		rows := m.historyStatsRows(max(40, m.width-m.librarySideWidth()-1))
		m.history.statsIdx = clampInt(m.history.statsIdx+delta, 0, max(0, len(rows)-1))
	default:
		m.songIdx = clampInt(m.songIdx+delta, 0, max(0, len(m.songs)-1))
		m.resetMarquee()
	}
}

func (m *Model) activateHistoryRow() tea.Cmd {
	switch m.history.tab {
	case historyTabRecent:
		if len(m.songs) == 0 {
			return nil
		}
		if m.selectionCount() > 0 {
			return m.playSelectedSongs()
		}
		return m.playPlaylistIndex(m.songIdx)
	case historyTabTimeline:
		if song, ok := m.historySelectedSong(); ok {
			return m.playHistorySingleSong(song)
		}
		m.setNotice("该事件未关联具体曲目", false)
		return nil
	case historyTabStats:
		if song, ok := m.historySelectedSong(); ok {
			return m.playHistorySingleSong(song)
		}
		m.setNotice("选中热门曲目后再按 enter 播放", false)
		return nil
	}
	return nil
}

func (m *Model) historyMoveTop() {
	switch m.history.tab {
	case historyTabTimeline:
		m.history.eventIdx = 0
	case historyTabStats:
		m.history.statsIdx = 0
	default:
		m.songIdx = 0
		m.resetMarquee()
	}
}

func (m *Model) historyMoveBottom() {
	switch m.history.tab {
	case historyTabTimeline:
		m.history.eventIdx = max(0, len(m.filteredHistoryEvents())-1)
	case historyTabStats:
		rows := m.historyStatsRows(max(40, m.width-m.librarySideWidth()-1))
		m.history.statsIdx = max(0, len(rows)-1)
	default:
		m.songIdx = max(0, len(m.songs)-1)
		m.resetMarquee()
	}
}

// syncHistoryAlias 在歌名别名修改后同步更新播放记录与统计缓存中的展示名。
func (m *Model) syncHistoryAlias(songID, customTitle string) {
	for i := range m.history.recent {
		if m.history.recent[i].Song.ID == songID {
			m.history.recent[i].Song.CustomTitle = customTitle
		}
	}
	for i := range m.history.stats.TopSongs {
		if m.history.stats.TopSongs[i].SongID == songID {
			m.history.stats.TopSongs[i].CustomTitle = customTitle
		}
	}
}

// ---- 右键菜单支持 ----

func (m *Model) openHistorySidebarMenu(x, y int) (tea.Model, tea.Cmd) {
	m.libraryFocus = focusPlaylists
	var cmd tea.Cmd
	if !m.historySelected {
		cmd = m.selectHistoryEntry()
	}
	items := []menuItem{
		{label: "最近播放", hint: "1", act: actHistoryTabRecent, current: m.history.tab == historyTabRecent},
		{label: "完整操作时间线", hint: "2", act: actHistoryTabTimeline, current: m.history.tab == historyTabTimeline},
		{label: "听歌统计", hint: "3", act: actHistoryTabStats, current: m.history.tab == historyTabStats},
		{label: "刷新播放记录", hint: m.firstKey(keymap.Refresh), act: actHistoryRefresh},
	}
	if m.history.tab == historyTabRecent {
		label := "切换为按次流水"
		if m.history.dedupeOff {
			label = "切换为按曲目去重"
		}
		items = append(items, menuItem{label: label, hint: "o", act: actHistoryToggleDedupe})
		if len(m.songs) > 0 {
			items = append([]menuItem{{label: "播放最近播放列表", hint: "enter", act: actPlaylistPlay}}, items...)
		}
	} else if m.history.tab == historyTabTimeline {
		items = append(items, menuItem{label: "切换事件筛选（当前：" + m.history.eventFilter.label() + "）", hint: "o", act: actHistoryCycleFilter})
	}
	menu := newMenu(menuPlaylist, "播放记录 · "+m.history.tab.label(), items, x, y, m.width)
	menu.playlistIdx = m.historySidebarIndex()
	m.menu = menu
	return m, cmd
}

func (m *Model) openHistoryContextMenu(zone hitZone, x, y int) (tea.Model, tea.Cmd) {
	cmd := m.selectHit(zone)
	var items []menuItem
	var song store.Song
	hasSong := false
	if s, ok := m.historySelectedSong(); ok && (zone.target == hitHistoryEvent || zone.target == hitHistoryStatsRow) {
		song = s
		hasSong = true
		items = append(items,
			menuItem{label: "播放", hint: "enter", act: actHistoryPlaySong},
			menuItem{label: "下一首播放", hint: m.firstKey(keymap.PlayNext), act: actPlayNext},
			menuItem{label: "加入队列末尾", hint: m.firstKey(keymap.Enqueue), act: actEnqueue},
			menuItem{label: "加入歌单", hint: m.firstKey(keymap.AddPlaylist), act: actAddPlaylist},
			menuItem{label: "下载", hint: m.firstKey(keymap.DownloadSelected), act: actDownload},
			menuItem{label: "设置歌名别名", hint: m.firstKey(keymap.EditAlias), act: actEditAlias},
		)
		items = append(items, m.contentMenuItems(song)...)
	}
	items = append(items,
		menuItem{label: "最近播放", hint: "1", act: actHistoryTabRecent, current: m.history.tab == historyTabRecent},
		menuItem{label: "完整操作时间线", hint: "2", act: actHistoryTabTimeline, current: m.history.tab == historyTabTimeline},
		menuItem{label: "听歌统计", hint: "3", act: actHistoryTabStats, current: m.history.tab == historyTabStats},
	)
	if m.history.tab == historyTabRecent {
		label := "切换为按次流水"
		if m.history.dedupeOff {
			label = "切换为按曲目去重"
		}
		items = append(items, menuItem{label: label, hint: "o", act: actHistoryToggleDedupe})
	} else if m.history.tab == historyTabTimeline {
		items = append(items, menuItem{label: "切换事件筛选（" + m.history.eventFilter.label() + "）", hint: "o", act: actHistoryCycleFilter})
	}
	items = append(items, menuItem{label: "刷新", hint: m.firstKey(keymap.Refresh), act: actHistoryRefresh})

	title := "播放记录 · " + m.history.tab.label()
	if hasSong {
		title = "歌曲 · " + song.DisplayTitle()
	}
	menu := newMenu(menuSong, title, items, x, y, m.width)
	menu.song = song
	menu.songIdx = zone.index
	menu.origin = viewLibrary
	m.menu = menu
	return m, cmd
}

func (m *Model) runHistoryMenuAction(menu menuState, item menuItem) (tea.Cmd, bool) {
	switch item.act {
	case actHistoryTabRecent:
		return m.switchHistoryTab(historyTabRecent), true
	case actHistoryTabTimeline:
		return m.switchHistoryTab(historyTabTimeline), true
	case actHistoryTabStats:
		return m.switchHistoryTab(historyTabStats), true
	case actHistoryToggleDedupe:
		return m.toggleHistoryDedupe(), true
	case actHistoryCycleFilter:
		m.cycleHistoryEventFilter()
		return nil, true
	case actHistoryRefresh:
		return m.loadHistoryCmd(false), true
	case actHistoryPlaySong:
		if menu.song.ID != "" {
			return m.playHistorySingleSong(menu.song), true
		}
		return nil, true
	}
	return nil, false
}
