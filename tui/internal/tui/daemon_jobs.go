package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	corecontrol "github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	syncpkg "github.com/sheyiyuan/zero-beat/core/sync"
)

const (
	daemonSyncFastWaitTimeout = 800 * time.Millisecond
	daemonSyncPollInterval    = 15 * time.Millisecond
)

// ---- Daemon Download / Sync TUI 消息与命令桥接 ----

type daemonDownloadTasksMsg struct {
	tasks []daemonDownloadTask
	err   error
}

type daemonDownloadStartMsg struct {
	mode       string // "single", "playlist", "batch"
	verb       string
	title      string
	songID     string
	result     daemonDownloadStartResult
	preSkipped int
	err        error
}

type daemonDownloadActionMsg struct {
	action     string
	songID     string
	notice     string
	reloadList bool
	err        error
}

type daemonSyncActionMsg struct {
	kind   string
	work   daemonSyncWork
	status *daemonSyncStatus
	err    error
}

func (m *Model) daemonFetchDownloadTasksCmd() tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		tasks, err := client.DownloadTasks(ctx)
		return daemonDownloadTasksMsg{tasks: tasks, err: err}
	}
}

func (m *Model) daemonLoadDownloadsCmd() tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		list, err := client.DownloadList(ctx)
		if err != nil {
			return downloadsMsg{err: err}
		}
		tasks, taskErr := client.DownloadTasks(ctx)
		items := make([]downloadItem, 0, len(list.Items))
		for _, rec := range list.Items {
			items = append(items, rec.toDownloadItem())
		}
		dlIDs := make(map[string]bool, len(list.DownloadedSongIDs))
		for _, id := range list.DownloadedSongIDs {
			if id != "" {
				dlIDs[id] = true
			}
		}
		return downloadsMsg{
			items:         items,
			downloadedIDs: dlIDs,
			tasks:         tasks,
			hasTasks:      taskErr == nil,
		}
	}
}

func (m *Model) daemonStartDownloadCmd(playlistID string, songs []store.Song, quality source.Quality, force bool, mode, verb, title string, preSkipped int) tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	songID := ""
	if len(songs) == 1 {
		songID = store.NormalizeSong(songs[0]).ID
	}
	songsCopy := append([]store.Song(nil), songs...)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		res, err := client.DownloadStart(ctx, playlistID, songsCopy, nil, quality, force)
		return daemonDownloadStartMsg{
			mode:       mode,
			verb:       verb,
			title:      title,
			songID:     songID,
			result:     res,
			preSkipped: preSkipped,
			err:        err,
		}
	}
}

func (m *Model) daemonDownloadActionCmd(action string, taskID int, songID, notice string, stopFirst, reloadList bool) tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		if stopFirst {
			_ = client.Call(ctx, "player.stop", nil, nil)
		}
		err := client.DownloadAction(ctx, action, taskID, songID)
		return daemonDownloadActionMsg{
			action:     action,
			songID:     songID,
			notice:     notice,
			reloadList: reloadList,
			err:        err,
		}
	}
}

func (m *Model) daemonCancelAndClearDownloadsCmd(notice string) tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		err := client.DownloadAction(ctx, "cancel_all", 0, "")
		if err == nil {
			err = client.DownloadAction(ctx, "clear_finished", 0, "")
		}
		return daemonDownloadActionMsg{
			action:     "clear_finished",
			notice:     notice,
			reloadList: true,
			err:        err,
		}
	}
}

func (m *Model) hasDaemonDownloadTask(songID string) bool {
	for _, t := range m.daemonDownloadTasks {
		if t.SongID == songID && (t.State == "queued" || t.State == "running") {
			return true
		}
	}
	return false
}

func (m *Model) hasActiveDaemonDownloads() bool {
	for _, t := range m.daemonDownloadTasks {
		if t.State == "queued" || t.State == "running" {
			return true
		}
	}
	return false
}

func (m *Model) daemonSyncStatusCmd() tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		st, err := client.SyncStatus(ctx)
		if err != nil {
			return syncStatusMsg{fromDaemon: true, err: err}
		}
		return syncStatusMsg{
			status:          st.toCoreStatus(),
			localOnly:       st.LocalOnlyPlaylists,
			localAnnotation: st.LocalOnlyAnnotations,
			archiveDir:      st.ArchiveDir,
			busy:            st.Busy,
			latestWork:      st.LatestWork,
			fromDaemon:      true,
		}
	}
}

func waitDaemonSyncWorkSettled(ctx context.Context, client *DaemonClient, taskID string) *daemonSyncStatus {
	deadline := time.Now().Add(daemonSyncFastWaitTimeout)
	for {
		st, err := client.SyncStatus(ctx)
		if err != nil {
			return nil
		}
		if !st.Busy && (st.LatestWork == nil || st.LatestWork.TaskID != taskID || st.LatestWork.State != "running") {
			return &st
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return &st
		}
		select {
		case <-ctx.Done():
			return &st
		case <-time.After(daemonSyncPollInterval):
		}
	}
}

