package main

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"zero-beat-pet/puppet"
)

const (
	menuCardW      float32 = 232
	menuCardH      float32 = 356
	menuCardRadius float32 = 15
	menuPadX       float32 = 10
	menuPadTop     float32 = 8
	menuPadBot     float32 = 10

	menuWinW = int(menuCardW + menuPadX*2)
	menuWinH = int(menuCardH + menuPadTop + menuPadBot)
)

// MenuPage identifies which page is shown inside the inline frosted-dark right-click menu card.
type MenuPage int

const (
	MenuPageMain MenuPage = iota
	MenuPageNotify
)

// MenuPopupHit identifies every interactive zone inside the custom frosted-dark popover menu.
type MenuPopupHit int

const (
	MenuHitNone MenuPopupHit = iota
	MenuHitOutside
	MenuHitTUI
	MenuHitCoreStart
	MenuHitCoreRestart
	MenuHitCoreStop
	MenuHitVibeAuto
	MenuHitVibeSoft
	MenuHitVibePop
	MenuHitVibeRock
	MenuHitSizeSmall
	MenuHitSizeMedium
	MenuHitSizeLarge
	MenuHitNotifyNav
	MenuHitToggleBubble
	MenuHitToggleOnTop
	MenuHitToggleMute
	MenuHitQuit

	// Page 2 (MenuPageNotify)
	MenuHitNotifyBack
	MenuHitNotifyPreview
	MenuHitNotifySys
	MenuHitNotifySound
	MenuHitNotifyBubble
	MenuHitNotifyCard
	MenuHitCardCornerTL
	MenuHitCardCornerTR
	MenuHitCardCornerBL
	MenuHitCardCornerBR
	MenuHitCardScreen
	MenuHitCardHover
	MenuHitCardClick
	MenuHitCardDoubleClick
)

// MenuPopupState holds the live snapshot rendered inside the custom popover menu.
type MenuPopupState struct {
	Page                 MenuPage
	Online               bool
	CorePID              int
	Playing              bool
	TrackTitle           string
	PlayMode             string
	VibeMode             puppet.VibeMode
	PetSize              int
	PersistentBubble     bool
	AlwaysOnTop          bool
	Muted                bool
	DesktopNotifications bool
	NotifySound          bool
	NotifyPetBubble      bool
	NotifyMusicCard      bool
	MusicCardCorner      string
	MusicCardScreen      string
	MusicCardHover       string
	MusicCardClick       string
	MusicCardDoubleClick string
	HoverHit             MenuPopupHit
	PressedHit           MenuPopupHit
}

// MenuPopupLayout caches all computed DIP rectangles for Page 1 (MenuPageMain).
type MenuPopupLayout struct {
	Card ui.Rect

	HeaderRect ui.Rect

	Div1Y float32
	TUI   ui.Rect

	CoreOnline  bool
	CoreStart   ui.Rect
	CoreRestart ui.Rect
	CoreStop    ui.Rect

	Div2Y      float32
	VibeLabelY float32
	VibeTrack  ui.Rect
	VibePills  [4]ui.Rect
	SizeLabelY float32
	SizeTrack  ui.Rect
	SizePills  [3]ui.Rect

	Div3Y        float32
	NotifyNav    ui.Rect
	ToggleBubble ui.Rect
	ToggleOnTop  ui.Rect
	ToggleMute   ui.Rect

	Div4Y float32
	Quit  ui.Rect
}

// MenuNotifyLayout caches all computed DIP rectangles for Page 2 (MenuPageNotify).
type MenuNotifyLayout struct {
	Card ui.Rect

	BackBtn    ui.Rect
	PreviewBtn ui.Rect

	Div1Y         float32
	ChannelLabelY float32
	NotifySys     ui.Rect
	NotifySound   ui.Rect
	NotifyBubble  ui.Rect
	NotifyCard    ui.Rect

	Div2Y           float32
	CornerLabelY    float32
	CornerTrack     ui.Rect
	CornerPills     [4]ui.Rect
	CardScreen      ui.Rect
	CardHover       ui.Rect
	CardClick       ui.Rect
	CardDoubleClick ui.Rect
}

// menuCardBaseRect returns the card rectangle inside the popup window canvas.
func menuCardBaseRect() ui.Rect {
	return ui.Rect{
		X: menuPadX,
		Y: menuPadTop,
		W: menuCardW,
		H: menuCardH,
	}
}

// FormatNotifySummary builds the compact right-side status summary shown on MenuPageMain's
// "切歌通知" navigation row (e.g. "气泡·卡片", "系统·卡片", "已关").
func FormatNotifySummary(sys, sound, bubble, card bool) string {
	parts := make([]string, 0, 3)
	if sys {
		parts = append(parts, "系统")
	}
	if bubble {
		parts = append(parts, "气泡")
	}
	if card {
		parts = append(parts, "卡片")
	}
	if len(parts) == 0 {
		if sound {
			return "提示音"
		}
		return "已关"
	}
	return strings.Join(parts, "·")
}

// MusicCardScreenLabel returns the concise Chinese label for a screen target preference.
func MusicCardScreenLabel(screen string) string {
	switch strings.ToLower(strings.TrimSpace(screen)) {
	case "", MusicCardScreenCursor:
		return "当前屏"
	case MusicCardScreenPrimary:
		return "主屏"
	case MusicCardScreenPet:
		return "桌宠屏"
	default:
		return truncateRunes(strings.TrimSpace(screen), 10)
	}
}

// MusicCardHoverLabel returns the concise Chinese label for card hover behavior.
func MusicCardHoverLabel(hover string) string {
	switch strings.TrimSpace(hover) {
	case MusicCardHoverPause:
		return "暂停"
	case MusicCardHoverDismiss:
		return "关闭"
	default:
		return "穿透(无)"
	}
}

// MusicCardActionLabel returns the concise Chinese label for card click / double-click actions.
func MusicCardActionLabel(act string) string {
	switch strings.TrimSpace(act) {
	case MusicCardActionDismiss:
		return "关闭"
	case MusicCardActionTogglePlay:
		return "播放/暂停"
	case MusicCardActionNext:
		return "下一曲"
	case MusicCardActionPrev:
		return "上一曲"
	case MusicCardActionOpenTUI:
		return "打开TUI"
	default:
		return "无"
	}
}

// NextMusicCardScreen cycles through: cursor -> primary -> pet -> detected display labels -> cursor.
func NextMusicCardScreen(current string, displays []mygo.Display) string {
	options := make([]string, 0, 3+len(displays))
	options = append(options, MusicCardScreenCursor, MusicCardScreenPrimary, MusicCardScreenPet)
	seen := map[string]bool{
		MusicCardScreenCursor:  true,
		MusicCardScreenPrimary: true,
		MusicCardScreenPet:     true,
	}
	for _, d := range displays {
		lbl := strings.TrimSpace(d.Label)
		if lbl == "" {
			continue
		}
		key := strings.ToLower(lbl)
		if seen[key] {
			continue
		}
		seen[key] = true
		options = append(options, lbl)
	}
	cur := strings.TrimSpace(current)
	for i, opt := range options {
		if strings.EqualFold(opt, cur) {
			return options[(i+1)%len(options)]
		}
	}
	return options[0]
}

// NextMusicCardHover cycles through: none -> pause -> dismiss -> none.
func NextMusicCardHover(current string) string {
	switch strings.TrimSpace(current) {
	case MusicCardHoverNone, "":
		return MusicCardHoverPause
	case MusicCardHoverPause:
		return MusicCardHoverDismiss
	default:
		return MusicCardHoverNone
	}
}

// NextMusicCardAction cycles through: none -> dismiss -> toggle_play -> next -> prev -> open_tui -> none.
func NextMusicCardAction(current string) string {
	order := []string{
		MusicCardActionNone,
		MusicCardActionDismiss,
		MusicCardActionTogglePlay,
		MusicCardActionNext,
		MusicCardActionPrev,
		MusicCardActionOpenTUI,
	}
	cur := normalizeMusicCardAction(current)
	for i, opt := range order {
		if opt == cur {
			return order[(i+1)%len(order)]
		}
	}
	return MusicCardActionNone
}

