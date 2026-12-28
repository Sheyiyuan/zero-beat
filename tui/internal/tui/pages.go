package tui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

type view int

const (
	viewLibrary view = iota
	viewDiscover
	viewSearch
	viewQueue
	viewLyrics
	viewHelp
	viewLogin
	viewFolders
	viewMix
	viewDownloads
	viewSync
	viewConflicts
	viewCount
)

// viewSpec 集中声明每个一级视图的元信息、生命周期、渲染、按键、滚轮、翻页、命中区与选中曲目。
type viewSpec struct {
	name          string
	title         func(*Model) string
	chromeless    bool
	hideLyricBar  bool
	hideDownload  bool
	blockGlobal   bool
	exclusiveKeys bool
	inputActive   func(*Model) bool
	onEnter       func(*Model) tea.Cmd
	onLeave       func(*Model)
	renderBody    func(*Model, int) []string
	hintLine      func(*Model) string
	handleKey     func(*Model, tea.Key) (tea.Model, tea.Cmd)
	handleWheel   func(*Model, tea.Mouse, int) tea.Cmd
	wheelNoop     bool
	pageMove      func(*Model, int) tea.Cmd
	moveTop       func(*Model) tea.Cmd
	moveBottom    func(*Model) tea.Cmd
	hitZones      func(*Model, int, int) []hitZone
	selectedSong  func(*Model) (store.Song, bool)
}

var (
	viewSpecs [viewCount]viewSpec
	viewNames []string
)

