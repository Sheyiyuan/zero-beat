//go:build linux && !android

package tray

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"slices"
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

const (
	menuIDRoot      int32 = 0
	menuIDTrack     int32 = 1 // 当前曲目（禁用展示项）
	menuIDPlayPause int32 = 2 // 播放 / 暂停
	menuIDPrev      int32 = 3 // 上一首
	menuIDNext      int32 = 4 // 下一首
	menuIDSeparator int32 = 5 // 分隔符
	menuIDOpen      int32 = 6 // 打开窗口
	menuIDQuit      int32 = 7 // 退出 Zero
)

var sniInstanceSeq atomic.Uint64

var sniPropertyNames = []string{
	"Category",
	"Id",
	"Title",
	"Status",
	"WindowId",
	"IconName",
	"IconPixmap",
	"OverlayIconName",
	"OverlayIconPixmap",
	"AttentionIconName",
	"AttentionIconPixmap",
	"ToolTip",
	"Menu",
	"ItemIsMenu",
}

var menuPropertyNames = []string{
	"Version",
	"TextDirection",
	"Status",
	"IconThemePath",
}

// sniPixmap 对应 SNI 规范中的 (iiay)：宽、高、网络字节序 ARGB32 像素。
type sniPixmap struct {
	Width  int32
	Height int32
	Data   []byte
}

// sniToolTip 对应 SNI 规范中的 (sa(iiay)ss)。
type sniToolTip struct {
	IconName    string
	IconPixmap  []sniPixmap
	Title       string
	Description string
}

// menuLayout 对应 com.canonical.dbusmenu 中的 (ia{sv}av)。
type menuLayout struct {
	ID         int32
	Properties map[string]dbus.Variant
	Children   []dbus.Variant
}

// menuGroupProp 对应 com.canonical.dbusmenu 中的 (ia{sv})。
type menuGroupProp struct {
	ID         int32
	Properties map[string]dbus.Variant
}

// menuEvent 对应 com.canonical.dbusmenu EventGroup 的 (isvu)。
type menuEvent struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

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

// --- org.kde.StatusNotifierItem ---

type sniItem struct{ s *linuxService }

func (i *sniItem) Activate(_, _ int32) *dbus.Error {
	if fn := i.s.callbacks.OnActivate; fn != nil {
		fn()
	}
	return nil
}

func (i *sniItem) SecondaryActivate(_, _ int32) *dbus.Error {
	if fn := i.s.callbacks.OnPlayPause; fn != nil {
		fn()
	}
	return nil
}

func (i *sniItem) ContextMenu(_, _ int32) *dbus.Error { return nil }

func (i *sniItem) Scroll(_ int32, _ string) *dbus.Error { return nil }

type sniProps struct{ s *linuxService }

func (p *sniProps) Get(iface string, name string) (dbus.Variant, *dbus.Error) {
	if iface != sniIface {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	p.s.mu.RLock()
	st := p.s.state
	p.s.mu.RUnlock()
	if v, ok := sniProperty(st, name); ok {
		return v, nil
	}
	return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{name})
}

func (p *sniProps) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	if iface != sniIface {
		return nil, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	p.s.mu.RLock()
	st := p.s.state
	p.s.mu.RUnlock()
	out := make(map[string]dbus.Variant, len(sniPropertyNames))
	for _, name := range sniPropertyNames {
		if v, ok := sniProperty(st, name); ok {
			out[name] = v
		}
	}
	return out, nil
}

func (p *sniProps) Set(_ string, name string, _ dbus.Variant) *dbus.Error {
	return dbus.NewError("org.freedesktop.DBus.Error.PropertyReadOnly", []any{name})
}

func sniProperty(st State, name string) (dbus.Variant, bool) {
	switch name {
	case "Category":
		return dbus.MakeVariant("ApplicationStatus"), true
	case "Id":
		return dbus.MakeVariant(defaultAppID), true
	case "Title":
		return dbus.MakeVariant(sniTitle(st)), true
	case "Status":
		return dbus.MakeVariant(sniStatus(st)), true
	case "WindowId":
		return dbus.MakeVariant(int32(0)), true
	case "IconName":
		return dbus.MakeVariant(effectiveIconName(st)), true
	case "IconPixmap":
		return dbus.MakeVariant(toSNIPixmaps(st.IconPixmaps)), true
	case "OverlayIconName":
		return dbus.MakeVariant(""), true
	case "OverlayIconPixmap":
		return dbus.MakeVariant([]sniPixmap{}), true
	case "AttentionIconName":
		return dbus.MakeVariant(""), true
	case "AttentionIconPixmap":
		return dbus.MakeVariant([]sniPixmap{}), true
	case "ToolTip":
		return dbus.MakeVariant(buildToolTip(st)), true
	case "Menu":
		return dbus.MakeVariant(menuPath), true
	case "ItemIsMenu":
		return dbus.MakeVariant(false), true
	default:
		return dbus.Variant{}, false
	}
}

