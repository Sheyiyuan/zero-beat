package main

import (
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"
)

const (
	cardWinW       = 368
	cardWinH       = 92
	cardBodyW      = 332
	cardBodyH      = 68
	cardBodyRadius = 12

	cardBaseX      float32 = (cardWinW - cardBodyW) * 0.5 // 18px symmetric shadow room
	cardBaseY      float32 = (cardWinH - cardBodyH) * 0.5 // 12px top/bottom shadow room
	cardSlideDist  float32 = 44
	cardEdgePadX           = 0
	cardEdgePadY           = 6
	cardAccentBarW float32 = 3
	cardCoverSize  float32 = 48
	cardCoverRad   float32 = 8

	cardSlideInDur        = 300 * time.Millisecond
	cardSlideOutDur       = 260 * time.Millisecond
	cardSwapFadeDur       = 140 * time.Millisecond
	cardDoubleClickWindow = 220 * time.Millisecond
)

// MusicCardTrack describes the track metadata shown in the Galgame slide-in music card.
type MusicCardTrack struct {
	SongID    string
	Title     string
	Artist    string
	Album     string
	Badge     string
	CoverPath string
}

// Subtitle returns the formatted secondary metadata line ("Artist · Album", "Artist", or fallback).
func (t MusicCardTrack) Subtitle() string {
	artist := strings.TrimSpace(t.Artist)
	album := strings.TrimSpace(t.Album)
	switch {
	case artist != "" && album != "":
		return artist + " · " + album
	case artist != "":
		return artist
	case album != "":
		return album
	default:
		return "Zero Beat"
	}
}

type musicCardPhase int

const (
	cardPhaseHidden musicCardPhase = iota
	cardPhaseSlideIn
	cardPhaseHold
	cardPhaseSlideOut
)

// musicCardState is the pure, headless-testable animation state machine for the Galgame card.
type musicCardState struct {
	phase         musicCardPhase
	phaseElapsed  time.Duration
	holdDuration  time.Duration
	hovered       bool
	hoverBehavior string
	corner        string
	track         MusicCardTrack
	swapping      bool
	swapElapsed   time.Duration
}

func newMusicCardState() musicCardState {
	return musicCardState{
		holdDuration:  MusicCardDefaultDurationMS * time.Millisecond,
		hoverBehavior: MusicCardHoverNone,
		corner:        MusicCardCornerTopLeft,
	}
}

func normalizeCardDuration(durationMS int) time.Duration {
	if durationMS <= 0 {
		durationMS = MusicCardDefaultDurationMS
	} else if durationMS < MusicCardMinDurationMS {
		durationMS = MusicCardMinDurationMS
	} else if durationMS > MusicCardMaxDurationMS {
		durationMS = MusicCardMaxDurationMS
	}
	return time.Duration(durationMS) * time.Millisecond
}

func normalizeCardCorner(corner string) string {
	switch strings.TrimSpace(corner) {
	case MusicCardCornerTopLeft, MusicCardCornerTopRight, MusicCardCornerBottomLeft, MusicCardCornerBottomRight:
		return strings.TrimSpace(corner)
	default:
		return MusicCardCornerTopLeft
	}
}

func isRightCorner(corner string) bool {
	return corner == MusicCardCornerTopRight || corner == MusicCardCornerBottomRight
}

// Show displays or refreshes the card with track. Returns needShow=true when transitioning
// from hidden to visible (caller should position and ShowInactive the overlay window).
func (s *musicCardState) Show(track MusicCardTrack, durationMS int, corner, hoverBehavior string) (needShow bool) {
	s.holdDuration = normalizeCardDuration(durationMS)
	s.corner = normalizeCardCorner(corner)
	if hoverBehavior != "" {
		s.hoverBehavior = hoverBehavior
	}
	if strings.TrimSpace(track.Title) == "" {
		track.Title = "未知曲目"
	}
	track.SongID = strings.TrimSpace(track.SongID)
	track.CoverPath = strings.TrimSpace(track.CoverPath)

	if s.phase == cardPhaseHidden {
		s.track = track
		s.phase = cardPhaseSlideIn
		s.phaseElapsed = 0
		s.hovered = false
		s.swapping = false
		s.swapElapsed = 0
		return true
	}

	// Already visible (slideIn / hold / slideOut): stay visible without retreating,
	// swap content in place with a quick 140ms refresh crossfade, and reset hold timer.
	s.track = track
	s.swapping = true
	s.swapElapsed = 0

	switch s.phase {
	case cardPhaseSlideOut:
		outT := float64(s.phaseElapsed) / float64(cardSlideOutDur)
		if outT < 0 {
			outT = 0
		} else if outT > 1 {
			outT = 1
		}
		vis := 1.0 - outT*outT*outT
		// Invert cubic ease-out: vis = 1 - (1 - inT)^3 => inT = 1 - cbrt(1 - vis)
		inT := 1.0 - math.Cbrt(max(0, 1.0-vis))
		s.phase = cardPhaseSlideIn
		s.phaseElapsed = time.Duration(inT * float64(cardSlideInDur))
	case cardPhaseHold:
		s.phaseElapsed = 0
	case cardPhaseSlideIn:
		// Keep sliding in smoothly; new holdDuration will take effect once hold begins.
	}
	return false
}

// UpdateCover updates the active track's cover path in place WITHOUT resetting the hold timer.
// Returns true if the card is currently visible and showing songID with a new coverPath.
func (s *musicCardState) UpdateCover(songID, coverPath string) bool {
	if s.phase == cardPhaseHidden {
		return false
	}
	songID = strings.TrimSpace(songID)
	coverPath = strings.TrimSpace(coverPath)
	if songID == "" || coverPath == "" || s.track.SongID != songID {
		return false
	}
	if s.track.CoverPath == coverPath {
		return false
	}
	s.track.CoverPath = coverPath
	return true
}

// SetHoverBehavior updates the active hover behavior without altering visibility.
func (s *musicCardState) SetHoverBehavior(hoverBehavior string) {
	switch hoverBehavior {
	case MusicCardHoverNone, MusicCardHoverPause, MusicCardHoverDismiss:
		s.hoverBehavior = hoverBehavior
	default:
		s.hoverBehavior = MusicCardHoverNone
	}
}

// SetHovered updates pointer hover state. When hoverBehavior is "dismiss", entering the card
// immediately transitions to a smooth slideOut and returns dismissed=true.
func (s *musicCardState) SetHovered(hovered bool) (dismissed bool) {
	s.hovered = hovered
	if hovered && s.hoverBehavior == MusicCardHoverDismiss &&
		(s.phase == cardPhaseSlideIn || s.phase == cardPhaseHold) {
		s.Dismiss()
		return true
	}
	return false
}

