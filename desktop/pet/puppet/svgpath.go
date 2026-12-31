package puppet

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

// PathOp enumerates normalized 2D path commands.
type PathOp uint8

const (
	OpMove PathOp = iota
	OpLine
	OpQuad
	OpCubic
	OpClose
)

// PathCmd is a single normalized vector command in model space.
type PathCmd struct {
	Op  PathOp
	Pts [3][2]float64
}

// BuildPartCommands converts a puppet Part (path, rect, ellipse, circle) into normalized PathCmds.
func BuildPartCommands(p Part) ([]PathCmd, error) {
	switch p.Kind {
	case "path":
		return ParseSVGPath(p.D)
	case "rect":
		return buildRoundedRect(p.X, p.Y, p.Width, p.Height, p.RX, p.RY), nil
	case "ellipse":
		return buildEllipse(p.CX, p.CY, p.RX, p.RY), nil
	case "circle":
		return buildEllipse(p.CX, p.CY, p.R, p.R), nil
	default:
		return nil, fmt.Errorf("puppet: unsupported part kind %q", p.Kind)
	}
}

// CommandsBounds returns the axis-aligned bounding box of cmds (control-point hull).
func CommandsBounds(cmds []PathCmd) (minX, minY, maxX, maxY float64, ok bool) {
	first := true
	for _, c := range cmds {
		var n int
		switch c.Op {
		case OpMove, OpLine:
			n = 1
		case OpQuad:
			n = 2
		case OpCubic:
			n = 3
		case OpClose:
			n = 0
		}
		for i := 0; i < n; i++ {
			x, y := c.Pts[i][0], c.Pts[i][1]
			if first {
				minX, minY, maxX, maxY, first = x, y, x, y, false
			} else {
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	return minX, minY, maxX, maxY, !first
}

// CommandsToUIPath builds a pre-flattened *ui.Path scaled by scale (e.g. petSize/1024),
// applying fillRule and stroke styles. Pre-flattening quadratic and cubic Béziers once
// at load/scale time avoids per-frame curve subdivision inside mygo/ui's FillPath at 30-60 FPS
// while preserving sub-pixel visual fidelity (0.25 DIP flatness tolerance).
func CommandsToUIPath(cmds []PathCmd, scale float64, fillRule, lineCap, lineJoin string) *ui.Path {
	const flatTol = 0.25
	p := &ui.Path{}
	var penX, penY, startX, startY float64
	hasPen := false
	emitLine := func(x, y float64) {
		if hasPen && math.Abs(x-penX) < 0.05 && math.Abs(y-penY) < 0.05 {
			return
		}
		p.LineTo(float32(x), float32(y))
		penX, penY = x, y
		hasPen = true
	}

	for _, c := range cmds {
		switch c.Op {
		case OpMove:
			x, y := c.Pts[0][0]*scale, c.Pts[0][1]*scale
			p.MoveTo(float32(x), float32(y))
			penX, penY, startX, startY = x, y, x, y
			hasPen = true
		case OpLine:
			emitLine(c.Pts[0][0]*scale, c.Pts[0][1]*scale)
		case OpQuad:
			flattenQuad(
				penX, penY,
				c.Pts[0][0]*scale, c.Pts[0][1]*scale,
				c.Pts[1][0]*scale, c.Pts[1][1]*scale,
				flatTol, 0, emitLine,
			)
		case OpCubic:
			flattenCubic(
				penX, penY,
				c.Pts[0][0]*scale, c.Pts[0][1]*scale,
				c.Pts[1][0]*scale, c.Pts[1][1]*scale,
				c.Pts[2][0]*scale, c.Pts[2][1]*scale,
				flatTol, 0, emitLine,
			)
		case OpClose:
			p.Close()
			penX, penY = startX, startY
		}
	}
	if strings.EqualFold(fillRule, "evenodd") {
		p.FillRule(ui.EvenOdd)
	}
	switch strings.ToLower(lineCap) {
	case "butt":
		p.Cap(ui.ButtCap)
	case "square":
		p.Cap(ui.SquareCap)
	default:
		p.Cap(ui.RoundCap)
	}
	switch strings.ToLower(lineJoin) {
	case "miter":
		p.Join(ui.MiterJoin)
	case "bevel":
		p.Join(ui.BevelJoin)
	default:
		p.Join(ui.RoundJoin)
	}
	return p
}

const maxFlattenDepth = 7

func flattenQuad(x0, y0, cx, cy, x1, y1, tol float64, depth int, emit func(x, y float64)) {
	// Distance of control point from midpoint of chord bounds curve deviation by <= 0.5*d.
	mx, my := (x0+x1)*0.5, (y0+y1)*0.5
	dx, dy := cx-mx, cy-my
	if depth >= maxFlattenDepth || dx*dx+dy*dy <= 4.0*tol*tol {
		emit(x1, y1)
		return
	}
	x01, y01 := (x0+cx)*0.5, (y0+cy)*0.5
	x12, y12 := (cx+x1)*0.5, (cy+y1)*0.5
	x012, y012 := (x01+x12)*0.5, (y01+y12)*0.5
	flattenQuad(x0, y0, x01, y01, x012, y012, tol, depth+1, emit)
	flattenQuad(x012, y012, x12, y12, x1, y1, tol, depth+1, emit)
}

func flattenCubic(x0, y0, x1, y1, x2, y2, x3, y3, tol float64, depth int, emit func(x, y float64)) {
	// Standard Wang/De Casteljau flatness bound: max deviation of control points from chord thirds.
	ux := 3*x1 - 2*x0 - x3
	uy := 3*y1 - 2*y0 - y3
	vx := 3*x2 - 2*x3 - x0
	vy := 3*y2 - 2*y3 - y0
	d2 := math.Max(ux*ux+uy*uy, vx*vx+vy*vy)
	if depth >= maxFlattenDepth || d2 <= 16.0*tol*tol {
		emit(x3, y3)
		return
	}
	x01, y01 := (x0+x1)*0.5, (y0+y1)*0.5
	x12, y12 := (x1+x2)*0.5, (y1+y2)*0.5
	x23, y23 := (x2+x3)*0.5, (y2+y3)*0.5
	x012, y012 := (x01+x12)*0.5, (y01+y12)*0.5
	x123, y123 := (x12+x23)*0.5, (y12+y23)*0.5
	x0123, y0123 := (x012+x123)*0.5, (y012+y123)*0.5
	flattenCubic(x0, y0, x01, y01, x012, y012, x0123, y0123, tol, depth+1, emit)
	flattenCubic(x0123, y0123, x123, y123, x23, y23, x3, y3, tol, depth+1, emit)
}

// buildEllipse approximates an ellipse with 4 cubic Bezier segments.
func buildEllipse(cx, cy, rx, ry float64) []PathCmd {
	if rx <= 0 || ry <= 0 {
		return nil
	}
	const k = 0.5522847498307936
	kx, ky := rx*k, ry*k
	return []PathCmd{
		{Op: OpMove, Pts: [3][2]float64{{cx + rx, cy}}},
		{Op: OpCubic, Pts: [3][2]float64{{cx + rx, cy + ky}, {cx + kx, cy + ry}, {cx, cy + ry}}},
		{Op: OpCubic, Pts: [3][2]float64{{cx - kx, cy + ry}, {cx - rx, cy + ky}, {cx - rx, cy}}},
		{Op: OpCubic, Pts: [3][2]float64{{cx - rx, cy - ky}, {cx - kx, cy - ry}, {cx, cy - ry}}},
		{Op: OpCubic, Pts: [3][2]float64{{cx + kx, cy - ry}, {cx + rx, cy - ky}, {cx + rx, cy}}},
		{Op: OpClose},
	}
}

// buildRoundedRect generates cubic Bezier commands for an SVG <rect> with optional rx/ry.
func buildRoundedRect(x, y, w, h, rx, ry float64) []PathCmd {
	if w <= 0 || h <= 0 {
		return nil
	}
	if rx <= 0 && ry > 0 {
		rx = ry
	}
	if ry <= 0 && rx > 0 {
		ry = rx
	}
	if rx > w/2 {
		rx = w / 2
	}
	if ry > h/2 {
		ry = h / 2
	}
	if rx <= 0 && ry <= 0 {
		return []PathCmd{
			{Op: OpMove, Pts: [3][2]float64{{x, y}}},
			{Op: OpLine, Pts: [3][2]float64{{x + w, y}}},
			{Op: OpLine, Pts: [3][2]float64{{x + w, y + h}}},
			{Op: OpLine, Pts: [3][2]float64{{x, y + h}}},
			{Op: OpClose},
		}
	}
	const k = 0.5522847498307936
	kx, ky := rx*k, ry*k
	x0, y0, x1, y1 := x, y, x+w, y+h
	cmds := []PathCmd{
		{Op: OpMove, Pts: [3][2]float64{{x0 + rx, y0}}},
		{Op: OpLine, Pts: [3][2]float64{{x1 - rx, y0}}},
		{Op: OpCubic, Pts: [3][2]float64{{x1 - rx + kx, y0}, {x1, y0 + ry - ky}, {x1, y0 + ry}}},
		{Op: OpLine, Pts: [3][2]float64{{x1, y1 - ry}}},
		{Op: OpCubic, Pts: [3][2]float64{{x1, y1 - ry + ky}, {x1 - rx + kx, y1}, {x1 - rx, y1}}},
		{Op: OpLine, Pts: [3][2]float64{{x0 + rx, y1}}},
		{Op: OpCubic, Pts: [3][2]float64{{x0 + rx - kx, y1}, {x0, y1 - ry + ky}, {x0, y1 - ry}}},
		{Op: OpLine, Pts: [3][2]float64{{x0, y0 + ry}}},
		{Op: OpCubic, Pts: [3][2]float64{{x0, y0 + ry - ky}, {x0 + rx - kx, y0}, {x0 + rx, y0}}},
		{Op: OpClose},
	}
	return cmds
}

// ParseSVGPath parses SVG path data (M/m, L/l, H/h, V/v, C/c, S/s, Q/q, T/t, Z/z) into PathCmds.
func ParseSVGPath(d string) ([]PathCmd, error) {
	p := svgPathScanner{s: d}
	var cmds []PathCmd
	var cx, cy float64
	var sx, sy float64
	var prevCtrlX, prevCtrlY float64
	var prevCmd byte
	var cmd byte

	for {
		p.skipWS()
		if p.eof() {
			break
		}
		if isASCIILetter(p.peek()) {
			cmd = p.next()
		} else if cmd == 0 {
			return nil, fmt.Errorf("puppet: path data must start with command at offset %d", p.i)
		} else if cmd == 'M' {
			cmd = 'L'
		} else if cmd == 'm' {
			cmd = 'l'
		}

		switch cmd {
		case 'M', 'm':
			x, y, err := p.readPair()
			if err != nil {
				return nil, err
			}
			if cmd == 'm' {
				x += cx
				y += cy
			}
			cx, cy = x, y
			sx, sy = x, y
			cmds = append(cmds, PathCmd{Op: OpMove, Pts: [3][2]float64{{x, y}}})
			prevCmd = cmd
		case 'L', 'l':
			x, y, err := p.readPair()
			if err != nil {
				return nil, err
			}
			if cmd == 'l' {
				x += cx
				y += cy
			}
			cx, cy = x, y
			cmds = append(cmds, PathCmd{Op: OpLine, Pts: [3][2]float64{{x, y}}})
			prevCmd = cmd
		case 'H', 'h':
			x, err := p.readFloat()
			if err != nil {
				return nil, err
			}
			if cmd == 'h' {
				x += cx
			}
			cx = x
			cmds = append(cmds, PathCmd{Op: OpLine, Pts: [3][2]float64{{cx, cy}}})
			prevCmd = cmd
		case 'V', 'v':
			y, err := p.readFloat()
			if err != nil {
				return nil, err
			}
			if cmd == 'v' {
				y += cy
			}
			cy = y
			cmds = append(cmds, PathCmd{Op: OpLine, Pts: [3][2]float64{{cx, cy}}})
			prevCmd = cmd
		case 'C', 'c':
			x1, y1, err := p.readPair()
			if err != nil {
				return nil, err
			}
			x2, y2, err := p.readPair()
			if err != nil {
				return nil, err
			}
			x, y, err := p.readPair()
			if err != nil {
				return nil, err
			}
			if cmd == 'c' {
				x1 += cx
				y1 += cy
				x2 += cx
				y2 += cy
				x += cx
				y += cy
			}
			cmds = append(cmds, PathCmd{Op: OpCubic, Pts: [3][2]float64{{x1, y1}, {x2, y2}, {x, y}}})
			prevCtrlX, prevCtrlY = x2, y2
			cx, cy = x, y
			prevCmd = cmd
		case 'S', 's':
			x2, y2, err := p.readPair()
			if err != nil {
				return nil, err
			}
			x, y, err := p.readPair()
			if err != nil {
				return nil, err
			}
			if cmd == 's' {
				x2 += cx
				y2 += cy
				x += cx
				y += cy
			}
			x1, y1 := cx, cy
			if prevCmd == 'C' || prevCmd == 'c' || prevCmd == 'S' || prevCmd == 's' {
				x1 = 2*cx - prevCtrlX
				y1 = 2*cy - prevCtrlY
			}
			cmds = append(cmds, PathCmd{Op: OpCubic, Pts: [3][2]float64{{x1, y1}, {x2, y2}, {x, y}}})
			prevCtrlX, prevCtrlY = x2, y2
			cx, cy = x, y
			prevCmd = cmd
		case 'Q', 'q':
			qx, qy, err := p.readPair()
			if err != nil {
				return nil, err
			}
			x, y, err := p.readPair()
			if err != nil {
				return nil, err
			}
			if cmd == 'q' {
				qx += cx
				qy += cy
				x += cx
				y += cy
			}
			cmds = append(cmds, PathCmd{Op: OpQuad, Pts: [3][2]float64{{qx, qy}, {x, y}}})
			prevCtrlX, prevCtrlY = qx, qy
			cx, cy = x, y
			prevCmd = cmd
		case 'T', 't':
			x, y, err := p.readPair()
			if err != nil {
				return nil, err
			}
			if cmd == 't' {
				x += cx
				y += cy
			}
			qx, qy := cx, cy
			if prevCmd == 'Q' || prevCmd == 'q' || prevCmd == 'T' || prevCmd == 't' {
				qx = 2*cx - prevCtrlX
				qy = 2*cy - prevCtrlY
			}
			cmds = append(cmds, PathCmd{Op: OpQuad, Pts: [3][2]float64{{qx, qy}, {x, y}}})
			prevCtrlX, prevCtrlY = qx, qy
			cx, cy = x, y
			prevCmd = cmd
		case 'Z', 'z':
			cmds = append(cmds, PathCmd{Op: OpClose})
			cx, cy = sx, sy
			prevCmd = cmd
			cmd = 0
		default:
			return nil, fmt.Errorf("puppet: unsupported SVG path command %q", cmd)
		}
	}
	return cmds, nil
}

type svgPathScanner struct {
	s string
	i int
}

func (p *svgPathScanner) eof() bool  { return p.i >= len(p.s) }
func (p *svgPathScanner) peek() byte { return p.s[p.i] }
func (p *svgPathScanner) next() byte {
	b := p.s[p.i]
	p.i++
	return b
}

func (p *svgPathScanner) skipWS() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ' ', '\t', '\n', '\r', ',':
			p.i++
		default:
			return
		}
	}
}

