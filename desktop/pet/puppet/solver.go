package puppet

import (
	"math"
	"slices"
	"sort"
)

// Pose holds the per-frame normalized driving parameters for the puppet solver.
type Pose struct {
	Expression  string // "default", "happy", "surprised", "sleepy"
	HeadYaw     float64
	HeadPitch   float64
	HeadRoll    float64
	BodyYaw     float64
	BodyPitch   float64
	BodyRoll    float64
	PupilX      float64
	PupilY      float64
	EyeBlinkL   float64
	EyeBlinkR   float64
	MouthOpen   float64
	MouthSmile  float64
	Breath      float64
	MusicActive float64
	HairSway    float64
	HaloSway    float64
}

// Param looks up a named scalar parameter from Pose.
func (p Pose) Param(name string) float64 {
	switch name {
	case "headYaw":
		return p.HeadYaw
	case "headPitch":
		return p.HeadPitch
	case "headRoll":
		return p.HeadRoll
	case "bodyYaw":
		return p.BodyYaw
	case "bodyPitch":
		return p.BodyPitch
	case "bodyRoll":
		return p.BodyRoll
	case "pupilX":
		return p.PupilX
	case "pupilY":
		return p.PupilY
	case "eyeBlinkL":
		return p.EyeBlinkL
	case "eyeBlinkR":
		return p.EyeBlinkR
	case "mouthOpen":
		return p.MouthOpen
	case "mouthSmile":
		return p.MouthSmile
	case "breath":
		return p.Breath
	case "musicActive":
		return p.MusicActive
	case "hairSway":
		return p.HairSway
	case "haloSway":
		return p.HaloSway
	default:
		return 0
	}
}

// FloatChannel drives a riseFade particle channel ("music" or "sleep").
type FloatChannel struct {
	Elapsed float64
	Alpha   float64
}

// FrameFX carries auxiliary continuous animation channels passed into the solver.
type FrameFX struct {
	Sleep      FloatChannel
	Music      FloatChannel
	BlushAlpha float64
	ExprSquash float64
}

// SolvedBone is the computed transform and opacity for one bone on a single frame.
type SolvedBone struct {
	BoneIndex  int
	BoneID     string
	World      Mat2D
	Pivot      [2]float64
	RotDeg     float64
	Opacity    float64
	HasOpacity bool
}

// SolvedPart describes the visibility and effective opacity of a single part.
type SolvedPart struct {
	Visible bool
	Opacity float64
}

type springState struct {
	init bool
	ax   float64
	ay   float64
	prot float64
	ox   float64
	oy   float64
	vx   float64
	vy   float64
	ang  float64
	vang float64
}

// Solver computes topological bone transforms, 2nd-order bone springs, riseFade particles,
// and part visibility for a Model.
type Solver struct {
	model   *Model
	topo    []int // indices into model.Bones in topological order
	ordered []int // indices into model.Bones sorted by zIndex (stable)
	byID    map[string]int
	springs map[int]*springState
	solved  []SolvedBone // indexed by bone index in model.Bones
}

// NewSolver initializes a bone hierarchy and spring solver for m.
func NewSolver(m *Model) *Solver {
	byID := make(map[string]int, len(m.Bones))
	for i, b := range m.Bones {
		byID[b.ID] = i
	}

	topo := make([]int, 0, len(m.Bones))
	seen := make([]bool, len(m.Bones))
	visiting := make([]bool, len(m.Bones))
	var visit func(idx int)
	visit = func(idx int) {
		if seen[idx] || visiting[idx] {
			return
		}
		visiting[idx] = true
		if p := m.Bones[idx].Parent; p != nil {
			if pIdx, ok := byID[*p]; ok {
				visit(pIdx)
			}
		}
		visiting[idx] = false
		seen[idx] = true
		topo = append(topo, idx)
	}
	for i := range m.Bones {
		visit(i)
	}

	ordered := make([]int, len(m.Bones))
	for i := range ordered {
		ordered[i] = i
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		return m.Bones[ordered[i]].ZIndex < m.Bones[ordered[j]].ZIndex
	})

	springs := make(map[int]*springState)
	for _, idx := range topo {
		if m.Bones[idx].Spring != nil {
			springs[idx] = &springState{}
		}
	}

	solved := make([]SolvedBone, len(m.Bones))
	for i := range solved {
		solved[i].World = Identity()
	}

	return &Solver{
		model:   m,
		topo:    topo,
		ordered: ordered,
		byID:    byID,
		springs: springs,
		solved:  solved,
	}
}