func init() {
	viewSpecs = [viewCount]viewSpec{
		viewLibrary: {
			name: "曲库",
			renderBody: func(m *Model, h int) []string {
				return m.renderLibrary(h)
			},
			hintLine: func(m *Model) string {
				return m.libraryHintLine()
			},
			handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
				return m.handleLibraryKey(key)
			},
			handleWheel: func(m *Model, mouse tea.Mouse, dir int) tea.Cmd {
				step := dir * 3
				sideW := m.librarySideWidth()
				if sideW > 0 && mouse.X < sideW {
					m.libraryFocus = focusPlaylists
					return m.movePlaylist(step)
				}
				m.libraryFocus = focusSongs
				m.songIdx = clampInt(m.songIdx+step, 0, max(0, len(m.songs)-1))
				m.resetMarquee()
				return nil
			},
			pageMove: func(m *Model, delta int) tea.Cmd {
				page := m.bodyHeight()
				if m.libraryFocus == focusPlaylists {
					return m.selectPlaylist(m.playlistIdx + delta*page)
				}
				m.songIdx = clampInt(m.songIdx+delta*page, 0, max(0, len(m.songs)-1))
				m.resetMarquee()
				return nil
			},
			moveTop: func(m *Model) tea.Cmd {
				if m.libraryFocus == focusPlaylists {
					return m.selectPlaylist(0)
				}
				m.songIdx = 0
				m.resetMarquee()
				return nil
			},
			moveBottom: func(m *Model) tea.Cmd {
				if m.libraryFocus == focusPlaylists {
					return m.selectPlaylist(len(m.playlists) - 1)
				}
				m.songIdx = max(0, len(m.songs)-1)
				m.resetMarquee()
				return nil
			},
			hitZones: func(m *Model, top, bodyH int) []hitZone {
				return m.libraryHitZones(top, bodyH)
			},
			selectedSong: func(m *Model) (store.Song, bool) {
				if m.libraryFocus == focusPlaylists {
					return store.Song{}, false
				}
				if m.songIdx >= 0 && m.songIdx < len(m.songs) {
					return m.songs[m.songIdx], true
				}
				return store.Song{}, false
			},
		},
		viewDiscover: {
			name: "发现",
			onEnter: func(m *Model) tea.Cmd {
				m.ensureDiscover()
				return nil
			},
			renderBody: func(m *Model, h int) []string {
				return m.renderDiscover(h)
			},
			hintLine: func(m *Model) string {
				return m.discoverHintLine()
			},
			handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
				return m.handleDiscoverKey(key)
			},
			handleWheel: func(m *Model, _ tea.Mouse, dir int) tea.Cmd {
				m.scrollDiscover(dir * 3)
				return nil
			},
			pageMove: func(m *Model, delta int) tea.Cmd {
				m.scrollDiscover(delta * max(1, m.bodyHeight()-1))
				return nil
			},
			moveTop: func(m *Model) tea.Cmd {
				if m.discover != nil {
					m.discover.cursor = 0
				}
				return nil
			},
			moveBottom: func(m *Model) tea.Cmd {
				if m.discover != nil {
					m.discover.cursor = max(0, len(m.discover.result.Entries)-1)
				}
				return nil
			},
			hitZones: func(m *Model, top, bodyH int) []hitZone {
				return m.discoverHitZones(top, bodyH)
			},
			selectedSong: func(m *Model) (store.Song, bool) {
				return m.discoverSelectedSong()
			},
		},
		viewSearch: {
			name: "搜索",
			title: func(m *Model) string {
				if m.searchMode == searchSource {
					return "音源搜索"
				}
				return "本地搜索"
			},
			inputActive: func(m *Model) bool {
				return m.searchEditing
			},
			onLeave: func(m *Model) {
				m.searchEditing = false
			},
			renderBody: func(m *Model, h int) []string {
				return m.renderSearch(h)
			},
			hintLine: func(m *Model) string {
				return m.searchHintLine()
			},
			handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
				return m.handleSearchKey(key)
			},
			handleWheel: func(m *Model, _ tea.Mouse, dir int) tea.Cmd {
				if m.searchBusy {
					return nil
				}
				m.searchIdx = clampInt(m.searchIdx+dir*3, 0, max(0, m.currentSearchLen()-1))
				return nil
			},
			pageMove: func(m *Model, delta int) tea.Cmd {
				if m.searchMode != searchSource {
					m.searchIdx = clampInt(m.searchIdx+delta*m.bodyHeight(), 0, max(0, len(m.localResults)-1))
					return nil
				}
				return m.changeSearchPage(delta)
			},
			moveTop: func(m *Model) tea.Cmd {
				m.searchIdx = 0
				return nil
			},
			moveBottom: func(m *Model) tea.Cmd {
				m.searchIdx = max(0, m.currentSearchLen()-1)
				return nil
			},
			hitZones: func(m *Model, top, bodyH int) []hitZone {
				return m.searchHitZones(top, bodyH)
			},
			selectedSong: func(m *Model) (store.Song, bool) {
				if m.searchMode == searchSource {
					return m.selectedSearchSong(m.searchIdx)
				}
				if m.searchIdx >= 0 && m.searchIdx < len(m.localResults) {
					return m.localResults[m.searchIdx], true
				}
				return store.Song{}, false
			},
		},
		viewQueue: {
			name: "队列",
			onEnter: func(m *Model) tea.Cmd {
				m.queueCursor = clampInt(m.queueIdx, 0, max(0, len(m.queue)-1))
				return nil
			},
			renderBody: func(m *Model, h int) []string {
				return m.renderQueue(h)
			},
			hintLine: func(m *Model) string {
				return "enter 播放 · " + m.firstKey(keymap.DownloadSelected) + " 下载选中 · " + m.firstKey(keymap.Download) + " 下载当前 · " + m.firstKey(keymap.PlayNext) + " 下一首 · " + m.firstKey(keymap.Remove) + " 移除 · " + m.firstKey(keymap.HelpPopup) + " 帮助"
			},
			handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
				return m.handleQueueKey(key)
			},
			handleWheel: func(m *Model, _ tea.Mouse, dir int) tea.Cmd {
				m.queueCursor = clampInt(m.queueCursor+dir*3, 0, max(0, len(m.queue)-1))
				return nil
			},
			pageMove: func(m *Model, delta int) tea.Cmd {
				m.queueCursor = clampInt(m.queueCursor+delta*m.bodyHeight(), 0, max(0, len(m.queue)-1))
				return nil
			},
			moveTop: func(m *Model) tea.Cmd {
				m.queueCursor = 0
				return nil
			},
			moveBottom: func(m *Model) tea.Cmd {
				m.queueCursor = max(0, len(m.queue)-1)
				return nil
			},
			hitZones: func(m *Model, top, bodyH int) []hitZone {
				return m.queueHitZones(top, bodyH)
			},
			selectedSong: func(m *Model) (store.Song, bool) {
				if m.queueCursor >= 0 && m.queueCursor < len(m.queue) {
					return m.queue[m.queueCursor], true
				}
				return store.Song{}, false
			},
		},
		viewLyrics: {
			name:         "歌词",
			hideLyricBar: true,
			renderBody: func(m *Model, h int) []string {
				return m.renderLyricsView(h)
			},
			hintLine: func(m *Model) string {
				return m.lyricsHintLine()
			},
			handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
				return m.handleLyricsKey(key)
			},
			handleWheel: func(m *Model, _ tea.Mouse, dir int) tea.Cmd {
				m.moveLyricFocus(dir * 3)
				return nil
			},
			pageMove: func(m *Model, delta int) tea.Cmd {
				m.moveLyricFocus(delta * max(1, m.bodyHeight()/2))
				return nil
			},
			moveTop: func(m *Model) tea.Cmd {
				if len(m.lyricLines) > 0 {
					m.focusLyricLine(0)
				}
				return nil
			},
			moveBottom: func(m *Model) tea.Cmd {
				if len(m.lyricLines) > 0 {
					m.focusLyricLine(len(m.lyricLines) - 1)
				}
				return nil
			},
			hitZones: func(m *Model, top, bodyH int) []hitZone {
				return m.lyricsHitZones(top, bodyH)
			},
			selectedSong: func(m *Model) (store.Song, bool) {
				if m.current != nil {
					return *m.current, true
				}
				return store.Song{}, false
			},
		},
		viewHelp: {
			name:         "帮助",
			hideLyricBar: true,
			hideDownload: true,
			onEnter: func(m *Model) tea.Cmd {
				m.helpOffset = 0
				return nil
			},
			renderBody: func(m *Model, h int) []string {
				return m.renderHelp(h)
			},
			hintLine: func(m *Model) string {
				return m.firstKey(keymap.HelpPopup) + " 弹窗 · esc 返回"
			},
			handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
				return m.handleHelpKey(key)
			},
			handleWheel: func(m *Model, _ tea.Mouse, dir int) tea.Cmd {
				m.scrollHelp(dir * 3)
				return nil
			},
			pageMove: func(m *Model, delta int) tea.Cmd {
				m.scrollHelp(delta * m.bodyHeight())
				return nil
			},
			moveTop: func(m *Model) tea.Cmd {
				m.scrollHelpToTop()
				return nil
			},
			moveBottom: func(m *Model) tea.Cmd {
				m.scrollHelpToBottom()
				return nil
			},
		},
		viewLogin: {
			name:         "登录",
			chromeless:   true,
			hideLyricBar: true,
			hideDownload: true,
			onEnter: func(m *Model) tea.Cmd {
				return m.ensureLoginQR()
			},
			renderBody: func(m *Model, h int) []string {
				return m.renderLogin(h)
			},
			hintLine: func(m *Model) string {
				if _, ok := m.userFor(m.loginSource); ok {
					return "↑/↓ 切源 · " + m.firstKey(keymap.Refresh) + " 刷新账号 · W/" + m.firstKey(keymap.Logout) + " 退出 · esc 返回"
				}
				return "↑/↓ 切源 · " + m.firstKey(keymap.Refresh) + " 刷新 · " + m.firstKey(keymap.LoginImage) + " 图片 · esc 返回"
			},
			handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
				return m.handleLoginKey(key)
			},
			handleWheel: func(m *Model, _ tea.Mouse, dir int) tea.Cmd {
				if dir < 0 {
					return m.switchLoginSource(-1)
				}
				return m.switchLoginSource(1)
			},
		},
		viewFolders: {
			name: "导入歌单",
			onEnter: func(m *Model) tea.Cmd {
				if !m.folderBusy && len(m.folderItems) == 0 {
					return m.startLoadFolders(m.defaultFolderSource())
				}
				return nil
			},
			renderBody: func(m *Model, h int) []string {
				return m.renderFolders(h)
			},
			hintLine: func(m *Model) string {
				return "enter 添加 · " + m.firstKey(keymap.Source) + " 切源 · " + m.firstKey(keymap.HelpPopup) + " 帮助"
			},
			handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
				return m.handleFolderKey(key)
			},
			handleWheel: func(m *Model, _ tea.Mouse, dir int) tea.Cmd {
				m.folderIdx = clampInt(m.folderIdx+dir*3, 0, max(0, len(m.folderItems)-1))
				return nil
			},
			pageMove: func(m *Model, delta int) tea.Cmd {
				m.folderIdx = clampInt(m.folderIdx+delta*m.bodyHeight(), 0, max(0, len(m.folderItems)-1))
				return nil
			},
			moveTop: func(m *Model) tea.Cmd {
				m.folderIdx = 0
				return nil
			},
			moveBottom: func(m *Model) tea.Cmd {
				m.folderIdx = max(0, len(m.folderItems)-1)
				return nil
			},
			hitZones: func(m *Model, top, bodyH int) []hitZone {
				return m.foldersHitZones(top, bodyH)
			},
		},
		viewMix: {
			name: "混合歌单",
			onLeave: func(m *Model) {
				m.mix = nil
			},
			renderBody: func(m *Model, h int) []string {
				return m.renderMix(h)
			},
			hintLine: func(m *Model) string {
				return "space 勾选 · enter 下一步 · " + m.firstKey(keymap.HelpPopup) + " 帮助"
			},
			handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
				return m.handleMixKey(key)
			},
			handleWheel: func(m *Model, _ tea.Mouse, dir int) tea.Cmd {
				if m.mix != nil {
					m.mix.idx = clampInt(m.mix.idx+dir*3, 0, max(0, len(m.mix.items)-1))
				}
				return nil
			},
			pageMove: func(m *Model, delta int) tea.Cmd {
				if m.mix != nil {
					m.mix.idx = clampInt(m.mix.idx+delta*max(1, m.bodyHeight()-2), 0, max(0, len(m.mix.items)-1))
				}
				return nil
			},
			moveTop: func(m *Model) tea.Cmd {
				if m.mix != nil {
					m.mix.idx = 0
				}
				return nil
			},
			moveBottom: func(m *Model) tea.Cmd {
				if m.mix != nil {
					m.mix.idx = max(0, len(m.mix.items)-1)
				}
				return nil
			},
			hitZones: func(m *Model, top, bodyH int) []hitZone {
				return m.mixHitZones(top, bodyH)
			},
		},
		viewDownloads: {
			name: "下载",
			onEnter: func(m *Model) tea.Cmd {
				if m.downloads != nil {
					m.downloads.ClearFinished()
				}
				if !m.downloadsBusy {
					m.downloadsBusy = true
					return m.loadDownloadsCmd()
				}
				return nil
			},
			renderBody: func(m *Model, h int) []string {
				return m.renderDownloads(h)
			},
			hintLine: func(m *Model) string {
				return "enter 播放 · " + m.firstKey(keymap.DownloadSelected) + " 重下 · x 取消 · X 全部取消 · " + m.firstKey(keymap.Remove) + " 移除记录 · " + m.firstKey(keymap.Delete) + " 删文件 · " + m.firstKey(keymap.LoginImage) + " 目录 · " + m.firstKey(keymap.HelpPopup) + " 帮助"
			},
			handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
				return m.handleDownloadsKey(key)
			},
			handleWheel: func(m *Model, _ tea.Mouse, dir int) tea.Cmd {
				m.downloadIdx = clampInt(m.downloadIdx+dir*3, 0, max(0, len(m.downloadItems)-1))
				return nil
			},
			pageMove: func(m *Model, delta int) tea.Cmd {
				m.downloadIdx = clampInt(m.downloadIdx+delta*m.bodyHeight(), 0, max(0, len(m.downloadItems)-1))
				return nil
			},
			moveTop: func(m *Model) tea.Cmd {
				m.downloadIdx = 0
				return nil
			},
			moveBottom: func(m *Model) tea.Cmd {
				m.downloadIdx = max(0, len(m.downloadItems)-1)
				return nil
			},
			hitZones: func(m *Model, top, bodyH int) []hitZone {
				return m.downloadsHitZones(top, bodyH)
			},
			selectedSong: func(m *Model) (store.Song, bool) {
				if item, ok := m.selectedDownload(); ok && item.entry.Song.ID != "" {
					return item.entry.Song, true
				}
				return store.Song{}, false
			},
		},
		viewSync: {
			name:          "同步",
			blockGlobal:   true,
			exclusiveKeys: true,
			inputActive: func(m *Model) bool {
				return m.syncEdit != ""
			},
			onEnter: func(m *Model) tea.Cmd {
				m.syncEdit = ""
				m.syncInput = ""
				if m.syncMgr == nil {
					m.syncStatus = m.emptySyncStatus()
					return nil
				}
				return m.syncStatusCmd()
			},
			onLeave: func(m *Model) {
				m.syncEdit = ""
				m.syncInput = ""
				m.syncPass = ""
			},
			renderBody: func(m *Model, h int) []string {
				return m.renderSync(h)
			},
			hintLine: func(m *Model) string {
				return "↑/↓ 选择 · enter 执行 · esc 返回"
			},
			handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
				return m.handleSyncKey(key)
			},
			handleWheel: func(m *Model, _ tea.Mouse, dir int) tea.Cmd {
				rows := m.syncRows()
				if len(rows) > 0 {
					m.syncCursor = clampInt(m.syncCursor+dir, 0, len(rows)-1)
				}
				return nil
			},
			pageMove: func(m *Model, delta int) tea.Cmd {
				rows := m.syncRows()
				if len(rows) > 0 {
					m.syncCursor = clampInt(m.syncCursor+delta*5, 0, len(rows)-1)
				}
				return nil
			},
			moveTop: func(m *Model) tea.Cmd {
				m.syncCursor = 0
				return nil
			},
			moveBottom: func(m *Model) tea.Cmd {
				m.syncCursor = max(0, len(m.syncRows())-1)
				return nil
			},
			hitZones: func(m *Model, top, bodyH int) []hitZone {
				return m.syncHitZones(top, bodyH)
			},
		},
		viewConflicts: {
			name:          "冲突",
			blockGlobal:   true,
			exclusiveKeys: true,
			renderBody: func(m *Model, h int) []string {
				return m.renderConflicts(h)
			},
			hintLine: func(m *Model) string {
				return "l 本地 · r 远程 · b 两者 · L/R 全部 · enter 应用 · esc 返回"
			},
			handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
				return m.handleConflictKey(key)
			},
			handleWheel: func(m *Model, _ tea.Mouse, dir int) tea.Cmd {
				n := len(m.syncConflicts.Entities)
				if n > 0 {
					m.syncConflictIdx = clampInt(m.syncConflictIdx+dir, 0, n-1)
				}
				return nil
			},
			pageMove: func(m *Model, delta int) tea.Cmd {
				n := len(m.syncConflicts.Entities)
				if n > 0 {
					m.syncConflictIdx = clampInt(m.syncConflictIdx+delta*max(1, (m.bodyHeight()-5)/2), 0, n-1)
				}
				return nil
			},
			moveTop: func(m *Model) tea.Cmd {
				m.syncConflictIdx = 0
				return nil
			},
			moveBottom: func(m *Model) tea.Cmd {
				m.syncConflictIdx = max(0, len(m.syncConflicts.Entities)-1)
				return nil
			},
			hitZones: func(m *Model, top, bodyH int) []hitZone {
				return m.conflictsHitZones(top, bodyH)
			},
		},
	}
	viewNames = buildViewNames()
}