// ComputeMenuPopupLayout computes exact symmetrical DIP hit boxes inside cardRect for MenuPageMain.
func ComputeMenuPopupLayout(cardRect ui.Rect, online bool) MenuPopupLayout {
	const (
		innerPadX  float32 = 12
		topPad     float32 = 9
		headerH    float32 = 28
		tuiBtnH    float32 = 26
		coreBtnH   float32 = 25
		coreGap    float32 = 6
		captionH   float32 = 12
		captionGap float32 = 3
		segTrackH  float32 = 24
		segInset   float32 = 2
		segGap     float32 = 2
		navRowH    float32 = 25
		toggleRowH float32 = 24
		toggleGap  float32 = 1
		quitRowH   float32 = 26
	)

	ix := cardRect.X + innerPadX
	iw := cardRect.W - innerPadX*2

	y := cardRect.Y + topPad
	headerRect := ui.Rect{X: ix, Y: y, W: iw, H: headerH}
	y += headerH

	div1Y := y + 4
	y = div1Y + 6

	tuiRect := ui.Rect{X: ix, Y: y, W: iw, H: tuiBtnH}
	y += tuiBtnH + 4

	var coreStart, coreRestart, coreStop ui.Rect
	if online {
		halfW := (iw - coreGap) * 0.5
		coreRestart = ui.Rect{X: ix, Y: y, W: halfW, H: coreBtnH}
		coreStop = ui.Rect{X: ix + halfW + coreGap, Y: y, W: halfW, H: coreBtnH}
	} else {
		coreStart = ui.Rect{X: ix, Y: y, W: iw, H: coreBtnH}
	}
	y += coreBtnH

	div2Y := y + 5
	y = div2Y + 6

	vibeLabelY := y
	y += captionH + captionGap
	vibeTrack := ui.Rect{X: ix, Y: y, W: iw, H: segTrackH}
	var vibePills [4]ui.Rect
	vibeW := (iw - segInset*2 - segGap*3) / 4
	for i := 0; i < 4; i++ {
		vibePills[i] = ui.Rect{
			X: ix + segInset + float32(i)*(vibeW+segGap),
			Y: y + segInset,
			W: vibeW,
			H: segTrackH - segInset*2,
		}
	}
	y += segTrackH + 6

	sizeLabelY := y
	y += captionH + captionGap
	sizeTrack := ui.Rect{X: ix, Y: y, W: iw, H: segTrackH}
	var sizePills [3]ui.Rect
	sizeW := (iw - segInset*2 - segGap*2) / 3
	for i := 0; i < 3; i++ {
		sizePills[i] = ui.Rect{
			X: ix + segInset + float32(i)*(sizeW+segGap),
			Y: y + segInset,
			W: sizeW,
			H: segTrackH - segInset*2,
		}
	}
	y += segTrackH

	div3Y := y + 5
	y = div3Y + 5

	notifyNav := ui.Rect{X: ix, Y: y, W: iw, H: navRowH}
	y += navRowH + toggleGap
	toggleBubble := ui.Rect{X: ix, Y: y, W: iw, H: toggleRowH}
	y += toggleRowH + toggleGap
	toggleOnTop := ui.Rect{X: ix, Y: y, W: iw, H: toggleRowH}
	y += toggleRowH + toggleGap
	toggleMute := ui.Rect{X: ix, Y: y, W: iw, H: toggleRowH}
	y += toggleRowH

	div4Y := y + 5
	y = div4Y + 6

	quitRect := ui.Rect{X: ix, Y: y, W: iw, H: quitRowH}

	return MenuPopupLayout{
		Card:         cardRect,
		HeaderRect:   headerRect,
		Div1Y:        div1Y,
		TUI:          tuiRect,
		CoreOnline:   online,
		CoreStart:    coreStart,
		CoreRestart:  coreRestart,
		CoreStop:     coreStop,
		Div2Y:        div2Y,
		VibeLabelY:   vibeLabelY,
		VibeTrack:    vibeTrack,
		VibePills:    vibePills,
		SizeLabelY:   sizeLabelY,
		SizeTrack:    sizeTrack,
		SizePills:    sizePills,
		Div3Y:        div3Y,
		NotifyNav:    notifyNav,
		ToggleBubble: toggleBubble,
		ToggleOnTop:  toggleOnTop,
		ToggleMute:   toggleMute,
		Div4Y:        div4Y,
		Quit:         quitRect,
	}
}

// ComputeMenuNotifyLayout computes exact DIP hit boxes inside cardRect for MenuPageNotify.
func ComputeMenuNotifyLayout(cardRect ui.Rect) MenuNotifyLayout {
	const (
		innerPadX  float32 = 12
		topPad     float32 = 9
		headerH    float32 = 26
		previewW   float32 = 46
		previewH   float32 = 22
		captionH   float32 = 12
		captionGap float32 = 3
		toggleRowH float32 = 23
		toggleGap  float32 = 1
		segTrackH  float32 = 24
		segInset   float32 = 2
		segGap     float32 = 2
		cyclerH    float32 = 28
		cyclerGap  float32 = 4
	)

	ix := cardRect.X + innerPadX
	iw := cardRect.W - innerPadX*2

	y := cardRect.Y + topPad
	backBtn := ui.Rect{X: ix, Y: y, W: iw - previewW - 6, H: headerH}
	previewBtn := ui.Rect{
		X: ix + iw - previewW,
		Y: y + (headerH-previewH)*0.5,
		W: previewW,
		H: previewH,
	}
	y += headerH

	div1Y := y + 5
	y = div1Y + 6

	channelLabelY := y
	y += captionH + captionGap

	notifySys := ui.Rect{X: ix, Y: y, W: iw, H: toggleRowH}
	y += toggleRowH + toggleGap
	notifySound := ui.Rect{X: ix, Y: y, W: iw, H: toggleRowH}
	y += toggleRowH + toggleGap
	notifyBubble := ui.Rect{X: ix, Y: y, W: iw, H: toggleRowH}
	y += toggleRowH + toggleGap
	notifyCard := ui.Rect{X: ix, Y: y, W: iw, H: toggleRowH}
	y += toggleRowH

	div2Y := y + 6
	y = div2Y + 6

	cornerLabelY := y
	y += captionH + captionGap
	cornerTrack := ui.Rect{X: ix, Y: y, W: iw, H: segTrackH}
	var cornerPills [4]ui.Rect
	pillW := (iw - segInset*2 - segGap*3) / 4
	for i := 0; i < 4; i++ {
		cornerPills[i] = ui.Rect{
			X: ix + segInset + float32(i)*(pillW+segGap),
			Y: y + segInset,
			W: pillW,
			H: segTrackH - segInset*2,
		}
	}
	y += segTrackH + 8

	cardScreen := ui.Rect{X: ix, Y: y, W: iw, H: cyclerH}
	y += cyclerH + cyclerGap
	cardHover := ui.Rect{X: ix, Y: y, W: iw, H: cyclerH}
	y += cyclerH + cyclerGap
	cardClick := ui.Rect{X: ix, Y: y, W: iw, H: cyclerH}
	y += cyclerH + cyclerGap
	cardDoubleClick := ui.Rect{X: ix, Y: y, W: iw, H: cyclerH}

	return MenuNotifyLayout{
		Card:            cardRect,
		BackBtn:         backBtn,
		PreviewBtn:      previewBtn,
		Div1Y:           div1Y,
		ChannelLabelY:   channelLabelY,
		NotifySys:       notifySys,
		NotifySound:     notifySound,
		NotifyBubble:    notifyBubble,
		NotifyCard:      notifyCard,
		Div2Y:           div2Y,
		CornerLabelY:    cornerLabelY,
		CornerTrack:     cornerTrack,
		CornerPills:     cornerPills,
		CardScreen:      cardScreen,
		CardHover:       cardHover,
		CardClick:       cardClick,
		CardDoubleClick: cardDoubleClick,
	}
}

