package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"zero-beat-pet/audio"
	"zero-beat-pet/coreclient"
	"zero-beat-pet/puppet"
)

const (
	bubbleAreaH      = 78
	petPadTop        = 6
	bubbleFadeInSec  = 0.18
	bubbleFadeOutSec = 0.28
	cardFadeInSec    = 0.16
	cardFadeOutSec   = 0.22
	menuFadeInSec    = 0.14
	menuFadeOutSec   = 0.10
	cardHoverGrace   = 450 * time.Millisecond
	cardClickExtend  = 1200 * time.Millisecond
	announceDuration = 4500 * time.Millisecond
)

type coreSnapshot struct {
	online               bool
	info                 coreclient.CoreInfo
	player               coreclient.PlayerState
	polledAt             time.Time
	songID               string
	lyrics               []coreclient.LyricLine
	lyricOffsetMS        int64
	tagEnergy            float64
	hasTagEnergy         bool
	compDB               float64
	songCompDB           float64
	desktopNotifications bool
	notifySound          bool
	notifyPetBubble      bool
	notifyMusicCard      bool
	hasSettings          bool
}

type pendingAdjust struct {
	hasVolume     bool
	volume        float64
	hasCompDB     bool
	compDB        float64
	hasSongCompDB bool
	songCompDB    float64
	hasSeek       bool
	seekMS        int64
}

type toastState struct {
	text  string
	sub   string
	until time.Time
}

type announceState struct {
	title string
	sub   string
	until time.Time
}

type bodyPressTrack struct {
	active    bool
	x, y      float32
	at        time.Time
	winX      int
	winY      int
	hasWinPos bool
}

type headPressTrack struct {
	active bool
	lastX  float32
	dist   float32
}

type petHitZones struct {
	bubble     ui.Rect
	head       ui.Rect
	body       ui.Rect
	card       ui.Rect
	menu       ui.Rect
	bubbleShow bool
	cardShow   bool
	menuOpen   bool
	cardCursor s.CursorShape
	menuCursor s.CursorShape
}

// PetApp coordinates the native mygo/ui window, Zero puppet, lyrics bubble,
// Zero Core Unix socket IPC, real-time audio monitor, tray, and persisted config.
type PetApp struct {
	cfgPath    string
	iconPNG    []byte
	cfg        Config
	keymap     *PetKeymap
	client     *coreclient.Client
	audioMon   *audio.Monitor
	model      *puppet.Model
	solver     *puppet.Solver
	animator   *puppet.Animator
	renderer   *puppet.Renderer
	bubble     BubbleRenderer
	playerCard PlayerCardRenderer
	menuPopup  MenuPopupRenderer
	musicCard  *MusicCardOverlay

	win  *mygo.Window
	tray *mygo.Tray

	stopCtx      context.Context
	stopCancel   context.CancelFunc
	shutdownOnce sync.Once
	pollMu       sync.Mutex
	syncCh       chan struct{}

	// Coalesced serialized RPC worker for repeatable playback adjustments
	adjMu     sync.Mutex
	adjPend   pendingAdjust
	adjNotify chan struct{}
	adjOnce   sync.Once

	mu                sync.Mutex
	core              coreSnapshot
	eventsSubscribed  bool
	forceSettingsSync bool
	forceLyricsSync   bool
	audioEnergy       float64
	hasAudioEnergy    bool
	pendingBeats      float64
	toast             toastState
	announce          announceState
	initialCoreSynced bool
	lastSeenSongID    string

	// Main-thread UI interaction state
	rootEl            ui.Element
	bubbleRectSig     *ui.Signal[ui.Rect]
	headRectSig       *ui.Signal[ui.Rect]
	bodyRectSig       *ui.Signal[ui.Rect]
	cardRectSig       *ui.Signal[ui.Rect]
	menuRectSig       *ui.Signal[ui.Rect]
	bubbleShowSig     *ui.Signal[bool]
	cardShowSig       *ui.Signal[bool]
	menuOpenSig       *ui.Signal[bool]
	cardCursorSig     *ui.Signal[s.CursorShape]
	menuCursorSig     *ui.Signal[s.CursorShape]
	lastHitSync       petHitZones
	hoverOver         bool
	hoverX            float32
	hoverY            float32
	lastFrameTime     time.Time
	displayPetSize    float64
	displayPetSizeVel float64
	headTrack         headPressTrack
	bodyTrack         bodyPressTrack
	bubbleTrack       bodyPressTrack
	rightPressActive  bool
	bubbleAlpha       float32
	lastBubbleMain    string
	lastBubbleSub     string
	lastBubbleToast   bool
	lastBubbleDot     bool
	cardAlpha         float32
	cardHoverUntil    time.Time
	cardHoverHit      PlayerCardHit
	cardHoverX        float32
	cardPressActive   bool
	cardPressedHit    PlayerCardHit
	lastInputKey      string
	moveSaveMu        sync.Mutex
	moveSaveTimer     *time.Timer
	ignoreMovesUntil  time.Time
	userMovedWindow   atomic.Bool

	// Custom frosted-dark right-click popover state (rendered directly inside a.win's
	// transparent click-through left/right wing — zero KWin window placement or flicker)
	menuOpen        bool
	menuPage        MenuPage
	menuOnLeft      bool
	menuAlpha       float32
	menuHoverHit    MenuPopupHit
	menuPressedHit  MenuPopupHit
	menuPressActive bool
	onOpenMenu      func(x, y float32) // optional test hook
	onLaunchTUI     func()             // optional test hook
	getDisplays     func() []mygo.Display
}

// NewPetApp wires all subsystems without launching the GUI yet.
func NewPetApp(cfg Config, cfgPath string, model *puppet.Model, client *coreclient.Client, iconPNG []byte) (*PetApp, error) {
	cfg.Normalize()
	renderer, err := puppet.NewRenderer(model)
	if err != nil {
		return nil, err
	}
	renderer.PrepareSize(float64(SizeLarge))
	stopCtx, stopCancel := context.WithCancel(context.Background())

	a := &PetApp{
		cfgPath:        cfgPath,
		iconPNG:        iconPNG,
		cfg:            cfg,
		keymap:         LoadPetKeymap(DefaultKeymapPath(cfgPath)),
		client:         client,
		model:          model,
		solver:         puppet.NewSolver(model),
		animator:       puppet.NewAnimator(float64(cfg.SleepAfterSec)),
		renderer:       renderer,
		stopCtx:        stopCtx,
		stopCancel:     stopCancel,
		syncCh:         make(chan struct{}, 1),
		adjNotify:      make(chan struct{}, 1),
		displayPetSize: float64(cfg.Size),
		menuOnLeft:     true,
		core: coreSnapshot{
			notifyPetBubble: true,
			notifyMusicCard: true,
		},
	}
	a.animator.SetVibe(cfg.VibeMode)
	a.menuPopup.Prewarm()
	a.musicCard = NewMusicCardOverlay(cfg, a.petScreenRect, a.handleMusicCardAction)
	a.audioMon = audio.NewMonitor(a.onAudioEnergy, a.onAudioBeat)
	return a, nil
}

func (a *PetApp) cfgSnapshot() Config {
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()
	return cfg
}

// RequestStop cancels background goroutines and stops audio capture immediately.
// Safe to call from signal handlers or any goroutine.
func (a *PetApp) RequestStop() {
	a.stopCancel()
	if a.audioMon != nil {
		a.audioMon.Close()
	}
}

// Run starts the native MyGo application event loop.
func (a *PetApp) Run() error {
	mygo.App.SetName("Zero Beat")
	mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) {
		a.Shutdown()
	})
	mygo.App.WhenReady(func() {
		a.setupWindowAndTray()
		go a.pollCoreLoop()
		go a.subscribeEventsLoop()
		go a.maintainTrayLease()
	})
	return mygo.App.Run()
}

// Shutdown cleanly stops background polling, `parec`, custom popover, tray, and persists config.
// Idempotent via sync.Once; should be invoked on the main UI thread or after Run() returns.
func (a *PetApp) Shutdown() {
	a.shutdownOnce.Do(func() {
		a.RequestStop()
		a.menuOpen = false
		a.menuPage = MenuPageMain
		if a.musicCard != nil {
			a.musicCard.Close()
		}
		a.moveSaveMu.Lock()
		if a.moveSaveTimer != nil {
			a.moveSaveTimer.Stop()
			a.moveSaveTimer = nil
		}
		a.moveSaveMu.Unlock()
		if a.win != nil && !a.win.IsDestroyed() && time.Now().After(a.ignoreMovesUntil) {
			x, y := a.win.Position()
			if x != 0 || y != 0 {
				a.mu.Lock()
				a.cfg.X = x
				a.cfg.Y = y
				a.cfg.HasPosition = true
				a.mu.Unlock()
			}
		}
		_ = SaveConfig(a.cfgPath, a.cfgSnapshot())

		a.mu.Lock()
		tray := a.tray
		a.tray = nil
		a.mu.Unlock()
		if tray != nil {
			tray.Destroy()
		}
	})
}

const (
	// Fixed transparent click-through canvas matching the largest pet column (276px) plus
	// symmetrical left/right wings (256px each) for the inline right-click popover card.
	// Keeping the OS window size constant and drawing the popover inside the same GPU
	// canvas eliminates BOTH resize flicker AND KWin popup placement races/glitches.
	petCoreW   = 276
	menuWingW  = 256
	petCanvasW = menuWingW + petCoreW + menuWingW                                                      // 788
	petCanvasH = bubbleAreaH + petPadTop + SizeLarge + int(playerCardGap+playerCardH+playerCardPadBot) // 384

	sizeAnimSmoothTime = 0.095
	sizeAnimPosEps     = 0.25
	sizeAnimVelEps     = 1.5
)

func (a *PetApp) windowDims() (winW, winH int, petX, petY, petSize float32) {
	winW, winH = petCanvasW, petCanvasH
	ps := a.displayPetSize
	if ps <= 1 {
		ps = float64(a.cfgSnapshot().Size)
		if ps <= 1 {
			ps = SizeMedium
		}
	}
	petSize = float32(ps)
	petBottomY := float32(winH - int(playerCardGap+playerCardH+playerCardPadBot))
	petX = float32(menuWingW) + (float32(petCoreW)-petSize)*0.5
	petY = petBottomY - petSize
	return winW, winH, petX, petY, petSize
}

func bubbleAreaFor(winW int, petY float32) ui.Rect {
	return bubbleAreaForMenu(winW, petY, true)
}

func bubbleAreaForMenu(winW int, petY float32, menuOpen bool) ui.Rect {
	w := float32(petCoreW - 8)
	if !menuOpen && winW >= 340 {
		// When the side right-click menu is closed, allow wider horizontal breathing room
		// for long lyrics while staying safely centered inside the transparent canvas.
		w = 324
	}
	left := (float32(winW) - w) * 0.5
	if left < 4 {
		left = 4
	}
	return ui.Rect{
		X: left,
		Y: petY - float32(petPadTop) - float32(bubbleAreaH) + 2,
		W: w,
		H: float32(bubbleAreaH),
	}
}

func (a *PetApp) menuBoxRect() ui.Rect {
	const sideInset = 20
	x := float32(sideInset)
	if !a.menuOnLeft {
		x = float32(petCanvasW - sideInset - menuWinW)
	}
	y := float32(petCanvasH-menuWinH) * 0.5
	return ui.Rect{X: x, Y: y, W: float32(menuWinW), H: float32(menuWinH)}
}

func (a *PetApp) menuCardCanvasRect() ui.Rect {
	box := a.menuBoxRect()
	card := menuCardBaseRect()
	return ui.Rect{
		X: box.X + card.X,
		Y: box.Y + card.Y,
		W: card.W,
		H: card.H,
	}
}

func (a *PetApp) isSizeAnimating() bool {
	target := float64(a.cfgSnapshot().Size)
	if target <= 1 {
		target = SizeMedium
	}
	return math.Abs(a.displayPetSize-target) > sizeAnimPosEps || math.Abs(a.displayPetSizeVel) > sizeAnimVelEps
}

// stepSizeAnim smoothly interpolates displayPetSize toward a.cfg.Size using a critically
// damped spring inside the fixed transparent canvas (zero OS window resize, zero flicker).
func (a *PetApp) stepSizeAnim(dt float64) (animating bool) {
	target := float64(a.cfgSnapshot().Size)
	if target <= 1 {
		target = SizeMedium
	}
	if a.displayPetSize <= 1 {
		a.displayPetSize = target
		a.displayPetSizeVel = 0
		return false
	}
	if !a.isSizeAnimating() {
		a.displayPetSize = target
		a.displayPetSizeVel = 0
		return false
	}
	a.displayPetSize = puppet.SmoothDamp(a.displayPetSize, target, &a.displayPetSizeVel, sizeAnimSmoothTime, dt)
	if math.Abs(a.displayPetSize-target) <= sizeAnimPosEps && math.Abs(a.displayPetSizeVel) <= sizeAnimVelEps {
		a.displayPetSize = target
		a.displayPetSizeVel = 0
		return false
	}
	return true
}

func playerCardBaseRect(winW int, petY, petSize float32) ui.Rect {
	return ui.Rect{
		X: (float32(winW) - playerCardW) * 0.5,
		Y: petY + petSize + playerCardGap,
		W: playerCardW,
		H: playerCardH,
	}
}

