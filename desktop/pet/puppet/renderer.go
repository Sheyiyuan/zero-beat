package puppet

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type compiledPart struct {
	spec         *Part
	cmds         []PathCmd
	path         *ui.Path
	hasFillColor bool
	fillColor    s.Color
	hasFillGrad  bool
	fillGrad     ui.LinearGradient
	hasStroke    bool
	strokeColor  s.Color
	strokeWidth  float32
}

type compiledBone struct {
	parts []compiledPart
}

// Renderer compiles a Model's vector parts into cached native mygo/ui paths and
// renders every frame with hardware-accelerated Painter transforms.
type Renderer struct {
	model     *Model
	bones     []compiledBone // indexed by model.Bones index
	builtSize float64
	viewScale float64
}

// NewRenderer parses and caches all vector primitives in m for native mygo/ui drawing.
func NewRenderer(m *Model) (*Renderer, error) {
	grads := make(map[string]LinearGradientDef)
	if m.Defs != nil {
		for _, g := range m.Defs.LinearGradients {
			grads[g.ID] = g
		}
	}

	bones := make([]compiledBone, len(m.Bones))
	for bi := range m.Bones {
		b := &m.Bones[bi]
		cb := compiledBone{
			parts: make([]compiledPart, 0, len(b.Parts)),
		}
		for pi := range b.Parts {
			part := &b.Parts[pi]
			cmds, err := BuildPartCommands(*part)
			if err != nil {
				return nil, fmt.Errorf("puppet: bone %q part %q: %w", b.ID, part.ID, err)
			}
			minX, minY, maxX, maxY, _ := CommandsBounds(cmds)
			cp := compiledPart{
				spec: part,
				cmds: cmds,
			}
			if fill := strings.TrimSpace(part.Fill); fill != "" && !strings.EqualFold(fill, "none") {
				if strings.HasPrefix(fill, "url(#") && strings.HasSuffix(fill, ")") {
					gid := fill[len("url(#") : len(fill)-1]
					if gdef, found := grads[gid]; found {
						cp.fillGrad = MapSVGLinearGradient(gdef, minX, minY, maxX, maxY)
						cp.hasFillGrad = true
					}
				} else if col, ok := ParseHexColor(fill); ok {
					cp.fillColor = col
					cp.hasFillColor = true
				}
			}
			if stroke := strings.TrimSpace(part.Stroke); stroke != "" && !strings.EqualFold(stroke, "none") && part.StrokeWidth > 0 {
				if col, ok := ParseHexColor(stroke); ok {
					cp.strokeColor = col
					cp.hasStroke = true
				}
			}
			cb.parts = append(cb.parts, cp)
		}
		bones[bi] = cb
	}

	r := &Renderer{
		model: m,
		bones: bones,
	}
	r.ensureScale(168)
	return r, nil
}

// PrepareSize pre-builds cached display-resolution *ui.Path masks for petSize so
// an upcoming smooth scale animation can downscale crisp paths without per-frame rebuilds.
func (r *Renderer) PrepareSize(petSize float64) {
	r.ensureScale(petSize)
}

// BuiltSize returns the current cached path build size in DIPs.
func (r *Renderer) BuiltSize() float64 {
	return r.builtSize
}

// ensureScale rebuilds the cached display-resolution *ui.Path masks only when petSize changes.
func (r *Renderer) ensureScale(petSize float64) {
	if petSize <= 1 {
		petSize = 168
	}
	if math.Abs(r.builtSize-petSize) < 0.25 {
		return
	}
	vbW := r.model.ViewBox[2]
	vbH := r.model.ViewBox[3]
	if vbW <= 0 {
		vbW = 1024
	}
	if vbH <= 0 {
		vbH = 1024
	}
	scale := math.Min(petSize/vbW, petSize/vbH)
	r.builtSize = petSize
	r.viewScale = scale

	for bi := range r.bones {
		for pi := range r.bones[bi].parts {
			cp := &r.bones[bi].parts[pi]
			cp.path = CommandsToUIPath(cp.cmds, scale, cp.spec.FillRule, cp.spec.StrokeLinecap, cp.spec.StrokeLinejoin)
			if cp.hasStroke {
				sw := float32(cp.spec.StrokeWidth * scale)
				if sw < 0.75 {
					sw = 0.75
				}
				cp.strokeWidth = sw
			}
		}
	}
}

const (
	squishAnchorX = 504.0
	squishAnchorY = 980.0
)

