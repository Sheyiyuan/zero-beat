package puppet

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func loadCanonicalZero(t *testing.T) *Model {
	t.Helper()
	path := filepath.Join("..", "assets", "zero.puppet.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read zero.puppet.json: %v", err)
	}
	m, err := ParseModel(data)
	if err != nil {
		t.Fatalf("ParseModel: %v", err)
	}
	return m
}

func TestLoadCanonicalModel(t *testing.T) {
	m := loadCanonicalZero(t)
	if m.ID != "zero" || m.Name != "Zero" {
		t.Fatalf("unexpected model identity: id=%q name=%q", m.ID, m.Name)
	}
	if len(m.Bones) != 28 {
		t.Fatalf("got %d bones, want 28", len(m.Bones))
	}
	if m.Defs == nil || len(m.Defs.LinearGradients) == 0 {
		t.Fatal("expected linearGradients defs")
	}
}

func TestMat2DAndQRTransformDecomposition(t *testing.T) {
	// Compose a non-trivial parent-child chain with non-uniform scale + rotation -> introduces shear!
	parent := LocalMat(504, 750, 12, -8, 14.5, 1.06, 0.92)
	child := LocalMat(401, 616, -6, 9, -22.0, 0.85, 1.18)
	world := MatMul(parent, child)

	tf, ok := world.ToUITransform()
	if !ok {
		t.Fatal("expected invertible matrix to decompose")
	}

	// Render a single point via ui.NewTester? Even better: verify algebraically by checking
	// that Scaling * Skewing * Rotation * Translation matches world on test points!
	// Also test ui.NewTester doesn't panic with tf.
	a, b, c, d, e, f := world[0], world[1], world[2], world[3], world[4], world[5]
	sx := math.Hypot(a, b)
	rot := math.Atan2(b, a)
	cosT, sinT := math.Cos(rot), math.Sin(rot)
	k := c*cosT + d*sinT
	sy := -c*sinT + d*cosT
	shear := k / sy

	// Reconstruct M = T * R * SkewX * S
	// SkewX * S = [[sx, shear*sy], [0, sy]] = [[sx, k], [0, sy]]
	ra := cosT * sx
	rb := sinT * sx
	rc := cosT*k - sinT*sy
	rd := sinT*k + cosT*sy
	reconstructed := Mat2D{ra, rb, rc, rd, e, f}

	pts := [][2]float64{{0, 0}, {100, 200}, {401, 616}, {900, 120}}
	for _, pt := range pts {
		x1, y1 := world.Apply(pt[0], pt[1])
		x2, y2 := reconstructed.Apply(pt[0], pt[1])
		if math.Abs(x1-x2) > 1e-6 || math.Abs(y1-y2) > 1e-6 {
			t.Fatalf("point %v mismatch: world=(%.6f,%.6f) recon=(%.6f,%.6f)", pt, x1, y1, x2, y2)
		}
	}
	if math.Abs(shear) < 1e-4 {
		t.Fatalf("expected non-zero shear in test matrix, got %v", shear)
	}

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(100), s.Height(100)).Draw(func(p *ui.Painter, _ ui.Rect) {
			p.Transform(tf, func() {
				p.Fill(ui.Rect{X: 0, Y: 0, W: 10, H: 10}, s.RGB(255, 0, 0), 0)
			})
		})
	}, 100, 100)
	tt.Frame()
}

