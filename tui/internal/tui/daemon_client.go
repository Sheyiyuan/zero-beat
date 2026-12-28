package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	corecontrol "github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	syncpkg "github.com/sheyiyuan/zero-beat/core/sync"
	"github.com/sheyiyuan/zero-beat/tui/internal/audio"
)

const (
	daemonRPCTimeout         = 10 * time.Second
	daemonProbeTimeout       = 1500 * time.Millisecond
	daemonQueuePageLimit     = 200
	daemonReconnectBackoff   = 500 * time.Millisecond
	daemonEventChannelBuffer = 64
)

var errCoreShuttingDown = errors.New("core shutting down")

// DaemonClient 是 TUI 薄客户端连接后台 zero daemon 的桥接层。
// 它负责：
//   - 通过 Unix socket 发起 JSON-RPC 调用（状态查询与播放/队列/设置控制）
//   - 在后台 goroutine 中订阅 zero daemon 的事件流（ReadEvents Follow），推送为 tea.Msg
//   - Detach（Close）时仅取消本地订阅并断开连接，绝不停止后台 zero daemon 播放
type DaemonClient struct {
	dir string

	// EnsureFunc 是 Reconnect 时用于确认或拉起后台核心的钩子；
	// 为 nil 时默认调用 corecontrol.EnsureDaemon，测试可注入 mock。
	EnsureFunc func(ctx context.Context, dir string, opts corecontrol.EnsureOptions) error
	// EnsureOpts 是 Reconnect 调用 EnsureDaemon 时透传的选项（如 --data-dir / --ws）。
	EnsureOpts corecontrol.EnsureOptions

	mu        sync.Mutex
	ctx       context.Context
	cancel    context.CancelFunc
	subCancel context.CancelFunc
	subGen    uint64
	events    chan tea.Msg
	started   bool
	closed    bool
}

// NewDaemonClient 创建指向指定数据目录 Unix socket 的后台核心客户端。
func NewDaemonClient(dir string) *DaemonClient {
	ctx, cancel := context.WithCancel(context.Background())
	return &DaemonClient{
		dir:    dir,
		ctx:    ctx,
		cancel: cancel,
		events: make(chan tea.Msg, daemonEventChannelBuffer),
	}
}

// Dir 返回客户端连接的数据目录。
func (c *DaemonClient) Dir() string {
	if c == nil {
		return ""
	}
	return c.dir
}

// Close 取消事件流订阅并释放本地连接；不会向 daemon 发送关闭请求。
func (c *DaemonClient) Close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	cancel := c.cancel
	subCancel := c.subCancel
	c.subCancel = nil
	c.started = false
	c.mu.Unlock()
	if subCancel != nil {
		subCancel()
	}
	if cancel != nil {
		cancel()
	}
}

// StartSubscribe 启动后台事件流订阅循环；若已在订阅或已关闭则返回 false。
func (c *DaemonClient) StartSubscribe(after string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	if c.started || c.closed {
		c.mu.Unlock()
		return false
	}
	c.started = true
	c.subGen++
	gen := c.subGen
	subCtx, subCancel := context.WithCancel(c.ctx)
	c.subCancel = subCancel
	c.mu.Unlock()

	go c.subscribeLoop(subCtx, gen, after)
	return true
}

func (c *DaemonClient) restartSubscribe(after string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return false
	}
	oldCancel := c.subCancel
	c.started = true
	c.subGen++
	gen := c.subGen
	subCtx, subCancel := context.WithCancel(c.ctx)
	c.subCancel = subCancel
	c.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	go c.subscribeLoop(subCtx, gen, after)
	return true
}

func (c *DaemonClient) finishSubscribe(gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.subGen == gen {
		c.started = false
		c.subCancel = nil
	}
}

func (c *DaemonClient) subscribeLoop(subCtx context.Context, gen uint64, after string) {
	defer c.finishSubscribe(gen)
	cursor := after
	for {
		if subCtx.Err() != nil {
			return
		}
		graceful := false
		shutdownReason := ""
		err := corecontrol.ReadEvents(subCtx, c.dir, cursor, true, func(batch corecontrol.EventBatch) error {
			if batch.Cursor != "" {
				cursor = batch.Cursor
			}
			if batch.Reset != "" {
				c.push(daemonResyncMsg{reason: batch.Reset})
				return nil
			}
			now := time.Now()
			for _, ev := range batch.Events {
				if ev.Type == corecontrol.EventCoreShuttingDown {
					var data struct {
						Reason string `json:"reason"`
					}
					_ = json.Unmarshal(ev.Data, &data)
					graceful = true
					shutdownReason = strings.TrimSpace(data.Reason)
					return errCoreShuttingDown
				}
				c.push(daemonEventMsg{event: ev, receivedAt: now})
			}
			return nil
		})
		if subCtx.Err() != nil {
			return
		}
		if graceful || errors.Is(err, errCoreShuttingDown) {
			c.push(daemonDisconnectedMsg{Graceful: true, Reason: shutdownReason})
			return
		}
		// 未收到 core.shutting_down 时流意外断开：探测 core.info 确认核心是否失联。
		probeCtx, probeCancel := context.WithTimeout(subCtx, daemonProbeTimeout)
		probeErr := c.Call(probeCtx, "core.info", nil, nil)
		probeCancel()
		if subCtx.Err() != nil {
			return
		}
		if probeErr != nil {
			discErr := err
			if discErr == nil {
				discErr = probeErr
			}
			c.push(daemonDisconnectedMsg{Graceful: false, Err: discErr})
			return
		}
		select {
		case <-subCtx.Done():
			return
		case <-time.After(daemonReconnectBackoff):
		}
		cursor = ""
		c.push(daemonResyncMsg{reason: "reconnected"})
	}
}

