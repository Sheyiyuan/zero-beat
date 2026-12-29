package tui

import (
	"errors"
	"fmt"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	syncpkg "github.com/sheyiyuan/zero-beat/core/sync"
	"github.com/sheyiyuan/zero-beat/tui/internal/audio"
	"github.com/sheyiyuan/zero-beat/tui/internal/control"
)

// Update 处理消息。
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	previousSettings := m.playbackSettings()
	defer func() { m.recordSettingsChanges(previousSettings) }()
	if cmd, handled := m.handlePlaylistManageMsg(msg); handled {
		return m, cmd
	}
	if cmd, handled := m.handleHistoryMsg(msg); handled {
		return m, cmd
	}
	if cmd, handled := m.handleBrowseMsg(msg); handled {
		return m, cmd
	}
	if cmd, handled := m.handleContentMsg(msg); handled {
		return m, cmd
	}
	if cmd, handled := m.handleTagsMsg(msg); handled {
		return m, cmd
	}
	if cmd, handled := m.handleFeedbackMsg(msg); handled {
		return m, cmd
	}
	// 歌词来源浮层的异步结果先归它，其余消息继续走常规分支。
	if cmd, handled := m.handleLyricBindMsg(msg); handled {
		return m, cmd
	}
	switch msg := msg.(type) {
	case folderAddedMsg:
		if msg.err != nil {
			m.setError(msg.err)
		}
		if msg.playlist.ID != "" {
			m.pendingPlaylistID = msg.playlist.ID
			notice := fmt.Sprintf("本地文件夹：%s · %d 首", msg.playlist.Title, msg.scan.Scanned)
			if msg.scan.Subdirs > 0 {
				notice += fmt.Sprintf(" · 未扫描 %d 个子文件夹", msg.scan.Subdirs)
			}
			if len(msg.scan.Warnings) > 0 {
				m.setWarn(notice + " · " + msg.scan.Warnings[0])
			} else if msg.err == nil {
				m.setNotice(notice, false)
			}
		}
		return m, m.loadLocalPlaylistsCmd()

	case bindLocalSongsMsg:
		if m.lyricBind == nil {
			return m, nil
		}
		if msg.err != nil {
			m.lyricBind.err = msg.err.Error()
		}
		m.lyricBind.localSongs = msg.songs
		m.lyricBind.localIdx = 0
		return m, nil

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(tea.Key(msg))

	case control.Request:
		return m.handleControlRequest(msg)

	case control.Invocation:
		return m, m.dispatchRPC(msg)

	case playerTrackRPCMsg:
		return m, m.finishPlayerTrackRPC(msg)

	case libraryRPCMsg:
		return m, m.finishLibraryRPC(msg)

	case rpcLibraryTaskMsg:
		return m, m.finishLibraryTask(msg)

	case tea.PasteMsg:
		if m.daemonDisconnected {
			return m, nil
		}
		return m, m.handlePaste(msg.Content)

	case aliasSavedMsg:
		if msg.err != nil {
			m.setError(msg.err)
			return m, nil
		}
		return m, m.applySongAliasChange(msg.songID, msg.customTitle)

	case tea.MouseClickMsg:
		return m.handleMouseClick(tea.Mouse(msg))

	case tea.MouseWheelMsg:
		return m.handleMouseWheel(tea.Mouse(msg))

	case downloadEventMsg:
		return m.handleDownloadEvent(msg)

	case daemonSnapshotMsg:
		return m, m.applyDaemonSnapshot(msg)

	case daemonQueueMsg:
		return m, m.applyDaemonQueue(msg)

	case daemonEventMsg:
		cmd := m.applyDaemonEvent(msg)
		return m, tea.Batch(cmd, waitDaemonEventCmd(m.daemon))

	case daemonResyncMsg:
		return m, tea.Batch(m.daemonFetchSnapshotCmd(), waitDaemonEventCmd(m.daemon))

	case daemonRPCResultMsg:
		if msg.err != nil {
			m.setError(msg.err)
		} else if msg.notice != "" {
			m.setNotice(msg.notice, false)
		}
		return m, nil

	case daemonDisconnectedMsg:
		return m.handleDaemonDisconnected(msg)

	case daemonReconnectedMsg:
		return m.handleDaemonReconnected(msg)

	case tickMsg:
		if m.daemonDisconnected {
			return m, tickCmd()
		}
		var tick player.TickResult
		if m.isDaemonClient() {
			m.tickDaemonPosition()
		} else {
			wasPlaying := m.state == audio.StatePlaying
			m.withController(func(c *player.Controller) { tick = c.Tick(time.Now()) })
			if wasPlaying && m.state == audio.StatePaused {
				m.recordPlaybackPause("sleep_timer")
			}
			m.activityHeartbeat()
		}
		if len(m.lyricLines) > 0 {
			// 前奏/回退到第一句之前时 ActiveIndex 返回 -1，也要如实写回，
			// 否则底部歌词条会停在上一次高亮的那句。
			m.lyricIdx = lyrics.ActiveIndex(m.lyricLines, int(m.position/time.Millisecond))
		}
		m.advanceMarquee()
		if m.lyricFollow {
			m.lyricFocus = m.lyricIdx
		}
		if m.note.text != "" && time.Since(m.note.at) > 4*time.Second {
			m.note = notice{}
		}
		if tick.SleepPaused {
			m.setNotice("睡眠定时结束，已暂停", false)
		}
		m.notifySyncIfChanged()
		cmds := []tea.Cmd{tickCmd()}
		if !m.nextSessionCheck.IsZero() && time.Now().After(m.nextSessionCheck) {
			m.nextSessionCheck = time.Now().Add(sessionCheckInterval)
			if m.store != nil && m.sources != nil {
				cmds = append(cmds, m.loadUsersCmd())
			}
		}
		if !m.nextSessionRefresh.IsZero() && time.Now().After(m.nextSessionRefresh) {
			m.nextSessionRefresh = time.Now().Add(sessionRefreshInterval)
			if m.sources != nil {
				cmds = append(cmds, m.refreshSessionsCmd())
			}
		}
		if !m.isDaemonClient() {
			if cmd := m.syncArtwork(); cmd != nil {
				cmds = append(cmds, cmd)
			}
			m.publishNowPlaying()
		}
		return m, tea.Batch(cmds...)

	case engineEventMsg:
		return m.handleEngineEvent(msg.ev)

	case sysCommandMsg:
		cmd := m.applySysCommand(msg.cmd)
		m.publishNowPlaying()
		cmds := []tea.Cmd{waitSysmediaCmd(m.sys)}
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
		return m, tea.Batch(cmds...)

	case syncEventMsg:
		return m.handleSyncEvent(msg.ev)

	case syncStatusMsg:
		m.syncStatus = msg.status
		m.localOnly = msg.localOnly
		m.localAnnotation = msg.localAnnotation
		return m, nil

	case syncConflictsMsg:
		if msg.err != nil {
			if errors.Is(msg.err, os.ErrNotExist) {
				m.setNotice("没有待处理的冲突", false)
				return m, m.syncStatusCmd()
			}
			m.setError(msg.err)
			return m, nil
		}
		m.syncConflicts = msg.index
		m.syncChoices = map[string]syncpkg.Choice{}
		m.syncConflictIdx = 0
		m.view = viewConflicts
		return m, nil

	case syncResultMsg:
		return m.handleSyncResult(msg)

	case sessionsAppliedMsg:
		if len(msg.sources) > 0 && m.sources != nil {
			for _, id := range msg.sources {
				if src := m.sources.Get(id); src != nil {
					if u := src.User(); u.LoggedIn {
						m.users[id] = u
					}
				}
			}
		}
		if len(msg.sources) > 0 {
			// 同步回来的登录态可能已经在平台侧失效：立刻校验一次，
			// 过期就走自动退出与冻结，不把「已登录」留在界面上。
			return m, m.loadUsersCmd()
		}
		return m, nil

	case coverMsg:
		m.coverLoadingID = ""
		if m.current != nil && msg.songID == m.current.ID && msg.err == nil {
			m.artwork = msg.path
			m.artworkSongID = msg.songID
		}
		m.publishNowPlaying()
		return m, nil

	case usersMsg:
		if msg.users != nil {
			m.users = msg.users
		}
		if len(msg.expired) > 0 {
			return m, m.handleExpiredSessions(msg.expired)
		}
		return m, nil

	case sessionsRefreshedMsg:
		// 续期是静默的：失败留给下一轮账号校验和定时重试，
		// 不在这里弹提示打断播放。
		return m, nil

	case playlistsMsg:
		if msg.err != nil {
			m.setError(msg.err)
			return m, nil
		}
		oldPlaylistID := m.currentPlaylistID()
		m.recordPlaylistListChanges(msg.items)
		m.playlists = msg.items
		if m.pendingPlaylistID == virtualHistoryPlaylistID {
			m.pendingPlaylistID = ""
			m.historySelected = true
			m.playlistIdx = len(m.playlists)
			if msg.warn != nil {
				m.setNotice(msg.warn.Error(), true)
			}
			return m, m.loadHistoryCmd(false)
		}
		if m.pendingPlaylistID != "" {
			for i, p := range m.playlists {
				if p.ID == m.pendingPlaylistID {
					m.historySelected = false
					m.playlistIdx = i
					m.songIdx = 0
					m.songs = nil
					break
				}
			}
			m.pendingPlaylistID = ""
		}
		if m.historySelected {
			m.playlistIdx = len(m.playlists)
			if msg.warn != nil {
				m.setNotice(msg.warn.Error(), true)
			}
			return m, m.loadHistoryCmd(true)
		}
		if m.playlistIdx >= len(m.playlists) {
			m.playlistIdx = max(0, len(m.playlists)-1)
		}
		if m.playlistIdx < 0 {
			m.playlistIdx = 0
		}
		if m.currentPlaylistID() != oldPlaylistID {
			m.clearSelection()
			m.closePlaylistManage()
		}
		if msg.warn != nil {
			m.setNotice(msg.warn.Error(), true)
		}
		if len(m.playlists) == 0 {
			// 删掉最后一个歌单后清掉残留曲目，别让右栏继续显示已删除歌单。
			m.playlistIdx = 0
			m.songIdx = 0
			m.songs = nil
			m.songsBusy = false
			m.clearSelection()
			m.closePlaylistManage()
			return m, nil
		}
		return m, m.loadSongsCmd(false)

	case songsMsg:
		if msg.syncGen != 0 && msg.syncGen != m.remoteSyncGen {
			return m, nil
		}
		m.songsBusy = false
		check := m.sessionCheckCmd(msg.err)
		if msg.err != nil {
			m.remoteSyncProgress = nil
			if len(msg.items) == 0 {
				m.setError(msg.err)
				return m, check
			}
			m.setNotice(msg.err.Error(), true)
		}
		// r 刷新远端歌单、d 移除歌曲都会改变曲目数。侧栏计数必须跟着这次
		// 加载结果走，否则会一直留着旧数字，直到下一次全量加载歌单。
		m.recordPlaylistTracks(msg.playlistID, msg.items)
		m.syncPlaylistCount(msg.playlistID, len(msg.items))
		if msg.playlistID != m.currentPlaylistID() {
			if m.remoteSyncProgress != nil && m.remoteSyncProgress.PlaylistID == msg.playlistID {
				m.remoteSyncProgress = nil
			}
			return m, check
		}
		m.songs = msg.items
		if m.songIdx >= len(m.songs) {
			m.songIdx = max(0, len(m.songs)-1)
		}
		m.pruneSelection()
		var nextSyncCmd tea.Cmd
		if msg.err == nil && msg.syncProgress != nil && msg.syncProgress.HasMore && msg.syncPlaylist.ID == msg.playlistID {
			pr := *msg.syncProgress
			m.remoteSyncProgress = &pr
			nextSyncCmd = m.loadRemoteSongsPageCmd(msg.syncPlaylist, pr.Page+1, msg.syncGen)
		} else {
			m.remoteSyncProgress = nil
		}
		if m.pendingPlayPlaylist {
			m.pendingPlayPlaylist = false
			if len(m.songs) == 0 {
				m.setNotice("这个歌单还是空的", false)
				return m, tea.Batch(check, nextSyncCmd)
			}
			return m, tea.Batch(check, nextSyncCmd, m.playPlaylistFromStart())
		}
		return m, tea.Batch(check, nextSyncCmd)

	case foldersMsg:
		if msg.source != m.folderSource {
			return m, nil
		}
		m.folderBusy = false
		if msg.err != nil {
			m.setError(msg.err)
			return m, m.sessionCheckCmd(msg.err)
		}
		m.folderItems = msg.items
		if m.folderIdx >= len(m.folderItems) {
			m.folderIdx = max(0, len(m.folderItems)-1)
		}
		if len(msg.items) == 0 {
			m.setNotice("没有可添加的歌单", false)
		}
		return m, nil

	case targetRemotesMsg:
		if m.picker == nil || m.picker.mode != targetPickerAddSong {
			return m, nil
		}
		if m.picker.commonSource() != string(msg.source) {
			return m, nil
		}
		m.picker.remoteBusy = false
		if msg.err != nil {
			m.picker.remoteErr = msg.err.Error()
			return m, nil
		}
		seen := map[string]bool{}
		for _, item := range m.picker.items {
			seen[item.ID] = true
			if item.RemoteID != "" {
				seen["remote:"+item.RemoteID] = true
			}
		}
		if hasNetEaseProgram(m.picker.songsForAdd()) {
			return m, nil
		}
		for _, p := range msg.items {
			if p.ReadOnly || app.IsNonWritableRemoteID(p.RemoteID) || seen[p.ID] || seen["remote:"+p.RemoteID] {
				continue
			}
			m.picker.items = append(m.picker.items, playlistTarget{
				ID:       p.ID,
				Title:    p.Title,
				Source:   string(p.Source),
				RemoteID: p.RemoteID,
				Kind:     "remote",
				Count:    p.Count,
				Cloud:    true,
			})
		}
		m.picker.normalize()
		return m, nil

	case playlistAddMsg:
		if msg.err != nil && msg.count == 0 {
			m.setError(fmt.Errorf("加入云端歌单失败（%s · %s）：%w", m.sourceName(source.ID(msg.target.Source)), msg.target.Title, msg.err))
			return m, nil
		}
		if msg.count > 0 {
			m.appendPlaylistEvent("cloud_tracks_added", store.Playlist{ID: msg.target.ID, Title: msg.target.Title, Count: msg.count})
		}
		suffix := ""
		if msg.count > 1 {
			suffix = fmt.Sprintf("（%d 首）", msg.count)
		}
		imported := false
		for _, p := range m.playlists {
			if p.ID != msg.target.ID {
				continue
			}
			imported = true
			if m.currentPlaylistID() == p.ID {
				m.songsBusy = true
				if msg.err != nil {
					m.setNotice(fmt.Sprintf("云端歌单已加入 %d 首，后续失败：%v", msg.count, msg.err), true)
				} else {
					m.setNotice("已加入云端歌单："+msg.target.Title+suffix, false)
				}
				return m, m.loadSongsCmdFor(p, true)
			}
			break
		}
		if msg.err != nil {
			m.setNotice(fmt.Sprintf("云端歌单已加入 %d 首，后续失败：%v", msg.count, msg.err), true)
			return m, nil
		}
		if imported {
			m.setNotice("已加入云端歌单："+msg.target.Title+suffix, false)
		} else {
			m.setNotice("已加入云端歌单：「"+msg.target.Title+"」"+suffix+"（按 f 可导入曲库）", false)
		}
		return m, nil

	case searchMsg:
		if msg.keyword != m.searchKeyword || msg.page != m.searchPage || msg.source != m.searchSource ||
			source.ParseSearchKind(string(msg.kind)) != m.activeSearchKind() {
			return m, nil
		}
		m.searchBusy = false
		if msg.err != nil {
			m.setError(msg.err)
			return m, nil
		}
		if source.ParseSearchKind(string(msg.kind)) != source.SearchTracks {
			m.searchResults = nil
			m.searchTypedEntries = msg.typedEntries
			m.searchTypedHasMore = msg.hasMore
			m.searchPages = 0
			m.searchIdx = 0
			if msg.warn != nil {
				m.setNotice(msg.warn.Error(), true)
			} else if len(msg.typedEntries) == 0 {
				m.setNotice("没有搜到结果", false)
			}
			return m, nil
		}
		m.searchTypedEntries = nil
		m.searchTypedHasMore = false
		m.searchResults = msg.candidates
		m.searchPages = msg.pages
		m.searchIdx = 0
		if msg.warn != nil {
			m.setNotice(msg.warn.Error(), true)
		} else if len(msg.candidates) == 0 {
			m.setNotice("没有搜到结果", false)
		}
		return m, nil

	case downloadsMsg:
		m.downloadsBusy = false
		if msg.err != nil {
			m.setError(msg.err)
			return m, nil
		}
		m.downloadItems = msg.items
		if m.downloadIdx >= len(m.downloadItems) {
			m.downloadIdx = max(0, len(m.downloadItems)-1)
		}
		if m.downloadIdx < 0 {
			m.downloadIdx = 0
		}
		return m, nil

	case streamMsg:
		return m.handleStream(msg)

	case playingTrackDetailsMsg:
		if m.current != nil && m.current.ID == msg.songID {
			m.fillPlayerTrackDetails(*m.current, msg.details)
		}
		return m, nil

	case prefetchMsg:
		if msg.err == nil && msg.songID != "" && msg.songID == m.nextQueueSongID() {
			s := msg.stream
			m.prefetch.Set(msg.songID, s)
			// 把预解析补出的 CID / 封面 / 时长写回队列条目，切歌后歌词才能走平台字幕。
			if msg.song.ID != "" {
				for i := range m.queue {
					if store.NormalizeSong(m.queue[i]).ID == msg.songID {
						m.queue[i] = msg.song
						break
					}
				}
				// 分 P 回退时 ID 可能变化，缓存键跟着改，否则 takePrefetch 会错过。
				m.prefetch.Set(store.NormalizeSong(msg.song).ID, s)
			}
		}
		return m, nil

	case lyricMsg:
		// 绑定切换/切歌后，慢请求的旧结果不能覆盖新绑定。
		if msg.gen != 0 && msg.gen != m.lyricGen {
			return m, nil
		}
		if m.current == nil || msg.songID != m.current.ID {
			return m, nil
		}
		m.lyricBase = msg.lines
		m.lyricOffsetMS = msg.offsetMS
		m.lyricOffsetKey = msg.offsetKey
		if m.lyricOffsetKey == "" {
			m.lyricOffsetKey = store.BindingAuto
		}
		m.lyricLines = lyrics.Clone(msg.lines, msg.offsetMS)
		m.lyricSelection = nil
		m.lyricSource = msg.source
		m.lyricBound = msg.bound
		m.lyricDegraded = msg.degraded
		m.lyricWarning = msg.warning
		m.lyricLoaded = true
		m.lyricIdx = lyrics.ActiveIndex(m.lyricLines, int(m.position/time.Millisecond))
		m.followLyricLine()
		if msg.err != nil && len(msg.lines) == 0 {
			m.setNotice("歌词获取失败："+msg.err.Error(), true)
		} else if msg.degraded && msg.warning != "" {
			m.setWarn(msg.warning)
		} else if msg.warning != "" && !m.lyricConfigWarned {
			m.lyricConfigWarned = true
			m.setWarn(msg.warning)
		}
		return m, nil

	case queueRestoredMsg:
		// The initial database read runs asynchronously. Live commands may have
		// already installed a newer queue or started resolving a track.
		if m.queueVersion != 0 || m.playRequest != 0 {
			return m, nil
		}
		if len(msg.songs) > 0 {
			idx := msg.index
			if idx < 0 || idx >= len(msg.songs) {
				idx = 0
			}
			song := msg.songs[idx]
			duration := time.Duration(song.Duration) * time.Second
			clip := sanitizeClip(m.loadClip(song.ID), duration)
			position := clampClipStart(msg.position, clip, duration)
			if duration > 0 && position > duration {
				position = duration
			}
			m.withQueueChange("replace", func(c *player.Controller) {
				c.RestoreSession(msg.songs, idx, &song, position)
			})
			m.queueCursor = m.queueIdx
			m.syncSongComp(song.ID)
			m.setActiveClip(song.ID, clip)
			m.clearLyrics()
			m.activitySessionRestore(song, m.position)
			if m.position > 0 {
				m.setNotice(fmt.Sprintf("已恢复上次进度 %s · space 继续", formatDuration(m.position)), false)
			} else {
				m.setNotice("已恢复上次队列 · space 开始播放", false)
			}
			if likeCmd := m.refreshLikeStatusCmd(song); likeCmd != nil {
				return m, tea.Batch(m.lyricsCmd(song), likeCmd)
			}
			return m, m.lyricsCmd(song)
		}
		return m, nil

	case qrMsg:
		if m.qrCache == nil {
			m.qrCache = map[source.ID]*qrCacheEntry{}
		}
		if msg.err != nil {
			if entry := m.qrCache[msg.source]; entry != nil {
				entry.fetching = false
				entry.status = "获取二维码失败"
			}
			if msg.source == m.loginSource {
				m.qrStatus = "获取二维码失败"
				m.setError(msg.err)
			}
			return m, nil
		}
		ascii, compact, path := buildQRArt(msg.qr.URL, msg.source)
		entry := &qrCacheEntry{
			qr:           msg.qr,
			ascii:        ascii,
			asciiCompact: compact,
			path:         path,
			status:       "用 " + m.loginAppName(msg.source) + " 扫码登录",
			expiresAt:    time.Now().Add(qrCacheTTL),
		}
		m.qrCache[msg.source] = entry
		if msg.source != m.loginSource {
			return m, nil // 用户已经切走，缓存起来等切回来
		}
		m.applyQREntry(msg.source, entry)
		return m, pollLoginCmd(m.sources.Get(msg.source), msg.qr.Key)

	case qrPollMsg:
		if msg.source != m.qrSource {
			return m, nil // 用户已经切到别的音源，旧轮询不再续
		}
		src := m.sources.Get(msg.source)
		entry := m.qrCache[msg.source]
		if msg.err != nil {
			m.qrStatus = "轮询失败：" + msg.err.Error()
			if entry != nil {
				entry.status = m.qrStatus
			}
			return m, pollLoginTick(src, m.qrKey())
		}
		m.qrStatus = msg.status.Message
		if entry != nil {
			entry.status = msg.status.Message
		}
		if msg.status.LoggedIn {
			m.qrStatus = "登录成功"
			label := "登录成功"
			if src != nil {
				label = src.Name() + " 登录成功"
				_ = m.service().SaveAccount(src.ID(), src.Session())
			}
			m.setNotice(label, false)
			m.view = viewLibrary
			// 登录成功后清掉这个源的二维码缓存。
			delete(m.qrCache, msg.source)
			m.qr = nil
			m.qrSource = ""
			m.qrASCII = ""
			m.qrASCIICompact = ""
			m.qrPath = ""
			m.qrStatus = ""
			m.clearLikedCache()
			cmds := []tea.Cmd{m.loadUsersCmd(), m.loadPlaylistsCmd(), m.daemonReloadAuthCmd()}
			if m.current != nil {
				if likeCmd := m.refreshLikeStatusCmd(*m.current); likeCmd != nil {
					cmds = append(cmds, likeCmd)
				}
			}
			return m, tea.Batch(cmds...)
		}
		if msg.status.Expired {
			if entry != nil {
				entry.status = "二维码已失效"
				entry.fetching = false
				entry.expiresAt = time.Time{}
			}
			m.qr = nil
			m.qrASCII = ""
			m.qrASCIICompact = ""
			m.qrPath = ""
			m.qrStatus = "二维码已失效，正在重新获取…"
			if entry != nil {
				entry.fetching = true
				entry.status = m.qrStatus
			}
			return m, m.startLoginCmd(msg.source)
		}
		return m, pollLoginTick(src, m.qrKey())
	}
	return m, nil
}
