//go:build linux && !android

package tray

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestDBusMenuLayoutAndStateUpdate(t *testing.T) {
	s := New(Callbacks{}).(*linuxService)
	menu := &dbusMenu{s: s}

	// 初始状态：空闲、菜单项完整。
	rev1, root, derr := menu.GetLayout(menuIDRoot, -1, nil)
	if derr != nil {
		t.Fatalf("GetLayout(root): %v", derr)
	}
	if rev1 != 1 {
		t.Fatalf("初始 revision = %d，期望 1", rev1)
	}
	if root.ID != menuIDRoot {
		t.Fatalf("root.ID = %d，期望 0", root.ID)
	}
	if got := root.Properties["children-display"].Value(); got != "submenu" {
		t.Fatalf("root children-display = %v，期望 submenu", got)
	}
	if len(root.Children) != 7 {
		t.Fatalf("菜单项数量 = %d，期望 7", len(root.Children))
	}

	// 验证所有菜单项顺序与属性。
	expectedIDs := []int32{
		menuIDTrack,
		menuIDPlayPause,
		menuIDPrev,
		menuIDNext,
		menuIDSeparator,
		menuIDOpen,
		menuIDQuit,
	}
	children := make([]menuLayout, len(root.Children))
	for i, c := range root.Children {
		ml, ok := c.Value().(menuLayout)
		if !ok {
			t.Fatalf("child[%d] 类型 = %T，期望 menuLayout", i, c.Value())
		}
		if ml.ID != expectedIDs[i] {
			t.Fatalf("child[%d].ID = %d，期望 %d", i, ml.ID, expectedIDs[i])
		}
		children[i] = ml
	}

	// 当前曲目：禁用展示项。
	if got := children[0].Properties["label"].Value(); got != "未在播放" {
		t.Fatalf("空闲曲目 label = %v", got)
	}
	if got := children[0].Properties["enabled"].Value(); got != false {
		t.Fatalf("曲目展示项应禁用，实际 enabled=%v", got)
	}
	// 播放/暂停：空闲时显示“播放”。
	if got := children[1].Properties["label"].Value(); got != "播放" {
		t.Fatalf("空闲播放按钮 label = %v", got)
	}
	// 分隔符。
	if got := children[4].Properties["type"].Value(); got != "separator" {
		t.Fatalf("分隔符 type = %v", got)
	}
	// 打开窗口与退出 Zero。
	if got := children[5].Properties["label"].Value(); got != "打开窗口" {
		t.Fatalf("打开窗口 label = %v", got)
	}
	if got := children[6].Properties["label"].Value(); got != "退出 Zero" {
		t.Fatalf("退出按钮 label = %v", got)
	}

	// 更新为播放中状态，检查 revision 递增以及标签变更。
	s.Update(State{
		Playback: PlaybackPlaying,
		Title:    "夜曲",
		Subtitle: "周杰伦",
	})

	rev2, root2, derr := menu.GetLayout(menuIDRoot, -1, nil)
	if derr != nil {
		t.Fatalf("更新后 GetLayout: %v", derr)
	}
	if rev2 <= rev1 {
		t.Fatalf("菜单变化后 revision 应递增：old=%d new=%d", rev1, rev2)
	}
	trackItem := root2.Children[0].Value().(menuLayout)
	if got := trackItem.Properties["label"].Value(); got != "夜曲 - 周杰伦" {
		t.Fatalf("曲目 label = %v，期望 夜曲 - 周杰伦", got)
	}
	playItem := root2.Children[1].Value().(menuLayout)
	if got := playItem.Properties["label"].Value(); got != "暂停" {
		t.Fatalf("播放中按钮 label = %v，期望 暂停", got)
	}

	// recursionDepth=0 不应返回子项。
	_, shallow, derr := menu.GetLayout(menuIDRoot, 0, nil)
	if derr != nil {
		t.Fatalf("GetLayout(depth=0): %v", derr)
	}
	if len(shallow.Children) != 0 {
		t.Fatalf("depth=0 不应包含子项，实际 %d", len(shallow.Children))
	}

	// propertyNames 过滤。
	_, filtered, derr := menu.GetLayout(menuIDPlayPause, 0, []string{"label"})
	if derr != nil {
		t.Fatalf("GetLayout(menuIDPlayPause): %v", derr)
	}
	if len(filtered.Properties) != 1 || filtered.Properties["label"].Value() != "暂停" {
		t.Fatalf("属性过滤异常: %+v", filtered.Properties)
	}

	// 未知 ID 返回 InvalidArgs。
	if _, _, derr := menu.GetLayout(999, 0, nil); derr == nil || !strings.Contains(derr.Name, "InvalidArgs") {
		t.Fatalf("未知菜单 ID 应返回 InvalidArgs，实际 %v", derr)
	}
}

