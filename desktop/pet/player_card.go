package main

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	playerCardW      float32 = 232
	playerCardH      float32 = 54
	playerCardRadius float32 = 16
	playerCardGap    float32 = 6
	playerCardPadBot float32 = 16
)

// PlayerCardHit identifies an interactive zone inside the bottom hover mini control card.
type PlayerCardHit int

const (
	PlayerCardNone PlayerCardHit = iota
	PlayerCardMode
	PlayerCardPrev
	PlayerCardPlay
	PlayerCardNext
	PlayerCardReplay
	PlayerCardProgress
)

// PlayerCardState carries the per-frame visual state for the minimalist bottom control card.
type PlayerCardState struct {
	Online     bool
	Playing    bool
	Mode       string  // ordered, list_loop, loop_one, shuffle
	Progress   float32 // 0..1
	DurationMS int64
	HoverHit   PlayerCardHit
	PressedHit PlayerCardHit
	HoverX     float32 // window-space pointer X for subtle seek preview
}

// PlayerCardLayout holds the exact DIP rectangles of the card and all interactive zones.
type PlayerCardLayout struct {
	Card          ui.Rect
	Mode          ui.Rect
	Prev          ui.Rect
	Play          ui.Rect
	Next          ui.Rect
	Replay        ui.Rect
	ProgressHit   ui.Rect
	ProgressTrack ui.Rect
}

// ComputePlayerCardLayout computes symmetrical hit boxes for the 5 vector buttons
// and the sleek bottom progress seek bar inside cardRect.
func ComputePlayerCardLayout(cardRect ui.Rect) PlayerCardLayout {
	const (
		btnSize  float32 = 28
		playSize float32 = 30
		btnGap   float32 = 13
	)
	totalRowW := btnSize*4 + playSize + btnGap*4
	startX := cardRect.X + (cardRect.W-totalRowW)*0.5
	rowCY := cardRect.Y + 22

	modeRect := ui.Rect{X: startX, Y: rowCY - btnSize*0.5, W: btnSize, H: btnSize}
	prevRect := ui.Rect{X: modeRect.X + btnSize + btnGap, Y: rowCY - btnSize*0.5, W: btnSize, H: btnSize}
	playRect := ui.Rect{X: prevRect.X + btnSize + btnGap, Y: rowCY - playSize*0.5, W: playSize, H: playSize}
	nextRect := ui.Rect{X: playRect.X + playSize + btnGap, Y: rowCY - btnSize*0.5, W: btnSize, H: btnSize}
	replayRect := ui.Rect{X: nextRect.X + btnSize + btnGap, Y: rowCY - btnSize*0.5, W: btnSize, H: btnSize}

	trackPadX := float32(16)
	trackW := cardRect.W - trackPadX*2
	if trackW < 40 {
		trackW = 40
	}
	progressTrack := ui.Rect{
		X: cardRect.X + (cardRect.W-trackW)*0.5,
		Y: cardRect.Y + cardRect.H - 10,
		W: trackW,
		H: 3.0,
	}
	progressHit := ui.Rect{
		X: cardRect.X + 10,
		Y: cardRect.Y + 38.5,
		W: cardRect.W - 20,
		H: cardRect.H - 38.5,
	}

	return PlayerCardLayout{
		Card:          cardRect,
		Mode:          modeRect,
		Prev:          prevRect,
		Play:          playRect,
		Next:          nextRect,
		Replay:        replayRect,
		ProgressHit:   progressHit,
		ProgressTrack: progressTrack,
	}
}

// PlayerCardRenderer draws the minimalist lockscreen-style floating control card
// (5 crisp vector buttons + seekable progress track, zero song title text).
type PlayerCardRenderer struct {
	lastLayout   PlayerCardLayout
	lastCardRect ui.Rect
}