// Reconnect 确认或重启后台核心在线，重新拉取快照与队列并恢复事件订阅。
func (c *DaemonClient) Reconnect(ctx context.Context) error {
	_, err := c.reconnectWithSnapshot(ctx)
	return err
}

func (c *DaemonClient) reconnectWithSnapshot(ctx context.Context) (daemonSnapshotMsg, error) {
	if c == nil {
		return daemonSnapshotMsg{}, errors.New("daemon client is nil")
	}
	c.mu.Lock()
	closed := c.closed
	ensureFn := c.EnsureFunc
	ensureOpts := c.EnsureOpts
	c.mu.Unlock()
	if closed {
		return daemonSnapshotMsg{}, errors.New("daemon client is closed")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ensureFn == nil {
		ensureFn = corecontrol.EnsureDaemon
	}
	if err := ensureFn(ctx, c.dir, ensureOpts); err != nil {
		return daemonSnapshotMsg{}, err
	}
	snap := c.FetchSnapshot(ctx)
	if snap.err != nil {
		return snap, snap.err
	}
	c.restartSubscribe(snap.state.Cursor)
	return snap, nil
}

func (c *DaemonClient) push(msg tea.Msg) {
	select {
	case c.events <- msg:
	case <-c.ctx.Done():
	}
}

// Call 向 zero daemon 发送一次 JSON-RPC 请求并将结果反序列化到 out（可为 nil）。
func (c *DaemonClient) Call(ctx context.Context, method string, params any, out any) error {
	if c == nil {
		return errors.New("daemon client is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, daemonRPCTimeout)
		defer cancel()
	}
	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return fmt.Errorf("编码 RPC 参数 %s: %w", method, err)
		}
		rawParams = b
	}
	var resultRaw json.RawMessage
	err := corecontrol.CallRPC(ctx, c.dir, method, rawParams, func(reply json.RawMessage) error {
		var resp struct {
			Result json.RawMessage       `json:"result"`
			Error  *corecontrol.RPCError `json:"error"`
		}
		if err := json.Unmarshal(reply, &resp); err != nil {
			return err
		}
		if resp.Error != nil {
			return resp.Error
		}
		resultRaw = resp.Result
		return nil
	})
	if err != nil {
		return err
	}
	if out != nil && len(resultRaw) > 0 && string(resultRaw) != "null" {
		if err := json.Unmarshal(resultRaw, out); err != nil {
			return fmt.Errorf("解析 RPC 响应 %s: %w", method, err)
		}
	}
	return nil
}

// ---- Daemon RPC 数据结构与消息 ----

type daemonSongInfo struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	CustomTitle string `json:"custom_title,omitempty"`
	Artist      string `json:"artist"`
	Source      string `json:"source"`
}

type daemonQueueMeta struct {
	Length        int    `json:"length"`
	Index         int    `json:"index"`
	QueueRevision string `json:"queue_revision"`
}

type daemonPlayerState struct {
	Current    *daemonSongInfo `json:"current"`
	State      string          `json:"state"`
	PositionMS int64           `json:"position_ms"`
	DurationMS int64           `json:"duration_ms"`
	Mode       string          `json:"mode"`
	Volume     float64         `json:"volume"`
	Muted      bool            `json:"muted"`
	PlaylistID string          `json:"playlist_id"`
	Cursor     string          `json:"cursor"`
	Queue      daemonQueueMeta `json:"queue"`
}

type daemonQueueItem struct {
	Index int             `json:"index"`
	Track *daemonSongInfo `json:"track"`
}

type daemonQueuePage struct {
	Items         []daemonQueueItem `json:"items"`
	Offset        int               `json:"offset"`
	Limit         int               `json:"limit"`
	Total         int               `json:"total"`
	Index         int               `json:"index"`
	QueueRevision string            `json:"queue_revision"`
}

type daemonSettings struct {
	Volume     float64 `json:"volume"`
	Muted      bool    `json:"muted"`
	Quality    string  `json:"quality"`
	AutoGain   bool    `json:"auto_gain"`
	LocalFirst bool    `json:"local_first"`
	CompDB     float64 `json:"comp_db"`
	SongCompDB float64 `json:"song_comp_db"`
	SleepUntil *string `json:"sleep_until"`
}

type daemonSnapshotMsg struct {
	state     daemonPlayerState
	queue     []daemonSongInfo
	queueIdx  int
	queueRev  string
	settings  daemonSettings
	fetchedAt time.Time
	err       error
}