func TestDBusMenuGroupPropertiesAndGetProperty(t *testing.T) {
	s := New(Callbacks{}).(*linuxService)
	s.Update(State{Playback: PlaybackPaused, Title: "晴天"})
	menu := &dbusMenu{s: s}

	group, derr := menu.GetGroupProperties([]int32{menuIDTrack, menuIDPlayPause}, []string{"label", "enabled"})
	if derr != nil {
		t.Fatalf("GetGroupProperties: %v", derr)
	}
	if len(group) != 2 {
		t.Fatalf("GetGroupProperties 返回 %d 项，期望 2", len(group))
	}
	if group[0].ID != menuIDTrack || group[0].Properties["label"].Value() != "晴天" || group[0].Properties["enabled"].Value() != false {
		t.Fatalf("track 项属性异常: %+v", group[0])
	}
	if group[1].ID != menuIDPlayPause || group[1].Properties["label"].Value() != "播放" || group[1].Properties["enabled"].Value() != true {
		t.Fatalf("play/pause 项属性异常: %+v", group[1])
	}

	val, derr := menu.GetProperty(menuIDQuit, "label")
	if derr != nil || val.Value() != "退出 Zero" {
		t.Fatalf("GetProperty(quit, label) = (%v, %v)", val, derr)
	}
	if _, derr := menu.GetProperty(menuIDQuit, "nonexistent"); derr == nil {
		t.Fatal("不存在的属性应返回错误")
	}

	needUpdate, derr := menu.AboutToShow(menuIDRoot)
	if derr != nil || needUpdate {
		t.Fatalf("AboutToShow = (%v, %v)，期望 (false, nil)", needUpdate, derr)
	}

	mp := &menuProps{s: s}
	all, derr := mp.GetAll(dbusMenuIface)
	if derr != nil {
		t.Fatalf("menuProps.GetAll: %v", derr)
	}
	if all["Version"].Value() != uint32(3) || all["Status"].Value() != "normal" {
		t.Fatalf("menuProps = %+v", all)
	}
}

func TestDBusMenuEventDispatch(t *testing.T) {
	var events []string
	s := New(Callbacks{
		OnActivate:  func() { events = append(events, "activate") },
		OnPlayPause: func() { events = append(events, "playpause") },
		OnPrev:      func() { events = append(events, "prev") },
		OnNext:      func() { events = append(events, "next") },
		OnQuit:      func() { events = append(events, "quit") },
	}).(*linuxService)
	menu := &dbusMenu{s: s}

	// 非 clicked 事件应被忽略。
	if derr := menu.Event(menuIDQuit, "hovered", dbus.MakeVariant(""), 0); derr != nil {
		t.Fatalf("Event(hovered): %v", derr)
	}
	if len(events) != 0 {
		t.Fatalf("hovered 不应触发回调: %v", events)
	}

	// 点击禁用展示项与分隔符不触发任何回调。
	_ = menu.Event(menuIDTrack, "clicked", dbus.MakeVariant(""), 0)
	_ = menu.Event(menuIDSeparator, "clicked", dbus.MakeVariant(""), 0)
	if len(events) != 0 {
		t.Fatalf("展示项/分隔符不应触发回调: %v", events)
	}

	// 逐项点击触发对应回调。
	for _, id := range []int32{menuIDPlayPause, menuIDPrev, menuIDNext, menuIDOpen, menuIDQuit} {
		if derr := menu.Event(id, "clicked", dbus.MakeVariant(""), 123); derr != nil {
			t.Fatalf("Event(%d): %v", id, derr)
		}
	}
	want := []string{"playpause", "prev", "next", "activate", "quit"}
	if !slices.Equal(events, want) {
		t.Fatalf("回调序列 = %v，期望 %v", events, want)
	}

	// EventGroup 也能正确分发。
	events = nil
	if errs, derr := menu.EventGroup([]menuEvent{
		{ID: menuIDNext, EventID: "clicked"},
		{ID: menuIDPrev, EventID: "hovered"},
		{ID: menuIDOpen, EventID: "clicked"},
	}); derr != nil || len(errs) != 0 {
		t.Fatalf("EventGroup = (%v, %v)", errs, derr)
	}
	if !slices.Equal(events, []string{"next", "activate"}) {
		t.Fatalf("EventGroup 回调序列 = %v，期望 [next activate]", events)
	}
}