func TestSolverHierarchyParallaxAndSprings(t *testing.T) {
	m := loadCanonicalZero(t)
	s := NewSolver(m)

	// Base rest frame
	s.Solve(Pose{Expression: "default"}, 1.0/60.0, FrameFX{})
	restEye, ok := s.SolvedByID("eye-left-open")
	if !ok {
		t.Fatal("missing eye-left-open bone")
	}

	// Head yaw right -> depth parallax should shift positive-depth eye right and negative-depth back hair left relative to head
	s.Solve(Pose{Expression: "default", HeadYaw: 1.0, HeadPitch: 0.5}, 1.0/60.0, FrameFX{})
	shiftedEye, _ := s.SolvedByID("eye-left-open")
	if shiftedEye.Pivot[0] <= restEye.Pivot[0]+10 {
		t.Fatalf("expected eye-left-open to shift right with headYaw=1, rest=%.2f shifted=%.2f", restEye.Pivot[0], shiftedEye.Pivot[0])
	}

	// Excite spring bone (ear-left) via sudden head movement, then let settle
	s.ResetSprings()
	s.Solve(Pose{Expression: "default", HeadYaw: 0}, 1.0/60.0, FrameFX{})
	s.Solve(Pose{Expression: "default", HeadYaw: 1.0, HeadRoll: 0.8}, 1.0/60.0, FrameFX{})
	earIdx := s.byID["ear-left"]
	st := s.springs[earIdx]
	if st == nil {
		t.Fatal("expected spring state on ear-left")
	}
	if math.Abs(st.ang) < 0.01 && math.Abs(st.ox) < 0.01 {
		t.Fatalf("expected spring excitation after sudden head move, got ox=%.4f ang=%.4f", st.ox, st.ang)
	}
	// Step 3 seconds at rest -> spring must converge cleanly without NaN/explosion
	for i := 0; i < 180; i++ {
		s.Solve(Pose{Expression: "default", HeadYaw: 1.0, HeadRoll: 0.8}, 1.0/60.0, FrameFX{})
	}
	if math.IsNaN(st.ox) || math.IsNaN(st.ang) || math.Abs(st.ox) > 1.0 {
		t.Fatalf("spring failed to settle cleanly: ox=%.4f oy=%.4f ang=%.4f", st.ox, st.oy, st.ang)
	}
}

func TestRiseFadeMusicAndSleepChannels(t *testing.T) {
	m := loadCanonicalZero(t)
	s := NewSolver(m)

	// Music channel at elapsed=0.1s: note-left-1 (phase=0) is visible, note-right-2 (phase=0.75, delay=1.5s) must NOT pop in mid-air!
	fx := FrameFX{
		Music: FloatChannel{Elapsed: 0.15, Alpha: 1.0},
		Sleep: FloatChannel{Elapsed: 0.15, Alpha: 1.0},
	}
	s.Solve(Pose{Expression: "default", MusicActive: 1.0}, 1.0/60.0, fx)

	n1, _ := s.SolvedByID("note-left-1")
	n4, _ := s.SolvedByID("note-right-2")
	if n1.Opacity <= 0.1 {
		t.Fatalf("expected note-left-1 visible at elapsed=0.15, got opacity=%.3f", n1.Opacity)
	}
	if n4.Opacity != 0 {
		t.Fatalf("expected note-right-2 hidden before phase delay (zero mid-air pop-in), got opacity=%.3f", n4.Opacity)
	}

	z1, _ := s.SolvedByID("sleep-z-1")
	z3, _ := s.SolvedByID("sleep-z-3")
	if z1.Opacity <= 0.1 {
		t.Fatalf("expected sleep-z-1 visible at elapsed=0.15, got opacity=%.3f", z1.Opacity)
	}
	if z3.Opacity != 0 {
		t.Fatalf("expected sleep-z-3 hidden before phase delay, got opacity=%.3f", z3.Opacity)
	}

	// At elapsed=2.0s all 4 music notes and all 3 sleep Zs have entered their riseFade cycle
	fx.Music.Elapsed = 2.0
	fx.Sleep.Elapsed = 2.0
	s.Solve(Pose{Expression: "sleepy", MusicActive: 1.0}, 1.0/60.0, fx)
	n4Later, _ := s.SolvedByID("note-right-2")
	if n4Later.Opacity <= 0.2 {
		t.Fatalf("expected note-right-2 visible at elapsed=2.0, got opacity=%.3f", n4Later.Opacity)
	}
}

