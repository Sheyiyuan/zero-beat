package tui

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/skip2/go-qrcode"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/config"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/core/sysmedia"
	"github.com/sheyiyuan/zero-beat/tui/internal/audio"
)

type tickMsg struct{}

type engineEventMsg struct{ ev audio.Event }

type sysCommandMsg struct{ cmd sysmedia.Command }

type coverMsg struct {
	songID string
	path   string
	err    error
}

type usersMsg struct {
	users   map[source.ID]source.User
	expired []source.ID
	err     error
}

// sessionsRefreshedMsg 是后台续期登录态完成后的信号，不改变界面。
type sessionsRefreshedMsg struct{}

type playlistsMsg struct {
	items []store.Playlist
	warn  error
	err   error
}

type songsMsg struct {
	playlistID   string
	items        []store.Song
	syncProgress *app.RemoteSyncProgress
	syncPlaylist store.Playlist
	syncGen      int
	err          error
}

type foldersMsg struct {
	source source.ID
	items  []source.Playlist
	err    error
}

type searchMsg struct {
	keyword      string
	page         int
	source       source.ID // 空表示全部音源
	kind         source.SearchKind
	candidates   []source.Candidate
	typedEntries []source.BrowseEntry
	hasMore      bool
	pages        int
	warn         error
	err          error
}

type streamMsg struct {
	song    store.Song
	stream  source.Stream
	startAt time.Duration
	retry   int
	request int
	err     error
}

type playingTrackDetailsMsg struct {
	songID  string
	details source.Track
}

type prefetchMsg struct {
	songID string
	song   store.Song
	stream source.Stream
	err    error
}

type downloadsMsg struct {
	items []downloadItem
	err   error
}

// folderAddedMsg 是一次「添加/更换文件夹 + 扫描」的结果。
type folderAddedMsg struct {
	playlist store.Playlist
	scan     app.LibraryScan
	err      error
}

type lyricMsg struct {
	songID   string
	lines    []lyrics.Line
	offsetMS int
	source   string
	// offsetKey 表示 offset 属于哪一层来源；空值按 auto 处理。
	offsetKey store.BindingScope
	bound     bool
	degraded  bool
	warning   string
	// gen 是请求代号：绑定切换后旧响应必须被丢弃。
	gen int
	err error
}

type queueRestoredMsg struct {
	songs    []store.Song
	index    int
	position time.Duration
}

type qrMsg struct {
	source source.ID
	qr     *source.QRCode
	err    error
}

type qrPollMsg struct {
	source source.ID
	status source.LoginStatus
	err    error
}

// service 把当前依赖装成一个不依赖 Bubble Tea 的业务服务。
func (m *Model) service() *app.Service {
	return app.New(m.sources, m.store, m.lrclib)
}

func tickCmd() tea.Cmd {
	return tea.Tick(250*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

// waitEngineCmd 把引擎事件桥接成 tea.Msg；每处理一次都要重新挂上。
func waitEngineCmd(events <-chan audio.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-events
		if !ok {
			return nil
		}
		return engineEventMsg{ev: ev}
	}
}

// waitSysmediaCmd 把系统媒体面板发来的操作桥接成 tea.Msg。
func waitSysmediaCmd(s sysmedia.Service) tea.Cmd {
	if s == nil {
		return nil
	}
	return func() tea.Msg {
		cmd, ok := <-s.Commands()
		if !ok {
			return nil
		}
		return sysCommandMsg{cmd: cmd}
	}
}

func (m *Model) loadUsersCmd() tea.Cmd {
	svc := m.service()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		users, expired := svc.Users(ctx)
		return usersMsg{users: users, expired: expired}
	}
}

// startupUsersCmd 先续期登录态再校验账号。两步必须串行：先校验会把还能
// 续期的旧 token 直接判成过期，启动时就冻结歌单。
func (m *Model) startupUsersCmd() tea.Cmd {
	svc := m.service()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		svc.RefreshSessions(ctx)
		users, expired := svc.Users(ctx)
		return usersMsg{users: users, expired: expired}
	}
}

// refreshSessionsCmd 在后台给登录态续期；成功与否都不打扰用户，
// 真正的过期判定仍由 Users 负责。
func (m *Model) refreshSessionsCmd() tea.Cmd {
	svc := m.service()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		svc.RefreshSessions(ctx)
		return sessionsRefreshedMsg{}
	}
}