// resolveStartupPosition computes the exact startup top-left coordinate for the pet window.
// When a saved position exists, it is preserved verbatim if visible on any connected monitor,
// or gently clamped back onto the nearest display if monitors changed. First launch defaults
// to the bottom-right corner of the primary display's work area.
func resolveStartupPosition(cfg Config, winW, winH int, displays []mygo.Display, primary mygo.Display) (int, int, bool) {
	workOf := func(d mygo.Display) mygo.Rectangle {
		if d.WorkArea.Width > 0 && d.WorkArea.Height > 0 {
			return d.WorkArea
		}
		return d.Bounds
	}
	if cfg.HasPosition {
		x, y := cfg.X, cfg.Y
		if len(displays) == 0 {
			return x, y, true
		}
		cx, cy := x+winW/2, y+winH/2
		best := displays[0]
		bestDist := math.Inf(1)
		for _, d := range displays {
			b := d.Bounds
			if b.Width <= 0 || b.Height <= 0 {
				b = d.WorkArea
			}
			dx := math.Max(math.Max(float64(b.X-cx), 0), float64(cx-(b.X+b.Width)))
			dy := math.Max(math.Max(float64(b.Y-cy), 0), float64(cy-(b.Y+b.Height)))
			dist := dx*dx + dy*dy
			if dist < bestDist {
				bestDist = dist
				best = d
			}
		}
		area := workOf(best)
		if area.Width > 0 && area.Height > 0 {
			// Allow transparent click-through wings (left/right menu wings & top headroom)
			// to overhang screen edges so Zero can hug any monitor edge cleanly.
			const (
				padAllowX   = menuWingW + 48
				padAllowTop = 160
				padAllowBot = 48
			)
			minX := area.X - padAllowX
			maxX := area.X + area.Width - winW + padAllowX
			minY := area.Y - padAllowTop
			maxY := area.Y + area.Height - winH + padAllowBot
			if maxX < minX {
				maxX = minX
			}
			if maxY < minY {
				maxY = minY
			}
			if x < minX {
				x = minX
			} else if x > maxX {
				x = maxX
			}
			if y < minY {
				y = minY
			} else if y > maxY {
				y = maxY
			}
		}
		return x, y, true
	}

	area := workOf(primary)
	if area.Width > 0 && area.Height > 0 {
		// Position Zero's core column at bottom-right with a 24px margin; the invisible
		// right menu wing overhangs cleanly off the monitor edge.
		coreW := min(winW, petCoreW)
		wingW := max(0, (winW-coreW)/2)
		x := area.X + area.Width - wingW - coreW - 24
		y := area.Y + area.Height - winH - 12
		return x, y, true
	}
	return 0, 0, false
}

func (a *PetApp) schedulePositionSave() {
	cfgCopy := a.cfgSnapshot()
	a.moveSaveMu.Lock()
	if a.moveSaveTimer != nil {
		a.moveSaveTimer.Stop()
	}
	a.moveSaveTimer = time.AfterFunc(250*time.Millisecond, func() {
		_ = SaveConfig(a.cfgPath, cfgCopy)
	})
	a.moveSaveMu.Unlock()
}

func isGDKBackendX11() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("GDK_BACKEND")), "x11")
}

func (a *PetApp) shouldReapplyStartupPosition(hasRestore bool) bool {
	if !hasRestore || !isGDKBackendX11() {
		return false
	}
	return !a.userMovedWindow.Load()
}

func (a *PetApp) enforceWindowSize(win *mygo.Window, winW, winH int) {
	if win == nil || win.IsDestroyed() {
		return
	}
	curW, curH := win.ContentSize()
	if curW == winW && curH == winH {
		return
	}
	if winW > curW || winH > curH {
		win.SetMaximumSize(max(winW, curW), max(winH, curH))
		win.SetMinimumSize(winW, winH)
		win.SetMaximumSize(winW, winH)
	} else {
		win.SetMinimumSize(min(winW, curW), min(winH, curH))
		win.SetMaximumSize(winW, winH)
		win.SetMinimumSize(winW, winH)
	}
	win.SetContentSize(winW, winH)
}

func (a *PetApp) setupWindowAndTray() {
	winW, winH, _, _, _ := a.windowDims()
	cfg := a.cfgSnapshot()
	restoreX, restoreY, hasRestore := resolveStartupPosition(
		cfg, winW, winH,
		mygo.Screen.Displays(),
		mygo.Screen.PrimaryDisplay(),
	)
	if hasRestore {
		a.mu.Lock()
		a.cfg.X = restoreX
		a.cfg.Y = restoreY
		a.cfg.HasPosition = true
		a.mu.Unlock()
	}

	// Guard against KWin's initial auto-placement configure events overwriting saved position.
	a.ignoreMovesUntil = time.Now().Add(700 * time.Millisecond)

	// Always create as an AlwaysOnTop + SkipTaskbar + Frameless + Transparent overlay so
	// zakochan routes it to zwlr_layer_shell_v1 (cross-workspace floating); if the user
	// disabled AlwaysOnTop in config, drop it to Layer::Bottom immediately via SetAlwaysOnTop(false).
	opts := mygo.WindowOptions{
		Title:             "Zero Beat Pet",
		Width:             winW,
		Height:            winH,
		UseContentSize:    true,
		MinWidth:          winW,
		MinHeight:         winH,
		MaxWidth:          winW,
		MaxHeight:         winH,
		Frameless:         true,
		Transparent:       true,
		AlwaysOnTop:       true,
		SkipTaskbar:       true,
		DisableShadow:     true,
		DisableResize:     true,
		DisableMinimize:   true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		Content:           ui.View(a.view),
	}
	if hasRestore {
		pos := mygo.Point{X: restoreX, Y: restoreY}
		opts.Position = &pos
	}
	win := mygo.NewWindow(opts)
	if !cfg.AlwaysOnTop {
		win.SetAlwaysOnTop(false)
	}
	if len(a.iconPNG) > 0 {
		_ = win.SetIcon(a.iconPNG)
	}
	win.OnResize(func() {
		curW, curH := win.ContentSize()
		if curW != petCanvasW || curH != petCanvasH {
			a.enforceWindowSize(win, petCanvasW, petCanvasH)
		}
	})
	win.OnFocus(func() {
		if a.keymap != nil {
			a.keymap.ReloadIfChanged()
		}
	})
	win.OnBlur(func() {
		// Auto-close the right-click menu immediately whenever focus leaves Zero's window
		// (clicking blank desktop, any Wayland/X11 app, panel, or taskbar).
		a.bodyTrack.active = false
		a.hideMenuPopup(true)
	})
	win.OnMove(func() {
		if a.bodyTrack.active {
			a.bodyTrack.active = false
			a.userMovedWindow.Store(true)
		}
		if !a.userMovedWindow.Load() && time.Now().Before(a.ignoreMovesUntil) {
			return
		}
		a.userMovedWindow.Store(true)
		x, y := win.Position()
		a.mu.Lock()
		if x == a.cfg.X && y == a.cfg.Y && a.cfg.HasPosition {
			a.mu.Unlock()
			return
		}
		a.cfg.X = x
		a.cfg.Y = y
		a.cfg.HasPosition = true
		a.mu.Unlock()
		a.schedulePositionSave()
	})
	win.OnClose(func(_ *mygo.CloseEvent) {
		a.Shutdown()
		mygo.App.Quit()
	})
	a.win = win
	if a.musicCard != nil {
		a.musicCard.Init()
	}

	// Re-apply exact locked geometry & saved coordinates right after KWin maps the window
	// (KWin XWayland ignores pre-map gtk_window_move and can apply default size rules on map).
	// Skip SetPosition on native Wayland or once the user has started dragging/moving the pet.
	go func() {
		for _, delay := range []time.Duration{60 * time.Millisecond, 240 * time.Millisecond} {
			select {
			case <-a.stopCtx.Done():
				return
			case <-time.After(delay):
			}
			if win.IsDestroyed() {
				return
			}
			a.enforceWindowSize(win, winW, winH)
			if a.shouldReapplyStartupPosition(hasRestore) {
				win.SetPosition(restoreX, restoreY)
			}
		}
	}()

	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "zero-beat-pet",
		Icon:    a.iconPNG,
		ToolTip: "Zero Beat Desktop Pet",
		Menu:    a.buildTrayMenu(),
	})
	if err != nil {
		log.Printf("pet: system tray unavailable: %v", err)
	} else {
		a.mu.Lock()
		a.tray = tray
		a.mu.Unlock()
		tray.OnClick(func() {
			if a.win != nil {
				a.win.Show()
			}
		})
	}
}

func (a *PetApp) onAudioEnergy(energy float64, ok bool) {
	a.mu.Lock()
	a.hasAudioEnergy = ok
	if ok {
		a.audioEnergy = energy
	}
	a.mu.Unlock()
}

func (a *PetApp) onAudioBeat(strength float64) {
	a.mu.Lock()
	if strength > a.pendingBeats {
		a.pendingBeats = strength
	}
	a.mu.Unlock()
}

func (a *PetApp) maintainTrayLease() {
	a.mu.Lock()
	hasTray := a.tray != nil
	a.mu.Unlock()
	if a.client == nil || !hasTray {
		return
	}
	var loggedUnsupported bool
	for {
		if a.stopCtx.Err() != nil {
			return
		}
		err := a.client.HoldTrayLease(a.stopCtx, "zero-pet")
		if a.stopCtx.Err() != nil {
			return
		}

		var backoff time.Duration
		switch {
		case errors.Is(err, coreclient.ErrMethodNotFound):
			if !loggedUnsupported {
				log.Printf("pet: zero daemon does not support core.tray.acquire; will retry periodically")
				loggedUnsupported = true
			}
			backoff = 15 * time.Second
		case errors.Is(err, coreclient.ErrOffline):
			loggedUnsupported = false
			backoff = 1500 * time.Millisecond
		default:
			loggedUnsupported = false
			backoff = 700 * time.Millisecond
		}

		select {
		case <-a.stopCtx.Done():
			return
		case <-time.After(backoff):
		}
	}
}

func (a *PetApp) triggerCoreSync(settingsChanged, lyricsChanged bool) {
	if settingsChanged || lyricsChanged {
		a.mu.Lock()
		if settingsChanged {
			a.forceSettingsSync = true
		}
		if lyricsChanged {
			a.forceLyricsSync = true
		}
		a.mu.Unlock()
	}
	if a.syncCh == nil {
		return
	}
	select {
	case a.syncCh <- struct{}{}:
	default:
	}
}

func (a *PetApp) setEventsSubscribed(on bool) {
	a.mu.Lock()
	a.eventsSubscribed = on
	a.mu.Unlock()
}

// subscribeEventsLoop holds a single persistent `events.subscribe` Unix socket stream
// so Zero Core pushes playback/settings/track changes immediately without 350ms polling.
func (a *PetApp) subscribeEventsLoop() {
	if a.client == nil {
		return
	}
	var cursor string
	var loggedUnsupported bool
	for {
		if a.stopCtx.Err() != nil {
			return
		}
		firstBatch := true
		err := a.client.SubscribeEvents(a.stopCtx, cursor, func(batch coreclient.EventBatch) {
			if batch.Cursor != "" {
				cursor = batch.Cursor
			}
			if firstBatch {
				firstBatch = false
				a.setEventsSubscribed(true)
				a.triggerCoreSync(true, false)
				return
			}
			if len(batch.Events) == 0 {
				return
			}
			var relevant, settingsChg, lyricsChg bool
			for _, ev := range batch.Events {
				switch ev.Type {
				case "playback.track", "playback.state", "playback.mode", "playback.seeked",
					"playback.failed", "track.ended", "queue.ended", "core.shutting_down",
					"playback_track", "playback_state", "playback_mode", "playback_seeked",
					"playback_failed", "track_ended", "queue_ended", "core_shutting_down":
					relevant = true
				case "playback.settings", "settings.changed", "playback_settings", "settings_changed":
					relevant = true
					settingsChg = true
				case "lyrics.changed", "lyrics_changed":
					relevant = true
					lyricsChg = true
				case "playback.cover", "playback_cover":
					a.handleCoverEvent(ev.Data)
				}
			}
			if relevant {
				a.triggerCoreSync(settingsChg, lyricsChg)
			}
		})
		a.setEventsSubscribed(false)
		if a.stopCtx.Err() != nil {
			return
		}
		// Trigger an immediate sync on disconnect so offline/restart transitions reflect quickly.
		a.triggerCoreSync(false, false)

		var backoff time.Duration
		switch {
		case errors.Is(err, coreclient.ErrMethodNotFound):
			if !loggedUnsupported {
				log.Printf("pet: zero daemon does not support events.subscribe; falling back to polling")
				loggedUnsupported = true
			}
			backoff = 15 * time.Second
		case errors.Is(err, coreclient.ErrOffline):
			loggedUnsupported = false
			cursor = ""
			backoff = 1500 * time.Millisecond
		default:
			loggedUnsupported = false
			backoff = 800 * time.Millisecond
		}

		select {
		case <-a.stopCtx.Done():
			return
		case <-time.After(backoff):
		}
	}
}

func (a *PetApp) pollCoreLoop() {
	// Immediate initial poll
	a.pollOnce()

	for {
		a.mu.Lock()
		online := a.core.online
		playing := online && a.core.player.State == "playing"
		subscribed := a.eventsSubscribed
		a.mu.Unlock()

		var interval time.Duration
		switch {
		case !online:
			interval = 1500 * time.Millisecond
		case subscribed && playing:
			// Event-driven mode: gentle 10s heartbeat for drift correction only.
			interval = 10 * time.Second
		case subscribed:
			// Idle/paused with live event stream: minimal 30s heartbeat.
			interval = 30 * time.Second
		default:
			// Fallback polling when daemon does not support events.subscribe.
			interval = 500 * time.Millisecond
		}

		timer := time.NewTimer(interval)
		select {
		case <-a.stopCtx.Done():
			timer.Stop()
			return
		case <-a.syncCh:
			timer.Stop()
			a.pollOnce()
		case <-timer.C:
			a.pollOnce()
		}
	}
}