func TestAnimatorStagesVibesAndGestures(t *testing.T) {
	a := NewAnimator(5.0) // 5s idle -> sleep
	a.SyncPlayback(false, false)
	var f FrameState
	for i := 0; i < 30; i++ {
		f = a.Step(1.0 / 30.0)
	}
	if a.Stage() != StageSleep || f.Expression != "sleepy" {
		t.Fatalf("offline core should be sleepy, got stage=%s expr=%s", a.Stage(), f.Expression)
	}

	// Come online paused -> awake idle
	a.SyncPlayback(true, false)
	for i := 0; i < 20; i++ {
		f = a.Step(1.0 / 30.0)
	}
	if a.Stage() != StageIdle || f.Expression != "default" {
		t.Fatalf("online paused should be awake idle/default, got stage=%s expr=%s", a.Stage(), f.Expression)
	}

	// Wait 6s idle -> auto sleep
	for i := 0; i < 180; i++ {
		f = a.Step(1.0 / 30.0)
	}
	if a.Stage() != StageSleep || f.Expression != "sleepy" {
		t.Fatalf("expected auto sleep after idle timeout, got stage=%s expr=%s", a.Stage(), f.Expression)
	}

	// Head pat wakes back to idle + happy + squish + blush!
	a.StartHeadPress()
	maxSquishSX := 1.0
	for i := 0; i < 20; i++ {
		f = a.Step(1.0 / 30.0)
		if f.SquishSX > maxSquishSX {
			maxSquishSX = f.SquishSX
		}
	}
	if a.Stage() != StageIdle || f.Expression != "happy" || f.FX.BlushAlpha < 0.5 || maxSquishSX < 1.05 {
		t.Fatalf("head pat failed: stage=%s expr=%s blush=%.2f maxSX=%.3f", a.Stage(), f.Expression, f.FX.BlushAlpha, maxSquishSX)
	}
	a.EndHeadPress()

	// Poke -> surprised
	a.TriggerPoke()
	for i := 0; i < 12; i++ {
		f = a.Step(1.0 / 30.0)
	}
	if f.Expression != "surprised" {
		t.Fatalf("poke should trigger surprised expression, got %q", f.Expression)
	}

	// Compare 3 vibe modes while playing: rock must have dramatically larger jelly squish than soft!
	measureMaxSquish := func(vibe VibeMode) float64 {
		an := NewAnimator(20)
		an.SyncPlayback(true, true)
		an.SetVibe(vibe)
		maxDelta := 0.0
		for i := 0; i < 90; i++ {
			st := an.Step(1.0 / 30.0)
			if i >= 30 {
				d := math.Abs(st.SquishSX - 1.0)
				if d > maxDelta {
					maxDelta = d
				}
			}
		}
		return maxDelta
	}
	softSq := measureMaxSquish(VibeSoft)
	popSq := measureMaxSquish(VibePop)
	rockSq := measureMaxSquish(VibeRock)
	if !(softSq < popSq && popSq < rockSq && rockSq > 0.06) {
		t.Fatalf("expected squish hierarchy soft < pop < rock (>0.06), got soft=%.4f pop=%.4f rock=%.4f", softSq, popSq, rockSq)
	}
}