type menuTextKey struct {
	text       string
	size       float32
	weight     int
	lineHeight float32
	width      float32
	align      ui.Align
}

// MenuPopupRenderer draws the custom native frosted-dark popover menu using mygo/ui.Painter.
type MenuPopupRenderer struct {
	lastPage         MenuPage
	lastLayout       MenuPopupLayout
	lastNotifyLayout MenuNotifyLayout
	alpha            float32
	textCache        map[menuTextKey]*ui.TextLayout
}

func (r *MenuPopupRenderer) a(col ui.Color) ui.Color {
	if r.alpha >= 0.999 {
		return col
	}
	return col.Alpha(r.alpha)
}

func (r *MenuPopupRenderer) textLayout(text string, font ui.Font, shape ui.TextShape) *ui.TextLayout {
	if r.textCache == nil {
		r.textCache = make(map[menuTextKey]*ui.TextLayout, 64)
	}
	k := menuTextKey{
		text:       text,
		size:       font.Size,
		weight:     font.Weight,
		lineHeight: font.LineHeight,
		width:      shape.Width,
		align:      shape.Align,
	}
	if lay, ok := r.textCache[k]; ok {
		return lay
	}
	if len(r.textCache) > 160 {
		clear(r.textCache)
	}
	lay := ui.ShapeRichTextWith([]ui.Span{{Text: text}}, font, shape)
	r.textCache[k] = lay
	return lay
}

// Prewarm shapes all static popover labels once at startup so the very first right-click
// and page switch open with zero font-shaping latency.
func (r *MenuPopupRenderer) Prewarm() {
	base := menuCardBaseRect()
	lay := ComputeMenuPopupLayout(base, true)
	nlay := ComputeMenuNotifyLayout(base)

	r.textLayout("打开 Zero TUI", ui.Font{Size: 12.0, Weight: 500, LineHeight: 1.2}, ui.TextShape{Width: 0, Align: ui.Start})
	r.textLayout("重启核心", ui.Font{Size: 11.5, Weight: 500, LineHeight: 1.2}, ui.TextShape{Width: 0, Align: ui.Start})
	r.textLayout("停止核心", ui.Font{Size: 11.5, Weight: 500, LineHeight: 1.2}, ui.TextShape{Width: 0, Align: ui.Start})
	r.textLayout("启动核心守护进程", ui.Font{Size: 11.5, Weight: 600, LineHeight: 1.2}, ui.TextShape{Width: 0, Align: ui.Start})
	for _, capText := range []string{"曲风节奏", "桌宠尺寸", "通知通道", "卡片位置"} {
		r.textLayout(capText, ui.Font{Size: 10.0, Weight: 500, LineHeight: 1.2}, ui.TextShape{Width: 0, Align: ui.Start})
	}
	for i, lbl := range []string{"自动", "轻柔", "流行", "Q弹"} {
		for _, w := range []int{500, 600} {
			r.textLayout(lbl, ui.Font{Size: 11.2, Weight: w, LineHeight: 1.18}, ui.TextShape{Width: lay.VibePills[i].W, Align: ui.Center})
		}
	}
	for i, lbl := range []string{"小", "中", "大"} {
		for _, w := range []int{500, 600} {
			r.textLayout(lbl, ui.Font{Size: 11.2, Weight: w, LineHeight: 1.18}, ui.TextShape{Width: lay.SizePills[i].W, Align: ui.Center})
		}
	}
	for i, lbl := range []string{"左上", "右上", "左下", "右下"} {
		for _, w := range []int{500, 600} {
			r.textLayout(lbl, ui.Font{Size: 11.0, Weight: w, LineHeight: 1.18}, ui.TextShape{Width: nlay.CornerPills[i].W, Align: ui.Center})
		}
	}
	for _, lbl := range []string{"切歌通知", "常驻歌词气泡", "始终置顶", "静音"} {
		r.textLayout(lbl, ui.Font{Size: 11.8, Weight: 400, LineHeight: 1.2}, ui.TextShape{Width: 0, Align: ui.Start})
	}
	r.textLayout("切歌通知", ui.Font{Size: 12.0, Weight: 600, LineHeight: 1.2}, ui.TextShape{Width: 0, Align: ui.Start})
	r.textLayout("预览", ui.Font{Size: 10.5, Weight: 600, LineHeight: 1.18}, ui.TextShape{Width: nlay.PreviewBtn.W, Align: ui.Center})
	for _, lbl := range []string{"系统通知", "通知提示音", "桌宠气泡", "音乐卡片", "显示屏幕", "悬停", "单击", "双击"} {
		r.textLayout(lbl, ui.Font{Size: 11.4, Weight: 400, LineHeight: 1.2}, ui.TextShape{Width: 0, Align: ui.Start})
	}
	r.textLayout("退出桌宠", ui.Font{Size: 11.8, Weight: 500, LineHeight: 1.2}, ui.TextShape{Width: 0, Align: ui.Start})
}

// Draw renders the entire frosted-dark popover card inside cardRect at full opacity.
func (r *MenuPopupRenderer) Draw(p *ui.Painter, cardRect ui.Rect, st MenuPopupState) ui.Rect {
	return r.DrawAlpha(p, cardRect, st, 1.0)
}