func (a *PetApp) pollOnce() {
	a.pollMu.Lock()
	defer a.pollMu.Unlock()

	if a.stopCtx.Err() != nil || a.client == nil {
		return
	}

	ctx, cancel := context.WithTimeout(a.stopCtx, 1800*time.Millisecond)
	defer cancel()

	info, err := a.client.CoreInfo(ctx)
	if err != nil {
		a.mu.Lock()
		wasOnline := a.core.online
		a.core.online = false
		a.core.info = coreclient.CoreInfo{}
		a.core.player = coreclient.PlayerState{}
		a.core.songID = ""
		a.core.lyrics = nil
		a.core.lyricOffsetMS = 0
		a.core.hasTagEnergy = false
		a.core.compDB = 0
		a.core.songCompDB = 0
		a.core.desktopNotifications = false
		a.core.notifySound = false
		a.core.notifyPetBubble = true
		a.core.notifyMusicCard = true
		a.core.hasSettings = false
		a.initialCoreSynced = false
		a.lastSeenSongID = ""
		a.announce = announceState{}
		a.mu.Unlock()
		if a.audioMon != nil {
			a.audioMon.SetActive(false)
		}
		if wasOnline {
			a.refreshUIAndTray()
		}
		return
	}

	ps, err := a.client.PlayerState(ctx)
	if err != nil {
		if errors.Is(err, coreclient.ErrOffline) {
			a.mu.Lock()
			a.core.online = false
			a.core.songID = ""
			a.core.lyrics = nil
			a.core.hasTagEnergy = false
			a.initialCoreSynced = false
			a.lastSeenSongID = ""
			a.announce = announceState{}
			a.mu.Unlock()
			if a.audioMon != nil {
				a.audioMon.SetActive(false)
			}
			a.refreshUIAndTray()
		}
		return
	}

	now := time.Now()
	a.mu.Lock()
	prevSongID, songID, vibe, trayChanged, cardTrack, coverUpdatedPath := a.applyCoreStateLocked(info, ps, now)
	needSettings := !a.core.hasSettings || trayChanged || songID != prevSongID || a.forceSettingsSync
	needLyrics := (songID != "" && songID != prevSongID) || (songID != "" && a.forceLyricsSync)
	a.forceSettingsSync = false
	a.forceLyricsSync = false
	a.mu.Unlock()

	if cardTrack != nil && a.musicCard != nil {
		a.musicCard.ShowTrack(*cardTrack)
	} else if coverUpdatedPath != "" && a.musicCard != nil {
		a.musicCard.UpdateCover(songID, coverUpdatedPath)
	}

	if needSettings {
		if st, serr := a.client.Settings(ctx); serr == nil {
			a.mu.Lock()
			if a.core.online {
				a.core.compDB = st.CompDB
				if a.core.songID == songID {
					a.core.songCompDB = st.SongCompDB
				}
				a.core.desktopNotifications = st.DesktopNotifications
				a.core.notifySound = st.NotifySound
				a.core.notifyPetBubble = st.NotifyPetBubble
				a.core.notifyMusicCard = st.NotifyMusicCard
				a.core.hasSettings = true
			}
			a.mu.Unlock()
		}
	}

	// Fetch lyrics (including saved offset_ms) and tag energy whenever the track changes or lyrics update.
	// Use a dedicated 8s timeout for lyrics.get because uncached online lyric fetches (NetEase/LRCLIB)
	// can exceed pollOnce's 1.8s fast RPC budget.
	if needLyrics {
		lyricsCtx, lyricsCancel := context.WithTimeout(a.stopCtx, 8*time.Second)
		var parsedLyrics []coreclient.LyricLine
		var lyricOffsetMS int64
		lyricsOK := false
		if lyr, lerr := a.client.Lyrics(lyricsCtx, songID); lerr == nil {
			parsedLyrics = lyr.ParsedLines()
			lyricOffsetMS = int64(lyr.OffsetMS)
			lyricsOK = true
		}
		lyricsCancel()
		var tagE float64
		var hasTagE bool
		tagsOK := false
		if tags, terr := a.client.Tags(ctx, songID); terr == nil {
			tagsOK = true
			if tags.Found {
				tagE, hasTagE = coreclient.ParseEnergyValue(tags.Energy)
			}
		}
		a.mu.Lock()
		if a.core.online && a.core.songID == songID {
			if lyricsOK {
				a.core.lyrics = parsedLyrics
				a.core.lyricOffsetMS = lyricOffsetMS
			}
			if tagsOK {
				a.core.tagEnergy = tagE
				a.core.hasTagEnergy = hasTagE
			}
		}
		a.mu.Unlock()
	}

	// Coordinate real-time Linux audio monitor: ONLY active when vibe=="auto" AND playing!
	wantAudio := vibe == puppet.VibeAuto && ps.State == "playing"
	if a.audioMon != nil {
		a.audioMon.SetActive(wantAudio)
	}

	if trayChanged {
		a.refreshUIAndTray()
	} else {
		a.repaint()
	}
}

func (a *PetApp) handleCoverEvent(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var data coreclient.CoverEventData
	if err := json.Unmarshal(raw, &data); err != nil {
		return
	}
	songID := strings.TrimSpace(data.SongID)
	coverPath := strings.TrimSpace(data.CoverPath)
	if songID == "" || coverPath == "" {
		return
	}
	a.mu.Lock()
	if a.core.player.Current != nil && strings.TrimSpace(a.core.player.Current.ID) == songID {
		cur := *a.core.player.Current
		cur.CoverPath = coverPath
		a.core.player.Current = &cur
	}
	a.mu.Unlock()
	if a.musicCard != nil {
		a.musicCard.UpdateCover(songID, coverPath)
	}
}

func (a *PetApp) applyCoreStateLocked(info coreclient.CoreInfo, ps coreclient.PlayerState, now time.Time) (prevSongID, songID string, vibe puppet.VibeMode, trayChanged bool, cardTrack *MusicCardTrack, coverUpdatedPath string) {
	if ps.Current != nil {
		songID = strings.TrimSpace(ps.Current.ID)
	}

	prevSongID = a.core.songID
	prevOnline := a.core.online
	prevState := a.core.player.State
	prevMode := a.core.player.Mode
	prevMuted := a.core.player.Muted
	prevPID := a.core.info.PID
	prevCover := ""
	if a.core.player.Current != nil && strings.TrimSpace(a.core.player.Current.ID) == songID {
		prevCover = strings.TrimSpace(a.core.player.Current.CoverPath)
	}

	if ps.Current != nil {
		if strings.TrimSpace(ps.Current.CoverPath) == "" && prevCover != "" && songID == prevSongID {
			// Preserve cover_path already delivered via playback.cover event.
			ps.Current.CoverPath = prevCover
		} else if songID != "" && songID == prevSongID && strings.TrimSpace(ps.Current.CoverPath) != "" && strings.TrimSpace(ps.Current.CoverPath) != prevCover {
			coverUpdatedPath = strings.TrimSpace(ps.Current.CoverPath)
		}
	}

	a.core.online = true
	a.core.info = info
	a.core.player = ps
	a.core.polledAt = now
	if songID != prevSongID {
		a.core.songID = songID
		a.core.lyrics = nil
		a.core.lyricOffsetMS = 0
		a.core.hasTagEnergy = false
	}
	vibe = a.cfg.VibeMode

	// Only trigger track-change notifications on genuine track changes, NOT initial startup sync.
	genuineTrackChange := false
	if !a.initialCoreSynced {
		a.initialCoreSynced = true
	} else if songID != "" && songID != a.lastSeenSongID {
		genuineTrackChange = true
	}
	a.lastSeenSongID = songID

	if genuineTrackChange && ps.Current != nil {
		title := ps.Current.DisplayTitle()
		artist := strings.TrimSpace(ps.Current.Artist)
		if title != "" {
			if a.core.notifyPetBubble {
				sub := artist
				if sub == "" {
					sub = "正在播放"
				}
				a.announce = announceState{
					title: title,
					sub:   sub,
					until: now.Add(announceDuration),
				}
			}
			if a.core.notifyMusicCard {
				badge := ""
				if ps.Mode != "" {
					badge = playModeLabel(ps.Mode)
				}
				cardTrack = &MusicCardTrack{
					SongID:    songID,
					Title:     title,
					Artist:    artist,
					Album:     strings.TrimSpace(ps.Current.Album),
					Badge:     badge,
					CoverPath: strings.TrimSpace(ps.Current.CoverPath),
				}
			}
		}
	}

	trayChanged = !prevOnline || prevState != ps.State || prevSongID != songID ||
		prevMode != ps.Mode || prevMuted != ps.Muted || prevPID != info.PID
	return prevSongID, songID, vibe, trayChanged, cardTrack, coverUpdatedPath
}

func (a *PetApp) repaint() {
	if a.win == nil || a.win.IsDestroyed() {
		return
	}
	a.win.Update(func() {
		a.rootEl.Repaint()
	})
}

func (a *PetApp) refreshUIAndTray() {
	if a.win == nil || a.win.IsDestroyed() {
		return
	}
	a.win.Update(func() {
		a.mu.Lock()
		tray := a.tray
		a.mu.Unlock()
		if tray != nil {
			tray.SetMenu(a.buildTrayMenu())
		}
		a.rootEl.Repaint()
	})
}

func (a *PetApp) showToast(mainText, subText string, dur time.Duration) {
	a.mu.Lock()
	a.toast = toastState{
		text:  mainText,
		sub:   subText,
		until: time.Now().Add(dur),
	}
	a.mu.Unlock()
	a.repaint()
}

// view builds the completely transparent retained-mode native UI tree once per window.
func (a *PetApp) view() {
	ui.Current().Root().Style(s.Background(s.Transparent))
	ui.Shortcut(0, ui.KeyEscape, func() {
		if a.menuOpen {
			a.hideMenuPopup(false)
		}
	})

	winW, winH, petX, petY, petSize := a.windowDims()
	headH := petSize * 0.48
	initHead := ui.Rect{X: petX, Y: petY, W: petSize, H: headH}
	initBody := ui.Rect{X: petX, Y: petY + headH, W: petSize, H: petSize - headH}
	initMenu := a.menuCardCanvasRect()

	a.bubbleRectSig = ui.NewSignal(ui.Rect{})
	a.headRectSig = ui.NewSignal(initHead)
	a.bodyRectSig = ui.NewSignal(initBody)
	a.cardRectSig = ui.NewSignal(ui.Rect{})
	a.menuRectSig = ui.NewSignal(initMenu)
	a.bubbleShowSig = ui.NewSignal(false)
	a.cardShowSig = ui.NewSignal(false)
	a.menuOpenSig = ui.NewSignal(a.menuOpen)
	a.cardCursorSig = ui.NewSignal(s.CursorDefault)
	a.menuCursorSig = ui.NewSignal(s.CursorDefault)
	a.lastHitSync = petHitZones{
		head:       initHead,
		body:       initBody,
		menu:       initMenu,
		menuOpen:   a.menuOpen,
		cardCursor: s.CursorDefault,
		menuCursor: s.CursorDefault,
	}

	// Root transparent container: handles scroll wheel (volume), TUI-compatible playback
	// keyboard shortcuts, hover gaze tracking, and right-click popover menu triggers.
	root := ui.Box().
		Style(
			s.Width(float32(winW)),
			s.Height(float32(winH)),
			s.Background(s.Transparent),
		).
		Focusable().
		AutoFocus().
		FocusRing(false).
		OnScroll(func(ev ui.ScrollEvent) bool {
			if !a.menuOpen {
				a.handleScroll(ev.DY)
				return true
			}
			return false
		}).
		OnKey(func(ev ui.KeyEvent) bool {
			if ev.Key == ui.KeyEscape && a.menuOpen {
				a.hideMenuPopup(false)
				return true
			}
			return a.handleKeyDown(ev)
		}).
		OnPointerMove(func(x, y float32) {
			a.handleRootPointerMove(x, y)
		}).
		OnHover(func(in bool) {
			a.handleRootHover(in)
		}).
		ObserveInput(func(ev ui.InputEvent) {
			a.handleRootObservedInput(ev)
		}).
		OnPointer(func(ev ui.PointerEvent) {
			a.handleRootPointer(ev)
		}).
		Draw(func(p *ui.Painter, _ ui.Rect) {
			a.drawScene(p)
		})
	a.rootEl = root

	root.Children(func() {
		// 1) Interactive Bubble click overlay (click toggles play/pause when bubble is visible)
		ui.Box().
			Style(
				s.Position(s.Absolute),
				s.Left(func() float32 { return a.bubbleRectSig.Get().X }),
				s.Top(func() float32 { return a.bubbleRectSig.Get().Y }),
				s.Width(func() float32 { return a.bubbleRectSig.Get().W }),
				s.Height(func() float32 { return a.bubbleRectSig.Get().H }),
				s.Background(s.Transparent),
				s.Cursor(s.CursorPointer),
			).
			PassThrough(func() bool { return !a.bubbleShowSig.Get() }).
			OnPointer(func(ev ui.PointerEvent) {
				if ev.Button == 1 {
					a.handleRootPointer(ev)
					return
				}
				if ev.Button == 0 && ev.Kind == ui.PointerPress && a.menuOpen {
					a.hideMenuPopup(false)
				}
				a.handleBubbleInput(ev)
			})

		// 2) Top of head hit zone (relY < 0.48): press/rub to squish + happy + blush, double-click opens TUI
		ui.Box().
			Style(
				s.Position(s.Absolute),
				s.Left(func() float32 { return a.headRectSig.Get().X }),
				s.Top(func() float32 { return a.headRectSig.Get().Y }),
				s.Width(func() float32 { return a.headRectSig.Get().W }),
				s.Height(func() float32 { return a.headRectSig.Get().H }),
				s.Background(s.Transparent),
			).
			OnPointer(func(ev ui.PointerEvent) {
				if ev.Button == 1 {
					a.handleRootPointer(ev)
					return
				}
				if ev.Button == 0 && ev.Kind == ui.PointerPress && a.menuOpen {
					a.hideMenuPopup(false)
				}
				a.handleHeadInput(ev)
			})

		// 3) Body hit zone (relY >= 0.48): DragWindow moves smoothly via compositor, double-click opens TUI.
		// Passes through while inline menu is open so a left-click on body closes the menu.
		ui.Box().
			Style(
				s.Position(s.Absolute),
				s.Left(func() float32 { return a.bodyRectSig.Get().X }),
				s.Top(func() float32 { return a.bodyRectSig.Get().Y }),
				s.Width(func() float32 { return a.bodyRectSig.Get().W }),
				s.Height(func() float32 { return a.bodyRectSig.Get().H }),
				s.Background(s.Transparent),
			).
			PassThrough(a.menuOpenSig).
			DragWindow().
			OnWindowDoubleClick(func() {
				a.launchTUI()
			})

		// 4) Bottom hover mini control card hit overlay (active only while visible)
		ui.Box().
			Style(
				s.Position(s.Absolute),
				s.Left(func() float32 { return a.cardRectSig.Get().X }),
				s.Top(func() float32 { return a.cardRectSig.Get().Y }),
				s.Width(func() float32 { return a.cardRectSig.Get().W }),
				s.Height(func() float32 { return a.cardRectSig.Get().H }),
				s.Background(s.Transparent),
				s.Cursor(a.cardCursorSig),
			).
			PassThrough(func() bool { return !a.cardShowSig.Get() }).
			OnPointer(func(ev ui.PointerEvent) {
				if ev.Button == 1 {
					a.handleRootPointer(ev)
					return
				}
				if ev.Button == 0 && ev.Kind == ui.PointerPress && a.menuOpen {
					a.hideMenuPopup(false)
				}
				a.handleCardInput(ev, a.playerCard.lastCardRect)
			})

		// 5) Lightweight hit overlay for the inline right-click menu card (rendered directly
		// inside drawScene's GPU pass without offscreen Opacity/Scale FBO thrashing).
		ui.Box().
			Style(
				s.Position(s.Absolute),
				s.Left(func() float32 { return a.menuRectSig.Get().X }),
				s.Top(func() float32 { return a.menuRectSig.Get().Y }),
				s.Width(func() float32 { return a.menuRectSig.Get().W }),
				s.Height(func() float32 { return a.menuRectSig.Get().H }),
				s.Background(s.Transparent),
				s.Cursor(a.menuCursorSig),
			).
			PassThrough(func() bool { return !a.menuOpenSig.Get() }).
			OnPointerMove(func(x, y float32) {
				if !a.menuOpen {
					return
				}
				mRect := a.menuCardCanvasRect()
				hit := a.menuPopup.HitTest(mRect.X+x, mRect.Y+y)
				if hit != a.menuHoverHit {
					a.menuHoverHit = hit
					a.updateMenuCursor()
					a.rootEl.Repaint()
				}
			}).
			OnHover(func(in bool) {
				if !in && !a.menuPressActive && a.menuHoverHit != MenuHitNone {
					a.menuHoverHit = MenuHitNone
					a.updateMenuCursor()
					a.rootEl.Repaint()
				}
			}).
			OnPointer(func(ev ui.PointerEvent) {
				a.handleMenuInput(ev, a.menuCardCanvasRect())
			})
	})
}