func TestSVGPathAndGradientMapping(t *testing.T) {
	cmds, err := ParseSVGPath("M 10 20 l 30 0 h 10 v 20 Q 60 60 40 80 t -20 10 C 10 90 0 80 0 60 s 5 -20 10 -40 Z")
	if err != nil {
		t.Fatalf("ParseSVGPath failed: %v", err)
	}
	if len(cmds) < 9 {
		t.Fatalf("expected >= 9 path commands, got %d", len(cmds))
	}
	minX, minY, maxX, maxY, ok := CommandsBounds(cmds)
	if !ok || minX > 0 || maxX < 50 || minY > 20 || maxY < 80 {
		t.Fatalf("unexpected bounds: (%.1f,%.1f)-(%.1f,%.1f) ok=%v", minX, minY, maxX, maxY, ok)
	}

	// Test vertical userSpaceOnUse gradient mapping (zb-face: y 430->795)
	g := MapSVGLinearGradient(LinearGradientDef{
		ID:            "zb-face",
		X1:            504,
		Y1:            430,
		X2:            504,
		Y2:            795,
		GradientUnits: "userSpaceOnUse",
		Stops: []GradientStop{
			{Offset: 0, Color: "#fee0cf"},
			{Offset: 1, Color: "#fddbc8"},
		},
	}, 314, 426, 694, 794)
	if math.Abs(float64(g.Angle-180)) > 0.5 {
		t.Fatalf("expected vertical top-to-bottom CSS angle ~180deg, got %.2f", g.Angle)
	}
	if len(g.Stops) < 2 {
		t.Fatalf("expected mapped gradient stops, got %d", len(g.Stops))
	}

	// Test diagonal gradient (zb-gold: (477,845)->(531,925))
	gDiag := MapSVGLinearGradient(LinearGradientDef{
		ID:            "zb-gold",
		X1:            477,
		Y1:            845,
		X2:            531,
		Y2:            925,
		GradientUnits: "userSpaceOnUse",
		Stops: []GradientStop{
			{Offset: 0, Color: "#f0b756"},
			{Offset: 1, Color: "#df9b3c"},
		},
	}, 476, 847, 530, 920)
	if gDiag.Angle < 135 || gDiag.Angle > 160 {
		t.Fatalf("expected diagonal down-right CSS angle ~146deg, got %.2f", gDiag.Angle)
	}
}

func TestNativeUIRendererDrawsZeroHeadlessly(t *testing.T) {
	m := loadCanonicalZero(t)
	solver := NewSolver(m)
	anim := NewAnimator(20)
	anim.SyncPlayback(true, true)
	anim.SetVibe(VibePop)
	renderer, err := NewRenderer(m)
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}

	var frame FrameState
	for i := 0; i < 10; i++ {
		frame = anim.Step(1.0 / 30.0)
	}
	solver.Solve(frame.Pose, 1.0/30.0, frame.FX)

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(s.Transparent))
		ui.Box().Style(s.Width(168), s.Height(168), s.Background(s.Transparent)).Draw(func(p *ui.Painter, r ui.Rect) {
			renderer.Draw(p, r, solver, frame)
		})
	}, 168, 168)
	tt.Frame()

	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil rendered image")
	}
	opaquePixels := 0
	redEyeOrHaloPixels := 0
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			px := img.RGBAAt(x, y)
			if px.A > 200 {
				opaquePixels++
			}
			if px.A > 180 && px.R > 210 && px.G < 120 && px.B < 120 {
				redEyeOrHaloPixels++
			}
		}
	}
	if opaquePixels < 3500 {
		t.Fatalf("expected Zero puppet silhouette (>3500 opaque pixels in 168x168), got %d", opaquePixels)
	}
	if redEyeOrHaloPixels < 150 {
		t.Fatalf("expected Zero's red capsule eyes/halo/brooch pixels (>150), got %d", redEyeOrHaloPixels)
	}
	// Verify corners remain transparent (alpha == 0)
	corner := img.RGBAAt(2, 2)
	if corner != (color.RGBA{}) {
		t.Fatalf("expected transparent corner pixel (0,0,0,0), got %v", corner)
	}
}

