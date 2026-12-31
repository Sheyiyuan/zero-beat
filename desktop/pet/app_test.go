package main

import (
	"encoding/json"
	"image"
	"image/png"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"zero-beat-pet/coreclient"
	"zero-beat-pet/puppet"
)

func loadTestPetApp(t *testing.T) *PetApp {
	t.Helper()
	model, err := puppet.ParseModel(embeddedRigJSON)
	if err != nil {
		t.Fatalf("ParseModel: %v", err)
	}
	cfg := DefaultConfig()
	app, err := NewPetApp(cfg, filepath.Join(t.TempDir(), "pet.json"), model, coreclient.New(filepath.Join(t.TempDir(), "none.sock")), nil)
	if err != nil {
		t.Fatalf("NewPetApp: %v", err)
	}
	t.Cleanup(app.Shutdown)
	return app
}

func TestConfigRoundTripAndNormalize(t *testing.T) {
	if DefaultConfig().PersistentBubble {
		t.Fatal("DefaultConfig().PersistentBubble must be false by default")
	}

	// Legacy pet.json lacking PersistentBubble and MusicCard* fields must upgrade cleanly with defaults
	legacyPath := filepath.Join(t.TempDir(), "legacy_pet.json")
	if err := os.WriteFile(legacyPath, []byte(`{"size":168,"show_lyrics":true,"show_bubble":true,"always_on_top":true}`), 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}
	upgraded := LoadConfig(legacyPath)
	if upgraded.PersistentBubble {
		t.Fatalf("expected legacy config to default PersistentBubble=false, got %+v", upgraded)
	}
	if upgraded.MusicCardCorner != MusicCardCornerTopLeft ||
		upgraded.MusicCardScreen != MusicCardScreenCursor ||
		upgraded.MusicCardDurationMS != MusicCardDefaultDurationMS ||
		upgraded.MusicCardHover != MusicCardHoverNone ||
		upgraded.MusicCardClick != MusicCardActionNone ||
		upgraded.MusicCardDoubleClick != MusicCardActionNone ||
		!upgraded.CardClickThrough() {
		t.Fatalf("expected legacy config to get valid MusicCard defaults, got %+v", upgraded)
	}

	path := filepath.Join(t.TempDir(), "pet.json")
	cfg := Config{
		X:                    120,
		Y:                    340,
		HasPosition:          true,
		Size:                 SizeLarge,
		VibeMode:             puppet.VibeRock,
		PersistentBubble:     true,
		AlwaysOnTop:          false,
		SleepAfterSec:        30,
		MusicCardCorner:      MusicCardCornerBottomRight,
		MusicCardScreen:      "DP-1",
		MusicCardDurationMS:  6500,
		MusicCardHover:       MusicCardHoverPause,
		MusicCardClick:       MusicCardActionTogglePlay,
		MusicCardDoubleClick: MusicCardActionNext,
	}
	if err := SaveConfig(path, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	loaded := LoadConfig(path)
	if loaded != cfg {
		t.Fatalf("loaded=%+v, want %+v", loaded, cfg)
	}

	bad := Config{
		Size:                 999,
		VibeMode:             "invalid",
		SleepAfterSec:        1,
		MusicCardCorner:      "center",
		MusicCardScreen:      "   ",
		MusicCardDurationMS:  500,
		MusicCardHover:       "bogus",
		MusicCardClick:       "bogus",
		MusicCardDoubleClick: "bogus",
	}
	bad.Normalize()
	if bad.Size != SizeMedium || bad.VibeMode != puppet.VibeAuto || bad.SleepAfterSec != 20 ||
		bad.MusicCardCorner != MusicCardCornerTopLeft || bad.MusicCardScreen != MusicCardScreenCursor ||
		bad.MusicCardDurationMS != MusicCardMinDurationMS || bad.MusicCardHover != MusicCardHoverNone ||
		bad.MusicCardClick != MusicCardActionNone || bad.MusicCardDoubleClick != MusicCardActionNone {
		t.Fatalf("Normalize failed: %+v", bad)
	}
	tooLong := Config{MusicCardDurationMS: 99999}
	tooLong.Normalize()
	if tooLong.MusicCardDurationMS != MusicCardMaxDurationMS {
		t.Fatalf("expected duration clamped to %d, got %d", MusicCardMaxDurationMS, tooLong.MusicCardDurationMS)
	}
	zeroDur := Config{}
	zeroDur.Normalize()
	if zeroDur.MusicCardDurationMS != MusicCardDefaultDurationMS {
		t.Fatalf("expected zero duration to default to %d, got %d", MusicCardDefaultDurationMS, zeroDur.MusicCardDurationMS)
	}
}

func TestBubbleRendererHeadless(t *testing.T) {
	var br BubbleRenderer
	var card ui.Rect
	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(s.Transparent))
		ui.Box().Style(s.Width(276), s.Height(84), s.Background(s.Transparent)).Draw(func(p *ui.Painter, r ui.Rect) {
			card = br.Draw(p, r, "在零拍的节拍里轻轻晃着脑袋", "Zero Beat · Demo", false, true, 1.0)
		})
	}, 276, 84)
	tt.Frame()

	if card.W < 80 || card.H < 30 {
		t.Fatalf("expected non-empty bubble card rect, got %+v", card)
	}
	img := tt.Image()
	if px := img.RGBAAt(1, 1); px.A != 0 {
		t.Fatalf("expected transparent corner outside bubble, got %v", px)
	}
	painted := 0
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			if img.RGBAAt(x, y).A > 180 {
				painted++
			}
		}
	}
	if painted < 1500 {
		t.Fatalf("expected painted bubble pixels (>1500), got %d", painted)
	}
}

func TestPlayerCardRendererHeadless(t *testing.T) {
	states := []struct {
		name  string
		state PlayerCardState
	}{
		{
			name: "playing_shuffle",
			state: PlayerCardState{
				Online:     true,
				Playing:    true,
				Mode:       "shuffle",
				Progress:   0.62,
				DurationMS: 210000,
				HoverHit:   PlayerCardPlay,
			},
		},
		{
			name: "paused_loop_one",
			state: PlayerCardState{
				Online:     true,
				Playing:    false,
				Mode:       "loop_one",
				Progress:   0.35,
				DurationMS: 180000,
				HoverHit:   PlayerCardProgress,
				HoverX:     150,
			},
		},
		{
			name: "ordered_hover_replay",
			state: PlayerCardState{
				Online:     true,
				Playing:    true,
				Mode:       "ordered",
				Progress:   0.85,
				DurationMS: 240000,
				HoverHit:   PlayerCardReplay,
			},
		},
		{
			name: "offline",
			state: PlayerCardState{
				Online:   false,
				Playing:  false,
				Mode:     "list_loop",
				Progress: 0,
			},
		},
	}

	const (
		canvasW = 276
		canvasH = 92
	)
	baseRect := ui.Rect{
		X: (canvasW - playerCardW) * 0.5,
		Y: 12,
		W: playerCardW,
		H: playerCardH,
	}

	for _, tc := range states {
		t.Run(tc.name, func(t *testing.T) {
			var renderer PlayerCardRenderer
			var drawn ui.Rect
			tt := ui.NewTester(func() {
				ui.Current().Root().Style(s.Background(s.Transparent))
				ui.Box().Style(s.Width(canvasW), s.Height(canvasH), s.Background(s.Transparent)).Draw(func(p *ui.Painter, _ ui.Rect) {
					drawn = renderer.Draw(p, baseRect, tc.state, 1.0)
				})
			}, canvasW, canvasH)
			tt.Frame()

			if drawn != baseRect {
				t.Fatalf("drawn rect=%+v, want %+v", drawn, baseRect)
			}
			img := tt.Image()
			if px := img.RGBAAt(1, 1); px.A != 0 {
				t.Fatalf("expected transparent corner outside card, got %v", px)
			}

			opaque := 0
			coral := 0
			for y := 0; y < img.Bounds().Dy(); y++ {
				for x := 0; x < img.Bounds().Dx(); x++ {
					px := img.RGBAAt(x, y)
					if px.A > 180 {
						opaque++
					}
					if px.A > 180 && px.R > 220 && px.G < 130 && px.B < 130 {
						coral++
					}
				}
			}
			if opaque < 9000 {
				t.Fatalf("expected solid frosted card pixels (>9000), got %d", opaque)
			}
			if coral < 400 {
				t.Fatalf("expected coral accent pixels for play button / progress (>400), got %d", coral)
			}

			// Verify hit-testing of all 5 buttons + seekable progress track + outside
			lay := renderer.lastLayout
			centerOf := func(r ui.Rect) (float32, float32) {
				return r.X + r.W*0.5, r.Y + r.H*0.5
			}
			hitCases := []struct {
				name string
				x, y float32
				want PlayerCardHit
			}{
				{"mode", lay.Mode.X + lay.Mode.W*0.5, lay.Mode.Y + lay.Mode.H*0.5, PlayerCardMode},
				{"prev", lay.Prev.X + lay.Prev.W*0.5, lay.Prev.Y + lay.Prev.H*0.5, PlayerCardPrev},
				{"play", lay.Play.X + lay.Play.W*0.5, lay.Play.Y + lay.Play.H*0.5, PlayerCardPlay},
				{"next", lay.Next.X + lay.Next.W*0.5, lay.Next.Y + lay.Next.H*0.5, PlayerCardNext},
				{"replay", lay.Replay.X + lay.Replay.W*0.5, lay.Replay.Y + lay.Replay.H*0.5, PlayerCardReplay},
				{"progress", lay.ProgressHit.X + lay.ProgressHit.W*0.5, lay.ProgressHit.Y + lay.ProgressHit.H*0.5, PlayerCardProgress},
				{"outside", 2, 2, PlayerCardNone},
			}
			for _, hc := range hitCases {
				if got := renderer.HitTest(hc.x, hc.y); got != hc.want {
					t.Fatalf("HitTest(%s at %.1f,%.1f) = %v, want %v", hc.name, hc.x, hc.y, got, hc.want)
				}
			}

			// Verify SeekFraction mapping and clamping
			pxMid, _ := centerOf(lay.ProgressTrack)
			if got := renderer.SeekFraction(lay.ProgressTrack.X - 20); got != 0 {
				t.Fatalf("SeekFraction left clamp = %v, want 0", got)
			}
			if got := renderer.SeekFraction(pxMid); math.Abs(float64(got-0.5)) > 0.01 {
				t.Fatalf("SeekFraction mid = %v, want ~0.5", got)
			}
			if got := renderer.SeekFraction(lay.ProgressTrack.X + lay.ProgressTrack.W + 20); got != 1 {
				t.Fatalf("SeekFraction right clamp = %v, want 1", got)
			}
		})
	}

	// Verify play mode cycle order
	mode := "ordered"
	wantOrder := []string{"list_loop", "loop_one", "shuffle", "ordered"}
	for _, want := range wantOrder {
		var label string
		mode, label = nextPlayMode(mode)
		if mode != want || label == "" {
			t.Fatalf("nextPlayMode got (%q, %q), want mode %q", mode, label, want)
		}
	}
}