func TestSNIActivateAndSecondaryActivate(t *testing.T) {
	var activated, toggled int
	s := New(Callbacks{
		OnActivate:  func() { activated++ },
		OnPlayPause: func() { toggled++ },
	}).(*linuxService)
	item := &sniItem{s: s}

	if derr := item.Activate(10, 20); derr != nil {
		t.Fatalf("Activate: %v", derr)
	}
	if derr := item.SecondaryActivate(10, 20); derr != nil {
		t.Fatalf("SecondaryActivate: %v", derr)
	}
	if activated != 1 || toggled != 1 {
		t.Fatalf("activated=%d toggled=%d，期望均为 1", activated, toggled)
	}

	// nil 回调不 panic。
	emptyItem := &sniItem{s: New(Callbacks{}).(*linuxService)}
	if derr := emptyItem.Activate(0, 0); derr != nil {
		t.Fatalf("nil Activate: %v", derr)
	}
	if derr := emptyItem.SecondaryActivate(0, 0); derr != nil {
		t.Fatalf("nil SecondaryActivate: %v", derr)
	}
}

func TestSNIPropertiesTitleTooltipAndIconPixmap(t *testing.T) {
	s := New(Callbacks{}).(*linuxService)
	props := &sniProps{s: s}

	// 默认属性。
	all, derr := props.GetAll(sniIface)
	if derr != nil {
		t.Fatalf("GetAll: %v", derr)
	}
	if all["Category"].Value() != "ApplicationStatus" {
		t.Fatalf("Category = %v", all["Category"].Value())
	}
	if all["Id"].Value() != defaultAppID {
		t.Fatalf("Id = %v", all["Id"].Value())
	}
	if all["Title"].Value() != defaultAppTitle {
		t.Fatalf("Title = %v", all["Title"].Value())
	}
	if all["Status"].Value() != "Active" {
		t.Fatalf("Status = %v", all["Status"].Value())
	}
	if all["IconName"].Value() != "" {
		t.Fatalf("默认启用内置像素图标时 IconName 应为空字符串，实际 %v", all["IconName"].Value())
	}
	defaultPixmaps, ok := all["IconPixmap"].Value().([]sniPixmap)
	if !ok || len(defaultPixmaps) == 0 {
		t.Fatalf("默认 IconPixmap 应返回内置 Zero 多尺寸图标，实际 %#v", all["IconPixmap"].Value())
	}
	if len(defaultPixmaps) != len(DefaultIconPixmaps()) {
		t.Fatalf("默认 IconPixmap 数量 = %d，期望 %d", len(defaultPixmaps), len(DefaultIconPixmaps()))
	}
	if all["Menu"].Value() != menuPath {
		t.Fatalf("Menu = %v，期望 %s", all["Menu"].Value(), menuPath)
	}
	if all["ItemIsMenu"].Value() != false {
		t.Fatalf("ItemIsMenu = %v，期望 false", all["ItemIsMenu"].Value())
	}

	// 更新曲目与自定义 RGBA 图标（1x1 像素：R=0x11, G=0x22, B=0x33, A=0xFF）。
	rgba := []byte{0x11, 0x22, 0x33, 0xFF}
	s.Update(State{
		Playback: PlaybackPlaying,
		Title:    "七里香",
		Subtitle: "周杰伦",
		IconPixmaps: []IconPixmap{
			{Width: 1, Height: 1, RGBA: rgba},
			{Width: 2, Height: 2, RGBA: []byte{1, 2}}, // 非法长度应被安全忽略
		},
	})
	// 修改调用方原 slice 不应影响内部快照。
	rgba[0] = 0x99

	titleVar, derr := props.Get(sniIface, "Title")
	if derr != nil || titleVar.Value() != "Zero - 七里香" {
		t.Fatalf("Title = (%v, %v)", titleVar.Value(), derr)
	}
	iconNameVar, derr := props.Get(sniIface, "IconName")
	if derr != nil || iconNameVar.Value() != "" {
		t.Fatalf("仅提供 IconPixmaps 时 IconName 应为空字符串，实际 %v", iconNameVar.Value())
	}
	pixmapVar, derr := props.Get(sniIface, "IconPixmap")
	if derr != nil {
		t.Fatalf("Get IconPixmap: %v", derr)
	}
	pixmaps, ok := pixmapVar.Value().([]sniPixmap)
	if !ok || len(pixmaps) != 1 {
		t.Fatalf("IconPixmap = %#v，期望 1 张有效图标", pixmapVar.Value())
	}
	wantARGB := []byte{0xFF, 0x11, 0x22, 0x33}
	if pixmaps[0].Width != 1 || pixmaps[0].Height != 1 || !bytes.Equal(pixmaps[0].Data, wantARGB) {
		t.Fatalf("ARGB 转换错误: got=%+v want=%x", pixmaps[0], wantARGB)
	}

	ttVar, derr := props.Get(sniIface, "ToolTip")
	if derr != nil {
		t.Fatalf("Get ToolTip: %v", derr)
	}
	tt, ok := ttVar.Value().(sniToolTip)
	if !ok || tt.Title != "七里香" || tt.Description != "周杰伦" {
		t.Fatalf("ToolTip = %+v", tt)
	}

	// 自定义 Tooltip 优先级。
	s.Update(State{
		Playback: PlaybackPaused,
		Title:    "七里香",
		Tooltip:  "自定义提示内容",
		IconName: "zero-tray",
	})
	ttVar2, _ := props.Get(sniIface, "ToolTip")
	tt2 := ttVar2.Value().(sniToolTip)
	if tt2.Title != defaultAppTitle || tt2.Description != "自定义提示内容" || tt2.IconName != "zero-tray" {
		t.Fatalf("自定义 ToolTip = %+v", tt2)
	}
}

