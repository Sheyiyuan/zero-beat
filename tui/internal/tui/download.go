package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/download"
	"github.com/sheyiyuan/zero-beat/core/downloader"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

const maxConcurrentDownloads = 2

type downloadEventMsg struct{ ev downloader.Event }

// downloadManager 懒加载下载管理器；测试不启动真实下载时也能构造 Model。
func (m *Model) downloadManager() *downloader.Manager {
	if m.downloads == nil {
		m.downloads = downloader.New(maxConcurrentDownloads, func(ctx context.Context, song store.Song, job downloader.Job, progress func(done, total int64)) (string, int64, error) {
			// job 是入队时的快照：后台协程不读 Model 字段（quality 会变）。
			res := m.service().DownloadSong(ctx, song, source.Quality(job.Quality), job.Force, progress)
			return res.Path, res.Size, res.Err
		})
	}
	return m.downloads
}

func waitDownloadEventCmd(mgr *downloader.Manager) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-mgr.Events()
		if !ok {
			return nil
		}
		return downloadEventMsg{ev: ev}
	}
}

func (m *Model) startCurrentDownload() tea.Cmd {
	if m.current == nil {
		m.setNotice("没有正在播放的歌曲", true)
		return nil
	}
	return m.enqueueDownload(*m.current, "开始下载正在播放：")
}

func (m *Model) startSelectedDownload() tea.Cmd {
	if m.view == viewLibrary && m.libraryFocus == focusPlaylists {
		return m.startPlaylistDownload()
	}
	if m.view == viewLibrary && m.libraryFocus == focusSongs {
		if songs := m.selectedSongs(); len(songs) > 0 {
			return m.startSongsDownload(songs)
		}
	}
	if m.view == viewDownloads {
		if _, ok := m.selectedFailedDownload(); ok {
			return m.retrySelectedFailedDownload()
		}
	}
	song, ok := m.selectedDownloadSong()
	if !ok {
		m.setNotice("当前页面没有选中项；按 w 下载正在播放", true)
		return nil
	}
	job := downloader.Job{Quality: int(m.quality)}
	// 下载管理页对「文件缺失」的行强制重下，否则会被 ErrExists 拦住。
	if m.view == viewDownloads {
		if item, ok := m.selectedDownload(); ok && item.missing {
			job.Force = true
		}
	}
	return m.enqueueDownloadJob(song, "开始下载：", job)
}

func (m *Model) selectedDownloadSong() (store.Song, bool) {
	return m.selectedViewSong()
}

func (m *Model) enqueueDownload(raw store.Song, verb string) tea.Cmd {
	return m.enqueueDownloadJob(raw, verb, downloader.Job{Quality: int(m.quality)})
}

func (m *Model) enqueueDownloadJob(raw store.Song, verb string, job downloader.Job) tea.Cmd {
	song := store.NormalizeSong(raw)
	if song.Source == "local" {
		m.setNotice("本地曲目已经是本地文件，不需要下载："+song.Title, false)
		return nil
	}
	if song.ExternalID() == "" {
		m.setNotice("这首缺少音源 ID，无法下载", true)
		return nil
	}
	title := strings.TrimSpace(song.Title)
	if title == "" {
		title = song.ExternalID()
	}
	if m.isDaemonClient() {
		if m.hasDaemonDownloadTask(song.ID) {
			m.setNotice("已在下载队列："+title, false)
			return nil
		}
		return m.daemonStartDownloadCmd("", []store.Song{song}, source.Quality(job.Quality), job.Force, "single", verb, title, 0)
	}
	mgr := m.downloadManager()
	if mgr.Has(song.ID) {
		m.setNotice("已在下载队列："+song.Title, false)
		return nil
	}
	// 已下载且文件有效时直接跳过，避免无谓的重新解析与「已存在」提示。
	if !job.Force {
		if _, ok := m.service().DownloadedPath(song.ID); ok {
			m.setNotice("已下载，跳过："+title, false)
			return nil
		}
	}
	id, added := mgr.Add(song, title, job)
	if !added {
		m.setNotice("已在下载队列："+title, false)
		return nil
	}
	mgr.Start()
	running := false
	for _, task := range mgr.Tasks() {
		if task.ID == id && task.State == downloader.Running {
			running = true
			break
		}
	}
	if running {
		m.setNotice(verb+title, false)
	} else {
		m.setNotice("已加入下载队列："+title, false)
	}
	return waitDownloadEventCmd(mgr)
}