func isASCIILetter(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func (p *svgPathScanner) readFloat() (float64, error) {
	p.skipWS()
	start := p.i
	if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
		p.i++
	}
	hasDigit := false
	for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
		hasDigit = true
		p.i++
	}
	if p.i < len(p.s) && p.s[p.i] == '.' {
		p.i++
		for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
			hasDigit = true
			p.i++
		}
	}
	if !hasDigit {
		return 0, fmt.Errorf("puppet: expected number at offset %d", start)
	}
	if p.i < len(p.s) && (p.s[p.i] == 'e' || p.s[p.i] == 'E') {
		expPos := p.i
		p.i++
		if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
			p.i++
		}
		expDigits := false
		for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
			expDigits = true
			p.i++
		}
		if !expDigits {
			p.i = expPos
		}
	}
	v, err := strconv.ParseFloat(p.s[start:p.i], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("puppet: invalid number %q", p.s[start:p.i])
	}
	return v, nil
}

func (p *svgPathScanner) readPair() (float64, float64, error) {
	x, err := p.readFloat()
	if err != nil {
		return 0, 0, err
	}
	y, err := p.readFloat()
	if err != nil {
		return 0, 0, err
	}
	return x, y, nil
}

// ParseHexColor parses "#rgb", "#rgba", "#rrggbb", "#rrggbbaa" into ui.Color.
func ParseHexColor(s string) (ui.Color, bool) {
	h := strings.TrimPrefix(strings.TrimSpace(s), "#")
	if h == "" || strings.EqualFold(h, "none") {
		return ui.Transparent, false
	}
	var nibbles [8]uint8
	if len(h) != 3 && len(h) != 4 && len(h) != 6 && len(h) != 8 {
		return ui.Transparent, false
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		switch {
		case c >= '0' && c <= '9':
			nibbles[i] = c - '0'
		case c >= 'a' && c <= 'f':
			nibbles[i] = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			nibbles[i] = c - 'A' + 10
		default:
			return ui.Transparent, false
		}
	}
	switch len(h) {
	case 3:
		return ui.RGB(nibbles[0]*17, nibbles[1]*17, nibbles[2]*17), true
	case 4:
		return ui.Color{R: nibbles[0] * 17, G: nibbles[1] * 17, B: nibbles[2] * 17, A: nibbles[3] * 17}, true
	case 6:
		return ui.RGB(nibbles[0]<<4|nibbles[1], nibbles[2]<<4|nibbles[3], nibbles[4]<<4|nibbles[5]), true
	default:
		return ui.Color{
			R: nibbles[0]<<4 | nibbles[1],
			G: nibbles[2]<<4 | nibbles[3],
			B: nibbles[4]<<4 | nibbles[5],
			A: nibbles[6]<<4 | nibbles[7],
		}, true
	}
}