func (a *PetApp) updateMenuCursor() {
	if a.menuCursorSig == nil {
		return
	}
	cur := s.CursorDefault
	if a.menuOpen && a.menuPopup.IsHitEnabled(a.menuHoverHit, a.menuState()) {
		cur = s.CursorPointer
	}
	a.menuCursorSig.Set(cur)
}

func (a *PetApp) updateCardCursor() {
	if a.cardCursorSig == nil {
		return
	}
	cur := s.CursorDefault
	if a.cardHoverHit != PlayerCardNone {
		cur = s.CursorPointer
	}
	a.cardCursorSig.Set(cur)
}

func (a *PetApp) handleRootPointerMove(px, py float32) {
	a.hoverOver = true
	a.hoverX = px
	a.hoverY = py
	winW, _, petX, petY, petSize := a.windowDims()
	petRect := ui.Rect{X: petX, Y: petY, W: petSize, H: petSize}
	cardBaseRect := playerCardBaseRect(winW, petY, petSize)

	cx := petRect.X + petRect.W*0.5
	cy := petRect.Y + petRect.H*0.56
	tx := math.Tanh(float64(px-cx) / math.Max(140, float64(petSize)*1.1))
	ty := math.Tanh(float64(py-cy) / math.Max(120, float64(petSize)*1.0))
	a.animator.SetPointer(true, tx, ty)

	prevHit := a.cardHoverHit
	a.updateHoverState(ui.Current().Now(), true, px, py, petRect, cardBaseRect, a.bubble.lastCardRect)
	if a.cardHoverHit != prevHit {
		a.updateCardCursor()
	}
	a.rootEl.Repaint()
}

func (a *PetApp) handleRootHover(in bool) {
	if in {
		a.hoverOver = true
		return
	}
	a.hoverOver = false
	if !a.headTrack.active {
		a.animator.SetPointer(false, 0, 0)
	}
	winW, _, petX, petY, petSize := a.windowDims()
	petRect := ui.Rect{X: petX, Y: petY, W: petSize, H: petSize}
	cardBaseRect := playerCardBaseRect(winW, petY, petSize)
	prevHit := a.cardHoverHit
	a.updateHoverState(ui.Current().Now(), false, 0, 0, petRect, cardBaseRect, a.bubble.lastCardRect)
	if a.cardHoverHit != prevHit {
		a.updateCardCursor()
	}
	a.rootEl.Repaint()
}

func (a *PetApp) handleRootObservedInput(ev ui.InputEvent) {
	if ev.Kind != ui.InputPointerDown && ev.Kind != ui.InputPointerUp {
		return
	}
	now := time.Now()
	if c := ui.Current(); c != nil {
		now = c.Now()
	}
	_, _, petX, petY, petSize := a.windowDims()
	petRect := ui.Rect{X: petX, Y: petY, W: petSize, H: petSize}
	headH := petSize * 0.48
	bodyRect := ui.Rect{X: petX, Y: petY + headH, W: petSize, H: petSize - headH}
	a.observeBodyTap(ev, now, petRect, bodyRect)
}

func (a *PetApp) observeBodyTap(ev ui.InputEvent, now time.Time, petRect, bodyRect ui.Rect) {
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button != 0 || a.menuOpen {
			a.bodyTrack.active = false
			return
		}
		if ev.Clicks == 1 && pointInRect(ev.X, ev.Y, bodyRect) {
			// User interacted with the draggable body; do not yank window back on startup timer.
			a.userMovedWindow.Store(true)
			tr := bodyPressTrack{active: true, x: ev.X, y: ev.Y, at: now}
			if a.win != nil && !a.win.IsDestroyed() {
				tr.winX, tr.winY = a.win.Position()
				tr.hasWinPos = true
			}
			a.bodyTrack = tr
		} else {
			a.bodyTrack.active = false
		}
	case ui.InputPointerUp:
		if ev.Button != 0 || !a.bodyTrack.active {
			return
		}
		tr := a.bodyTrack
		a.bodyTrack.active = false
		if ev.Canceled || ev.Clicks > 1 {
			return
		}
		if tr.hasWinPos && a.win != nil && !a.win.IsDestroyed() {
			wx, wy := a.win.Position()
			if wx != tr.winX || wy != tr.winY {
				return
			}
		}
		move := math.Hypot(float64(ev.X-tr.x), float64(ev.Y-tr.y))
		dt := now.Sub(tr.at)
		if move < 8 && dt < 400*time.Millisecond && pointInRect(ev.X, ev.Y, petRect) {
			a.animator.TriggerPoke()
			a.rootEl.Repaint()
		}
	}
}

func (a *PetApp) handleRootPointer(ev ui.PointerEvent) {
	_, _, petX, petY, petSize := a.windowDims()
	petRect := ui.Rect{X: petX, Y: petY, W: petSize, H: petSize}
	headH := petSize * 0.48
	bodyRect := ui.Rect{X: petX, Y: petY + headH, W: petSize, H: petSize - headH}
	menuCardRect := a.menuCardCanvasRect()
	a.observePointer(ev, petRect, bodyRect, menuCardRect)
}

func (a *PetApp) syncHitZones(petRect, bRect, cRect ui.Rect) {
	if a.headRectSig == nil {
		return
	}
	headH := petRect.H * 0.48
	cardCur := s.CursorDefault
	if a.cardHoverHit != PlayerCardNone {
		cardCur = s.CursorPointer
	}
	menuCur := s.CursorDefault
	if a.menuOpen && a.menuPopup.IsHitEnabled(a.menuHoverHit, a.menuState()) {
		menuCur = s.CursorPointer
	}
	next := petHitZones{
		bubble:     bRect,
		head:       ui.Rect{X: petRect.X, Y: petRect.Y, W: petRect.W, H: headH},
		body:       ui.Rect{X: petRect.X, Y: petRect.Y + headH, W: petRect.W, H: petRect.H - headH},
		card:       cRect,
		menu:       a.menuCardCanvasRect(),
		bubbleShow: a.bubbleAlpha > 0.02 && bRect.W > 10 && bRect.H > 10,
		cardShow:   a.cardAlpha > 0.02 && cRect.W > 10 && cRect.H > 10,
		menuOpen:   a.menuOpen,
		cardCursor: cardCur,
		menuCursor: menuCur,
	}
	if next == a.lastHitSync {
		return
	}
	a.lastHitSync = next
	if c := ui.Current(); c != nil {
		c.Post(func() {
			a.bubbleRectSig.Set(next.bubble)
			a.headRectSig.Set(next.head)
			a.bodyRectSig.Set(next.body)
			a.cardRectSig.Set(next.card)
			a.menuRectSig.Set(next.menu)
			a.bubbleShowSig.Set(next.bubbleShow)
			a.cardShowSig.Set(next.cardShow)
			a.menuOpenSig.Set(next.menuOpen)
			a.cardCursorSig.Set(next.cardCursor)
			a.menuCursorSig.Set(next.menuCursor)
		})
	}
}

func (a *PetApp) updateHoverState(now time.Time, over bool, px, py float32, petRect, cardBaseRect, bubbleRect ui.Rect) {
	bridgeRect := ui.Rect{
		X: cardBaseRect.X,
		Y: petRect.Y + petRect.H - 2,
		W: cardBaseRect.W,
		H: playerCardGap + 8,
	}

	onPet := over && pointInRect(px, py, petRect)
	onCard := over && a.cardAlpha > 0.02 && (pointInRect(px, py, cardBaseRect) || pointInRect(px, py, a.playerCard.lastCardRect) || pointInRect(px, py, bridgeRect))
	onBubbleWhileHovering := over && a.cardAlpha > 0.02 && bubbleRect.W > 8 && pointInRect(px, py, bubbleRect)

	if onPet || onCard || onBubbleWhileHovering || a.cardPressActive {
		graceUntil := now.Add(cardHoverGrace)
		if graceUntil.After(a.cardHoverUntil) {
			a.cardHoverUntil = graceUntil
		}
	}

	if over && a.cardAlpha > 0.02 {
		a.cardHoverHit = a.playerCard.HitTest(px, py)
		a.cardHoverX = px
	} else if !a.cardPressActive {
		a.cardHoverHit = PlayerCardNone
	}
}

func (a *PetApp) extendCardHover(now time.Time, d time.Duration) {
	target := now.Add(d)
	if target.After(a.cardHoverUntil) {
		a.cardHoverUntil = target
	}
}

func (a *PetApp) stepVisibility(dt float64, now time.Time, wantBubble bool) (wantCard bool) {
	wantCard = now.Before(a.cardHoverUntil)
	if wantCard {
		a.cardAlpha = min(1, a.cardAlpha+float32(dt/cardFadeInSec))
	} else {
		a.cardAlpha = max(0, a.cardAlpha-float32(dt/cardFadeOutSec))
	}
	if wantBubble {
		a.bubbleAlpha = min(1, a.bubbleAlpha+float32(dt/bubbleFadeInSec))
	} else {
		a.bubbleAlpha = max(0, a.bubbleAlpha-float32(dt/bubbleFadeOutSec))
	}
	if a.menuOpen {
		a.menuAlpha = min(1, a.menuAlpha+float32(dt/menuFadeInSec))
	} else {
		a.menuAlpha = max(0, a.menuAlpha-float32(dt/menuFadeOutSec))
	}
	return wantCard
}