// Dismiss smoothly transitions a visible card into slideOut.
func (s *musicCardState) Dismiss() {
	switch s.phase {
	case cardPhaseHidden, cardPhaseSlideOut:
		return
	case cardPhaseSlideIn:
		inT := float64(s.phaseElapsed) / float64(cardSlideInDur)
		if inT < 0 {
			inT = 0
		} else if inT > 1 {
			inT = 1
		}
		inv := 1.0 - inT
		vis := 1.0 - inv*inv*inv
		outT := math.Cbrt(max(0, 1.0-vis))
		s.phase = cardPhaseSlideOut
		s.phaseElapsed = time.Duration(outT * float64(cardSlideOutDur))
	case cardPhaseHold:
		s.phase = cardPhaseSlideOut
		s.phaseElapsed = 0
	}
}

// Step advances the animation by dt. Returns (visible, justHidden).
func (s *musicCardState) Step(dt time.Duration) (visible bool, justHidden bool) {
	if s.phase == cardPhaseHidden {
		return false, false
	}
	if dt < 0 {
		dt = 0
	}
	if s.swapping {
		s.swapElapsed += dt
		if s.swapElapsed >= cardSwapFadeDur {
			s.swapping = false
			s.swapElapsed = cardSwapFadeDur
		}
	}

	switch s.phase {
	case cardPhaseSlideIn:
		s.phaseElapsed += dt
		if s.phaseElapsed >= cardSlideInDur {
			overflow := s.phaseElapsed - cardSlideInDur
			s.phase = cardPhaseHold
			s.phaseElapsed = 0
			if !(s.hovered && s.hoverBehavior == MusicCardHoverPause) {
				s.phaseElapsed = overflow
			}
		}
	case cardPhaseHold:
		if !(s.hovered && s.hoverBehavior == MusicCardHoverPause) {
			s.phaseElapsed += dt
		}
		if s.phaseElapsed >= s.holdDuration {
			s.phase = cardPhaseSlideOut
			s.phaseElapsed = 0
		}
	case cardPhaseSlideOut:
		s.phaseElapsed += dt
		if s.phaseElapsed >= cardSlideOutDur {
			s.phase = cardPhaseHidden
			s.phaseElapsed = 0
			s.hovered = false
			s.swapping = false
			s.swapElapsed = 0
			return false, true
		}
	}
	return true, false
}

// HoldPaused reports whether the countdown is actively paused due to pointer hover.
func (s *musicCardState) HoldPaused() bool {
	return s.phase == cardPhaseHold && s.hovered && s.hoverBehavior == MusicCardHoverPause
}

// Visuals returns current card opacity [0,1], horizontal slide offset in DIPs,
// remaining hold fraction [0,1], and in-place content swap alpha [0,1].
func (s *musicCardState) Visuals() (alpha, offsetX, holdRemain, contentAlpha float32) {
	dir := float32(-1)
	if isRightCorner(s.corner) {
		dir = 1
	}

	contentAlpha = 1.0
	if s.swapping {
		t := float32(s.swapElapsed) / float32(cardSwapFadeDur)
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
		inv := 1 - t
		ease := 1 - inv*inv
		contentAlpha = 0.25 + 0.75*ease
	}

	switch s.phase {
	case cardPhaseHidden:
		return 0, dir * cardSlideDist, 0, contentAlpha
	case cardPhaseSlideIn:
		t := float32(s.phaseElapsed) / float32(cardSlideInDur)
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
		inv := 1 - t
		ease := 1 - inv*inv*inv // cubic ease-out
		return ease, dir * cardSlideDist * (1 - ease), 1.0, contentAlpha
	case cardPhaseHold:
		rem := float32(1.0)
		if s.holdDuration > 0 {
			rem = 1.0 - float32(s.phaseElapsed)/float32(s.holdDuration)
			if rem < 0 {
				rem = 0
			} else if rem > 1 {
				rem = 1
			}
		}
		return 1.0, 0, rem, contentAlpha
	case cardPhaseSlideOut:
		t := float32(s.phaseElapsed) / float32(cardSlideOutDur)
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
		ease := t * t * t // cubic ease-in
		return 1.0 - ease, dir * cardSlideDist * ease, 0, contentAlpha
	default:
		return 0, 0, 0, 1
	}
}

// musicCardLayerAnchor maps the configured card corner to native zwlr_layer_shell_v1 edge anchors.
func musicCardLayerAnchor(corner string) mygo.LayerAnchor {
	switch normalizeCardCorner(corner) {
	case MusicCardCornerTopRight:
		return mygo.AnchorTop | mygo.AnchorRight
	case MusicCardCornerBottomLeft:
		return mygo.AnchorBottom | mygo.AnchorLeft
	case MusicCardCornerBottomRight:
		return mygo.AnchorBottom | mygo.AnchorRight
	default:
		return mygo.AnchorTop | mygo.AnchorLeft
	}
}

// musicCardLayerMargins returns [top, right, bottom, left] DIP margins matching corner placement.
func musicCardLayerMargins(corner string) [4]int {
	switch normalizeCardCorner(corner) {
	case MusicCardCornerTopRight:
		return [4]int{cardEdgePadY, cardEdgePadX, 0, 0}
	case MusicCardCornerBottomLeft:
		return [4]int{0, 0, cardEdgePadY, cardEdgePadX}
	case MusicCardCornerBottomRight:
		return [4]int{0, cardEdgePadX, cardEdgePadY, 0}
	default:
		return [4]int{cardEdgePadY, 0, 0, cardEdgePadX}
	}
}

