package main

import (
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestComputeMusicCardPositionMultiMonitorAndCorners(t *testing.T) {
	left := mygo.Display{
		ID:       1,
		Label:    "DP-1",
		Bounds:   mygo.Rectangle{X: 0, Y: 0, Width: 2560, Height: 1440},
		WorkArea: mygo.Rectangle{X: 0, Y: 36, Width: 2560, Height: 1404},
	}
	right := mygo.Display{
		ID:       2,
		Label:    "HDMI-A-2",
		Primary:  true,
		Bounds:   mygo.Rectangle{X: 2560, Y: 0, Width: 1920, Height: 1080},
		WorkArea: mygo.Rectangle{X: 2560, Y: 0, Width: 1920, Height: 1040},
	}
	noWorkArea := mygo.Display{
		ID:     3,
		Label:  "eDP-1",
		Bounds: mygo.Rectangle{X: 4480, Y: 0, Width: 1280, Height: 800},
	}
	displays := []mygo.Display{left, right, noWorkArea}

	// 1) Cursor on left monitor, all 4 corners
	cursorLeft := mygo.Point{X: 500, Y: 500}
	petOnRight := mygo.Rectangle{X: 3900, Y: 600, Width: 200, Height: 300}

	tlX, tlY := ComputeMusicCardPosition(displays, right, cursorLeft, petOnRight, MusicCardScreenCursor, MusicCardCornerTopLeft, cardWinW, cardWinH)
	if tlX != 0+cardEdgePadX || tlY != 36+cardEdgePadY {
		t.Fatalf("cursor top-left = (%d,%d), want (%d,%d)", tlX, tlY, cardEdgePadX, 36+cardEdgePadY)
	}
	trX, trY := ComputeMusicCardPosition(displays, right, cursorLeft, petOnRight, MusicCardScreenCursor, MusicCardCornerTopRight, cardWinW, cardWinH)
	if trX != 2560-cardWinW-cardEdgePadX || trY != 36+cardEdgePadY {
		t.Fatalf("cursor top-right = (%d,%d), want (%d,%d)", trX, trY, 2560-cardWinW-cardEdgePadX, 36+cardEdgePadY)
	}
	blX, blY := ComputeMusicCardPosition(displays, right, cursorLeft, petOnRight, MusicCardScreenCursor, MusicCardCornerBottomLeft, cardWinW, cardWinH)
	if blX != 0+cardEdgePadX || blY != 36+1404-cardWinH-cardEdgePadY {
		t.Fatalf("cursor bottom-left = (%d,%d), want (%d,%d)", blX, blY, cardEdgePadX, 36+1404-cardWinH-cardEdgePadY)
	}
	brX, brY := ComputeMusicCardPosition(displays, right, cursorLeft, petOnRight, MusicCardScreenCursor, MusicCardCornerBottomRight, cardWinW, cardWinH)
	if brX != 2560-cardWinW-cardEdgePadX || brY != 36+1404-cardWinH-cardEdgePadY {
		t.Fatalf("cursor bottom-right = (%d,%d), want (%d,%d)", brX, brY, 2560-cardWinW-cardEdgePadX, 36+1404-cardWinH-cardEdgePadY)
	}

	// 2) "primary" picks right display even when cursor is on left
	px, py := ComputeMusicCardPosition(displays, right, cursorLeft, mygo.Rectangle{X: 100, Y: 100, Width: 200, Height: 200}, MusicCardScreenPrimary, MusicCardCornerTopRight, cardWinW, cardWinH)
	if px != 2560+1920-cardWinW-cardEdgePadX || py != 0+cardEdgePadY {
		t.Fatalf("primary top-right = (%d,%d)", px, py)
	}

	// 3) "pet" picks display overlapping petRect
	petX, petY := ComputeMusicCardPosition(displays, left, cursorLeft, petOnRight, MusicCardScreenPet, MusicCardCornerBottomRight, cardWinW, cardWinH)
	if petX != 2560+1920-cardWinW-cardEdgePadX || petY != 1040-cardWinH-cardEdgePadY {
		t.Fatalf("pet bottom-right = (%d,%d)", petX, petY)
	}

	// 4) Named display (case-insensitive exact & substring) and Bounds fallback when WorkArea is empty
	nx, ny := ComputeMusicCardPosition(displays, right, cursorLeft, petOnRight, "dp-1", MusicCardCornerTopLeft, cardWinW, cardWinH)
	if nx != 0+cardEdgePadX || ny != 36+cardEdgePadY {
		t.Fatalf("named dp-1 = (%d,%d)", nx, ny)
	}
	subX, subY := ComputeMusicCardPosition(displays, right, cursorLeft, petOnRight, "hdmi", MusicCardCornerTopLeft, cardWinW, cardWinH)
	if subX != 2560+cardEdgePadX || subY != 0+cardEdgePadY {
		t.Fatalf("substring hdmi = (%d,%d)", subX, subY)
	}
	edpX, edpY := ComputeMusicCardPosition(displays, right, cursorLeft, petOnRight, "eDP-1", MusicCardCornerBottomLeft, cardWinW, cardWinH)
	if edpX != 4480+cardEdgePadX || edpY != 800-cardWinH-cardEdgePadY {
		t.Fatalf("eDP-1 Bounds fallback = (%d,%d)", edpX, edpY)
	}

	// 5) Unknown monitor label falls back to primary, then displays[0]
	fbX, fbY := ComputeMusicCardPosition(displays, right, cursorLeft, petOnRight, "VGA-99", MusicCardCornerTopLeft, cardWinW, cardWinH)
	if fbX != 2560+cardEdgePadX || fbY != 0+cardEdgePadY {
		t.Fatalf("unknown monitor fallback to primary = (%d,%d)", fbX, fbY)
	}
	fb0X, fb0Y := ComputeMusicCardPosition([]mygo.Display{left}, mygo.Display{}, cursorLeft, petOnRight, "VGA-99", MusicCardCornerTopLeft, cardWinW, cardWinH)
	if fb0X != 0+cardEdgePadX || fb0Y != 36+cardEdgePadY {
		t.Fatalf("fallback to displays[0] = (%d,%d)", fb0X, fb0Y)
	}
}

func TestMusicCardAnimationStateMachine(t *testing.T) {
	t.Run("slide_in_hold_slide_out_hidden", func(t *testing.T) {
		st := newMusicCardState()
		needShow := st.Show(MusicCardTrack{SongID: "s1", Title: "Song A", Artist: "Artist A"}, 2000, MusicCardCornerTopLeft, MusicCardHoverNone)
		if !needShow || st.phase != cardPhaseSlideIn {
			t.Fatalf("expected needShow=true and slideIn, got needShow=%v phase=%v", needShow, st.phase)
		}

		// Frame 0 anti-flash: alpha=0, offsetX=-cardSlideDist for left corner
		alpha, offX, _, _ := st.Visuals()
		if alpha != 0 || math.Abs(float64(offX+cardSlideDist)) > 0.01 {
			t.Fatalf("frame 0 visuals = (alpha=%.3f, offX=%.2f), want (0, %.2f)", alpha, offX, -cardSlideDist)
		}

		// Mid slideIn (150ms) -> alpha > 0.5 (cubic ease-out), negative offset moving toward 0
		vis, hidden := st.Step(150 * time.Millisecond)
		if !vis || hidden || st.phase != cardPhaseSlideIn {
			t.Fatalf("mid slideIn state: vis=%v hidden=%v phase=%v", vis, hidden, st.phase)
		}
		alpha, offX, _, _ = st.Visuals()
		if alpha <= 0.7 || alpha >= 0.95 || offX >= 0 {
			t.Fatalf("mid slideIn cubic ease-out unexpected: alpha=%.3f offX=%.2f", alpha, offX)
		}

		// Complete slideIn -> enters hold
		st.Step(150 * time.Millisecond)
		if st.phase != cardPhaseHold {
			t.Fatalf("expected hold phase after 300ms, got %v", st.phase)
		}
		alpha, offX, rem, _ := st.Visuals()
		if alpha != 1 || offX != 0 || rem < 0.99 {
			t.Fatalf("start of hold visuals = (alpha=%.2f, offX=%.2f, rem=%.2f)", alpha, offX, rem)
		}

		// Halfway through 2000ms hold -> rem ~ 0.5
		st.Step(1000 * time.Millisecond)
		_, _, rem, _ = st.Visuals()
		if math.Abs(float64(rem-0.5)) > 0.02 {
			t.Fatalf("mid hold remaining = %.3f, want ~0.5", rem)
		}

		// Expire hold -> enters slideOut
		st.Step(1000 * time.Millisecond)
		if st.phase != cardPhaseSlideOut {
			t.Fatalf("expected slideOut after hold, got %v", st.phase)
		}

		// Mid slideOut (130ms)
		vis, hidden = st.Step(130 * time.Millisecond)
		if !vis || hidden {
			t.Fatalf("mid slideOut expected visible, got vis=%v hidden=%v", vis, hidden)
		}

		// Complete slideOut -> hidden & justHidden=true
		vis, hidden = st.Step(130 * time.Millisecond)
		if vis || !hidden || st.phase != cardPhaseHidden {
			t.Fatalf("end of slideOut expected hidden+justHidden, got vis=%v hidden=%v phase=%v", vis, hidden, st.phase)
		}
	})

	t.Run("right_corner_slides_from_positive_x", func(t *testing.T) {
		st := newMusicCardState()
		st.Show(MusicCardTrack{SongID: "s1", Title: "Right"}, 2000, MusicCardCornerBottomRight, MusicCardHoverNone)
		_, offX, _, _ := st.Visuals()
		if math.Abs(float64(offX-cardSlideDist)) > 0.01 {
			t.Fatalf("right corner initial offsetX = %.2f, want +%.2f", offX, cardSlideDist)
		}
	})

	t.Run("hover_pause_freezes_hold_timer", func(t *testing.T) {
		st := newMusicCardState()
		st.Show(MusicCardTrack{SongID: "s1", Title: "Hold Me"}, 2000, MusicCardCornerTopLeft, MusicCardHoverPause)
		st.Step(300 * time.Millisecond) // enter hold
		st.Step(500 * time.Millisecond) // 1500ms left

		if dismissed := st.SetHovered(true); dismissed {
			t.Fatal("hover=pause must not dismiss")
		}
		if !st.HoldPaused() {
			t.Fatal("expected HoldPaused() == true")
		}
		// Advance 5 seconds while hovered -> hold timer MUST remain frozen!
		st.Step(5000 * time.Millisecond)
		if st.phase != cardPhaseHold {
			t.Fatalf("expected phase to remain hold while hover-paused, got %v", st.phase)
		}
		_, _, rem, _ := st.Visuals()
		if math.Abs(float64(rem-0.75)) > 0.02 {
			t.Fatalf("expected frozen remaining ~0.75, got %.3f", rem)
		}

		// Leave card -> countdown resumes and finishes after remaining 1500ms
		st.SetHovered(false)
		st.Step(1500 * time.Millisecond)
		if st.phase != cardPhaseSlideOut {
			t.Fatalf("expected slideOut after un-hovering and finishing 1500ms, got %v", st.phase)
		}
	})

	t.Run("hover_dismiss_immediately_slides_out", func(t *testing.T) {
		st := newMusicCardState()
		st.Show(MusicCardTrack{SongID: "s1", Title: "Dismiss Me"}, 4000, MusicCardCornerTopLeft, MusicCardHoverDismiss)
		st.Step(300 * time.Millisecond) // hold
		if dismissed := st.SetHovered(true); !dismissed {
			t.Fatal("expected hover=dismiss to return dismissed=true")
		}
		if st.phase != cardPhaseSlideOut {
			t.Fatalf("expected immediate transition to slideOut, got %v", st.phase)
		}
	})

	t.Run("rapid_track_swap_in_place_and_cover_update_preserves_timer", func(t *testing.T) {
		st := newMusicCardState()
		st.Show(MusicCardTrack{SongID: "s1", Title: "Track 1"}, 4000, MusicCardCornerTopLeft, MusicCardHoverNone)
		st.Step(300 * time.Millisecond)  // enter hold
		st.Step(2500 * time.Millisecond) // 2.5s elapsed into hold

		// Cover arrives for s1 -> updates CoverPath WITHOUT resetting hold timer!
		if !st.UpdateCover("s1", "/cache/s1.jpg") {
			t.Fatal("expected UpdateCover for active song s1 to return true")
		}
		if st.track.CoverPath != "/cache/s1.jpg" {
			t.Fatalf("CoverPath = %q, want /cache/s1.jpg", st.track.CoverPath)
		}
		if st.phaseElapsed != 2500*time.Millisecond {
			t.Fatalf("UpdateCover must NOT reset hold timer: got %v, want 2.5s", st.phaseElapsed)
		}
		// Mismatched songID ignored
		if st.UpdateCover("s-other", "/cache/other.jpg") {
			t.Fatal("UpdateCover for mismatched songID must return false")
		}

		// Rapid track swap while in hold -> stays visible (needShow=false), swaps in place with 140ms crossfade, resets hold timer!
		needShow := st.Show(MusicCardTrack{SongID: "s2", Title: "Track 2", Artist: "B"}, 4000, MusicCardCornerTopLeft, MusicCardHoverNone)
		if needShow {
			t.Fatal("rapid swap while visible must NOT retreat/re-show")
		}
		if st.phase != cardPhaseHold || st.phaseElapsed != 0 || st.track.SongID != "s2" || !st.swapping {
			t.Fatalf("unexpected state after rapid swap: phase=%v elapsed=%v song=%q swapping=%v", st.phase, st.phaseElapsed, st.track.SongID, st.swapping)
		}
		_, _, _, contentAlpha := st.Visuals()
		if contentAlpha >= 0.5 {
			t.Fatalf("expected fresh swap crossfade start contentAlpha < 0.5, got %.2f", contentAlpha)
		}
		st.Step(140 * time.Millisecond)
		_, _, _, contentAlpha = st.Visuals()
		if contentAlpha < 0.99 || st.swapping {
			t.Fatalf("expected swap crossfade complete after 140ms: alpha=%.2f swapping=%v", contentAlpha, st.swapping)
		}

		// Rapid track swap while mid-slideOut reverses cleanly back into slideIn without hiding
		st.Dismiss()
		st.Step(130 * time.Millisecond)
		if st.phase != cardPhaseSlideOut {
			t.Fatalf("expected slideOut, got %v", st.phase)
		}
		needShow = st.Show(MusicCardTrack{SongID: "s3", Title: "Track 3"}, 4000, MusicCardCornerTopLeft, MusicCardHoverNone)
		if needShow || st.phase != cardPhaseSlideIn {
			t.Fatalf("swap during slideOut should reverse to slideIn without hiding: needShow=%v phase=%v", needShow, st.phase)
		}
	})
}

func TestCardClickControllerOrthogonalDispatch(t *testing.T) {
	t.Run("zero_latency_when_double_click_is_none", func(t *testing.T) {
		var got []string
		ctrl := newCardClickController(40*time.Millisecond, func(action string) {
			got = append(got, action)
		})
		ctrl.HandleClick(1, MusicCardActionTogglePlay, MusicCardActionNone)
		// Must have fired synchronously with zero delay!
		if len(got) != 1 || got[0] != MusicCardActionTogglePlay {
			t.Fatalf("expected immediate toggle_play, got %v", got)
		}
	})

	t.Run("double_click_only_ignores_single_click", func(t *testing.T) {
		var got []string
		ctrl := newCardClickController(40*time.Millisecond, func(action string) {
			got = append(got, action)
		})
		ctrl.HandleClick(1, MusicCardActionNone, MusicCardActionNext)
		time.Sleep(60 * time.Millisecond)
		if len(got) != 0 {
			t.Fatalf("expected single click ignored when click==none, got %v", got)
		}
		ctrl.HandleClick(2, MusicCardActionNone, MusicCardActionNext)
		if len(got) != 1 || got[0] != MusicCardActionNext {
			t.Fatalf("expected double click to fire next, got %v", got)
		}
	})

	t.Run("both_configured_single_fires_after_window_double_cancels_single", func(t *testing.T) {
		var mu sync.Mutex
		var got []string
		done := make(chan string, 4)
		ctrl := newCardClickController(45*time.Millisecond, func(action string) {
			mu.Lock()
			got = append(got, action)
			mu.Unlock()
			done <- action
		})

		// 1) Single click alone fires after window
		ctrl.HandleClick(1, MusicCardActionTogglePlay, MusicCardActionNext)
		select {
		case act := <-done:
			t.Fatalf("single click fired too early before debounce window: %s", act)
		case <-time.After(15 * time.Millisecond):
		}
		select {
		case act := <-done:
			if act != MusicCardActionTogglePlay {
				t.Fatalf("single click fired %q, want toggle_play", act)
			}
		case <-time.After(120 * time.Millisecond):
			t.Fatal("timed out waiting for single click after debounce window")
		}

		// 2) Second click arriving inside window cancels single click and fires doubleClick ONCE
		ctrl.HandleClick(1, MusicCardActionTogglePlay, MusicCardActionNext)
		time.Sleep(15 * time.Millisecond)
		ctrl.HandleClick(2, MusicCardActionTogglePlay, MusicCardActionNext)
		select {
		case act := <-done:
			if act != MusicCardActionNext {
				t.Fatalf("double click fired %q, want next", act)
			}
		case <-time.After(50 * time.Millisecond):
			t.Fatal("expected immediate double click action")
		}
		// Ensure single click timer was canceled and never fires late
		select {
		case act := <-done:
			t.Fatalf("unexpected extra action after double click: %s", act)
		case <-time.After(80 * time.Millisecond):
		}

		// 3) Cancel() suppresses pending click
		ctrl.HandleClick(1, MusicCardActionTogglePlay, MusicCardActionNext)
		ctrl.Cancel()
		select {
		case act := <-done:
			t.Fatalf("canceled click should not fire: %s", act)
		case <-time.After(80 * time.Millisecond):
		}
	})
}

func TestConfigCardClickThrough(t *testing.T) {
	cfg := DefaultConfig()
	if !cfg.CardClickThrough() {
		t.Fatal("default config must be fully click-through")
	}

	c1 := cfg
	c1.MusicCardHover = MusicCardHoverPause
	if c1.CardClickThrough() {
		t.Fatal("hover=pause must disable full click-through")
	}

	c2 := cfg
	c2.MusicCardClick = MusicCardActionTogglePlay
	if c2.CardClickThrough() {
		t.Fatal("click=toggle_play must disable full click-through")
	}

	c3 := cfg
	c3.MusicCardDoubleClick = MusicCardActionNext
	if c3.CardClickThrough() {
		t.Fatal("double_click=next must disable full click-through")
	}

	// Soft-hidden card must ALWAYS remain fully click-through regardless of interactive settings.
	for _, tc := range []struct {
		name string
		cfg  Config
	}{
		{"default", cfg},
		{"hover_pause", c1},
		{"click_toggle", c2},
		{"double_click_next", c3},
	} {
		if !musicCardClickThroughForState(tc.cfg, false) {
			t.Fatalf("%s: soft-hidden card must force click-through", tc.name)
		}
		if musicCardClickThroughForState(tc.cfg, true) != tc.cfg.CardClickThrough() {
			t.Fatalf("%s: visible card click-through mismatch", tc.name)
		}
	}
}

func TestConfigureLinuxDisplayEnv(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux-only XWayland env guard")
	}
	t.Run("xwayland_sets_dri3_disable_when_unset", func(t *testing.T) {
		t.Setenv("WAYLAND_DISPLAY", "wayland-1")
		t.Setenv("GDK_BACKEND", "x11")
		t.Setenv("LIBGL_DRI3_DISABLE", "")
		_ = os.Unsetenv("LIBGL_DRI3_DISABLE")

		configureLinuxDisplayEnv()
		if got := os.Getenv("LIBGL_DRI3_DISABLE"); got != "1" {
			t.Fatalf("LIBGL_DRI3_DISABLE = %q, want 1", got)
		}
	})

	t.Run("respects_explicit_user_override", func(t *testing.T) {
		t.Setenv("WAYLAND_DISPLAY", "wayland-1")
		t.Setenv("GDK_BACKEND", "x11")
		t.Setenv("LIBGL_DRI3_DISABLE", "0")

		configureLinuxDisplayEnv()
		if got := os.Getenv("LIBGL_DRI3_DISABLE"); got != "0" {
			t.Fatalf("LIBGL_DRI3_DISABLE = %q, want 0", got)
		}
	})

	t.Run("noop_on_native_wayland", func(t *testing.T) {
		t.Setenv("WAYLAND_DISPLAY", "wayland-1")
		t.Setenv("GDK_BACKEND", "wayland")
		t.Setenv("LIBGL_DRI3_DISABLE", "")
		_ = os.Unsetenv("LIBGL_DRI3_DISABLE")

		configureLinuxDisplayEnv()
		if _, ok := os.LookupEnv("LIBGL_DRI3_DISABLE"); ok {
			t.Fatalf("expected LIBGL_DRI3_DISABLE to remain unset on native wayland")
		}
	})
}

