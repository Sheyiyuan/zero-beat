package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/download"
	"github.com/sheyiyuan/zero-beat/core/downloader"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

// downloadItem 是下载管理页的一行；missing 表示索引里有记录但文件已失效。
type downloadItem struct {
	entry   store.DownloadEntry
	missing bool
}

// failedDownloadItem 是下载管理页失败区的一条可重试任务（统一 daemon 与本地模式）。
type failedDownloadItem struct {
	TaskID int
	Song   store.Song
	Title  string
	Job    downloader.Job
	Err    string
}

type downloadDisplayRowKind int

const (
	downloadRowHeader downloadDisplayRowKind = iota
	downloadRowFailed
	downloadRowItem
)

type downloadDisplayRow struct {
	kind       downloadDisplayRowKind
	selectIdx  int // -1 表示分组标题，0..N-1 表示可选行
	failedIdx  int
	itemIdx    int
	headerText string
	isError    bool
}

func (m *Model) openDownloads() tea.Cmd {
	m.downloadIdx = 0
	m.resetMarquee()
	return m.switchView(viewDownloads)
}

func (m *Model) loadDownloadsCmd() tea.Cmd {
	if m.isDaemonClient() {
		return m.daemonLoadDownloadsCmd()
	}
	svc := m.service()
	return func() tea.Msg {
		entries, err := svc.Downloads()
		if err != nil {
			return downloadsMsg{err: err}
		}
		items := make([]downloadItem, 0, len(entries))
		dlIDs := make(map[string]bool, len(entries))
		for _, entry := range entries {
			missing := true
			if info, serr := os.Stat(entry.Download.Path); serr == nil && !info.IsDir() && info.Size() > 0 {
				missing = false
				if entry.Download.SongID != "" {
					dlIDs[entry.Download.SongID] = true
				}
			}
			items = append(items, downloadItem{entry: entry, missing: missing})
		}
		return downloadsMsg{items: items, downloadedIDs: dlIDs}
	}
}

func (m *Model) failedDownloadTasks() []failedDownloadItem {
	if m.isDaemonClient() {
		out := make([]failedDownloadItem, 0)
		for _, t := range m.daemonDownloadTasks {
			state, ok := parseDaemonDownloadState(t.State)
			if !ok || state != downloader.Failed {
				continue
			}
			song := store.Song{ID: t.SongID, Title: t.Title}
			if t.Song != nil {
				song = mergeDaemonSongFields(song, t.Song)
			} else {
				song = store.NormalizeSong(song)
			}
			title := strings.TrimSpace(t.Title)
			if title == "" {
				title = strings.TrimSpace(song.DisplayTitle())
			}
			if title == "" {
				title = t.SongID
			}
			errText := strings.TrimSpace(t.Error)
			if errText == "" {
				errText = "下载失败"
			}
			out = append(out, failedDownloadItem{
				TaskID: t.ID,
				Song:   song,
				Title:  title,
				Job: downloader.Job{
					Quality: int(parseDaemonQuality(t.Quality)),
					Force:   t.Force,
				},
				Err: errText,
			})
		}
		return out
	}
	if m.downloads == nil {
		return nil
	}
	tasks := m.downloads.Tasks()
	out := make([]failedDownloadItem, 0)
	for _, t := range tasks {
		if t.State != downloader.Failed {
			continue
		}
		title := strings.TrimSpace(t.Title)
		if title == "" {
			title = strings.TrimSpace(t.Song.DisplayTitle())
		}
		if title == "" {
			title = t.Song.ID
		}
		errText := "下载失败"
		if t.Err != nil && strings.TrimSpace(t.Err.Error()) != "" {
			errText = strings.TrimSpace(t.Err.Error())
		}
		out = append(out, failedDownloadItem{
			TaskID: t.ID,
			Song:   t.Song,
			Title:  title,
			Job:    t.Job,
			Err:    errText,
		})
	}
	return out
}

