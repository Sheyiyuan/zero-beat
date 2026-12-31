package tui

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"reflect"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type tickMsg struct{}

type engineEventMsg struct{ ev media.Event }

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
	items         []downloadItem
	downloadedIDs map[string]bool
	tasks         []daemonDownloadTask
	hasTasks      bool
	err           error
}

type downloadedSetMsg struct {
	ids map[string]bool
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

const (
	defaultTickInterval = 250 * time.Millisecond
	yrcTickInterval     = 75 * time.Millisecond
	marqueeTickInterval = 250 * time.Millisecond
)

func tickCmd() tea.Cmd {
	return tickCmdWith(defaultTickInterval)
}

func tickCmdWith(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *Model) hasYRCLyrics() bool {
	for i := range m.lyricLines {
		if len(m.lyricLines[i].Words) > 0 {
			return true
		}
	}
	return false
}

func (m *Model) tickInterval() time.Duration {
	if m.state == media.StatePlaying && m.hasYRCLyrics() {
		return yrcTickInterval
	}
	return defaultTickInterval
}

func (m *Model) nextTickCmd() tea.Cmd {
	return tickCmdWith(m.tickInterval())
}

// loadDownloadedSetCmd 异步加载已下载有效曲目 ID 集合，避免渲染阶段逐行碰磁盘。
func (m *Model) loadDownloadedSetCmd() tea.Cmd {
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
			defer cancel()
			list, err := client.DownloadList(ctx)
			if err != nil {
				return nil
			}
			ids := make(map[string]bool, len(list.DownloadedSongIDs))
			for _, id := range list.DownloadedSongIDs {
				if id != "" {
					ids[id] = true
				}
			}
			return downloadedSetMsg{ids: ids}
		}
	}
	if m.store == nil {
		return nil
	}
	svc := m.service()
	return func() tea.Msg {
		entries, err := svc.Downloads()
		if err != nil {
			return nil
		}
		ids := make(map[string]bool, len(entries))
		for _, entry := range entries {
			if entry.Download.SongID == "" {
				continue
			}
			if info, serr := os.Stat(entry.Download.Path); serr == nil && !info.IsDir() && info.Size() > 0 {
				ids[entry.Download.SongID] = true
			}
		}
		return downloadedSetMsg{ids: ids}
	}
}

// waitEngineCmd 把引擎事件桥接成 tea.Msg；每处理一次都要重新挂上。
func waitEngineCmd(events <-chan media.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-events
		if !ok {
			return nil
		}
		return engineEventMsg{ev: ev}
	}
}

func (m *Model) loadUsersCmd() tea.Cmd {
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			accts, err := client.AuthAccounts(ctx, true)
			return usersMsg{users: daemonAccountsToUsers(accts), err: err}
		}
	}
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
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			accts, err := client.AuthAccounts(ctx, false)
			return usersMsg{users: daemonAccountsToUsers(accts), err: err}
		}
	}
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
	if m.isDaemonClient() {
		return nil
	}
	svc := m.service()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		svc.RefreshSessions(ctx)
		return sessionsRefreshedMsg{}
	}
}

func (m *Model) loadPlaylistsCmd() tea.Cmd {
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			items, warnText, err := client.Playlists(ctx, true)
			var warn error
			if warnText != "" {
				warn = fmt.Errorf("%s", warnText)
			}
			return playlistsMsg{items: items, warn: warn, err: err}
		}
	}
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
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			items, err := client.RemotePlaylists(ctx, string(srcID), false)
			return foldersMsg{source: srcID, items: items, err: err}
		}
	}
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
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
			defer cancel()
			items, warnText, err := client.Playlists(ctx, false)
			var warn error
			if warnText != "" {
				warn = fmt.Errorf("%s", warnText)
			}
			return playlistsMsg{items: items, warn: warn, err: err}
		}
	}
	svc := m.service()
	return func() tea.Msg {
		items, warn, err := svc.LocalPlaylists()
		return playlistsMsg{items: items, warn: warn, err: err}
	}
}

func (m *Model) loadSongsCmd(force bool) tea.Cmd {
	if m.historySelected {
		return m.loadHistoryCmd(false)
	}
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
	_, ok := source.AsPagedPlaylistReader(src)
	return ok
}

func (m *Model) loadSongsCmdFor(p store.Playlist, force bool) tea.Cmd {
	m.remoteSyncGen++
	m.remoteSyncProgress = nil
	gen := m.remoteSyncGen
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			items, err := client.PlaylistSongs(ctx, p.ID, force)
			return songsMsg{playlistID: p.ID, items: items, syncGen: gen, err: err}
		}
	}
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
	if m.isDaemonClient() {
		return nil
	}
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
	filter, kind := m.searchSource, m.activeSearchKind()
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			res, err := client.SearchQuery(ctx, keyword, filter, kind, page)
			return daemonSearchResultToMsg(keyword, page, filter, kind, res, err)
		}
	}
	svc := m.service()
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
	m.releasePlaybackResolver()
	var request int
	m.withController(func(c *player.Controller) {
		request, song = c.BeginPlay(song, startAt, retry)
	})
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