func buildViewNames() []string {
	out := make([]string, viewCount)
	for i := view(0); i < viewCount; i++ {
		out[i] = viewSpecs[i].name
	}
	return out
}

func (m *Model) currentViewSpec() *viewSpec {
	if m.view < 0 || m.view >= viewCount {
		return &viewSpecs[viewLibrary]
	}
	return &viewSpecs[m.view]
}

// switchView 是所有一级视图切换的唯一入口：自动触发旧页 onLeave 与新页 onEnter。
func (m *Model) switchView(next view) tea.Cmd {
	if next < 0 || next >= viewCount {
		return nil
	}
	if m.view != next && m.view >= 0 && m.view < viewCount {
		if onLeave := viewSpecs[m.view].onLeave; onLeave != nil {
			onLeave(m)
		}
	}
	m.view = next
	if onEnter := viewSpecs[next].onEnter; onEnter != nil {
		return onEnter(m)
	}
	return nil
}

func (m *Model) onViewChanged() tea.Cmd {
	spec := m.currentViewSpec()
	if spec.onEnter != nil {
		return spec.onEnter(m)
	}
	return nil
}

func (m *Model) viewInputActive() bool {
	spec := m.currentViewSpec()
	return spec.inputActive != nil && spec.inputActive(m)
}

func (m *Model) selectedViewSong() (store.Song, bool) {
	spec := m.currentViewSpec()
	if spec.selectedSong == nil {
		return store.Song{}, false
	}
	return spec.selectedSong(m)
}