func (m *Model) downloadsDisplayRows(failed []failedDownloadItem) []downloadDisplayRow {
	rows := make([]downloadDisplayRow, 0, len(failed)+len(m.downloadItems)+2)
	if len(failed) > 0 {
		rows = append(rows, downloadDisplayRow{
			kind:      downloadRowHeader,
			selectIdx: -1,
			headerText: fmt.Sprintf(" 失败任务 · %d 个 · enter/%s 重试 · R 全部重试 · x 清除",
				len(failed), m.firstKey(keymap.DownloadSelected)),
			isError: true,
		})
		for i := range failed {
			rows = append(rows, downloadDisplayRow{
				kind:      downloadRowFailed,
				selectIdx: i,
				failedIdx: i,
			})
		}
		if len(m.downloadItems) > 0 {
			rows = append(rows, downloadDisplayRow{
				kind:       downloadRowHeader,
				selectIdx:  -1,
				headerText: fmt.Sprintf(" 已下载 · %d 首", len(m.downloadItems)),
			})
		}
	}
	base := len(failed)
	for i := range m.downloadItems {
		rows = append(rows, downloadDisplayRow{
			kind:      downloadRowItem,
			selectIdx: base + i,
			itemIdx:   i,
		})
	}
	return rows
}

func (m *Model) downloadsVisibleRows(failed []failedDownloadItem, listH int) []downloadDisplayRow {
	if listH <= 0 {
		return nil
	}
	rows := m.downloadsDisplayRows(failed)
	if len(rows) == 0 {
		return nil
	}
	totalSelectable := len(failed) + len(m.downloadItems)
	cursor := clampInt(m.downloadIdx, 0, max(0, totalSelectable-1))
	cursorRow := 0
	for i, r := range rows {
		if r.selectIdx == cursor {
			cursorRow = i
			break
		}
	}
	start, end := m.windowRangeKeep(scrollDownloads, len(rows), cursorRow, listH)
	if cursor == 0 && start == 1 && rows[0].kind == downloadRowHeader {
		start = 0
		m.listScroll[scrollDownloads] = 0
		end = min(len(rows), start+listH)
	}
	return rows[start:end]
}

func (m *Model) downloadsSelectableCount() int {
	return len(m.failedDownloadTasks()) + len(m.downloadItems)
}

func (m *Model) clampDownloadIdx() {
	total := m.downloadsSelectableCount()
	if m.downloadIdx >= total {
		m.downloadIdx = max(0, total-1)
	}
	if m.downloadIdx < 0 {
		m.downloadIdx = 0
	}
}

func (m *Model) failedDownloadAt(idx int) (failedDownloadItem, bool) {
	failed := m.failedDownloadTasks()
	if idx < 0 || idx >= len(failed) {
		return failedDownloadItem{}, false
	}
	return failed[idx], true
}

func (m *Model) selectedFailedDownload() (failedDownloadItem, bool) {
	return m.failedDownloadAt(m.downloadIdx)
}

func (m *Model) downloadItemAt(idx int) (downloadItem, int, bool) {
	dlIdx := idx - len(m.failedDownloadTasks())
	if dlIdx < 0 || dlIdx >= len(m.downloadItems) {
		return downloadItem{}, -1, false
	}
	return m.downloadItems[dlIdx], dlIdx, true
}

func (m *Model) selectedDownload() (downloadItem, bool) {
	item, _, ok := m.downloadItemAt(m.downloadIdx)
	return item, ok
}

func (m *Model) handleDownloadsKey(key tea.Key) (tea.Model, tea.Cmd) {
	switch {
	case m.match(keymap.Up, key):
		if m.downloadIdx > 0 {
			m.downloadIdx--
		}
		return m, nil
	case m.match(keymap.Down, key):
		if m.downloadIdx < m.downloadsSelectableCount()-1 {
			m.downloadIdx++
		}
		return m, nil
	case key.Code == tea.KeyEnter || m.match(keymap.PlaySelected, key):
		return m, m.activateDownloadRow(m.downloadIdx)
	case isKey(key, "R"):
		return m, m.retryAllFailedDownloads()
	case m.match(keymap.Enqueue, key):
		if item, ok := m.selectedDownload(); ok && item.entry.Song.ID != "" {
			return m, m.enqueueSong(item.entry.Song)
		}
		return m, nil
	case m.match(keymap.PlayNext, key):
		if item, ok := m.selectedDownload(); ok && item.entry.Song.ID != "" {
			return m, m.insertNext(item.entry.Song)
		}
		return m, nil
	case m.match(keymap.AddPlaylist, key):
		if item, ok := m.selectedDownload(); ok && item.entry.Song.ID != "" {
			return m, m.openAddSongPicker(item.entry.Song)
		}
		return m, nil
	case m.match(keymap.Remove, key):
		if _, ok := m.selectedFailedDownload(); ok {
			return m, m.dismissSelectedFailedDownload()
		}
		item, ok := m.selectedDownload()
		if !ok {
			return m, nil
		}
		m.pendingDownloadID = item.entry.Download.SongID
		m.prompt = promptRemoveDownload
		return m, nil
	case m.match(keymap.Delete, key):
		item, ok := m.selectedDownload()
		if !ok {
			return m, nil
		}
		m.pendingDownloadID = item.entry.Download.SongID
		m.prompt = promptDeleteDownload
		return m, nil
	case m.match(keymap.Refresh, key):
		m.downloadsBusy = true
		return m, m.loadDownloadsCmd()
	case isKey(key, "x"):
		if _, ok := m.selectedFailedDownload(); ok {
			return m, m.dismissSelectedFailedDownload()
		}
		return m, m.cancelSelectedDownload()
	case isKey(key, "X"):
		return m, m.clearOrCancelAllDownloads()
	case m.match(keymap.LoginImage, key):
		item, ok := m.selectedDownload()
		if !ok {
			return m, nil
		}
		if err := openLocalFile(filepath.Dir(item.entry.Download.Path)); err != nil {
			m.setError(err)
		}
		return m, nil
	}
	return m.handleCommonPlaybackKey(key)
}

