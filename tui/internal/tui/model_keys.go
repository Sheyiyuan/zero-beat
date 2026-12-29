package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

func (m *Model) handleKey(key tea.Key) (tea.Model, tea.Cmd) {
	if nm, cmd, handled := m.handleOverlayKey(key); handled {
		return nm, cmd
	}
	if m.view == viewSearch && m.searchEditing {
		return m.handleSearchInput(key)
	}
	if spec := m.currentViewSpec(); spec.exclusiveKeys && spec.handleKey != nil {
		return spec.handleKey(m, key)
	}

	switch {
	case isCtrl(key, 'c'):
		m.shutdown()
		return m, tea.Quit
	case key.Code == tea.KeyEscape:
		if m.view == viewLyrics && len(m.lyricSelection) > 0 {
			m.lyricSelection = nil
			m.setNotice("已取消选择", false)
			return m, nil
		}
		if m.view == viewLyrics && m.lyricBrowsing() {
			m.followLyricLine()
			return m, nil
		}
		// 曲库管理树视图中，esc 退出回到常规歌单视图并刷新歌曲列表。
		if m.inPlaylistManage() {
			return m, m.exitPlaylistManage()
		}
		// 曲库里有批量选择时，esc 先取消选择，不直接离开页面。
		if m.view == viewLibrary && m.hasSelection() {
			m.clearSelection()
			m.setNotice("已取消选择", false)
			return m, nil
		}
		// 发现页在子层时，esc 先退回上一层。
		if m.view == viewDiscover {
			if cmd, popped := m.popBrowseHistory(&m.discover); popped {
				return m, cmd
			}
		}
		// esc 只做「取消 / 返回曲库」；关于入口在页头 zero 与命令面板。
		if m.view != viewLibrary {
			return m, m.switchView(viewLibrary)
		}
		return m, nil
	case m.match(keymap.Back, key):
		if m.view == viewDiscover {
			if cmd, popped := m.popBrowseHistory(&m.discover); popped {
				return m, cmd
			}
		}
		if m.view != viewLibrary {
			return m, m.switchView(viewLibrary)
		}
		return m, nil
	case key.Code == tea.KeyTab:
		step := 1
		if isShiftTab(key) {
			step = -1
		}
		return m.openPage(m.cyclePage(step))
	case m.match(keymap.Select, key):
		if m.view == viewLyrics {
			m.toggleLyricSelection()
			return m, nil
		}
		return m, m.handleSelectKey()
	case m.match(keymap.SelectAll, key):
		return m, m.handleSelectAllKey()
	case m.view == viewLibrary && m.match(keymap.ManagePlaylist, key):
		if m.inHistoryPlaylist() {
			return m, m.cycleHistoryTab(1)
		}
		return m, m.togglePlaylistManage()
	case m.inPlaylistManage() && m.libraryFocus == focusSongs && (key.Code == tea.KeySpace || key.Text == " "):
		return m.handlePlaylistManageKey(key)
	case m.manageOnGroupRow() && (isKey(key, "a") || isKey(key, "1") || isKey(key, "x")):
		return m.handlePlaylistManageKey(key)
	case m.view == viewMix && (key.Code == tea.KeySpace || key.Text == " "):
		return m.handleMixKey(key)
	case m.match(keymap.PlayPause, key):
		return m, m.togglePlayback()
	case m.match(keymap.Quit, key):
		m.shutdown()
		return m, tea.Quit
	case m.match(keymap.Sync, key):
		return m, m.openSyncPage()
	case m.match(keymap.LibraryView, key):
		return m, m.switchView(viewLibrary)
	case m.match(keymap.Discover, key):
		return m, m.switchView(viewDiscover)
	case m.match(keymap.QueueView, key):
		return m, m.switchView(viewQueue)
	case m.match(keymap.LyricsView, key):
		return m, m.switchView(viewLyrics)
	case m.match(keymap.Comments, key):
		return m, m.openSelectedContent(contentComments)
	case m.match(keymap.Profiles, key):
		return m, m.openCurrentProfiles()
	case m.match(keymap.Related, key):
		return m, m.openSelectedContent(contentRelated)
	case m.match(keymap.VideoParts, key):
		if song, ok := m.actionSong(); ok {
			return m, m.openVideoParts(song)
		}
		m.setNotice("当前页面没有选中的 B 站视频", true)
		return m, nil
	case m.match(keymap.EditAlias, key):
		if song, ok := m.actionSong(); ok {
			m.openAliasEditor(song)
			return m, nil
		}
		m.setNotice("当前页面没有选中的歌曲", true)
		return m, nil
	case m.match(keymap.OpenSource, key):
		if song, ok := m.actionSong(); ok {
			return m, m.openInSource(song)
		}
		m.setNotice("当前页面没有可打开的歌曲", true)
		return m, nil
	case m.match(keymap.LikeTrack, key):
		return m, m.handleLikeKey()
	case m.match(keymap.FMTrash, key):
		return m, m.handleFMTrashKey()
	case m.match(keymap.Downloads, key):
		return m, m.openDownloads()
	case m.match(keymap.LocalSearch, key):
		m.openLocalSearch(searchLocalPlaylist)
		return m, nil
	case m.match(keymap.Search, key):
		m.openSourceSearch()
		return m, nil
	case m.match(keymap.HelpPage, key):
		if m.view == viewHelp {
			return m, m.switchView(viewLibrary)
		}
		return m, m.switchView(viewHelp)
	case m.match(keymap.HelpPopup, key):
		m.helpPopup = !m.helpPopup
		m.helpPopupOffset = 0
		return m, nil
	case m.match(keymap.Login, key):
		return m, m.switchView(viewLogin)
	case m.match(keymap.Mute, key):
		return m, m.toggleMute()
	case m.match(keymap.Quality, key):
		return m, m.cycleQuality()
	case m.match(keymap.Sleep, key):
		return m, m.cycleSleep()
	// 歌词偏移在任意视图都能调，底部的常驻歌词条会立刻反映结果。
	case m.match(keymap.OffsetDown, key):
		return m, m.shiftLyrics(-500)
	case m.match(keymap.OffsetUp, key):
		return m, m.shiftLyrics(500)
	case m.match(keymap.OffsetReset, key):
		return m, m.resetLyricOffset()
	case m.match(keymap.Download, key):
		if m.view == viewHelp || m.view == viewLogin {
			break
		}
		return m, m.startCurrentDownload()
	case m.match(keymap.DownloadSelected, key):
		if m.view == viewHelp || m.view == viewLogin {
			break
		}
		return m, m.startSelectedDownload()
	case m.match(keymap.BindLyrics, key):
		return m, m.openLyricBind()
	case m.match(keymap.EditClip, key):
		if m.view == viewHelp || m.view == viewLogin {
			break
		}
		return m, m.openClipEditor()
	case m.match(keymap.New, key):
		// N 始终打开命令面板（新建本地/混合歌单、同步、解锁、关于），
		// 不随焦点改变行为；歌单栏右键也走同一个面板。
		m.openPalette()
		return m, nil
	case m.match(keymap.AddPlaylist, key):
		if m.view == viewLibrary && m.libraryFocus == focusSongs {
			if songs := m.selectedSongs(); len(songs) > 0 {
				return m, m.openAddSongsPicker(songs)
			}
		}
		if song, ok := m.songForPlaylistAdd(); ok {
			return m, m.openAddSongPicker(song)
		}
		if m.view == viewLibrary && m.libraryFocus == focusPlaylists {
			return m, m.needSongFocus()
		}
		return m, nil
	case m.match(keymap.MergePlaylist, key):
		if m.view != viewLibrary {
			return m, nil
		}
		return m, m.openMergePicker()
	}

	if h := m.currentViewSpec().handleKey; h != nil {
		return h(m, key)
	}
	return m.handleCommonPlaybackKey(key)
}