// Draw renders the control card with slide-in animation and returns its bounding rect.
func (r *PlayerCardRenderer) Draw(p *ui.Painter, baseRect ui.Rect, st PlayerCardState, alpha float32) ui.Rect {
	if alpha <= 0.01 || baseRect.W < 80 || baseRect.H < 30 {
		r.lastLayout = PlayerCardLayout{}
		r.lastCardRect = ui.Rect{}
		return ui.Rect{}
	}

	if alpha > 1 {
		alpha = 1
	}
	slideY := (1 - alpha) * 4
	cardRect := ui.Rect{
		X: baseRect.X,
		Y: baseRect.Y + slideY,
		W: baseRect.W,
		H: baseRect.H,
	}
	lay := ComputePlayerCardLayout(cardRect)
	r.lastLayout = lay
	r.lastCardRect = cardRect

	// Soft drop shadow + frosted dark slate pill surface + crisp hairline border
	p.Shadow(cardRect, playerCardRadius, 0, 4, 12, 0, s.RGBA(14, 12, 20, 0.34*alpha))
	p.Fill(cardRect, s.RGBA(24, 22, 30, 0.92*alpha), playerCardRadius)
	p.Border(cardRect, s.RGBA(255, 255, 255, 0.13*alpha), 1.0, playerCardRadius)

	// 1) Play Mode button
	r.drawIconPill(p, lay.Mode, st.Online, st.HoverHit == PlayerCardMode, st.PressedHit == PlayerCardMode, alpha)
	modeCol := controlIconColor(st.Online, st.HoverHit == PlayerCardMode, alpha)
	drawModeIcon(p, lay.Mode, st.Mode, modeCol, alpha, st.Online)

	// 2) Prev (|◀) button
	r.drawIconPill(p, lay.Prev, st.Online, st.HoverHit == PlayerCardPrev, st.PressedHit == PlayerCardPrev, alpha)
	prevCol := controlIconColor(st.Online, st.HoverHit == PlayerCardPrev, alpha)
	drawPrevIcon(p, lay.Prev, prevCol)

	// 3) Play / Pause prominent coral-red circular accent button (always clickable: toggles or starts core)
	playBG := s.RGBA(255, 91, 91, 0.96*alpha)
	if st.PressedHit == PlayerCardPlay {
		playBG = s.RGBA(229, 73, 73, 0.98*alpha)
	} else if st.HoverHit == PlayerCardPlay {
		playBG = s.RGBA(255, 112, 112, 1.0*alpha)
	}
	p.Shadow(lay.Play, lay.Play.W*0.5, 0, 2, 6, 0, s.RGBA(255, 91, 91, 0.26*alpha))
	p.Fill(lay.Play, playBG, lay.Play.W*0.5)
	playIconCol := s.RGBA(255, 255, 255, 0.98*alpha)
	if st.Online && st.Playing {
		drawPauseIcon(p, lay.Play, playIconCol)
	} else {
		drawPlayIcon(p, lay.Play, playIconCol)
	}

	// 4) Next (▶|) button
	r.drawIconPill(p, lay.Next, st.Online, st.HoverHit == PlayerCardNext, st.PressedHit == PlayerCardNext, alpha)
	nextCol := controlIconColor(st.Online, st.HoverHit == PlayerCardNext, alpha)
	drawNextIcon(p, lay.Next, nextCol)

	// 5) Replay from start (↺) button
	r.drawIconPill(p, lay.Replay, st.Online, st.HoverHit == PlayerCardReplay, st.PressedHit == PlayerCardReplay, alpha)
	replayCol := controlIconColor(st.Online, st.HoverHit == PlayerCardReplay, alpha)
	drawReplayIcon(p, lay.Replay, replayCol)

	// 6) Sleek rounded progress bar (seekable when online && DurationMS > 0)
	r.drawProgressBar(p, lay.ProgressTrack, st, alpha)

	return cardRect
}

// HitTest classifies a window-space point against the last rendered card layout.
func (r *PlayerCardRenderer) HitTest(x, y float32) PlayerCardHit {
	if r.lastCardRect.W <= 0 || r.lastCardRect.H <= 0 {
		return PlayerCardNone
	}
	lay := r.lastLayout
	switch {
	case pointInRect(x, y, lay.Play):
		return PlayerCardPlay
	case pointInRect(x, y, lay.Prev):
		return PlayerCardPrev
	case pointInRect(x, y, lay.Next):
		return PlayerCardNext
	case pointInRect(x, y, lay.Mode):
		return PlayerCardMode
	case pointInRect(x, y, lay.Replay):
		return PlayerCardReplay
	case pointInRect(x, y, lay.ProgressHit):
		return PlayerCardProgress
	default:
		return PlayerCardNone
	}
}