func (a *PetApp) drawScene(p *ui.Painter) {
	now := p.Now()
	dt := 1.0 / 30.0
	if !a.lastFrameTime.IsZero() {
		d := now.Sub(a.lastFrameTime).Seconds()
		if d > 0.001 && d < 0.1 {
			dt = d
		}
	}
	a.lastFrameTime = now

	winW, _, petX, petY, petSize := a.windowDims()
	petRect := ui.Rect{X: petX, Y: petY, W: petSize, H: petSize}
	bubbleArea := bubbleAreaForMenu(winW, petY, a.menuOpen)
	cardBaseRect := playerCardBaseRect(winW, petY, petSize)

	// Keep hover grace alive while pointer rests inside the window.
	if a.hoverOver {
		a.updateHoverState(now, true, a.hoverX, a.hoverY, petRect, cardBaseRect, a.bubble.lastCardRect)
	}

	// Snapshot shared state from Core poller & audio monitor
	a.mu.Lock()
	cfg := a.cfg
	snap := a.core
	audioE := a.audioEnergy
	hasAudioE := a.hasAudioEnergy
	beatKick := a.pendingBeats
	a.pendingBeats = 0
	toast := a.toast
	announce := a.announce
	a.mu.Unlock()

	playing := snap.online && snap.player.State == "playing"
	a.animator.SyncPlayback(snap.online, playing)
	a.animator.SetVibe(cfg.VibeMode)

	// Energy priority in auto mode: live audio monitor -> Zero Core track tag energy -> default pop (0.55)
	if hasAudioE {
		a.animator.SetExternalEnergy(audioE, true)
	} else if snap.hasTagEnergy {
		a.animator.SetExternalEnergy(snap.tagEnergy, true)
	} else {
		a.animator.SetExternalEnergy(0.55, false)
	}
	if beatKick > 0 {
		a.animator.TriggerAudioBeat(beatKick)
	}

	frame := a.animator.Step(dt)
	a.solver.Solve(frame.Pose, dt, frame.FX)

	// Step smooth pet size transition and recompute rects so there is zero frame lag.
	sizeAnimating := a.stepSizeAnim(dt)
	if sizeAnimating {
		winW, _, petX, petY, petSize := a.windowDims()
		petRect = ui.Rect{X: petX, Y: petY, W: petSize, H: petSize}
		bubbleArea = bubbleAreaForMenu(winW, petY, a.menuOpen)
		cardBaseRect = playerCardBaseRect(winW, petY, petSize)
	}

	// Interpolate playback position smoothly between Core polls for crisp lyrics & progress bar
	posMS := interpolatedPositionMS(snap, now)

	// 1) Draw Zero puppet natively via GPU Painter (always scales crisp 224px cached paths on GPU)
	a.renderer.DrawSmooth(p, petRect, a.solver, frame, true)

	// 2) Resolve top bubble content (toast > song-change announce > hover track > optional persistent lyrics)
	hoverActive := now.Before(a.cardHoverUntil)
	mainText, subText, isToast, accentDot := a.resolveBubbleContent(snap, toast, announce, frame.Stage, hoverActive, posMS, now)
	wantBubble := mainText != "" || subText != ""
	if wantBubble {
		a.lastBubbleMain = mainText
		a.lastBubbleSub = subText
		a.lastBubbleToast = isToast
		a.lastBubbleDot = accentDot
	}
	a.stepVisibility(dt, now, wantBubble)

	var bRect ui.Rect
	if a.bubbleAlpha > 0.02 && (a.lastBubbleMain != "" || a.lastBubbleSub != "") {
		bRect = a.bubble.Draw(p, bubbleArea, a.lastBubbleMain, a.lastBubbleSub, a.lastBubbleToast, a.lastBubbleDot, a.bubbleAlpha)
	} else {
		a.bubble.lastCardRect = ui.Rect{}
	}

	// 3) Draw bottom hover mini control card (progress bar + 5 vector buttons, zero title text)
	var cRect ui.Rect
	if a.cardAlpha > 0.02 {
		var progress float32
		if snap.online && snap.player.DurationMS > 0 {
			progress = float32(puppet.Clamp(float64(posMS)/float64(snap.player.DurationMS), 0, 1))
		}
		cardState := PlayerCardState{
			Online:     snap.online,
			Playing:    playing,
			Mode:       snap.player.Mode,
			Progress:   progress,
			DurationMS: snap.player.DurationMS,
			HoverHit:   a.cardHoverHit,
			PressedHit: a.cardPressedHit,
			HoverX:     a.cardHoverX,
		}
		cRect = a.playerCard.Draw(p, cardBaseRect, cardState, a.cardAlpha)
	} else {
		a.playerCard.lastLayout = PlayerCardLayout{}
		a.playerCard.lastCardRect = ui.Rect{}
		a.cardHoverHit = PlayerCardNone
	}

	// 4) Draw inline frosted-dark right-click menu directly in this GPU pass (zero offscreen FBO/Scale thrash)
	if a.menuAlpha > 0.02 {
		inv := 1.0 - a.menuAlpha
		ease := 1.0 - inv*inv*inv
		mRect := a.menuCardCanvasRect()
		slide := (1.0 - ease) * 6.0
		if a.menuOnLeft {
			mRect.X += slide
		} else {
			mRect.X -= slide
		}
		a.menuPopup.DrawAlpha(p, mRect, a.menuState(), ease)
	}

	// Update click-through input region & retained hit-box signals whenever rects change
	if !sizeAnimating {
		var menuInputRect ui.Rect
		if a.menuOpen {
			menuInputRect = a.menuCardCanvasRect()
		}
		a.syncInputRegion(petRect, bRect, cRect, menuInputRect)
		a.syncHitZones(petRect, bRect, cRect)
	}

	// Schedule next animation frame at adaptive FPS (60 during smooth size/menu transitions, 30 while fading).
	// For sub-60 FPS, use Painter.RepaintAfter so the compositor sleeps cleanly between frames.
	targetFPS := frame.TargetFPS
	if sizeAnimating || (a.menuAlpha > 0 && a.menuAlpha < 1) {
		if targetFPS < 60 {
			targetFPS = 60
		}
	} else if (a.bubbleAlpha > 0 && a.bubbleAlpha < 1) || (a.cardAlpha > 0 && a.cardAlpha < 1) {
		if targetFPS < 30 {
			targetFPS = 30
		}
	}
	if targetFPS >= 60 {
		p.AnimationFrameRate(float32(targetFPS))
	} else if targetFPS > 0 {
		p.RepaintAfter(time.Duration(float64(time.Second) / float64(targetFPS)))
	}
}

func interpolatedPositionMS(snap coreSnapshot, now time.Time) int64 {
	posMS := snap.player.PositionMS
	if snap.online && snap.player.State == "playing" && !snap.polledAt.IsZero() {
		elapsed := now.Sub(snap.polledAt).Seconds()
		if elapsed > 0 && elapsed < 65.0 {
			speed := snap.player.Speed
			if speed <= 0 || math.IsNaN(speed) || math.IsInf(speed, 0) {
				speed = 1.0
			}
			posMS += int64(math.Round(elapsed * 1000.0 * speed))
		}
	}
	if snap.player.DurationMS > 0 && posMS > snap.player.DurationMS {
		posMS = snap.player.DurationMS
	}
	if posMS < 0 {
		posMS = 0
	}
	return posMS
}

func (a *PetApp) resolveBubbleContent(snap coreSnapshot, toast toastState, announce announceState, stage puppet.Stage, hoverActive bool, posMS int64, now time.Time) (mainText, subText string, isToast, accentDot bool) {
	// 1) Action toast always takes highest priority (volume, mute, mode, vibe, core feedback)
	if toast.text != "" && now.Before(toast.until) {
		return toast.text, toast.sub, true, true
	}

	// 2) Transient 4.5s song-change announcement bubble
	if announce.title != "" && now.Before(announce.until) {
		return announce.title, announce.sub, false, true
	}

	title := ""
	artist := ""
	if snap.player.Current != nil {
		title = snap.player.Current.DisplayTitle()
		artist = strings.TrimSpace(snap.player.Current.Artist)
	}

	// 3) Hover track-title bubble (appears smoothly together with the bottom control card)
	if hoverActive {
		if !snap.online {
			return "Zero 核心未运行", "点击下方播放启动核心", false, false
		}
		if title != "" {
			sub := artist
			if sub == "" {
				if snap.player.State == "playing" {
					sub = "正在播放"
				} else {
					sub = "已暂停"
				}
			}
			return title, sub, false, snap.player.State == "playing"
		}
		return "未在播放", "双击 Zero 打开终端", false, false
	}

	// 4) Optional persistent lyrics bubble (off by default; enabled via "常驻歌词气泡")
	if !a.cfgSnapshot().PersistentBubble {
		return "", "", false, false
	}
	if !snap.online {
		return "Zero 核心未运行", "右键或托盘启动核心", false, false
	}

	trackSub := title
	if title != "" && artist != "" {
		trackSub = title + " · " + artist
	}

	if snap.player.State == "playing" {
		if len(snap.lyrics) > 0 {
			cur, next := coreclient.ActiveLyric(snap.lyrics, posMS-snap.lyricOffsetMS)
			if cur != "" {
				return cur, trackSub, false, true
			}
			if next != "" {
				return next, trackSub, false, true
			}
		}
		if title != "" {
			return title, artist, false, true
		}
		return "正在播放", "Zero Beat", false, true
	}

	// Paused / Idle / Sleep (persistent mode)
	if stage == puppet.StageSleep {
		if title != "" {
			return "小憩中 zZ", title, false, false
		}
		return "小憩中 zZ", "摸摸头唤醒 · 点击播放", false, false
	}
	if title != "" {
		return "已暂停", trackSub, false, false
	}
	return "待机中", "双击打开 Zero 终端", false, false
}

func (a *PetApp) computeInputRects(petRect, bubbleRect, cardRect, menuRect ui.Rect) []mygo.Rectangle {
	rects := make([]mygo.Rectangle, 0, 4)
	// Slightly tighter pet silhouette padding so empty corners pass clicks through
	pr := mygo.Rectangle{
		X:      int(math.Floor(float64(petRect.X + petRect.W*0.08))),
		Y:      int(math.Floor(float64(petRect.Y + petRect.H*0.02))),
		Width:  int(math.Ceil(float64(petRect.W * 0.84))),
		Height: int(math.Ceil(float64(petRect.H * 0.96))),
	}
	rects = append(rects, pr)
	if a.bubbleAlpha > 0.02 && bubbleRect.W > 8 && bubbleRect.H > 8 {
		br := mygo.Rectangle{
			X:      int(math.Floor(float64(bubbleRect.X))),
			Y:      int(math.Floor(float64(bubbleRect.Y))),
			Width:  int(math.Ceil(float64(bubbleRect.W))),
			Height: int(math.Ceil(float64(bubbleRect.H))),
		}
		rects = append(rects, br)
	}
	if a.cardAlpha > 0.02 && cardRect.W > 8 && cardRect.H > 8 {
		// Bridge the tiny 6px gap between Zero's bottom and the visible card so pointer transit never flickers
		topY := min(cardRect.Y, petRect.Y+petRect.H-2)
		cr := mygo.Rectangle{
			X:      int(math.Floor(float64(cardRect.X))),
			Y:      int(math.Floor(float64(topY))),
			Width:  int(math.Ceil(float64(cardRect.W))),
			Height: int(math.Ceil(float64(cardRect.Y + cardRect.H - topY))),
		}
		rects = append(rects, cr)
	}
	if a.menuOpen && menuRect.W > 8 && menuRect.H > 8 {
		mr := mygo.Rectangle{
			X:      int(math.Floor(float64(menuRect.X))),
			Y:      int(math.Floor(float64(menuRect.Y))),
			Width:  int(math.Ceil(float64(menuRect.W))),
			Height: int(math.Ceil(float64(menuRect.H))),
		}
		rects = append(rects, mr)
	}
	return rects
}

func (a *PetApp) syncInputRegion(petRect, bubbleRect, cardRect, menuRect ui.Rect) {
	if a.win == nil || a.win.IsDestroyed() {
		return
	}
	rects := a.computeInputRects(petRect, bubbleRect, cardRect, menuRect)
	key := fmt.Sprintf("%+v", rects)
	if key == a.lastInputKey {
		return
	}
	a.lastInputKey = key
	a.win.SetInputRegion(rects)
}

func pointerWindowPos(ev ui.PointerEvent) (float32, float32) {
	if ev.Window.X != 0 || ev.Window.Y != 0 {
		return ev.Window.X, ev.Window.Y
	}
	return ev.X, ev.Y
}

func pointerEventTime(ev ui.PointerEvent) time.Time {
	if ev.Time > 0 {
		return time.Unix(0, int64(ev.Time*float64(time.Millisecond)))
	}
	return time.Now()
}

func (a *PetApp) handleHeadInput(ev ui.PointerEvent) bool {
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			return false
		}
		if ev.Clicks >= 2 {
			a.headTrack.active = false
			a.animator.EndHeadPress()
			a.launchTUI()
			return true
		}
		a.headTrack = headPressTrack{active: true, lastX: ev.X}
		a.animator.StartHeadPress()
		a.rootEl.Repaint()
		return true
	case ui.PointerMove:
		if !a.headTrack.active {
			return false
		}
		dx := ev.X - a.headTrack.lastX
		a.headTrack.lastX = ev.X
		a.headTrack.dist += float32(math.Abs(float64(dx)))
		if a.headTrack.dist > 5 {
			a.animator.MoveHeadPat(float64(dx))
		}
		a.rootEl.Repaint()
		return true
	case ui.PointerRelease, ui.PointerCancel:
		if ev.Button != 0 || !a.headTrack.active {
			return false
		}
		a.headTrack.active = false
		a.animator.EndHeadPress()
		a.rootEl.Repaint()
		return true
	default:
		return false
	}
}

func (a *PetApp) handleBubbleInput(ev ui.PointerEvent) bool {
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			return false
		}
		a.bubbleTrack = bodyPressTrack{active: true, x: ev.X, y: ev.Y, at: pointerEventTime(ev)}
		return true
	case ui.PointerCancel:
		if !a.bubbleTrack.active {
			return false
		}
		a.bubbleTrack.active = false
		return true
	case ui.PointerRelease:
		if ev.Button != 0 || !a.bubbleTrack.active {
			return false
		}
		a.bubbleTrack.active = false
		if math.Hypot(float64(ev.X-a.bubbleTrack.x), float64(ev.Y-a.bubbleTrack.y)) < 10 {
			a.togglePlayPause()
		}
		return true
	default:
		return false
	}
}

func (a *PetApp) handleCardInput(ev ui.PointerEvent, cardRect ui.Rect) bool {
	wx := cardRect.X + ev.X
	wy := cardRect.Y + ev.Y
	now := time.Now()
	if c := ui.Current(); c != nil {
		now = c.Now()
	}

	switch ev.Kind {
	case ui.PointerMove:
		a.cardHoverHit = a.playerCard.HitTest(wx, wy)
		a.cardHoverX = wx
		a.extendCardHover(now, cardHoverGrace)
		a.updateCardCursor()
		a.rootEl.Repaint()
		return true
	case ui.PointerPress:
		if ev.Button != 0 {
			return false
		}
		hit := a.playerCard.HitTest(wx, wy)
		a.cardPressActive = true
		a.cardPressedHit = hit
		a.cardHoverHit = hit
		a.cardHoverX = wx
		a.extendCardHover(now, cardClickExtend)
		a.updateCardCursor()
		a.rootEl.Repaint()
		return true
	case ui.PointerCancel:
		if !a.cardPressActive {
			return false
		}
		a.cardPressActive = false
		a.cardPressedHit = PlayerCardNone
		a.rootEl.Repaint()
		return true
	case ui.PointerRelease:
		if ev.Button != 0 {
			return false
		}
		pressed := a.cardPressedHit
		wasActive := a.cardPressActive
		a.cardPressActive = false
		a.cardPressedHit = PlayerCardNone
		if !wasActive {
			return false
		}
		a.extendCardHover(now, cardClickExtend)
		if pressed == PlayerCardProgress {
			a.seekToFraction(a.playerCard.SeekFraction(wx))
		} else if pressed != PlayerCardNone && a.playerCard.HitTest(wx, wy) == pressed {
			switch pressed {
			case PlayerCardMode:
				a.cyclePlayMode()
			case PlayerCardPrev:
				a.prevTrack()
			case PlayerCardPlay:
				a.mu.Lock()
				online := a.core.online
				a.mu.Unlock()
				if !online {
					a.startCore()
				} else {
					a.togglePlayPause()
				}
			case PlayerCardNext:
				a.nextTrack()
			case PlayerCardReplay:
				a.replayFromStart()
			}
		}
		a.rootEl.Repaint()
		return true
	default:
		return false
	}
}