func TestDecoupledHeadAndHairSwayFrequency(t *testing.T) {
	countCrossings := func(vibe VibeMode, durationSec float64) (headCross, hairCross int, maxHead, maxHair float64) {
		a := NewAnimator(20)
		a.SyncPlayback(true, true)
		a.SetVibe(vibe)
		dt := 1.0 / 60.0
		// Warm up so energy and sBeatAmp settle
		for i := 0; i < 120; i++ {
			a.Step(dt)
		}
		var prevHead, prevHair float64
		steps := int(durationSec / dt)
		for i := 0; i < steps; i++ {
			f := a.Step(dt)
			hr := f.Pose.HeadRoll
			hs := f.Pose.HairSway
			if math.Abs(hr) > maxHead {
				maxHead = math.Abs(hr)
			}
			if math.Abs(hs) > maxHair {
				maxHair = math.Abs(hs)
			}
			if i > 0 {
				if (prevHead < 0 && hr >= 0) || (prevHead > 0 && hr <= 0) {
					headCross++
				}
				if (prevHair < 0 && hs >= 0) || (prevHair > 0 && hs <= 0) {
					hairCross++
				}
			}
			prevHead = hr
			prevHair = hs
		}
		return
	}

	for _, tc := range []struct {
		vibe VibeMode
		dur  float64
	}{
		{VibePop, 8.0},
		{VibeRock, 8.0},
		{VibeSoft, 14.0},
	} {
		headCross, hairCross, maxHead, maxHair := countCrossings(tc.vibe, tc.dur)
		if headCross < 4 || hairCross < 8 {
			t.Fatalf("vibe=%s: expected sustained oscillation, got headCross=%d hairCross=%d", tc.vibe, headCross, hairCross)
		}
		ratio := float64(hairCross) / float64(headCross)
		if math.Abs(ratio-2.0) > 0.25 {
			t.Fatalf("vibe=%s: expected hairSway frequency ~2x headRoll (half-speed head), got hairCross=%d headCross=%d ratio=%.3f", tc.vibe, hairCross, headCross, ratio)
		}
		if maxHair < 0.4 || maxHead < 0.10 {
			t.Fatalf("vibe=%s: expected clear sway amplitude, got maxHair=%.3f maxHead=%.3f", tc.vibe, maxHair, maxHead)
		}
	}

	// Verify solver wires hairSway and haloSway bindings onto hair/bangs/halo bones
	m := loadCanonicalZero(t)
	s := NewSolver(m)
	s.Solve(Pose{Expression: "default"}, 1.0/60.0, FrameFX{})
	restHairL, _ := s.SolvedByID("hair-back-left")
	restHalo, _ := s.SolvedByID("halo")

	s.ResetSprings()
	s.Solve(Pose{Expression: "default", HairSway: 1.0, HaloSway: 1.0}, 1.0/60.0, FrameFX{})
	swayedHairL, _ := s.SolvedByID("hair-back-left")
	swayedHalo, _ := s.SolvedByID("halo")
	if math.Abs(swayedHairL.RotDeg-restHairL.RotDeg) < 5.0 {
		t.Fatalf("expected hair-back-left rotation driven by hairSway=1.0, rest=%.2f swayed=%.2f", restHairL.RotDeg, swayedHairL.RotDeg)
	}
	if math.Abs(swayedHalo.RotDeg-restHalo.RotDeg) < 2.5 || math.Abs(swayedHalo.Pivot[0]-restHalo.Pivot[0]) < 4.0 {
		t.Fatalf("expected halo rotation/tx driven by haloSway=1.0, rest=(rot=%.2f,x=%.2f) swayed=(rot=%.2f,x=%.2f)",
			restHalo.RotDeg, restHalo.Pivot[0], swayedHalo.RotDeg, swayedHalo.Pivot[0])
	}
}