func (m *Model) handleCommonPlaybackKey(key tea.Key) (tea.Model, tea.Cmd) {
	switch {
	case m.match(keymap.Next, key):
		return m, m.advance()
	case m.match(keymap.Previous, key):
		return m, m.rewind()
	case m.match(keymap.Restart, key):
		return m, m.restartCurrentTrack()
	case m.match(keymap.SeekBack5, key) || key.Code == tea.KeyLeft:
		return m, m.seekBy(-5 * time.Second)
	case m.match(keymap.SeekBack1, key):
		return m, m.seekBy(-1 * time.Second)
	case m.match(keymap.SeekFwd5, key) || key.Code == tea.KeyRight:
		return m, m.seekBy(5 * time.Second)
	case m.match(keymap.SeekFwd10, key):
		return m, m.seekBy(10 * time.Second)
	case m.match(keymap.VolumeUp, key):
		return m, m.changeVolume(0.05)
	case m.match(keymap.VolumeDown, key):
		return m, m.changeVolume(-0.05)
	case m.match(keymap.CompUp, key):
		return m, m.changeComp(1)
	case m.match(keymap.CompDown, key):
		return m, m.changeComp(-1)
	case m.match(keymap.SongCompUp, key):
		return m, m.changeSongComp(1)
	case m.match(keymap.SongCompDown, key):
		return m, m.changeSongComp(-1)
	case m.match(keymap.Mode, key):
		return m, m.setMode((m.mode + 1) % modeCount)
	case m.match(keymap.PageUp, key):
		return m, m.pageMove(-1)
	case m.match(keymap.PageDown, key):
		return m, m.pageMove(1)
	case m.match(keymap.Top, key):
		return m, m.moveTopCmd()
	case m.match(keymap.Bottom, key):
		return m, m.moveBottomCmd()
	}
	return m, nil
}