type daemonQueueMsg struct {
	items    []daemonSongInfo
	index    int
	queueRev string
	err      error
}

type daemonEventMsg struct {
	event      corecontrol.Event
	receivedAt time.Time
}

type daemonResyncMsg struct {
	reason string
}

type daemonRPCResultMsg struct {
	notice string
	err    error
}

type daemonDisconnectedMsg struct {
	Graceful bool
	Reason   string
	Err      error
}

type daemonReconnectedMsg struct {
	snapshot daemonSnapshotMsg
	err      error
}

// FetchSnapshot 拉取 player.state + player.queue + settings.get 作为 attach 初始快照。
func (c *DaemonClient) FetchSnapshot(ctx context.Context) daemonSnapshotMsg {
	fetchedAt := time.Now()
	var st daemonPlayerState
	if err := c.Call(ctx, "player.state", nil, &st); err != nil {
		return daemonSnapshotMsg{err: err}
	}
	qMsg := c.FetchQueue(ctx)
	if qMsg.err != nil {
		return daemonSnapshotMsg{err: qMsg.err}
	}
	var settings daemonSettings
	if err := c.Call(ctx, "settings.get", nil, &settings); err != nil {
		return daemonSnapshotMsg{err: err}
	}
	queueRev := qMsg.queueRev
	if queueRev == "" {
		queueRev = st.Queue.QueueRevision
	}
	return daemonSnapshotMsg{
		state:     st,
		queue:     qMsg.items,
		queueIdx:  qMsg.index,
		queueRev:  queueRev,
		settings:  settings,
		fetchedAt: fetchedAt,
	}
}

// FetchQueue 分页拉取完整播放队列。
func (c *DaemonClient) FetchQueue(ctx context.Context) daemonQueueMsg {
	var all []daemonSongInfo
	offset := 0
	queueIdx := -1
	queueRev := ""
	for {
		var page daemonQueuePage
		err := c.Call(ctx, "player.queue", map[string]int{
			"offset": offset,
			"limit":  daemonQueuePageLimit,
		}, &page)
		if err != nil {
			return daemonQueueMsg{err: err}
		}
		queueIdx = page.Index
		if page.QueueRevision != "" {
			queueRev = page.QueueRevision
		}
		for _, item := range page.Items {
			if item.Track != nil {
				all = append(all, *item.Track)
			}
		}
		if len(page.Items) == 0 || offset+len(page.Items) >= page.Total {
			break
		}
		offset += len(page.Items)
	}
	return daemonQueueMsg{
		items:    all,
		index:    queueIdx,
		queueRev: queueRev,
	}
}

// ---- Model 构造与附着入口 ----

// NewDaemonModel 构造连接后台 zero daemon 的薄客户端模型。
// 不初始化本地 audio.Engine、不启动本地 MPRIS、不获取单实例锁。
func NewDaemonModel(sources *source.Registry, st *store.Store, syncMgr *syncpkg.Manager, client *DaemonClient) *Model {
	m := New(sources, st, nil, syncMgr)
	m.AttachDaemon(client)
	return m
}

// AttachDaemon 将现有 Model 切换到连接指定 DaemonClient 的薄客户端模式。
func (m *Model) AttachDaemon(client *DaemonClient) {
	m.daemon = client
	dir := ""
	if client != nil {
		dir = client.Dir()
	}
	m.disconnectPolicy = LoadTUIConfig(dir).OnCoreDisconnect
}

func (m *Model) isDaemonClient() bool {
	return m.daemon != nil
}

func (m *Model) daemonFetchSnapshotCmd() tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		return client.FetchSnapshot(ctx)
	}
}

func (m *Model) daemonFetchQueueCmd() tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		return client.FetchQueue(ctx)
	}
}

func waitDaemonEventCmd(client *DaemonClient) tea.Cmd {
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		select {
		case msg := <-client.events:
			return msg
		case <-client.ctx.Done():
			return nil
		}
	}
}

func (m *Model) daemonRPCCmd(method string, params any, notice string) tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		err := client.Call(ctx, method, params, nil)
		return daemonRPCResultMsg{notice: notice, err: err}
	}
}

// ---- 状态同步与事件应用 ----

func parseDaemonPlaybackState(s string) audio.State {
	switch s {
	case "buffering":
		return audio.StateBuffering
	case "playing":
		return audio.StatePlaying
	case "paused":
		return audio.StatePaused
	case "ended":
		return audio.StateEnded
	case "failed":
		return audio.StateFailed
	default:
		return audio.StateIdle
	}
}

func parseDaemonPlayMode(s string) playMode {
	switch s {
	case "loop_one":
		return modeLoopOne
	case "shuffle":
		return modeShuffle
	case "ordered":
		return modeOrdered
	default:
		return modeListLoop
	}
}

func parseDaemonQuality(s string) source.Quality {
	switch s {
	case "high":
		return source.QualityHigh
	case "lossless":
		return source.QualityLossless
	default:
		return source.QualityAuto
	}
}