func TestSongChangeAnnouncementAndBubblePriority(t *testing.T) {
	app := loadTestPetApp(t)
	t0 := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	info := coreclient.CoreInfo{PID: 1001, Version: "1.0.0"}

	// 1) Startup while paused: must NOT trigger announcement bubble
	pausedTrack := coreclient.PlayerState{
		State:      "paused",
		DurationMS: 200000,
		PositionMS: 10000,
		Current:    &coreclient.SongInfo{ID: "song-1", Title: "Midnight Echo", Artist: "Zero"},
	}
	app.mu.Lock()
	app.applyCoreStateLocked(info, pausedTrack, t0)
	ann := app.announce
	snap := app.core
	app.mu.Unlock()
	if ann.title != "" {
		t.Fatalf("startup paused should not announce, got %+v", ann)
	}
	// Untouched (not hovering, PersistentBubble=false) -> hidden
	if m, s, _, _ := app.resolveBubbleContent(snap, toastState{}, ann, puppet.StageIdle, false, 10000, t0); m != "" || s != "" {
		t.Fatalf("expected hidden bubble when idle & untouched, got (%q, %q)", m, s)
	}
	// Hovering -> shows current track title + artist (accentDot=false because paused)
	if m, s, isToast, dot := app.resolveBubbleContent(snap, toastState{}, ann, puppet.StageIdle, true, 10000, t0); m != "Midnight Echo" || s != "Zero" || isToast || dot {
		t.Fatalf("hover paused bubble = (%q, %q, toast=%v, dot=%v)", m, s, isToast, dot)
	}

	// 2) Same song starts playing -> same songID, should NOT re-announce as new song
	playingSame := pausedTrack
	playingSame.State = "playing"
	app.mu.Lock()
	app.applyCoreStateLocked(info, playingSame, t0.Add(time.Second))
	ann = app.announce
	app.mu.Unlock()
	if ann.title != "" {
		t.Fatalf("resuming same song should not announce, got %+v", ann)
	}

	// 3) Genuine song change to song-2 -> announces in bubble AND produces cardTrack when both channels enabled!
	tChange := t0.Add(5 * time.Second)
	track2 := coreclient.PlayerState{
		State:      "playing",
		Mode:       "shuffle",
		DurationMS: 185000,
		PositionMS: 0,
		Current:    &coreclient.SongInfo{ID: "song-2", Title: "Starlight Signal", Artist: ""},
	}
	app.mu.Lock()
	_, _, _, _, cardTrack, _ := app.applyCoreStateLocked(info, track2, tChange)
	ann = app.announce
	snap = app.core
	app.mu.Unlock()
	if ann.title != "Starlight Signal" || ann.sub != "正在播放" {
		t.Fatalf("expected announcement for song-2, got %+v", ann)
	}
	if cardTrack == nil || cardTrack.SongID != "song-2" || cardTrack.Title != "Starlight Signal" {
		t.Fatalf("expected cardTrack for song-2 when notifyMusicCard=true, got %+v", cardTrack)
	}
	if gotDur := ann.until.Sub(tChange); gotDur != announceDuration {
		t.Fatalf("announcement duration = %v, want %v", gotDur, announceDuration)
	}
	// Without hover, announcement is visible during the 4.5s window
	m, s, isToast, dot := app.resolveBubbleContent(snap, toastState{}, ann, puppet.StagePlaying, false, 1000, tChange.Add(2*time.Second))
	if m != "Starlight Signal" || s != "正在播放" || isToast || !dot {
		t.Fatalf("during announce window got (%q, %q, toast=%v, dot=%v)", m, s, isToast, dot)
	}
	// Dark toast takes priority over announcement while active
	toast := toastState{text: "音量 45%", until: tChange.Add(3 * time.Second)}
	m, _, isToast, _ = app.resolveBubbleContent(snap, toast, ann, puppet.StagePlaying, false, 1000, tChange.Add(2*time.Second))
	if m != "音量 45%" || !isToast {
		t.Fatalf("toast should override announcement, got (%q, toast=%v)", m, isToast)
	}
	// After 4.5s expires without hover -> hidden again
	if m, s, _, _ := app.resolveBubbleContent(snap, toastState{}, ann, puppet.StagePlaying, false, 5000, tChange.Add(5*time.Second)); m != "" || s != "" {
		t.Fatalf("expected hidden bubble after announce expiry, got (%q, %q)", m, s)
	}

	// 4) Initial startup sync while playing must NOT trigger track-change bubble or music card!
	app2 := loadTestPetApp(t)
	app2.mu.Lock()
	_, _, _, _, startCard, _ := app2.applyCoreStateLocked(info, track2, t0)
	ann2 := app2.announce
	app2.mu.Unlock()
	if ann2.title != "" || startCard != nil {
		t.Fatalf("initial startup sync must not trigger track-change notifications: ann=%+v card=%+v", ann2, startCard)
	}

	// 5) Channel toggles independently gate pet bubble and music card
	app2.mu.Lock()
	app2.core.notifyPetBubble = false
	app2.core.notifyMusicCard = true
	track3 := coreclient.PlayerState{
		State:   "playing",
		Current: &coreclient.SongInfo{ID: "song-3", Title: "Quiet Bubble", Artist: "Zero"},
	}
	_, _, _, _, card3, _ := app2.applyCoreStateLocked(info, track3, t0.Add(2*time.Second))
	ann3 := app2.announce
	app2.mu.Unlock()
	if ann3.title != "" || card3 == nil || card3.SongID != "song-3" {
		t.Fatalf("notifyPetBubble=false, notifyMusicCard=true got ann=%+v card=%+v", ann3, card3)
	}

	// 6) playback.cover updates CoverPath & active card WITHOUT triggering a new announcement
	app2.musicCard.ShowTrack(*card3)
	app2.handleCoverEvent(json.RawMessage(`{"song_id":"song-3","cover_path":"/tmp/song-3.png"}`))
	app2.mu.Lock()
	gotCover := app2.core.player.Current.CoverPath
	annAfterCover := app2.announce
	app2.mu.Unlock()
	if gotCover != "/tmp/song-3.png" || annAfterCover.title != "" {
		t.Fatalf("handleCoverEvent got cover=%q ann=%+v", gotCover, annAfterCover)
	}
	app2.musicCard.mu.Lock()
	cardCover := app2.musicCard.state.track.CoverPath
	app2.musicCard.mu.Unlock()
	if cardCover != "/tmp/song-3.png" {
		t.Fatalf("musicCard coverPath = %q, want /tmp/song-3.png", cardCover)
	}
}

