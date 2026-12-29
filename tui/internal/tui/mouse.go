package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

const doubleClickWindow = 450 * time.Millisecond

// handleMouseClick 把鼠标点击映射到已有的快捷键动作。
// 所有浮层统一经 overlaySpecs 正序拦截，避免点击穿透到后台界面。
func (m *Model) handleMouseClick(mouse tea.Mouse) (tea.Model, tea.Cmd) {
	if nm, cmd, handled := m.handleOverlayClick(mouse); handled {
		return nm, cmd
	}
	if m.hardModal() {
		// 搜索编辑态下仍允许点击页头退出输入并打开菜单/关于/账户。
		if m.view == viewSearch && m.searchEditing && mouse.Button == tea.MouseLeft {
			zone, hit := m.hitAt(mouse.X, mouse.Y)
			if hit {
				switch zone.target {
				case hitAbout:
					m.searchEditing = false
					m.aboutPopup = true
					return m, nil
				case hitPageMenu:
					m.searchEditing = false
					m.openPageMenu(mouse.X, mouse.Y+1)
					return m, nil
				case hitAccount:
					m.searchEditing = false
					return m, m.switchView(viewLogin)
				}
			}
			m.searchEditing = false
			if !hit {
				return m, nil
			}
		} else {
			return m, nil
		}
	}
	zone, hit := m.hitAt(mouse.X, mouse.Y)
	// 只有可双击的行（歌曲行、发现行、歌词行、混合/同步行）保留上一次点击用于双击判定。
	if !hit || (!isSongRow(zone.target) && zone.target != hitLyricRow && zone.target != hitMixRow && zone.target != hitSyncRow) {
		m.lastClickAt = time.Time{}
	}

	if mouse.Button == tea.MouseRight {
		if m.searchEditing {
			return m, nil
		}
		return m.handleRightClick(mouse, zone, hit)
	}
	if mouse.Button != tea.MouseLeft {
		return m, nil
	}

	if hit {
		switch zone.target {
		case hitAbout:
			m.searchEditing = false
			m.aboutPopup = true
			return m, nil
		case hitPageMenu:
			m.searchEditing = false
			m.openPageMenu(mouse.X, mouse.Y+1)
			return m, nil
		case hitAccount:
			m.searchEditing = false
			return m, m.switchView(viewLogin)
		}
	}

	if m.searchEditing {
		m.searchEditing = false
		if !hit {
			return m, nil
		}
	}
	if !hit {
		return m, nil
	}

	// 歌曲行支持修饰键多选：Ctrl+左键切换勾选，Shift+左键从上一个标记处连选。
	if zone.target == hitLibrarySong {
		switch {
		case mouse.Mod&tea.ModCtrl != 0:
			m.libraryFocus = focusSongs
			m.songIdx = zone.index
			m.toggleSelectionAt(zone.index)
			m.resetMarquee()
			m.lastClickAt = time.Time{}
			return m, nil
		case mouse.Mod&tea.ModShift != 0:
			m.libraryFocus = focusSongs
			from := m.songIdx
			if m.selectionValid() && m.selAnchor >= 0 {
				from = m.selAnchor
			}
			m.selectSongRange(from, zone.index)
			m.songIdx = zone.index
			m.resetMarquee()
			m.reportSelection()
			m.lastClickAt = time.Time{}
			return m, nil
		}
	}

	switch zone.target {
	case hitPlayPause:
		return m, m.togglePlayback()
	case hitNowPlayingPart:
		return m, m.openCurrentVideoParts()
	case hitMode:
		return m, m.setMode((m.mode + 1) % modeCount)
	case hitQuality:
		return m, m.cycleQuality()
	case hitLyricStrip:
		return m, m.switchView(viewLyrics)
	case hitSyncStatus:
		return m, m.openSyncPage()
	case hitLyricRow:
		if m.isDoubleClickPos(mouse) {
			return m, m.commitLyricFocus()
		}
		m.focusLyricLine(zone.index)
		return m, nil
	case hitHistoryTab:
		m.libraryFocus = focusSongs
		return m, m.switchHistoryTab(historyTab(zone.index))
	case hitHistoryFilter:
		m.libraryFocus = focusSongs
		if m.history.tab == historyTabRecent {
			return m, m.toggleHistoryDedupe()
		}
		if m.history.tab == historyTabTimeline {
			m.cycleHistoryEventFilter()
		}
		return m, nil
	case hitLibrarySong, hitManageRow, hitDiscoverRow, hitQueueSong, hitSearchResult, hitDownloadRow, hitHistoryEvent, hitHistoryStatsRow:
		cmd := m.selectHit(zone)
		if m.isDoubleClick(mouse, zone) {
			return m, tea.Batch(cmd, m.playZone(zone))
		}
		return m, cmd
	case hitMixRow:
		cmd := m.selectHit(zone)
		if m.isDoubleClick(mouse, zone) && m.mix != nil && zone.index >= 0 && zone.index < len(m.mix.items) {
			id := m.mix.items[zone.index].ID
			m.mix.selected[id] = !m.mix.selected[id]
		}
		return m, cmd
	case hitSyncRow:
		cmd := m.selectHit(zone)
		if m.isDoubleClick(mouse, zone) {
			rows := m.syncRows()
			if zone.index >= 0 && zone.index < len(rows) {
				if rows[zone.index].action == syncActAck {
					m.syncAck = !m.syncAck
					return m, cmd
				}
				return m, tea.Batch(cmd, m.runSyncRow(rows[zone.index]))
			}
		}
		return m, cmd
	}
	return m, m.selectHit(zone)
}