// DrawAlpha renders the popover card directly into the active GPU pass at the given opacity
// without offscreen FBO layers or Scale() mask-atlas thrashing.
func (r *MenuPopupRenderer) DrawAlpha(p *ui.Painter, cardRect ui.Rect, st MenuPopupState, alpha float32) ui.Rect {
	if alpha <= 0.01 {
		return ui.Rect{}
	}
	if alpha > 1 {
		alpha = 1
	}
	r.alpha = alpha
	r.lastPage = st.Page

	// Soft drop shadow + frosted dark slate card + crisp hairline border
	p.Shadow(cardRect, menuCardRadius, 0, 5, 12, 0, r.a(ui.RGBA(10, 8, 16, 0.44)))
	p.Fill(cardRect, r.a(ui.RGBA(24, 22, 30, 0.95)), menuCardRadius)
	p.Stroke(cardRect, r.a(ui.RGBA(255, 255, 255, 0.14)), menuCardRadius, 1.0)

	if st.Page == MenuPageNotify {
		r.drawNotifyPage(p, cardRect, st)
		return cardRect
	}

	lay := ComputeMenuPopupLayout(cardRect, st.Online)
	r.lastLayout = lay

	// 1) Header: core status + track/mode caption
	r.drawHeader(p, lay, st)

	// Divider 1
	r.drawDivider(p, cardRect, lay.Div1Y)

	// 2) Core & TUI Quick Actions
	r.drawTUIRow(p, lay.TUI, st.HoverHit == MenuHitTUI, st.PressedHit == MenuHitTUI)
	if st.Online {
		r.drawCoreInlineBtn(p, lay.CoreRestart, "重启核心", false, st.HoverHit == MenuHitCoreRestart, st.PressedHit == MenuHitCoreRestart)
		r.drawCoreInlineBtn(p, lay.CoreStop, "停止核心", true, st.HoverHit == MenuHitCoreStop, st.PressedHit == MenuHitCoreStop)
	} else {
		r.drawCoreStartBtn(p, lay.CoreStart, st.HoverHit == MenuHitCoreStart, st.PressedHit == MenuHitCoreStart)
	}

	// Divider 2
	r.drawDivider(p, cardRect, lay.Div2Y)

	// 3) Segmented Pill Selector — 曲风节奏
	r.drawSectionCaption(p, lay.VibeTrack.X+1, lay.VibeLabelY, "曲风节奏")
	vibeItems := [4]struct {
		mode  puppet.VibeMode
		label string
		hit   MenuPopupHit
	}{
		{puppet.VibeAuto, "自动", MenuHitVibeAuto},
		{puppet.VibeSoft, "轻柔", MenuHitVibeSoft},
		{puppet.VibePop, "流行", MenuHitVibePop},
		{puppet.VibeRock, "Q弹", MenuHitVibeRock},
	}
	p.Fill(lay.VibeTrack, r.a(ui.RGBA(255, 255, 255, 0.055)), 8.5)
	for i, item := range vibeItems {
		r.drawSegPill(
			p,
			lay.VibePills[i],
			item.label,
			11.2,
			st.VibeMode == item.mode,
			st.HoverHit == item.hit,
			st.PressedHit == item.hit,
		)
	}

	// 4) Segmented Pill Selector — 桌宠尺寸
	r.drawSectionCaption(p, lay.SizeTrack.X+1, lay.SizeLabelY, "桌宠尺寸")
	sizeItems := [3]struct {
		size  int
		label string
		hit   MenuPopupHit
	}{
		{SizeSmall, "小", MenuHitSizeSmall},
		{SizeMedium, "中", MenuHitSizeMedium},
		{SizeLarge, "大", MenuHitSizeLarge},
	}
	p.Fill(lay.SizeTrack, r.a(ui.RGBA(255, 255, 255, 0.055)), 8.5)
	for i, item := range sizeItems {
		r.drawSegPill(
			p,
			lay.SizePills[i],
			item.label,
			11.2,
			st.PetSize == item.size,
			st.HoverHit == item.hit,
			st.PressedHit == item.hit,
		)
	}

	// Divider 3
	r.drawDivider(p, cardRect, lay.Div3Y)

	// 5) Notification Subpage Entry + Live Toggle Rows
	notifySummary := FormatNotifySummary(st.DesktopNotifications, st.NotifySound, st.NotifyPetBubble, st.NotifyMusicCard)
	r.drawNavRow(p, lay.NotifyNav, "切歌通知", notifySummary, st.HoverHit == MenuHitNotifyNav, st.PressedHit == MenuHitNotifyNav)
	r.drawToggleRow(p, lay.ToggleBubble, "常驻歌词气泡", "bubble", st.PersistentBubble, true, st.HoverHit == MenuHitToggleBubble, st.PressedHit == MenuHitToggleBubble)
	r.drawToggleRow(p, lay.ToggleOnTop, "始终置顶", "pin", st.AlwaysOnTop, true, st.HoverHit == MenuHitToggleOnTop, st.PressedHit == MenuHitToggleOnTop)
	r.drawToggleRow(p, lay.ToggleMute, "静音", "mute", st.Online && st.Muted, st.Online, st.HoverHit == MenuHitToggleMute, st.PressedHit == MenuHitToggleMute)

	// Divider 4
	r.drawDivider(p, cardRect, lay.Div4Y)

	// 6) Danger Action Row — 退出桌宠
	r.drawQuitRow(p, lay.Quit, st.HoverHit == MenuHitQuit, st.PressedHit == MenuHitQuit)

	return cardRect
}

func (r *MenuPopupRenderer) drawNotifyPage(p *ui.Painter, cardRect ui.Rect, st MenuPopupState) {
	lay := ComputeMenuNotifyLayout(cardRect)
	r.lastNotifyLayout = lay

	// 1) Header row: "← 切歌通知" + compact "预览" pill button
	r.drawNotifyHeader(p, lay, st)

	// Divider 1
	r.drawDivider(p, cardRect, lay.Div1Y)

	// 2) Section 1: 4 Notification Channel Toggles (synced to Core Daemon)
	r.drawSectionCaption(p, lay.NotifySys.X+1, lay.ChannelLabelY, "通知通道")
	r.drawCompactToggleRow(p, lay.NotifySys, "系统通知", st.DesktopNotifications, st.Online, st.HoverHit == MenuHitNotifySys, st.PressedHit == MenuHitNotifySys)
	r.drawCompactToggleRow(p, lay.NotifySound, "通知提示音", st.NotifySound, st.Online, st.HoverHit == MenuHitNotifySound, st.PressedHit == MenuHitNotifySound)
	r.drawCompactToggleRow(p, lay.NotifyBubble, "桌宠气泡", st.NotifyPetBubble, st.Online, st.HoverHit == MenuHitNotifyBubble, st.PressedHit == MenuHitNotifyBubble)
	r.drawCompactToggleRow(p, lay.NotifyCard, "音乐卡片", st.NotifyMusicCard, st.Online, st.HoverHit == MenuHitNotifyCard, st.PressedHit == MenuHitNotifyCard)

	// Divider 2
	r.drawDivider(p, cardRect, lay.Div2Y)

	// 3) Section 2: Galgame Card Settings (local pet.json)
	r.drawSectionCaption(p, lay.CornerTrack.X+1, lay.CornerLabelY, "卡片位置")
	cornerItems := [4]struct {
		corner string
		label  string
		hit    MenuPopupHit
	}{
		{MusicCardCornerTopLeft, "左上", MenuHitCardCornerTL},
		{MusicCardCornerTopRight, "右上", MenuHitCardCornerTR},
		{MusicCardCornerBottomLeft, "左下", MenuHitCardCornerBL},
		{MusicCardCornerBottomRight, "右下", MenuHitCardCornerBR},
	}
	curCorner := normalizeCardCorner(st.MusicCardCorner)
	p.Fill(lay.CornerTrack, r.a(ui.RGBA(255, 255, 255, 0.055)), 8.5)
	for i, item := range cornerItems {
		r.drawSegPill(
			p,
			lay.CornerPills[i],
			item.label,
			11.0,
			curCorner == item.corner,
			st.HoverHit == item.hit,
			st.PressedHit == item.hit,
		)
	}

	r.drawCyclerRow(p, lay.CardScreen, "显示屏幕", MusicCardScreenLabel(st.MusicCardScreen), st.HoverHit == MenuHitCardScreen, st.PressedHit == MenuHitCardScreen)
	r.drawCyclerRow(p, lay.CardHover, "悬停", MusicCardHoverLabel(st.MusicCardHover), st.HoverHit == MenuHitCardHover, st.PressedHit == MenuHitCardHover)
	r.drawCyclerRow(p, lay.CardClick, "单击", MusicCardActionLabel(st.MusicCardClick), st.HoverHit == MenuHitCardClick, st.PressedHit == MenuHitCardClick)
	r.drawCyclerRow(p, lay.CardDoubleClick, "双击", MusicCardActionLabel(st.MusicCardDoubleClick), st.HoverHit == MenuHitCardDoubleClick, st.PressedHit == MenuHitCardDoubleClick)
}