func TestGracefulDegradationWithoutDBusSession(t *testing.T) {
	s := New(Callbacks{}).(*linuxService)
	s.connectBus = func() (*dbus.Conn, error) {
		return nil, errors.New("dbus session unavailable")
	}

	start := time.Now()
	if err := s.Start(context.Background()); err != nil {
		t.Fatalf("无 D-Bus 会话总线时应优雅降级返回 nil，实际 %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("优雅降级不应阻塞，耗时 %v", elapsed)
	}

	// 降级状态下 Update / Close 均安全无 panic。
	s.Update(State{Playback: PlaybackPlaying, Title: "测试曲目"})
	if err := s.Close(); err != nil {
		t.Fatalf("首次 Close: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("重复 Close 应幂等: %v", err)
	}
}

func TestIntrospectionIncludesSNIAndDBusMenu(t *testing.T) {
	var sniMethods, sniSignals []string
	for _, iface := range sniIntrospection().Interfaces {
		if iface.Name != sniIface {
			continue
		}
		for _, m := range iface.Methods {
			sniMethods = append(sniMethods, m.Name)
		}
		for _, sig := range iface.Signals {
			sniSignals = append(sniSignals, sig.Name)
		}
	}
	for _, want := range []string{"Activate", "SecondaryActivate"} {
		if !slices.Contains(sniMethods, want) {
			t.Fatalf("SNI 内省缺少方法 %s: %v", want, sniMethods)
		}
	}
	for _, want := range []string{"NewTitle", "NewIcon", "NewToolTip", "NewStatus"} {
		if !slices.Contains(sniSignals, want) {
			t.Fatalf("SNI 内省缺少信号 %s: %v", want, sniSignals)
		}
	}

	var menuMethods, menuSignals []string
	for _, iface := range menuIntrospection().Interfaces {
		if iface.Name != dbusMenuIface {
			continue
		}
		for _, m := range iface.Methods {
			menuMethods = append(menuMethods, m.Name)
		}
		for _, sig := range iface.Signals {
			menuSignals = append(menuSignals, sig.Name)
		}
	}
	for _, want := range []string{"GetLayout", "GetGroupProperties", "GetProperty", "Event", "AboutToShow"} {
		if !slices.Contains(menuMethods, want) {
			t.Fatalf("DBusMenu 内省缺少方法 %s: %v", want, menuMethods)
		}
	}
	if !slices.Contains(menuSignals, "LayoutUpdated") {
		t.Fatalf("DBusMenu 内省缺少信号 LayoutUpdated: %v", menuSignals)
	}
}