func (m *Model) loadPlaylistsCmd() tea.Cmd {
	svc := m.service()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		items, warn, err := svc.Playlists(ctx)
		return playlistsMsg{items: items, warn: warn, err: err}
	}
}

// loadRemoteFoldersCmd 拉取一个音源的远端收藏夹/歌单，过滤掉已经加入本地的。
func (m *Model) loadRemoteFoldersCmd(srcID source.ID) tea.Cmd {
	svc := m.service()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		items, err := svc.RemoteFolders(ctx, srcID)
		return foldersMsg{source: srcID, items: items, err: err}
	}
}

// loadLocalPlaylistsCmd 只读本地库，用于加歌/改名/删除/退出登录，避免每次都打远端接口。
func (m *Model) loadLocalPlaylistsCmd() tea.Cmd {
	svc := m.service()
	return func() tea.Msg {
		items, warn, err := svc.LocalPlaylists()
		return playlistsMsg{items: items, warn: warn, err: err}
	}
}

func (m *Model) loadSongsCmd(force bool) tea.Cmd {
	p, ok := m.currentPlaylist()
	if !ok {
		return nil
	}
	return m.loadSongsCmdFor(p, force)
}

func isPagedRemoteSync(p store.Playlist, sources *source.Registry) bool {
	if p.Kind != "remote" || p.Frozen || app.IsDailyPlaylist(p) || app.IsBrowsePlaylist(p) || sources == nil {
		return false
	}
	src := sources.GetString(p.Source)
	if src == nil {
		return false
	}
	_, ok := src.(source.PagedPlaylistReader)
	return ok
}

func (m *Model) loadSongsCmdFor(p store.Playlist, force bool) tea.Cmd {
	m.remoteSyncGen++
	m.remoteSyncProgress = nil
	gen := m.remoteSyncGen
	svc := m.service()
	if !force && p.Count == 0 && isPagedRemoteSync(p, m.sources) {
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			pr, syncErr := svc.SyncRemotePlaylist(ctx, p, app.RemoteSyncOptions{
				InitialPages: 2,
				StartPage:    1,
			})
			var items []store.Song
			if svc.Store() != nil {
				var rerr error
				items, rerr = svc.Store().PlaylistSongs(p.ID)
				if rerr != nil && syncErr == nil {
					syncErr = rerr
				}
			}
			return songsMsg{
				playlistID:   p.ID,
				items:        items,
				syncProgress: &pr,
				syncPlaylist: p,
				syncGen:      gen,
				err:          syncErr,
			}
		}
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		items, warn, err := svc.PlaylistSongs(ctx, p, force)
		if err != nil {
			return songsMsg{playlistID: p.ID, syncGen: gen, err: err}
		}
		if warn != nil {
			return songsMsg{playlistID: p.ID, items: items, syncGen: gen, err: warn}
		}
		return songsMsg{playlistID: p.ID, items: items, syncGen: gen}
	}
}

func (m *Model) loadRemoteSongsPageCmd(p store.Playlist, startPage, gen int) tea.Cmd {
	svc := m.service()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		pr, syncErr := svc.SyncRemotePlaylist(ctx, p, app.RemoteSyncOptions{
			InitialPages: 2,
			StartPage:    max(1, startPage),
		})
		var items []store.Song
		if svc.Store() != nil {
			var rerr error
			items, rerr = svc.Store().PlaylistSongs(p.ID)
			if rerr != nil && syncErr == nil {
				syncErr = rerr
			}
		}
		return songsMsg{
			playlistID:   p.ID,
			items:        items,
			syncProgress: &pr,
			syncPlaylist: p,
			syncGen:      gen,
			err:          syncErr,
		}
	}
}

func (m *Model) searchCmd(keyword string, page int) tea.Cmd {
	svc, filter, kind := m.service(), m.searchSource, m.activeSearchKind()
	return func() tea.Msg {
		msg := searchMsg{keyword: keyword, page: page, source: filter, kind: kind}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		if kind != source.SearchTracks {
			res, err := svc.SearchTyped(ctx, keyword, kind, page, filter)
			msg.typedEntries = res.Entries
			msg.hasMore = res.HasMore
			msg.warn = res.Warn
			msg.err = err
			return msg
		}
		res, err := svc.Search(ctx, keyword, page, filter)
		msg.candidates = res.Candidates
		msg.pages = res.Pages
		msg.warn = res.Warn
		msg.err = err
		return msg
	}
}

