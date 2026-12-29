package tui

import (
	"context"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

func (m *Model) handleLibraryKey(key tea.Key) (tea.Model, tea.Cmd) {
	if m.inPlaylistManage() && m.libraryFocus == focusSongs {
		return m.handlePlaylistManageKey(key)
	}
	if m.inHistoryPlaylist() {
		return m.handleHistoryKey(key)
	}
	switch {
	case m.match(keymap.Left, key):
		m.libraryFocus = focusPlaylists
		return m, nil
	case m.match(keymap.Right, key):
		m.libraryFocus = focusSongs
		return m, nil
	case m.match(keymap.Up, key):
		if m.libraryFocus == focusPlaylists {
			return m, m.movePlaylist(-1)
		}
		if m.songIdx > 0 {
			m.songIdx--
			m.resetMarquee()
		}
		return m, nil
	case m.match(keymap.Down, key):
		if m.libraryFocus == focusPlaylists {
			return m, m.movePlaylist(1)
		}
		if m.songIdx < len(m.songs)-1 {
			m.songIdx++
			m.resetMarquee()
		}
		return m, nil
	case key.Code == tea.KeyEnter || m.match(keymap.PlaySelected, key):
		if m.libraryFocus == focusPlaylists {
			if m.songsBusy {
				m.setNotice("歌单载入中…", false)
				return m, nil
			}
			if len(m.songs) == 0 {
				m.setNotice("这个歌单还是空的", false)
				return m, nil
			}
			return m, m.playPlaylistFromStart()
		}
		if len(m.songs) == 0 {
			return m, nil
		}
		if m.selectionCount() > 0 {
			return m, m.playSelectedSongs()
		}
		return m, m.playPlaylistIndex(m.songIdx)
	case m.match(keymap.Enqueue, key):
		if m.libraryFocus == focusPlaylists {
			return m, m.needSongFocus()
		}
		if m.selectionCount() > 0 {
			return m, m.enqueueSelectedSongs()
		}
		return m, m.enqueueCurrent()
	case m.match(keymap.PlayNext, key):
		if m.libraryFocus == focusPlaylists {
			return m, m.needSongFocus()
		}
		if m.selectionCount() > 0 {
			return m, m.insertSelectedNext()
		}
		if m.songIdx >= 0 && m.songIdx < len(m.songs) {
			return m, m.insertNext(m.songs[m.songIdx])
		}
		return m, nil
	case m.match(keymap.Folders, key):
		return m, m.openFolders(m.defaultFolderSource())

	case m.match(keymap.MixEdit, key):
		if m.libraryFocus == focusSongs {
			return m, m.needPlaylistFocus()
		}
		if p, ok := m.currentPlaylist(); ok && p.Kind == "mixin" {
			return m, m.openMixEditor(p.ID)
		}
		m.setNotice("只有混合歌单可以编辑引用", true)
		return m, nil
	case m.match(keymap.Unlock, key):
		if m.libraryFocus == focusSongs {
			return m, m.needPlaylistFocus()
		}
		if p, ok := m.currentPlaylist(); ok && p.Kind == "remote" && !app.IsDailyPlaylist(p) {
			m.beginPrompt(promptUnlockPlaylist)
			return m, nil
		}
		m.setNotice("只有普通同步歌单可以解锁", true)
		return m, nil
	case m.match(keymap.Rename, key):
		if m.libraryFocus == focusSongs {
			return m, m.needPlaylistFocus()
		}
		p, ok := m.currentPlaylist()
		if !ok || !store.IsEditableKind(p.Kind) {
			m.setNotice("只有本地、混合或文件夹歌单可以重命名", true)
			return m, nil
		}
		m.beginPrompt(promptRenamePlaylist)
		return m, nil
	case m.match(keymap.Delete, key):
		if m.libraryFocus == focusSongs {
			return m, m.needPlaylistFocus()
		}
		p, ok := m.currentPlaylist()
		if !ok {
			m.setNotice("没有选中的歌单", true)
			return m, nil
		}
		if app.IsDailyPlaylist(p) {
			m.setNotice("每日推荐入口不能删除", true)
			return m, nil
		}
		m.beginPrompt(promptDeletePlaylist)
		return m, nil
	case m.match(keymap.Remove, key):
		if m.libraryFocus == focusPlaylists {
			return m, m.needSongFocus()
		}
		return m, m.removeSelected()
	case isCtrl(key, 't') || isKey(key, "#"):
		return m, m.openTagsFilter(false)
	case m.match(keymap.Refresh, key):
		if p, ok := m.currentPlaylist(); ok {
			m.songsBusy = true
			return m, m.loadSongsCmdFor(p, true)
		}
		return m, nil
	}
	return m.handleCommonPlaybackKey(key)
}

func (m *Model) needSongFocus() tea.Cmd {
	m.setNotice("先按 → / l 切到歌曲列表", false)
	return nil
}

func (m *Model) needPlaylistFocus() tea.Cmd {
	m.setNotice("先按 ← / h 切到歌单列表", false)
	return nil
}

// handleFolderKey 处理远端歌单/收藏夹导入页。
func (m *Model) handleFolderKey(key tea.Key) (tea.Model, tea.Cmd) {
	switch {
	case m.match(keymap.Up, key):
		if m.folderIdx > 0 {
			m.folderIdx--
		}
		return m, nil
	case m.match(keymap.Down, key):
		if m.folderIdx < len(m.folderItems)-1 {
			m.folderIdx++
		}
		return m, nil
	case key.Code == tea.KeyEnter || m.match(keymap.PlaySelected, key):
		return m, m.addSelectedFolder()
	case m.match(keymap.Source, key):
		return m, m.switchFolderSource()
	case m.match(keymap.Refresh, key):
		m.folderBusy = true
		return m, m.loadRemoteFoldersCmd(m.folderSource)
	}
	return m.handleCommonPlaybackKey(key)
}

func (m *Model) defaultFolderSource() source.ID {
	infos := m.allSourceInfos()
	if len(infos) == 0 {
		return ""
	}
	if m.sourceLoggedIn(m.folderSource) && m.sourceCaps(m.folderSource).Has(source.CapRemotePlaylists) {
		return m.folderSource
	}
	if m.sourceLoggedIn(m.loginSource) && m.sourceCaps(m.loginSource).Has(source.CapRemotePlaylists) {
		return m.loginSource
	}
	for _, info := range infos {
		if m.sourceLoggedIn(info.ID) && info.CapsMask.Has(source.CapRemotePlaylists) {
			return info.ID
		}
	}
	for _, info := range infos {
		if info.CapsMask.Has(source.CapRemotePlaylists) {
			return info.ID
		}
	}
	return ""
}

func (m *Model) switchFolderSource() tea.Cmd {
	infos := m.allSourceInfos()
	if len(infos) == 0 {
		return nil
	}
	var ids []source.ID
	for _, info := range infos {
		if info.CapsMask.Has(source.CapRemotePlaylists) {
			ids = append(ids, info.ID)
		}
	}
	if len(ids) <= 1 {
		return nil
	}
	idx := 0
	for i, id := range ids {
		if id == m.folderSource {
			idx = i
			break
		}
	}
	m.folderSource = ids[(idx+1)%len(ids)]
	m.folderItems = nil
	m.folderIdx = 0
	m.folderBusy = true
	return m.loadRemoteFoldersCmd(m.folderSource)
}

func (m *Model) startLoadFolders(srcID source.ID) tea.Cmd {
	if len(m.allSourceInfos()) == 0 {
		m.setNotice("没有可用的音源", true)
		return nil
	}
	if _, ok := m.sourceInfo(srcID); !ok || !m.sourceLoggedIn(srcID) {
		m.setNotice("请先登录 "+m.sourceName(srcID)+" 再浏览歌单", true)
		return nil
	}
	m.folderSource = srcID
	m.folderItems = nil
	m.folderIdx = 0
	m.folderBusy = true
	return m.loadRemoteFoldersCmd(srcID)
}

func (m *Model) openFolders(srcID source.ID) tea.Cmd {
	if len(m.allSourceInfos()) == 0 {
		m.setNotice("没有可用的音源", true)
		return nil
	}
	if _, ok := m.sourceInfo(srcID); !ok || !m.sourceLoggedIn(srcID) {
		m.setNotice("请先登录 "+m.sourceName(srcID)+" 再浏览歌单", true)
		return nil
	}
	m.folderSource = srcID
	m.folderItems = nil
	m.folderIdx = 0
	m.folderBusy = true
	_ = m.switchView(viewFolders)
	return m.loadRemoteFoldersCmd(srcID)
}

func (m *Model) addSelectedFolder() tea.Cmd {
	if m.folderIdx < 0 || m.folderIdx >= len(m.folderItems) {
		return nil
	}
	p := m.folderItems[m.folderIdx]
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			imported, err := client.ImportRemotePlaylist(ctx, p)
			id := p.ID
			if imported.ID != "" {
				id = imported.ID
			}
			return daemonPlaylistMutatedMsg{
				playlistID:      id,
				notice:          "已添加歌单：" + p.Title,
				switchToLibrary: true,
				reloadPlaylists: true,
				err:             err,
			}
		}
	}
	if m.store == nil {
		return nil
	}
	if _, err := m.service().ImportRemotePlaylist(p); err != nil {
		m.setError(err)
		return nil
	}
	m.pendingPlaylistID = p.ID
	_ = m.switchView(viewLibrary)
	m.setNotice("已添加歌单："+p.Title, false)
	return m.loadLocalPlaylistsCmd()
}