func TestRigidHaloAndParticlesSquishExemption(t *testing.T) {
	m := loadCanonicalZero(t)
	boneByID := make(map[string]*Bone, len(m.Bones))
	for i := range m.Bones {
		boneByID[m.Bones[i].ID] = &m.Bones[i]
	}

	haloBone := boneByID["halo"]
	if haloBone == nil {
		t.Fatal("missing halo bone")
	}
	if !haloBone.Rigid {
		t.Fatal("expected halo bone to have Rigid == true")
	}
	for _, b := range haloBone.Bindings {
		if b.Property == "scaleX" || b.Property == "scaleY" {
			t.Fatalf("expected halo bone to have zero scaleX/scaleY deformation bindings, found %+v", b)
		}
	}

	for _, id := range []string{"note-left-1", "note-right-1", "note-left-2", "note-right-2", "sleep-z-1", "sleep-z-2", "sleep-z-3"} {
		b := boneByID[id]
		if b == nil || !b.Rigid {
			t.Fatalf("expected airborne particle bone %q to exist and have Rigid == true", id)
		}
	}

	s := NewSolver(m)
	pose := Pose{
		Expression:  "happy",
		Breath:      0.9,
		HeadRoll:    0.22,
		HeadYaw:     0.18,
		HaloSway:    0.55,
		HairSway:    0.75,
		MusicActive: 1.0,
	}
	fx := FrameFX{
		Music:      FloatChannel{Elapsed: 0.9, Alpha: 1.0},
		BlushAlpha: 1.0,
	}
	s.Solve(pose, 1.0/60.0, fx)

	const (
		heavySX = 1.12
		heavySY = 0.84
	)

	// 1. Halo: 100% rigid isotropic scale (aspect ratio = 1.0 within 1e-4), zero shear, translates downward with head
	sbHalo, _ := s.SolvedByID("halo")
	restHaloMat := BoneRenderMatrix(haloBone, sbHalo, 1.0, 1.0, 0)
	squishedHaloMat := BoneRenderMatrix(haloBone, sbHalo, heavySX, heavySY, 0)

	col0 := math.Hypot(squishedHaloMat[0], squishedHaloMat[1])
	col1 := math.Hypot(squishedHaloMat[2], squishedHaloMat[3])
	dot := squishedHaloMat[0]*squishedHaloMat[2] + squishedHaloMat[1]*squishedHaloMat[3]
	aspect := col0 / col1
	if math.Abs(col0-1.0) > 1e-4 || math.Abs(col1-1.0) > 1e-4 || math.Abs(aspect-1.0) > 1e-4 || math.Abs(dot) > 1e-4 {
		t.Fatalf("halo must preserve crisp rigid isotropic scale under heavy squish: col0=%.6f col1=%.6f aspect=%.6f dot=%.6f",
			col0, col1, aspect, dot)
	}
	_, restY := restHaloMat.Apply(haloBone.Pivot[0], haloBone.Pivot[1])
	_, squishedY := squishedHaloMat.Apply(haloBone.Pivot[0], haloBone.Pivot[1])
	wantDY := (sbHalo.Pivot[1] - squishAnchorY) * (heavySY - 1.0)
	if squishedY <= restY+80 || math.Abs((squishedY-restY)-wantDY) > 1e-4 {
		t.Fatalf("halo should translate downward with squished crown: dy=%.3f want=%.3f", squishedY-restY, wantDY)
	}

	// 2. Airborne note: isotropic scale preserved, buoyant reduced translation follow
	noteBone := boneByID["note-left-1"]
	sbNote, _ := s.SolvedByID("note-left-1")
	squishedNoteMat := BoneRenderMatrix(noteBone, sbNote, heavySX, heavySY, 0)
	nCol0 := math.Hypot(squishedNoteMat[0], squishedNoteMat[1])
	nCol1 := math.Hypot(squishedNoteMat[2], squishedNoteMat[3])
	nDot := squishedNoteMat[0]*squishedNoteMat[2] + squishedNoteMat[1]*squishedNoteMat[3]
	if math.Abs(nCol0/nCol1-1.0) > 1e-4 || math.Abs(nDot) > 1e-4 {
		t.Fatalf("note-left-1 must stay isotropic under heavy squish: col0=%.6f col1=%.6f dot=%.6f", nCol0, nCol1, nDot)
	}

	// 3. Soft face bone: MUST receive full jelly squash-and-stretch deformation
	faceBone := boneByID["face"]
	sbFace, _ := s.SolvedByID("face")
	squishedFaceMat := BoneRenderMatrix(faceBone, sbFace, heavySX, heavySY, 0)
	fCol0 := math.Hypot(squishedFaceMat[0], squishedFaceMat[1])
	fCol1 := math.Hypot(squishedFaceMat[2], squishedFaceMat[3])
	if fCol0/fCol1 < 1.25 {
		t.Fatalf("face bone should deform with jelly squish (ratio ~1.33), got col0=%.4f col1=%.4f ratio=%.4f", fCol0, fCol1, fCol0/fCol1)
	}
}