func (m *Model) resolveDaemonSong(info *daemonSongInfo) *store.Song {
	if info == nil || info.ID == "" {
		return nil
	}
	if m.store != nil {
		if song, err := m.store.Song(info.ID); err == nil {
			song = store.NormalizeSong(song)
			if song.Title == "" {
				song.Title = info.Title
			}
			if info.CustomTitle != "" {
				song.CustomTitle = info.CustomTitle
			}
			if song.Artist == "" {
				song.Artist = info.Artist
			}
			return &song
		}
	}
	for i := range m.queue {
		if m.queue[i].ID == info.ID {
			s := m.queue[i]
			if info.CustomTitle != "" || s.CustomTitle != "" {
				s.CustomTitle = info.CustomTitle
			}
			return &s
		}
	}
	s := store.Song{
		ID:          info.ID,
		Title:       info.Title,
		CustomTitle: info.CustomTitle,
		Artist:      info.Artist,
		Source:      info.Source,
	}
	return &s
}

func (m *Model) resolveDaemonQueue(items []daemonSongInfo) []store.Song {
	songs := make([]store.Song, 0, len(items))
	for i := range items {
		if s := m.resolveDaemonSong(&items[i]); s != nil {
			songs = append(songs, *s)
		}
	}
	return songs
}

func (m *Model) syncLyricIndex() {
	if len(m.lyricLines) == 0 {
		return
	}
	m.lyricIdx = lyrics.ActiveIndex(m.lyricLines, int(m.position/time.Millisecond))
	if m.lyricFollow {
		m.lyricFocus = m.lyricIdx
	}
}

func (m *Model) onDaemonTrackChanged(next *store.Song) tea.Cmd {
	prevID := ""
	if m.current != nil {
		prevID = m.current.ID
	}
	nextID := ""
	if next != nil {
		nextID = next.ID
	}
	m.current = next
	if prevID == nextID {
		return nil
	}
	if m.lyricBind != nil && m.lyricBind.song.ID != nextID {
		m.lyricBind = nil
	}
	m.clip = nil
	m.clipSongID = ""
	m.clipCache = store.Clip{}
	m.clearLyrics()
	if next == nil {
		return nil
	}
	return m.lyricsCmd(*next)
}

func (m *Model) applyDaemonSnapshot(msg daemonSnapshotMsg) tea.Cmd {
	if msg.err != nil {
		m.setError(msg.err)
		return nil
	}
	m.queue = m.resolveDaemonQueue(msg.queue)
	m.queueIdx = clampInt(msg.queueIdx, 0, max(0, len(m.queue)-1))
	if len(m.queue) == 0 {
		m.queueIdx = 0
	}
	if m.queueCursor >= len(m.queue) {
		m.queueCursor = max(0, len(m.queue)-1)
	}
	m.daemonQueueRev = msg.queueRev

	m.state = parseDaemonPlaybackState(msg.state.State)
	m.position = time.Duration(msg.state.PositionMS) * time.Millisecond
	m.duration = time.Duration(msg.state.DurationMS) * time.Millisecond
	m.daemonPosBase = m.position
	if !msg.fetchedAt.IsZero() {
		m.daemonPosAt = msg.fetchedAt
	} else {
		m.daemonPosAt = time.Now()
	}
	m.mode = parseDaemonPlayMode(msg.state.Mode)
	m.volume = msg.state.Volume
	m.muted = msg.state.Muted
	m.playingPlaylistID = msg.state.PlaylistID
	m.awaitingStream = m.state == audio.StateBuffering

	m.quality = parseDaemonQuality(msg.settings.Quality)
	m.autoGain = msg.settings.AutoGain
	m.localFirst = msg.settings.LocalFirst
	m.compDB = msg.settings.CompDB
	m.songCompDB = msg.settings.SongCompDB
	if msg.settings.SleepUntil != nil && strings.TrimSpace(*msg.settings.SleepUntil) != "" {
		if t, err := time.Parse(time.RFC3339Nano, *msg.settings.SleepUntil); err == nil {
			m.sleepUntil = t
		}
	} else {
		m.sleepUntil = time.Time{}
	}

	var cmds []tea.Cmd
	if cmd := m.onDaemonTrackChanged(m.resolveDaemonSong(msg.state.Current)); cmd != nil {
		cmds = append(cmds, cmd)
	}
	m.syncLyricIndex()

	if m.daemon != nil && m.daemon.StartSubscribe(msg.state.Cursor) {
		cmds = append(cmds, waitDaemonEventCmd(m.daemon))
	}
	return tea.Batch(cmds...)
}

func (m *Model) applyDaemonQueue(msg daemonQueueMsg) tea.Cmd {
	if msg.err != nil {
		return nil
	}
	m.queue = m.resolveDaemonQueue(msg.items)
	if len(m.queue) == 0 {
		m.queueIdx = 0
		m.queueCursor = 0
	} else {
		m.queueIdx = clampInt(msg.index, 0, len(m.queue)-1)
		m.queueCursor = clampInt(m.queueCursor, 0, len(m.queue)-1)
	}
	if msg.queueRev != "" {
		m.daemonQueueRev = msg.queueRev
	}
	return nil
}