// SeekFraction maps a window-space X coordinate onto [0, 1] along the progress track.
func (r *PlayerCardRenderer) SeekFraction(x float32) float32 {
	tr := r.lastLayout.ProgressTrack
	if tr.W <= 0 {
		return 0
	}
	frac := (x - tr.X) / tr.W
	if frac < 0 {
		return 0
	}
	if frac > 1 {
		return 1
	}
	return frac
}

func (r *PlayerCardRenderer) drawIconPill(p *ui.Painter, rect ui.Rect, enabled, hovered, pressed bool, alpha float32) {
	if !enabled {
		return
	}
	if pressed {
		p.Fill(rect, s.RGBA(255, 255, 255, 0.20*alpha), rect.W*0.5)
	} else if hovered {
		p.Fill(rect, s.RGBA(255, 255, 255, 0.12*alpha), rect.W*0.5)
	}
}

func controlIconColor(enabled, hovered bool, alpha float32) s.Color {
	if !enabled {
		return s.RGBA(218, 212, 226, 0.34*alpha)
	}
	if hovered {
		return s.RGBA(255, 252, 254, 0.98*alpha)
	}
	return s.RGBA(236, 230, 242, 0.88*alpha)
}

func (r *PlayerCardRenderer) drawProgressBar(p *ui.Painter, track ui.Rect, st PlayerCardState, alpha float32) {
	seekable := st.Online && st.DurationMS > 0
	hovered := seekable && (st.HoverHit == PlayerCardProgress || st.PressedHit == PlayerCardProgress)

	bar := track
	if hovered {
		bar.Y -= 0.5
		bar.H = 4.0
	}
	rad := bar.H * 0.5

	// Track background
	trackAlpha := float32(0.11)
	if hovered {
		trackAlpha = 0.17
	}
	p.Fill(bar, s.RGBA(255, 255, 255, trackAlpha*alpha), rad)

	// Optional subtle hover seek preview highlight
	if hovered && st.HoverX > bar.X {
		hoverW := st.HoverX - bar.X
		if hoverW > bar.W {
			hoverW = bar.W
		}
		if hoverW >= bar.H {
			p.Fill(ui.Rect{X: bar.X, Y: bar.Y, W: hoverW, H: bar.H}, s.RGBA(255, 255, 255, 0.16*alpha), rad)
		}
	}

	prog := st.Progress
	if !seekable || prog < 0 {
		prog = 0
	} else if prog > 1 {
		prog = 1
	}
	if prog > 0 {
		fillW := bar.W * prog
		if fillW < bar.H {
			fillW = bar.H
		}
		fillCol := s.RGBA(255, 91, 91, 0.95*alpha)
		if hovered {
			fillCol = s.RGBA(255, 112, 112, 0.99*alpha)
		}
		p.Fill(ui.Rect{X: bar.X, Y: bar.Y, W: fillW, H: bar.H}, fillCol, rad)
	}

	if hovered {
		thumbX := bar.X + bar.W*prog
		thumbY := bar.Y + bar.H*0.5
		var thumb ui.Path
		thumb.Circle(thumbX, thumbY, 3.6)
		p.FillPath(&thumb, s.RGBA(255, 255, 255, 0.98*alpha))
		var core ui.Path
		core.Circle(thumbX, thumbY, 2.2)
		p.FillPath(&core, s.RGBA(255, 91, 91, 0.98*alpha))
	}
}

func drawPrevIcon(p *ui.Painter, rect ui.Rect, col s.Color) {
	cx := rect.X + rect.W*0.5
	cy := rect.Y + rect.H*0.5
	// Vertical bar on left
	p.Fill(ui.Rect{X: cx - 5.0, Y: cy - 4.5, W: 1.8, H: 9.0}, col, 0.9)
	// Left-pointing triangle
	var tri ui.Path
	tri.Join(ui.RoundJoin).
		MoveTo(cx+4.7, cy-4.5).
		LineTo(cx-2.2, cy).
		LineTo(cx+4.7, cy+4.5).
		Close()
	p.FillPath(&tri, col)
}

