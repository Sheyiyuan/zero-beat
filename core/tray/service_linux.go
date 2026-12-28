//go:build linux && !android

package tray

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
)

const (
	sniPath         = dbus.ObjectPath("/StatusNotifierItem")
	sniIface        = "org.kde.StatusNotifierItem"
	menuPath        = dbus.ObjectPath("/MenuBar")
	dbusMenuIface   = "com.canonical.dbusmenu"
	propsIface      = "org.freedesktop.DBus.Properties"
	introspectIface = "org.freedesktop.DBus.Introspectable"

	watcherBusName = "org.kde.StatusNotifierWatcher"
	watcherPath    = dbus.ObjectPath("/StatusNotifierWatcher")
	watcherIface   = "org.kde.StatusNotifierWatcher"

	defaultAppID    = "zero-beat"
	defaultAppTitle = "Zero"
	defaultIconName = "audio-x-generic"

	registerTimeout = 2 * time.Second
)

var sniInstanceSeq atomic.Uint64

type linuxService struct {
	callbacks  Callbacks
	connectBus func() (*dbus.Conn, error)

	mu       sync.RWMutex
	conn     *dbus.Conn
	busName  string
	state    State
	revision uint32
	sigCh    chan *dbus.Signal

	stopCh    chan struct{}
	started   atomic.Bool
	closed    atomic.Bool
	closeOnce sync.Once
}

// New 创建 Linux D-Bus（SNI + DBusMenu）系统托盘服务。
func New(callbacks Callbacks) Service {
	return &linuxService{
		callbacks:  callbacks,
		connectBus: func() (*dbus.Conn, error) { return dbus.ConnectSessionBus() },
		revision:   1,
		stopCh:     make(chan struct{}),
	}
}

func (s *linuxService) Start(ctx context.Context) error {
	if s.closed.Load() || !s.started.CompareAndSwap(false, true) {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		_ = s.Close()
		return nil
	}

	conn, err := s.connectBus()
	if err != nil {
		// 无可用 D-Bus 会话总线时优雅降级，不阻塞守护进程启动。
		return nil
	}

	if err := s.export(conn); err != nil {
		_ = conn.Close()
		return nil
	}

	busName := requestSNIName(conn)

	s.mu.Lock()
	if s.closed.Load() {
		s.mu.Unlock()
		releaseName(conn, busName)
		_ = conn.Close()
		return nil
	}
	s.conn = conn
	s.busName = busName
	s.mu.Unlock()

	// 向 StatusNotifierWatcher 注册；若桌面无 watcher 或超时，优雅降级并等待后续出现。
	s.registerWithWatcher(ctx, conn, busName)

	// 监听 StatusNotifierWatcher 重启与 ctx 取消。
	s.startWatcherLoop(ctx, conn, busName)
	return nil
}

func (s *linuxService) export(conn *dbus.Conn) error {
	exports := []struct {
		path  dbus.ObjectPath
		iface string
		obj   any
	}{
		{sniPath, sniIface, &sniItem{s: s}},
		{sniPath, propsIface, &sniProps{s: s}},
		{sniPath, introspectIface, introspect.NewIntrospectable(sniIntrospection())},
		{menuPath, dbusMenuIface, &dbusMenu{s: s}},
		{menuPath, propsIface, &menuProps{s: s}},
		{menuPath, introspectIface, introspect.NewIntrospectable(menuIntrospection())},
	}
	for _, e := range exports {
		if err := conn.Export(e.obj, e.path, e.iface); err != nil {
			return fmt.Errorf("tray: 导出 %s (%s): %w", e.iface, e.path, err)
		}
	}
	return nil
}

func requestSNIName(conn *dbus.Conn) string {
	candidate := fmt.Sprintf("org.kde.StatusNotifierItem-%d-%d", os.Getpid(), sniInstanceSeq.Add(1))
	reply, err := conn.RequestName(candidate, dbus.NameFlagDoNotQueue)
	if err == nil && reply == dbus.RequestNameReplyPrimaryOwner {
		return candidate
	}
	if names := conn.Names(); len(names) > 0 {
		return names[0]
	}
	return candidate
}

func releaseName(conn *dbus.Conn, name string) {
	if conn != nil && strings.HasPrefix(name, "org.kde.StatusNotifierItem-") {
		_, _ = conn.ReleaseName(name)
	}
}