// HitTest classifies a popup-window DIP coordinate against the last rendered layout.
func (r *MenuPopupRenderer) HitTest(x, y float32) MenuPopupHit {
	if r.lastPage == MenuPageNotify {
		lay := r.lastNotifyLayout
		if lay.Card.W <= 0 || lay.Card.H <= 0 {
			return MenuHitOutside
		}
		if !pointInRect(x, y, lay.Card) {
			return MenuHitOutside
		}
		switch {
		case pointInRect(x, y, lay.BackBtn):
			return MenuHitNotifyBack
		case pointInRect(x, y, lay.PreviewBtn):
			return MenuHitNotifyPreview
		case pointInRect(x, y, lay.NotifySys):
			return MenuHitNotifySys
		case pointInRect(x, y, lay.NotifySound):
			return MenuHitNotifySound
		case pointInRect(x, y, lay.NotifyBubble):
			return MenuHitNotifyBubble
		case pointInRect(x, y, lay.NotifyCard):
			return MenuHitNotifyCard
		case pointInRect(x, y, lay.CornerPills[0]):
			return MenuHitCardCornerTL
		case pointInRect(x, y, lay.CornerPills[1]):
			return MenuHitCardCornerTR
		case pointInRect(x, y, lay.CornerPills[2]):
			return MenuHitCardCornerBL
		case pointInRect(x, y, lay.CornerPills[3]):
			return MenuHitCardCornerBR
		case pointInRect(x, y, lay.CardScreen):
			return MenuHitCardScreen
		case pointInRect(x, y, lay.CardHover):
			return MenuHitCardHover
		case pointInRect(x, y, lay.CardClick):
			return MenuHitCardClick
		case pointInRect(x, y, lay.CardDoubleClick):
			return MenuHitCardDoubleClick
		default:
			return MenuHitNone
		}
	}

	lay := r.lastLayout
	if lay.Card.W <= 0 || lay.Card.H <= 0 {
		return MenuHitOutside
	}
	if !pointInRect(x, y, lay.Card) {
		return MenuHitOutside
	}
	switch {
	case pointInRect(x, y, lay.TUI):
		return MenuHitTUI
	case lay.CoreOnline && pointInRect(x, y, lay.CoreRestart):
		return MenuHitCoreRestart
	case lay.CoreOnline && pointInRect(x, y, lay.CoreStop):
		return MenuHitCoreStop
	case !lay.CoreOnline && pointInRect(x, y, lay.CoreStart):
		return MenuHitCoreStart
	case pointInRect(x, y, lay.VibePills[0]):
		return MenuHitVibeAuto
	case pointInRect(x, y, lay.VibePills[1]):
		return MenuHitVibeSoft
	case pointInRect(x, y, lay.VibePills[2]):
		return MenuHitVibePop
	case pointInRect(x, y, lay.VibePills[3]):
		return MenuHitVibeRock
	case pointInRect(x, y, lay.SizePills[0]):
		return MenuHitSizeSmall
	case pointInRect(x, y, lay.SizePills[1]):
		return MenuHitSizeMedium
	case pointInRect(x, y, lay.SizePills[2]):
		return MenuHitSizeLarge
	case pointInRect(x, y, lay.NotifyNav):
		return MenuHitNotifyNav
	case pointInRect(x, y, lay.ToggleBubble):
		return MenuHitToggleBubble
	case pointInRect(x, y, lay.ToggleOnTop):
		return MenuHitToggleOnTop
	case pointInRect(x, y, lay.ToggleMute):
		return MenuHitToggleMute
	case pointInRect(x, y, lay.Quit):
		return MenuHitQuit
	default:
		return MenuHitNone
	}
}

// IsHitEnabled reports whether hit is currently clickable in state st.
func (r *MenuPopupRenderer) IsHitEnabled(hit MenuPopupHit, st MenuPopupState) bool {
	switch hit {
	case MenuHitNone, MenuHitOutside:
		return false
	case MenuHitToggleMute, MenuHitNotifySys, MenuHitNotifySound, MenuHitNotifyBubble, MenuHitNotifyCard:
		return st.Online
	case MenuHitCoreStart:
		return !st.Online
	case MenuHitCoreRestart, MenuHitCoreStop:
		return st.Online
	default:
		return true
	}
}

func (r *MenuPopupRenderer) drawDivider(p *ui.Painter, cardRect ui.Rect, y float32) {
	p.Fill(ui.Rect{X: cardRect.X + 12, Y: y, W: cardRect.W - 24, H: 1}, r.a(ui.RGBA(255, 255, 255, 0.085)), 0.5)
}

func (r *MenuPopupRenderer) drawHeader(p *ui.Painter, lay MenuPopupLayout, st MenuPopupState) {
	title := "Zero 核心未运行"
	sub := "点击下方启动核心或打开 TUI"
	if st.Online {
		if st.CorePID > 0 {
			title = fmt.Sprintf("Zero 核心 · PID %d", st.CorePID)
		} else {
			title = "Zero 核心 · 运行中"
		}
		modeText := playModeLabel(st.PlayMode)
		track := strings.TrimSpace(st.TrackTitle)
		if track != "" {
			sub = fmt.Sprintf("♪ %s · %s", truncateRunes(track, 16), modeText)
		} else if st.Playing {
			sub = "正在播放 · " + modeText
		} else {
			sub = "待机中 · " + modeText
		}
	}

	textX := lay.HeaderRect.X
	maxW := lay.HeaderRect.W
	titleLayout := r.textLayout(
		title,
		ui.Font{Size: 12.0, Weight: 600, LineHeight: 1.2},
		ui.TextShape{Width: 0, Align: ui.Start},
	)
	subLayout := r.textLayout(
		sub,
		ui.Font{Size: 10.0, Weight: 400, LineHeight: 1.2},
		ui.TextShape{Width: 0, Align: ui.Start},
	)
	p.Clip(ui.Rect{X: textX, Y: lay.HeaderRect.Y - 1, W: maxW, H: lay.HeaderRect.H + 2}, 0, func() {
		p.TextLayout(titleLayout, textX, lay.HeaderRect.Y, r.a(ui.RGBA(248, 245, 252, 0.96)))
		p.TextLayout(subLayout, textX, lay.HeaderRect.Y+15, r.a(ui.RGBA(188, 182, 200, 0.68)))
	})
}

func (r *MenuPopupRenderer) drawNotifyHeader(p *ui.Painter, lay MenuNotifyLayout, st MenuPopupState) {
	backHover := st.HoverHit == MenuHitNotifyBack
	backPress := st.PressedHit == MenuHitNotifyBack
	if backPress {
		p.Fill(lay.BackBtn, r.a(ui.RGBA(255, 255, 255, 0.13)), 7)
	} else if backHover {
		p.Fill(lay.BackBtn, r.a(ui.RGBA(255, 255, 255, 0.075)), 7)
	}

	arrowCol := ui.RGBA(224, 218, 236, 0.85)
	titleCol := ui.RGBA(248, 245, 252, 0.96)
	if backHover || backPress {
		arrowCol = ui.RGBA(255, 255, 255, 0.98)
		titleCol = ui.RGBA(255, 255, 255, 0.99)
	}
	drawMiniBackIcon(p, lay.BackBtn.X+9, lay.BackBtn.Y+lay.BackBtn.H*0.5, r.a(arrowCol))

	titleLay := r.textLayout(
		"切歌通知",
		ui.Font{Size: 12.0, Weight: 600, LineHeight: 1.2},
		ui.TextShape{Width: 0, Align: ui.Start},
	)
	_, th := titleLay.Size()
	p.TextLayout(titleLay, lay.BackBtn.X+22, lay.BackBtn.Y+(lay.BackBtn.H-th)*0.5, r.a(titleCol))

	// Compact "预览" pill button on the right
	prevHover := st.HoverHit == MenuHitNotifyPreview
	prevPress := st.PressedHit == MenuHitNotifyPreview
	prevBG := ui.RGBA(242, 95, 92, 0.18)
	prevStroke := ui.RGBA(242, 95, 92, 0.42)
	prevText := ui.RGBA(255, 148, 144, 0.96)
	if prevPress {
		prevBG = ui.RGBA(242, 95, 92, 0.36)
		prevStroke = ui.RGBA(255, 128, 124, 0.70)
		prevText = ui.RGBA(255, 255, 255, 0.98)
	} else if prevHover {
		prevBG = ui.RGBA(242, 95, 92, 0.28)
		prevStroke = ui.RGBA(255, 128, 124, 0.58)
		prevText = ui.RGBA(255, 226, 224, 0.98)
	}
	rad := lay.PreviewBtn.H * 0.5
	p.Fill(lay.PreviewBtn, r.a(prevBG), rad)
	p.Stroke(lay.PreviewBtn, r.a(prevStroke), rad, 1.0)
	prevLay := r.textLayout(
		"预览",
		ui.Font{Size: 10.5, Weight: 600, LineHeight: 1.18},
		ui.TextShape{Width: lay.PreviewBtn.W, Align: ui.Center},
	)
	_, pth := prevLay.Size()
	p.TextLayout(prevLay, lay.PreviewBtn.X, lay.PreviewBtn.Y+(lay.PreviewBtn.H-pth)*0.5, r.a(prevText))
}