func (m *Model) activateDownloadRow(unifiedIdx int) tea.Cmd {
	if f, ok := m.failedDownloadAt(unifiedIdx); ok {
		return m.retryFailedDownload(f)
	}
	if _, dlIdx, ok := m.downloadItemAt(unifiedIdx); ok {
		return m.playDownloadIndex(dlIdx)
	}
	return nil
}

func (m *Model) retrySelectedFailedDownload() tea.Cmd {
	f, ok := m.selectedFailedDownload()
	if !ok {
		return nil
	}
	return m.retryFailedDownload(f)
}

func (m *Model) retryFailedDownload(f failedDownloadItem) tea.Cmd {
	if m.isDaemonClient() {
		return m.daemonDownloadActionCmd("retry", f.TaskID, f.Song.ID, "正在重试下载："+f.Title, false, true)
	}
	mgr := m.downloadManager()
	mgr.Remove(f.TaskID)
	m.clampDownloadIdx()
	return m.enqueueDownloadJob(f.Song, "重试下载：", f.Job)
}

func (m *Model) retryAllFailedDownloads() tea.Cmd {
	failed := m.failedDownloadTasks()
	if len(failed) == 0 {
		m.setNotice("没有失败的下载任务", false)
		return nil
	}
	if m.isDaemonClient() {
		return m.daemonDownloadActionCmd("retry_all", 0, "", fmt.Sprintf("正在重试 %d 个失败任务", len(failed)), false, true)
	}
	mgr := m.downloadManager()
	retried := 0
	for _, f := range failed {
		mgr.Remove(f.TaskID)
		song := store.NormalizeSong(f.Song)
		if song.Source == "local" || song.ExternalID() == "" {
			continue
		}
		if _, ok := mgr.Add(song, f.Title, f.Job); ok {
			retried++
		}
	}
	m.clampDownloadIdx()
	if retried == 0 {
		m.setNotice("没有可重试的失败任务", false)
		return nil
	}
	mgr.Start()
	m.setNotice(fmt.Sprintf("已重新加入 %d 个失败任务", retried), false)
	return waitDownloadEventCmd(mgr)
}

func (m *Model) dismissSelectedFailedDownload() tea.Cmd {
	f, ok := m.selectedFailedDownload()
	if !ok {
		return nil
	}
	if m.isDaemonClient() {
		return m.daemonDownloadActionCmd("remove_task", f.TaskID, f.Song.ID, "已清除失败任务："+f.Title, false, true)
	}
	if m.downloads != nil {
		m.downloads.Remove(f.TaskID)
	}
	m.clampDownloadIdx()
	m.setNotice("已清除失败任务："+f.Title, false)
	return nil
}