// --- com.canonical.dbusmenu ---

type dbusMenu struct{ s *linuxService }

func (m *dbusMenu) GetLayout(parentID int32, recursionDepth int32, propertyNames []string) (uint32, menuLayout, *dbus.Error) {
	m.s.mu.RLock()
	st := m.s.state
	rev := m.s.revision
	m.s.mu.RUnlock()

	if parentID == menuIDRoot {
		rootProps := filterProps(map[string]dbus.Variant{
			"children-display": dbus.MakeVariant("submenu"),
		}, propertyNames)
		var children []dbus.Variant
		if recursionDepth != 0 {
			items := buildMenuItems(st)
			children = make([]dbus.Variant, 0, len(items))
			for _, item := range items {
				children = append(children, dbus.MakeVariant(menuLayout{
					ID:         item.ID,
					Properties: filterProps(item.Properties, propertyNames),
					Children:   []dbus.Variant{},
				}))
			}
		} else {
			children = []dbus.Variant{}
		}
		return rev, menuLayout{
			ID:         menuIDRoot,
			Properties: rootProps,
			Children:   children,
		}, nil
	}

	for _, item := range buildMenuItems(st) {
		if item.ID == parentID {
			return rev, menuLayout{
				ID:         item.ID,
				Properties: filterProps(item.Properties, propertyNames),
				Children:   []dbus.Variant{},
			}, nil
		}
	}
	return rev, menuLayout{}, dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{fmt.Sprintf("unknown menu id %d", parentID)})
}

func (m *dbusMenu) GetGroupProperties(ids []int32, propertyNames []string) ([]menuGroupProp, *dbus.Error) {
	m.s.mu.RLock()
	st := m.s.state
	m.s.mu.RUnlock()

	items := buildMenuItems(st)
	out := make([]menuGroupProp, 0, len(items))
	for _, item := range items {
		if len(ids) > 0 && !slices.Contains(ids, item.ID) {
			continue
		}
		out = append(out, menuGroupProp{
			ID:         item.ID,
			Properties: filterProps(item.Properties, propertyNames),
		})
	}
	return out, nil
}

func (m *dbusMenu) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	m.s.mu.RLock()
	st := m.s.state
	m.s.mu.RUnlock()

	if id == menuIDRoot {
		if name == "children-display" {
			return dbus.MakeVariant("submenu"), nil
		}
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{name})
	}
	for _, item := range buildMenuItems(st) {
		if item.ID != id {
			continue
		}
		if v, ok := item.Properties[name]; ok {
			return v, nil
		}
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{name})
	}
	return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{fmt.Sprintf("unknown menu id %d", id)})
}

func (m *dbusMenu) Event(id int32, eventID string, _ dbus.Variant, _ uint32) *dbus.Error {
	if eventID != "clicked" {
		return nil
	}
	m.dispatchClick(id)
	return nil
}

func (m *dbusMenu) EventGroup(events []menuEvent) ([]int32, *dbus.Error) {
	for _, ev := range events {
		if ev.EventID == "clicked" {
			m.dispatchClick(ev.ID)
		}
	}
	return []int32{}, nil
}

func (m *dbusMenu) AboutToShow(_ int32) (bool, *dbus.Error) {
	return false, nil
}

func (m *dbusMenu) AboutToShowGroup(_ []int32) ([]int32, []int32, *dbus.Error) {
	return []int32{}, []int32{}, nil
}

func (m *dbusMenu) dispatchClick(id int32) {
	var fn func()
	switch id {
	case menuIDPlayPause:
		fn = m.s.callbacks.OnPlayPause
	case menuIDPrev:
		fn = m.s.callbacks.OnPrev
	case menuIDNext:
		fn = m.s.callbacks.OnNext
	case menuIDOpen:
		fn = m.s.callbacks.OnActivate
	case menuIDQuit:
		fn = m.s.callbacks.OnQuit
	}
	if fn != nil {
		fn()
	}
}

type menuProps struct{ s *linuxService }

func (p *menuProps) Get(iface string, name string) (dbus.Variant, *dbus.Error) {
	if iface != dbusMenuIface {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	if v, ok := dbusMenuProperty(name); ok {
		return v, nil
	}
	return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{name})
}