// playPlaylistFromMenu 播放右键菜单选中的歌单：必要时先切过去，
// 曲目还在异步载入时等 songsMsg 到达后自动从头播放。
func (m *Model) playPlaylistFromMenu(idx int) tea.Cmd {
	if idx == m.historySidebarIndex() {
		m.libraryFocus = focusPlaylists
		if !m.historySelected {
			cmd := m.selectHistoryEntry()
			m.pendingPlayPlaylist = true
			m.setNotice("播放记录载入中，载入后自动播放…", false)
			return cmd
		}
		if m.history.busy {
			m.pendingPlayPlaylist = true
			m.setNotice("播放记录载入中，载入后自动播放…", false)
			return nil
		}
		return m.playPlaylistFromStart()
	}
	if idx < 0 || idx >= len(m.playlists) {
		return nil
	}
	m.libraryFocus = focusPlaylists
	if idx != m.playlistIdx {
		cmd := m.selectPlaylist(idx)
		m.pendingPlayPlaylist = true
		m.setNotice("歌单载入中，载入后自动播放…", false)
		return cmd
	}
	if m.songsBusy {
		m.pendingPlayPlaylist = true
		m.setNotice("歌单载入中，载入后自动播放…", false)
		return nil
	}
	return m.playPlaylistFromStart()
}