// navSpec 声明导航轮转、页头菜单、命令面板直达和帮助说明的唯一真源。
type navSpec struct {
	name      string
	view      view
	mode      searchMode
	keyAction keymap.Action
	palAction paletteAction
	palLabel  string
	palDesc   string
}

var navSpecs = []navSpec{
	{name: "曲库", view: viewLibrary, keyAction: keymap.LibraryView, palLabel: "前往 · 曲库", palDesc: "返回歌单与曲目列表"},
	{name: "发现", view: viewDiscover, keyAction: keymap.Discover, palAction: palDiscover, palLabel: "前往 · 发现 / 电台与热门", palDesc: "聚合全部音源的推荐、榜单、电台与热门分区"},
	{name: "本地搜索", view: viewSearch, mode: searchLocalPlaylist, keyAction: keymap.LocalSearch, palLabel: "前往 · 本地搜索", palDesc: "在当前歌单或本地曲库中搜索歌曲"},
	{name: "音源搜索", view: viewSearch, mode: searchSource, keyAction: keymap.Search, palLabel: "前往 · 音源搜索", palDesc: "在线搜索各平台歌曲、播客与声音"},
	{name: "队列", view: viewQueue, keyAction: keymap.QueueView, palLabel: "前往 · 队列", palDesc: "查看并调整当前播放队列"},
	{name: "歌词", view: viewLyrics, keyAction: keymap.LyricsView, palLabel: "前往 · 歌词", palDesc: "全屏滚动歌词、选句跳转与复制"},
	{name: "下载", view: viewDownloads, keyAction: keymap.Downloads, palLabel: "前往 · 下载", palDesc: "管理已下载音频文件与缺失记录"},
	{name: "导入歌单", view: viewFolders, keyAction: keymap.Folders, palLabel: "前往 · 导入歌单", palDesc: "浏览并导入远端歌单与收藏夹"},
	{name: "同步", view: viewSync, keyAction: keymap.Sync, palAction: palSync, palLabel: "前往 · 同步", palDesc: "git 仓库、加密登录态与冲突处理"},
	{name: "登录", view: viewLogin, keyAction: keymap.Login, palLabel: "前往 · 登录", palDesc: "管理 B 站与网易云账号登录状态"},
	{name: "帮助", view: viewHelp, keyAction: keymap.HelpPage, palLabel: "前往 · 帮助", palDesc: "查看完整快捷键与交互说明"},
}