func (p *menuProps) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	if iface != dbusMenuIface {
		return nil, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
	}
	out := make(map[string]dbus.Variant, len(menuPropertyNames))
	for _, name := range menuPropertyNames {
		if v, ok := dbusMenuProperty(name); ok {
			out[name] = v
		}
	}
	return out, nil
}

func (p *menuProps) Set(_ string, name string, _ dbus.Variant) *dbus.Error {
	return dbus.NewError("org.freedesktop.DBus.Error.PropertyReadOnly", []any{name})
}

func dbusMenuProperty(name string) (dbus.Variant, bool) {
	switch name {
	case "Version":
		return dbus.MakeVariant(uint32(3)), true
	case "TextDirection":
		return dbus.MakeVariant("ltr"), true
	case "Status":
		return dbus.MakeVariant("normal"), true
	case "IconThemePath":
		return dbus.MakeVariant([]string{}), true
	default:
		return dbus.Variant{}, false
	}
}

// --- 状态转换与菜单构建 ---

func buildMenuItems(st State) []menuGroupProp {
	return []menuGroupProp{
		{
			ID: menuIDTrack,
			Properties: map[string]dbus.Variant{
				"type":    dbus.MakeVariant("standard"),
				"label":   dbus.MakeVariant(trackLabel(st)),
				"enabled": dbus.MakeVariant(false),
				"visible": dbus.MakeVariant(true),
			},
		},
		{
			ID: menuIDPlayPause,
			Properties: map[string]dbus.Variant{
				"type":    dbus.MakeVariant("standard"),
				"label":   dbus.MakeVariant(playPauseLabel(st)),
				"enabled": dbus.MakeVariant(true),
				"visible": dbus.MakeVariant(true),
			},
		},
		{
			ID: menuIDPrev,
			Properties: map[string]dbus.Variant{
				"type":    dbus.MakeVariant("standard"),
				"label":   dbus.MakeVariant("上一首"),
				"enabled": dbus.MakeVariant(true),
				"visible": dbus.MakeVariant(true),
			},
		},
		{
			ID: menuIDNext,
			Properties: map[string]dbus.Variant{
				"type":    dbus.MakeVariant("standard"),
				"label":   dbus.MakeVariant("下一首"),
				"enabled": dbus.MakeVariant(true),
				"visible": dbus.MakeVariant(true),
			},
		},
		{
			ID: menuIDSeparator,
			Properties: map[string]dbus.Variant{
				"type":    dbus.MakeVariant("separator"),
				"visible": dbus.MakeVariant(true),
			},
		},
		{
			ID: menuIDOpen,
			Properties: map[string]dbus.Variant{
				"type":    dbus.MakeVariant("standard"),
				"label":   dbus.MakeVariant("打开窗口"),
				"enabled": dbus.MakeVariant(true),
				"visible": dbus.MakeVariant(true),
			},
		},
		{
			ID: menuIDQuit,
			Properties: map[string]dbus.Variant{
				"type":    dbus.MakeVariant("standard"),
				"label":   dbus.MakeVariant("退出 Zero"),
				"enabled": dbus.MakeVariant(true),
				"visible": dbus.MakeVariant(true),
			},
		},
	}
}

func filterProps(src map[string]dbus.Variant, names []string) map[string]dbus.Variant {
	if len(names) == 0 {
		out := make(map[string]dbus.Variant, len(src))
		for k, v := range src {
			out[k] = v
		}
		return out
	}
	out := make(map[string]dbus.Variant, len(names))
	for _, name := range names {
		if v, ok := src[name]; ok {
			out[name] = v
		}
	}
	return out
}

func trackLabel(st State) string {
	title := strings.TrimSpace(st.Title)
	sub := strings.TrimSpace(st.Subtitle)
	if title == "" {
		return "未在播放"
	}
	if sub != "" {
		return title + " - " + sub
	}
	return title
}

func playPauseLabel(st State) string {
	if st.Playback == PlaybackPlaying {
		return "暂停"
	}
	return "播放"
}

func sniTitle(st State) string {
	if title := strings.TrimSpace(st.Title); title != "" {
		return defaultAppTitle + " - " + title
	}
	return defaultAppTitle
}

func sniStatus(_ State) string {
	// 保持 Active，避免空闲或暂停时被部分桌面面板隐藏到折叠区。
	return "Active"
}

func effectiveIconName(st State) string {
	if name := strings.TrimSpace(st.IconName); name != "" {
		return name
	}
	if len(toSNIPixmaps(st.IconPixmaps)) > 0 {
		return ""
	}
	return defaultIconName
}