func TestMusicCardRendererHeadlessAndCoverDecode(t *testing.T) {
	// Create synthetic PNG and JPEG covers to test stdlib decoding + cover cache
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "cover.png")
	jpgPath := filepath.Join(dir, "cover.jpg")
	srcImg := image.NewNRGBA(image.Rect(0, 0, 200, 160))
	for y := 0; y < 160; y++ {
		for x := 0; x < 200; x++ {
			srcImg.SetNRGBA(x, y, color.NRGBA{R: 70, G: 130, B: 230, A: 255})
		}
	}
	pf, err := os.Create(pngPath)
	if err != nil {
		t.Fatalf("create png: %v", err)
	}
	if err := png.Encode(pf, srcImg); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	_ = pf.Close()

	jf, err := os.Create(jpgPath)
	if err != nil {
		t.Fatalf("create jpg: %v", err)
	}
	if err := jpeg.Encode(jf, srcImg, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("encode jpg: %v", err)
	}
	_ = jf.Close()

	bmpPNG := decodeCoverBitmap(pngPath)
	if bmpPNG == nil {
		t.Fatal("decodeCoverBitmap failed for PNG")
	}
	bmpJPG := decodeCoverBitmap(jpgPath)
	if bmpJPG == nil {
		t.Fatal("decodeCoverBitmap failed for JPEG")
	}

	cases := []struct {
		name   string
		params MusicCardDrawParams
	}{
		{
			name: "left_corner_placeholder",
			params: MusicCardDrawParams{
				Track: MusicCardTrack{
					SongID: "s1",
					Title:  "这是一首标题非常非常长需要自动省略截断的 Galgame 背景音乐",
					Artist: "茶太",
					Album:  "CLANNAD Original Soundtrack",
					Badge:  "随机播放",
				},
				Corner:       MusicCardCornerTopLeft,
				Alpha:        1.0,
				ContentAlpha: 1.0,
				HoldRemain:   0.72,
			},
		},
		{
			name: "right_corner_with_cover_paused",
			params: MusicCardDrawParams{
				Track: MusicCardTrack{
					SongID: "s2",
					Title:  "Starlight Signal",
					Artist: "Zero Beat",
					Album:  "Night Drive",
				},
				Corner:       MusicCardCornerBottomRight,
				Cover:        bmpPNG,
				Alpha:        1.0,
				ContentAlpha: 1.0,
				HoldRemain:   0.45,
				HoldPaused:   true,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var renderer MusicCardRenderer
			var drawn ui.Rect
			tt := ui.NewTester(func() {
				ui.Current().Root().Style(s.Background(s.Transparent))
				ui.Box().Style(s.Width(float32(cardWinW)), s.Height(float32(cardWinH)), s.Background(s.Transparent)).Draw(func(p *ui.Painter, _ ui.Rect) {
					drawn = renderer.Draw(p, tc.params)
				})
			}, cardWinW, cardWinH)
			tt.Frame()

			if drawn.W != cardBodyW || drawn.H != cardBodyH {
				t.Fatalf("drawn rect = %+v, want %dx%d", drawn, cardBodyW, cardBodyH)
			}
			img := tt.Image()
			if px := img.RGBAAt(0, 0); px.A != 0 {
				t.Fatalf("expected transparent outer corner, got %v", px)
			}
			opaque := 0
			coral := 0
			for y := 0; y < img.Bounds().Dy(); y++ {
				for x := 0; x < img.Bounds().Dx(); x++ {
					px := img.RGBAAt(x, y)
					if px.A > 200 {
						opaque++
					}
					if px.A > 180 && px.R > 210 && px.G < 130 && px.B < 130 {
						coral++
					}
				}
			}
			if opaque < 18000 {
				t.Fatalf("expected solid obsidian card pixels (>18000), got %d", opaque)
			}
			if coral < 150 {
				t.Fatalf("expected Zero coral accent pixels (>150), got %d", coral)
			}
		})
	}
}