// Keep optional metadata lookup shorter than the shared command deadline.
const playerTrackLookupTimeout = 2 * time.Second

func playerTrackDetailsReader(sources *source.Registry, song store.Song) (source.TrackReader, source.Ref) {
	ref := app.RefFromSong(store.NormalizeSong(song))
	if ref.ExternalID == "" || (song.Title != "" && song.Artist != "" && song.Duration > 0) {
		return nil, ref
	}
	reader, ok := source.AsTrackReader(sources.Get(ref.Source))
	if !ok {
		return nil, ref
	}
	return reader, ref
}

func readPlayerTrackDetails(parent context.Context, reader source.TrackReader, ref source.Ref) source.Track {
	ctx, cancel := context.WithTimeout(parent, playerTrackLookupTimeout)
	defer cancel()
	if ctx.Err() != nil {
		return source.Track{}
	}
	// The provider may be waiting on an HTTP call which does not use ctx.
	// Allow the caller to proceed without details when that lasts too long.
	done := make(chan source.Track, 1)
	go func() {
		track, err := reader.Track(ctx, ref)
		if err != nil {
			track = source.Track{}
		}
		done <- track
	}()
	select {
	case track := <-done:
		if ctx.Err() == nil {
			return track
		}
	case <-ctx.Done():
	}
	return source.Track{}
}

func mergeMissingTrackDetails(song store.Song, track source.Track) store.Song {
	ref := app.RefFromSong(song)
	if track.Key() != ref.Key() || (ref.CID > 0 && track.CID > 0 && ref.CID != track.CID) {
		return song
	}
	if len(song.Extra) == 0 {
		song.Extra = source.CloneExtra(track.Extra)
	}
	if song.Duration > 0 {
		track.Duration = song.Duration
	}
	return app.MergeResolved(song, source.Track{
		CID: cmp.Or(song.CID, track.CID), Title: cmp.Or(song.Title, track.Title),
		Artist: cmp.Or(song.Artist, track.Artist), Album: cmp.Or(song.Album, track.Album),
		Duration: track.Duration, Cover: cmp.Or(song.Cover, track.Cover),
	})
}

func playerTrackFromSong(song store.Song) source.Track {
	return source.Track{
		Source: source.ID(song.Source), ExternalID: song.ExternalID(), Page: song.Page,
		CID: song.CID, Extra: song.Extra, Title: song.Title, Artist: song.Artist, Album: song.Album,
		Duration: song.Duration, Cover: song.Cover,
	}
}

func (m *Model) fillPlayerTrackDetails(song store.Song, track source.Track) store.Song {
	persisted := song
	if m.store != nil {
		if stored, err := m.store.Song(song.ID); err == nil {
			persisted = stored
		}
	}
	base := mergeMissingTrackDetails(persisted, playerTrackFromSong(song))
	updated := mergeMissingTrackDetails(base, track)
	if !reflect.DeepEqual(updated, persisted) {
		updated = m.ensureStored(updated)
	}
	if reflect.DeepEqual(updated, song) {
		return song
	}
	track = playerTrackFromSong(updated)
	for i := range m.queue {
		if m.queue[i].ID == updated.ID {
			m.queue[i] = mergeMissingTrackDetails(m.queue[i], track)
		}
	}
	for i := range m.shuffleBase {
		if m.shuffleBase[i].ID == updated.ID {
			m.shuffleBase[i] = mergeMissingTrackDetails(m.shuffleBase[i], track)
		}
	}
	if m.current != nil && m.current.ID == updated.ID {
		current := mergeMissingTrackDetails(*m.current, track)
		m.current = &current
		if m.duration == 0 && current.Duration > 0 {
			m.duration = time.Duration(current.Duration) * time.Second
		}
	}
	return updated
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
	song = store.NormalizeSong(song)
	m.lyricSelection = nil
	m.lyricGen++
	gen := m.lyricGen
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			res, err := client.Lyrics(ctx, song, false)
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
				err:       err,
			}
		}
	}
	svc := m.service()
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
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			res, err := client.AuthLoginStart(ctx, string(srcID), "qr")
			return qrMsg{source: srcID, qr: &source.QRCode{Key: res.Key, URL: res.URL}, err: err}
		}
	}
	svc := m.service()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		qr, err := svc.StartLogin(ctx, srcID)
		return qrMsg{source: srcID, qr: &qr, err: err}
	}
}

func (m *Model) pollLoginForSourceCmd(srcID source.ID, key string) tea.Cmd {
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg { return daemonPollLoginOnce(client, srcID, key) }
	}
	if m.sources == nil {
		return pollLoginCmd(nil, key)
	}
	return pollLoginCmd(m.sources.Get(srcID), key)
}

func (m *Model) pollLoginForSourceTick(srcID source.ID, key string) tea.Cmd {
	if m.isDaemonClient() {
		client := m.daemon
		return tea.Tick(2*time.Second, func(time.Time) tea.Msg {
			return daemonPollLoginOnce(client, srcID, key)
		})
	}
	if m.sources == nil {
		return pollLoginTick(nil, key)
	}
	return pollLoginTick(m.sources.Get(srcID), key)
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
