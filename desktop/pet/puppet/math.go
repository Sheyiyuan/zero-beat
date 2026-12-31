package puppet

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// Mat2D is a 2D affine transformation matrix in SVG column-major order:
//
//	[ a  c  e ]   [ m[0]  m[2]  m[4] ]
//	[ b  d  f ] = [ m[1]  m[3]  m[5] ]
//	[ 0  0  1 ]   [   0     0     1  ]
type Mat2D [6]float64

// Identity returns the identity 2D affine matrix.
func Identity() Mat2D {
	return Mat2D{1, 0, 0, 1, 0, 0}
}

// MatMul returns a * b.
func MatMul(a, b Mat2D) Mat2D {
	return Mat2D{
		a[0]*b[0] + a[2]*b[1],
		a[1]*b[0] + a[3]*b[1],
		a[0]*b[2] + a[2]*b[3],
		a[1]*b[2] + a[3]*b[3],
		a[0]*b[4] + a[2]*b[5] + a[4],
		a[1]*b[4] + a[3]*b[5] + a[5],
	}
}

// LocalMat constructs a pivot-anchored local transform matrix:
// translate(px+tx, py+ty) * rotate(rotDeg) * scale(sx, sy) * translate(-px, -py).
func LocalMat(px, py, tx, ty, rotDeg, sx, sy float64) Mat2D {
	rad := rotDeg * math.Pi / 180.0
	c, s := math.Cos(rad), math.Sin(rad)
	a := c * sx
	b := s * sx
	cc := -s * sy
	d := c * sy
	return Mat2D{
		a, b, cc, d,
		px + tx - (a*px + cc*py),
		py + ty - (b*px + d*py),
	}
}

// Apply transforms a 2D point (x, y) by m.
func (m Mat2D) Apply(x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

// RotDeg returns the matrix's primary axis rotation in degrees.
func (m Mat2D) RotDeg() float64 {
	return math.Atan2(m[1], m[0]) * 180.0 / math.Pi
}

// ScaleTranslation returns a copy of m whose translation components (e, f) are scaled by s.
// When local geometry is pre-scaled by s, applying ScaleTranslation(s) yields s * m(x, y).
func (m Mat2D) ScaleTranslation(s float64) Mat2D {
	return Mat2D{m[0], m[1], m[2], m[3], m[4] * s, m[5] * s}
}

// ToUITransform decomposes an invertible 2D affine matrix into an exact ui.Transform
// via QR decomposition: Scaling(sx, sy) -> Skewing(skewXDeg, 0) -> Rotation(rotDeg) -> Translation(e, f).
func (m Mat2D) ToUITransform() (ui.Transform, bool) {
	a, b, c, d, e, f := m[0], m[1], m[2], m[3], m[4], m[5]
	if math.IsNaN(e) || math.IsInf(e, 0) || math.IsNaN(f) || math.IsInf(f, 0) {
		return ui.Transform{}, false
	}
	sx := math.Hypot(a, b)
	if sx < 1e-6 || math.IsNaN(sx) || math.IsInf(sx, 0) {
		return ui.Transform{}, false
	}
	cosT := a / sx
	sinT := b / sx
	rotDeg := math.Atan2(b, a) * 180.0 / math.Pi
	k := c*cosT + d*sinT
	sy := -c*sinT + d*cosT
	if math.Abs(sy) < 1e-6 || math.IsNaN(sy) || math.IsInf(sy, 0) || math.IsNaN(k) || math.IsInf(k, 0) {
		return ui.Transform{}, false
	}

	var t ui.Transform
	hasT := false
	apply := func(next ui.Transform) {
		if !hasT {
			t = next
			hasT = true
		} else {
			t = t.Then(next)
		}
	}

	if math.Abs(sx-1) > 1e-5 || math.Abs(sy-1) > 1e-5 {
		apply(ui.Scaling(float32(sx), float32(sy)))
	}
	shear := k / sy
	if math.Abs(shear) > 1e-5 {
		skewXDeg := math.Atan(shear) * 180.0 / math.Pi
		apply(ui.Skewing(float32(skewXDeg), 0))
	}
	if math.Abs(rotDeg) > 1e-5 {
		apply(ui.Rotation(float32(rotDeg)))
	}
	if math.Abs(e) > 1e-5 || math.Abs(f) > 1e-5 {
		apply(ui.Translation(float32(e), float32(f)))
	}
	return t, true
}

// Clamp restricts v to [lo, hi], returning lo if v is NaN.
func Clamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) || v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Smoothstep performs cubic Hermite interpolation over [e0, e1].
func Smoothstep(e0, e1, x float64) float64 {
	if e1 == e0 {
		if x < e0 {
			return 0
		}
		return 1
	}
	t := Clamp((x-e0)/(e1-e0), 0, 1)
	return t * t * (3 - 2*t)
}

// DeltaDeg returns the shortest signed angular difference from a to b in (-180, 180].
func DeltaDeg(a, b float64) float64 {
	d := math.Mod(b-a, 360.0)
	if d > 180.0 {
		d -= 360.0
	}
	if d < -180.0 {
		d += 360.0
	}
	return d
}

// SmoothDamp implements critically-damped 2nd-order smoothing (C1 velocity-continuous, zero overshoot).
func SmoothDamp(cur, target float64, vel *float64, smoothTime, dt float64) float64 {
	st := math.Max(0.001, smoothTime)
	omega := 2.0 / st
	x := omega * dt
	exp := 1.0 / (1.0 + x + 0.48*x*x + 0.235*x*x*x)
	change := cur - target
	v := *vel
	temp := (v + omega*change) * dt
	*vel = (v - omega*temp) * exp
	return target + (change+temp)*exp
}
