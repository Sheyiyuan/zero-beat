package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	corecontrol "github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	syncpkg "github.com/sheyiyuan/zero-beat/core/sync"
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
	ID            string         `json:"id"`
	Title         string         `json:"title"`
	CustomTitle   string         `json:"custom_title,omitempty"`
	OriginalTitle string         `json:"original_title,omitempty"`
	Artist        string         `json:"artist"`
	Album         string         `json:"album,omitempty"`
	Duration      int            `json:"duration,omitempty"`
	Cover         string         `json:"cover,omitempty"`
	Source        string         `json:"source"`
	RemoteID      string         `json:"remote_id,omitempty"`
	Page          int            `json:"page,omitempty"`
	CID           int64          `json:"cid,omitempty"`
	Extra         map[string]any `json:"extra,omitempty"`
	PartCount     int            `json:"part_count,omitempty"`
}

type daemonQueueMeta struct {
	Length        int    `json:"length"`
	Index         int    `json:"index"`
	QueueRevision string `json:"queue_revision"`
}

type daemonPlayerState struct {
	Current              *daemonSongInfo `json:"current"`
	State                string          `json:"state"`
	PositionMS           int64           `json:"position_ms"`
	DurationMS           int64           `json:"duration_ms"`
	Mode                 string          `json:"mode"`
	Volume               float64         `json:"volume"`
	Speed                float64         `json:"speed"`
	Muted                bool            `json:"muted"`
	DesktopNotifications *bool           `json:"desktop_notifications,omitempty"`
	NotifySound          *bool           `json:"notify_sound,omitempty"`
	NotifyPetBubble      *bool           `json:"notify_pet_bubble,omitempty"`
	NotifyMusicCard      *bool           `json:"notify_music_card,omitempty"`
	PlaylistID           string          `json:"playlist_id"`
	FMSource             string          `json:"fm_source"`
	Cursor               string          `json:"cursor"`
	Queue                daemonQueueMeta `json:"queue"`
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
	Volume               float64 `json:"volume"`
	Speed                float64 `json:"speed"`
	Muted                bool    `json:"muted"`
	Quality              string  `json:"quality"`
	AutoGain             bool    `json:"auto_gain"`
	AutoGainSupported    *bool   `json:"auto_gain_supported,omitempty"`
	LocalFirst           bool    `json:"local_first"`
	DesktopNotifications bool    `json:"desktop_notifications"`
	NotifySound          bool    `json:"notify_sound"`
	NotifyPetBubble      *bool   `json:"notify_pet_bubble,omitempty"`
	NotifyMusicCard      *bool   `json:"notify_music_card,omitempty"`
	CompDB               float64 `json:"comp_db"`
	SongCompDB           float64 `json:"song_comp_db"`
	SleepUntil           *string `json:"sleep_until"`
	Theme                string  `json:"theme"`
	ThemePalette         string  `json:"theme_palette"`
	LastAddPlaylist      string  `json:"last_add_playlist"`
	PlayingPlaylist      string  `json:"playing_playlist"`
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

// NewThinDaemonModel 构造纯薄客户端模型：不持有本地 SQLite、音源注册表、同步管理器或音频引擎。
func NewThinDaemonModel(client *DaemonClient) *Model {
	return NewDaemonModel(nil, nil, nil, client)
}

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
