package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sheyiyuan/zero-beat/core/downloader"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

func seedDownload(t *testing.T, st *store.Store, title string) (store.Song, string) {
	t.Helper()
	song, err := st.UpsertSong(store.Song{
		Source: "bilibili", BVID: "BV" + title, Page: 1, Title: title, Artist: "歌手", Duration: 120,
	})
	if err != nil {
		t.Fatalf("写入歌曲失败: %v", err)
	}
	path := filepath.Join(t.TempDir(), title+".flac")
	if err := os.WriteFile(path, []byte("audio"), 0o644); err != nil {
		t.Fatalf("写入音频失败: %v", err)
	}
	if err := st.UpsertDownload(store.Download{
		SongID: song.ID, Path: path, Size: 5, Codec: "flac", DurationMS: 120000,
	}); err != nil {
		t.Fatalf("写入下载记录失败: %v", err)
	}
	return song, path
}

func TestDownloadsViewLoadAndPlayLocal(t *testing.T) {
	st := openFeatureStore(t)
	_, path := seedDownload(t, st, "本地曲目")
	m := fixtureModel()
	m.store = st
	m.view = viewDownloads
	m.downloadsBusy = true

	updated, _ := m.Update(m.loadDownloadsCmd()())
	mm := updated.(*Model)
	if len(mm.downloadItems) != 1 || mm.downloadItems[0].missing {
		t.Fatalf("下载列表不符合预期: %+v", mm.downloadItems)
	}
	body := ansi.Strip(strings.Join(mm.render(), "\n"))
	if !strings.Contains(body, "下载管理") || !strings.Contains(body, "本地曲目") {
		t.Fatalf("下载页应显示记录: %q", body)
	}

	cmd := mm.playDownloadIndex(0)
	if cmd == nil {
		t.Fatal("播放下载项应返回命令")
	}
	msg := cmd().(streamMsg)
	if msg.err != nil || msg.stream.URL != path || msg.stream.Quality != "本地" {
		t.Fatalf("应从本地文件起播: %+v", msg)
	}
}

func TestDownloadsViewMarksMissingFiles(t *testing.T) {
	st := openFeatureStore(t)
	_, path := seedDownload(t, st, "已删除")
	if err := os.Remove(path); err != nil {
		t.Fatalf("删除文件失败: %v", err)
	}
	m := fixtureModel()
	m.store = st
	m.view = viewDownloads

	updated, _ := m.Update(m.loadDownloadsCmd()())
	mm := updated.(*Model)
	if len(mm.downloadItems) != 1 || !mm.downloadItems[0].missing {
		t.Fatalf("应标记文件缺失: %+v", mm.downloadItems)
	}
	body := ansi.Strip(strings.Join(mm.render(), "\n"))
	if !strings.Contains(body, "文件缺失") {
		t.Fatalf("界面应提示文件缺失: %q", body)
	}
}

func TestDownloadsRemoveAndDelete(t *testing.T) {
	st := openFeatureStore(t)
	song, path := seedDownload(t, st, "待删除")
	m := fixtureModel()
	m.store = st
	m.view = viewDownloads
	updated, _ := m.Update(m.loadDownloadsCmd()())
	mm := updated.(*Model)

	_ = mm.removeDownloadRecord(song.ID)
	if _, err := st.Download(song.ID); err == nil {
		t.Fatal("移除记录后不应还能查到")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("移除记录不应删除文件: %v", err)
	}

	if err := st.UpsertDownload(store.Download{SongID: song.ID, Path: path, Size: 5, Codec: "flac"}); err != nil {
		t.Fatalf("重新登记失败: %v", err)
	}
	updated, _ = mm.Update(mm.loadDownloadsCmd()())
	mm = updated.(*Model)
	_ = mm.deleteDownloadFile(song.ID)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("删除文件后应不存在: %v", err)
	}
	if _, err := st.Download(song.ID); err == nil {
		t.Fatal("删除文件后应同时删除记录")
	}
}

func TestDownloadsKeyOpensPage(t *testing.T) {
	m := fixtureModel()
	updated, cmd := m.Update(keyPress("F", 'F'))
	mm := updated.(*Model)
	if mm.view != viewDownloads {
		t.Fatalf("F 应打开下载页，实际 %v", viewNames[mm.view])
	}
	if cmd == nil {
		t.Fatal("打开下载页应返回加载命令")
	}
}