// ResolveMusicCardDisplay resolves the target monitor for the Galgame Music Card.
func ResolveMusicCardDisplay(
	displays []mygo.Display,
	primary mygo.Display,
	cursor mygo.Point,
	petRect mygo.Rectangle,
	screenPref string,
) (mygo.Display, bool) {
	workOf := func(d mygo.Display) mygo.Rectangle {
		if d.WorkArea.Width > 0 && d.WorkArea.Height > 0 {
			return d.WorkArea
		}
		return d.Bounds
	}
	boundsOf := func(d mygo.Display) mygo.Rectangle {
		if d.Bounds.Width > 0 && d.Bounds.Height > 0 {
			return d.Bounds
		}
		return d.WorkArea
	}
	hasArea := func(d mygo.Display) bool {
		a := workOf(d)
		return a.Width > 0 && a.Height > 0
	}

	fallbackPrimary := func() mygo.Display {
		if hasArea(primary) {
			return primary
		}
		for _, d := range displays {
			if d.Primary && hasArea(d) {
				return d
			}
		}
		for _, d := range displays {
			if hasArea(d) {
				return d
			}
		}
		return primary
	}

	nearestPoint := func(pt mygo.Point) mygo.Display {
		if len(displays) == 0 {
			return fallbackPrimary()
		}
		best := displays[0]
		bestDist := math.Inf(1)
		for _, d := range displays {
			b := boundsOf(d)
			dx := math.Max(math.Max(float64(b.X-pt.X), 0), float64(pt.X-(b.X+b.Width)))
			dy := math.Max(math.Max(float64(b.Y-pt.Y), 0), float64(pt.Y-(b.Y+b.Height)))
			if dist := dx*dx + dy*dy; dist < bestDist {
				bestDist = dist
				best = d
			}
		}
		return best
	}

	matchingRect := func(r mygo.Rectangle) mygo.Display {
		if len(displays) == 0 {
			return fallbackPrimary()
		}
		if r.Width <= 0 || r.Height <= 0 {
			return nearestPoint(mygo.Point{X: r.X, Y: r.Y})
		}
		best := displays[0]
		bestArea := -1
		for _, d := range displays {
			b := boundsOf(d)
			ow := min(b.X+b.Width, r.X+r.Width) - max(b.X, r.X)
			oh := min(b.Y+b.Height, r.Y+r.Height) - max(b.Y, r.Y)
			area := max(ow, 0) * max(oh, 0)
			if area > bestArea {
				bestArea = area
				best = d
			}
		}
		if bestArea <= 0 {
			return nearestPoint(mygo.Point{X: r.X + r.Width/2, Y: r.Y + r.Height/2})
		}
		return best
	}

	pref := strings.TrimSpace(screenPref)
	if pref == "" {
		pref = MusicCardScreenCursor
	}

	var target mygo.Display
	switch strings.ToLower(pref) {
	case MusicCardScreenCursor:
		target = nearestPoint(cursor)
	case MusicCardScreenPrimary:
		target = fallbackPrimary()
	case MusicCardScreenPet:
		target = matchingRect(petRect)
	default:
		found := false
		// 1) Exact case-insensitive label match
		for _, d := range displays {
			if strings.EqualFold(strings.TrimSpace(d.Label), pref) {
				target = d
				found = true
				break
			}
		}
		// 2) Case-insensitive substring match
		if !found {
			needle := strings.ToLower(pref)
			for _, d := range displays {
				lbl := strings.ToLower(strings.TrimSpace(d.Label))
				if lbl != "" && strings.Contains(lbl, needle) {
					target = d
					found = true
					break
				}
			}
		}
		if !found {
			target = fallbackPrimary()
		}
	}
	return target, hasArea(target)
}

// ComputeMusicCardPosition resolves the target monitor and top-left screen coordinate (x, y)
// for the Galgame Music Card overlay window of size winW×winH.
func ComputeMusicCardPosition(
	displays []mygo.Display,
	primary mygo.Display,
	cursor mygo.Point,
	petRect mygo.Rectangle,
	screenPref, corner string,
	winW, winH int,
) (x, y int) {
	target, ok := ResolveMusicCardDisplay(displays, primary, cursor, petRect, screenPref)
	if !ok {
		return 0, 0
	}
	area := target.WorkArea
	if area.Width <= 0 || area.Height <= 0 {
		area = target.Bounds
	}
	if area.Width <= 0 || area.Height <= 0 {
		return 0, 0
	}

	switch normalizeCardCorner(corner) {
	case MusicCardCornerTopRight:
		x = area.X + area.Width - winW - cardEdgePadX
		y = area.Y + cardEdgePadY
	case MusicCardCornerBottomLeft:
		x = area.X + cardEdgePadX
		y = area.Y + area.Height - winH - cardEdgePadY
	case MusicCardCornerBottomRight:
		x = area.X + area.Width - winW - cardEdgePadX
		y = area.Y + area.Height - winH - cardEdgePadY
	default: // top-left
		x = area.X + cardEdgePadX
		y = area.Y + cardEdgePadY
	}
	return x, y
}

// buildMusicCardWindowOptions constructs the native mygo.WindowOptions for the Galgame Music Card,
// including DisableFocus (non-focusable ZAKO_KEYBOARD_NONE), native zwlr_layer_shell_v1 edge anchors,
// exclusive_zone=0 (avoid panels/taskbars), margins, and optional target Display.ID.
func buildMusicCardWindowOptions(
	cfg Config,
	targetDisp mygo.Display,
	hasDisp bool,
	pos mygo.Point,
	hasPos bool,
	content mygo.Content,
) mygo.WindowOptions {
	exclusiveZone := 0
	opts := mygo.WindowOptions{
		Title:              "Zero Beat Music Card",
		Width:              cardWinW,
		Height:             cardWinH,
		UseContentSize:     true,
		MinWidth:           cardWinW,
		MinHeight:          cardWinH,
		MaxWidth:           cardWinW,
		MaxHeight:          cardWinH,
		Hidden:             true,
		Frameless:          true,
		Transparent:        true,
		AlwaysOnTop:        true,
		SkipTaskbar:        true,
		DisableFocus:       true,
		DisableShadow:      true,
		DisableResize:      true,
		DisableMove:        true,
		DisableMinimize:    true,
		DisableMaximize:    true,
		DisableFullScreen:  true,
		IgnoreMouseEvents:  cfg.CardClickThrough(),
		LayerAnchor:        musicCardLayerAnchor(cfg.MusicCardCorner),
		LayerExclusiveZone: &exclusiveZone,
		LayerMargins:       musicCardLayerMargins(cfg.MusicCardCorner),
		Content:            content,
	}
	if hasDisp && targetDisp.ID != 0 {
		id := targetDisp.ID
		opts.LayerDisplayID = &id
	}
	if hasPos {
		p := pos
		opts.Position = &p
	}
	return opts
}

// cardClickController dispatches orthogonal single-click and double-click card actions:
//   - If doubleClick == "none": fires click immediately with zero latency.
//   - If click == "none" && doubleClick != "none": fires doubleClick on clicks >= 2.
//   - If both != "none": waits 220ms on first click; cancels and fires doubleClick if a
//     second click arrives in time, otherwise fires click when the timer expires.
type cardClickController struct {
	mu       sync.Mutex
	timer    *time.Timer
	gen      uint64
	pending  bool
	window   time.Duration
	onAction func(action string)
}

func newCardClickController(window time.Duration, onAction func(action string)) *cardClickController {
	if window <= 0 {
		window = cardDoubleClickWindow
	}
	return &cardClickController{
		window:   window,
		onAction: onAction,
	}
}

func (c *cardClickController) Cancel() {
	c.mu.Lock()
	c.gen++
	c.pending = false
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.mu.Unlock()
}

func (c *cardClickController) HandleClick(clicks int, clickAction, doubleClickAction string) {
	clickAction = normalizeMusicCardAction(clickAction)
	doubleClickAction = normalizeMusicCardAction(doubleClickAction)
	if clicks <= 0 {
		clicks = 1
	}

	var fire string
	c.mu.Lock()
	switch {
	case doubleClickAction == MusicCardActionNone:
		// Zero-latency single click mode
		c.gen++
		c.pending = false
		if c.timer != nil {
			c.timer.Stop()
			c.timer = nil
		}
		if clickAction != MusicCardActionNone {
			fire = clickAction
		}

	case clickAction == MusicCardActionNone:
		// Double-click only mode
		c.gen++
		c.pending = false
		if c.timer != nil {
			c.timer.Stop()
			c.timer = nil
		}
		if clicks >= 2 {
			fire = doubleClickAction
		}

	default:
		// Both click & double-click configured: 220ms disambiguation window
		if clicks >= 2 || c.pending {
			c.gen++
			c.pending = false
			if c.timer != nil {
				c.timer.Stop()
				c.timer = nil
			}
			fire = doubleClickAction
		} else {
			c.gen++
			myGen := c.gen
			c.pending = true
			if c.timer != nil {
				c.timer.Stop()
			}
			actionToFire := clickAction
			c.timer = time.AfterFunc(c.window, func() {
				c.mu.Lock()
				if c.gen != myGen || !c.pending {
					c.mu.Unlock()
					return
				}
				c.pending = false
				c.timer = nil
				fn := c.onAction
				c.mu.Unlock()
				if fn != nil {
					fn(actionToFire)
				}
			})
		}
	}
	fn := c.onAction
	c.mu.Unlock()

	if fire != "" && fn != nil {
		fn(fire)
	}
}