func drawNextIcon(p *ui.Painter, rect ui.Rect, col s.Color) {
	cx := rect.X + rect.W*0.5
	cy := rect.Y + rect.H*0.5
	// Right-pointing triangle
	var tri ui.Path
	tri.Join(ui.RoundJoin).
		MoveTo(cx-4.7, cy-4.5).
		LineTo(cx+2.2, cy).
		LineTo(cx-4.7, cy+4.5).
		Close()
	p.FillPath(&tri, col)
	// Vertical bar on right
	p.Fill(ui.Rect{X: cx + 3.2, Y: cy - 4.5, W: 1.8, H: 9.0}, col, 0.9)
}

func drawPlayIcon(p *ui.Painter, rect ui.Rect, col s.Color) {
	cx := rect.X + rect.W*0.5
	cy := rect.Y + rect.H*0.5
	// Optically centered play triangle (+0.9px X bias)
	var tri ui.Path
	tri.Join(ui.RoundJoin).
		MoveTo(cx-3.1, cy-5.2).
		LineTo(cx+5.2, cy).
		LineTo(cx-3.1, cy+5.2).
		Close()
	p.FillPath(&tri, col)
}

func drawPauseIcon(p *ui.Painter, rect ui.Rect, col s.Color) {
	cx := rect.X + rect.W*0.5
	cy := rect.Y + rect.H*0.5
	p.Fill(ui.Rect{X: cx - 3.7, Y: cy - 5.0, W: 2.6, H: 10.0}, col, 1.1)
	p.Fill(ui.Rect{X: cx + 1.1, Y: cy - 5.0, W: 2.6, H: 10.0}, col, 1.1)
}

func drawReplayIcon(p *ui.Painter, rect ui.Rect, col s.Color) {
	cx := rect.X + rect.W*0.5
	cy := rect.Y + rect.H*0.5
	const r float32 = 4.9

	var arc ui.Path
	arc.Cap(ui.RoundCap).Join(ui.RoundJoin)
	// Smooth ~280° counterclockwise circular arc ending at top-left (~225° in screen coords)
	const steps = 18
	const startDeg = 145.0
	const endDeg = -135.0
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
	// Crisp counterclockwise arrowhead at the top-left end (-135° = 225°) pointing down-left
	tipX := cx + r*float32(math.Cos(endDeg*math.Pi/180.0))
	tipY := cy + r*float32(math.Sin(endDeg*math.Pi/180.0))
	arc.MoveTo(tipX+0.2, tipY-3.1).LineTo(tipX-0.5, tipY+0.4).LineTo(tipX+3.0, tipY+0.5)
	p.StrokePath(&arc, 1.55, col)
}

func drawTUIIcon(p *ui.Painter, rect ui.Rect, col s.Color) {
	cx := rect.X + rect.W*0.5
	cy := rect.Y + rect.H*0.5
	var prompt ui.Path
	prompt.Cap(ui.RoundCap).Join(ui.RoundJoin)
	// ">" chevron
	prompt.MoveTo(cx-5.0, cy-3.2).LineTo(cx-1.0, cy).LineTo(cx-5.0, cy+3.2)
	// "_" cursor bar
	prompt.MoveTo(cx+0.8, cy+3.2).LineTo(cx+5.2, cy+3.2)
	p.StrokePath(&prompt, 1.75, col)
}

