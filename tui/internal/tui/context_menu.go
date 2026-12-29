package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

func (m *Model) selectHit(zone hitZone) tea.Cmd {
	switch zone.target {
	case hitLibraryPlaylist:
		m.libraryFocus = focusPlaylists
		return m.selectPlaylist(zone.index)
	case hitLibraryPlaylistPane:
		m.libraryFocus = focusPlaylists
	case hitLibrarySong:
		m.libraryFocus = focusSongs
		m.songIdx = zone.index
		m.resetMarquee()
	case hitHistoryEvent:
		m.libraryFocus = focusSongs
		m.history.eventIdx = clampInt(zone.index, 0, max(0, len(m.filteredHistoryEvents())-1))
	case hitHistoryStatsRow:
		m.libraryFocus = focusSongs
		rows := m.historyStatsRows(max(40, m.width-m.librarySideWidth()-1))
		m.history.statsIdx = clampInt(zone.index, 0, max(0, len(rows)-1))
	case hitHistoryPane:
		m.libraryFocus = focusSongs
	case hitManageRow:
		m.libraryFocus = focusSongs
		if m.manage != nil {
			m.manage.cursor = clampInt(zone.index, 0, max(0, len(m.manage.rows)-1))
		}
	case hitDiscoverRow:
		if m.discover != nil {
			m.discover.cursor = zone.index
		}
	case hitQueueSong:
		m.queueCursor = zone.index
	case hitSearchResult:
		m.searchIdx = zone.index
	case hitDownloadRow:
		m.downloadIdx = zone.index
	case hitFolderRow:
		m.folderIdx = zone.index
	case hitMixRow:
		if m.mix != nil {
			m.mix.idx = zone.index
		}
	case hitSyncRow:
		m.syncCursor = zone.index
	case hitConflictRow:
		m.syncConflictIdx = zone.index
	}
	return nil
}

func (m *Model) songAt(zone hitZone) (store.Song, view, bool) {
	switch zone.target {
	case hitLibrarySong:
		if zone.index >= 0 && zone.index < len(m.songs) {
			return m.songs[zone.index], viewLibrary, true
		}
	case hitDiscoverRow:
		if m.discover != nil && zone.index >= 0 && zone.index < len(m.discover.result.Entries) {
			if entry := m.discover.result.Entries[zone.index]; entry.Track != nil {
				return app.SongFromTrack(*entry.Track), viewDiscover, true
			}
		}
	case hitQueueSong:
		if zone.index >= 0 && zone.index < len(m.queue) {
			return m.queue[zone.index], viewQueue, true
		}
	case hitSearchResult:
		if m.searchMode == searchSource {
			if song, ok := m.selectedSearchSong(zone.index); ok {
				return song, viewSearch, true
			}
		} else if zone.index >= 0 && zone.index < len(m.localResults) {
			return m.localResults[zone.index], viewSearch, true
		}
	case hitDownloadRow:
		if f, ok := m.failedDownloadAt(zone.index); ok {
			if f.Song.ID != "" {
				return f.Song, viewDownloads, true
			}
			return store.Song{}, 0, false
		}
		if item, _, ok := m.downloadItemAt(zone.index); ok {
			return item.entry.Song, viewDownloads, true
		}
	}
	return store.Song{}, 0, false
}