func TestHoverGraceAndInputRegions(t *testing.T) {
	app := loadTestPetApp(t)
	winW, _, petX, petY, petSize := app.windowDims()
	petRect := ui.Rect{X: petX, Y: petY, W: petSize, H: petSize}
	cardBase := playerCardBaseRect(winW, petY, petSize)
	bubbleRect := ui.Rect{X: 30, Y: 18, W: 216, H: 56}

	t0 := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	// 1) Initial hidden state -> ONLY pet silhouette in input region (top, bottom & menu wings 100% click-through)
	rects := app.computeInputRects(petRect, bubbleRect, cardBase, ui.Rect{})
	if len(rects) != 1 {
		t.Fatalf("expected 1 input rect when bubble & card hidden, got %d: %+v", len(rects), rects)
	}

	// 2) Pointer enters Zero -> hover grace window set, card & bubble fade in smoothly
	app.updateHoverState(t0, true, petRect.X+petRect.W*0.5, petRect.Y+petRect.H*0.5, petRect, cardBase, ui.Rect{})
	for i := 1; i <= 6; i++ {
		app.stepVisibility(1.0/30.0, t0.Add(time.Duration(i)*33*time.Millisecond), true)
	}
	if app.cardAlpha < 0.99 {
		t.Fatalf("expected cardAlpha near 1 after ~200ms fade-in, got %.3f", app.cardAlpha)
	}
	if app.bubbleAlpha < 0.99 {
		t.Fatalf("expected bubbleAlpha near 1 after ~200ms fade-in, got %.3f", app.bubbleAlpha)
	}
	rects = app.computeInputRects(petRect, bubbleRect, cardBase, ui.Rect{})
	if len(rects) != 3 {
		t.Fatalf("expected 3 input rects (pet + bubble + card) while hovered, got %d", len(rects))
	}

	// 2b) Opening right-click menu adds menu card rect; closing removes it immediately
	app.menuOpen = true
	rects = app.computeInputRects(petRect, bubbleRect, cardBase, app.menuCardCanvasRect())
	if len(rects) != 4 {
		t.Fatalf("expected 4 input rects when menu open, got %d", len(rects))
	}
	app.menuOpen = false
	rects = app.computeInputRects(petRect, bubbleRect, cardBase, app.menuCardCanvasRect())
	if len(rects) != 3 {
		t.Fatalf("expected 3 input rects immediately after menu closes, got %d", len(rects))
	}

	// 3) Pointer leaves -> MUST remain visible throughout 450ms grace window (no flicker!)
	tLeave := t0.Add(200 * time.Millisecond)
	app.updateHoverState(tLeave, false, 0, 0, petRect, cardBase, bubbleRect)
	if want := app.stepVisibility(1.0/30.0, t0.Add(350*time.Millisecond), true); !want || app.cardAlpha < 0.99 {
		t.Fatalf("card should stay visible during 450ms grace window: want=%v alpha=%.3f", want, app.cardAlpha)
	}

	// 4) After grace window expires (t0 + 500ms) -> fades out smoothly over ~220-280ms
	tExpired := t0.Add(500 * time.Millisecond)
	for i := 0; i < 12; i++ {
		app.stepVisibility(1.0/30.0, tExpired.Add(time.Duration(i)*33*time.Millisecond), false)
	}
	if app.cardAlpha > 0.02 || app.bubbleAlpha > 0.02 {
		t.Fatalf("expected full fade-out after expiry, got cardAlpha=%.3f bubbleAlpha=%.3f", app.cardAlpha, app.bubbleAlpha)
	}
	// Click-through restored!
	rects = app.computeInputRects(petRect, bubbleRect, cardBase, ui.Rect{})
	if len(rects) != 1 {
		t.Fatalf("expected 1 input rect after fade-out, got %d: %+v", len(rects), rects)
	}
}

func TestThreePanelSceneRender(t *testing.T) {
	model, err := puppet.ParseModel(embeddedRigJSON)
	if err != nil {
		t.Fatalf("ParseModel: %v", err)
	}
	renderer, err := puppet.NewRenderer(model)
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}

	app := loadTestPetApp(t)
	winW, winH, petX, petY, petSize := app.windowDims()

	const (
		padX    = 20
		padTop  = 46
		padBot  = 20
		gapX    = 20
		panels  = 3
		headerY = 16
	)
	totalW := padX*2 + winW*panels + gapX*(panels-1)
	totalH := padTop + winH + padBot

	// Prepare 3 lively frames for the 3 states
	buildPuppetFrame := func(playing bool, vibe puppet.VibeMode, steps int) (*puppet.Solver, puppet.FrameState) {
		solver := puppet.NewSolver(model)
		anim := puppet.NewAnimator(20)
		anim.SyncPlayback(true, playing)
		anim.SetVibe(vibe)
		var f puppet.FrameState
		for i := 0; i < steps; i++ {
			f = anim.Step(1.0 / 30.0)
			solver.Solve(f.Pose, 1.0/30.0, f.FX)
		}
		return solver, f
	}
	solver1, frame1 := buildPuppetFrame(true, puppet.VibePop, 18)
	solver2, frame2 := buildPuppetFrame(true, puppet.VibePop, 24)
	solver3, frame3 := buildPuppetFrame(true, puppet.VibeRock, 30)

	titles := []string{
		"1. Default Untouched",
		"2. Hover (Top Track + Bottom 5-Btn Card)",
		"3. Song-Change Broadcast (4.5s, No Card)",
	}

	var br2, br3 BubbleRenderer
	var pc2 PlayerCardRenderer

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(s.RGB(24, 26, 36)))
		ui.Box().Style(s.Width(float32(totalW)), s.Height(float32(totalH))).Draw(func(p *ui.Painter, r ui.Rect) {
			// Subtle dark desktop backdrop
			p.FillGradient(r, ui.LinearGradient{
				Angle: 145,
				From:  s.RGB(26, 29, 40),
				To:    s.RGB(18, 20, 29),
			}, 0)

			for idx := 0; idx < panels; idx++ {
				ox := float32(padX + idx*(winW+gapX))
				oy := float32(padTop)
				panelRect := ui.Rect{X: ox, Y: oy, W: float32(winW), H: float32(winH)}

				// Panel card backdrop
				p.Fill(panelRect, s.RGBA(255, 255, 255, 0.04), 16)
				p.Border(panelRect, s.RGBA(255, 255, 255, 0.09), 1, 16)

				// Panel title label above card
				lbl := ui.ShapeRichTextWith(
					[]ui.Span{{Text: titles[idx]}},
					s.Of(s.FontSize(12), s.FontWeight(s.Weight(600))),
					ui.TextShape{Width: float32(winW), Align: s.Center},
				)
				p.Text(lbl, ox, headerY, s.RGBA(232, 228, 240, 0.90))

				bubbleArea := bubbleAreaFor(winW, petY)
				bubbleArea.X += ox
				bubbleArea.Y += oy
				petRect := ui.Rect{X: ox + petX, Y: oy + petY, W: petSize, H: petSize}
				cardBase := playerCardBaseRect(winW, petY, petSize)
				cardBase.X += ox
				cardBase.Y += oy

				switch idx {
				case 0:
					// Panel 1: Default clean floating Zero (no top bubble, no bottom card)
					renderer.Draw(p, petRect, solver1, frame1)
				case 1:
					// Panel 2: Hover state (top track bubble + Zero + bottom minimalist 5-button progress card)
					renderer.Draw(p, petRect, solver2, frame2)
					br2.Draw(p, bubbleArea, "夜空中最亮的星", "逃跑计划", false, true, 1.0)
					pc2.Draw(p, cardBase, PlayerCardState{
						Online:     true,
						Playing:    true,
						Mode:       "shuffle",
						Progress:   0.58,
						DurationMS: 252000,
						HoverHit:   PlayerCardPlay,
					}, 1.0)
				case 2:
					// Panel 3: Song-change announcement without hover (top 4.5s broadcast bubble + Zero, NO bottom card)
					renderer.Draw(p, petRect, solver3, frame3)
					br3.Draw(p, bubbleArea, "晴天", "周杰伦", false, true, 1.0)
				}
			}
		})
	}, float32(totalW), float32(totalH))
	tt.Frame()

	img := tt.Image()
	if img == nil || img.Bounds().Dx() != totalW || img.Bounds().Dy() != totalH {
		t.Fatalf("unexpected preview image bounds: %v", img)
	}

	if outPath := os.Getenv("ZERO_PET_PREVIEW_OUT"); outPath != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatalf("mkdir preview dir: %v", err)
		}
		f, err := os.Create(outPath)
		if err != nil {
			t.Fatalf("create preview png: %v", err)
		}
		if err := png.Encode(f, image.Image(img)); err != nil {
			_ = f.Close()
			t.Fatalf("encode preview png: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("close preview png: %v", err)
		}
	}
}