func TestMusicCardOverlayPointerDownClicksPreservedOnPointerUp(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MusicCardClick = MusicCardActionTogglePlay
	cfg.MusicCardDoubleClick = MusicCardActionNext

	var mu sync.Mutex
	var got []string
	ov := NewMusicCardOverlay(cfg, nil, func(action string) {
		mu.Lock()
		got = append(got, action)
		mu.Unlock()
	})
	defer ov.clicks.Cancel()
	ov.ShowTrack(MusicCardTrack{SongID: "s1", Title: "Demo"})

	// Preserve click counts from PointerPress when PointerRelease reports Clicks=0.
	if !ov.handlePointerInput(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: 1}) {
		t.Fatal("expected first pointer press handled")
	}
	if !ov.handlePointerInput(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Clicks: 0}) {
		t.Fatal("expected first pointer release handled")
	}
	if !ov.handlePointerInput(ui.PointerEvent{Kind: ui.PointerPress, Button: 0, Clicks: 2}) {
		t.Fatal("expected second pointer press handled")
	}
	if !ov.handlePointerInput(ui.PointerEvent{Kind: ui.PointerRelease, Button: 0, Clicks: 0}) {
		t.Fatal("expected second pointer release handled")
	}

	mu.Lock()
	if len(got) != 1 || got[0] != MusicCardActionNext {
		mu.Unlock()
		t.Fatalf("actions = %v, want [%s]", got, MusicCardActionNext)
	}
	mu.Unlock()

	// Closing overlay must suppress any late action callback.
	ov.Close()
	ov.dispatchAction(MusicCardActionTogglePlay)
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("expected closed overlay to suppress actions, got %v", got)
	}
}