func (m *Model) daemonSyncActionCmd(kind string, in daemonSyncActionInput, waitFast bool) tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		work, err := client.SyncAction(ctx, in)
		if err != nil {
			return daemonSyncActionMsg{kind: kind, err: err}
		}
		var st *daemonSyncStatus
		if waitFast {
			st = waitDaemonSyncWorkSettled(ctx, client, work.TaskID)
		}
		return daemonSyncActionMsg{kind: kind, work: work, status: st}
	}
}

func (m *Model) daemonResolveConflictsCmd(txid string, entities []syncpkg.ConflictEntity, choices map[string]syncpkg.Choice) tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	entitiesCopy := append([]syncpkg.ConflictEntity(nil), entities...)
	choicesCopy := make(map[string]syncpkg.Choice, len(choices))
	for k, v := range choices {
		choicesCopy[k] = v
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		for _, entity := range entitiesCopy {
			choice, ok := choicesCopy[entity.Entity]
			if !ok {
				continue
			}
			work, err := client.SyncAction(ctx, daemonSyncActionInput{
				Action: "choice",
				TxID:   txid,
				Entity: entity.Entity,
				Choice: string(choice),
			})
			if err != nil {
				return daemonSyncActionMsg{kind: "resolve", err: err}
			}
			st := waitDaemonSyncWorkSettled(ctx, client, work.TaskID)
			if st != nil && st.LatestWork != nil && st.LatestWork.TaskID == work.TaskID && st.LatestWork.State == "failed" {
				msg := st.LastError
				if msg == "" {
					msg = st.LatestWork.Message
				}
				if msg == "" {
					msg = "保存冲突选择失败"
				}
				return daemonSyncActionMsg{kind: "resolve", err: errors.New(msg)}
			}
		}
		work, err := client.SyncAction(ctx, daemonSyncActionInput{
			Action: "resolve",
			TxID:   txid,
		})
		return daemonSyncActionMsg{kind: "resolve", work: work, err: err}
	}
}

func (m *Model) handleDaemonJobsMsg(msg tea.Msg) (tea.Cmd, bool) {
	switch v := msg.(type) {
	case daemonDownloadTasksMsg:
		if v.err == nil {
			m.daemonDownloadTasks = v.tasks
			m.clampDownloadIdx()
		}
		return nil, true

	case daemonDownloadStartMsg:
		if v.err != nil {
			m.setError(v.err)
			return m.daemonFetchDownloadTasksCmd(), true
		}
		added := len(v.result.Succeeded)
		skipped := len(v.result.Skipped) + v.preSkipped
		switch v.mode {
		case "single":
			if added > 0 {
				m.setNotice(v.verb+v.title, false)
			} else if m.hasDaemonDownloadTask(v.songID) {
				m.setNotice("已在下载队列："+v.title, false)
			} else if m.downloadedSet[v.songID] {
				m.setNotice("已下载，跳过："+v.title, false)
			} else {
				m.setNotice("已下载或在下载队列，跳过："+v.title, false)
			}
		case "playlist":
			if added == 0 {
				m.setNotice("没有可新增的下载任务（均已下载、已在队列或为本地曲目）", false)
			} else if skipped > 0 {
				m.setNotice(fmt.Sprintf("已加入歌单下载：%d 首（跳过 %d 首）", added, skipped), false)
			} else {
				m.setNotice(fmt.Sprintf("已加入歌单下载：%d 首", added), false)
			}
		default:
			if added == 0 {
				m.setNotice("没有可新增的下载任务（均已下载、已在队列或为本地曲目）", false)
			} else if skipped > 0 {
				m.setNotice(fmt.Sprintf("已加入下载：%d 首（跳过 %d 首）", added, skipped), false)
			} else {
				m.setNotice(fmt.Sprintf("已加入下载：%d 首", added), false)
			}
		}
		return m.daemonFetchDownloadTasksCmd(), true

	case daemonDownloadActionMsg:
		if v.err != nil {
			var rpcErr *corecontrol.RPCError
			if v.action == "cancel" && errors.As(v.err, &rpcErr) && rpcErr.Code == -32004 {
				m.setNotice("选中的歌没有进行中的下载", false)
			} else {
				m.setError(v.err)
			}
		} else if v.notice != "" {
			m.setNotice(v.notice, false)
		}
		if v.reloadList || m.view == viewDownloads {
			m.downloadsBusy = true
			return m.loadDownloadsCmd(), true
		}
		return m.daemonFetchDownloadTasksCmd(), true

	case daemonSyncActionMsg:
		return m.handleDaemonSyncActionMsg(v), true
	}
	return nil, false
}