func TestMenuPopupRendererHeadless(t *testing.T) {
	centerOf := func(r ui.Rect) (float32, float32) {
		return r.X + r.W*0.5, r.Y + r.H*0.5
	}

	onlineState := MenuPopupState{
		Page:                 MenuPageMain,
		Online:               true,
		CorePID:              42819,
		Playing:              true,
		TrackTitle:           "夜空中最亮的星",
		PlayMode:             "shuffle",
		VibeMode:             puppet.VibeAuto,
		PetSize:              SizeMedium,
		PersistentBubble:     false,
		AlwaysOnTop:          true,
		Muted:                false,
		NotifyPetBubble:      true,
		NotifyMusicCard:      true,
		MusicCardCorner:      MusicCardCornerTopLeft,
		MusicCardScreen:      MusicCardScreenCursor,
		MusicCardHover:       MusicCardHoverNone,
		MusicCardClick:       MusicCardActionNone,
		MusicCardDoubleClick: MusicCardActionNone,
		HoverHit:             MenuHitTUI,
	}
	offlineState := MenuPopupState{
		Page:                 MenuPageMain,
		Online:               false,
		VibeMode:             puppet.VibeRock,
		PetSize:              SizeLarge,
		PersistentBubble:     true,
		AlwaysOnTop:          false,
		Muted:                false,
		NotifyPetBubble:      true,
		NotifyMusicCard:      true,
		MusicCardCorner:      MusicCardCornerTopRight,
		MusicCardScreen:      MusicCardScreenPrimary,
		MusicCardHover:       MusicCardHoverPause,
		MusicCardClick:       MusicCardActionTogglePlay,
		MusicCardDoubleClick: MusicCardActionNext,
		HoverHit:             MenuHitCoreStart,
	}

	cases := []struct {
		name  string
		state MenuPopupState
	}{
		{"core_online", onlineState},
		{"core_offline", offlineState},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var renderer MenuPopupRenderer
			var drawn ui.Rect
			baseCard := menuCardBaseRect()

			tt := ui.NewTester(func() {
				ui.Current().Root().Style(s.Background(s.Transparent))
				ui.Box().Style(s.Width(float32(menuWinW)), s.Height(float32(menuWinH)), s.Background(s.Transparent)).Draw(func(p *ui.Painter, _ ui.Rect) {
					drawn = renderer.Draw(p, baseCard, tc.state)
				})
			}, float32(menuWinW), float32(menuWinH))
			tt.Frame()

			if drawn != baseCard {
				t.Fatalf("drawn card rect=%+v, want %+v", drawn, baseCard)
			}

			img := tt.Image()
			if px := img.RGBAAt(0, 0); px.A != 0 {
				t.Fatalf("expected transparent corner outside popover, got %v", px)
			}

			opaque := 0
			coral := 0
			for y := 0; y < img.Bounds().Dy(); y++ {
				for x := 0; x < img.Bounds().Dx(); x++ {
					px := img.RGBAAt(x, y)
					if px.A > 200 {
						opaque++
					}
					if px.A > 180 && px.R > 220 && px.G < 130 && px.B < 130 {
						coral++
					}
				}
			}
			if opaque < 60000 {
				t.Fatalf("expected frosted-dark card pixels (>60000), got %d", opaque)
			}
			if coral < 1500 {
				t.Fatalf("expected coral accent pixels (>1500), got %d", coral)
			}

			lay := renderer.lastLayout
			type hitCase struct {
				name string
				x, y float32
				want MenuPopupHit
			}
			hitCases := []hitCase{
				{"outside", 1, 1, MenuHitOutside},
				{"header_non_interactive", lay.HeaderRect.X + 20, lay.HeaderRect.Y + 8, MenuHitNone},
				{"tui", lay.TUI.X + lay.TUI.W*0.5, lay.TUI.Y + lay.TUI.H*0.5, MenuHitTUI},
				{"vibe_auto", lay.VibePills[0].X + lay.VibePills[0].W*0.5, lay.VibePills[0].Y + lay.VibePills[0].H*0.5, MenuHitVibeAuto},
				{"vibe_soft", lay.VibePills[1].X + lay.VibePills[1].W*0.5, lay.VibePills[1].Y + lay.VibePills[1].H*0.5, MenuHitVibeSoft},
				{"vibe_pop", lay.VibePills[2].X + lay.VibePills[2].W*0.5, lay.VibePills[2].Y + lay.VibePills[2].H*0.5, MenuHitVibePop},
				{"vibe_rock", lay.VibePills[3].X + lay.VibePills[3].W*0.5, lay.VibePills[3].Y + lay.VibePills[3].H*0.5, MenuHitVibeRock},
				{"size_small", lay.SizePills[0].X + lay.SizePills[0].W*0.5, lay.SizePills[0].Y + lay.SizePills[0].H*0.5, MenuHitSizeSmall},
				{"size_medium", lay.SizePills[1].X + lay.SizePills[1].W*0.5, lay.SizePills[1].Y + lay.SizePills[1].H*0.5, MenuHitSizeMedium},
				{"size_large", lay.SizePills[2].X + lay.SizePills[2].W*0.5, lay.SizePills[2].Y + lay.SizePills[2].H*0.5, MenuHitSizeLarge},
				{"notify_nav", lay.NotifyNav.X + lay.NotifyNav.W*0.5, lay.NotifyNav.Y + lay.NotifyNav.H*0.5, MenuHitNotifyNav},
				{"toggle_bubble", lay.ToggleBubble.X + lay.ToggleBubble.W*0.5, lay.ToggleBubble.Y + lay.ToggleBubble.H*0.5, MenuHitToggleBubble},
				{"toggle_ontop", lay.ToggleOnTop.X + lay.ToggleOnTop.W*0.5, lay.ToggleOnTop.Y + lay.ToggleOnTop.H*0.5, MenuHitToggleOnTop},
				{"toggle_mute", lay.ToggleMute.X + lay.ToggleMute.W*0.5, lay.ToggleMute.Y + lay.ToggleMute.H*0.5, MenuHitToggleMute},
				{"quit", lay.Quit.X + lay.Quit.W*0.5, lay.Quit.Y + lay.Quit.H*0.5, MenuHitQuit},
			}
			if lay.Quit.Y+lay.Quit.H > baseCard.Y+baseCard.H {
				t.Fatalf("Page 1 Quit rect overflows card: quitBottom=%.1f cardBottom=%.1f", lay.Quit.Y+lay.Quit.H, baseCard.Y+baseCard.H)
			}
			if tc.state.Online {
				rx, ry := centerOf(lay.CoreRestart)
				sx, sy := centerOf(lay.CoreStop)
				hitCases = append(hitCases,
					hitCase{"core_restart", rx, ry, MenuHitCoreRestart},
					hitCase{"core_stop", sx, sy, MenuHitCoreStop},
				)
				if !renderer.IsHitEnabled(MenuHitToggleMute, tc.state) {
					t.Fatal("expected mute toggle to be enabled when core is online")
				}
				if renderer.IsHitEnabled(MenuHitCoreStart, tc.state) {
					t.Fatal("expected core start to be disabled when core is online")
				}
			} else {
				sx, sy := centerOf(lay.CoreStart)
				hitCases = append(hitCases, hitCase{"core_start", sx, sy, MenuHitCoreStart})
				if renderer.IsHitEnabled(MenuHitToggleMute, tc.state) {
					t.Fatal("expected mute toggle to be disabled when core is offline")
				}
				if renderer.IsHitEnabled(MenuHitCoreRestart, tc.state) || renderer.IsHitEnabled(MenuHitCoreStop, tc.state) {
					t.Fatal("expected restart/stop to be disabled when core is offline")
				}
			}

			for _, hc := range hitCases {
				if got := renderer.HitTest(hc.x, hc.y); got != hc.want {
					t.Fatalf("HitTest(%s at %.1f,%.1f) = %v, want %v", hc.name, hc.x, hc.y, got, hc.want)
				}
			}
		})
	}

	// Page 2 (MenuPageNotify) headless rendering, bounds & hit-testing
	t.Run("notify_subpage_online_and_offline", func(t *testing.T) {
		if got := FormatNotifySummary(false, false, true, true); got != "气泡·卡片" {
			t.Fatalf("FormatNotifySummary = %q, want 气泡·卡片", got)
		}
		if got := FormatNotifySummary(true, false, false, true); got != "系统·卡片" {
			t.Fatalf("FormatNotifySummary = %q, want 系统·卡片", got)
		}
		if got := FormatNotifySummary(false, false, false, false); got != "已关" {
			t.Fatalf("FormatNotifySummary = %q, want 已关", got)
		}

		for _, online := range []bool{true, false} {
			st := onlineState
			st.Page = MenuPageNotify
			st.Online = online
			st.DesktopNotifications = true
			st.NotifySound = false
			st.NotifyPetBubble = true
			st.NotifyMusicCard = true
			st.MusicCardCorner = MusicCardCornerBottomLeft
			st.MusicCardScreen = "DP-1"
			st.MusicCardHover = MusicCardHoverPause
			st.MusicCardClick = MusicCardActionTogglePlay
			st.MusicCardDoubleClick = MusicCardActionNext
			st.HoverHit = MenuHitNotifyPreview

			var renderer MenuPopupRenderer
			baseCard := menuCardBaseRect()
			tt := ui.NewTester(func() {
				ui.Current().Root().Style(s.Background(s.Transparent))
				ui.Box().Style(s.Width(float32(menuWinW)), s.Height(float32(menuWinH)), s.Background(s.Transparent)).Draw(func(p *ui.Painter, _ ui.Rect) {
					renderer.Draw(p, baseCard, st)
				})
			}, float32(menuWinW), float32(menuWinH))
			tt.Frame()

			lay := renderer.lastNotifyLayout
			if lay.CardDoubleClick.Y+lay.CardDoubleClick.H > baseCard.Y+baseCard.H {
				t.Fatalf("Page 2 overflows card: bottom=%.1f cardBottom=%.1f", lay.CardDoubleClick.Y+lay.CardDoubleClick.H, baseCard.Y+baseCard.H)
			}

			hits := []struct {
				name string
				r    ui.Rect
				want MenuPopupHit
			}{
				{"back", lay.BackBtn, MenuHitNotifyBack},
				{"preview", lay.PreviewBtn, MenuHitNotifyPreview},
				{"sys", lay.NotifySys, MenuHitNotifySys},
				{"sound", lay.NotifySound, MenuHitNotifySound},
				{"bubble", lay.NotifyBubble, MenuHitNotifyBubble},
				{"card", lay.NotifyCard, MenuHitNotifyCard},
				{"corner_tl", lay.CornerPills[0], MenuHitCardCornerTL},
				{"corner_tr", lay.CornerPills[1], MenuHitCardCornerTR},
				{"corner_bl", lay.CornerPills[2], MenuHitCardCornerBL},
				{"corner_br", lay.CornerPills[3], MenuHitCardCornerBR},
				{"screen", lay.CardScreen, MenuHitCardScreen},
				{"hover", lay.CardHover, MenuHitCardHover},
				{"click", lay.CardClick, MenuHitCardClick},
				{"double_click", lay.CardDoubleClick, MenuHitCardDoubleClick},
			}
			for _, h := range hits {
				cx, cy := centerOf(h.r)
				if got := renderer.HitTest(cx, cy); got != h.want {
					t.Fatalf("Page 2 HitTest(%s) = %v, want %v", h.name, got, h.want)
				}
			}
			if got := renderer.HitTest(1, 1); got != MenuHitOutside {
				t.Fatalf("Page 2 HitTest(outside) = %v, want MenuHitOutside", got)
			}
			if renderer.IsHitEnabled(MenuHitNotifySys, st) != online ||
				renderer.IsHitEnabled(MenuHitNotifyCard, st) != online {
				t.Fatalf("channel toggle enabled mismatch for online=%v", online)
			}
			if !renderer.IsHitEnabled(MenuHitNotifyPreview, st) ||
				!renderer.IsHitEnabled(MenuHitCardCornerTR, st) ||
				!renderer.IsHitEnabled(MenuHitCardScreen, st) {
				t.Fatalf("local Galgame card controls must remain enabled even when online=%v", online)
			}
		}
	})

	// Render side-by-side preview PNG (Online vs Offline) when requested
	if outPath := os.Getenv("ZERO_PET_MENU_PREVIEW_OUT"); outPath != "" {
		const (
			padX    = 28
			padTop  = 46
			padBot  = 24
			gapX    = 32
			headerY = 16
		)
		totalW := padX*2 + menuWinW*2 + gapX
		totalH := padTop + menuWinH + padBot

		var rOnline, rOffline MenuPopupRenderer
		tt := ui.NewTester(func() {
			ui.Current().Root().Style(s.Background(s.RGB(20, 22, 32)))
			ui.Box().Style(s.Width(float32(totalW)), s.Height(float32(totalH))).Draw(func(p *ui.Painter, r ui.Rect) {
				p.FillGradient(r, ui.LinearGradient{
					Angle: 145,
					From:  s.RGB(29, 32, 46),
					To:    s.RGB(17, 19, 28),
				}, 0)

				titles := [2]string{
					"Core Online (Hover: 打开 Zero TUI)",
					"Core Offline (Hover: 启动核心守护进程)",
				}
				states := [2]MenuPopupState{onlineState, offlineState}
				renderers := [2]*MenuPopupRenderer{&rOnline, &rOffline}

				for i := 0; i < 2; i++ {
					ox := float32(padX + i*(menuWinW+gapX))
					lbl := ui.ShapeRichTextWith(
						[]ui.Span{{Text: titles[i]}},
						s.Of(s.FontSize(12), s.FontWeight(s.Weight(600))),
						ui.TextShape{Width: float32(menuWinW), Align: s.Center},
					)
					p.Text(lbl, ox, headerY, s.RGBA(232, 228, 242, 0.90))

					card := menuCardBaseRect()
					card.X += ox
					card.Y += float32(padTop)
					renderers[i].Draw(p, card, states[i])
				}
			})
		}, float32(totalW), float32(totalH))
		tt.Frame()

		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatalf("mkdir preview dir: %v", err)
		}
		f, err := os.Create(outPath)
		if err != nil {
			t.Fatalf("create menu preview png: %v", err)
		}
		if err := png.Encode(f, image.Image(tt.Image())); err != nil {
			_ = f.Close()
			t.Fatalf("encode menu preview png: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("close menu preview png: %v", err)
		}
	}
}