func TestRigidHaloTwoPanelVisualVerify(t *testing.T) {
	m := loadCanonicalZero(t)
	renderer, err := NewRenderer(m)
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}

	// Left panel: normal playing pose with decoupled head/hair sway + floating notes
	solverL := NewSolver(m)
	animL := NewAnimator(20)
	animL.SyncPlayback(true, true)
	animL.SetVibe(VibePop)
	var frameL FrameState
	// Advance until hairSway is strongly deflected while headRoll is gentler (decoupled sway moment)
	for i := 0; i < 142; i++ {
		frameL = animL.Step(1.0 / 60.0)
	}
	frameL.SquishSX = 1.0
	frameL.SquishSY = 1.0
	frameL.HopY = 0
	frameL.Pose.MusicActive = 1.0
	frameL.FX.Music = FloatChannel{Elapsed: 1.05, Alpha: 1.0}
	solverL.Solve(frameL.Pose, 1.0/60.0, frameL.FX)

	// Right panel: maximum head-pat / rock Q-bounce squish (squish = 1.05)
	const maxSquish = 1.05
	solverR := NewSolver(m)
	frameR := frameL
	frameR.Expression = "happy"
	frameR.Pose.Expression = "happy"
	frameR.Pose.HeadPitch = 0.22
	frameR.Pose.BodyPitch = 0.16
	frameR.Pose.HeadRoll = 0.12
	frameR.Pose.HairSway = -0.82
	frameR.Pose.HaloSway = 0.20
	frameR.FX.BlushAlpha = 1.0
	frameR.FX.Music = FloatChannel{Elapsed: 1.05, Alpha: 1.0}
	frameR.SquishSX = 1.0 + maxSquish*0.095
	frameR.SquishSY = 1.0 - maxSquish*0.125
	frameR.HopY = 0
	solverR.Solve(frameR.Pose, 1.0/60.0, frameR.FX)

	const (
		panelSize = 300
		gap       = 24
		pad       = 24
		headerH   = 44
		totalW    = pad*2 + panelSize*2 + gap
		totalH    = pad*2 + headerH + panelSize
	)

	bg := s.RGB(238, 234, 229)
	cardBG := s.RGB(250, 248, 245)
	borderCol := s.RGB(214, 208, 201)
	labelCol := s.RGB(48, 46, 52)
	subCol := s.RGB(115, 110, 118)
	guideCol := s.RGBA(240, 72, 78, 0.22)

	leftRect := ui.Rect{X: float32(pad), Y: float32(pad + headerH), W: float32(panelSize), H: float32(panelSize)}
	rightRect := ui.Rect{X: float32(pad + panelSize + gap), Y: float32(pad + headerH), W: float32(panelSize), H: float32(panelSize)}

	drawLabel := func(p *ui.Painter, text string, x, y, w float32, size float32, weight int, col s.Color) {
		lay := ui.ShapeRichTextWith(
			[]ui.Span{{Text: text}},
			s.Of(s.FontSize(size), s.FontWeight(s.Weight(weight))),
			ui.TextShape{Width: w, Align: s.Center},
		)
		p.Text(lay, x, y, col)
	}

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(bg))
		ui.Box().Style(s.Width(float32(totalW)), s.Height(float32(totalH)), s.Background(bg)).Draw(func(p *ui.Painter, _ ui.Rect) {
			// Panel cards
			for _, card := range []ui.Rect{leftRect, rightRect} {
				p.Fill(card, cardBG, 16)
				p.Border(card, borderCol, 1, 16)
				// Bottom anchor reference line (980/1024)
				ay := card.Y + card.H*(980.0/1024.0)
				p.Fill(ui.Rect{X: card.X + 20, Y: ay, W: card.W - 40, H: 1}, guideCol, 0)
			}

			// Titles
			drawLabel(p, "Playing (Head 0.5x / Hair 1.0x)", leftRect.X, float32(pad)+2, leftRect.W, 13, 600, labelCol)
			drawLabel(p, "SX=1.000  SY=1.000  |  Rigid Halo & Notes", leftRect.X, float32(pad)+21, leftRect.W, 11, 400, subCol)
			drawLabel(p, "Max Squish (squish=1.05 Head-Pat / Rock)", rightRect.X, float32(pad)+2, rightRect.W, 13, 600, labelCol)
			drawLabel(p, "SX=1.100  SY=0.869  |  Halo Stays Rigid!", rightRect.X, float32(pad)+21, rightRect.W, 11, 400, subCol)

			renderer.Draw(p, leftRect, solverL, frameL)
			renderer.Draw(p, rightRect, solverR, frameR)
		})
	}, totalW, totalH)
	tt.Frame()

	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil rendered comparison image")
	}

	if outPath := os.Getenv("ZERO_PET_RIGID_VERIFY_OUT"); outPath != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			t.Fatalf("mkdir output dir: %v", err)
		}
		f, err := os.Create(outPath)
		if err != nil {
			t.Fatalf("create output png: %v", err)
		}
		if err := png.Encode(f, image.Image(img)); err != nil {
			_ = f.Close()
			t.Fatalf("encode output png: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("close output png: %v", err)
		}
	}
}