func (a *PetApp) observePointer(ev ui.PointerEvent, petRect, bodyRect, menuCardRect ui.Rect) {
	wx, wy := pointerWindowPos(ev)
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button == 1 {
			a.bodyTrack.active = false
			if a.menuOpen && pointInRect(wx, wy, menuCardRect) {
				// Handled by menu card's OnPointer.
				return
			}
			a.rightPressActive = true
			return
		}
		if ev.Button == 0 && a.menuOpen {
			if pointInRect(wx, wy, menuCardRect) {
				return
			}
			a.hideMenuPopup(false)
			a.bodyTrack.active = false
			return
		}
		if ev.Button == 0 && ev.Clicks == 1 && pointInRect(wx, wy, bodyRect) {
			a.bodyTrack = bodyPressTrack{active: true, x: wx, y: wy, at: pointerEventTime(ev)}
		} else {
			a.bodyTrack.active = false
		}
	case ui.PointerCancel:
		if ev.Button == 1 {
			a.rightPressActive = false
		}
		if ev.Button == 0 {
			a.bodyTrack.active = false
		}
	case ui.PointerRelease:
		if ev.Button == 1 {
			wasRight := a.rightPressActive
			a.rightPressActive = false
			if wasRight {
				a.scheduleOpenOrToggleMenuAt(wx, wy)
			}
			return
		}
		if ev.Button == 0 && a.bodyTrack.active {
			tr := a.bodyTrack
			a.bodyTrack.active = false
			move := math.Hypot(float64(wx-tr.x), float64(wy-tr.y))
			dt := pointerEventTime(ev).Sub(tr.at)
			if ev.Clicks <= 1 && move < 8 && dt < 400*time.Millisecond && pointInRect(wx, wy, petRect) {
				a.animator.TriggerPoke()
				a.rootEl.Repaint()
			}
		}
	}
}

func pointInRect(x, y float32, r ui.Rect) bool {
	return x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H
}

func (a *PetApp) handleScroll(dy float32) {
	if dy == 0 {
		return
	}
	step := 0.05
	if dy > 0 {
		step = -0.05
	}
	a.adjustVolume(step)
}

func (a *PetApp) enqueueAdjust(fn func(*pendingAdjust)) {
	if a.stopCtx.Err() != nil {
		return
	}
	a.adjMu.Lock()
	fn(&a.adjPend)
	a.adjMu.Unlock()

	a.adjOnce.Do(func() {
		go a.adjustRPCWorker()
	})
	select {
	case a.adjNotify <- struct{}{}:
	default:
	}
}

func (a *PetApp) adjustRPCWorker() {
	for {
		select {
		case <-a.stopCtx.Done():
			return
		case <-a.adjNotify:
		}
		for {
			if a.stopCtx.Err() != nil {
				return
			}
			a.adjMu.Lock()
			batch := a.adjPend
			a.adjPend = pendingAdjust{}
			a.adjMu.Unlock()

			if !batch.hasVolume && !batch.hasCompDB && !batch.hasSongCompDB && !batch.hasSeek {
				break
			}
			if a.client == nil {
				continue
			}

			if batch.hasVolume {
				ctx, cancel := context.WithTimeout(a.stopCtx, 2*time.Second)
				_ = a.client.SetVolume(ctx, batch.volume)
				cancel()
			}
			needSettingsSync := false
			if batch.hasCompDB {
				ctx, cancel := context.WithTimeout(a.stopCtx, 2*time.Second)
				if err := a.client.SetSetting(ctx, "comp_db", batch.compDB); err == nil {
					needSettingsSync = true
				}
				cancel()
			}
			if batch.hasSongCompDB {
				ctx, cancel := context.WithTimeout(a.stopCtx, 2*time.Second)
				if err := a.client.SetSetting(ctx, "song_comp_db", batch.songCompDB); err == nil {
					needSettingsSync = true
				}
				cancel()
			}
			if needSettingsSync {
				a.adjMu.Lock()
				moreComp := a.adjPend.hasCompDB || a.adjPend.hasSongCompDB
				a.adjMu.Unlock()
				if !moreComp {
					ctx, cancel := context.WithTimeout(a.stopCtx, 2*time.Second)
					if st, err := a.client.Settings(ctx); err == nil {
						a.adjMu.Lock()
						stillPending := a.adjPend.hasCompDB || a.adjPend.hasSongCompDB
						a.adjMu.Unlock()
						if !stillPending {
							a.mu.Lock()
							if a.core.online {
								a.core.compDB = st.CompDB
								a.core.songCompDB = st.SongCompDB
								a.core.hasSettings = true
							}
							a.mu.Unlock()
						}
					}
					cancel()
				}
			}
			if batch.hasSeek {
				ctx, cancel := context.WithTimeout(a.stopCtx, 2*time.Second)
				_ = a.client.Seek(ctx, batch.seekMS)
				cancel()
				a.adjMu.Lock()
				moreSeek := a.adjPend.hasSeek
				a.adjMu.Unlock()
				if !moreSeek {
					a.pollOnce()
				}
			}
		}
	}
}

func (a *PetApp) adjustVolume(delta float64) {
	a.mu.Lock()
	online := a.core.online
	curVol := a.core.player.Volume
	if !online {
		a.mu.Unlock()
		a.showToast("Zero 核心未运行", "无法调节音量", 2400*time.Millisecond)
		return
	}
	nextVol := puppet.Clamp(math.Round((curVol+delta)*20.0)/20.0, 0, 1)
	a.core.player.Volume = nextVol
	a.mu.Unlock()

	pct := int(math.Round(nextVol * 100))
	a.showToast(fmt.Sprintf("音量 %d%%", pct), "", 1600*time.Millisecond)
	a.enqueueAdjust(func(p *pendingAdjust) {
		p.hasVolume = true
		p.volume = nextVol
	})
}

func (a *PetApp) toggleMute() {
	a.mu.Lock()
	online := a.core.online
	curVol := a.core.player.Volume
	wasMuted := a.core.player.Muted
	if !online {
		a.mu.Unlock()
		a.showToast("Zero 核心未运行", "无法切换静音", 2400*time.Millisecond)
		return
	}
	nextMuted := !wasMuted
	a.core.player.Muted = nextMuted
	a.mu.Unlock()

	label := "已静音"
	if !nextMuted {
		pct := int(math.Round(curVol * 100))
		label = fmt.Sprintf("取消静音 · 音量 %d%%", pct)
	}
	a.showToast(label, "", 1600*time.Millisecond)
	a.refreshUIAndTray()
	if a.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.stopCtx, 2*time.Second)
		defer cancel()
		_ = a.client.SetSetting(ctx, "muted", nextMuted)
		a.pollOnce()
	}()
}

func (a *PetApp) handleKeyDown(ev ui.KeyEvent) bool {
	if a.keymap == nil {
		return false
	}
	a.keymap.ReloadIfChanged()
	act, ok := a.keymap.Match(ev)
	if !ok {
		return false
	}
	if ev.Repeat && !act.allowRepeat() {
		return true
	}
	return a.dispatchPetAction(act)
}

func (a *PetApp) dispatchPetAction(act PetAction) bool {
	switch act {
	case ActionPlayPause:
		a.mu.Lock()
		online := a.core.online
		a.mu.Unlock()
		if !online {
			a.startCore()
		} else {
			a.togglePlayPause()
		}
	case ActionNext:
		a.nextTrack()
	case ActionPrevious:
		a.prevTrack()
	case ActionRestart:
		a.replayFromStart()
	case ActionSeekBack1:
		a.seekByDelta(-1000, "快退 1s")
	case ActionSeekBack5:
		a.seekByDelta(-5000, "快退 5s")
	case ActionSeekFwd5:
		a.seekByDelta(5000, "快进 5s")
	case ActionSeekFwd10:
		a.seekByDelta(10000, "快进 10s")
	case ActionVolumeDown:
		a.adjustVolume(-0.05)
	case ActionVolumeUp:
		a.adjustVolume(0.05)
	case ActionCompDown:
		a.adjustCompDB(-1)
	case ActionCompUp:
		a.adjustCompDB(1)
	case ActionSongCompDown:
		a.adjustSongCompDB(-1)
	case ActionSongCompUp:
		a.adjustSongCompDB(1)
	case ActionMode:
		a.cyclePlayMode()
	case ActionMute:
		a.toggleMute()
	case ActionLikeTrack:
		a.toggleLikeTrack()
	case ActionFMTrash:
		a.trashFMTrack()
	default:
		return false
	}
	return true
}

func formatMMSS(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	sec := ms / 1000
	return fmt.Sprintf("%02d:%02d", sec/60, sec%60)
}

func formatCompDB(db float64) string {
	rounded := math.Round(db*10) / 10
	if math.Abs(rounded) < 0.05 {
		return "0 dB"
	}
	if math.Abs(rounded-math.Round(rounded)) < 0.05 {
		return fmt.Sprintf("%+.0f dB", rounded)
	}
	return fmt.Sprintf("%+.1f dB", rounded)
}

func (a *PetApp) seekByDelta(deltaMS int64, label string) {
	now := time.Now()
	a.mu.Lock()
	snap := a.core
	if !snap.online {
		a.mu.Unlock()
		a.showToast("Zero 核心未运行", "无法调整进度", 2400*time.Millisecond)
		return
	}
	hasTrack := snap.player.Current != nil || snap.player.DurationMS > 0
	if !hasTrack {
		a.mu.Unlock()
		a.showToast("暂无播放曲目", "", 1600*time.Millisecond)
		return
	}
	curMS := interpolatedPositionMS(snap, now)
	targetMS := curMS + deltaMS
	if targetMS < 0 {
		targetMS = 0
	}
	if snap.player.DurationMS > 0 && targetMS > snap.player.DurationMS {
		targetMS = snap.player.DurationMS
	}
	a.core.player.PositionMS = targetMS
	a.core.polledAt = now
	durMS := snap.player.DurationMS
	a.mu.Unlock()

	sub := formatMMSS(targetMS)
	if durMS > 0 {
		sub = fmt.Sprintf("%s / %s", formatMMSS(targetMS), formatMMSS(durMS))
	}
	a.showToast(label, sub, 1600*time.Millisecond)
	a.repaint()
	a.enqueueAdjust(func(p *pendingAdjust) {
		p.hasSeek = true
		p.seekMS = targetMS
	})
}

func (a *PetApp) adjustCompDB(delta float64) {
	a.mu.Lock()
	online := a.core.online
	cur := a.core.compDB
	if !online {
		a.mu.Unlock()
		a.showToast("Zero 核心未运行", "无法调整音量补偿", 2400*time.Millisecond)
		return
	}
	next := puppet.Clamp(math.Round(cur+delta), -20, 12)
	a.core.compDB = next
	a.core.hasSettings = true
	a.mu.Unlock()

	a.showToast("全局音量补偿 "+formatCompDB(next), "", 1600*time.Millisecond)
	a.enqueueAdjust(func(p *pendingAdjust) {
		p.hasCompDB = true
		p.compDB = next
	})
}

func (a *PetApp) adjustSongCompDB(delta float64) {
	a.mu.Lock()
	online := a.core.online
	hasTrack := a.core.player.Current != nil
	cur := a.core.songCompDB
	if !online {
		a.mu.Unlock()
		a.showToast("Zero 核心未运行", "无法调整单曲补偿", 2400*time.Millisecond)
		return
	}
	if !hasTrack {
		a.mu.Unlock()
		a.showToast("暂无播放曲目", "", 1600*time.Millisecond)
		return
	}
	next := puppet.Clamp(math.Round(cur+delta), -12, 12)
	a.core.songCompDB = next
	a.core.hasSettings = true
	a.mu.Unlock()

	a.showToast("单曲音量补偿 "+formatCompDB(next), "", 1600*time.Millisecond)
	a.enqueueAdjust(func(p *pendingAdjust) {
		p.hasSongCompDB = true
		p.songCompDB = next
	})
}

func (a *PetApp) toggleLikeTrack() {
	a.mu.Lock()
	online := a.core.online
	hasTrack := a.core.player.Current != nil
	a.mu.Unlock()
	if !online {
		a.showToast("Zero 核心未运行", "", 2000*time.Millisecond)
		return
	}
	if !hasTrack {
		a.showToast("暂无播放曲目", "", 1600*time.Millisecond)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.stopCtx, 4*time.Second)
		defer cancel()
		st, err := a.client.LikeStatus(ctx)
		if err != nil {
			a.showToast("无法获取红心状态", err.Error(), 2200*time.Millisecond)
			return
		}
		if !st.Supported {
			a.showToast("当前曲目不支持红心", "", 1800*time.Millisecond)
			return
		}
		target := !st.Liked
		if err := a.client.SetLike(ctx, target); err != nil {
			a.showToast("红心操作失败", err.Error(), 2200*time.Millisecond)
			return
		}
		if target {
			a.showToast("已红心喜欢", "", 1600*time.Millisecond)
		} else {
			a.showToast("已取消红心", "", 1600*time.Millisecond)
		}
	}()
}

func (a *PetApp) trashFMTrack() {
	a.mu.Lock()
	online := a.core.online
	a.mu.Unlock()
	if !online {
		a.showToast("Zero 核心未运行", "", 2000*time.Millisecond)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.stopCtx, 4*time.Second)
		defer cancel()
		if err := a.client.FMTrash(ctx); err != nil {
			a.showToast("漫游跳过不可用", err.Error(), 2200*time.Millisecond)
			return
		}
		a.showToast("已不喜欢并跳过", "", 1600*time.Millisecond)
		a.pollOnce()
	}()
}

func (a *PetApp) togglePlayPause() {
	a.mu.Lock()
	online := a.core.online
	a.mu.Unlock()
	if !online {
		a.showToast("Zero 核心未运行", "点击播放或右键启动核心", 2400*time.Millisecond)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.stopCtx, 2*time.Second)
		defer cancel()
		_ = a.client.Toggle(ctx)
		a.pollOnce()
	}()
}