func (m *Model) applyDaemonEvent(msg daemonEventMsg) tea.Cmd {
	ev := msg.event
	now := msg.receivedAt
	if now.IsZero() {
		now = time.Now()
	}

	switch ev.Type {
	case "playback.track":
		var data struct {
			Track      *daemonSongInfo `json:"track"`
			PlaylistID string          `json:"playlist_id"`
			DurationMS int64           `json:"duration_ms"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			return nil
		}
		m.playingPlaylistID = data.PlaylistID
		if data.DurationMS >= 0 {
			m.duration = time.Duration(data.DurationMS) * time.Millisecond
		}
		m.position = 0
		m.daemonPosBase = 0
		m.daemonPosAt = now
		return m.onDaemonTrackChanged(m.resolveDaemonSong(data.Track))

	case "playback.state":
		var data struct {
			State      string          `json:"state"`
			PositionMS int64           `json:"position_ms"`
			DurationMS int64           `json:"duration_ms"`
			Track      *daemonSongInfo `json:"track"`
			PlaylistID string          `json:"playlist_id"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			return nil
		}
		m.state = parseDaemonPlaybackState(data.State)
		m.awaitingStream = m.state == audio.StateBuffering
		m.position = time.Duration(maxInt64(0, data.PositionMS)) * time.Millisecond
		if data.DurationMS >= 0 {
			m.duration = time.Duration(data.DurationMS) * time.Millisecond
		}
		m.daemonPosBase = m.position
		m.daemonPosAt = now
		m.playingPlaylistID = data.PlaylistID
		cmd := m.onDaemonTrackChanged(m.resolveDaemonSong(data.Track))
		m.syncLyricIndex()
		return cmd

	case corecontrol.EventPlaybackSeeked:
		var data struct {
			Track      *daemonSongInfo `json:"track"`
			PositionMS int64           `json:"position_ms"`
			DurationMS int64           `json:"duration_ms"`
			State      string          `json:"state"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			return nil
		}
		m.position = time.Duration(maxInt64(0, data.PositionMS)) * time.Millisecond
		m.daemonPosBase = m.position
		m.daemonPosAt = now
		if data.DurationMS > 0 {
			m.duration = time.Duration(data.DurationMS) * time.Millisecond
		}
		if data.State != "" {
			m.state = parseDaemonPlaybackState(data.State)
			m.awaitingStream = m.state == audio.StateBuffering
		}
		cmd := m.onDaemonTrackChanged(m.resolveDaemonSong(data.Track))
		m.syncLyricIndex()
		return cmd

	case "queue.updated":
		var data struct {
			Length        int    `json:"length"`
			Index         int    `json:"index"`
			QueueRevision string `json:"queue_revision"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			return nil
		}
		if data.QueueRevision != "" {
			m.daemonQueueRev = data.QueueRevision
		}
		if data.Length == 0 {
			m.queue = nil
			m.queueIdx = 0
			m.queueCursor = 0
			return nil
		}
		if data.Index >= 0 {
			m.queueIdx = data.Index
		}
		return m.daemonFetchQueueCmd()

	case "playback.mode":
		var data struct {
			Mode string `json:"mode"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			return nil
		}
		if data.Mode != "" {
			m.mode = parseDaemonPlayMode(data.Mode)
		}
		return nil

	case "playback.settings":
		var data struct {
			Changes map[string]json.RawMessage `json:"changes"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			return nil
		}
		m.applyDaemonSettingsChanges(data.Changes)
		return nil

	case "active_playlist_changed":
		var data struct {
			PlaylistID string `json:"playlist_id"`
		}
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			return nil
		}
		m.playingPlaylistID = data.PlaylistID
		return nil

	case "library.changed":
		m.refreshStoredAliases()
		return m.loadLocalPlaylistsCmd()
	}
	return nil
}

func (m *Model) applyDaemonSettingsChanges(changes map[string]json.RawMessage) {
	for k, raw := range changes {
		switch k {
		case "volume":
			var v float64
			if json.Unmarshal(raw, &v) == nil {
				m.volume = clamp01(v)
			}
		case "muted":
			var v bool
			if json.Unmarshal(raw, &v) == nil {
				m.muted = v
			}
		case "quality":
			var v string
			if json.Unmarshal(raw, &v) == nil {
				m.quality = parseDaemonQuality(v)
			}
		case "auto_gain":
			var v bool
			if json.Unmarshal(raw, &v) == nil {
				m.autoGain = v
			}
		case "local_first":
			var v bool
			if json.Unmarshal(raw, &v) == nil {
				m.localFirst = v
			}
		case "comp_db":
			var v float64
			if json.Unmarshal(raw, &v) == nil {
				m.compDB = v
			}
		case "song_comp_db":
			var v float64
			if json.Unmarshal(raw, &v) == nil {
				m.songCompDB = v
			}
		case "sleep_until":
			var v *string
			if json.Unmarshal(raw, &v) == nil {
				if v == nil || strings.TrimSpace(*v) == "" {
					m.sleepUntil = time.Time{}
				} else if t, err := time.Parse(time.RFC3339Nano, *v); err == nil {
					m.sleepUntil = t
				}
			}
		}
	}
}