func TestMusicCardWindowOptionsLayerAnchorAndDisableFocus(t *testing.T) {
	disp := mygo.Display{
		ID:       42,
		Label:    "DP-1",
		Primary:  true,
		Bounds:   mygo.Rectangle{X: 0, Y: 0, Width: 2560, Height: 1440},
		WorkArea: mygo.Rectangle{X: 0, Y: 0, Width: 2560, Height: 1400},
	}

	cases := []struct {
		corner      string
		wantAnchor  mygo.LayerAnchor
		wantMargins [4]int
	}{
		{MusicCardCornerTopLeft, mygo.AnchorTop | mygo.AnchorLeft, [4]int{cardEdgePadY, 0, 0, cardEdgePadX}},
		{MusicCardCornerTopRight, mygo.AnchorTop | mygo.AnchorRight, [4]int{cardEdgePadY, cardEdgePadX, 0, 0}},
		{MusicCardCornerBottomLeft, mygo.AnchorBottom | mygo.AnchorLeft, [4]int{0, 0, cardEdgePadY, cardEdgePadX}},
		{MusicCardCornerBottomRight, mygo.AnchorBottom | mygo.AnchorRight, [4]int{0, cardEdgePadX, cardEdgePadY, 0}},
	}
	for _, tc := range cases {
		cfg := DefaultConfig()
		cfg.MusicCardCorner = tc.corner
		opts := buildMusicCardWindowOptions(cfg, disp, true, mygo.Point{X: 10, Y: 20}, true, nil)
		if !opts.DisableFocus {
			t.Fatalf("%s: expected DisableFocus=true", tc.corner)
		}
		if opts.LayerAnchor != tc.wantAnchor {
			t.Fatalf("%s: LayerAnchor = %v, want %v", tc.corner, opts.LayerAnchor, tc.wantAnchor)
		}
		if opts.LayerExclusiveZone == nil || *opts.LayerExclusiveZone != 0 {
			t.Fatalf("%s: expected LayerExclusiveZone=0, got %v", tc.corner, opts.LayerExclusiveZone)
		}
		if opts.LayerMargins != tc.wantMargins {
			t.Fatalf("%s: LayerMargins = %v, want %v", tc.corner, opts.LayerMargins, tc.wantMargins)
		}
		if opts.LayerDisplayID == nil || *opts.LayerDisplayID != 42 {
			t.Fatalf("%s: expected LayerDisplayID=42, got %v", tc.corner, opts.LayerDisplayID)
		}
	}
}