// Model returns the underlying rig model.
func (s *Solver) Model() *Model { return s.model }

// DrawOrder returns the indices of model.Bones sorted by ascending ZIndex.
func (s *Solver) DrawOrder() []int { return s.ordered }

// SolvedByIndex returns the latest solved state for bone index idx.
func (s *Solver) SolvedByIndex(idx int) SolvedBone { return s.solved[idx] }

// SolvedByID returns the latest solved state for a bone ID.
func (s *Solver) SolvedByID(id string) (SolvedBone, bool) {
	idx, ok := s.byID[id]
	if !ok {
		return SolvedBone{}, false
	}
	return s.solved[idx], true
}

// ResetSprings clears all secondary spring states to rest.
func (s *Solver) ResetSprings() {
	for _, st := range s.springs {
		*st = springState{}
	}
}

// Solve advances springs by dt seconds and solves every bone's world matrix & opacity.
func (s *Solver) Solve(pose Pose, dt float64, fx FrameFX) {
	if pose.Expression == "" {
		pose.Expression = "default"
	}

	for _, idx := range s.topo {
		b := &s.model.Bones[idx]
		pm := Identity()
		prot := 0.0
		if b.Parent != nil {
			if pIdx, ok := s.byID[*b.Parent]; ok {
				pm = s.solved[pIdx].World
				prot = s.solved[pIdx].RotDeg
			}
		}

		tx, ty, rot, sx, sy := 0.0, 0.0, 0.0, 1.0, 1.0
		for _, bind := range b.Bindings {
			v := pose.Param(bind.Param)*bind.Multiplier + bind.Offset
			if bind.Clamp != nil {
				v = Clamp(v, bind.Clamp[0], bind.Clamp[1])
			}
			switch bind.Property {
			case "tx":
				tx += v
			case "ty":
				ty += v
			case "rotation":
				rot += v
			case "scaleX":
				sx += v
			case "scaleY":
				sy += v
			}
		}

		if b.Depth != 0 {
			tx += pose.HeadYaw * b.Depth * 36.0
			ty += pose.HeadPitch * b.Depth * 22.0
		}

		// Smooth eyelid squash during expression swaps on overlay eyes.
		if fx.ExprSquash > 0.001 && (b.ID == "eye-left-overlay" || b.ID == "eye-right-overlay") {
			k := 0.82
			if pose.Expression == "sleepy" {
				k = 0.35
			}
			sy *= math.Max(0.14, 1.0-fx.ExprSquash*k)
		}

		px, py := b.Pivot[0], b.Pivot[1]
		boneOpacity := 1.0
		hasBoneOpacity := false

		if b.FloatAnim != nil && b.FloatAnim.Kind == "riseFade" {
			fa := b.FloatAnim
			ch := fx.Sleep
			if fa.Channel == "music" {
				ch = fx.Music
			}
			hasBoneOpacity = true
			if ch.Alpha > 0.005 {
				period := fa.Period
				if period <= 0 {
					period = 2.7
				}
				delay := fa.Phase * period
				localAge := ch.Elapsed - delay
				if localAge < 0 {
					boneOpacity = 0
				} else {
					u := math.Mod(localAge/period, 1.0)
					if u < 0 {
						u += 1.0
					}
					easeX := 1.0 - math.Pow(1.0-u, 2.2)
					easeY := math.Pow(u, 0.88)
					easeS := 1.0 - math.Pow(1.0-u, 1.8)

					ox, oy := px, py
					if fa.Origin != nil {
						ox, oy = fa.Origin[0], fa.Origin[1]
					}
					driftX := optFloat(fa.DriftX, 120.0)
					driftY := optFloat(fa.DriftY, -180.0)
					swayX := optFloat(fa.SwayX, 14.0)
					scaleFrom := optFloat(fa.ScaleFrom, 0.35)
					scaleTo := optFloat(fa.ScaleTo, 1.15)
					rotFrom := optFloat(fa.RotFrom, -10.0)
					rotTo := optFloat(fa.RotTo, 8.0)

					targetX := ox + driftX*easeX + math.Sin(u*math.Pi*2.1)*swayX
					targetY := oy + driftY*easeY
					tx += targetX - px
					ty += targetY - py

					sc := scaleFrom + (scaleTo-scaleFrom)*easeS
					sx *= sc
					sy *= sc
					rot += rotFrom + (rotTo-rotFrom)*u + math.Sin(u*math.Pi*2.1)*5.0

					fadeIn := Smoothstep(0.0, 0.16, u)
					fadeOut := 1.0 - Smoothstep(0.62, 1.0, u)
					boneOpacity = Clamp(fadeIn*fadeOut*0.96*ch.Alpha, 0, 1)
				}
			} else {
				boneOpacity = 0
			}
		}

		if b.OpacityParam != "" && !hasBoneOpacity {
			boneOpacity = Smoothstep(0.04, 0.82, pose.Param(b.OpacityParam))
			hasBoneOpacity = true
		}

		parentMat := pm
		if b.Rigid && b.Parent != nil {
			// Preserve exact world anchor position & rotation from parent while stripping
			// any inherited anisotropic scale (e.g. torso breath scaleX/scaleY) so rigid
			// bones (halo, notes, sleep Zs) stay 100% distortion-free.
			ax, ay := pm.Apply(px, py)
			parentMat = LocalMat(px, py, ax-px, ay-py, prot, 1.0, 1.0)
		}

		sox, soy, sang := 0.0, 0.0, 0.0
		if b.Spring != nil {
			pre := MatMul(parentMat, LocalMat(px, py, tx, ty, rot, math.Max(0.01, sx), math.Max(0.01, sy)))
			ax, ay := pre.Apply(px, py)
			st := s.springs[idx]
			stepSpring(st, b.Spring, ax, ay, prot, dt)
			sox, soy, sang = st.ox, st.oy, st.ang
		}

		world := MatMul(parentMat, LocalMat(px, py, tx+sox, ty+soy, rot+sang, math.Max(0.01, sx), math.Max(0.01, sy)))
		wpx, wpy := world.Apply(px, py)
		s.solved[idx] = SolvedBone{
			BoneIndex:  idx,
			BoneID:     b.ID,
			World:      world,
			Pivot:      [2]float64{wpx, wpy},
			RotDeg:     world.RotDeg(),
			Opacity:    boneOpacity,
			HasOpacity: hasBoneOpacity,
		}
	}
}