func (s *linuxService) registerWithWatcher(ctx context.Context, conn *dbus.Conn, busName string) {
	if conn == nil || busName == "" || s.closed.Load() {
		return
	}
	regCtx, cancel := context.WithTimeout(ctx, registerTimeout)
	defer cancel()
	obj := conn.Object(watcherBusName, watcherPath)
	_ = obj.CallWithContext(regCtx, watcherIface+".RegisterStatusNotifierItem", 0, busName).Err
}

func (s *linuxService) startWatcherLoop(ctx context.Context, conn *dbus.Conn, busName string) {
	sigCh := make(chan *dbus.Signal, 4)
	_ = conn.AddMatchSignal(
		dbus.WithMatchObjectPath("/org/freedesktop/DBus"),
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, watcherBusName),
	)
	conn.Signal(sigCh)

	s.mu.Lock()
	if s.closed.Load() {
		s.mu.Unlock()
		conn.RemoveSignal(sigCh)
		return
	}
	s.sigCh = sigCh
	s.mu.Unlock()

	go func() {
		for {
			select {
			case <-ctx.Done():
				_ = s.Close()
				return
			case <-s.stopCh:
				return
			case sig, ok := <-sigCh:
				if !ok {
					return
				}
				if len(sig.Body) >= 3 {
					newOwner, _ := sig.Body[2].(string)
					if newOwner != "" {
						s.registerWithWatcher(ctx, conn, busName)
					}
				}
			}
		}
	}()
}

// Update 更新托盘状态并按需发送 SNI 与 DBusMenu 变更信号。
func (s *linuxService) Update(state State) {
	next := cloneState(state)

	s.mu.Lock()
	old := s.state
	s.state = next

	titleChanged := sniTitle(old) != sniTitle(next)
	iconChanged := stateIconChanged(old, next)
	tooltipChanged := stateToolTipChanged(old, next)
	statusChanged := sniStatus(old) != sniStatus(next)
	menuChanged := trackLabel(old) != trackLabel(next) || playPauseLabel(old) != playPauseLabel(next)

	if menuChanged {
		s.revision++
	}
	rev := s.revision
	status := sniStatus(next)
	conn := s.conn
	s.mu.Unlock()

	if conn == nil || s.closed.Load() {
		return
	}
	if titleChanged {
		_ = conn.Emit(sniPath, sniIface+".NewTitle")
	}
	if iconChanged {
		_ = conn.Emit(sniPath, sniIface+".NewIcon")
	}
	if tooltipChanged {
		_ = conn.Emit(sniPath, sniIface+".NewToolTip")
	}
	if statusChanged {
		_ = conn.Emit(sniPath, sniIface+".NewStatus", status)
	}
	if menuChanged {
		_ = conn.Emit(menuPath, dbusMenuIface+".LayoutUpdated", rev, menuIDRoot)
	}
}

func (s *linuxService) Close() error {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		close(s.stopCh)

		s.mu.Lock()
		conn := s.conn
		busName := s.busName
		sigCh := s.sigCh
		s.conn = nil
		s.busName = ""
		s.sigCh = nil
		s.mu.Unlock()

		if conn != nil {
			if sigCh != nil {
				conn.RemoveSignal(sigCh)
			}
			releaseName(conn, busName)
			_ = conn.Close()
		}
	})
	return nil
}

func cloneState(st State) State {
	cp := st
	if len(st.IconPixmaps) > 0 {
		cp.IconPixmaps = make([]IconPixmap, len(st.IconPixmaps))
		for i, p := range st.IconPixmaps {
			var buf []byte
			if len(p.RGBA) > 0 {
				buf = append([]byte(nil), p.RGBA...)
			}
			cp.IconPixmaps[i] = IconPixmap{
				Width:  p.Width,
				Height: p.Height,
				RGBA:   buf,
			}
		}
	}
	return cp
}

func stateIconChanged(a, b State) bool {
	if effectiveIconName(a) != effectiveIconName(b) {
		return true
	}
	pa := toSNIPixmaps(a.IconPixmaps)
	pb := toSNIPixmaps(b.IconPixmaps)
	if len(pa) != len(pb) {
		return true
	}
	for i := range pa {
		if pa[i].Width != pb[i].Width || pa[i].Height != pb[i].Height || !bytes.Equal(pa[i].Data, pb[i].Data) {
			return true
		}
	}
	return false
}

func stateToolTipChanged(a, b State) bool {
	ta := buildToolTip(a)
	tb := buildToolTip(b)
	return ta.IconName != tb.IconName || ta.Title != tb.Title || ta.Description != tb.Description
}