// playSongCmdAt 解析播放地址并从 startAt 起播；retry 用于自动重试计数。
func (m *Model) playSongCmdAt(song store.Song, startAt time.Duration, retry int) tea.Cmd {
	return m.playSongCmdAtMode(song, startAt, retry, false)
}

// playLocalSongCmdAt 从下载管理页起播：开启本地优先时首轮直接用本地文件，
// 关闭时走远程解析；重试一律回落远程。
func (m *Model) playLocalSongCmdAt(song store.Song, startAt time.Duration, retry int) tea.Cmd {
	return m.playSongCmdAtMode(song, startAt, retry, true)
}

func (m *Model) playSongCmdAtMode(song store.Song, startAt time.Duration, retry int, localOnly bool) tea.Cmd {
	if retry == 0 {
		m.cancelPlaybackRequest("superseded")
	} else {
		m.releasePlaybackResolver()
	}
	var request int
	m.withController(func(c *player.Controller) {
		request, song = c.BeginPlay(song, startAt, retry)
	})
	m.beginPlaybackRequest(song, request, retry, true)
	svc, quality := m.service(), m.quality
	preferLocal := retry == 0
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	resolveCtx, release := context.WithCancel(parent)
	m.resolveCancel = release
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(resolveCtx, 30*time.Second)
		defer cancel()
		if localOnly && preferLocal && svc.LocalFirstEnabled() {
			if stream, ok := svc.LocalStream(song); ok {
				return streamMsg{song: song, stream: stream, startAt: startAt, retry: retry, request: request}
			}
		}
		resolved, stream, err := svc.ResolveWithLocal(ctx, song, quality, preferLocal && !localOnly)
		return streamMsg{song: resolved, stream: stream, startAt: startAt, retry: retry, request: request, err: err}
	}
}

// Repair previously saved bare tracks after playback has started.
func (m *Model) playingTrackDetailsCmd(song store.Song) tea.Cmd {
	reader, ref := playerTrackDetailsReader(m.sources, song)
	if reader == nil {
		return nil
	}
	ctx := m.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		details := readPlayerTrackDetails(ctx, reader, ref)
		if details.ExternalID == "" || ctx.Err() != nil {
			return nil
		}
		return playingTrackDetailsMsg{songID: song.ID, details: details}
	}
}

func (m *Model) lyricsCmd(song store.Song) tea.Cmd {
	svc := m.service()
	song = store.NormalizeSong(song)
	m.lyricSelection = nil
	m.lyricGen++
	gen := m.lyricGen
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res := svc.Lyrics(ctx, song)
		return lyricMsg{
			songID:    song.ID,
			lines:     res.Lines,
			offsetMS:  res.OffsetMS,
			source:    res.Source,
			offsetKey: res.OffsetKey,
			bound:     res.Bound,
			degraded:  res.Degraded,
			warning:   res.Warning,
			gen:       gen,
		}
	}
}

func (m *Model) restoreQueueCmd() tea.Cmd {
	svc := m.service()
	return func() tea.Msg {
		q := svc.RestoreQueue()
		if !q.OK {
			return queueRestoredMsg{}
		}
		return queueRestoredMsg{songs: q.Songs, index: q.Index, position: q.Position}
	}
}

func (m *Model) startLoginCmd(srcID source.ID) tea.Cmd {
	svc := m.service()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		qr, err := svc.StartLogin(ctx, srcID)
		return qrMsg{source: srcID, qr: &qr, err: err}
	}
}

func pollLoginCmd(src source.Source, key string) tea.Cmd {
	return func() tea.Msg { return pollOnce(src, key) }
}

// pollLoginTick 等 2 秒再查一次状态，避免打满接口。
func pollLoginTick(src source.Source, key string) tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg {
		return pollOnce(src, key)
	})
}