func TestMenuLiveActions(t *testing.T) {
	// Live action dispatch on PetApp (vibe, size, toggles keep menu open; mute & notify channels toggle state)
	app := loadTestPetApp(t)
	app.client = nil // isolate pure UI state transitions from background offline pollOnce
	app.menuOpen = true
	app.mu.Lock()
	app.core.online = true
	app.core.player.Volume = 0.65
	app.mu.Unlock()

	app.handleMenuAction(MenuHitVibeRock)
	if cfg := app.cfgSnapshot(); cfg.VibeMode != puppet.VibeRock || !app.menuOpen {
		t.Fatalf("vibe action failed: vibe=%q menuOpen=%v", cfg.VibeMode, app.menuOpen)
	}
	app.handleMenuAction(MenuHitSizeLarge)
	if cfg := app.cfgSnapshot(); cfg.Size != SizeLarge || !app.menuOpen {
		t.Fatalf("size action failed: size=%d menuOpen=%v", cfg.Size, app.menuOpen)
	}
	app.handleMenuAction(MenuHitToggleBubble)
	if cfg := app.cfgSnapshot(); !cfg.PersistentBubble || !app.menuOpen {
		t.Fatalf("bubble toggle failed: bubble=%v menuOpen=%v", cfg.PersistentBubble, app.menuOpen)
	}
	app.handleMenuAction(MenuHitToggleOnTop)
	if cfg := app.cfgSnapshot(); cfg.AlwaysOnTop || !app.menuOpen {
		t.Fatalf("alwaysOnTop toggle failed: onTop=%v menuOpen=%v", cfg.AlwaysOnTop, app.menuOpen)
	}
	app.handleMenuAction(MenuHitToggleMute)
	st := app.menuState()
	if !st.Muted || !app.menuOpen {
		t.Fatalf("mute toggle failed: muted=%v menuOpen=%v", st.Muted, app.menuOpen)
	}

	// 2-page menu navigation & live notification / Galgame card configuration
	app.getDisplays = func() []mygo.Display {
		return []mygo.Display{
			{ID: 1, Label: "DP-1", Primary: true},
			{ID: 2, Label: "HDMI-A-2"},
		}
	}
	app.handleMenuAction(MenuHitNotifyNav)
	if !app.menuOpen || app.menuPage != MenuPageNotify {
		t.Fatalf("expected MenuPageNotify while menu stays open: open=%v page=%v", app.menuOpen, app.menuPage)
	}

	// Toggle all 4 notification channels (optimistic update while online)
	app.handleMenuAction(MenuHitNotifySys)
	app.handleMenuAction(MenuHitNotifySound)
	app.handleMenuAction(MenuHitNotifyBubble)
	app.handleMenuAction(MenuHitNotifyCard)
	st = app.menuState()
	if !st.DesktopNotifications || !st.NotifySound || st.NotifyPetBubble || st.NotifyMusicCard {
		t.Fatalf("unexpected notification channel toggles: %+v", st)
	}

	// Corner, screen, hover, click, double-click live settings + persistence
	app.handleMenuAction(MenuHitCardCornerBR)
	app.handleMenuAction(MenuHitCardScreen)      // cursor -> primary
	app.handleMenuAction(MenuHitCardScreen)      // primary -> pet
	app.handleMenuAction(MenuHitCardScreen)      // pet -> DP-1
	app.handleMenuAction(MenuHitCardHover)       // none -> pause
	app.handleMenuAction(MenuHitCardClick)       // none -> dismiss
	app.handleMenuAction(MenuHitCardClick)       // dismiss -> toggle_play
	app.handleMenuAction(MenuHitCardDoubleClick) // none -> dismiss

	savedCfg := LoadConfig(app.cfgPath)
	if savedCfg.MusicCardCorner != MusicCardCornerBottomRight ||
		savedCfg.MusicCardScreen != "DP-1" ||
		savedCfg.MusicCardHover != MusicCardHoverPause ||
		savedCfg.MusicCardClick != MusicCardActionTogglePlay ||
		savedCfg.MusicCardDoubleClick != MusicCardActionDismiss {
		t.Fatalf("persisted MusicCard config mismatch: %+v", savedCfg)
	}

	// Back button returns to MenuPageMain; hideMenuPopup also resets to MenuPageMain
	app.handleMenuAction(MenuHitNotifyBack)
	if !app.menuOpen || app.menuPage != MenuPageMain {
		t.Fatalf("back button failed: open=%v page=%v", app.menuOpen, app.menuPage)
	}
	app.handleMenuAction(MenuHitNotifyNav)
	app.hideMenuPopup(false)
	if app.menuOpen || app.menuPage != MenuPageMain {
		t.Fatalf("hideMenuPopup must reset menuPage to Main: open=%v page=%v", app.menuOpen, app.menuPage)
	}

	// Replay from start resets local PositionMS immediately and shows toast
	app.mu.Lock()
	app.core.player.Current = &coreclient.SongInfo{ID: "song-9", Title: "Demo"}
	app.core.player.DurationMS = 180000
	app.core.player.PositionMS = 95000
	app.mu.Unlock()
	app.replayFromStart()
	app.mu.Lock()
	pos := app.core.player.PositionMS
	toastText := app.toast.text
	app.mu.Unlock()
	if pos != 0 || toastText != "从头播放" {
		t.Fatalf("replayFromStart got pos=%d toast=%q, want 0 and 从头播放", pos, toastText)
	}
}