func TestLocalFirstPaletteToggle(t *testing.T) {
	st := openFeatureStore(t)
	m := fixtureModel()
	m.store = st
	m.localFirst = true

	_ = m.runPaletteAction(palLocalFirst)
	if m.localFirst {
		t.Fatal("第一次切换应关闭本地优先")
	}
	if m.service().Preferences().LocalFirst {
		t.Fatal("设置未持久化")
	}
	_ = m.runPaletteAction(palLocalFirst)
	if !m.localFirst || !m.service().Preferences().LocalFirst {
		t.Fatal("再次切换应重新开启并持久化")
	}
}

func TestLocalPlaybackRetryFallsBackToRemote(t *testing.T) {
	st := openFeatureStore(t)
	song, localPath := seedDownload(t, st, "回退曲目")
	m := fixtureModel()
	m.store = st
	m.localFirst = true
	if src, ok := m.sources.Get(source.Bilibili).(*fakeSource); ok {
		src.resolved = source.Resolved{
			Track:  source.Track{Source: source.Bilibili, ExternalID: "BV回退曲目", Page: 1, Title: "回退曲目"},
			Stream: source.Stream{URL: "https://example.invalid/remote.m4a", Quality: "远程"},
		}
	}

	msg := m.playLocalSongCmdAt(song, 0, 0)().(streamMsg)
	if msg.stream.URL != localPath {
		t.Fatalf("首轮应播放本地文件: %+v", msg)
	}
	msg = m.playLocalSongCmdAt(song, 0, 1)().(streamMsg)
	if msg.stream.URL != "https://example.invalid/remote.m4a" {
		t.Fatalf("重试应回落远程: %+v", msg)
	}
}

func TestDownloadsRedownloadMissingWithW(t *testing.T) {
	st := openFeatureStore(t)
	song, path := seedDownload(t, st, "待补全")
	if err := os.Remove(path); err != nil {
		t.Fatalf("删除文件失败: %v", err)
	}
	m := fixtureModel()
	m.store = st
	m.view = viewDownloads
	m.downloads = testDownloads(t)

	updated, _ := m.Update(m.loadDownloadsCmd()())
	mm := updated.(*Model)
	if len(mm.downloadItems) != 1 || !mm.downloadItems[0].missing {
		t.Fatalf("应加载到缺失项: %+v", mm.downloadItems)
	}

	updated, cmd := mm.Update(keyPress("W", 'W'))
	mm = updated.(*Model)
	tasks := mm.downloads.Tasks()
	if len(tasks) != 1 || tasks[0].Song.ID != song.ID {
		t.Fatalf("W 应把缺失歌曲加入下载队列: %+v", tasks)
	}
	if !tasks[0].Job.Force {
		t.Fatalf("文件缺失时 W 应强制重下，实际 %+v", tasks[0].Job)
	}
	if cmd == nil {
		t.Fatal("重新下载应返回 tea.Cmd")
	}
	if strings.Contains(mm.note.text, "没有选中项") {
		t.Fatalf("不应提示没有选中项: %q", mm.note.text)
	}
}

// TestDownloadsPlaybackRespectsLocalFirstSetting 验证下载页起播遵守「本地优先」
// 开关：开启时首轮用本地文件，关闭时走远程解析。
func TestDownloadsPlaybackRespectsLocalFirstSetting(t *testing.T) {
	st := openFeatureStore(t)
	song, localPath := seedDownload(t, st, "开关曲目")
	m := fixtureModel()
	m.store = st
	if src, ok := m.sources.Get(source.Bilibili).(*fakeSource); ok {
		src.resolved = source.Resolved{
			Track:  source.Track{Source: source.Bilibili, ExternalID: song.ExternalID(), Page: 1, Title: "开关曲目"},
			Stream: source.Stream{URL: "https://example.invalid/remote.m4a", Quality: "远程"},
		}
	}

	if msg := m.playLocalSongCmdAt(song, 0, 0)().(streamMsg); msg.stream.URL != localPath {
		t.Fatalf("本地优先开启时应播放本地文件，实际 %+v", msg.stream)
	}

	if err := st.SetSetting("local_first", "0"); err != nil {
		t.Fatalf("关闭本地优先失败: %v", err)
	}
	if m.service().LocalFirstEnabled() {
		t.Fatal("设置关闭后 LocalFirstEnabled 应为 false")
	}
	msg := m.playLocalSongCmdAt(song, 0, 0)().(streamMsg)
	if msg.stream.URL != "https://example.invalid/remote.m4a" {
		t.Fatalf("本地优先关闭时应走远程解析，实际 %+v", msg.stream)
	}
}