// BoneRenderMatrix computes the final 1024-rig-space affine matrix for a solved bone
// under whole-body jelly squash-and-stretch.
// Soft bones (!b.Rigid) receive the full jelly scale(sx, sy) + hopRigY anchored at (504, 980).
// Rigid bones (b.Rigid: halo, note-*, sleep-z-*) NEVER squash or stretch; they only ride
// a pure rigid translation tracking the anchor displacement at their solved world pivot.
func BoneRenderMatrix(b *Bone, sb SolvedBone, sx, sy, hopRigY float64) Mat2D {
	if sx <= 0 {
		sx = 1
	}
	if sy <= 0 {
		sy = 1
	}
	if math.Abs(sx-1) <= 1e-5 && math.Abs(sy-1) <= 1e-5 && math.Abs(hopRigY) <= 1e-5 {
		return sb.World
	}
	if !b.Rigid {
		jelly := LocalMat(squishAnchorX, squishAnchorY, 0, hopRigY, 0, sx, sy)
		return MatMul(jelly, sb.World)
	}

	px, py := sb.Pivot[0], sb.Pivot[1]
	isAirborneParticle := b.FloatAnim != nil || strings.HasPrefix(b.ID, "note-") || strings.HasPrefix(b.ID, "sleep-z-")
	var dx, dy float64
	if isAirborneParticle {
		dx = (px - squishAnchorX) * (sx - 1.0) * 0.4
		dy = (py-squishAnchorY)*(sy-1.0)*0.45 + hopRigY*0.5
	} else {
		dx = (px - squishAnchorX) * (sx - 1.0)
		dy = (py-squishAnchorY)*(sy-1.0) + hopRigY
	}
	out := sb.World
	out[4] += dx
	out[5] += dy
	return out
}

// Draw renders the solved puppet inside dst (a square region in DIPs) with per-bone jelly
// squash/stretch for soft bones and crisp distortion-free rigid tracking for rigid bones.
func (r *Renderer) Draw(p *ui.Painter, dst ui.Rect, solver *Solver, frame FrameState) {
	r.DrawSmooth(p, dst, solver, frame, false)
}

// DrawSmooth renders the solved puppet inside dst. When animating is true, it scales the
// cached vector paths directly on the GPU without rebuilding *ui.Path masks every frame,
// keeping resize transitions smooth at 60 FPS.
func (r *Renderer) DrawSmooth(p *ui.Painter, dst ui.Rect, solver *Solver, frame FrameState, animating bool) {
	size := float64(math.Min(float64(dst.W), float64(dst.H)))
	if size <= 1 {
		return
	}
	if !animating || r.builtSize <= 1 || r.viewScale <= 1e-6 {
		r.ensureScale(size)
	}

	vbW := r.model.ViewBox[2]
	vbH := r.model.ViewBox[3]
	if vbW <= 0 {
		vbW = 1024
	}
	if vbH <= 0 {
		vbH = 1024
	}
	dispScale := math.Min(size/vbW, size/vbH)
	ratio := 1.0
	if r.viewScale > 1e-6 {
		ratio = dispScale / r.viewScale
	}

	baseX := dst.X + float32(-r.model.ViewBox[0]*dispScale)
	baseY := dst.Y + float32(-r.model.ViewBox[1]*dispScale)

	sx := frame.SquishSX
	sy := frame.SquishSY
	if sx <= 0 {
		sx = 1
	}
	if sy <= 0 {
		sy = 1
	}
	hopDIP := frame.HopY * (size / 168.0)
	hopRigY := 0.0
	if dispScale > 1e-6 {
		hopRigY = hopDIP / dispScale
	}

	for _, boneIdx := range solver.DrawOrder() {
		cb := &r.bones[boneIdx]
		if len(cb.parts) == 0 {
			continue
		}
		sb := solver.SolvedByIndex(boneIdx)
		if sb.HasOpacity && sb.Opacity <= 0.004 {
			continue
		}

		rigMat := BoneRenderMatrix(&r.model.Bones[boneIdx], sb, sx, sy, hopRigY)
		dispMat := Mat2D{
			rigMat[0] * ratio,
			rigMat[1] * ratio,
			rigMat[2] * ratio,
			rigMat[3] * ratio,
			rigMat[4]*dispScale + float64(baseX),
			rigMat[5]*dispScale + float64(baseY),
		}
		tf, ok := dispMat.ToUITransform()
		if !ok {
			continue
		}

		p.Transform(tf, func() {
			for pi := range cb.parts {
				cp := &cb.parts[pi]
				sp := solver.EvalPart(boneIdx, cp.spec, frame.Pose, frame.FX)
				if !sp.Visible || sp.Opacity <= 0.004 {
					continue
				}
				alpha := float32(sp.Opacity)
				if cp.hasFillGrad {
					g := scaleGradientAlpha(cp.fillGrad, alpha)
					p.FillPathGradient(cp.path, g)
				} else if cp.hasFillColor {
					p.FillPath(cp.path, cp.fillColor.Alpha(alpha))
				}
				if cp.hasStroke {
					p.StrokePath(cp.path, cp.strokeWidth, cp.strokeColor.Alpha(alpha))
				}
			}
		})
	}
}