func TestPuppetSafetyGuards(t *testing.T) {
	// 1) Clamp returns lo on NaN
	if got := Clamp(math.NaN(), -5, 10); got != -5 {
		t.Fatalf("Clamp(NaN, -5, 10) = %v, want -5", got)
	}

	// 2) Mat2D.ToUITransform rejects non-finite translation components
	if _, ok := (Mat2D{1, 0, 0, 1, math.NaN(), 0}).ToUITransform(); ok {
		t.Fatal("expected NaN translation e to fail ToUITransform")
	}
	if _, ok := (Mat2D{1, 0, 0, 1, 0, math.Inf(1)}).ToUITransform(); ok {
		t.Fatal("expected +Inf translation f to fail ToUITransform")
	}

	// 3) Malformed SVG path with trailing numbers after Z returns an error without infinite looping
	if _, err := ParseSVGPath("M 0 0 Z 10 10"); err == nil {
		t.Fatal("expected error for malformed path data after Z")
	}

	// 4) Cyclic parent chain in NewSolver must not recurse infinitely and must solve finitely
	aID, bID := "a", "b"
	cyclic := &Model{
		ID:      "cyclic",
		ViewBox: [4]float64{0, 0, 100, 100},
		Bones: []Bone{
			{ID: aID, Parent: &bID, Pivot: [2]float64{10, 10}, Spring: &SpringCfg{Stiffness: 180, Damping: 12}},
			{ID: bID, Parent: &aID, Pivot: [2]float64{20, 20}},
		},
	}
	solver := NewSolver(cyclic)
	solver.Solve(Pose{Expression: "default"}, 1.0/60.0, FrameFX{})
	// 5) Huge dt in stepSpring must clamp safely without NaN/Inf explosion
	solver.Solve(Pose{Expression: "default", HeadYaw: 1.0}, 10.0, FrameFX{})
	sbA, ok := solver.SolvedByID(aID)
	if !ok || math.IsNaN(sbA.World[4]) || math.IsInf(sbA.World[4], 0) {
		t.Fatalf("cyclic/large-dt solved bone a invalid: ok=%v sb=%+v", ok, sbA)
	}
}