func (r *MenuPopupRenderer) drawTUIRow(p *ui.Painter, rect ui.Rect, hovered, pressed bool) {
	bg := ui.RGBA(255, 255, 255, 0.045)
	if pressed {
		bg = ui.RGBA(255, 255, 255, 0.14)
	} else if hovered {
		bg = ui.RGBA(255, 255, 255, 0.095)
	}
	p.Fill(rect, r.a(bg), 8)
	if hovered || pressed {
		p.Stroke(rect, r.a(ui.RGBA(255, 255, 255, 0.10)), 8, 1)
	}

	iconRect := ui.Rect{X: rect.X + 7, Y: rect.Y + (rect.H-18)*0.5, W: 18, H: 18}
	iconCol := ui.RGBA(238, 232, 246, 0.90)
	if hovered {
		iconCol = ui.RGBA(255, 255, 255, 0.98)
	}
	drawTUIIcon(p, iconRect, r.a(iconCol))

	lbl := r.textLayout(
		"打开 Zero TUI",
		ui.Font{Size: 12.0, Weight: 500, LineHeight: 1.2},
		ui.TextShape{Width: 0, Align: ui.Start},
	)
	_, th := lbl.Size()
	p.TextLayout(lbl, rect.X+31, rect.Y+(rect.H-th)*0.5, r.a(ui.RGBA(246, 243, 252, 0.95)))

	r.drawRightChevron(p, rect.X+rect.W-12, rect.Y+rect.H*0.5, hovered)
}

func (r *MenuPopupRenderer) drawNavRow(p *ui.Painter, rect ui.Rect, label, summary string, hovered, pressed bool) {
	if pressed {
		p.Fill(rect, r.a(ui.RGBA(255, 255, 255, 0.13)), 7.5)
	} else if hovered {
		p.Fill(rect, r.a(ui.RGBA(255, 255, 255, 0.08)), 7.5)
	}

	iconCol := ui.RGBA(218, 212, 228, 0.80)
	textCol := ui.RGBA(238, 234, 246, 0.92)
	sumCol := ui.RGBA(182, 176, 196, 0.72)
	if hovered {
		iconCol = ui.RGBA(248, 245, 252, 0.96)
		textCol = ui.RGBA(255, 253, 255, 0.98)
		sumCol = ui.RGBA(228, 222, 240, 0.90)
	}
	drawMiniBellIcon(p, rect.X+12, rect.Y+rect.H*0.5, r.a(iconCol))

	lbl := r.textLayout(
		label,
		ui.Font{Size: 11.8, Weight: 400, LineHeight: 1.2},
		ui.TextShape{Width: 0, Align: ui.Start},
	)
	_, th := lbl.Size()
	p.TextLayout(lbl, rect.X+25, rect.Y+(rect.H-th)*0.5, r.a(textCol))

	if summary != "" {
		sumLay := r.textLayout(
			summary,
			ui.Font{Size: 10.0, Weight: 500, LineHeight: 1.2},
			ui.TextShape{Width: 0, Align: ui.Start},
		)
		sw, sth := sumLay.Size()
		p.TextLayout(sumLay, rect.X+rect.W-17-sw, rect.Y+(rect.H-sth)*0.5, r.a(sumCol))
	}

	r.drawRightChevron(p, rect.X+rect.W-10, rect.Y+rect.H*0.5, hovered)
}

func (r *MenuPopupRenderer) drawRightChevron(p *ui.Painter, cx, cy float32, hovered bool) {
	var chev ui.Path
	chev.Cap(ui.RoundCap).Join(ui.RoundJoin)
	chev.MoveTo(cx-2.2, cy-3.4).LineTo(cx+1.5, cy).LineTo(cx-2.2, cy+3.4)
	chevCol := ui.RGBA(205, 198, 216, 0.48)
	if hovered {
		chevCol = ui.RGBA(235, 230, 244, 0.85)
	}
	p.StrokePath(&chev, 1.4, r.a(chevCol))
}

func (r *MenuPopupRenderer) drawCoreInlineBtn(p *ui.Painter, rect ui.Rect, label string, dangerHover, hovered, pressed bool) {
	bg := ui.RGBA(255, 255, 255, 0.05)
	textCol := ui.RGBA(232, 226, 240, 0.88)
	iconCol := ui.RGBA(218, 212, 228, 0.82)
	if pressed {
		if dangerHover {
			bg = ui.RGBA(255, 91, 91, 0.24)
			textCol = ui.RGBA(255, 148, 148, 0.98)
			iconCol = textCol
		} else {
			bg = ui.RGBA(255, 255, 255, 0.15)
			textCol = ui.RGBA(255, 255, 255, 0.98)
			iconCol = textCol
		}
	} else if hovered {
		if dangerHover {
			bg = ui.RGBA(255, 91, 91, 0.15)
			textCol = ui.RGBA(255, 138, 138, 0.96)
			iconCol = textCol
		} else {
			bg = ui.RGBA(255, 255, 255, 0.10)
			textCol = ui.RGBA(252, 250, 255, 0.96)
			iconCol = textCol
		}
	}
	p.Fill(rect, r.a(bg), 8)

	lbl := r.textLayout(
		label,
		ui.Font{Size: 11.5, Weight: 500, LineHeight: 1.2},
		ui.TextShape{Width: 0, Align: ui.Start},
	)
	tw, th := lbl.Size()
	const iconSlot float32 = 13
	const gap float32 = 4
	contentW := iconSlot + gap + tw
	startX := rect.X + (rect.W-contentW)*0.5
	cy := rect.Y + rect.H*0.5

	if dangerHover {
		drawStopSquareIcon(p, startX+iconSlot*0.5, cy, r.a(iconCol))
	} else {
		drawRestartIcon(p, startX+iconSlot*0.5, cy, r.a(iconCol))
	}
	p.TextLayout(lbl, startX+iconSlot+gap, rect.Y+(rect.H-th)*0.5, r.a(textCol))
}

func (r *MenuPopupRenderer) drawCoreStartBtn(p *ui.Painter, rect ui.Rect, hovered, pressed bool) {
	bg := ui.RGBA(255, 91, 91, 0.92)
	if pressed {
		bg = ui.RGBA(224, 68, 68, 0.98)
	} else if hovered {
		bg = ui.RGBA(255, 110, 110, 0.98)
	}
	p.Shadow(rect, 8, 0, 2, 6, 0, r.a(ui.RGBA(255, 91, 91, 0.24)))
	p.Fill(rect, r.a(bg), 8)

	lbl := r.textLayout(
		"启动核心守护进程",
		ui.Font{Size: 11.5, Weight: 600, LineHeight: 1.2},
		ui.TextShape{Width: 0, Align: ui.Start},
	)
	tw, th := lbl.Size()
	const iconSlot float32 = 12
	const gap float32 = 5
	contentW := iconSlot + gap + tw
	startX := rect.X + (rect.W-contentW)*0.5
	cy := rect.Y + rect.H*0.5

	col := r.a(ui.RGBA(255, 255, 255, 0.98))
	drawMiniPlayIcon(p, startX+iconSlot*0.5, cy, col)
	p.TextLayout(lbl, startX+iconSlot+gap, rect.Y+(rect.H-th)*0.5, col)
}

func (r *MenuPopupRenderer) drawSectionCaption(p *ui.Painter, x, y float32, text string) {
	lbl := r.textLayout(
		text,
		ui.Font{Size: 10.0, Weight: 500, LineHeight: 1.2},
		ui.TextShape{Width: 0, Align: ui.Start},
	)
	p.TextLayout(lbl, x, y, r.a(ui.RGBA(182, 176, 196, 0.72)))
}