// queueSongsForDownload 把歌曲加入下载管理器（不启动），返回统计。
func (m *Model) queueSongsForDownload(songs []store.Song) (mgr *downloader.Manager, added, skipped, downloaded int) {
	mgr = m.downloadManager()
	for _, raw := range songs {
		song := store.NormalizeSong(raw)
		title := strings.TrimSpace(song.Title)
		if title == "" {
			title = song.ExternalID()
		}
		if song.Source == "local" || song.ExternalID() == "" {
			// 本地曲目本来就是本地文件；下载页也不该出现 source=local 的记录。
			skipped++
			continue
		}
		if _, ok := m.service().DownloadedPath(song.ID); ok {
			downloaded++
			continue
		}
		if _, ok := mgr.Add(song, title, downloader.Job{Quality: int(m.quality)}); ok {
			added++
		} else {
			skipped++
		}
	}
	return mgr, added, skipped, downloaded
}

// downloadSkipReasons 生成「跳过 N 首已下载、N 首已在队列」的说明。
func downloadSkipReasons(downloaded, skipped int) string {
	var reasons []string
	if downloaded > 0 {
		reasons = append(reasons, fmt.Sprintf("%d 首已下载", downloaded))
	}
	if skipped > 0 {
		reasons = append(reasons, fmt.Sprintf("%d 首已在队列或缺少音源 ID", skipped))
	}
	if len(reasons) == 0 {
		return ""
	}
	return "（跳过 " + strings.Join(reasons, "、") + "）"
}

func (m *Model) startPlaylistDownload() tea.Cmd {
	if m.inHistoryPlaylist() && m.history.tab != historyTabRecent {
		m.setNotice("请切到「最近播放」列表再下载", false)
		return nil
	}
	if m.songsBusy || (m.inHistoryPlaylist() && m.history.busy) {
		m.setNotice("歌单载入中，稍后再试", false)
		return nil
	}
	if len(m.songs) == 0 {
		m.setNotice("这个歌单还是空的", false)
		return nil
	}
	if m.isDaemonClient() {
		if !m.inHistoryPlaylist() {
			if p, ok := m.currentPlaylist(); ok && p.ID != "" {
				return m.daemonStartDownloadCmd(p.ID, nil, m.quality, false, "playlist", "", "", 0)
			}
		}
		valid, skipped := filterDownloadableSongs(m.songs)
		if len(valid) == 0 {
			m.setNotice("没有可新增的下载任务（已在队列或缺少音源 ID）", false)
			return nil
		}
		return m.daemonStartDownloadCmd("", valid, m.quality, false, "playlist", "", "", skipped)
	}
	mgr, added, skipped, downloaded := m.queueSongsForDownload(m.songs)
	if added == 0 {
		if downloaded > 0 {
			m.setNotice(fmt.Sprintf("这个歌单的 %d 首都已下载，无需重复下载", downloaded), false)
		} else {
			m.setNotice("没有可新增的下载任务（已在队列或缺少音源 ID）", false)
		}
		return nil
	}
	mgr.Start()
	m.setNotice(fmt.Sprintf("已加入歌单下载：%d 首", added)+downloadSkipReasons(downloaded, skipped), false)
	return waitDownloadEventCmd(mgr)
}

// startSongsDownload 下载当前选中的一批歌曲。
func (m *Model) startSongsDownload(songs []store.Song) tea.Cmd {
	if len(songs) == 0 {
		m.setNotice("没有选中的歌曲", true)
		return nil
	}
	if m.isDaemonClient() {
		valid, skipped := filterDownloadableSongs(songs)
		if len(valid) == 0 {
			m.setNotice("没有可新增的下载任务（已在队列或缺少音源 ID）", false)
			return nil
		}
		return m.daemonStartDownloadCmd("", valid, m.quality, false, "batch", "", "", skipped)
	}
	mgr, added, skipped, downloaded := m.queueSongsForDownload(songs)
	if added == 0 {
		if downloaded > 0 {
			m.setNotice(fmt.Sprintf("选中的 %d 首都已下载，无需重复下载", downloaded), false)
		} else {
			m.setNotice("没有可新增的下载任务（已在队列或缺少音源 ID）", false)
		}
		return nil
	}
	mgr.Start()
	m.setNotice(fmt.Sprintf("已加入下载：%d 首", added)+downloadSkipReasons(downloaded, skipped), false)
	return waitDownloadEventCmd(mgr)
}