func TestResolveStartupPosition(t *testing.T) {
	left := mygo.Display{
		ID:       1,
		Bounds:   mygo.Rectangle{X: 0, Y: 0, Width: 2560, Height: 1440},
		WorkArea: mygo.Rectangle{X: 0, Y: 0, Width: 2560, Height: 1400},
	}
	right := mygo.Display{
		ID:       2,
		Primary:  true,
		Bounds:   mygo.Rectangle{X: 2561, Y: 0, Width: 2560, Height: 1440},
		WorkArea: mygo.Rectangle{X: 2561, Y: 0, Width: 2560, Height: 1400},
	}
	displays := []mygo.Display{left, right}

	// 1) Saved position on secondary/right monitor is preserved verbatim
	cfg := DefaultConfig()
	cfg.HasPosition = true
	cfg.X = 4584
	cfg.Y = 834
	x, y, ok := resolveStartupPosition(cfg, 276, 330, displays, right)
	if !ok || x != 4584 || y != 834 {
		t.Fatalf("saved multi-monitor pos got (%d,%d,%v), want (4584,834,true)", x, y, ok)
	}

	// 2) Off-screen position (e.g. unplugged monitor) clamps cleanly back onto remaining display
	cfg.X = 8000
	cfg.Y = 3000
	x, y, ok = resolveStartupPosition(cfg, petCanvasW, petCanvasH, []mygo.Display{left}, left)
	if !ok || x > 2560-petCanvasW+menuWingW+48 || y > 1400-petCanvasH+48 {
		t.Fatalf("off-screen clamp got (%d,%d,%v)", x, y, ok)
	}

	// 3) First launch (HasPosition=false) places Zero's core column at bottom-right of primary work area
	fresh := DefaultConfig()
	x, y, ok = resolveStartupPosition(fresh, petCanvasW, petCanvasH, displays, right)
	wantX := 2561 + 2560 - menuWingW - petCoreW - 24
	wantY := 1400 - petCanvasH - 12
	if !ok || x != wantX || y != wantY {
		t.Fatalf("default first-launch pos got (%d,%d,%v), want (%d,%d,true)", x, y, ok, wantX, wantY)
	}
}

func TestRightClickMenuOpensOnPointerUpAndLeftClickCloses(t *testing.T) {
	app := loadTestPetApp(t)
	_, _, petX, petY, petSize := app.windowDims()
	petRect := ui.Rect{X: petX, Y: petY, W: petSize, H: petSize}
	bodyRect := ui.Rect{X: petX, Y: petY + petSize*0.48, W: petSize, H: petSize * 0.52}
	menuCardRect := app.menuCardCanvasRect()
	petCX, petCY := petRect.X+petRect.W*0.5, petRect.Y+petRect.H*0.5

	opened := 0
	var openX, openY float32
	app.onOpenMenu = func(x, y float32) {
		opened++
		openX, openY = x, y
		app.menuOpen = true
	}

	// 1) Right-button PRESS must NOT open menu prematurely
	app.observePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 1, X: petCX, Y: petCY}, petRect, bodyRect, menuCardRect)
	if opened != 0 {
		t.Fatalf("expected menu not to open on pointer press, opened=%d", opened)
	}

	// 2) Right-button RELEASE triggers menu open cleanly
	app.observePointer(ui.PointerEvent{Kind: ui.PointerRelease, Button: 1, X: petCX + 2, Y: petCY + 2}, petRect, bodyRect, menuCardRect)
	if opened != 1 || openX != petCX+2 || openY != petCY+2 {
		t.Fatalf("expected menu to open once on pointer release, got opened=%d (%.0f,%.0f)", opened, openX, openY)
	}

	// 3) Canceled right-button press must NOT open menu
	app.observePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 1, X: petCX, Y: petCY}, petRect, bodyRect, menuCardRect)
	app.observePointer(ui.PointerEvent{Kind: ui.PointerCancel, Button: 1, X: petCX, Y: petCY}, petRect, bodyRect, menuCardRect)
	if opened != 1 {
		t.Fatalf("canceled right click should not open menu, opened=%d", opened)
	}

	// 4) Left-click inside menu card keeps menu open; left-click on Zero closes it
	app.observePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: 1, X: menuCardRect.X + 40, Y: menuCardRect.Y + 40}, petRect, bodyRect, menuCardRect)
	if !app.menuOpen {
		t.Fatal("left-click inside menu card must not close menu via observePointer")
	}
	app.observePointer(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: 1, X: petCX, Y: petCY}, petRect, bodyRect, menuCardRect)
	if app.menuOpen {
		t.Fatal("expected left-click press on pet to close open right-click menu")
	}
}

