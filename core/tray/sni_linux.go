//go:build linux && !android

package tray

import (
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
)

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
		return dbus.MakeVariant(effectiveIconPixmaps(st)), true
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

var (
	defaultSNIPixmapsOnce sync.Once
	cachedDefaultSNIPix   []sniPixmap
)

func defaultSNIPixmaps() []sniPixmap {
	defaultSNIPixmapsOnce.Do(func() {
		cachedDefaultSNIPix = toSNIPixmaps(DefaultIconPixmaps())
	})
	return cachedDefaultSNIPix
}

func hasValidIconPixmaps(src []IconPixmap) bool {
	for _, p := range src {
		if p.Width > 0 && p.Height > 0 && len(p.RGBA) == p.Width*p.Height*4 {
			return true
		}
	}
	return false
}

func effectiveIconPixmaps(st State) []sniPixmap {
	if pixmaps := toSNIPixmaps(st.IconPixmaps); len(pixmaps) > 0 {
		return pixmaps
	}
	if strings.TrimSpace(st.IconName) != "" {
		return []sniPixmap{}
	}
	return defaultSNIPixmaps()
}

func effectiveIconName(st State) string {
	if name := strings.TrimSpace(st.IconName); name != "" {
		return name
	}
	if hasValidIconPixmaps(st.IconPixmaps) || len(defaultSNIPixmaps()) > 0 {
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