func (m *Model) clearOrCancelAllDownloads() tea.Cmd {
	hasFailed := len(m.failedDownloadTasks()) > 0
	if m.isDaemonClient() {
		hasActive := m.hasActiveDaemonDownloads()
		switch {
		case hasActive && hasFailed:
			return m.daemonCancelAndClearDownloadsCmd("已取消全部下载并清除失败任务")
		case hasActive:
			return m.daemonDownloadActionCmd("cancel_all", 0, "", "已取消全部下载", false, true)
		case hasFailed:
			return m.daemonDownloadActionCmd("clear_finished", 0, "", "已清除全部失败任务", false, true)
		default:
			m.setNotice("没有进行中或失败的下载", false)
			return nil
		}
	}
	hasActive := false
	if m.downloads != nil {
		for _, t := range m.downloads.Tasks() {
			if t.State == downloader.Queued || t.State == downloader.Running {
				hasActive = true
				break
			}
		}
	}
	if !hasActive && !hasFailed {
		m.setNotice("没有进行中或失败的下载", false)
		return nil
	}
	if hasActive {
		m.downloads.CancelAll()
	}
	if hasFailed {
		m.downloads.ClearFinished()
	}
	m.clampDownloadIdx()
	switch {
	case hasActive && hasFailed:
		m.setNotice("已取消全部下载并清除失败任务", false)
	case hasActive:
		m.setNotice("已取消全部下载", false)
	default:
		m.setNotice("已清除全部失败任务", false)
	}
	return nil
}

func (m *Model) playDownloadIndex(idx int) tea.Cmd {
	if idx < 0 || idx >= len(m.downloadItems) {
		return nil
	}
	queue := make([]store.Song, 0, len(m.downloadItems))
	for _, item := range m.downloadItems {
		queue = append(queue, store.NormalizeSong(item.entry.Song))
	}
	song := queue[idx]
	if song.ID == "" {
		m.setNotice("这条下载记录缺少歌曲元数据，无法播放", true)
		return nil
	}
	if m.isDaemonClient() {
		return m.daemonPlayBatch("play", "", queue, idx, "")
	}
	m.setPlayingPlaylist("")
	m.loadQueue(queue, idx)
	return m.playLocalSongCmdAt(song, 0, 0)
}

func (m *Model) removeDownloadRecord(id string) tea.Cmd {
	if id == "" {
		return nil
	}
	if m.isDaemonClient() {
		return m.daemonDownloadActionCmd("remove_record", 0, id, "已移除下载记录（文件保留）", false, true)
	}
	if err := m.service().DeleteDownload(id); err != nil {
		m.setError(err)
		return nil
	}
	m.markDownloaded(id, false)
	m.setNotice("已移除下载记录（文件保留）", false)
	m.downloadsBusy = true
	return m.loadDownloadsCmd()
}

func (m *Model) deleteDownloadFile(id string) tea.Cmd {
	if m.isDaemonClient() {
		if id == "" {
			return nil
		}
		stopFirst := m.current != nil && m.current.ID == id
		return m.daemonDownloadActionCmd("delete_file", 0, id, "已删除本地文件", stopFirst, true)
	}
	item, ok := m.downloadByID(id)
	if !ok {
		return m.removeDownloadRecord(id)
	}
	if m.current != nil && m.current.ID == id {
		m.stopPlayback()
	}
	if err := os.Remove(item.entry.Download.Path); err != nil && !os.IsNotExist(err) {
		m.setError(err)
		return nil
	}
	if err := m.service().DeleteDownload(id); err != nil {
		m.setError(err)
		return nil
	}
	m.markDownloaded(id, false)
	m.setNotice("已删除本地文件", false)
	m.downloadsBusy = true
	return m.loadDownloadsCmd()
}

// cancelSelectedDownload 取消下载页选中歌曲对应的下载任务。
func (m *Model) cancelSelectedDownload() tea.Cmd {
	item, ok := m.selectedDownload()
	if !ok {
		m.setNotice("没有选中项", false)
		return nil
	}
	if m.isDaemonClient() {
		return m.daemonDownloadActionCmd("cancel", 0, item.entry.Download.SongID, "已取消下载："+downloadTitle(item), false, false)
	}
	if m.downloads == nil || !m.downloads.CancelSong(item.entry.Download.SongID) {
		m.setNotice("选中的歌没有进行中的下载", false)
		return nil
	}
	m.setNotice("已取消下载："+downloadTitle(item), false)
	return nil
}

func (m *Model) downloadByID(id string) (downloadItem, bool) {
	for _, item := range m.downloadItems {
		if item.entry.Download.SongID == id {
			return item, true
		}
	}
	return downloadItem{}, false
}

func humanSize(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	return download.HumanBytes(n)
}

func downloadTitle(item downloadItem) string {
	title := strings.TrimSpace(item.entry.Song.DisplayTitle())
	if title == "" {
		title = item.entry.Download.SongID
	}
	return title
}

func conciseDownloadErr(raw string) string {
	s := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if s == "" {
		return "下载失败"
	}
	return s
}