func TestSmoothSizeAnimationGrowAndShrink(t *testing.T) {
	app := loadTestPetApp(t)
	if app.cfg.Size != SizeMedium || app.displayPetSize != float64(SizeMedium) {
		t.Fatalf("initial size mismatch: cfg=%d display=%.2f", app.cfg.Size, app.displayPetSize)
	}
	if app.renderer.BuiltSize() != float64(SizeLarge) {
		t.Fatalf("NewPetApp should pre-build crisp 224px paths once, got %.1f", app.renderer.BuiltSize())
	}

	bottomMargin := float32(int(playerCardGap + playerCardH + playerCardPadBot))
	assertFixedCanvasAndBottomAnchor := func(stage string) {
		winW, winH, _, petY, petSize := app.windowDims()
		if winW != petCanvasW || winH != petCanvasH {
			t.Fatalf("%s: expected fixed canvas %dx%d, got %dx%d", stage, petCanvasW, petCanvasH, winW, winH)
		}
		if math.Abs(float64((petY+petSize)-(float32(petCanvasH)-bottomMargin))) > 0.01 {
			t.Fatalf("%s: pet bottom anchor drifted: petY=%.2f petSize=%.2f", stage, petY, petSize)
		}
	}

	// 1) Growing Medium (168) -> Large (224) inside fixed 276x384 canvas (zero OS resize)
	app.setSize(SizeLarge)
	assertFixedCanvasAndBottomAnchor("grow-start")
	if math.Abs(app.displayPetSize-float64(SizeMedium)) > 0.01 {
		t.Fatalf("displayPetSize should start at old size 168 before stepping, got %.2f", app.displayPetSize)
	}

	var mid float64
	for i := 0; i < 6; i++ {
		if !app.stepSizeAnim(1.0 / 60.0) {
			t.Fatalf("frame %d expected animating=true", i)
		}
		mid = app.displayPetSize
		assertFixedCanvasAndBottomAnchor("grow-mid")
	}
	if mid <= float64(SizeMedium)+5 || mid >= float64(SizeLarge)-5 {
		t.Fatalf("expected smooth intermediate size after 100ms, got %.2f", mid)
	}

	settled := false
	for i := 0; i < 120; i++ {
		if !app.stepSizeAnim(1.0 / 60.0) {
			settled = true
			break
		}
	}
	if !settled || app.displayPetSize != float64(SizeLarge) {
		t.Fatalf("growth failed to settle cleanly: settled=%v display=%.2f", settled, app.displayPetSize)
	}

	// 2) Shrinking Large (224) -> Small (120) inside fixed canvas with bottom-center anchor locked
	app.setSize(SizeSmall)
	if !app.stepSizeAnim(1.0 / 60.0) {
		t.Fatal("expected smooth shrinking animation")
	}
	assertFixedCanvasAndBottomAnchor("shrink-mid")

	// Reverse mid-shrink back to Medium smoothly
	app.setSize(SizeMedium)
	settled = false
	for i := 0; i < 120; i++ {
		if !app.stepSizeAnim(1.0 / 60.0) {
			settled = true
			break
		}
	}
	if !settled || app.displayPetSize != float64(SizeMedium) {
		t.Fatalf("expected settled Medium after reversal, got settled=%v display=%.2f", settled, app.displayPetSize)
	}
	assertFixedCanvasAndBottomAnchor("shrink-settled")
}

func TestInlineMenuSideSelectionAndBlurDismiss(t *testing.T) {
	right := mygo.Display{
		ID:       2,
		Primary:  true,
		Bounds:   mygo.Rectangle{X: 2561, Y: 0, Width: 2560, Height: 1440},
		WorkArea: mygo.Rectangle{X: 2561, Y: 0, Width: 2560, Height: 1400},
	}
	// Pet near right edge of monitor -> menu opens on left wing
	if !chooseMenuSideLeft(4544, 809, []mygo.Display{right}, right) {
		t.Fatal("expected menu to open on left wing when pet is on right side of monitor")
	}
	// Pet hugged against left edge of monitor -> left wing card would overhang off-screen, so flip to right wing
	if chooseMenuSideLeft(2561-menuWingW, 809, []mygo.Display{right}, right) {
		t.Fatal("expected menu to flip to right wing when pet is near left edge of monitor")
	}

	// OnBlur closes menu immediately with zero delay
	app := loadTestPetApp(t)
	app.openOrToggleMenuAt(0, 0)
	if !app.menuOpen {
		t.Fatal("expected menuOpen=true after openOrToggleMenuAt")
	}
	app.hideMenuPopup(true)
	if app.menuOpen {
		t.Fatal("expected OnBlur to close inline menu immediately")
	}
}

func TestRendererDrawSmoothIntermediateSize(t *testing.T) {
	model, err := puppet.ParseModel(embeddedRigJSON)
	if err != nil {
		t.Fatalf("ParseModel: %v", err)
	}
	renderer, err := puppet.NewRenderer(model)
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	renderer.PrepareSize(float64(SizeLarge))
	solver := puppet.NewSolver(model)
	anim := puppet.NewAnimator(20)
	frame := anim.Step(1.0 / 30.0)
	solver.Solve(frame.Pose, 1.0/30.0, frame.FX)

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(s.Transparent))
		ui.Box().Style(s.Width(276), s.Height(276), s.Background(s.Transparent)).Draw(func(p *ui.Painter, _ ui.Rect) {
			dst := ui.Rect{X: 40, Y: 40, W: 196.5, H: 196.5}
			renderer.DrawSmooth(p, dst, solver, frame, true)
		})
	}, 276, 276)
	tt.Frame()

	// Animating draw must NOT rebuild cached *ui.Path masks every frame
	if renderer.BuiltSize() != float64(SizeLarge) {
		t.Fatalf("DrawSmooth(animating=true) rebuilt builtSize to %.1f, want cached %d", renderer.BuiltSize(), SizeLarge)
	}
	img := tt.Image()
	painted := 0
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			if img.RGBAAt(x, y).A > 180 {
				painted++
			}
		}
	}
	if painted < 6000 {
		t.Fatalf("expected crisp rendered puppet pixels (>6000), got %d", painted)
	}
}

func TestSaveConfigConcurrentAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pet.json")

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				cfg := DefaultConfig()
				cfg.X = id*100 + i
				cfg.HasPosition = true
				if err := SaveConfig(path, cfg); err != nil {
					t.Errorf("SaveConfig goroutine %d iter %d: %v", id, i, err)
					return
				}
			}
		}(g)
	}
	wg.Wait()

	loaded := LoadConfig(path)
	if !loaded.HasPosition {
		t.Fatalf("expected valid saved config after concurrent writes, got %+v", loaded)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".pet-") {
			t.Fatalf("leaked temp file after SaveConfig: %s", e.Name())
		}
	}
}

func TestShutdownIdempotentAndCoalescedAdjustRPC(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "control.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	var (
		mu      sync.Mutex
		volumes []float64
	)
	doneCh := make(chan struct{})
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var req struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
					Params map[string]any  `json:"params"`
				}
				if err := json.NewDecoder(c).Decode(&req); err != nil {
					return
				}
				if req.Method == "player.volume" {
					// Slight delay so rapid adjustments coalesce in-flight
					time.Sleep(15 * time.Millisecond)
					if v, ok := req.Params["volume"].(float64); ok {
						mu.Lock()
						volumes = append(volumes, v)
						isFinal := math.Abs(v-0.95) < 0.01
						mu.Unlock()
						if isFinal {
							select {
							case <-doneCh:
							default:
								close(doneCh)
							}
						}
					}
				}
				_ = json.NewEncoder(c).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result":  map[string]any{"ok": true},
				})
			}(conn)
		}
	}()

	model, err := puppet.ParseModel(embeddedRigJSON)
	if err != nil {
		t.Fatalf("ParseModel: %v", err)
	}
	cfgPath := filepath.Join(t.TempDir(), "pet.json")
	app, err := NewPetApp(DefaultConfig(), cfgPath, model, coreclient.New(sock), nil)
	if err != nil {
		t.Fatalf("NewPetApp: %v", err)
	}

	app.mu.Lock()
	app.core.online = true
	app.core.player.Volume = 0.50
	app.mu.Unlock()

	// Rapidly press '+' 9 times (0.50 -> 0.95)
	for i := 0; i < 9; i++ {
		app.adjustVolume(0.05)
	}

	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for coalesced volume RPC to reach 0.95")
	}

	mu.Lock()
	gotVols := append([]float64(nil), volumes...)
	mu.Unlock()
	if len(gotVols) == 0 || math.Abs(gotVols[len(gotVols)-1]-0.95) > 0.01 {
		t.Fatalf("expected final volume 0.95, got %v", gotVols)
	}
	for i := 1; i < len(gotVols); i++ {
		if gotVols[i] < gotVols[i-1] {
			t.Fatalf("out-of-order stale volume observed: %v", gotVols)
		}
	}

	// RequestStop + multiple Shutdown calls must be idempotent and race-free
	app.RequestStop()
	app.Shutdown()
	app.Shutdown()
}