func (a *PetApp) nextTrack() {
	a.mu.Lock()
	online := a.core.online
	a.mu.Unlock()
	if !online {
		a.showToast("Zero 核心未运行", "点击播放按钮启动核心", 2400*time.Millisecond)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.stopCtx, 2*time.Second)
		defer cancel()
		_ = a.client.Next(ctx)
		a.pollOnce()
	}()
}

func (a *PetApp) prevTrack() {
	a.mu.Lock()
	online := a.core.online
	a.mu.Unlock()
	if !online {
		a.showToast("Zero 核心未运行", "点击播放按钮启动核心", 2400*time.Millisecond)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.stopCtx, 2*time.Second)
		defer cancel()
		_ = a.client.Prev(ctx)
		a.pollOnce()
	}()
}

func (a *PetApp) setPlayMode(mode string) {
	a.mu.Lock()
	online := a.core.online
	if online {
		a.core.player.Mode = mode
	}
	a.mu.Unlock()
	if !online {
		a.showToast("Zero 核心未运行", "点击播放按钮启动核心", 2400*time.Millisecond)
		return
	}
	a.showToast(playModeLabel(mode), "", 1800*time.Millisecond)
	go func() {
		ctx, cancel := context.WithTimeout(a.stopCtx, 2*time.Second)
		defer cancel()
		_ = a.client.SetMode(ctx, mode)
		a.pollOnce()
	}()
}

func (a *PetApp) cyclePlayMode() {
	a.mu.Lock()
	online := a.core.online
	curMode := a.core.player.Mode
	a.mu.Unlock()
	if !online {
		a.showToast("Zero 核心未运行", "点击播放按钮启动核心", 2400*time.Millisecond)
		return
	}
	nextMode, _ := nextPlayMode(curMode)
	a.setPlayMode(nextMode)
}

func (a *PetApp) replayFromStart() {
	a.mu.Lock()
	online := a.core.online
	hasTrack := a.core.player.Current != nil || a.core.player.DurationMS > 0
	if online && hasTrack {
		a.core.player.PositionMS = 0
		a.core.polledAt = time.Now()
		a.mu.Unlock()
		a.showToast("从头播放", "", 1600*time.Millisecond)
		a.repaint()
		a.enqueueAdjust(func(p *pendingAdjust) {
			p.hasSeek = true
			p.seekMS = 0
		})
		return
	}
	a.mu.Unlock()
	if !online {
		a.showToast("Zero 核心未运行", "点击播放按钮启动核心", 2400*time.Millisecond)
		return
	}
	a.showToast("暂无可重播曲目", "", 1600*time.Millisecond)
}

func (a *PetApp) seekToFraction(frac float32) {
	a.mu.Lock()
	online := a.core.online
	durMS := a.core.player.DurationMS
	if online && durMS > 0 {
		targetMS := int64(math.Round(puppet.Clamp(float64(frac), 0, 1) * float64(durMS)))
		a.core.player.PositionMS = targetMS
		a.core.polledAt = time.Now()
		a.mu.Unlock()
		a.repaint()
		a.enqueueAdjust(func(p *pendingAdjust) {
			p.hasSeek = true
			p.seekMS = targetMS
		})
		return
	}
	a.mu.Unlock()
	if !online {
		a.showToast("Zero 核心未运行", "点击播放按钮启动核心", 2400*time.Millisecond)
	}
}

func (a *PetApp) startCore() {
	a.showToast("正在启动 Zero 核心…", "", 2400*time.Millisecond)
	go func() {
		if err := coreclient.StartDaemon(); err != nil {
			a.showToast("启动核心失败", err.Error(), 2400*time.Millisecond)
			return
		}
		time.Sleep(500 * time.Millisecond)
		a.pollOnce()
	}()
}

func (a *PetApp) restartCore() {
	a.showToast("正在重启 Zero 核心…", "", 2400*time.Millisecond)
	go func() {
		ctx, cancel := context.WithTimeout(a.stopCtx, 6*time.Second)
		defer cancel()
		if err := a.client.RestartDaemon(ctx); err != nil {
			a.showToast("重启核心失败", err.Error(), 2400*time.Millisecond)
			return
		}
		time.Sleep(500 * time.Millisecond)
		a.pollOnce()
	}()
}

func (a *PetApp) stopCore() {
	a.showToast("正在停止 Zero 核心…", "", 2400*time.Millisecond)
	go func() {
		ctx, cancel := context.WithTimeout(a.stopCtx, 5*time.Second)
		defer cancel()
		_ = a.client.StopDaemon(ctx)
		a.pollOnce()
	}()
}

func (a *PetApp) launchTUI() {
	if a.onLaunchTUI != nil {
		a.onLaunchTUI()
		return
	}
	if err := coreclient.OpenTUI(); err != nil {
		a.showToast("无法打开终端", err.Error(), 2400*time.Millisecond)
	}
}

func vibeLabel(v puppet.VibeMode) string {
	switch v {
	case puppet.VibeAuto:
		return "自动音频感知"
	case puppet.VibeSoft:
		return "轻柔抒情"
	case puppet.VibePop:
		return "常规流行"
	case puppet.VibeRock:
		return "密集鼓点 Q弹"
	default:
		return string(v)
	}
}

func (a *PetApp) setVibe(v puppet.VibeMode) {
	a.mu.Lock()
	a.cfg.VibeMode = v
	cfg := a.cfg
	wantAudio := v == puppet.VibeAuto && a.core.online && a.core.player.State == "playing"
	a.mu.Unlock()

	a.animator.SetVibe(v)
	_ = SaveConfig(a.cfgPath, cfg)
	if a.audioMon != nil {
		a.audioMon.SetActive(wantAudio)
	}
	a.showToast("律动风格", vibeLabel(v), 1800*time.Millisecond)
	a.refreshUIAndTray()
}

func (a *PetApp) setSize(sz int) {
	a.mu.Lock()
	if a.cfg.Size == sz {
		a.mu.Unlock()
		return
	}
	oldSize := a.cfg.Size
	a.cfg.Size = sz
	a.cfg.Normalize()
	cfg := a.cfg
	a.mu.Unlock()

	if a.displayPetSize <= 1 {
		a.displayPetSize = float64(oldSize)
	}
	a.lastInputKey = ""
	a.repaint()
	_ = SaveConfig(a.cfgPath, cfg)
	a.refreshUIAndTray()
}

func (a *PetApp) setPersistentBubble(on bool) {
	a.mu.Lock()
	a.cfg.PersistentBubble = on
	cfg := a.cfg
	a.mu.Unlock()

	_ = SaveConfig(a.cfgPath, cfg)
	a.refreshUIAndTray()
}

func (a *PetApp) setAlwaysOnTop(on bool) {
	a.mu.Lock()
	a.cfg.AlwaysOnTop = on
	cfg := a.cfg
	a.mu.Unlock()

	_ = SaveConfig(a.cfgPath, cfg)
	if a.win != nil && !a.win.IsDestroyed() {
		a.win.SetAlwaysOnTop(on)
	}
	a.refreshUIAndTray()
}

func (a *PetApp) statusHeaders() (trackHeader, coreHeader string, online, playing, muted bool, mode string) {
	a.mu.Lock()
	snap := a.core
	a.mu.Unlock()

	online = snap.online
	playing = online && snap.player.State == "playing"
	muted = online && (snap.player.Muted || snap.player.Volume <= 0.005)
	mode = snap.player.Mode

	if !online {
		return "未播放曲目", "Zero 核心：未运行", false, false, false, ""
	}
	coreHeader = fmt.Sprintf("Zero 核心：运行中 (PID %d)", snap.info.PID)
	if snap.player.Current != nil {
		t := snap.player.Current.DisplayTitle()
		if snap.player.Current.Artist != "" {
			trackHeader = fmt.Sprintf("♪ %s — %s", t, snap.player.Current.Artist)
		} else {
			trackHeader = "♪ " + t
		}
	} else {
		trackHeader = "♪ 暂无曲目"
	}
	return trackHeader, coreHeader, online, playing, muted, mode
}

func (a *PetApp) menuState() MenuPopupState {
	a.mu.Lock()
	snap := a.core
	cfg := a.cfg
	a.mu.Unlock()

	online := snap.online
	playing := online && snap.player.State == "playing"
	muted := online && (snap.player.Muted || snap.player.Volume <= 0.005)
	trackTitle := ""
	if snap.player.Current != nil {
		trackTitle = snap.player.Current.DisplayTitle()
	}

	return MenuPopupState{
		Page:                 a.menuPage,
		Online:               online,
		CorePID:              snap.info.PID,
		Playing:              playing,
		TrackTitle:           trackTitle,
		PlayMode:             snap.player.Mode,
		VibeMode:             cfg.VibeMode,
		PetSize:              cfg.Size,
		PersistentBubble:     cfg.PersistentBubble,
		AlwaysOnTop:          cfg.AlwaysOnTop,
		Muted:                muted,
		DesktopNotifications: snap.desktopNotifications,
		NotifySound:          snap.notifySound,
		NotifyPetBubble:      snap.notifyPetBubble,
		NotifyMusicCard:      snap.notifyMusicCard,
		MusicCardCorner:      cfg.MusicCardCorner,
		MusicCardScreen:      cfg.MusicCardScreen,
		MusicCardHover:       cfg.MusicCardHover,
		MusicCardClick:       cfg.MusicCardClick,
		MusicCardDoubleClick: cfg.MusicCardDoubleClick,
		HoverHit:             a.menuHoverHit,
		PressedHit:           a.menuPressedHit,
	}
}

func (a *PetApp) invalidateMenu() {
	a.repaint()
}

func (a *PetApp) scheduleOpenOrToggleMenuAt(localX, localY float32) {
	if a.onOpenMenu != nil {
		a.onOpenMenu(localX, localY)
		return
	}
	a.openOrToggleMenuAt(localX, localY)
}

func chooseMenuSideLeft(winX, winY int, displays []mygo.Display, primary mygo.Display) bool {
	petCenterX := winX + petCanvasW/2
	petCenterY := winY + petCanvasH/2

	workOf := func(d mygo.Display) mygo.Rectangle {
		if d.WorkArea.Width > 0 && d.WorkArea.Height > 0 {
			return d.WorkArea
		}
		return d.Bounds
	}

	work := workOf(primary)
	if len(displays) > 0 {
		best := displays[0]
		bestDist := math.Inf(1)
		for _, d := range displays {
			b := d.Bounds
			if b.Width <= 0 || b.Height <= 0 {
				b = d.WorkArea
			}
			dx := math.Max(math.Max(float64(b.X-petCenterX), 0), float64(petCenterX-(b.X+b.Width)))
			dy := math.Max(math.Max(float64(b.Y-petCenterY), 0), float64(petCenterY-(b.Y+b.Height)))
			dist := dx*dx + dy*dy
			if dist < bestDist {
				bestDist = dist
				best = d
			}
		}
		work = workOf(best)
	}
	if work.Width <= 0 {
		return true
	}
	// Left wing card sits at winX + 30. Prefer left whenever it fits inside the monitor's work area.
	return winX+30 >= work.X
}

func (a *PetApp) openOrToggleMenuAt(_, _ float32) {
	if a.menuOpen {
		a.hideMenuPopup(false)
		return
	}
	if a.win != nil && !a.win.IsDestroyed() {
		wx, wy := a.win.Position()
		a.menuOnLeft = chooseMenuSideLeft(wx, wy, mygo.Screen.Displays(), mygo.Screen.PrimaryDisplay())
	} else {
		a.menuOnLeft = true
	}
	a.menuPage = MenuPageMain
	a.menuHoverHit = MenuHitNone
	a.menuPressedHit = MenuHitNone
	a.menuPressActive = false
	a.menuOpen = true
	// Seed initial alpha & reset frame clock so opening from 12 FPS idle starts smoothly
	// on frame 0 instead of waiting one 83ms tick and jumping.
	if a.menuAlpha < 0.12 {
		a.menuAlpha = 0.12
	}
	a.lastFrameTime = time.Now()
	a.lastInputKey = ""
	if a.menuOpenSig != nil {
		a.menuOpenSig.Set(true)
		a.menuRectSig.Set(a.menuCardCanvasRect())
		a.updateMenuCursor()
	}
	if a.win != nil && !a.win.IsDestroyed() {
		a.win.Focus()
		a.rootEl.Repaint()
	}
}

func (a *PetApp) hideMenuPopup(_ bool) {
	if !a.menuOpen {
		return
	}
	a.menuOpen = false
	a.menuPage = MenuPageMain
	a.menuHoverHit = MenuHitNone
	a.menuPressedHit = MenuHitNone
	a.menuPressActive = false
	a.lastFrameTime = time.Now()
	a.lastInputKey = ""
	if a.menuOpenSig != nil {
		a.menuOpenSig.Set(false)
		a.updateMenuCursor()
	}
	a.repaint()
}

func (a *PetApp) handleMenuInput(ev ui.PointerEvent, cardRect ui.Rect) bool {
	wx := cardRect.X + ev.X
	wy := cardRect.Y + ev.Y
	switch ev.Kind {
	case ui.PointerMove:
		hit := a.menuPopup.HitTest(wx, wy)
		if hit != a.menuHoverHit {
			a.menuHoverHit = hit
			a.updateMenuCursor()
			a.rootEl.Repaint()
		}
		return true
	case ui.PointerPress:
		if ev.Button == 1 {
			a.hideMenuPopup(false)
			return true
		}
		if ev.Button != 0 {
			return false
		}
		hit := a.menuPopup.HitTest(wx, wy)
		if hit == MenuHitOutside {
			a.hideMenuPopup(false)
			return true
		}
		st := a.menuState()
		if !a.menuPopup.IsHitEnabled(hit, st) {
			return true
		}
		a.menuPressActive = true
		a.menuPressedHit = hit
		a.menuHoverHit = hit
		a.updateMenuCursor()
		a.rootEl.Repaint()
		return true
	case ui.PointerCancel:
		if !a.menuPressActive {
			return false
		}
		a.menuPressActive = false
		a.menuPressedHit = MenuHitNone
		a.rootEl.Repaint()
		return true
	case ui.PointerRelease:
		if ev.Button != 0 || !a.menuPressActive {
			return false
		}
		pressed := a.menuPressedHit
		a.menuPressActive = false
		a.menuPressedHit = MenuHitNone
		if a.menuPopup.HitTest(wx, wy) == pressed {
			a.handleMenuAction(pressed)
		}
		a.updateMenuCursor()
		a.rootEl.Repaint()
		return true
	default:
		return false
	}
}