// EvalPart evaluates a part's effective visibility and opacity for the current solved frame.
func (s *Solver) EvalPart(boneIdx int, part *Part, pose Pose, fx FrameFX) SolvedPart {
	b := &s.model.Bones[boneIdx]
	sb := s.solved[boneIdx]

	vis := PartVisible(part.VisibleWhen, pose)
	partOp := 1.0
	if part.Opacity != nil {
		partOp = *part.Opacity
	}

	if b.FloatAnim != nil && b.FloatAnim.Kind == "riseFade" {
		vis = sb.Opacity > 0.005
		partOp = 1.0
	}

	if part.ID == "blush-left" || part.ID == "blush-right" {
		vis = fx.BlushAlpha > 0.005
		baseOp := 0.42
		if part.Opacity != nil {
			baseOp = *part.Opacity
		}
		partOp = baseOp * fx.BlushAlpha
	} else if sb.HasOpacity && part.Opacity != nil {
		partOp = 1.0
	}

	effOp := partOp
	if sb.HasOpacity {
		effOp *= sb.Opacity
	}
	if effOp <= 0.004 {
		vis = false
	}
	return SolvedPart{
		Visible: vis,
		Opacity: Clamp(effOp, 0, 1),
	}
}

// PartVisible evaluates VisibleWhen against pose.
func PartVisible(vw *VisibleWhen, pose Pose) bool {
	if vw == nil {
		return true
	}
	if len(vw.Expressions) > 0 && !slices.Contains(vw.Expressions, pose.Expression) {
		return false
	}
	if len(vw.ExcludeExpressions) > 0 && slices.Contains(vw.ExcludeExpressions, pose.Expression) {
		return false
	}
	if vw.MinParam != nil && pose.Param(vw.MinParam.Param) < vw.MinParam.Value {
		return false
	}
	if vw.MaxParam != nil && pose.Param(vw.MaxParam.Param) > vw.MaxParam.Value {
		return false
	}
	return true
}