// playPlaylistFromStart 从当前歌单开始播放：随机模式下先整体洗牌，
// 第一首也是随机的（不是固定播歌单第一首）。
func (m *Model) playPlaylistFromStart() tea.Cmd {
	if len(m.songs) == 0 {
		m.setNotice("这个歌单还是空的", false)
		return nil
	}
	m.songIdx = 0
	return m.playPlaylistAt(0, true)
}

// playPlaylistIndex 从歌单第 idx 首开始播放（显式点歌时保留该曲目）。
func (m *Model) playPlaylistIndex(idx int) tea.Cmd {
	return m.playPlaylistAt(idx, false)
}

func (m *Model) playPlaylistAt(idx int, randomFirst bool) tea.Cmd {
	if idx < 0 || idx >= len(m.songs) {
		return nil
	}
	queue := make([]store.Song, len(m.songs))
	for i := range m.songs {
		queue[i] = store.NormalizeSong(m.songs[i])
	}
	if m.isDaemonClient() {
		notice := ""
		if p, ok := m.currentPlaylist(); ok {
			queueLabel := "已载入队列"
			if m.mode == modeShuffle {
				queueLabel = "已洗牌入队"
			}
			notice = fmt.Sprintf("播放歌单：%s（%d 首，%s）", p.Title, len(queue), queueLabel)
		} else if m.inHistoryPlaylist() {
			notice = fmt.Sprintf("播放最近播放（%d 首）", len(queue))
		}
		playlistID := ""
		if randomFirst {
			playlistID = m.currentPlaylistID()
		}
		return m.daemonPlayBatch("play", playlistID, queue, idx, notice)
	}
	m.setPlayingPlaylist(m.currentPlaylistID())
	if randomFirst && m.mode == modeShuffle {
		m.withQueueMutation(func(c *player.Controller) { c.LoadQueueRandom(queue) })
		m.queueCursor = m.queueIdx
	} else {
		m.loadQueue(queue, idx)
	}
	if p, ok := m.currentPlaylist(); ok {
		queueLabel := "已载入队列"
		if m.mode == modeShuffle {
			queueLabel = "已洗牌入队"
		}
		m.setNotice(fmt.Sprintf("播放歌单：%s（%d 首，%s）", p.Title, len(queue), queueLabel), false)
	} else if m.inHistoryPlaylist() {
		m.setNotice(fmt.Sprintf("播放最近播放（%d 首）", len(queue)), false)
	}
	return m.playSong(m.queue[m.queueIdx])
}