// musicCardCoverCache decodes album cover JPEGs/PNGs off the UI thread and caches bitmaps by path.
type musicCardCoverCache struct {
	mu       sync.Mutex
	entries  map[string]*ui.Bitmap
	order    []string
	inFlight map[string]bool
	maxItems int
}

func newMusicCardCoverCache(maxItems int) *musicCardCoverCache {
	if maxItems <= 0 {
		maxItems = 12
	}
	return &musicCardCoverCache{
		entries:  make(map[string]*ui.Bitmap, maxItems),
		inFlight: make(map[string]bool, 4),
		maxItems: maxItems,
	}
}

func (c *musicCardCoverCache) Get(path string) (*ui.Bitmap, bool) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, false
	}
	c.mu.Lock()
	bmp, ok := c.entries[path]
	c.mu.Unlock()
	return bmp, ok
}

func (c *musicCardCoverCache) LoadAsync(path string, onReady func(loadedPath string)) {
	path = strings.TrimSpace(path)
	if path == "" {
		return
	}
	c.mu.Lock()
	if _, ok := c.entries[path]; ok {
		c.mu.Unlock()
		return
	}
	if c.inFlight[path] {
		c.mu.Unlock()
		return
	}
	c.inFlight[path] = true
	c.mu.Unlock()

	go func() {
		bmp := decodeCoverBitmap(path)
		c.mu.Lock()
		delete(c.inFlight, path)
		if bmp != nil {
			if _, exists := c.entries[path]; !exists {
				if len(c.order) >= c.maxItems {
					evict := c.order[0]
					c.order = c.order[1:]
					delete(c.entries, evict)
				}
				c.order = append(c.order, path)
			}
			c.entries[path] = bmp
		}
		c.mu.Unlock()

		if bmp != nil && onReady != nil {
			onReady(path)
		}
	}()
}

// decodeCoverBitmap reads a local JPEG/PNG cover via stdlib image.Decode and scales it
// to a crisp center-cropped square RGBA bitmap (max 128×128 for 2x HiDPI 48×48 cover).
func decodeCoverBitmap(path string) *ui.Bitmap {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	src, _, err := image.Decode(f)
	if err != nil || src == nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}

	// Center-crop to square and downsample to at most 128×128 for crisp low-memory rendering.
	side := min(w, h)
	cropX := b.Min.X + (w-side)/2
	cropY := b.Min.Y + (h-side)/2
	dstSide := min(side, 128)

	dst := image.NewNRGBA(image.Rect(0, 0, dstSide, dstSide))
	scale := float64(side) / float64(dstSide)
	for y := 0; y < dstSide; y++ {
		sy := float64(cropY) + (float64(y)+0.5)*scale - 0.5
		y0 := int(math.Floor(sy))
		y1 := min(y0+1, cropY+side-1)
		if y0 < cropY {
			y0 = cropY
		}
		fy := sy - float64(y0)
		if fy < 0 {
			fy = 0
		} else if fy > 1 {
			fy = 1
		}
		for x := 0; x < dstSide; x++ {
			sx := float64(cropX) + (float64(x)+0.5)*scale - 0.5
			x0 := int(math.Floor(sx))
			x1 := min(x0+1, cropX+side-1)
			if x0 < cropX {
				x0 = cropX
			}
			fx := sx - float64(x0)
			if fx < 0 {
				fx = 0
			} else if fx > 1 {
				fx = 1
			}
			c00 := color.NRGBAModel.Convert(src.At(x0, y0)).(color.NRGBA)
			c10 := color.NRGBAModel.Convert(src.At(x1, y0)).(color.NRGBA)
			c01 := color.NRGBAModel.Convert(src.At(x0, y1)).(color.NRGBA)
			c11 := color.NRGBAModel.Convert(src.At(x1, y1)).(color.NRGBA)

			lerp := func(a, b, c, d uint8) uint8 {
				top := float64(a)*(1-fx) + float64(b)*fx
				bot := float64(c)*(1-fx) + float64(d)*fx
				v := math.Round(top*(1-fy) + bot*fy)
				if v < 0 {
					return 0
				}
				if v > 255 {
					return 255
				}
				return uint8(v)
			}
			dst.SetNRGBA(x, y, color.NRGBA{
				R: lerp(c00.R, c10.R, c01.R, c11.R),
				G: lerp(c00.G, c10.G, c01.G, c11.G),
				B: lerp(c00.B, c10.B, c01.B, c11.B),
				A: lerp(c00.A, c10.A, c01.A, c11.A),
			})
		}
	}
	return ui.NewBitmap(dst)
}

type cardTextKey struct {
	text       string
	size       float32
	weight     int
	lineHeight float32
}

// MusicCardRenderer draws the Galgame-style slide-in Music Card using pure GPU primitives.
type MusicCardRenderer struct {
	textCache map[cardTextKey]*ui.TextLayout
	lastRect  ui.Rect
}

func (r *MusicCardRenderer) textLayout(text string, font uiFont) *ui.TextLayout {
	if r.textCache == nil {
		r.textCache = make(map[cardTextKey]*ui.TextLayout, 24)
	}
	k := cardTextKey{
		text:       text,
		size:       font.Size,
		weight:     font.Weight,
		lineHeight: font.LineHeight,
	}
	if lay, ok := r.textCache[k]; ok {
		return lay
	}
	if len(r.textCache) > 48 {
		clear(r.textCache)
	}
	lay := ui.ShapeRichTextWith([]ui.Span{{Text: text}}, font.attr(), ui.TextShape{Width: 0, Align: s.Start})
	r.textCache[k] = lay
	return lay
}