func TestPollOnceStaleTrackLyricsNotCommitted(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "poll.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	inLyrics := make(chan struct{})
	releaseLyrics := make(chan struct{})
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var req struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if err := json.NewDecoder(c).Decode(&req); err != nil {
					return
				}
				var result any
				switch req.Method {
				case "core.info":
					result = coreclient.CoreInfo{Version: "1.0.0", PID: 1234}
				case "player.state":
					result = coreclient.PlayerState{
						State:      "paused",
						DurationMS: 180000,
						Current:    &coreclient.SongInfo{ID: "song-old", Title: "Old Song"},
					}
				case "settings.get":
					result = coreclient.SettingsState{CompDB: 1}
				case "lyrics.get", "library.lyrics.get":
					close(inLyrics)
					<-releaseLyrics
					result = coreclient.LyricsResult{SongID: "song-old", SyncedLRC: "[00:01.00]Stale Lyric"}
				case "library.tags.get":
					result = coreclient.TagsResult{SongID: "song-old", Found: true, Energy: "high"}
				default:
					result = map[string]any{}
				}
				_ = json.NewEncoder(c).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result":  result,
				})
			}(conn)
		}
	}()

	model, err := puppet.ParseModel(embeddedRigJSON)
	if err != nil {
		t.Fatalf("ParseModel: %v", err)
	}
	app, err := NewPetApp(DefaultConfig(), filepath.Join(t.TempDir(), "pet.json"), model, coreclient.New(sock), nil)
	if err != nil {
		t.Fatalf("NewPetApp: %v", err)
	}
	t.Cleanup(app.Shutdown)

	done := make(chan struct{})
	go func() {
		app.pollOnce()
		close(done)
	}()

	<-inLyrics
	// Simulate track changing while lyrics fetch is in-flight
	app.mu.Lock()
	app.core.songID = "song-new"
	app.mu.Unlock()
	close(releaseLyrics)
	<-done

	app.mu.Lock()
	gotID := app.core.songID
	gotLyrics := app.core.lyrics
	gotHasTag := app.core.hasTagEnergy
	app.mu.Unlock()
	if gotID != "song-new" || len(gotLyrics) != 0 || gotHasTag {
		t.Fatalf("stale lyrics/tags overwrote newer track: songID=%q lyrics=%v hasTag=%v", gotID, gotLyrics, gotHasTag)
	}
}

func TestBodyTapPokeMenuCloseNoAccidentalPokeDoubleClickAndRightClick(t *testing.T) {
	stepExpr := func(app *PetApp) string {
		var expr string
		for i := 0; i < 6; i++ {
			expr = app.animator.Step(0.03).Expression
		}
		return expr
	}

	// 1) Closing right-click menu by left-clicking body must NOT arm bodyTrack or trigger Poke.
	t.Run("closing_menu_does_not_poke", func(t *testing.T) {
		app := loadTestPetApp(t)
		tt := ui.NewTester(app.view, float32(petCanvasW), float32(petCanvasH))
		tt.Frame()

		_, _, petX, petY, petSize := app.windowDims()
		bodyPt := ui.Point{X: petX + petSize*0.5, Y: petY + petSize*0.72}

		app.openOrToggleMenuAt(0, 0)
		tt.Frame()
		if !app.menuOpen {
			t.Fatal("expected menu to be open")
		}

		tt.PressButton(bodyPt, 0, 1)
		tt.Advance(40 * time.Millisecond)
		tt.ReleaseButton(bodyPt, 0)
		tt.Frame()

		if app.menuOpen {
			t.Fatal("expected left-click on body to close menu")
		}
		if app.bodyTrack.active {
			t.Fatal("closing menu must not leave bodyTrack active")
		}
		if expr := stepExpr(app); expr == "surprised" {
			t.Fatalf("closing menu must not trigger Poke (expression=%q)", expr)
		}
	})

	// 2) Short left-tap on DragWindow body triggers Poke, while drag (>8px) does NOT.
	t.Run("body_light_tap_pokes_and_drag_does_not", func(t *testing.T) {
		app := loadTestPetApp(t)
		tt := ui.NewTester(app.view, float32(petCanvasW), float32(petCanvasH))
		tt.Frame()

		_, _, petX, petY, petSize := app.windowDims()
		bodyPt := ui.Point{X: petX + petSize*0.5, Y: petY + petSize*0.72}

		// Dragging >8px must NOT poke.
		tt.PressButton(bodyPt, 0, 1)
		tt.Advance(40 * time.Millisecond)
		tt.MoveTo(ui.Point{X: bodyPt.X + 20, Y: bodyPt.Y + 4})
		tt.ReleaseButton(ui.Point{X: bodyPt.X + 20, Y: bodyPt.Y + 4}, 0)
		tt.Frame()
		if expr := stepExpr(app); expr == "surprised" {
			t.Fatalf("dragging body >8px must not trigger Poke (expression=%q)", expr)
		}

		// Short tap (<8px, <400ms) on DragWindow body MUST trigger Poke.
		tt.PressButton(bodyPt, 0, 1)
		tt.Advance(60 * time.Millisecond)
		tt.ReleaseButton(ui.Point{X: bodyPt.X + 2, Y: bodyPt.Y + 1}, 0)
		tt.Frame()
		if expr := stepExpr(app); expr != "surprised" {
			t.Fatalf("expected short body tap to trigger Poke (surprised), got %q", expr)
		}
	})

	// 3) Double-click on DragWindow body launches TUI; right-click opens menu cleanly.
	t.Run("body_double_click_tui_and_right_click_menu", func(t *testing.T) {
		app := loadTestPetApp(t)
		tuiLaunched := 0
		menuOpened := 0
		app.onLaunchTUI = func() { tuiLaunched++ }
		app.onOpenMenu = func(_, _ float32) {
			menuOpened++
			app.menuOpen = true
		}

		tt := ui.NewTester(app.view, float32(petCanvasW), float32(petCanvasH))
		tt.Frame()

		_, _, petX, petY, petSize := app.windowDims()
		bodyPt := ui.Point{X: petX + petSize*0.5, Y: petY + petSize*0.72}

		// Double-click (clicks=2) triggers OnWindowDoubleClick -> launchTUI.
		tt.PressButton(bodyPt, 0, 2)
		tt.ReleaseButton(bodyPt, 0)
		tt.Frame()
		if tuiLaunched != 1 {
			t.Fatalf("expected double-click on body to launch TUI once, got %d", tuiLaunched)
		}

		// Right-click on DragWindow body still bubbles to root and opens menu on release.
		tt.RightClickAt(bodyPt)
		tt.Frame()
		if menuOpened != 1 {
			t.Fatalf("expected right-click on body to open menu once, got %d", menuOpened)
		}
	})
}

func TestStartupPositionReapplyGuard(t *testing.T) {
	app := loadTestPetApp(t)

	// Native Wayland / non-X11 backend must never re-apply SetPosition after map.
	t.Setenv("GDK_BACKEND", "wayland")
	if app.shouldReapplyStartupPosition(true) {
		t.Fatal("expected shouldReapplyStartupPosition=false on GDK_BACKEND=wayland")
	}

	t.Setenv("GDK_BACKEND", "")
	if app.shouldReapplyStartupPosition(true) {
		t.Fatal("expected shouldReapplyStartupPosition=false when GDK_BACKEND is unset")
	}

	// XWayland (GDK_BACKEND=x11) allows re-apply only while hasRestore && user has not dragged/moved.
	t.Setenv("GDK_BACKEND", "x11")
	if app.shouldReapplyStartupPosition(false) {
		t.Fatal("expected shouldReapplyStartupPosition=false when hasRestore=false")
	}
	if !app.shouldReapplyStartupPosition(true) {
		t.Fatal("expected shouldReapplyStartupPosition=true on GDK_BACKEND=x11 before user move")
	}

	// Once the user starts dragging/interacting with the pet body, never yank it back.
	_, _, petX, petY, petSize := app.windowDims()
	petRect := ui.Rect{X: petX, Y: petY, W: petSize, H: petSize}
	bodyRect := ui.Rect{X: petX, Y: petY + petSize*0.48, W: petSize, H: petSize * 0.52}
	app.observeBodyTap(ui.InputEvent{
		Kind:   ui.InputPointerDown,
		Button: 0,
		Clicks: 1,
		X:      bodyRect.X + bodyRect.W*0.5,
		Y:      bodyRect.Y + bodyRect.H*0.5,
	}, time.Now(), petRect, bodyRect)
	if app.shouldReapplyStartupPosition(true) {
		t.Fatal("expected shouldReapplyStartupPosition=false once user interacted/dragged pet")
	}
}