// MapSVGLinearGradient maps an SVG linearGradient (userSpaceOnUse or objectBoundingBox)
// onto a part's axis-aligned bounding box [minX..maxX, minY..maxY], matching ui.Painter's
// CSS linear-gradient angle and bounding-box projection.
func MapSVGLinearGradient(g LinearGradientDef, minX, minY, maxX, maxY float64) ui.LinearGradient {
	dx := g.X2 - g.X1
	dy := g.Y2 - g.Y1
	if math.Hypot(dx, dy) < 1e-6 {
		dx, dy = 0, 1
	}
	// CSS angle: 0deg = up (0,-1), 90deg = right (1,0), 180deg = down (0,1).
	angleRad := math.Atan2(dx, -dy)
	angleDeg := angleRad * 180.0 / math.Pi
	if angleDeg < 0 {
		angleDeg += 360.0
	}

	stops := make([]ui.GradientStop, 0, len(g.Stops))
	if strings.EqualFold(g.GradientUnits, "objectBoundingBox") || (maxX-minX < 1e-5 && maxY-minY < 1e-5) {
		for _, st := range g.Stops {
			col, _ := ParseHexColor(st.Color)
			if st.Opacity != nil {
				col = col.Alpha(float32(Clamp(*st.Opacity, 0, 1)))
			}
			stops = append(stops, ui.GradientStop{Color: col, At: float32(Clamp(st.Offset, 0, 1))})
		}
		return finalizeLinearGradient(float32(angleDeg), stops)
	}

	// Project SVG userSpaceOnUse gradient endpoints onto ui.Painter's CSS gradient axis across the path bbox.
	ux, uy := math.Sin(angleRad), -math.Cos(angleRad)
	w, h := maxX-minX, maxY-minY
	cx, cy := minX+w*0.5, minY+h*0.5
	half := (math.Abs(w*ux) + math.Abs(h*uy)) * 0.5
	if half < 1e-5 {
		half = 1.0
	}
	cssX0, cssY0 := cx-ux*half, cy-uy*half
	cssLen := 2.0 * half

	// Evaluate SVG stop positions along the CSS gradient line [0..1].
	// For each stop in SVG space at point P_i = (x1 + t*dx, y1 + t*dy), its normalized position
	// along the CSS line is dot(P_i - cssP0, u) / cssLen.
	type mappedStop struct {
		pos float64
		col s.Color
	}
	mapped := make([]mappedStop, 0, len(g.Stops))
	for _, st := range g.Stops {
		col, _ := ParseHexColor(st.Color)
		if st.Opacity != nil {
			col = col.Alpha(float32(Clamp(*st.Opacity, 0, 1)))
		}
		px := g.X1 + st.Offset*dx
		py := g.Y1 + st.Offset*dy
		pos := ((px-cssX0)*ux + (py-cssY0)*uy) / cssLen
		mapped = append(mapped, mappedStop{pos: pos, col: col})
	}

	if len(mapped) == 0 {
		return ui.LinearGradient{Angle: float32(angleDeg), From: s.Transparent, To: s.Transparent}
	}

	// Sample exact interpolated colors at 0 and 1 if stops extend beyond [0, 1] so colors match SVG pad mode.
	sampleAt := func(p float64) s.Color {
		if p <= mapped[0].pos {
			return mapped[0].col
		}
		last := mapped[len(mapped)-1]
		if p >= last.pos {
			return last.col
		}
		for i := 0; i < len(mapped)-1; i++ {
			a, b := mapped[i], mapped[i+1]
			if p >= a.pos && p <= b.pos {
				span := b.pos - a.pos
				if span < 1e-6 {
					return b.col
				}
				return a.col.Mix(b.col, float32((p-a.pos)/span))
			}
		}
		return last.col
	}

	stops = append(stops, ui.GradientStop{Color: sampleAt(0), At: 0})
	for _, ms := range mapped {
		if ms.pos > 0.001 && ms.pos < 0.999 {
			stops = append(stops, ui.GradientStop{Color: ms.col, At: float32(ms.pos)})
		}
	}
	stops = append(stops, ui.GradientStop{Color: sampleAt(1), At: 1})
	return finalizeLinearGradient(float32(angleDeg), stops)
}

func finalizeLinearGradient(angle float32, stops []ui.GradientStop) ui.LinearGradient {
	if len(stops) == 0 {
		return ui.LinearGradient{Angle: angle}
	}
	if len(stops) == 1 {
		return ui.LinearGradient{Angle: angle, From: stops[0].Color, To: stops[0].Color}
	}
	return ui.LinearGradient{
		Angle: angle,
		From:  stops[0].Color,
		To:    stops[len(stops)-1].Color,
		Stops: stops,
	}
}

func scaleGradientAlpha(g ui.LinearGradient, alpha float32) ui.LinearGradient {
	if alpha >= 0.999 {
		return g
	}
	out := g
	out.From = g.From.Alpha(alpha)
	out.To = g.To.Alpha(alpha)
	if len(g.Stops) > 0 {
		stops := make([]ui.GradientStop, len(g.Stops))
		for i, st := range g.Stops {
			stops[i] = ui.GradientStop{Color: st.Color.Alpha(alpha), At: st.At}
		}
		out.Stops = stops
	}
	return out
}