func buildToolTip(st State) sniToolTip {
	title := defaultAppTitle
	desc := strings.TrimSpace(st.Tooltip)
	if desc == "" {
		trackTitle := strings.TrimSpace(st.Title)
		sub := strings.TrimSpace(st.Subtitle)
		if trackTitle != "" {
			title = trackTitle
			if sub != "" {
				desc = sub
			} else {
				desc = playbackText(st.Playback)
			}
		} else {
			desc = "未在播放"
		}
	}
	return sniToolTip{
		IconName:    effectiveIconName(st),
		IconPixmap:  []sniPixmap{},
		Title:       title,
		Description: desc,
	}
}

func playbackText(st PlaybackStatus) string {
	switch st {
	case PlaybackPlaying:
		return "正在播放"
	case PlaybackPaused:
		return "已暂停"
	default:
		return "未在播放"
	}
}

func toSNIPixmaps(src []IconPixmap) []sniPixmap {
	out := make([]sniPixmap, 0, len(src))
	for _, p := range src {
		if p.Width <= 0 || p.Height <= 0 || len(p.RGBA) != p.Width*p.Height*4 {
			continue
		}
		argb := make([]byte, len(p.RGBA))
		for i := 0; i < len(p.RGBA); i += 4 {
			argb[i] = p.RGBA[i+3]   // A
			argb[i+1] = p.RGBA[i]   // R
			argb[i+2] = p.RGBA[i+1] // G
			argb[i+3] = p.RGBA[i+2] // B
		}
		out = append(out, sniPixmap{
			Width:  int32(p.Width),
			Height: int32(p.Height),
			Data:   argb,
		})
	}
	return out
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

// --- D-Bus Introspection ---

func sniIntrospection() *introspect.Node {
	return &introspect.Node{
		Name: string(sniPath),
		Interfaces: []introspect.Interface{
			{
				Name:    sniIface,
				Methods: introspect.Methods(&sniItem{}),
				Properties: []introspect.Property{
					{Name: "Category", Type: "s", Access: "read"},
					{Name: "Id", Type: "s", Access: "read"},
					{Name: "Title", Type: "s", Access: "read"},
					{Name: "Status", Type: "s", Access: "read"},
					{Name: "WindowId", Type: "i", Access: "read"},
					{Name: "IconName", Type: "s", Access: "read"},
					{Name: "IconPixmap", Type: "a(iiay)", Access: "read"},
					{Name: "OverlayIconName", Type: "s", Access: "read"},
					{Name: "OverlayIconPixmap", Type: "a(iiay)", Access: "read"},
					{Name: "AttentionIconName", Type: "s", Access: "read"},
					{Name: "AttentionIconPixmap", Type: "a(iiay)", Access: "read"},
					{Name: "ToolTip", Type: "(sa(iiay)ss)", Access: "read"},
					{Name: "Menu", Type: "o", Access: "read"},
					{Name: "ItemIsMenu", Type: "b", Access: "read"},
				},
				Signals: []introspect.Signal{
					{Name: "NewTitle"},
					{Name: "NewIcon"},
					{Name: "NewAttentionIcon"},
					{Name: "NewOverlayIcon"},
					{Name: "NewToolTip"},
					{Name: "NewStatus", Args: []introspect.Arg{{Name: "status", Type: "s", Direction: "out"}}},
				},
			},
			{
				Name:    propsIface,
				Methods: introspect.Methods(&sniProps{}),
			},
			introspect.IntrospectData,
		},
	}
}

func menuIntrospection() *introspect.Node {
	return &introspect.Node{
		Name: string(menuPath),
		Interfaces: []introspect.Interface{
			{
				Name:    dbusMenuIface,
				Methods: introspect.Methods(&dbusMenu{}),
				Properties: []introspect.Property{
					{Name: "Version", Type: "u", Access: "read"},
					{Name: "TextDirection", Type: "s", Access: "read"},
					{Name: "Status", Type: "s", Access: "read"},
					{Name: "IconThemePath", Type: "as", Access: "read"},
				},
				Signals: []introspect.Signal{
					{
						Name: "ItemsPropertiesUpdated",
						Args: []introspect.Arg{
							{Name: "updatedProps", Type: "a(ia{sv})", Direction: "out"},
							{Name: "removedProps", Type: "a(ias)", Direction: "out"},
						},
					},
					{
						Name: "LayoutUpdated",
						Args: []introspect.Arg{
							{Name: "revision", Type: "u", Direction: "out"},
							{Name: "parent", Type: "i", Direction: "out"},
						},
					},
				},
			},
			{
				Name:    propsIface,
				Methods: introspect.Methods(&menuProps{}),
			},
			introspect.IntrospectData,
		},
	}
}