func (m *Model) activeNavPages() []navSpec {
	return navSpecs
}

func (m *Model) handleLoginKey(key tea.Key) (tea.Model, tea.Cmd) {
	if m.match(keymap.Up, key) {
		return m, m.switchLoginSource(-1)
	}
	if m.match(keymap.Down, key) {
		return m, m.switchLoginSource(1)
	}
	if m.match(keymap.Refresh, key) {
		if _, ok := m.userFor(m.loginSource); ok {
			return m, m.loadUsersCmd()
		}
		return m, m.refreshLoginQR()
	}
	if m.match(keymap.Source, key) {
		return m, m.switchLoginSource(1)
	}
	// login_image 默认绑定 o；v 作为历史键位继续兼容。
	if m.match(keymap.LoginImage, key) || isKey(key, "v") {
		if m.qrPath == "" {
			m.setNotice("二维码图片还没生成", false)
			return m, nil
		}
		if err := openLocalFile(m.qrPath); err != nil {
			m.setError(err)
		} else {
			m.setNotice("已打开二维码图片："+m.qrPath, false)
		}
		return m, nil
	}
	if m.match(keymap.Logout, key) || isKey(key, "W") || isKey(key, "X") {
		return m, m.logout(m.loginSource)
	}
	return m.handleCommonPlaybackKey(key)
}