func (m *Model) openSongMenu(zone hitZone, x, y int) (tea.Model, tea.Cmd) {
	if zone.target == hitDownloadRow {
		if f, ok := m.failedDownloadAt(zone.index); ok {
			cmd := m.selectHit(zone)
			items := []menuItem{
				{label: "重试下载", hint: "enter", act: actRetryDownload},
				{label: "全部重试失败任务", hint: "R", act: actRetryAllDownloads},
				{label: "清除此失败任务", hint: "x", act: actDismissFailedDownload},
			}
			menu := newMenu(menuSong, "失败任务 · "+f.Title, items, x, y, m.width)
			menu.song = f.Song
			menu.songIdx = zone.index
			menu.origin = viewDownloads
			m.menu = menu
			return m, cmd
		}
	}
	song, origin, ok := m.songAt(zone)
	if !ok {
		return m, nil
	}
	if zone.target == hitLibrarySong && m.isSongSelected(song) {
		return m.openSongBatchMenu(zone, song, x, y)
	}
	cmd := m.selectHit(zone)
	items := []menuItem{
		{label: "播放", hint: "enter", act: actPlay},
		{label: "下一首播放", hint: m.firstKey(keymap.PlayNext), act: actPlayNext},
		{label: "加入队列末尾", hint: m.firstKey(keymap.Enqueue), act: actEnqueue},
		{label: "加入歌单", hint: m.firstKey(keymap.AddPlaylist), act: actAddPlaylist},
		{label: "下载", hint: m.firstKey(keymap.DownloadSelected), act: actDownload},
		{label: "设置歌名别名", hint: m.firstKey(keymap.EditAlias), act: actEditAlias},
		{label: "查看 AI 标签与摘要", act: actTrackTags},
	}
	inBrowseFM := zone.target == hitDiscoverRow && m.discover != nil && m.discover.ref.Kind == source.BrowseFM
	items = append(items, m.feedbackMenuItems(song, inBrowseFM)...)
	items = append(items, m.contentMenuItems(song)...)
	switch zone.target {
	case hitQueueSong:
		items = append(items, menuItem{label: "从队列移除", hint: m.firstKey(keymap.Remove), act: actRemove})
	case hitLibrarySong:
		if m.inHistoryPlaylist() {
			items = append(items, menuItem{label: "标记 / 取消标记", hint: m.firstKey(keymap.Select), act: actSelectToggle})
			items = append(items,
				menuItem{label: "切换为操作时间线", hint: "2", act: actHistoryTabTimeline},
				menuItem{label: "切换为听歌统计", hint: "3", act: actHistoryTabStats},
			)
			label := "切换为按次流水"
			if m.history.dedupeOff {
				label = "切换为按曲目去重"
			}
			items = append(items, menuItem{label: label, hint: "o", act: actHistoryToggleDedupe})
		} else {
			items = append(items, menuItem{label: "本地隐藏（不回源）", act: actHideSong})
			items = append(items, menuItem{label: "从歌单移除", hint: m.firstKey(keymap.Remove), act: actRemove})
			items = append(items, m.cloudSongMenuItems(song)...)
			items = append(items, menuItem{label: "标记 / 取消标记", hint: m.firstKey(keymap.Select), act: actSelectToggle})
		}
	}
	if strings.TrimSpace(song.CustomTitle) != "" && strings.TrimSpace(song.Title) != "" {
		items = append(items, menuItem{label: "原标题：" + truncate(song.Title, 32), disabled: true})
	}
	menu := newMenu(menuSong, "歌曲 · "+song.DisplayTitle(), items, x, y, m.width)
	menu.song = song
	menu.songIdx = zone.index
	menu.origin = origin
	m.menu = menu
	return m, cmd
}

func (m *Model) openBrowseSongMenu(song store.Song, idx, x, y int, _ bool) (tea.Model, tea.Cmd) {
	items := []menuItem{
		{label: "播放", hint: "enter", act: actPlay},
		{label: "下一首播放", hint: m.firstKey(keymap.PlayNext), act: actPlayNext},
		{label: "加入队列末尾", hint: m.firstKey(keymap.Enqueue), act: actEnqueue},
		{label: "加入歌单", hint: m.firstKey(keymap.AddPlaylist), act: actAddPlaylist},
		{label: "下载", hint: m.firstKey(keymap.DownloadSelected), act: actDownload},
		{label: "设置歌名别名", hint: m.firstKey(keymap.EditAlias), act: actEditAlias},
		{label: "查看 AI 标签与摘要", act: actTrackTags},
	}
	items = append(items, m.feedbackMenuItems(song, m.browse != nil && m.browse.ref.Kind == source.BrowseFM)...)
	items = append(items, m.contentMenuItems(song)...)
	menu := newMenu(menuSong, "歌曲 · "+song.DisplayTitle(), items, x, y, m.width)
	menu.song = song
	menu.songIdx = idx
	menu.origin = viewDiscover
	m.menu = menu
	return m, nil
}

// openSongBatchMenu 在已勾选的行上右键时打开批量菜单。
func (m *Model) openSongBatchMenu(zone hitZone, song store.Song, x, y int) (tea.Model, tea.Cmd) {
	cmd := m.selectHit(zone)
	songs := m.selectedSongs()
	n := len(songs)
	items := []menuItem{
		{label: fmt.Sprintf("播放选中（%d 首）", n), hint: "enter", act: actPlay},
		{label: "下一首播放", hint: m.firstKey(keymap.PlayNext), act: actPlayNext},
		{label: "加入队列末尾", hint: m.firstKey(keymap.Enqueue), act: actEnqueue},
		{label: "加入歌单", hint: m.firstKey(keymap.AddPlaylist), act: actAddPlaylist},
		{label: fmt.Sprintf("下载 %d 首", n), hint: m.firstKey(keymap.DownloadSelected), act: actDownload},
	}
	if !m.inHistoryPlaylist() {
		items = append(items, menuItem{label: fmt.Sprintf("从歌单移除 %d 首", n), hint: m.firstKey(keymap.Remove), act: actRemove})
	}
	items = append(items, menuItem{label: "取消选择", hint: "esc", act: actClearSelection})
	menu := newMenu(menuSong, fmt.Sprintf("已选 %d 首", n), items, x, y, m.width)
	menu.song = song
	menu.songIdx = zone.index
	menu.origin = viewLibrary
	menu.batch = true
	m.menu = menu
	return m, cmd
}