// pageMove 实现 musicfox 风格的翻页：统一由 viewSpecs 分发。
func (m *Model) pageMove(delta int) tea.Cmd {
	if fn := m.currentViewSpec().pageMove; fn != nil {
		return fn(m, delta)
	}
	return nil
}

func (m *Model) moveTopCmd() tea.Cmd {
	if fn := m.currentViewSpec().moveTop; fn != nil {
		return fn(m)
	}
	return nil
}

func (m *Model) moveBottomCmd() tea.Cmd {
	if fn := m.currentViewSpec().moveBottom; fn != nil {
		return fn(m)
	}
	return nil
}

func (m *Model) moveTop() { _ = m.moveTopCmd() }

func (m *Model) moveBottom() { _ = m.moveBottomCmd() }

// handleHelpKey 处理帮助页滚动；直接复用弹窗的滚动入口，保证两种帮助一致。
func (m *Model) handleHelpKey(key tea.Key) (tea.Model, tea.Cmd) {
	switch {
	case m.match(keymap.Up, key):
		m.scrollHelp(-1)
		return m, nil
	case m.match(keymap.Down, key):
		m.scrollHelp(1)
		return m, nil
	case m.match(keymap.PageUp, key):
		m.scrollHelp(-m.helpViewport())
		return m, nil
	case m.match(keymap.PageDown, key):
		m.scrollHelp(m.helpViewport())
		return m, nil
	case m.match(keymap.Top, key):
		m.scrollHelpToTop()
		return m, nil
	case m.match(keymap.Bottom, key):
		m.scrollHelpToBottom()
		return m, nil
	}
	return m.handleCommonPlaybackKey(key)
}

// helpViewport 返回帮助页可见行数，与 render() 的正文高度保持一致。
// 直接复用 bodyHeight，底部出现歌词条/下载进度行时也能正确计算边界。
func (m *Model) helpViewport() int {
	return m.bodyHeight()
}