// daemonLivePosition 返回薄客户端按本地时钟平滑插值后的当前播放位置。
func (m *Model) daemonLivePosition() time.Duration {
	if m.daemonDisconnected || m.state != audio.StatePlaying || m.daemonPosAt.IsZero() {
		return m.position
	}
	pos := m.daemonPosBase + time.Since(m.daemonPosAt)
	if pos < 0 {
		pos = 0
	}
	if m.duration > 0 && pos > m.duration {
		pos = m.duration
	}
	return pos
}

func (m *Model) tickDaemonPosition() {
	if m.daemonDisconnected {
		return
	}
	if m.state == audio.StatePlaying && !m.daemonPosAt.IsZero() {
		m.position = m.daemonLivePosition()
	}
}

// ---- 核心断开策略与冻结重连弹窗 ----

func (m *Model) shouldQuitOnDisconnect(graceful bool) bool {
	switch ParseCoreDisconnectPolicy(string(m.disconnectPolicy)) {
	case DisconnectQuit:
		return true
	case DisconnectPrompt:
		return false
	default:
		return graceful
	}
}

func formatDisconnectReason(msg daemonDisconnectedMsg) string {
	switch strings.ToLower(strings.TrimSpace(msg.Reason)) {
	case "rpc":
		return "收到核心关闭指令（core.shutdown）"
	case "tray":
		return "已通过系统托盘退出核心"
	case "signal":
		return "后台核心收到系统退出信号"
	}
	if r := strings.TrimSpace(msg.Reason); r != "" {
		return r
	}
	if msg.Err != nil {
		return msg.Err.Error()
	}
	if msg.Graceful {
		return "后台核心已主动退出"
	}
	return "无法连接到后台核心进程"
}

func (m *Model) handleDaemonDisconnected(msg daemonDisconnectedMsg) (tea.Model, tea.Cmd) {
	if m.shouldQuitOnDisconnect(msg.Graceful) {
		m.shutdown()
		return m, tea.Quit
	}
	m.daemonDisconnected = true
	m.daemonDisconnectGraceful = msg.Graceful
	m.daemonDisconnectReason = formatDisconnectReason(msg)
	m.daemonDisconnectCursor = 0
	m.daemonReconnecting = false
	m.daemonReconnectErr = ""
	return m, nil
}

func (m *Model) daemonReconnectCmd() tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		snap, err := client.reconnectWithSnapshot(ctx)
		return daemonReconnectedMsg{snapshot: snap, err: err}
	}
}

func (m *Model) startDaemonReconnect() (tea.Model, tea.Cmd) {
	if m.daemonReconnecting {
		return m, nil
	}
	m.daemonReconnecting = true
	m.daemonReconnectErr = ""
	return m, m.daemonReconnectCmd()
}

func (m *Model) handleDaemonReconnected(msg daemonReconnectedMsg) (tea.Model, tea.Cmd) {
	m.daemonReconnecting = false
	if msg.err != nil {
		m.daemonReconnectErr = msg.err.Error()
		return m, nil
	}
	m.daemonDisconnected = false
	m.daemonDisconnectGraceful = false
	m.daemonDisconnectReason = ""
	m.daemonDisconnectCursor = 0
	m.daemonReconnectErr = ""
	m.setNotice("已重新连接后台核心", false)

	var cmds []tea.Cmd
	if cmd := m.applyDaemonSnapshot(msg.snapshot); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if m.daemon != nil {
		cmds = append(cmds, waitDaemonEventCmd(m.daemon))
	}
	return m, tea.Batch(cmds...)
}

func (m *Model) handleDaemonDisconnectKey(key tea.Key) (tea.Model, tea.Cmd) {
	switch {
	case isCtrl(key, 'c'), key.Code == tea.KeyEscape, isKey(key, "q"), isKey(key, "Q"):
		m.shutdown()
		return m, tea.Quit
	}
	if m.daemonReconnecting {
		return m, nil
	}
	switch {
	case key.Code == tea.KeyUp, isKey(key, "k"):
		if m.daemonDisconnectCursor > 0 {
			m.daemonDisconnectCursor--
		} else {
			m.daemonDisconnectCursor = 1
		}
	case key.Code == tea.KeyDown, isKey(key, "j"):
		if m.daemonDisconnectCursor < 1 {
			m.daemonDisconnectCursor++
		} else {
			m.daemonDisconnectCursor = 0
		}
	case key.Code == tea.KeyTab:
		m.daemonDisconnectCursor = (m.daemonDisconnectCursor + 1) % 2
	case isKey(key, "r"), isKey(key, "R"):
		return m.startDaemonReconnect()
	case key.Code == tea.KeyEnter:
		if m.daemonDisconnectCursor == 0 {
			return m.startDaemonReconnect()
		}
		m.shutdown()
		return m, tea.Quit
	}
	return m, nil
}