func (r *MenuPopupRenderer) drawSegPill(p *ui.Painter, rect ui.Rect, label string, fontSize float32, active, hovered, pressed bool) {
	const rad float32 = 6.5
	textCol := ui.RGBA(218, 212, 228, 0.80)
	weight := 500
	if active {
		fillCol := ui.RGBA(255, 91, 91, 0.95)
		if pressed {
			fillCol = ui.RGBA(230, 72, 72, 0.98)
		} else if hovered {
			fillCol = ui.RGBA(255, 108, 108, 0.98)
		}
		p.Shadow(rect, rad, 0, 1.5, 4, 0, r.a(ui.RGBA(255, 91, 91, 0.22)))
		p.Fill(rect, r.a(fillCol), rad)
		textCol = ui.RGBA(255, 255, 255, 0.98)
		weight = 600
	} else if pressed {
		p.Fill(rect, r.a(ui.RGBA(255, 255, 255, 0.14)), rad)
		textCol = ui.RGBA(248, 246, 252, 0.96)
	} else if hovered {
		p.Fill(rect, r.a(ui.RGBA(255, 255, 255, 0.08)), rad)
		textCol = ui.RGBA(244, 240, 250, 0.94)
	}

	lbl := r.textLayout(
		label,
		ui.Font{Size: fontSize, Weight: weight, LineHeight: 1.18},
		ui.TextShape{Width: rect.W, Align: ui.Center},
	)
	_, th := lbl.Size()
	p.TextLayout(lbl, rect.X, rect.Y+(rect.H-th)*0.5, r.a(textCol))
}

func (r *MenuPopupRenderer) drawToggleRow(p *ui.Painter, rect ui.Rect, label, iconKind string, on, enabled, hovered, pressed bool) {
	if enabled {
		if pressed {
			p.Fill(rect, r.a(ui.RGBA(255, 255, 255, 0.13)), 7.5)
		} else if hovered {
			p.Fill(rect, r.a(ui.RGBA(255, 255, 255, 0.08)), 7.5)
		}
	}

	alpha := float32(1.0)
	if !enabled {
		alpha = 0.36
	}
	iconCol := r.a(ui.RGBA(218, 212, 228, 0.80*alpha))
	textCol := r.a(ui.RGBA(238, 234, 246, 0.92*alpha))
	if enabled && hovered {
		iconCol = r.a(ui.RGBA(248, 245, 252, 0.96))
		textCol = r.a(ui.RGBA(255, 253, 255, 0.98))
	}

	iconCX := rect.X + 12
	iconCY := rect.Y + rect.H*0.5
	switch iconKind {
	case "bubble":
		drawMiniBubbleIcon(p, iconCX, iconCY, iconCol)
	case "pin":
		drawMiniPinIcon(p, iconCX, iconCY, iconCol)
	case "mute":
		drawMiniSpeakerIcon(p, iconCX, iconCY, on, iconCol)
	}

	lbl := r.textLayout(
		label,
		ui.Font{Size: 11.8, Weight: 400, LineHeight: 1.2},
		ui.TextShape{Width: 0, Align: ui.Start},
	)
	_, th := lbl.Size()
	p.TextLayout(lbl, rect.X+25, rect.Y+(rect.H-th)*0.5, textCol)

	const (
		swW float32 = 28
		swH float32 = 15
	)
	swRect := ui.Rect{
		X: rect.X + rect.W - swW - 4,
		Y: rect.Y + (rect.H-swH)*0.5,
		W: swW,
		H: swH,
	}
	r.drawToggleSwitch(p, swRect, on, enabled)
}

func (r *MenuPopupRenderer) drawCompactToggleRow(p *ui.Painter, rect ui.Rect, label string, on, enabled, hovered, pressed bool) {
	if enabled {
		if pressed {
			p.Fill(rect, r.a(ui.RGBA(255, 255, 255, 0.13)), 7)
		} else if hovered {
			p.Fill(rect, r.a(ui.RGBA(255, 255, 255, 0.08)), 7)
		}
	}

	alpha := float32(1.0)
	if !enabled {
		alpha = 0.36
	}
	textCol := r.a(ui.RGBA(238, 234, 246, 0.92*alpha))
	if enabled && hovered {
		textCol = r.a(ui.RGBA(255, 253, 255, 0.98))
	}

	lbl := r.textLayout(
		label,
		ui.Font{Size: 11.4, Weight: 400, LineHeight: 1.2},
		ui.TextShape{Width: 0, Align: ui.Start},
	)
	_, th := lbl.Size()
	p.TextLayout(lbl, rect.X+6, rect.Y+(rect.H-th)*0.5, textCol)

	const (
		swW float32 = 26
		swH float32 = 14
	)
	swRect := ui.Rect{
		X: rect.X + rect.W - swW - 4,
		Y: rect.Y + (rect.H-swH)*0.5,
		W: swW,
		H: swH,
	}
	r.drawToggleSwitch(p, swRect, on, enabled)
}

func (r *MenuPopupRenderer) drawCyclerRow(p *ui.Painter, rect ui.Rect, label, value string, hovered, pressed bool) {
	bg := ui.RGBA(255, 255, 255, 0.04)
	if pressed {
		bg = ui.RGBA(255, 255, 255, 0.14)
	} else if hovered {
		bg = ui.RGBA(255, 255, 255, 0.09)
	}
	p.Fill(rect, r.a(bg), 7.5)
	if hovered || pressed {
		p.Stroke(rect, r.a(ui.RGBA(255, 255, 255, 0.10)), 7.5, 1)
	}

	lblCol := ui.RGBA(218, 212, 230, 0.86)
	valCol := ui.RGBA(246, 243, 252, 0.95)
	if hovered {
		lblCol = ui.RGBA(244, 240, 252, 0.96)
		valCol = ui.RGBA(255, 255, 255, 0.99)
	}

	lbl := r.textLayout(
		label,
		ui.Font{Size: 11.4, Weight: 400, LineHeight: 1.2},
		ui.TextShape{Width: 0, Align: ui.Start},
	)
	_, th := lbl.Size()
	p.TextLayout(lbl, rect.X+8, rect.Y+(rect.H-th)*0.5, r.a(lblCol))

	valText := value + " ▸"
	valLay := r.textLayout(
		valText,
		ui.Font{Size: 11.0, Weight: 500, LineHeight: 1.2},
		ui.TextShape{Width: 0, Align: ui.Start},
	)
	vw, vth := valLay.Size()
	p.TextLayout(valLay, rect.X+rect.W-8-vw, rect.Y+(rect.H-vth)*0.5, r.a(valCol))
}

func (r *MenuPopupRenderer) drawToggleSwitch(p *ui.Painter, rect ui.Rect, on, enabled bool) {
	alpha := float32(1.0)
	if !enabled {
		alpha = 0.36
	}
	rad := rect.H * 0.5
	trackCol := ui.RGBA(255, 255, 255, 0.16*alpha)
	if on && enabled {
		trackCol = ui.RGBA(255, 91, 91, 0.95)
	}
	p.Fill(rect, r.a(trackCol), rad)

	const knobInset float32 = 2.0
	knobD := rect.H - knobInset*2
	knobX := rect.X + knobInset
	knobCol := ui.RGBA(232, 228, 240, 0.86*alpha)
	if on && enabled {
		knobX = rect.X + rect.W - knobInset - knobD
		knobCol = ui.RGBA(255, 255, 255, 0.99)
	}
	knobRect := ui.Rect{X: knobX, Y: rect.Y + knobInset, W: knobD, H: knobD}
	if enabled {
		p.Shadow(knobRect, knobD*0.5, 0, 1, 2.5, 0, r.a(ui.RGBA(0, 0, 0, 0.25)))
	}
	p.Fill(knobRect, r.a(knobCol), knobD*0.5)
}