func pollOnce(src source.Source, key string) tea.Msg {
	if src == nil {
		return qrPollMsg{err: fmt.Errorf("登录会话已失效，按 r 重新获取")}
	}
	if key == "" {
		return qrPollMsg{source: src.ID(), err: fmt.Errorf("二维码已失效，按 r 重新获取")}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	status, err := app.New(nil, nil, nil).PollLogin(ctx, src, key)
	return qrPollMsg{source: src.ID(), status: status, err: err}
}

// stripTracking 去掉登录链接里的跟踪参数，让二维码在矮终端里也放得下。
// 扫码只依赖 qrcode_key，这些参数仅用于网页端埋点。
func stripTracking(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	for _, key := range []string{"source", "spm_id_from", "from_spmid", "from_source", "chainId"} {
		q.Del(key)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// renderQR 把登录链接渲染成终端二维码。
//
// 与 musicfox 一样使用半块字符：白色模块画亮块、黑色模块留空，
// 对深色终端是正确极性（不是反色）；只留 1 模块静区，比库默认的 4 模块更小。
// 终端太矮时登录页会给「v 打开二维码图片」的 PNG 兜底。
func renderQR(content string) string {
	if strings.TrimSpace(content) == "" {
		return ""
	}
	qr, err := qrcode.New(content, qrcode.Low)
	if err != nil {
		return ""
	}
	qr.DisableBorder = true
	bits := qr.Bitmap()
	if len(bits) == 0 {
		return ""
	}
	const quiet = 1
	size := len(bits) + quiet*2
	at := func(x, y int) bool {
		x -= quiet
		y -= quiet
		if x < 0 || y < 0 || y >= len(bits) || x >= len(bits[y]) {
			return false
		}
		return bits[y][x]
	}

	var out strings.Builder
	for y := 0; y < size; y += 2 {
		for x := 0; x < size; x++ {
			out.WriteRune(qrHalfBlock(at(x, y), at(x, y+1)))
		}
		out.WriteByte('\n')
	}
	return out.String()
}

// writeQRCodePNG 把二维码写成图片，终端太矮时按 v 用系统查看器打开。
func writeQRCodePNG(content string, srcID source.ID) string {
	dir, err := config.CacheDir()
	if err != nil {
		return ""
	}
	name := "login-qr.png"
	if srcID != "" {
		name = "login-qr-" + string(srcID) + ".png"
	}
	path := filepath.Join(dir, name)
	if err := qrcode.WriteFile(content, qrcode.Medium, 256, path); err != nil {
		return ""
	}
	return path
}

var openExternalURL = openLocalFile

// bilibiliVideoURL 构造 B 站视频观看链接；多 P 附带 p 参数，当前曲目附带播放秒数 t。
func bilibiliVideoURL(song store.Song, positionSec int) (string, bool) {
	if source.ID(song.Source) != source.Bilibili {
		return "", false
	}
	bvid := strings.TrimSpace(song.RemoteID)
	if bvid == "" {
		return "", false
	}
	q := url.Values{}
	if song.Page > 1 {
		q.Set("p", fmt.Sprintf("%d", song.Page))
	}
	if positionSec > 0 {
		q.Set("t", fmt.Sprintf("%d", positionSec))
	}
	raw := "https://www.bilibili.com/video/" + url.PathEscape(bvid)
	if encoded := q.Encode(); encoded != "" {
		raw += "?" + encoded
	}
	return raw, true
}

func (m *Model) openBilibiliVideo(song store.Song) tea.Cmd {
	isCurrent := m.current != nil && m.current.ID == song.ID
	posSec := 0
	if isCurrent {
		posSec = int(m.clipPosition() / time.Second)
	}
	target, ok := bilibiliVideoURL(song, posSec)
	if !ok {
		m.setNotice("当前曲目不是 B 站视频", true)
		return nil
	}
	var pauseCmd tea.Cmd
	if isCurrent && (m.state == audio.StatePlaying || m.state == audio.StateBuffering) {
		if m.isDaemonClient() {
			pauseCmd = m.daemonRPCCmd("player.pause", nil, "")
		} else {
			pauseCmd = m.togglePlayback()
		}
	}
	if err := openExternalURL(target); err != nil {
		m.setNotice(fmt.Sprintf("打开 B 站视频失败：%v", err), true)
		return pauseCmd
	}
	m.setNotice("已在浏览器打开 B 站视频", false)
	return pauseCmd
}

func openLocalFile(path string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", path)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("打开失败：%w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// qrHalfBlock 与 musicfox/qrterminal 的默认映射一致：
// 白模块画亮块，黑模块留空；top/bottom 为 true 表示黑模块。
func qrHalfBlock(topBlack, bottomBlack bool) rune {
	switch {
	case topBlack && bottomBlack:
		return ' '
	case topBlack && !bottomBlack:
		return '▄'
	case !topBlack && bottomBlack:
		return '▀'
	default:
		return '█'
	}
}
