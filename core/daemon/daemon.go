// Package daemon 提供 Zero v1 的无头核心守护进程（Core Daemon）。
// 它组装 session.Session、audio.SessionEngine、Unix socket / WebSocket RPC、
// control.EventLog、MPRIS（sysmedia）与系统托盘（tray），作为独立常驻后台运行。
package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sheyiyuan/zero-beat/core/audio"
	"github.com/sheyiyuan/zero-beat/core/config"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/cover"
	"github.com/sheyiyuan/zero-beat/core/notify"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/source/plugin"
	"github.com/sheyiyuan/zero-beat/core/sysmedia"
	"github.com/sheyiyuan/zero-beat/core/tray"
)

// Options 配置无头 Core Daemon 的启动参数与可注入依赖。
type Options struct {
	DataDir              string
	Version              string
	WSAddr               string
	WSToken              string
	WSOrigin             string
	Engine               session.Engine
	Sources              *source.Registry
	PluginOptions        *plugin.ManagerOptions
	Tray                 tray.Service
	TrayFactory          func(tray.Callbacks) tray.Service
	SysMedia             sysmedia.Service
	Notifier             notify.Service
	CoverCache           *cover.Cache
	OnActivateUI         func()
	DisableAudio         bool
	DisableTray          bool
	DisableMPRIS         bool
	DisableNotifications bool
}

// Daemon 是无头核心守护进程实例。
type Daemon struct {
	opts    Options
	dataDir string
	version string

	session     *session.Session
	ownedEngine *audio.SessionEngine
	events      *control.EventLog
	rpc         *control.RPC
	server      *control.Server
	ws          *control.WebSocketServer
	sysMedia    sysmedia.Service
	notifier    notify.Service
	notifyCh    chan notifyJob
	notifyWG    sync.WaitGroup
	coverCache  *cover.Cache
	coverWG     sync.WaitGroup

	trayOpMu    sync.Mutex
	trayMu      sync.Mutex
	trayFactory func(tray.Callbacks) tray.Service
	traySvc     tray.Service
	trayFixed   bool
	trayLeases  int
	lastTray    tray.State
	hasTray     bool

	ctx        context.Context
	cancel     context.CancelFunc
	shutdownCh chan struct{}
	shutdown   sync.Once
	closeOnce  sync.Once
	closed     atomic.Bool

	mu                   sync.Mutex
	queueEpoch           string
	queueVersion         uint64
	playingPlaylistID    string
	hasSnap              bool
	lastSnap             session.Snapshot
	lastQueueIDs         []string
	localFirst           bool
	desktopNotifications bool
	notifySound          bool
	notifyPetBubble      bool
	notifyMusicCard      bool
	tasks                map[string]*rpcLibraryTask
	coverPaths           map[string]string
	coverInFlight        map[string]struct{}

	// 以下字段仅由单线程通知 worker 访问。
	lastTrackNotifyID     uint32
	lastTrackNotifyAt     time.Time
	lastTrackNotifySongID string
	lastErrorNotifyID     uint32
	lastErrorNotifyAt     time.Time
	notifyNow             func() time.Time
}