func (r *MusicCardRenderer) ellipsizeLayout(text string, font uiFont, maxW float32) *ui.TextLayout {
	text = strings.TrimSpace(text)
	if text == "" {
		return r.textLayout("", font)
	}
	lay := r.textLayout(text, font)
	if lay.Width <= maxW || maxW <= 12 {
		return lay
	}
	runes := []rune(text)
	lo, hi := 1, len(runes)
	best := "…"
	for lo <= hi {
		mid := (lo + hi) / 2
		cand := strings.TrimSpace(string(runes[:mid])) + "…"
		if r.textLayout(cand, font).Width <= maxW {
			best = cand
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return r.textLayout(best, font)
}

// MusicCardDrawParams contains everything needed to render one frame of the Galgame Music Card.
type MusicCardDrawParams struct {
	Track        MusicCardTrack
	Corner       string
	Cover        *ui.Bitmap
	Alpha        float32
	ContentAlpha float32
	OffsetX      float32
	HoldRemain   float32
	HoldPaused   bool
}

// Draw renders the Galgame-style slide-in Music Card inside the 368×92 overlay canvas.
// Returns the drawn card body rectangle.
func (r *MusicCardRenderer) Draw(p *ui.Painter, params MusicCardDrawParams) ui.Rect {
	alpha := params.Alpha
	if alpha <= 0.005 {
		r.lastRect = ui.Rect{}
		return ui.Rect{}
	}
	if alpha > 1 {
		alpha = 1
	}
	contentAlpha := params.ContentAlpha
	if contentAlpha <= 0 {
		contentAlpha = 1
	} else if contentAlpha > 1 {
		contentAlpha = 1
	}
	a := func(c s.Color) s.Color {
		if alpha >= 0.999 {
			return c
		}
		return c.Alpha(alpha)
	}
	ca := func(c s.Color) s.Color {
		mul := alpha * contentAlpha
		if mul >= 0.999 {
			return c
		}
		return c.Alpha(mul)
	}

	cardRect := ui.Rect{
		X: cardBaseX + params.OffsetX,
		Y: cardBaseY,
		W: cardBodyW,
		H: cardBodyH,
	}
	r.lastRect = cardRect

	// Soft elevation shadow + translucent dark obsidian surface (#14161CEB)
	p.Shadow(cardRect, cardBodyRadius, 0, 5, 12, 0, a(s.RGBA(6, 8, 14, 0.50)))
	p.Fill(cardRect, a(s.RGBA(20, 22, 28, 0.922)), cardBodyRadius)

	rightAccent := isRightCorner(params.Corner)

	// Clipped interior: edge accent bar + countdown bar + cover + text stack
	p.Clip(cardRect, cardBodyRadius, func() {
		// 1) Signature 3px Zero coral-red (#F25F5C) outer edge accent bar
		barX := cardRect.X
		if rightAccent {
			barX = cardRect.X + cardRect.W - cardAccentBarW
		}
		p.Fill(ui.Rect{X: barX, Y: cardRect.Y, W: cardAccentBarW, H: cardRect.H}, a(s.RGB(242, 95, 92)), 0)

		// 2) Subtle 2px bottom countdown hairline bar (#F25F5C88; softly highlighted when hover-paused)
		if params.HoldRemain > 0.002 {
			barMaxW := cardRect.W - cardAccentBarW
			barW := barMaxW * params.HoldRemain
			progX := cardRect.X + cardAccentBarW
			if rightAccent {
				progX = cardRect.X + barMaxW - barW
			}
			barCol := s.RGBA(242, 95, 92, 0.533)
			if params.HoldPaused {
				barCol = s.RGBA(255, 120, 117, 0.78)
			}
			p.Fill(ui.Rect{X: progX, Y: cardRect.Y + cardRect.H - 2, W: barW, H: 2}, a(barCol), 0)
		}

		// 3) 48×48 rounded (8px) album cover on the left
		coverLeftPad := float32(13)
		if rightAccent {
			coverLeftPad = 10
		}
		coverRect := ui.Rect{
			X: cardRect.X + coverLeftPad,
			Y: cardRect.Y + (cardRect.H-cardCoverSize)*0.5,
			W: cardCoverSize,
			H: cardCoverSize,
		}
		if params.Cover != nil {
			imgAlpha := alpha * contentAlpha
			opts := ui.ImageOptions{}
			if imgAlpha < 0.999 {
				opts.Tint = s.RGBA(255, 255, 255, imgAlpha)
			}
			p.Clip(coverRect, cardCoverRad, func() {
				p.Fill(coverRect, ca(s.RGB(32, 26, 34)), 0)
				p.ImageRegion(params.Cover, ui.Rect{}, coverRect, opts)
			})
			p.Border(coverRect, ca(s.RGBA(255, 255, 255, 0.10)), 1, cardCoverRad)
		} else {
			r.drawCoverPlaceholder(p, coverRect, alpha*contentAlpha)
		}

		// 4) Text stack: kicker ("♪ BGM" + badge), title (13.5px), subtitle (11.5px)
		textX := coverRect.X + coverRect.W + 11
		rightPad := float32(12)
		if rightAccent {
			rightPad = 15
		}
		textMaxW := (cardRect.X + cardRect.W - rightPad) - textX
		if textMaxW < 60 {
			textMaxW = 60
		}

		kickerFont := uiFont{Size: 10.0, Weight: 700, LineHeight: 1.15}
		kicker := r.textLayout("♪ BGM", kickerFont)
		p.Text(kicker, textX, cardRect.Y+8.5, ca(s.RGB(255, 120, 117)))

		badge := strings.TrimSpace(params.Track.Badge)
		if params.HoldPaused && badge == "" {
			badge = "已暂停倒计时"
		}
		if badge != "" {
			badgeFont := uiFont{Size: 9.5, Weight: 500, LineHeight: 1.15}
			kw := kicker.Width
			badgeLay := r.ellipsizeLayout(badge, badgeFont, textMaxW-kw-8)
			bw := badgeLay.Width
			p.Text(badgeLay, textX+textMaxW-bw, cardRect.Y+9.0, ca(s.RGBA(158, 165, 180, 0.78)))
		}

		titleFont := uiFont{Size: 13.5, Weight: 600, LineHeight: 1.2}
		titleLay := r.ellipsizeLayout(params.Track.Title, titleFont, textMaxW)
		p.Text(titleLay, textX, cardRect.Y+23.0, ca(s.RGB(245, 246, 250)))

		subFont := uiFont{Size: 11.5, Weight: 400, LineHeight: 1.2}
		subLay := r.ellipsizeLayout(params.Track.Subtitle(), subFont, textMaxW)
		p.Text(subLay, textX, cardRect.Y+42.5, ca(s.RGB(158, 165, 180)))
	})

	// Crisp 1px outer hairline border (#FFFFFF1A)
	p.Border(cardRect, a(s.RGBA(255, 255, 255, 0.102)), 1.0, cardBodyRadius)
	return cardRect
}

func (r *MusicCardRenderer) drawCoverPlaceholder(p *ui.Painter, rect ui.Rect, alpha float32) {
	a := func(c s.Color) s.Color {
		if alpha >= 0.999 {
			return c
		}
		return c.Alpha(alpha)
	}
	p.FillGradient(rect, ui.LinearGradient{
		Angle: 135,
		From:  a(s.RGB(46, 27, 37)),
		To:    a(s.RGB(28, 22, 32)),
	}, cardCoverRad)
	p.Border(rect, a(s.RGBA(242, 95, 92, 0.24)), 1.0, cardCoverRad)

	// Minimalist vector beamed eighth-note motif in Zero coral-rose
	cx := rect.X + rect.W*0.5
	cy := rect.Y + rect.H*0.5
	noteCol := a(s.RGBA(255, 128, 124, 0.92))

	// Two note heads (small rounded ovals)
	p.Fill(ui.Rect{X: cx - 10.5, Y: cy + 3.5, W: 7.2, H: 5.4}, noteCol, 2.7)
	p.Fill(ui.Rect{X: cx + 2.2, Y: cy + 1.5, W: 7.2, H: 5.4}, noteCol, 2.7)

	// Stems + slanted top beam
	var stems ui.Path
	stems.Cap(ui.RoundCap).Join(ui.RoundJoin)
	stems.MoveTo(cx-4.2, cy+5.8).LineTo(cx-4.2, cy-7.8).
		LineTo(cx+8.5, cy-10.2).LineTo(cx+8.5, cy+3.8)
	p.StrokePath(&stems, 2.0, noteCol)

	var beam ui.Path
	beam.Cap(ui.RoundCap)
	beam.MoveTo(cx-4.2, cy-5.0).LineTo(cx+8.5, cy-7.4)
	p.StrokePath(&beam, 1.6, a(s.RGBA(255, 128, 124, 0.65)))
}

// MusicCardOverlay manages the standalone hidden/shown overlay window for the Galgame Music Card.
type MusicCardOverlay struct {
	mu            sync.Mutex
	cfg           Config
	state         musicCardState
	win           *mygo.Window
	winCorner     string
	winGen        uint64
	rootEl        ui.Element
	cursorSig     *ui.Signal[s.CursorShape]
	renderer      MusicCardRenderer
	covers        *musicCardCoverCache
	clicks        *cardClickController
	getPetRect    func() mygo.Rectangle
	onAction      func(action string)
	runOnMainFn   func(func()) // optional test hook; defaults to mygo.RunOnMain
	lastFrameTime time.Time
	shownOnce     bool
	lastClickThru *bool
	lastInputKey  string
	pressActive   bool
	pressClicks   int
	closed        bool
}

// NewMusicCardOverlay creates the overlay controller without creating the native OS window yet.
func NewMusicCardOverlay(cfg Config, getPetRect func() mygo.Rectangle, onAction func(action string)) *MusicCardOverlay {
	cfg.Normalize()
	o := &MusicCardOverlay{
		cfg:        cfg,
		state:      newMusicCardState(),
		covers:     newMusicCardCoverCache(12),
		getPetRect: getPetRect,
		onAction:   onAction,
	}
	o.state.corner = cfg.MusicCardCorner
	o.state.SetHoverBehavior(cfg.MusicCardHover)
	o.clicks = newCardClickController(cardDoubleClickWindow, o.dispatchAction)
	return o
}

func (o *MusicCardOverlay) resolvePlacement(cfg Config) (disp mygo.Display, hasDisp bool, pos mygo.Point, hasPos bool) {
	var petRect mygo.Rectangle
	if o.getPetRect != nil {
		petRect = o.getPetRect()
	}
	displays := mygo.Screen.Displays()
	primary := mygo.Screen.PrimaryDisplay()
	cursor := mygo.Screen.CursorScreenPoint()
	disp, hasDisp = ResolveMusicCardDisplay(displays, primary, cursor, petRect, cfg.MusicCardScreen)
	if hasDisp {
		x, y := ComputeMusicCardPosition(
			displays,
			primary,
			cursor,
			petRect,
			cfg.MusicCardScreen,
			cfg.MusicCardCorner,
			cardWinW,
			cardWinH,
		)
		pos = mygo.Point{X: x, Y: y}
		hasPos = true
	}
	return disp, hasDisp, pos, hasPos
}

func (o *MusicCardOverlay) runOnMain(fn func()) {
	if o.runOnMainFn != nil {
		o.runOnMainFn(fn)
		return
	}
	mygo.RunOnMain(fn)
}

func (o *MusicCardOverlay) resetWindowUIStateLocked() {
	o.rootEl = ui.Element{}
	o.cursorSig = nil
	o.pressActive = false
	o.pressClicks = 0
	o.shownOnce = false
	o.lastClickThru = nil
	o.lastInputKey = ""
}

func (o *MusicCardOverlay) createWindowOnMain(cfg Config, gen uint64) *mygo.Window {
	disp, hasDisp, pos, hasPos := o.resolvePlacement(cfg)
	opts := buildMusicCardWindowOptions(cfg, disp, hasDisp, pos, hasPos, ui.View(func() {
		o.viewForGen(gen)
	}))
	return mygo.NewWindow(opts)
}

// Init creates the hidden frameless overlay window on the MyGo UI thread.
func (o *MusicCardOverlay) Init() {
	o.mu.Lock()
	if o.closed || o.win != nil {
		o.mu.Unlock()
		return
	}
	cfg := o.cfg
	nextGen := o.winGen + 1
	o.winGen = nextGen
	o.mu.Unlock()

	win := o.createWindowOnMain(cfg, nextGen)

	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		win.Destroy()
		return
	}
	o.win = win
	o.winCorner = normalizeCardCorner(cfg.MusicCardCorner)
	o.mu.Unlock()
}

func (o *MusicCardOverlay) cardCursorFor(cfg Config) s.CursorShape {
	if !cfg.CardClickThrough() && (cfg.MusicCardClick != MusicCardActionNone || cfg.MusicCardDoubleClick != MusicCardActionNone) {
		return s.CursorPointer
	}
	return s.CursorDefault
}

func (o *MusicCardOverlay) repaint() {
	o.mu.Lock()
	win := o.win
	o.mu.Unlock()
	if win == nil || win.IsDestroyed() {
		return
	}
	win.Update(func() {
		o.mu.Lock()
		if o.closed || o.win != win {
			o.mu.Unlock()
			return
		}
		el := o.rootEl
		o.mu.Unlock()
		el.Repaint()
	})
}

// ApplyConfig updates card position/duration/interaction settings live.
func (o *MusicCardOverlay) ApplyConfig(cfg Config) {
	cfg.Normalize()
	o.mu.Lock()
	o.cfg = cfg
	o.state.corner = cfg.MusicCardCorner
	o.state.holdDuration = normalizeCardDuration(cfg.MusicCardDurationMS)
	o.state.SetHoverBehavior(cfg.MusicCardHover)
	hasWin := !o.closed && o.win != nil && !o.win.IsDestroyed()
	o.mu.Unlock()

	if !hasWin {
		return
	}
	o.runOnMain(o.applyConfigOnMain)
}

func (o *MusicCardOverlay) applyConfigOnMain() {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	latestCfg := o.cfg
	stillVisible := o.state.phase != cardPhaseHidden
	prevCorner := o.winCorner
	curWin := o.win
	nextGen := o.winGen + 1
	o.mu.Unlock()

	if curWin == nil || curWin.IsDestroyed() {
		return
	}
	newCorner := normalizeCardCorner(latestCfg.MusicCardCorner)
	if newCorner != prevCorner {
		newWin := o.createWindowOnMain(latestCfg, nextGen)
		o.mu.Lock()
		if o.closed {
			o.mu.Unlock()
			newWin.Destroy()
			return
		}
		oldWin := o.win
		o.win = newWin
		o.winCorner = newCorner
		o.winGen = nextGen
		o.resetWindowUIStateLocked()
		latestCfg = o.cfg
		stillVisible = o.state.phase != cardPhaseHidden
		o.mu.Unlock()

		// Hide oldWin immediately and defer its native Destroy to the next main-loop turn
		// so we never destroy a window from inside its own Update callback stack.
		if oldWin != nil && !oldWin.IsDestroyed() {
			oldWin.Hide()
			newWin.Update(func() {
				if !oldWin.IsDestroyed() {
					oldWin.Destroy()
				}
			})
		}
		if stillVisible {
			o.syncWindowInputMode(newWin, latestCfg, true)
			o.positionWindow(newWin, latestCfg)
			o.mu.Lock()
			if o.win == newWin {
				o.shownOnce = true
			}
			o.mu.Unlock()
			newWin.ShowInactive()
		}
		return
	}

	curWin.Update(func() {
		o.mu.Lock()
		if o.closed || o.win != curWin {
			o.mu.Unlock()
			return
		}
		cfg := o.cfg
		visible := o.state.phase != cardPhaseHidden
		curSig := o.cursorSig
		el := o.rootEl
		o.mu.Unlock()

		if curWin.IsDestroyed() {
			return
		}
		if curSig != nil {
			curSig.Set(o.cardCursorFor(cfg))
		}
		o.syncWindowInputMode(curWin, cfg, visible)
		if visible {
			o.positionWindow(curWin, cfg)
			el.Repaint()
		}
	})
}

// ShowTrack slides in the Galgame card (or refreshes it in place if already visible).
// Safe to call from any goroutine.
func (o *MusicCardOverlay) ShowTrack(track MusicCardTrack) {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	cfg := o.cfg
	_ = o.state.Show(track, cfg.MusicCardDurationMS, cfg.MusicCardCorner, cfg.MusicCardHover)
	o.lastFrameTime = time.Now()
	hasWin := o.win != nil && !o.win.IsDestroyed()
	coverPath := strings.TrimSpace(track.CoverPath)
	o.mu.Unlock()

	if coverPath != "" {
		o.covers.LoadAsync(coverPath, o.onCoverDecoded)
	}

	if !hasWin {
		return
	}
	// Serialize through the main thread so a ShowTrack immediately following ApplyConfig
	// always targets the newly created window rather than a stale/destroyed oldWin.
	o.runOnMain(o.presentTrackOnMain)
}

func (o *MusicCardOverlay) presentTrackOnMain() {
	o.mu.Lock()
	if o.closed || o.state.phase == cardPhaseHidden {
		o.mu.Unlock()
		return
	}
	curWin := o.win
	o.mu.Unlock()

	if curWin == nil || curWin.IsDestroyed() {
		return
	}
	curWin.Update(func() {
		o.mu.Lock()
		if o.closed || o.state.phase == cardPhaseHidden || o.win != curWin {
			o.mu.Unlock()
			return
		}
		latestCfg := o.cfg
		el := o.rootEl
		curSig := o.cursorSig
		wasShown := o.shownOnce
		o.mu.Unlock()

		if curWin.IsDestroyed() {
			return
		}
		if curSig != nil {
			curSig.Set(o.cardCursorFor(latestCfg))
		}
		o.syncWindowInputMode(curWin, latestCfg, true)
		o.positionWindow(curWin, latestCfg)
		if !wasShown {
			// Map the overlay window only once and keep it soft-hidden (transparent,
			// click-through, zero frame scheduling) between tracks.
			o.mu.Lock()
			if o.win == curWin {
				o.shownOnce = true
			}
			o.mu.Unlock()
			curWin.ShowInactive()
			o.positionWindow(curWin, latestCfg)
		}
		el.Repaint()
	})
}

// UpdateCover refreshes the active card's album cover in place without resetting hold time.
// Safe to call from any goroutine.
func (o *MusicCardOverlay) UpdateCover(songID, coverPath string) {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	updated := o.state.UpdateCover(songID, coverPath)
	o.mu.Unlock()

	if !updated {
		return
	}
	o.covers.LoadAsync(coverPath, o.onCoverDecoded)
	if _, cached := o.covers.Get(coverPath); cached {
		o.repaint()
	}
}

func (o *MusicCardOverlay) onCoverDecoded(loadedPath string) {
	o.mu.Lock()
	active := !o.closed && o.state.phase != cardPhaseHidden && o.state.track.CoverPath == loadedPath
	o.mu.Unlock()
	if active {
		o.repaint()
	}
}

// Dismiss smoothly slides the card out.
func (o *MusicCardOverlay) Dismiss() {
	o.clicks.Cancel()
	o.mu.Lock()
	if o.state.phase == cardPhaseHidden {
		o.mu.Unlock()
		return
	}
	o.state.Dismiss()
	o.lastFrameTime = time.Now()
	o.mu.Unlock()

	o.repaint()
}

// Close stops pending timers and hides/destroys the overlay window.
func (o *MusicCardOverlay) Close() {
	o.clicks.Cancel()
	o.mu.Lock()
	o.closed = true
	o.state.phase = cardPhaseHidden
	o.winGen++
	win := o.win
	o.win = nil
	o.resetWindowUIStateLocked()
	o.mu.Unlock()

	if win != nil && !win.IsDestroyed() {
		win.Hide()
		win.Destroy()
	}
}

func (o *MusicCardOverlay) dispatchAction(action string) {
	o.mu.Lock()
	inactive := o.closed || o.state.phase == cardPhaseHidden
	o.mu.Unlock()
	if inactive {
		return
	}
	if action == MusicCardActionDismiss {
		o.Dismiss()
		return
	}
	if o.onAction != nil {
		o.onAction(action)
	}
}

func (o *MusicCardOverlay) positionWindow(win *mygo.Window, cfg Config) {
	if win == nil || win.IsDestroyed() {
		return
	}
	var petRect mygo.Rectangle
	if o.getPetRect != nil {
		petRect = o.getPetRect()
	}
	x, y := ComputeMusicCardPosition(
		mygo.Screen.Displays(),
		mygo.Screen.PrimaryDisplay(),
		mygo.Screen.CursorScreenPoint(),
		petRect,
		cfg.MusicCardScreen,
		cfg.MusicCardCorner,
		cardWinW,
		cardWinH,
	)
	win.SetPosition(x, y)
}

func musicCardClickThroughForState(cfg Config, visible bool) bool {
	if !visible {
		return true
	}
	return cfg.CardClickThrough()
}

func (o *MusicCardOverlay) syncWindowInputMode(win *mygo.Window, cfg Config, visible bool) {
	if win == nil || win.IsDestroyed() {
		return
	}
	clickThrough := musicCardClickThroughForState(cfg, visible)
	if o.lastClickThru == nil || *o.lastClickThru != clickThrough {
		v := clickThrough
		o.lastClickThru = &v
		win.SetIgnoreMouseEvents(clickThrough)
	}
	if clickThrough {
		if o.lastInputKey != "empty" {
			o.lastInputKey = "empty"
			win.SetInputRegion([]mygo.Rectangle{})
		}
		return
	}
	cardInput := mygo.Rectangle{
		X:      int(cardBaseX),
		Y:      int(cardBaseY),
		Width:  cardBodyW,
		Height: cardBodyH,
	}
	key := "card"
	if o.lastInputKey != key {
		o.lastInputKey = key
		win.SetInputRegion([]mygo.Rectangle{cardInput})
	}
}

func (o *MusicCardOverlay) view() {
	o.mu.Lock()
	gen := o.winGen
	o.mu.Unlock()
	o.viewForGen(gen)
}

func (o *MusicCardOverlay) viewForGen(gen uint64) {
	ui.Current().Root().Style(s.Background(s.Transparent))

	o.mu.Lock()
	cfg := o.cfg
	o.mu.Unlock()

	cursorSig := ui.NewSignal(o.cardCursorFor(cfg))
	root := ui.Box().
		Style(
			s.Width(float32(cardWinW)),
			s.Height(float32(cardWinH)),
			s.Background(s.Transparent),
		).
		Draw(func(p *ui.Painter, _ ui.Rect) {
			o.drawFrame(p)
		})

	cardRestRect := ui.Rect{X: cardBaseX, Y: cardBaseY, W: cardBodyW, H: cardBodyH}
	root.Children(func() {
		ui.Box().
			Style(
				s.Position(s.Absolute),
				s.Left(cardRestRect.X),
				s.Top(cardRestRect.Y),
				s.Width(cardRestRect.W),
				s.Height(cardRestRect.H),
				s.Background(s.Transparent),
				s.Cursor(cursorSig),
			).
			OnHover(func(in bool) {
				o.handleHover(in)
			}).
			OnPointer(func(ev ui.PointerEvent) {
				o.handlePointerInput(ev)
			})
	})

	o.mu.Lock()
	if o.closed || o.winGen != gen {
		o.mu.Unlock()
		return
	}
	o.rootEl = root
	o.cursorSig = cursorSig
	visible := o.state.phase != cardPhaseHidden
	latestCfg := o.cfg
	curWin := o.win
	o.mu.Unlock()

	if visible {
		cursorSig.Set(o.cardCursorFor(latestCfg))
		if curWin != nil && !curWin.IsDestroyed() {
			o.syncWindowInputMode(curWin, latestCfg, true)
		}
		root.Repaint()
	}
}

func (o *MusicCardOverlay) handleHover(in bool) {
	o.mu.Lock()
	if o.closed || o.state.phase == cardPhaseHidden || o.cfg.CardClickThrough() {
		o.mu.Unlock()
		return
	}
	prevHover := o.state.hovered
	dismissed := o.state.SetHovered(in)
	if dismissed || (prevHover && !in) {
		o.lastFrameTime = ui.Current().Now()
	}
	el := o.rootEl
	o.mu.Unlock()

	if prevHover != in || dismissed {
		el.Repaint()
	}
}

func (o *MusicCardOverlay) handlePointerInput(ev ui.PointerEvent) bool {
	o.mu.Lock()
	inactive := o.closed || o.state.phase == cardPhaseHidden || o.cfg.CardClickThrough()
	o.mu.Unlock()
	if inactive {
		return false
	}
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			return false
		}
		o.pressActive = true
		o.pressClicks = ev.Clicks
		if o.pressClicks < 1 {
			o.pressClicks = 1
		}
		return true
	case ui.PointerCancel:
		if !o.pressActive {
			return false
		}
		o.pressActive = false
		o.pressClicks = 0
		return true
	case ui.PointerRelease:
		if ev.Button != 0 || !o.pressActive {
			return false
		}
		clicks := ev.Clicks
		if clicks < o.pressClicks {
			clicks = o.pressClicks
		}
		o.pressActive = false
		o.pressClicks = 0
		o.mu.Lock()
		clickAct := o.cfg.MusicCardClick
		dblClickAct := o.cfg.MusicCardDoubleClick
		o.mu.Unlock()
		o.clicks.HandleClick(clicks, clickAct, dblClickAct)
		return true
	default:
		return false
	}
}