func drawModeIcon(p *ui.Painter, rect ui.Rect, mode string, col s.Color, alpha float32, online bool) {
	cx := rect.X + rect.W*0.5
	cy := rect.Y + rect.H*0.5

	switch mode {
	case "shuffle":
		var sh ui.Path
		sh.Cap(ui.RoundCap).Join(ui.RoundJoin)
		// Top-left to bottom-right smooth cross
		sh.MoveTo(cx-5.5, cy-3.4).
			LineTo(cx-2.4, cy-3.4).
			LineTo(cx+2.2, cy+3.4).
			LineTo(cx+5.2, cy+3.4)
		// Bottom-left to top-right smooth cross
		sh.MoveTo(cx-5.5, cy+3.4).
			LineTo(cx-2.4, cy+3.4).
			LineTo(cx+2.2, cy-3.4).
			LineTo(cx+5.2, cy-3.4)
		// Arrowheads on right
		sh.MoveTo(cx+3.3, cy-5.2).LineTo(cx+5.5, cy-3.4).LineTo(cx+3.3, cy-1.6)
		sh.MoveTo(cx+3.3, cy+1.6).LineTo(cx+5.5, cy+3.4).LineTo(cx+3.3, cy+5.2)
		p.StrokePath(&sh, 1.5, col)

	case "ordered":
		var seq ui.Path
		seq.Cap(ui.RoundCap).Join(ui.RoundJoin)
		// Top sequence bar with forward arrow
		seq.MoveTo(cx-5.5, cy-2.8).LineTo(cx+4.8, cy-2.8)
		seq.MoveTo(cx+2.7, cy-4.8).LineTo(cx+5.1, cy-2.8).LineTo(cx+2.7, cy-0.8)
		// Second sequence bar
		seq.MoveTo(cx-5.5, cy+1.2).LineTo(cx+2.0, cy+1.2)
		// Third sequence bar
		seq.MoveTo(cx-5.5, cy+4.4).LineTo(cx+0.2, cy+4.4)
		p.StrokePath(&seq, 1.55, col)

	case "loop_one":
		drawLoopArrows(p, cx, cy, col)
		// Crisp miniature coral-accent "1" in the center of the loop
		accent := s.RGBA(255, 102, 102, 0.98*alpha)
		if !online {
			accent = col
		}
		var one ui.Path
		one.Cap(ui.RoundCap).Join(ui.RoundJoin)
		one.MoveTo(cx-0.9, cy-1.3).LineTo(cx+0.2, cy-2.2).LineTo(cx+0.2, cy+2.0)
		p.StrokePath(&one, 1.5, accent)

	default: // "list_loop" (and fallback)
		drawLoopArrows(p, cx, cy, col)
	}
}

func drawLoopArrows(p *ui.Painter, cx, cy float32, col s.Color) {
	var lp ui.Path
	lp.Cap(ui.RoundCap).Join(ui.RoundJoin)
	// Upper track going right with left hook
	lp.MoveTo(cx-5.4, cy-0.6).
		LineTo(cx-5.4, cy-1.6).
		QuadTo(cx-5.4, cy-3.8, cx-3.2, cy-3.8).
		LineTo(cx+4.8, cy-3.8)
	// Top-right arrowhead
	lp.MoveTo(cx+2.9, cy-5.5).LineTo(cx+5.1, cy-3.8).LineTo(cx+2.9, cy-2.1)

	// Lower track going left with right hook
	lp.MoveTo(cx+5.4, cy+0.6).
		LineTo(cx+5.4, cy+1.6).
		QuadTo(cx+5.4, cy+3.8, cx+3.2, cy+3.8).
		LineTo(cx-4.8, cy+3.8)
	// Bottom-left arrowhead
	lp.MoveTo(cx-2.9, cy+2.1).LineTo(cx-5.1, cy+3.8).LineTo(cx-2.9, cy+5.5)
	p.StrokePath(&lp, 1.48, col)
}

func nextPlayMode(current string) (mode, label string) {
	switch current {
	case "ordered":
		return "list_loop", "列表循环"
	case "list_loop":
		return "loop_one", "单曲循环"
	case "loop_one":
		return "shuffle", "随机播放"
	case "shuffle":
		return "ordered", "顺序播放"
	default:
		return "list_loop", "列表循环"
	}
}

func playModeLabel(mode string) string {
	switch mode {
	case "ordered":
		return "顺序播放"
	case "list_loop":
		return "列表循环"
	case "loop_one":
		return "单曲循环"
	case "shuffle":
		return "随机播放"
	default:
		return "列表循环"
	}
}