func (m *Model) daemonDisconnectLines() []string {
	width := m.width - 4
	if width > 58 {
		width = 58
	}
	if width < 28 {
		width = max(16, m.width-2)
	}
	inner := width - 2
	textW := max(8, inner-2)

	title := "核心连接已断开"
	summary := "与后台核心的连接已断开，当前页面已冻结。"
	if m.daemonDisconnectGraceful {
		title = "核心已关闭"
		summary = "后台核心已关闭，当前页面已冻结。"
	}

	var rows []string
	if m.daemonReconnecting {
		rows = append(rows, st.warn.Render("正在重启核心..."))
		rows = append(rows, st.dim.Render("请稍候，重连成功后将自动恢复界面"))
	} else {
		rows = append(rows, st.text.Render(truncate(summary, textW)))
		if m.daemonDisconnectReason != "" {
			wrapped := wrapText("原因："+m.daemonDisconnectReason, textW)
			for i, line := range wrapped {
				if i >= 2 {
					break
				}
				rows = append(rows, st.muted.Render(line))
			}
		}
		if m.daemonReconnectErr != "" {
			wrapped := wrapText("重连失败："+m.daemonReconnectErr, textW)
			for i, line := range wrapped {
				if i >= 2 {
					break
				}
				rows = append(rows, st.err.Render(line))
			}
		}
	}

	rows = append(rows, "")

	options := []struct {
		label string
		hint  string
	}{
		{label: "重启核心并重连", hint: "r"},
		{label: "关闭窗口", hint: "q / Esc"},
	}
	for i, opt := range options {
		prefix := "  "
		if i == m.daemonDisconnectCursor && !m.daemonReconnecting {
			prefix = "▸ "
		}
		text := fmt.Sprintf("%s%s  (%s)", prefix, opt.label, opt.hint)
		switch {
		case m.daemonReconnecting && i == 0:
			rows = append(rows, st.dim.Render(truncate("  正在重启核心...", textW)))
		case i == m.daemonDisconnectCursor && !m.daemonReconnecting:
			rows = append(rows, st.selected.Render(padRight(truncate(text, inner-1), inner-1)))
		default:
			rows = append(rows, st.text.Render(truncate(text, textW)))
		}
	}

	rows = append(rows, "")
	if m.daemonReconnecting {
		rows = append(rows, st.dim.Render(truncate("q / Esc / Ctrl+C 关闭窗口", textW)))
	} else {
		rows = append(rows, st.dim.Render(truncate("↑/↓ / j/k / Tab 切换 · Enter 确认", textW)))
	}

	out := []string{boxTop(title, width)}
	for _, line := range rows {
		out = append(out, boxLine(line, inner))
	}
	out = append(out, boxBottom(width))
	return out
}

// ---- Daemon 模式的播放与队列 RPC 命令封装 ----

func daemonTrackRefParam(song store.Song) map[string]any {
	song = store.NormalizeSong(song)
	return map[string]any{
		"source":      song.Source,
		"external_id": song.ExternalID(),
		"page":        max(1, song.Page),
		"cid":         strconv.FormatInt(song.CID, 10),
	}
}

func (m *Model) daemonSongParam(song store.Song) map[string]any {
	song = m.ensureStored(song)
	if song.ID != "" && m.store != nil {
		return map[string]any{"song_id": song.ID}
	}
	if song.Source != "" && song.ExternalID() != "" {
		return map[string]any{"track_ref": daemonTrackRefParam(song)}
	}
	return map[string]any{"song_id": song.ID}
}

func (m *Model) daemonPlaySong(song store.Song, startAt time.Duration) tea.Cmd {
	params := m.daemonSongParam(song)
	if startAt > 0 {
		params["start_at_ms"] = startAt.Milliseconds()
	}
	return m.daemonRPCCmd("player.play", params, "")
}

func (m *Model) daemonPlayQueueIndex(idx int) tea.Cmd {
	if idx < 0 || idx >= len(m.queue) {
		return nil
	}
	m.queueCursor = idx
	if m.daemonQueueRev != "" {
		return m.daemonRPCCmd("player.play", map[string]any{
			"queue_index":    idx,
			"queue_revision": m.daemonQueueRev,
		}, "")
	}
	return m.daemonPlaySong(m.queue[idx], 0)
}