func (r *MenuPopupRenderer) drawQuitRow(p *ui.Painter, rect ui.Rect, hovered, pressed bool) {
	if pressed {
		p.Fill(rect, r.a(ui.RGBA(255, 91, 91, 0.24)), 7.5)
	} else if hovered {
		p.Fill(rect, r.a(ui.RGBA(255, 91, 91, 0.15)), 7.5)
	}

	col := ui.RGBA(255, 126, 126, 0.90)
	if hovered || pressed {
		col = ui.RGBA(255, 152, 152, 0.99)
	}
	col = r.a(col)
	drawQuitIcon(p, rect.X+12, rect.Y+rect.H*0.5, col)

	lbl := r.textLayout(
		"退出桌宠",
		ui.Font{Size: 11.8, Weight: 500, LineHeight: 1.2},
		ui.TextShape{Width: 0, Align: ui.Start},
	)
	_, th := lbl.Size()
	p.TextLayout(lbl, rect.X+25, rect.Y+(rect.H-th)*0.5, col)
}

// --- Pure ui.Path vector icons ---

func drawMiniBackIcon(p *ui.Painter, cx, cy float32, col ui.Color) {
	var arr ui.Path
	arr.Cap(ui.RoundCap).Join(ui.RoundJoin)
	arr.MoveTo(cx+3.6, cy).LineTo(cx-3.4, cy)
	arr.MoveTo(cx-0.4, cy-3.2).LineTo(cx-3.6, cy).LineTo(cx-0.4, cy+3.2)
	p.StrokePath(&arr, 1.45, col)
}

func drawMiniBellIcon(p *ui.Painter, cx, cy float32, col ui.Color) {
	var bell ui.Path
	bell.Cap(ui.RoundCap).Join(ui.RoundJoin)
	bell.MoveTo(cx-4.2, cy+2.4).
		LineTo(cx+4.2, cy+2.4).
		QuadTo(cx+3.2, cy+1.0, cx+3.0, cy-1.0).
		QuadTo(cx+2.8, cy-4.0, cx, cy-4.0).
		QuadTo(cx-2.8, cy-4.0, cx-3.0, cy-1.0).
		QuadTo(cx-3.2, cy+1.0, cx-4.2, cy+2.4).
		Close()
	p.StrokePath(&bell, 1.25, col)

	var clapper ui.Path
	clapper.Cap(ui.RoundCap)
	clapper.MoveTo(cx-1.0, cy+4.2).QuadTo(cx, cy+5.0, cx+1.0, cy+4.2)
	p.StrokePath(&clapper, 1.25, col)
}

func drawMiniPlayIcon(p *ui.Painter, cx, cy float32, col ui.Color) {
	var tri ui.Path
	tri.Join(ui.RoundJoin).
		MoveTo(cx-2.6, cy-4.0).
		LineTo(cx+4.0, cy).
		LineTo(cx-2.6, cy+4.0).
		Close()
	p.FillPath(&tri, col)
}

func drawStopSquareIcon(p *ui.Painter, cx, cy float32, col ui.Color) {
	p.Fill(ui.Rect{X: cx - 3.6, Y: cy - 3.6, W: 7.2, H: 7.2}, col, 1.5)
}

func drawRestartIcon(p *ui.Painter, cx, cy float32, col ui.Color) {
	const r float32 = 4.3
	var arc ui.Path
	arc.Cap(ui.RoundCap).Join(ui.RoundJoin)
	// Smooth 280° circular arc from 35° to 315° (clockwise in screen coords)
	const steps = 16
	const startDeg = 35.0
	const endDeg = 315.0
	for i := 0; i <= steps; i++ {
		deg := startDeg + (endDeg-startDeg)*float64(i)/float64(steps)
		rad := deg * math.Pi / 180.0
		px := cx + r*float32(math.Cos(rad))
		py := cy + r*float32(math.Sin(rad))
		if i == 0 {
			arc.MoveTo(px, py)
		} else {
			arc.LineTo(px, py)
		}
	}
	// Arrowhead at the 315° (top-right) end pointing clockwise
	tipX := cx + r*float32(math.Cos(endDeg*math.Pi/180.0))
	tipY := cy + r*float32(math.Sin(endDeg*math.Pi/180.0))
	arc.MoveTo(tipX-3.0, tipY-0.4).LineTo(tipX+0.4, tipY+0.2).LineTo(tipX-0.3, tipY-3.1)
	p.StrokePath(&arc, 1.4, col)
}

func drawMiniBubbleIcon(p *ui.Painter, cx, cy float32, col ui.Color) {
	var b ui.Path
	b.Cap(ui.RoundCap).Join(ui.RoundJoin)
	b.MoveTo(cx-3.2, cy-4.0).
		LineTo(cx+3.2, cy-4.0).
		QuadTo(cx+5.0, cy-4.0, cx+5.0, cy-2.2).
		LineTo(cx+5.0, cy+1.0).
		QuadTo(cx+5.0, cy+2.8, cx+3.2, cy+2.8).
		LineTo(cx+0.8, cy+2.8).
		LineTo(cx-1.6, cy+4.8).
		LineTo(cx-1.6, cy+2.8).
		LineTo(cx-3.2, cy+2.8).
		QuadTo(cx-5.0, cy+2.8, cx-5.0, cy+1.0).
		LineTo(cx-5.0, cy-2.2).
		QuadTo(cx-5.0, cy-4.0, cx-3.2, cy-4.0).
		Close()
	p.StrokePath(&b, 1.3, col)
}

func drawMiniPinIcon(p *ui.Painter, cx, cy float32, col ui.Color) {
	var pin ui.Path
	pin.Cap(ui.RoundCap).Join(ui.RoundJoin)
	pin.MoveTo(cx-3.2, cy-4.2).LineTo(cx+3.2, cy-4.2)
	pin.MoveTo(cx-2.1, cy-4.2).LineTo(cx-2.1, cy-0.6).LineTo(cx-3.8, cy+1.2).LineTo(cx+3.8, cy+1.2).LineTo(cx+2.1, cy-0.6).LineTo(cx+2.1, cy-4.2)
	pin.MoveTo(cx, cy+1.2).LineTo(cx, cy+4.8)
	p.StrokePath(&pin, 1.3, col)
}

func drawMiniSpeakerIcon(p *ui.Painter, cx, cy float32, muted bool, col ui.Color) {
	var sp ui.Path
	sp.Cap(ui.RoundCap).Join(ui.RoundJoin)
	sp.MoveTo(cx-5.0, cy-1.8).
		LineTo(cx-2.6, cy-1.8).
		LineTo(cx+0.4, cy-4.2).
		LineTo(cx+0.4, cy+4.2).
		LineTo(cx-2.6, cy+1.8).
		LineTo(cx-5.0, cy+1.8).
		Close()
	p.StrokePath(&sp, 1.25, col)

	var detail ui.Path
	detail.Cap(ui.RoundCap).Join(ui.RoundJoin)
	if muted {
		detail.MoveTo(cx+2.4, cy-2.2).LineTo(cx+5.6, cy+2.2)
		detail.MoveTo(cx+5.6, cy-2.2).LineTo(cx+2.4, cy+2.2)
	} else {
		detail.MoveTo(cx+2.6, cy-2.4).QuadTo(cx+4.5, cy, cx+2.6, cy+2.4)
		detail.MoveTo(cx+4.3, cy-3.8).QuadTo(cx+6.8, cy, cx+4.3, cy+3.8)
	}
	p.StrokePath(&detail, 1.3, col)
}

func drawQuitIcon(p *ui.Painter, cx, cy float32, col ui.Color) {
	var ex ui.Path
	ex.Cap(ui.RoundCap).Join(ui.RoundJoin)
	ex.MoveTo(cx+0.2, cy-4.2).
		LineTo(cx-3.2, cy-4.2).
		QuadTo(cx-4.6, cy-4.2, cx-4.6, cy-2.8).
		LineTo(cx-4.6, cy+2.8).
		QuadTo(cx-4.6, cy+4.2, cx-3.2, cy+4.2).
		LineTo(cx+0.2, cy+4.2)
	ex.MoveTo(cx-1.2, cy).LineTo(cx+4.8, cy)
	ex.MoveTo(cx+2.4, cy-2.5).LineTo(cx+4.9, cy).LineTo(cx+2.4, cy+2.5)
	p.StrokePath(&ex, 1.4, col)
}