// New 组装并初始化 Core Daemon（打开 Session、监听控制端点、准备托盘与 MPRIS）。
// 调用方需随后调用 Run(ctx) 进入常驻主循环，并在退出时调用 Close() 释放资源。
func New(ctx context.Context, opts Options) (*Daemon, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	dir := strings.TrimSpace(opts.DataDir)
	if dir == "" {
		resolved, err := config.DataDir()
		if err != nil {
			return nil, fmt.Errorf("daemon: 解析数据目录: %w", err)
		}
		dir = resolved
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("daemon: 创建数据目录: %w", err)
	}

	ver := strings.TrimSpace(opts.Version)
	if ver == "" {
		ver = session.CoreVersion
	}

	var cleanup []func()
	fail := func(err error) (*Daemon, error) {
		for i := len(cleanup) - 1; i >= 0; i-- {
			cleanup[i]()
		}
		return nil, err
	}

	eng := opts.Engine
	var ownedEngine *audio.SessionEngine
	if eng == nil && !opts.DisableAudio {
		raw, err := audio.New()
		if err != nil {
			return nil, fmt.Errorf("daemon: 初始化音频引擎: %w", err)
		}
		ownedEngine = audio.NewSessionEngine(raw)
		eng = ownedEngine
		cleanup = append(cleanup, func() { _ = ownedEngine.Close() })
	}

	sess, err := session.Open(ctx, session.OpenOptions{
		DataDir:       dir,
		Client:        "daemon",
		Engine:        eng,
		Sources:       opts.Sources,
		PluginOptions: opts.PluginOptions,
	})
	if err != nil {
		return fail(fmt.Errorf("daemon: 打开会话: %w", err))
	}
	cleanup = append(cleanup, func() { _ = sess.Close() })

	coverCache := opts.CoverCache
	if coverCache == nil {
		coverCache = cover.New(filepath.Join(sess.DataDir(), "cache", "covers"))
	}

	runCtx, cancel := context.WithCancel(context.Background())
	d := &Daemon{
		opts:          opts,
		dataDir:       sess.DataDir(),
		version:       ver,
		session:       sess,
		ownedEngine:   ownedEngine,
		events:        control.NewEventLog(),
		coverCache:    coverCache,
		ctx:           runCtx,
		cancel:        cancel,
		shutdownCh:    make(chan struct{}),
		tasks:         make(map[string]*rpcLibraryTask),
		coverPaths:    make(map[string]string),
		coverInFlight: make(map[string]struct{}),
	}
	d.notifyPetBubble = true
	d.notifyMusicCard = true
	if svc := sess.Service(); svc != nil {
		prefs := svc.Preferences()
		d.localFirst = prefs.LocalFirst
		d.desktopNotifications = prefs.DesktopNotifications
		d.notifySound = prefs.NotifySound
		d.notifyPetBubble = prefs.NotifyPetBubble
		d.notifyMusicCard = prefs.NotifyMusicCard
		d.playingPlaylistID = prefs.PlayingPlaylist
	}
	d.seedInitialSnapshot(sess.Snapshot())

	d.rpc = control.NewRPC(d.dispatchRPC, d.events)
	d.rpc.SetTrayLeaseHandler(func(_ string) (func(), int, *control.RPCError) {
		if d.closed.Load() {
			return nil, 0, &control.RPCError{Code: -32010, Message: "守护进程正在关闭"}
		}
		release, activeCount := d.AcquireTrayLease()
		if activeCount == 0 {
			return nil, 0, &control.RPCError{Code: -32010, Message: "守护进程正在关闭"}
		}
		return release, activeCount, nil
	})

	srv, err := control.ListenRPC(d.dataDir, d.rpc)
	if err != nil {
		return fail(fmt.Errorf("daemon: 监听控制 socket: %w", err))
	}
	d.server = srv
	cleanup = append(cleanup, srv.Close)

	if opts.WSAddr != "" || opts.WSToken != "" || opts.WSOrigin != "" {
		wsSrv, err := control.ListenWebSocketWithOptions(d.dataDir, control.WebSocketOptions{
			Addr:         opts.WSAddr,
			Origin:       opts.WSOrigin,
			CommandToken: opts.WSToken,
		}, d.rpc)
		if err != nil {
			return fail(fmt.Errorf("daemon: 监听 WebSocket: %w", err))
		}
		d.ws = wsSrv
		cleanup = append(cleanup, wsSrv.Close)
	}

	if opts.SysMedia != nil {
		d.sysMedia = opts.SysMedia
	} else if !opts.DisableMPRIS {
		if sm, err := sysmedia.New(); err == nil {
			d.sysMedia = sm
		}
	}

	if !opts.DisableTray {
		switch {
		case opts.Tray != nil:
			d.traySvc = opts.Tray
			if opts.TrayFactory != nil {
				d.trayFactory = opts.TrayFactory
			} else {
				d.trayFixed = true
			}
		case opts.TrayFactory != nil:
			d.trayFactory = opts.TrayFactory
			d.traySvc = d.trayFactory(d.TrayCallbacks())
		default:
			d.trayFactory = tray.New
			d.traySvc = d.trayFactory(d.TrayCallbacks())
		}
	}

	if opts.Notifier != nil {
		d.notifier = opts.Notifier
	} else if !opts.DisableNotifications && !notifyDisabledByEnv() {
		if n, err := notify.New(); err == nil && n != nil {
			d.notifier = n
		}
	}
	if d.notifier != nil {
		d.startNotifyWorker()
	}

	return d, nil
}