func (m *Model) movePlaylist(delta int) tea.Cmd {
	cur := m.sidebarPlaylistCursor()
	if cur < 0 {
		return m.selectPlaylist(0)
	}
	return m.selectPlaylist(cur + delta)
}

func (m *Model) selectPlaylist(idx int) tea.Cmd {
	total := m.sidebarPlaylistCount()
	if total == 0 {
		return nil
	}
	idx = clampInt(idx, 0, total-1)
	if idx == m.historySidebarIndex() {
		if m.historySelected {
			return nil
		}
		return m.selectHistoryEntry()
	}
	if !m.historySelected && idx == m.playlistIdx {
		return nil
	}
	m.clearSelection()
	m.closePlaylistManage()
	m.historySelected = false
	m.playlistIdx = idx
	m.songIdx = 0
	m.songs = nil
	m.songsBusy = true
	return m.loadSongsCmd(false)
}

func (m *Model) addCurrentToPlaylist() tea.Cmd {
	if m.songIdx < 0 || m.songIdx >= len(m.songs) {
		return nil
	}
	return m.openAddSongPicker(m.songs[m.songIdx])
}

func removeSongsNotice(kind string, removed int, firstTitle string) string {
	switch kind {
	case "remote":
		if removed == 1 {
			return "已从本地缓存移除（刷新同步会恢复）：" + firstTitle
		}
		return fmt.Sprintf("已从本地缓存移除 %d 首（刷新同步会恢复）", removed)
	case "mixin":
		if removed == 1 {
			return "已在本歌单隐藏（源歌单不变）：" + firstTitle
		}
		return fmt.Sprintf("已在本歌单隐藏 %d 首（源歌单不变）", removed)
	default:
		if removed == 1 {
			return "已从歌单移除：" + firstTitle
		}
		return fmt.Sprintf("已从歌单移除：%d 首", removed)
	}
}