// TestEnqueueSkipsDownloadedSong 验证已下载（文件仍有效）的歌曲不再入队，
// 避免重复网络解析和 N 条「已存在」提示。
func TestEnqueueSkipsDownloadedSong(t *testing.T) {
	st := openFeatureStore(t)
	song, _ := seedDownload(t, st, "已下载连击")
	m := fixtureModel()
	m.store = st
	m.downloads = testDownloads(t)
	m.view = viewLibrary
	m.libraryFocus = focusSongs
	m.songs = []store.Song{song}
	m.songIdx = 0

	if _, ok := m.service().DownloadedPath(song.ID); !ok {
		t.Fatal("夹具文件应被判定为已下载")
	}
	cmd := m.startSelectedDownload()
	if cmd != nil {
		t.Fatal("已下载歌曲不应再发起下载")
	}
	if len(m.downloads.Tasks()) != 0 {
		t.Fatalf("已下载歌曲不应入队: %+v", m.downloads.Tasks())
	}
	if !strings.Contains(m.note.text, "已下载，跳过") {
		t.Fatalf("应提示已下载跳过，实际 %q", m.note.text)
	}
}

// TestPlaylistDownloadSkipsDownloaded 验证整歌单下载会跳过已下载的曲目并提示数量。
func TestPlaylistDownloadSkipsDownloaded(t *testing.T) {
	st := openFeatureStore(t)
	downloaded, _ := seedDownload(t, st, "歌单已下载")
	pending, err := st.UpsertSong(store.Song{
		Source: "bilibili", BVID: "BV待下", Page: 1, Title: "待下曲", Artist: "歌手", Duration: 100,
	})
	if err != nil {
		t.Fatalf("写入歌曲失败: %v", err)
	}
	m := fixtureModel()
	m.store = st
	m.downloads = testDownloads(t)
	m.songs = []store.Song{downloaded, pending}
	m.libraryFocus = focusPlaylists

	cmd := m.startPlaylistDownload()
	if cmd == nil {
		t.Fatal("应返回下载事件监听命令")
	}
	tasks := m.downloads.Tasks()
	if len(tasks) != 1 || tasks[0].Song.ID != pending.ID {
		t.Fatalf("应只入队未下载的歌曲，实际 %+v", tasks)
	}
	if !strings.Contains(m.note.text, "1 首已下载") {
		t.Fatalf("提示应说明跳过 1 首已下载，实际 %q", m.note.text)
	}
}