func (o *MusicCardOverlay) drawFrame(p *ui.Painter) {
	now := p.Now()

	o.mu.Lock()
	var dt time.Duration
	if !o.lastFrameTime.IsZero() {
		dt = now.Sub(o.lastFrameTime)
		if dt < 0 {
			dt = 0
		} else if dt > 100*time.Millisecond {
			dt = 100 * time.Millisecond
		}
	}
	o.lastFrameTime = now

	visible, justHidden := o.state.Step(dt)
	alpha, offsetX, holdRemain, contentAlpha := o.state.Visuals()
	holdPaused := o.state.HoldPaused()
	track := o.state.track
	corner := o.state.corner
	phase := o.state.phase
	win := o.win
	o.mu.Unlock()

	if justHidden {
		o.clicks.Cancel()
		o.pressActive = false
		if win != nil && !win.IsDestroyed() && (o.lastClickThru == nil || !*o.lastClickThru || o.lastInputKey != "empty") {
			// Soft-hide on the next main-loop tick after this transparent frame finishes,
			// switching an interactive card back to click-through without unmapping the OS window.
			win.Update(func() {
				o.mu.Lock()
				stillHidden := !o.closed && o.win == win && o.state.phase == cardPhaseHidden
				latestCfg := o.cfg
				o.mu.Unlock()
				if stillHidden && !win.IsDestroyed() {
					o.syncWindowInputMode(win, latestCfg, false)
				}
			})
		}
		// Zero CPU / GPU wakeups while soft-hidden: do not schedule another frame.
		return
	}
	if !visible {
		return
	}

	cover, _ := o.covers.Get(track.CoverPath)
	o.renderer.Draw(p, MusicCardDrawParams{
		Track:        track,
		Corner:       corner,
		Cover:        cover,
		Alpha:        alpha,
		ContentAlpha: contentAlpha,
		OffsetX:      offsetX,
		HoldRemain:   holdRemain,
		HoldPaused:   holdPaused,
	})

	// Schedule smooth 60 FPS during active slide/swap; use Painter.RepaintAfter during hold so the
	// compositor sleeps between 30 FPS countdown updates, and stop completely when hover-paused.
	if phase == cardPhaseSlideIn || phase == cardPhaseSlideOut || contentAlpha < 0.999 {
		p.AnimationFrameRate(60)
	} else if phase == cardPhaseHold {
		if !holdPaused {
			p.RepaintAfter(33 * time.Millisecond)
		}
	}
}