func (m *Model) daemonPlayBatch(action, playlistID string, songs []store.Song, startIdx int, notice string) tea.Cmd {
	if playlistID != "" && startIdx == 0 && action == "play" {
		return m.daemonRPCCmd("library.batch", map[string]any{
			"action":      "play",
			"playlist_id": playlistID,
		}, notice)
	}
	if len(songs) == 0 {
		return nil
	}
	ordered := make([]store.Song, 0, len(songs))
	if startIdx > 0 && startIdx < len(songs) {
		ordered = append(ordered, songs[startIdx:]...)
		ordered = append(ordered, songs[:startIdx]...)
	} else {
		ordered = append(ordered, songs...)
	}
	ids := make([]string, 0, len(ordered))
	for _, s := range ordered {
		s = m.ensureStored(s)
		if s.ID != "" {
			ids = append(ids, s.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return m.daemonRPCCmd("library.batch", map[string]any{
		"action":   action,
		"song_ids": ids,
	}, notice)
}

func (m *Model) daemonSeek(position time.Duration, absolute bool, notice string) tea.Cmd {
	target := position
	if !absolute {
		target = m.daemonLivePosition() + position
	}
	if target < 0 {
		target = 0
	}
	if m.duration > 0 && target > m.duration {
		target = m.duration
	}
	m.position = target
	m.daemonPosBase = target
	m.daemonPosAt = time.Now()
	m.syncLyricIndex()
	return m.daemonRPCCmd("player.seek", map[string]any{
		"position_ms": target.Milliseconds(),
	}, notice)
}

func (m *Model) daemonSetSetting(key string, value any, notice string) tea.Cmd {
	return m.daemonRPCCmd("settings.set", map[string]any{
		"key":   key,
		"value": value,
	}, notice)
}

func (m *Model) daemonCycleSleep() tea.Cmd {
	slots := []int{0, 15, 30, 60, 120}
	m.sleepSlot = (m.sleepSlot + 1) % len(slots)
	mins := slots[m.sleepSlot]
	notice := "睡眠定时已关闭"
	if mins > 0 {
		notice = fmt.Sprintf("睡眠定时：%d 分钟后暂停", mins)
	}
	return m.daemonSetSetting("sleep_minutes", mins, notice)
}

type daemonSearchCandidate struct {
	Track rpcLibraryTrack `json:"track"`
	VIP   bool            `json:"vip"`
}

type daemonSearchQueryResult struct {
	Kind       string                  `json:"kind,omitempty"`
	Entries    []contentBrowseEntry    `json:"entries,omitempty"`
	HasMore    bool                    `json:"has_more,omitempty"`
	Candidates []daemonSearchCandidate `json:"candidates,omitempty"`
	Page       int                     `json:"page,omitempty"`
	Pages      int                     `json:"pages,omitempty"`
	Warning    string                  `json:"warning,omitempty"`
}

// ImportBrowse 通过 daemon RPC library.import_browse 将可导入的浏览页面加入曲库。
func (c *DaemonClient) ImportBrowse(ctx context.Context, ref source.BrowseRef, title string) (rpcLibraryPlaylist, error) {
	params := map[string]any{
		"browse_ref": publicBrowseRef(ref),
	}
	if t := strings.TrimSpace(title); t != "" {
		params["title"] = t
	}
	var out rpcLibraryPlaylist
	err := c.Call(ctx, "library.import_browse", params, &out)
	return out, err
}

// StartFM 通过 daemon RPC player.fm 开启指定音源（或默认音源）的私人漫游 FM。
func (c *DaemonClient) StartFM(ctx context.Context, src source.ID) error {
	params := map[string]any{}
	if src != "" {
		params["source"] = string(src)
	}
	return c.Call(ctx, "player.fm", params, nil)
}

// SearchQuery 通过 daemon RPC search.query 执行常规或按类型（track/radio/program）的在线搜索。
func (c *DaemonClient) SearchQuery(ctx context.Context, query string, src source.ID, kind source.SearchKind, page int) (daemonSearchQueryResult, error) {
	params := map[string]any{
		"query": strings.TrimSpace(query),
		"page":  max(1, page),
	}
	if src != "" {
		params["source"] = string(src)
	}
	if parsed := source.ParseSearchKind(string(kind)); kind != "" {
		params["kind"] = string(parsed)
	}
	var out daemonSearchQueryResult
	err := c.Call(ctx, "search.query", params, &out)
	return out, err
}

func (m *Model) daemonSetAliasCmd(songID, customTitle string) tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		err := client.Call(ctx, "library.alias.set", map[string]any{
			"song_id":      songID,
			"custom_title": customTitle,
		}, nil)
		return aliasSavedMsg{
			songID:      songID,
			customTitle: customTitle,
			err:         err,
		}
	}
}

func (m *Model) daemonReloadAuthCmd() tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		_ = client.Call(ctx, corecontrol.MethodAuthReload, nil, nil)
		return nil
	}
}

func (m *Model) daemonStartFM(src source.ID) tea.Cmd {
	params := map[string]any{}
	if src != "" {
		params["source"] = string(src)
	}
	return m.daemonRPCCmd("player.fm", params, "已开启私人漫游 FM")
}

func (m *Model) daemonImportBrowse(ref source.BrowseRef, title string) tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		imported, err := client.ImportBrowse(ctx, ref, title)
		return browseImportMsg{
			title: imported.Title,
			playlist: store.Playlist{
				ID:       imported.ID,
				Title:    imported.Title,
				Kind:     imported.Kind,
				Source:   imported.Source,
				RemoteID: imported.RemoteID,
				Count:    imported.Count,
			},
			err: err,
		}
	}
}

func clampFloat(v, low, high float64) float64 {
	return math.Max(low, math.Min(high, v))
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