func (m *Model) handleDaemonSyncActionMsg(msg daemonSyncActionMsg) tea.Cmd {
	if msg.err != nil {
		m.syncBusy = false
		m.setError(msg.err)
		return m.syncStatusCmd()
	}
	if msg.status != nil {
		m.applyDaemonSyncStatus(*msg.status)
		if msg.status.LatestWork != nil && msg.status.LatestWork.TaskID == msg.work.TaskID && msg.status.LatestWork.State == "failed" {
			errText := strings.TrimSpace(msg.status.LastError)
			if errText == "" {
				errText = strings.TrimSpace(msg.status.LatestWork.Message)
			}
			if errText == "" {
				errText = "同步操作失败"
			}
			m.setNotice(errText, true)
			return nil
		}
		switch msg.kind {
		case "configure":
			m.setNotice("仓库配置已保存；换了仓库请重新初始化/加入", false)
		case "mode":
			m.setNotice("连接方式已切换；密钥与登录态保持不变", false)
		case "token":
			m.setNotice("HTTPS 令牌已更新", false)
		case "forget":
			m.setNotice("已删除本机同步密钥", false)
		case "auto":
			m.setNotice("自动同步开关已更新", false)
		case "accounts":
			m.focusSyncAction(syncActAccounts)
			if m.syncStatus.SyncAccounts {
				m.setNotice("已开启登录态同步；无可用密钥时请输入口令并初始化 / 加入", false)
			} else {
				m.setNotice("已关闭登录态同步；歌单等数据继续同步", false)
			}
		}
		return nil
	}
	m.daemonSyncPendingTaskID = msg.work.TaskID
	m.daemonSyncPendingKind = msg.kind
	m.syncBusy = true
	return m.syncStatusCmd()
}

func (m *Model) applyDaemonSyncStatus(st daemonSyncStatus) {
	m.syncStatus = st.toCoreStatus()
	m.localOnly = st.LocalOnlyPlaylists
	m.localAnnotation = st.LocalOnlyAnnotations
	m.daemonSyncArchiveDir = st.ArchiveDir
	m.syncBusy = st.Busy
}

func (m *Model) applySyncStatusMsg(msg syncStatusMsg) tea.Cmd {
	if msg.err != nil {
		if m.view == viewSync {
			m.setError(msg.err)
		}
		return nil
	}
	m.syncStatus = msg.status
	m.localOnly = msg.localOnly
	m.localAnnotation = msg.localAnnotation
	if !msg.fromDaemon {
		return nil
	}
	m.daemonSyncArchiveDir = msg.archiveDir
	m.syncBusy = msg.busy
	if m.daemonSyncPendingTaskID == "" {
		return nil
	}
	finished := !msg.busy
	var workState, workMessage string
	if msg.latestWork != nil && msg.latestWork.TaskID == m.daemonSyncPendingTaskID {
		workState = msg.latestWork.State
		workMessage = msg.latestWork.Message
		finished = workState != "running"
	}
	if !finished {
		return nil
	}
	kind := m.daemonSyncPendingKind
	m.daemonSyncPendingTaskID = ""
	m.daemonSyncPendingKind = ""

	var cmds []tea.Cmd
	if workState == "failed" {
		if msg.status.ConflictTx != "" {
			m.setWarn("有冲突待处理，打开同步页选择")
		} else {
			errText := strings.TrimSpace(msg.status.LastError)
			if errText == "" {
				errText = strings.TrimSpace(workMessage)
			}
			if errText == "" {
				errText = "同步操作未完成"
			}
			m.setNotice(errText, true)
		}
		return nil
	}
	switch kind {
	case "init":
		m.syncAck = true
		m.setNotice("同步仓库已初始化并同步", false)
		m.reloadKeymap()
		cmds = append(cmds, m.loadLocalPlaylistsCmd())
	case "resolve":
		m.view = viewSync
		m.syncConflicts = syncpkg.ConflictIndex{}
		m.syncChoices = map[string]syncpkg.Choice{}
		m.setNotice("冲突已解决并推送", false)
		m.reloadKeymap()
		cmds = append(cmds, m.loadLocalPlaylistsCmd())
	case "discard":
		m.view = viewSync
		m.syncConflicts = syncpkg.ConflictIndex{}
		m.syncChoices = map[string]syncpkg.Choice{}
		m.setNotice("已放弃本轮冲突，正在重新拉取", false)
		cmds = append(cmds, m.daemonSyncActionCmd("now", daemonSyncActionInput{Action: "now"}, false))
	case "test":
		m.setNotice("连接成功", false)
	case "rotate":
		m.setNotice("口令已更换；其他设备需要重新输入", false)
		cmds = append(cmds, m.loadLocalPlaylistsCmd())
	case "now":
		if msg.status.Conflicts > 0 || msg.status.ConflictTx != "" {
			m.setWarn(fmt.Sprintf("同步有 %d 个冲突待处理", msg.status.Conflicts))
		} else {
			m.reloadKeymap()
			cmds = append(cmds, m.loadLocalPlaylistsCmd())
		}
	}
	for _, warning := range msg.status.Warnings {
		m.setWarn(warning)
		break
	}
	return tea.Batch(cmds...)
}