func isSongRow(target hitTarget) bool {
	switch target {
	case hitLibrarySong, hitManageRow, hitDiscoverRow, hitQueueSong, hitSearchResult, hitDownloadRow, hitHistoryEvent, hitHistoryStatsRow:
		return true
	}
	return false
}

// isDoubleClickPos 只按屏幕位置 + 时间判定双击（用于会重新居中的歌词页）。
func (m *Model) isDoubleClickPos(mouse tea.Mouse) bool {
	now := time.Now()
	matched := !m.lastClickAt.IsZero() &&
		now.Sub(m.lastClickAt) <= doubleClickWindow &&
		mouse.X == m.lastClickX && mouse.Y == m.lastClickY
	m.lastClickAt = now
	m.lastClickX = mouse.X
	m.lastClickY = mouse.Y
	m.lastClickTarget = hitLyricRow
	m.lastClickIndex = 0
	return matched
}

func (m *Model) isDoubleClick(mouse tea.Mouse, zone hitZone) bool {
	now := time.Now()
	matched := !m.lastClickAt.IsZero() &&
		now.Sub(m.lastClickAt) <= doubleClickWindow &&
		mouse.X == m.lastClickX && mouse.Y == m.lastClickY &&
		m.lastClickTarget == zone.target && m.lastClickIndex == zone.index
	m.lastClickAt = now
	m.lastClickX = mouse.X
	m.lastClickY = mouse.Y
	m.lastClickTarget = zone.target
	m.lastClickIndex = zone.index
	return matched
}

func (m *Model) playZone(zone hitZone) tea.Cmd {
	switch zone.target {
	case hitLibrarySong:
		m.libraryFocus = focusSongs
		m.songIdx = zone.index
		return m.playPlaylistIndex(zone.index)
	case hitManageRow:
		if m.manage != nil && zone.index >= 0 && zone.index < len(m.manage.rows) {
			m.libraryFocus = focusSongs
			m.manage.cursor = zone.index
			return m.activateManageRow()
		}
	case hitDiscoverRow:
		if m.discover != nil {
			m.discover.cursor = zone.index
			return m.activateDiscoverEntry()
		}
	case hitQueueSong:
		m.queueCursor = zone.index
		return m.playQueueIndex(zone.index)
	case hitSearchResult:
		m.searchIdx = zone.index
		if m.searchMode == searchSource {
			return m.playSearchResult(zone.index)
		}
		return m.playLocalResult(zone.index)
	case hitDownloadRow:
		m.downloadIdx = zone.index
		return m.activateDownloadRow(zone.index)
	case hitHistoryEvent:
		m.libraryFocus = focusSongs
		m.history.eventIdx = zone.index
		return m.activateHistoryRow()
	case hitHistoryStatsRow:
		m.libraryFocus = focusSongs
		m.history.statsIdx = zone.index
		return m.activateHistoryRow()
	}
	return nil
}

func (m *Model) handleRightClick(mouse tea.Mouse, zone hitZone, hit bool) (tea.Model, tea.Cmd) {
	if !hit {
		return m, nil
	}
	switch zone.target {
	case hitLibraryPlaylist:
		return m.openPlaylistMenu(zone, mouse.X, mouse.Y)
	case hitLibraryPlaylistPane:
		return m.openPlaylistListMenu(mouse.X, mouse.Y)
	case hitFolderRow:
		return m.openFolderMenu(zone, mouse.X, mouse.Y)
	case hitManageRow:
		return m.openManageMenu(zone, mouse.X, mouse.Y)
	case hitLibrarySong, hitDiscoverRow, hitQueueSong, hitSearchResult, hitDownloadRow:
		return m.openSongMenu(zone, mouse.X, mouse.Y)
	case hitHistoryTab, hitHistoryFilter, hitHistoryEvent, hitHistoryStatsRow, hitHistoryPane:
		return m.openHistoryContextMenu(zone, mouse.X, mouse.Y)
	case hitLyricRow:
		m.openLyricsMenu(zone.index, mouse.X, mouse.Y)
		return m, nil
	}
	return m, nil
}

// handleMouseWheel 把滚轮换算成滚动方向后，先经浮层栈正序拦截，再交给当前视图注册表处理。
// 底部播放状态行保留滚轮调音量。
func (m *Model) handleMouseWheel(mouse tea.Mouse) (tea.Model, tea.Cmd) {
	dir := 0
	switch mouse.Button {
	case tea.MouseWheelUp:
		dir = -1
	case tea.MouseWheelDown:
		dir = 1
	default:
		return m, nil
	}
	if nm, cmd, handled := m.handleOverlayWheel(mouse, dir); handled {
		return nm, cmd
	}
	if m.hardModal() {
		return m, nil
	}
	spec := m.currentViewSpec()
	if !spec.chromeless && m.frameFits() && mouse.Y == m.height-3 {
		return m, m.changeVolume(float64(-dir) * 0.02)
	}
	if mouse.Y < 2 || (!spec.chromeless && mouse.Y >= 2+m.bodyHeight()) {
		return m, nil
	}
	if spec.handleWheel != nil {
		return m, spec.handleWheel(m, mouse, dir)
	}
	return m, nil
}

// hardModal 自动由激活浮层与当前视图的输入态推导；保证鼠标不穿透浮层或正在编辑的输入框。
func (m *Model) hardModal() bool {
	return m.activeOverlay() != nil || m.viewInputActive()
}

func (m *Model) mouseBlocked() bool {
	return m.hardModal()
}