func (m *Model) openPlaylistMenu(zone hitZone, x, y int) (tea.Model, tea.Cmd) {
	if zone.index == m.historySidebarIndex() {
		return m.openHistorySidebarMenu(x, y)
	}
	if zone.index < 0 || zone.index >= len(m.playlists) {
		return m, nil
	}
	p := m.playlists[zone.index]
	cmd := m.selectHit(zone)
	items := []menuItem{
		{label: "播放歌单", hint: "enter", act: actPlaylistPlay},
		{label: "管理曲目与分 P（含隐藏）", hint: m.firstKey(keymap.ManagePlaylist), act: actManagePlaylist},
	}
	switch p.Kind {
	case "remote":
		if p.Frozen {
			items = append(items, menuItem{label: "已冻结 · 登录后恢复同步", disabled: true})
		} else {
			items = append(items, menuItem{label: "同步刷新", hint: m.firstKey(keymap.Refresh), act: actPlaylistRefresh})
		}
	case "mixin":
		items = append(items, menuItem{label: "同步刷新引用", hint: m.firstKey(keymap.Refresh), act: actPlaylistRefresh})
	case "folder":
		items = append(items, menuItem{label: "重新扫描文件夹", hint: m.firstKey(keymap.Refresh), act: actPlaylistRefresh})
	default:
		items = append(items, menuItem{label: "刷新", hint: m.firstKey(keymap.Refresh), act: actPlaylistRefresh})
	}
	items = append(items, menuItem{label: "下载整个歌单", hint: m.firstKey(keymap.DownloadSelected), act: actPlaylistDownload})
	switch p.Kind {
	case "mixin":
		items = append(items,
			menuItem{label: "编辑引用", hint: m.firstKey(keymap.MixEdit), act: actPlaylistMix},
			menuItem{label: "重命名", hint: m.firstKey(keymap.Rename), act: actPlaylistRename},
			menuItem{label: "删除歌单", hint: m.firstKey(keymap.Delete), act: actPlaylistDelete},
		)
	case "local":
		items = append(items,
			menuItem{label: "重命名", hint: m.firstKey(keymap.Rename), act: actPlaylistRename},
			menuItem{label: "删除歌单", hint: m.firstKey(keymap.Delete), act: actPlaylistDelete},
		)
	case "folder":
		items = append(items,
			menuItem{label: "更换文件夹", act: actPlaylistSetRoot},
			menuItem{label: "重命名", hint: m.firstKey(keymap.Rename), act: actPlaylistRename},
			menuItem{label: "移除文件夹歌单", hint: m.firstKey(keymap.Delete), act: actPlaylistDelete},
		)
	case "remote":
		if !app.IsDailyPlaylist(p) {
			items = append(items,
				menuItem{label: "解锁为本地歌单", hint: m.firstKey(keymap.Unlock), act: actPlaylistUnlock},
				menuItem{label: "删除歌单", hint: m.firstKey(keymap.Delete), act: actPlaylistDelete},
			)
			items = append(items, m.cloudPlaylistMenuItems(p)...)
		}
	}
	menu := newMenu(menuPlaylist, "歌单 · "+p.Title, items, x, y, m.width)
	menu.playlist = p
	menu.playlistIdx = zone.index
	m.menu = menu
	return m, cmd
}

// openPlaylistListMenu 在歌单栏的标题或空白处右键时打开列表级菜单：
// 可以刷新当前歌单；新建/导入统一走命令面板，和键盘 N 的行为保持一致。
func (m *Model) openPlaylistListMenu(x, y int) (tea.Model, tea.Cmd) {
	m.libraryFocus = focusPlaylists
	current, hasCurrent := m.currentPlaylist()
	items := make([]menuItem, 0, 2)
	if m.inHistoryPlaylist() {
		items = append(items, menuItem{label: "刷新播放记录", hint: m.firstKey(keymap.Refresh), act: actHistoryRefresh})
	} else if hasCurrent {
		if current.Kind == "remote" && current.Frozen {
			items = append(items, menuItem{label: "已冻结 · 登录后恢复同步", disabled: true})
		} else {
			label := "刷新当前歌单"
			switch current.Kind {
			case "remote", "mixin":
				label = "同步刷新当前歌单"
			case "folder":
				label = "重新扫描当前文件夹"
			}
			items = append(items, menuItem{label: label, hint: m.firstKey(keymap.Refresh), act: actPlaylistRefresh})
		}
	}
	items = append(items,
		menuItem{label: "AI 标签筛选…", hint: "ctrl+t", act: actTagsFilter},
		menuItem{label: "添加本地文件夹…", act: actAddFolder},
		menuItem{label: "新建 / 导入歌单…", hint: m.firstKey(keymap.New), act: actOpenPalette},
	)
	items = append(items, m.cloudCreateMenuItems()...)
	menu := newMenu(menuPlaylist, "歌单列表", items, x, y, m.width)
	if m.inHistoryPlaylist() {
		items = append(items, menuItem{label: "刷新播放记录", hint: m.firstKey(keymap.Refresh), act: actHistoryRefresh})
	} else if hasCurrent {
		menu.playlist = current
		menu.playlistIdx = m.playlistIdx
	}
	m.menu = menu
	return m, nil
}