func TestMusicCardOverlayRebuildStateResetAndViewMount(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MusicCardClick = MusicCardActionTogglePlay
	ov := NewMusicCardOverlay(cfg, nil, nil)
	defer ov.Close()

	// Mount initial view at winGen=1 while hidden.
	ov.mu.Lock()
	ov.winGen = 1
	ov.pressActive = true
	ov.pressClicks = 2
	ov.shownOnce = true
	v := true
	ov.lastClickThru = &v
	ov.lastInputKey = "card"
	ov.mu.Unlock()

	tt1 := ui.NewTester(func() { ov.viewForGen(1) }, cardWinW, cardWinH)
	tt1.Frame()

	ov.mu.Lock()
	if !ov.rootEl.Valid() || ov.cursorSig == nil {
		ov.mu.Unlock()
		t.Fatal("expected viewForGen(1) to bind rootEl and cursorSig")
	}
	// Simulate corner rebuild resetting UI state and advancing winGen to 2.
	ov.winGen = 2
	ov.resetWindowUIStateLocked()
	if ov.rootEl.Valid() || ov.cursorSig != nil || ov.pressActive || ov.pressClicks != 0 || ov.shownOnce || ov.lastClickThru != nil || ov.lastInputKey != "" {
		ov.mu.Unlock()
		t.Fatalf("resetWindowUIStateLocked left stale state: rootValid=%v cursorSig=%v press=%v clicks=%d shown=%v clickThru=%v inputKey=%q",
			ov.rootEl.Valid(), ov.cursorSig != nil, ov.pressActive, ov.pressClicks, ov.shownOnce, ov.lastClickThru, ov.lastInputKey)
	}
	ov.mu.Unlock()

	// A late/stale mount from winGen=1 must NOT clobber winGen=2 state.
	ttStale := ui.NewTester(func() { ov.viewForGen(1) }, cardWinW, cardWinH)
	ttStale.Frame()
	ov.mu.Lock()
	if ov.rootEl.Valid() || ov.cursorSig != nil {
		ov.mu.Unlock()
		t.Fatal("stale viewForGen(1) must not overwrite state after winGen advanced to 2")
	}
	ov.mu.Unlock()

	// Show track before newWin's view mounts, then mount viewForGen(2):
	// view must bind fresh rootEl/cursorSig and paint the visible card on frame.
	ov.ShowTrack(MusicCardTrack{SongID: "s-rebuild", Title: "Rebuilt Corner", Artist: "Zero Beat"})
	tt2 := ui.NewTester(func() { ov.viewForGen(2) }, cardWinW, cardWinH)
	tt2.Advance(200 * time.Millisecond)

	ov.mu.Lock()
	rootValid := ov.rootEl.Valid()
	curSig := ov.cursorSig
	ov.mu.Unlock()
	if !rootValid || curSig == nil || curSig.Get() != s.CursorPointer {
		t.Fatalf("expected fresh mount at winGen=2 with pointer cursor, rootValid=%v curSig=%v", rootValid, curSig)
	}

	img := tt2.Image()
	opaque := 0
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			if img.RGBAAt(x, y).A > 150 {
				opaque++
			}
		}
	}
	if opaque < 10000 {
		t.Fatalf("expected visible painted card after rebuilding & mounting view, got %d opaque pixels", opaque)
	}
}