func (m *Model) removeSelected() tea.Cmd {
	songs := m.batchSongs()
	if len(songs) == 0 {
		return nil
	}
	p, ok := m.currentPlaylist()
	if !ok {
		return nil
	}
	if m.isDaemonClient() {
		client := m.daemon
		copied := append([]store.Song(nil), songs...)
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			removed := 0
			var firstErr error
			for _, raw := range copied {
				song := store.NormalizeSong(raw)
				if err := client.RemoveSongFromPlaylist(ctx, p.ID, song.ID); err != nil {
					firstErr = err
					break
				}
				removed++
			}
			notice := ""
			if removed == len(copied) && removed > 0 {
				notice = removeSongsNotice(p.Kind, removed, store.NormalizeSong(copied[0]).Title)
			}
			return daemonPlaylistMutatedMsg{
				playlistID:     p.ID,
				notice:         notice,
				clearSelection: removed > 0,
				reloadSongs:    removed > 0,
				err:            firstErr,
			}
		}
	}
	removed := 0
	for _, raw := range songs {
		song := store.NormalizeSong(raw)
		if err := m.service().RemoveSongFromPlaylist(p.ID, song.ID); err != nil {
			m.setError(err)
			if removed == 0 {
				return nil
			}
			break
		}
		removed++
	}
	if removed == 0 {
		return nil
	}
	m.clearSelection()
	if removed < len(songs) {
		// 中途失败时保留错误提示，已移除的部分照常刷新出来。
		return m.loadSongsCmd(false)
	}
	m.setNotice(removeSongsNotice(p.Kind, removed, store.NormalizeSong(songs[0]).Title), false)
	return m.loadSongsCmd(false)
}

// addFolderCmd 在后台完成建歌单 + 首次扫描，避免阻塞界面。
func (m *Model) addFolderCmd(path string) tea.Cmd {
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			playlist, scan, err := client.RunFolderTask(ctx, "add", "", path)
			return folderAddedMsg{playlist: playlist, scan: scan, err: err}
		}
	}
	svc := m.service()
	return func() tea.Msg {
		playlist, scan, err := svc.AddLocalFolder(path)
		return folderAddedMsg{playlist: playlist, scan: scan, err: err}
	}
}

// setFolderRootCmd 更换文件夹并重扫。
func (m *Model) setFolderRootCmd(playlistID, path string) tea.Cmd {
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			playlist, scan, err := client.RunFolderTask(ctx, "replace", playlistID, path)
			return folderAddedMsg{playlist: playlist, scan: scan, err: err}
		}
	}
	svc := m.service()
	return func() tea.Msg {
		scan, err := svc.SetLibraryRoot(playlistID, path)
		return folderAddedMsg{playlist: scan.Playlist, scan: scan, err: err}
	}
}

// rescanFolderCmd 重新扫描当前文件夹歌单。
func (m *Model) rescanFolderCmd(playlistID string) tea.Cmd {
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			playlist, scan, err := client.RunFolderTask(ctx, "rescan", playlistID, "")
			return folderAddedMsg{playlist: playlist, scan: scan, err: err}
		}
	}
	svc := m.service()
	return func() tea.Msg {
		scan, err := svc.RescanLibrary(playlistID)
		return folderAddedMsg{playlist: scan.Playlist, scan: scan, err: err}
	}
}

func (m *Model) currentPlaylist() (store.Playlist, bool) {
	if m.historySelected {
		return store.Playlist{}, false
	}
	if m.playlistIdx < 0 || m.playlistIdx >= len(m.playlists) {
		return store.Playlist{}, false
	}
	return m.playlists[m.playlistIdx], true
}

func (m *Model) currentPlaylistID() string {
	if p, ok := m.currentPlaylist(); ok {
		return p.ID
	}
	return ""
}

// syncPlaylistCount 用一次曲目加载的结果更新侧栏里对应歌单的曲目数。
// 歌单可能已经不在列表里（例如同步删除），此时静默跳过。
func (m *Model) syncPlaylistCount(id string, count int) {
	if id == "" || count < 0 {
		return
	}
	for i := range m.playlists {
		if m.playlists[i].ID == id {
			m.playlists[i].Count = count
			return
		}
	}
}

func (m *Model) setPlayingPlaylist(id string) {
	if m.playingPlaylistID == id {
		return
	}
	m.playingPlaylistID = id
	if m.isDaemonClient() {
		return
	}
	m.service().SavePlayingPlaylist(id)
}