func (m *Model) openFolderMenu(zone hitZone, x, y int) (tea.Model, tea.Cmd) {
	if zone.index < 0 || zone.index >= len(m.folderItems) {
		return m, nil
	}
	p := m.folderItems[zone.index]
	cmd := m.selectHit(zone)
	items := []menuItem{
		{label: "添加这个歌单", hint: m.firstKey(keymap.PlaySelected), act: actFolderAdd},
	}
	title := "导入 · " + p.Title
	if p.ReadOnly || app.IsNonWritableRemoteID(p.RemoteID) {
		title += " [只读]"
	}
	menu := newMenu(menuPlaylist, title, items, x, y, m.width)
	menu.playlist = store.Playlist{ID: p.ID, Title: p.Title, Count: p.Count, Source: string(p.Source)}
	menu.playlistIdx = zone.index
	m.menu = menu
	return m, cmd
}

func (m *Model) openLyricsMenu(line int, x, y int) {
	items := []menuItem{
		{label: "播放 / 暂停", hint: m.firstKey(keymap.PlayPause), act: actPlayPause},
		{label: "上一首", hint: m.firstKey(keymap.Previous), act: actPrevious},
		{label: "下一首", hint: m.firstKey(keymap.Next), act: actNext},
	}
	if line >= 0 && line < len(m.lyricLines) {
		items = append(items, menuItem{label: "跳到这句", hint: "enter / 双击", act: actLyricSeek})
	}
	items = append(items,
		menuItem{label: "下载当前歌曲", hint: m.firstKey(keymap.Download), act: actDownload},
		menuItem{label: "加入歌单", hint: m.firstKey(keymap.AddPlaylist), act: actAddPlaylist},
		menuItem{label: "编辑播放片段", hint: m.firstKey(keymap.EditClip), act: actClip},
	)
	items = append(items, m.speedMenuItems()...)
	if m.lyricOffsetMS != 0 {
		items = append(items, menuItem{label: "歌词偏移归零", hint: m.firstKey(keymap.OffsetReset), act: actOffsetReset})
	}
	if m.current != nil {
		items = append(items,
			menuItem{label: "设置歌名别名", hint: m.firstKey(keymap.EditAlias), act: actEditAlias},
			menuItem{label: "查看 AI 标签与摘要", act: actTrackTags},
		)
		items = append(items, m.feedbackMenuItems(*m.current, false)...)
		items = append(items, m.contentMenuItems(*m.current)...)
	}
	title := "歌词"
	if m.current != nil && m.current.DisplayTitle() != "" {
		title = "歌词 · " + m.current.DisplayTitle()
	}
	menu := newMenu(menuLyrics, title, items, x, y, m.width)
	if m.current != nil {
		menu.song = *m.current
	}
	menu.lyricLine = line
	m.menu = menu
}

func (m *Model) contentMenuItems(song store.Song) []menuItem {
	var items []menuItem
	if m.canOpenVideoParts(song) {
		items = append(items, menuItem{label: m.videoPartsLabel(song), hint: m.firstKey(keymap.VideoParts), act: actVideoParts})
	}
	if m.supportsContent(song, contentComments) {
		items = append(items, menuItem{label: "评论区", hint: m.firstKey(keymap.Comments), act: actComments})
	}
	if m.supportsContent(song, contentRelated) {
		items = append(items, menuItem{label: "相关推荐", hint: m.firstKey(keymap.Related), act: actRelated})
	}
	if m.browseSource(source.ID(song.Source)) != nil {
		items = append(items, menuItem{label: "此曲的歌手 / 用户主页", act: actProfiles})
	}
	if m.canOpenInSource(song) {
		items = append(items, menuItem{label: "在来源打开", hint: m.firstKey(keymap.OpenSource), act: actOpenSource})
	}
	return items
}
