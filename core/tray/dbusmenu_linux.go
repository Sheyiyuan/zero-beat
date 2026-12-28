//go:build linux && !android

package tray

import (
	"fmt"
	"slices"
	"strings"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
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

var menuPropertyNames = []string{
	"Version",
	"TextDirection",
	"Status",
	"IconThemePath",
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