// Run 启动控制端点、托盘与状态同步循环并常驻运行。
// 无论是否正在播放都不会自动退出；仅在收到 core.shutdown、托盘退出回调或 ctx 取消时优雅关闭。
func (d *Daemon) Run(ctx context.Context) error {
	if d == nil {
		return errors.New("daemon: nil instance")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	d.trayOpMu.Lock()
	d.trayMu.Lock()
	var initialTray tray.Service
	if !d.closed.Load() && d.trayLeases == 0 {
		initialTray = d.traySvc
	}
	d.trayMu.Unlock()
	if initialTray != nil {
		_ = initialTray.Start(d.ctx)
	}
	d.trayOpMu.Unlock()

	// 推送初始快照到 MPRIS 与托盘。
	initial := d.session.Snapshot()
	d.publishExternal(initial, true)

	snapCh, unsubSnap := d.session.Subscribe()
	defer unsubSnap()

	var featCh <-chan string
	var unsubFeat func()
	if f := d.session.Features(); f != nil {
		featCh, unsubFeat = f.Subscribe()
		defer unsubFeat()
	}

	go d.server.Serve()

	var mediaCmds <-chan sysmedia.Command
	if d.sysMedia != nil {
		mediaCmds = d.sysMedia.Commands()
	}

	for {
		select {
		case <-ctx.Done():
			d.notifyShuttingDown("signal")
			_ = d.Close()
			return ctx.Err()
		case <-d.shutdownCh:
			d.notifyShuttingDown("shutdown")
			_ = d.Close()
			return nil
		case _, ok := <-snapCh:
			if !ok {
				_ = d.Close()
				return nil
			}
			d.syncSnapshot(d.session.Snapshot())
		case kind, ok := <-featCh:
			if !ok {
				featCh = nil
				continue
			}
			d.handleFeatureInvalidation(kind)
		case cmd, ok := <-mediaCmds:
			if !ok {
				mediaCmds = nil
				continue
			}
			d.handleSysMediaCommand(cmd)
		}
	}
}

func (d *Daemon) notifyShuttingDown(reason string) {
	if d == nil || d.events == nil || d.closed.Load() {
		return
	}
	d.events.Append(control.EventCoreShuttingDown, map[string]any{"reason": reason})
	// 留出极短的 flush 窗口，让在线的 Unix socket / WebSocket 订阅者先收到优雅退出事件再断开。
	time.Sleep(35 * time.Millisecond)
}

// RequestShutdown 触发守护进程优雅关闭（幂等，非阻塞）。
func (d *Daemon) RequestShutdown() {
	if d == nil {
		return
	}
	d.shutdown.Do(func() {
		close(d.shutdownCh)
	})
}

// Close 按顺序停止网络监听、托盘、MPRIS、播放会话与音频引擎（幂等）。
func (d *Daemon) Close() error {
	if d == nil {
		return nil
	}
	var closeErr error
	d.closeOnce.Do(func() {
		d.closed.Store(true)
		d.RequestShutdown()
		if d.cancel != nil {
			d.cancel()
		}
		d.coverWG.Wait()
		d.notifyWG.Wait()
		if d.ws != nil {
			d.ws.Close()
		}
		if d.server != nil {
			d.server.Close()
		}
		d.trayOpMu.Lock()
		d.trayMu.Lock()
		traySvc := d.traySvc
		d.traySvc = nil
		d.trayMu.Unlock()
		if traySvc != nil {
			_ = traySvc.Close()
		}
		d.trayOpMu.Unlock()
		if d.sysMedia != nil {
			d.sysMedia.Close()
		}
		if d.notifier != nil {
			_ = d.notifier.Close()
		}
		if d.session != nil {
			if err := d.session.Close(); err != nil {
				closeErr = errors.Join(closeErr, err)
			}
		}
		if d.ownedEngine != nil {
			if err := d.ownedEngine.Close(); err != nil {
				closeErr = errors.Join(closeErr, err)
			}
		}
	})
	return closeErr
}

// Info 返回当前 Core Daemon 的运行元信息，对应 core.info RPC。
func (d *Daemon) Info() control.CoreInfo {
	if d == nil {
		return control.CoreInfo{}
	}
	caps := []string{"rpc", "events", "unix_socket"}
	if d.ws != nil {
		caps = append(caps, "websocket")
	}
	if d.sysMedia != nil {
		caps = append(caps, "mpris")
	}
	d.trayMu.Lock()
	hasTray := d.traySvc != nil || d.trayFactory != nil || d.trayFixed
	canLeaseTray := d.trayFactory != nil
	d.trayMu.Unlock()
	if hasTray {
		caps = append(caps, "tray")
	}
	if canLeaseTray {
		caps = append(caps, "tray_lease")
	}
	if d.notifier != nil {
		caps = append(caps, "notify")
	}
	if d.opts.Engine != nil || !d.opts.DisableAudio {
		caps = append(caps, "audio")
	}
	wsAddr := ""
	if d.ws != nil {
		wsAddr = d.ws.Addr()
	}
	return control.CoreInfo{
		Version:      d.version,
		PID:          os.Getpid(),
		DataDir:      d.dataDir,
		SocketPath:   control.SocketPath(d.dataDir),
		WSAddr:       wsAddr,
		Capabilities: caps,
	}
}

// Events 返回守护进程共享的事件日志。
func (d *Daemon) Events() *control.EventLog {
	if d == nil {
		return nil
	}
	return d.events
}

// Session 返回底层播放会话。
func (d *Daemon) Session() *session.Session {
	if d == nil {
		return nil
	}
	return d.session
}

// AcquireTrayLease 申请在租约存活期间接管系统托盘展示权，并返回幂等的释放函数与当前活跃租约数。
// 首个租约（0 -> 1）会关闭并释放守护进程自带托盘；最后一个租约释放（1 -> 0）时自动重建托盘并同步最新状态。
func (d *Daemon) AcquireTrayLease() (release func(), activeCount int) {
	if d == nil {
		return func() {}, 0
	}

	d.trayOpMu.Lock()
	defer d.trayOpMu.Unlock()

	var toClose tray.Service
	d.trayMu.Lock()
	if d.closed.Load() {
		d.trayMu.Unlock()
		return func() {}, 0
	}
	d.trayLeases++
	activeCount = d.trayLeases
	if d.trayFactory != nil && d.traySvc != nil {
		toClose = d.traySvc
		d.traySvc = nil
	}
	d.trayMu.Unlock()

	if toClose != nil {
		_ = toClose.Close()
	}

	var once sync.Once
	release = func() {
		once.Do(func() {
			d.releaseTrayLease()
		})
	}
	return release, activeCount
}

func (d *Daemon) releaseTrayLease() {
	d.trayOpMu.Lock()
	defer d.trayOpMu.Unlock()

	var toStart tray.Service
	d.trayMu.Lock()
	if d.trayLeases > 0 {
		d.trayLeases--
	}
	if d.trayLeases == 0 && !d.closed.Load() && d.trayFactory != nil && d.traySvc == nil {
		toStart = d.trayFactory(d.TrayCallbacks())
		d.traySvc = toStart
	}
	d.trayMu.Unlock()

	if toStart != nil {
		_ = toStart.Start(d.ctx)
		d.trayMu.Lock()
		stillCurrent := d.traySvc == toStart && !d.closed.Load() && d.trayLeases == 0
		replay := d.lastTray
		hasReplay := d.hasTray
		d.trayMu.Unlock()
		if stillCurrent && hasReplay {
			toStart.Update(replay)
		}
	}
}

// TrayCallbacks 返回绑定到本守护进程的托盘回调集合。
func (d *Daemon) TrayCallbacks() tray.Callbacks {
	return tray.Callbacks{
		OnActivate: func() {
			if d.events != nil {
				d.events.Append(control.EventUIActivate, map[string]any{})
			}
			if d.opts.OnActivateUI != nil {
				d.opts.OnActivateUI()
			}
		},
		OnPlayPause: func() {
			ctx, cancel := context.WithTimeout(d.ctx, 3*time.Second)
			defer cancel()
			_, _ = d.session.Toggle(ctx)
		},
		OnNext: func() {
			ctx, cancel := context.WithTimeout(d.ctx, 3*time.Second)
			defer cancel()
			_, _ = d.session.Next(ctx)
		},
		OnPrev: func() {
			ctx, cancel := context.WithTimeout(d.ctx, 3*time.Second)
			defer cancel()
			_, _ = d.session.Prev(ctx)
		},
		OnQuit: func() {
			d.RequestShutdown()
		},
	}
}

func (d *Daemon) dispatchRPC(msg any) {
	switch req := msg.(type) {
	case control.Invocation:
		d.handleInvocation(req)
	case control.Request:
		d.handleLegacyRequest(req)
	}
}

func (d *Daemon) handleLegacyRequest(req control.Request) {
	switch req.Kind {
	case control.KindLibraryChanged:
		d.events.Append(control.EventLibraryChanged, map[string]any{
			"action":      "tracks_changed",
			"playlist_id": req.PlaylistID,
		})
		req.Reply <- control.Reply{}
	default:
		req.Reply <- control.Reply{Err: "无头核心守护进程不支持终端帧与按键控制"}
	}
}

func (d *Daemon) handleInvocation(req control.Invocation) {
	if d.closed.Load() {
		req.Respond(nil, &control.RPCError{Code: -32010, Message: "守护进程正在关闭"})
		return
	}
	if req.Context != nil && req.Context.Err() != nil {
		req.Respond(nil, control.Failed(req.Context.Err()))
		return
	}

	switch req.Method {
	case control.MethodCoreInfo:
		req.Respond(d.Info(), nil)
		return
	case control.MethodCoreShutdown:
		req.Respond(map[string]any{"shutting_down": true}, nil)
		go func() {
			// 等待响应写入 socket 后再关闭监听器与会话。
			time.Sleep(20 * time.Millisecond)
			d.RequestShutdown()
		}()
		return
	}

	prefix, _, _ := strings.Cut(req.Method, ".")
	switch prefix {
	case "auth":
		d.handleAuthRPC(req)
	case "plugins":
		d.handlePluginsRPC(req)
	case "lyrics":
		d.handleLyricsRPC(req)
	case "clip":
		d.handleClipRPC(req)
	case "download":
		d.handleDownloadRPC(req)
	case "sync":
		d.handleSyncRPC(req)
	case "player", "settings":
		d.handlePlayerRPC(req)
	case "library", "search", "source", "tasks":
		d.handleLibraryRPC(req)
	case "content", "browse":
		d.handleContentRPC(req)
	case "history":
		d.handleHistoryRPC(req)
	default:
		req.Respond(nil, &control.RPCError{Code: -32601, Message: "未知方法"})
	}
}