func TestDownloadsFailureSectionUnifiedCursorHitZonesAndRetry(t *testing.T) {
	st := openFeatureStore(t)
	dlSong, dlPath := seedDownload(t, st, "已下曲目")
	failA := store.NormalizeSong(store.Song{Source: "bilibili", BVID: "BVFAIL1", Page: 1, Title: "失败甲", Artist: "歌手A", Duration: 100})
	failB := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "999", Page: 1, Title: "失败乙", Artist: "歌手B", Duration: 120})

	var shouldFail atomic.Bool
	shouldFail.Store(true)
	var attempts atomic.Int32
	mgr := downloader.New(2, func(_ context.Context, song store.Song, _ downloader.Job, _ func(int64, int64)) (string, int64, error) {
		attempts.Add(1)
		if shouldFail.Load() {
			return "", 0, errors.New("network timeout")
		}
		return "/tmp/" + song.Title + ".flac", 1024, nil
	})
	t.Cleanup(mgr.Close)

	m := fixtureModel()
	m.store = st
	m.downloads = mgr
	m.width, m.height = 100, 24

	// 先制造两个失败任务。
	for _, s := range []store.Song{failA, failB} {
		cmd := m.enqueueDownload(s, "开始下载：")
		if cmd == nil {
			t.Fatal("入队应返回事件命令")
		}
		updated, _ := m.Update(cmd())
		m = updated.(*Model)
	}
	if len(m.failedDownloadTasks()) != 2 {
		t.Fatalf("应有 2 个失败任务，实际 %d", len(m.failedDownloadTasks()))
	}

	// 进入下载页并加载已下载项：失败任务应保留并与已下载项组成统一列表。
	cmd := m.openDownloads()
	if cmd == nil {
		t.Fatal("打开下载页应返回加载命令")
	}
	updated, _ := m.Update(cmd())
	m = updated.(*Model)

	if m.downloadsSelectableCount() != 3 {
		t.Fatalf("统一可选行数应为 3 (2失败+1已下载)，实际 %d", m.downloadsSelectableCount())
	}
	lines := m.renderDownloads(12)
	joined := ansi.Strip(strings.Join(lines, "\n"))
	for _, want := range []string{"失败任务 · 2 个", "✗ ", "失败甲", "失败乙", "network timeout", "已下载 · 1 首", "已下曲目"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("下载页缺少 %q:\n%s", want, joined)
		}
	}

	// 验证 hitZones 跳过分组标题行，且索引与统一列表一致：
	// top=2: y=2 主标题, y=3 失败分组头, y=4 failA(0), y=5 failB(1), y=6 已下载分组头, y=7 dlSong(2)
	zones := m.downloadsHitZones(2, 12)
	if len(zones) != 3 {
		t.Fatalf("hitZones 应只含 3 个可选行，实际 %+v", zones)
	}
	if zones[0].y != 4 || zones[0].index != 0 || zones[1].y != 5 || zones[1].index != 1 || zones[2].y != 7 || zones[2].index != 2 {
		t.Fatalf("hitZones 坐标/索引与布局不符: %+v", zones)
	}

	// 向下移动光标到已下载行(idx=2)，确认 selectedDownload 指向 dlSong 且双击/Enter 起播本地文件。
	m.downloadIdx = 0
	updated, _ = m.Update(keyPress("j", 'j'))
	m = updated.(*Model)
	updated, _ = m.Update(keyPress("j", 'j'))
	m = updated.(*Model)
	if m.downloadIdx != 2 {
		t.Fatalf("应移到统一索引 2，实际 %d", m.downloadIdx)
	}
	if item, ok := m.selectedDownload(); !ok || item.entry.Download.SongID != dlSong.ID {
		t.Fatalf("统一索引 2 应选中已下载项: ok=%v item=%+v", ok, item)
	}
	playCmd := m.activateDownloadRow(2)
	if playCmd == nil {
		t.Fatal("激活已下载行应返回播放命令")
	}
	if sm := playCmd().(streamMsg); sm.stream.URL != dlPath {
		t.Fatalf("激活已下载行应播放本地文件，实际 %+v", sm)
	}

	// 回到失败甲(idx=0)，按 x 清除单条失败任务。
	m.downloadIdx = 0
	updated, _ = m.Update(keyPress("x", 'x'))
	m = updated.(*Model)
	if len(m.failedDownloadTasks()) != 1 || m.failedDownloadTasks()[0].Song.ID != failB.ID {
		t.Fatalf("x 应只清除失败甲，剩余 %+v", m.failedDownloadTasks())
	}

	// 按 W 单条重试失败乙，这次让下载成功并更新 downloadedSet。
	shouldFail.Store(false)
	m.downloadIdx = 0
	updated, retryCmd := m.Update(keyPress("W", 'W'))
	m = updated.(*Model)
	if retryCmd == nil {
		t.Fatal("W 重试失败任务应返回事件监听命令")
	}
	updated, _ = m.Update(retryCmd())
	m = updated.(*Model)
	if len(m.failedDownloadTasks()) != 0 {
		t.Fatalf("重试成功后失败任务应清空，实际 %+v", m.failedDownloadTasks())
	}
	if !m.isDownloaded(failB) {
		t.Fatalf("重试成功后 downloadedSet 应立即标记 %s", failB.ID)
	}

	// 再制造两个失败任务，验证 R 全部重试和 X 清除全部失败任务。
	shouldFail.Store(true)
	for _, s := range []store.Song{failA, failB} {
		cmd := m.enqueueDownloadJob(s, "开始下载：", downloader.Job{Force: true})
		updated, _ := m.Update(cmd())
		m = updated.(*Model)
	}
	if len(m.failedDownloadTasks()) != 2 {
		t.Fatalf("应重新有 2 个失败任务，实际 %d", len(m.failedDownloadTasks()))
	}
	beforeAttempts := attempts.Load()
	shouldFail.Store(false)
	updated, retryAllCmd := m.Update(keyPress("R", 'R'))
	m = updated.(*Model)
	if retryAllCmd == nil {
		t.Fatal("R 全部重试应返回事件监听命令")
	}
	// 递归消费完本轮全部下载完成事件（handleDownloadEvent 可能返回 tea.Batch）。
	drainDownload := func(startCmd tea.Cmd, wantDone int) {
		queue := []tea.Cmd{}
		if startCmd != nil {
			queue = append(queue, startCmd)
		}
		done := 0
		for len(queue) > 0 && done < wantDone {
			c := queue[0]
			queue = queue[1:]
			if c == nil {
				continue
			}
			msg := c()
			if msg == nil {
				continue
			}
			if batch, ok := msg.(tea.BatchMsg); ok {
				queue = append(queue, batch...)
				continue
			}
			if ev, ok := msg.(downloadEventMsg); ok && ev.ev.Finished {
				done++
			}
			updated, next := m.Update(msg)
			m = updated.(*Model)
			if next != nil {
				queue = append(queue, next)
			}
		}
		if done < wantDone {
			t.Fatalf("期望消费 %d 个下载完成事件，实际 %d", wantDone, done)
		}
	}
	drainDownload(retryAllCmd, 2)
	if attempts.Load() < beforeAttempts+2 {
		t.Fatalf("R 应重新执行 2 个失败任务，实际尝试数 %d -> %d", beforeAttempts, attempts.Load())
	}

	// 再制造 1 个失败任务并按 X 清除。
	shouldFail.Store(true)
	cmd = m.enqueueDownloadJob(failA, "开始下载：", downloader.Job{Force: true})
	drainDownload(cmd, 1)
	if len(m.failedDownloadTasks()) != 1 {
		t.Fatalf("应有 1 个失败任务")
	}
	updated, _ = m.Update(keyPress("X", 'X'))
	m = updated.(*Model)
	if len(m.failedDownloadTasks()) != 0 {
		t.Fatalf("X 应清除全部失败任务，剩余 %d", len(m.failedDownloadTasks()))
	}
	if !strings.Contains(m.note.text, "已清除全部失败任务") {
		t.Fatalf("X 清除失败任务提示不符: %q", m.note.text)
	}
}

func TestStandaloneDownloadedSetLoadAndDeleteSync(t *testing.T) {
	st := openFeatureStore(t)
	song, _ := seedDownload(t, st, "已缓存歌曲")
	m := fixtureModel()
	m.store = st

	// 异步加载 downloadedSet。
	cmd := m.loadDownloadedSetCmd()
	if cmd == nil {
		t.Fatal("standalone 模式下应返回 loadDownloadedSetCmd")
	}
	updated, _ := m.Update(cmd())
	m = updated.(*Model)
	if !m.isDownloaded(song) {
		t.Fatalf("loadDownloadedSetCmd 后应识别已下载曲目: %+v", m.downloadedSet)
	}

	// 曲库行应显示 ↓。
	m.songs = []store.Song{song}
	if !strings.Contains(ansi.Strip(m.songRow(0, 80)), " ↓") {
		t.Fatalf("曲库行应显示 ↓ 标记: %q", ansi.Strip(m.songRow(0, 80)))
	}

	// 删除下载记录后应从 downloadedSet 移除。
	_ = m.removeDownloadRecord(song.ID)
	if m.isDownloaded(song) {
		t.Fatal("移除下载记录后不应再标记为已下载")
	}
	_ = tea.Key{}
}