func stepSpring(st *springState, cfg *SpringCfg, ax, ay, prot, dt float64) {
	if !st.init {
		st.init = true
		st.ax = ax
		st.ay = ay
		st.prot = prot
		return
	}
	dx := ax - st.ax
	dy := ay - st.ay
	dr := DeltaDeg(st.prot, prot)
	st.ax = ax
	st.ay = ay
	st.prot = prot
	if dt <= 0 || math.IsNaN(dt) {
		return
	}
	if dt > 0.1 {
		dt = 0.1
	}

	mass := optFloat(cfg.Mass, 1.0)
	if mass <= 1e-4 {
		mass = 1.0
	}
	k := cfg.Stiffness / mass
	d := cfg.Damping / mass
	af := optFloat(cfg.AngleFactor, 0.35)
	xf := optFloat(cfg.XFactor, 0.15)
	yf := optFloat(cfg.YFactor, 0.15)
	gf := optFloat(cfg.GravityFactor, 0.0)
	maxA := optFloat(cfg.MaxAngle, 28.0)
	maxO := optFloat(cfg.MaxOffset, 45.0)

	steps := int(math.Ceil(dt / (1.0 / 120.0)))
	if steps < 1 {
		steps = 1
	} else if steps > 32 {
		steps = 32
	}
	h := dt / float64(steps)
	sdx := dx / float64(steps)
	sdy := dy / float64(steps)
	sdr := dr / float64(steps)
	eqA := -gf * prot

	for i := 0; i < steps; i++ {
		st.ox -= xf * sdx
		st.oy -= yf * sdy
		st.ang += af*sdx - af*0.35*sdr

		st.vx += (-k*st.ox - d*st.vx) * h
		st.vy += (-k*st.oy - d*st.vy) * h
		st.vang += (-k*(st.ang-eqA) - d*st.vang) * h

		st.ox += st.vx * h
		st.oy += st.vy * h
		st.ang += st.vang * h

		if st.ang > maxA {
			st.ang = maxA
			if st.vang > 0 {
				st.vang = 0
			}
		} else if st.ang < -maxA {
			st.ang = -maxA
			if st.vang < 0 {
				st.vang = 0
			}
		}
		if maxO > 0 {
			r2 := st.ox*st.ox + st.oy*st.oy
			if r2 > maxO*maxO {
				sc := maxO / math.Sqrt(r2)
				st.ox *= sc
				st.oy *= sc
			}
		}
	}
}

func optFloat(ptr *float64, def float64) float64 {
	if ptr == nil {
		return def
	}
	return *ptr
}