func (m *Model) handleDownloadEvent(msg downloadEventMsg) (tea.Model, tea.Cmd) {
	mgr := m.downloadManager()
	if !msg.ev.Finished {
		mgr.SetProgress(msg.ev.ID, msg.ev.Done, msg.ev.Total)
		return m, waitDownloadEventCmd(mgr)
	}
	songID := msg.ev.SongID
	if songID == "" {
		for _, t := range mgr.Tasks() {
			if t.ID == msg.ev.ID {
				songID = t.Song.ID
				break
			}
		}
	}
	// 失败任务保留在 Manager 里（底部状态行与下载页失败区会持续提示），其余情况移除。
	if msg.ev.Err != nil {
		switch {
		case errors.Is(msg.ev.Err, download.ErrExists):
			mgr.Remove(msg.ev.ID)
			m.markDownloaded(songID, true)
			m.setNotice("已存在，跳过："+msg.ev.Path, false)
		case errors.Is(msg.ev.Err, context.Canceled):
			mgr.Remove(msg.ev.ID)
			m.setNotice("已取消下载", false)
		default:
			m.setError(msg.ev.Err)
		}
	} else {
		mgr.Remove(msg.ev.ID)
		m.markDownloaded(songID, true)
		m.setNotice("已下载："+msg.ev.Path, false)
	}
	wait := waitDownloadEventCmd(mgr)
	if m.view == viewDownloads {
		m.downloadsBusy = true
		return m, tea.Batch(wait, m.loadDownloadsCmd())
	}
	return m, wait
}

func filterDownloadableSongs(songs []store.Song) (valid []store.Song, skipped int) {
	valid = make([]store.Song, 0, len(songs))
	for _, raw := range songs {
		song := store.NormalizeSong(raw)
		if song.Source == "local" || song.ExternalID() == "" {
			skipped++
			continue
		}
		valid = append(valid, song)
	}
	return valid, skipped
}

func (m *Model) cancelDownloads() {
	if m.isDaemonClient() {
		return
	}
	if m.downloads != nil {
		m.downloads.CancelAll()
	}
}

func (m *Model) activeDownloadTasks() []downloader.Task {
	if m.isDaemonClient() {
		out := make([]downloader.Task, 0, len(m.daemonDownloadTasks))
		for _, t := range m.daemonDownloadTasks {
			state, ok := parseDaemonDownloadState(t.State)
			if !ok || state == downloader.Complete {
				continue
			}
			var taskErr error
			if strings.TrimSpace(t.Error) != "" {
				taskErr = errors.New(t.Error)
			}
			title := strings.TrimSpace(t.Title)
			if title == "" && t.Song != nil {
				title = t.Song.Title
			}
			out = append(out, downloader.Task{
				ID:    t.ID,
				Title: title,
				State: state,
				Done:  t.Done,
				Total: t.Total,
				Path:  t.Path,
				Err:   taskErr,
			})
		}
		return out
	}
	if m.downloads == nil {
		return nil
	}
	return m.downloads.Tasks()
}

// downloadLineText 渲染底部下载进度行；失败任务优先提示（常驻直到重试或清除）。
func (m *Model) downloadLineText() (string, bool) {
	tasks := m.activeDownloadTasks()
	if len(tasks) == 0 || m.currentViewSpec().hideDownload {
		return "", false
	}
	running, queued, failed := 0, 0, 0
	var primary *downloader.Task
	var lastFailed *downloader.Task
	for i := range tasks {
		task := &tasks[i]
		switch task.State {
		case downloader.Failed:
			failed++
			lastFailed = task
		case downloader.Queued:
			queued++
		default:
			running++
			if primary == nil {
				primary = task
			}
		}
	}
	if running == 0 && queued == 0 && lastFailed != nil {
		name := truncate(lastFailed.Title, max(8, m.width/3))
		text := st.err.Render(" ✗ ") + st.text.Render(name) +
			st.err.Render(fmt.Sprintf("  下载失败 · 共 %d 个", failed))
		if m.view != viewDownloads {
			text += st.muted.Render(" · F 查看")
		}
		return text, true
	}
	if primary == nil {
		primary = &tasks[0]
	}

	limit := m.width / 3
	if limit < 8 {
		limit = 8
	}
	name := truncate(primary.Title, limit)
	text := st.accent.Render(" ↓ ") + st.text.Render(name)
	switch {
	case primary.State == downloader.Queued:
		text += st.muted.Render("  等待下载")
	case primary.Total > 0:
		pct := int(float64(primary.Done) * 100 / float64(primary.Total))
		if pct > 100 {
			pct = 100
		}
		if m.width < 60 {
			text += st.muted.Render(fmt.Sprintf("  %d%%", pct))
		} else {
			text += st.muted.Render(fmt.Sprintf("  %d%% · %s / %s", pct,
				download.HumanBytes(primary.Done), download.HumanBytes(primary.Total)))
		}
	case primary.Done > 0:
		text += st.muted.Render("  " + download.HumanBytes(primary.Done))
	default:
		text += st.muted.Render("  准备中…")
	}
	if failed > 0 {
		text += st.err.Render(fmt.Sprintf("  · %d 个失败", failed))
	}
	if extra := running + queued - 1; extra > 0 {
		if m.width >= 50 {
			text += st.muted.Render(fmt.Sprintf("  · 另 %d 个", extra))
		} else {
			text += st.muted.Render(fmt.Sprintf(" +%d", extra))
		}
	}
	return text, true
}