func (a *PetApp) handleMenuAction(hit MenuPopupHit) {
	switch hit {
	case MenuHitTUI:
		a.hideMenuPopup(false)
		a.launchTUI()
	case MenuHitCoreStart:
		a.hideMenuPopup(false)
		a.startCore()
	case MenuHitCoreRestart:
		a.hideMenuPopup(false)
		a.restartCore()
	case MenuHitCoreStop:
		a.hideMenuPopup(false)
		a.stopCore()
	case MenuHitVibeAuto:
		a.setVibe(puppet.VibeAuto)
	case MenuHitVibeSoft:
		a.setVibe(puppet.VibeSoft)
	case MenuHitVibePop:
		a.setVibe(puppet.VibePop)
	case MenuHitVibeRock:
		a.setVibe(puppet.VibeRock)
	case MenuHitSizeSmall:
		a.setSize(SizeSmall)
	case MenuHitSizeMedium:
		a.setSize(SizeMedium)
	case MenuHitSizeLarge:
		a.setSize(SizeLarge)
	case MenuHitNotifyNav:
		a.menuPage = MenuPageNotify
		a.menuHoverHit = MenuHitNone
		a.menuPressedHit = MenuHitNone
	case MenuHitNotifyBack:
		a.menuPage = MenuPageMain
		a.menuHoverHit = MenuHitNone
		a.menuPressedHit = MenuHitNone
	case MenuHitNotifyPreview:
		a.previewMusicCard()
	case MenuHitNotifySys:
		a.toggleNotifyChannel("desktop_notifications")
	case MenuHitNotifySound:
		a.toggleNotifyChannel("notify_sound")
	case MenuHitNotifyBubble:
		a.toggleNotifyChannel("notify_pet_bubble")
	case MenuHitNotifyCard:
		a.toggleNotifyChannel("notify_music_card")
	case MenuHitCardCornerTL:
		a.setMusicCardCorner(MusicCardCornerTopLeft)
	case MenuHitCardCornerTR:
		a.setMusicCardCorner(MusicCardCornerTopRight)
	case MenuHitCardCornerBL:
		a.setMusicCardCorner(MusicCardCornerBottomLeft)
	case MenuHitCardCornerBR:
		a.setMusicCardCorner(MusicCardCornerBottomRight)
	case MenuHitCardScreen:
		a.cycleMusicCardScreen()
	case MenuHitCardHover:
		a.cycleMusicCardHover()
	case MenuHitCardClick:
		a.cycleMusicCardClick()
	case MenuHitCardDoubleClick:
		a.cycleMusicCardDoubleClick()
	case MenuHitToggleBubble:
		a.setPersistentBubble(!a.cfgSnapshot().PersistentBubble)
	case MenuHitToggleOnTop:
		a.setAlwaysOnTop(!a.cfgSnapshot().AlwaysOnTop)
	case MenuHitToggleMute:
		a.toggleMute()
	case MenuHitQuit:
		a.hideMenuPopup(false)
		a.Shutdown()
		mygo.App.Quit()
	}
}

func (a *PetApp) petScreenRect() mygo.Rectangle {
	if a.win != nil && !a.win.IsDestroyed() {
		wx, wy := a.win.Position()
		return mygo.Rectangle{X: wx, Y: wy, Width: petCanvasW, Height: petCanvasH}
	}
	cfg := a.cfgSnapshot()
	return mygo.Rectangle{X: cfg.X, Y: cfg.Y, Width: petCanvasW, Height: petCanvasH}
}

func (a *PetApp) connectedDisplays() []mygo.Display {
	if a.getDisplays != nil {
		return a.getDisplays()
	}
	if a.win != nil && !a.win.IsDestroyed() {
		return mygo.Screen.Displays()
	}
	return nil
}

func (a *PetApp) handleMusicCardAction(action string) {
	switch normalizeMusicCardAction(action) {
	case MusicCardActionTogglePlay:
		a.mu.Lock()
		online := a.core.online
		a.mu.Unlock()
		if !online {
			a.startCore()
		} else {
			a.togglePlayPause()
		}
	case MusicCardActionNext:
		a.nextTrack()
	case MusicCardActionPrev:
		a.prevTrack()
	case MusicCardActionOpenTUI:
		a.launchTUI()
	}
}

func (a *PetApp) toggleNotifyChannel(key string) {
	a.mu.Lock()
	if !a.core.online {
		a.mu.Unlock()
		return
	}
	var nextVal bool
	switch key {
	case "desktop_notifications":
		a.core.desktopNotifications = !a.core.desktopNotifications
		nextVal = a.core.desktopNotifications
	case "notify_sound":
		a.core.notifySound = !a.core.notifySound
		nextVal = a.core.notifySound
	case "notify_pet_bubble":
		a.core.notifyPetBubble = !a.core.notifyPetBubble
		nextVal = a.core.notifyPetBubble
	case "notify_music_card":
		a.core.notifyMusicCard = !a.core.notifyMusicCard
		nextVal = a.core.notifyMusicCard
	default:
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()

	a.invalidateMenu()
	if a.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.stopCtx, 2*time.Second)
		defer cancel()
		err := a.client.SetSettingBool(ctx, key, nextVal)
		if err != nil {
			a.mu.Lock()
			a.forceSettingsSync = true
			a.mu.Unlock()
		}
		a.pollOnce()
	}()
}

func (a *PetApp) setMusicCardCorner(corner string) {
	a.mu.Lock()
	a.cfg.MusicCardCorner = corner
	a.cfg.Normalize()
	cfg := a.cfg
	a.mu.Unlock()

	_ = SaveConfig(a.cfgPath, cfg)
	if a.musicCard != nil {
		a.musicCard.ApplyConfig(cfg)
	}
	a.previewMusicCard()
	a.invalidateMenu()
}

func (a *PetApp) cycleMusicCardScreen() {
	displays := a.connectedDisplays()
	a.mu.Lock()
	a.cfg.MusicCardScreen = NextMusicCardScreen(a.cfg.MusicCardScreen, displays)
	a.cfg.Normalize()
	cfg := a.cfg
	a.mu.Unlock()

	_ = SaveConfig(a.cfgPath, cfg)
	if a.musicCard != nil {
		a.musicCard.ApplyConfig(cfg)
	}
	a.previewMusicCard()
	a.invalidateMenu()
}

func (a *PetApp) cycleMusicCardHover() {
	a.mu.Lock()
	a.cfg.MusicCardHover = NextMusicCardHover(a.cfg.MusicCardHover)
	a.cfg.Normalize()
	cfg := a.cfg
	a.mu.Unlock()

	_ = SaveConfig(a.cfgPath, cfg)
	if a.musicCard != nil {
		a.musicCard.ApplyConfig(cfg)
	}
	a.invalidateMenu()
}

func (a *PetApp) cycleMusicCardClick() {
	a.mu.Lock()
	a.cfg.MusicCardClick = NextMusicCardAction(a.cfg.MusicCardClick)
	a.cfg.Normalize()
	cfg := a.cfg
	a.mu.Unlock()

	_ = SaveConfig(a.cfgPath, cfg)
	if a.musicCard != nil {
		a.musicCard.ApplyConfig(cfg)
	}
	a.invalidateMenu()
}

func (a *PetApp) cycleMusicCardDoubleClick() {
	a.mu.Lock()
	a.cfg.MusicCardDoubleClick = NextMusicCardAction(a.cfg.MusicCardDoubleClick)
	a.cfg.Normalize()
	cfg := a.cfg
	a.mu.Unlock()

	_ = SaveConfig(a.cfgPath, cfg)
	if a.musicCard != nil {
		a.musicCard.ApplyConfig(cfg)
	}
	a.invalidateMenu()
}

func (a *PetApp) previewMusicCard() {
	if a.musicCard == nil {
		return
	}
	a.mu.Lock()
	snap := a.core
	a.mu.Unlock()

	track := MusicCardTrack{
		SongID: "preview",
		Title:  "夜空中最亮的星",
		Artist: "Zero Beat",
		Album:  "音乐卡片预览",
		Badge:  "预览",
	}
	if snap.online && snap.player.Current != nil {
		if t := snap.player.Current.DisplayTitle(); t != "" {
			track.SongID = strings.TrimSpace(snap.player.Current.ID)
			track.Title = t
			track.Artist = strings.TrimSpace(snap.player.Current.Artist)
			track.Album = strings.TrimSpace(snap.player.Current.Album)
			track.CoverPath = strings.TrimSpace(snap.player.Current.CoverPath)
			if snap.player.Mode != "" {
				track.Badge = playModeLabel(snap.player.Mode)
			} else {
				track.Badge = "预览"
			}
		}
	}
	a.musicCard.ShowTrack(track)
}

// buildTrayMenu builds the native StatusNotifierItem system tray menu.
func (a *PetApp) buildTrayMenu() *mygo.Menu {
	trackHeader, coreHeader, online, playing, muted, mode := a.statusHeaders()
	cfg := a.cfgSnapshot()

	playLabel := "播放"
	if playing {
		playLabel = "暂停"
	}

	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: trackHeader, Disabled: true},
		{Label: coreHeader, Disabled: true},
		mygo.Separator(),
		{Label: playLabel, Disabled: !online, Click: func(*mygo.MenuItem, *mygo.Window) { a.togglePlayPause() }},
		{Label: "上一首", Disabled: !online, Click: func(*mygo.MenuItem, *mygo.Window) { a.prevTrack() }},
		{Label: "下一首", Disabled: !online, Click: func(*mygo.MenuItem, *mygo.Window) { a.nextTrack() }},
		{
			Label: "播放模式",
			Submenu: []*mygo.MenuItem{
				{Label: "顺序播放", Type: mygo.MenuItemRadio, Checked: mode == "ordered", Disabled: !online, Click: func(*mygo.MenuItem, *mygo.Window) { a.setPlayMode("ordered") }},
				{Label: "列表循环", Type: mygo.MenuItemRadio, Checked: mode == "list_loop", Disabled: !online, Click: func(*mygo.MenuItem, *mygo.Window) { a.setPlayMode("list_loop") }},
				{Label: "单曲循环", Type: mygo.MenuItemRadio, Checked: mode == "loop_one", Disabled: !online, Click: func(*mygo.MenuItem, *mygo.Window) { a.setPlayMode("loop_one") }},
				{Label: "随机播放", Type: mygo.MenuItemRadio, Checked: mode == "shuffle", Disabled: !online, Click: func(*mygo.MenuItem, *mygo.Window) { a.setPlayMode("shuffle") }},
			},
		},
		{Label: "静音", Type: mygo.MenuItemCheckbox, Checked: muted, Disabled: !online, Click: func(*mygo.MenuItem, *mygo.Window) { a.toggleMute() }},
		mygo.Separator(),
		{Label: "打开 Zero 终端 (Kitty)", Click: func(*mygo.MenuItem, *mygo.Window) { a.launchTUI() }},
		{
			Label: "核心管理",
			Submenu: []*mygo.MenuItem{
				{Label: "启动核心", Disabled: online, Click: func(*mygo.MenuItem, *mygo.Window) { a.startCore() }},
				{Label: "重启核心", Disabled: !online, Click: func(*mygo.MenuItem, *mygo.Window) { a.restartCore() }},
				{Label: "停止核心", Disabled: !online, Click: func(*mygo.MenuItem, *mygo.Window) { a.stopCore() }},
			},
		},
		mygo.Separator(),
		{Label: "常驻歌词气泡", Type: mygo.MenuItemCheckbox, Checked: cfg.PersistentBubble, Click: func(*mygo.MenuItem, *mygo.Window) { a.setPersistentBubble(!a.cfgSnapshot().PersistentBubble) }},
		{
			Label: "律动风格",
			Submenu: []*mygo.MenuItem{
				{Label: "自动音频感知", Type: mygo.MenuItemRadio, Checked: cfg.VibeMode == puppet.VibeAuto, Click: func(*mygo.MenuItem, *mygo.Window) { a.setVibe(puppet.VibeAuto) }},
				{Label: "轻柔抒情", Type: mygo.MenuItemRadio, Checked: cfg.VibeMode == puppet.VibeSoft, Click: func(*mygo.MenuItem, *mygo.Window) { a.setVibe(puppet.VibeSoft) }},
				{Label: "常规流行", Type: mygo.MenuItemRadio, Checked: cfg.VibeMode == puppet.VibePop, Click: func(*mygo.MenuItem, *mygo.Window) { a.setVibe(puppet.VibePop) }},
				{Label: "密集鼓点 Q弹", Type: mygo.MenuItemRadio, Checked: cfg.VibeMode == puppet.VibeRock, Click: func(*mygo.MenuItem, *mygo.Window) { a.setVibe(puppet.VibeRock) }},
			},
		},
		{
			Label: "桌宠尺寸",
			Submenu: []*mygo.MenuItem{
				{Label: "小 (120)", Type: mygo.MenuItemRadio, Checked: cfg.Size == SizeSmall, Click: func(*mygo.MenuItem, *mygo.Window) { a.setSize(SizeSmall) }},
				{Label: "中 (168)", Type: mygo.MenuItemRadio, Checked: cfg.Size == SizeMedium, Click: func(*mygo.MenuItem, *mygo.Window) { a.setSize(SizeMedium) }},
				{Label: "大 (224)", Type: mygo.MenuItemRadio, Checked: cfg.Size == SizeLarge, Click: func(*mygo.MenuItem, *mygo.Window) { a.setSize(SizeLarge) }},
			},
		},
		{Label: "窗口置顶", Type: mygo.MenuItemCheckbox, Checked: cfg.AlwaysOnTop, Click: func(*mygo.MenuItem, *mygo.Window) { a.setAlwaysOnTop(!a.cfgSnapshot().AlwaysOnTop) }},
		mygo.Separator(),
		{Label: "退出桌宠", Click: func(*mygo.MenuItem, *mygo.Window) {
			a.Shutdown()
			mygo.App.Quit()
		}},
	})
}
