package main

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// BubbleRenderer renders a compact native pointer-tail speech bubble above Zero's head.
type BubbleRenderer struct {
	cachedMain   string
	cachedSub    string
	cachedMaxW   float32
	mainLayout   *ui.TextLayout
	subLayout    *ui.TextLayout
	mainW, mainH float32
	subW, subH   float32
	cardPath     ui.Path
	lastCardRect ui.Rect
}

const (
	bubbleTailH    float32 = 7
	bubbleTailHalf float32 = 6.5
	bubbleRadius   float32 = 13
	bubblePadX     float32 = 12
	bubblePadY     float32 = 7
)

// Draw paints the pointer-tail bubble centered horizontally in area (anchored to bottom of area)
// and returns the actual interactive bounding rectangle of the bubble card in window DIPs.
func (b *BubbleRenderer) Draw(p *ui.Painter, area ui.Rect, mainText, subText string, isToast bool, accentDot bool, alpha float32) ui.Rect {
	mainText = strings.TrimSpace(mainText)
	subText = strings.TrimSpace(subText)
	if (mainText == "" && subText == "") || alpha <= 0.01 {
		b.lastCardRect = ui.Rect{}
		return ui.Rect{}
	}

	mainText = truncateRunes(mainText, 44)
	subText = truncateRunes(subText, 34)
	maxTextW := area.W - bubblePadX*2 - 12
	if maxTextW < 80 {
		maxTextW = 80
	}

	if mainText != b.cachedMain || subText != b.cachedSub || math.Abs(float64(maxTextW-b.cachedMaxW)) > 1 {
		b.cachedMain = mainText
		b.cachedSub = subText
		b.cachedMaxW = maxTextW

		b.mainLayout = nil
		b.mainW, b.mainH = 0, 0
		if mainText != "" {
			b.mainLayout = ui.ShapeRichTextWith(
				[]ui.Span{{Text: mainText}},
				ui.Font{Size: 12.5, Weight: 600, LineHeight: 1.28},
				ui.TextShape{Width: maxTextW, Align: ui.Center},
			)
			b.mainW, b.mainH = b.mainLayout.Size()
			// Clamp rendered height to roughly two lines
			if b.mainH > 34 {
				b.mainH = 34
			}
		}

		b.subLayout = nil
		b.subW, b.subH = 0, 0
		if subText != "" {
			b.subLayout = ui.ShapeRichTextWith(
				[]ui.Span{{Text: subText}},
				ui.Font{Size: 10.0, Weight: 400, LineHeight: 1.22},
				ui.TextShape{Width: maxTextW, Align: ui.Center},
			)
			b.subW, b.subH = b.subLayout.Size()
			if b.subH > 15 {
				b.subH = 15
			}
		}
	}

	_ = accentDot
	contentW := max(b.mainW, b.subW)
	if contentW < 42 {
		contentW = 42
	}
	cardW := min(area.W-8, contentW+bubblePadX*2)
	contentH := b.mainH
	subGap := float32(0)
	if b.mainH > 0 && b.subH > 0 {
		subGap = 2.5
		contentH += subGap + b.subH
	} else if b.subH > 0 {
		contentH = b.subH
	}
	cardH := contentH + bubblePadY*2
	if cardH < 28 {
		cardH = 28
	}

	cardX := area.X + (area.W-cardW)*0.5
	cardY := area.Y + area.H - bubbleTailH - cardH - 2
	if cardY < area.Y+2 {
		cardY = area.Y + 2
	}
	tailCX := area.X + area.W*0.5

	// Soft drop shadow behind rounded pill body
	cardRect := ui.Rect{X: cardX, Y: cardY, W: cardW, H: cardH}
	p.Shadow(cardRect, bubbleRadius, 0, 3, 10, 0, ui.RGBA(28, 24, 34, 0.22*alpha))

	// Build unified rounded-pill + smooth pointer-tail vector path (zero seam)
	b.rebuildPath(cardX, cardY, cardW, cardH, tailCX)

	fillCol := ui.RGBA(252, 249, 247, 0.94*alpha)
	borderCol := ui.RGBA(224, 212, 216, 0.88*alpha)
	mainCol := ui.RGBA(38, 35, 44, 0.96*alpha)
	subCol := ui.RGBA(120, 112, 126, 0.90*alpha)
	if isToast {
		fillCol = ui.RGBA(36, 33, 42, 0.92*alpha)
		borderCol = ui.RGBA(255, 107, 107, 0.55*alpha)
		mainCol = ui.RGBA(252, 248, 246, 0.98*alpha)
		subCol = ui.RGBA(205, 198, 210, 0.88*alpha)
	}

	p.FillPath(&b.cardPath, fillCol)
	p.StrokePath(&b.cardPath, 1.0, borderCol)

	textY := cardY + bubblePadY
	if b.mainLayout != nil {
		// Note: ShapeRichTextWith centers lines inside b.cachedMaxW
		tx := cardX + (cardW-b.cachedMaxW)*0.5
		p.Clip(ui.Rect{X: cardX + 4, Y: cardY + 2, W: cardW - 8, H: cardH - 4}, 0, func() {
			p.TextLayout(b.mainLayout, tx, textY, mainCol)
		})
		textY += b.mainH + subGap
	}
	if b.subLayout != nil {
		tx := cardX + (cardW-b.cachedMaxW)*0.5
		p.Clip(ui.Rect{X: cardX + 4, Y: cardY + 2, W: cardW - 8, H: cardH - 4}, 0, func() {
			p.TextLayout(b.subLayout, tx, textY, subCol)
		})
	}

	b.lastCardRect = ui.Rect{
		X: cardX - 2,
		Y: cardY - 2,
		W: cardW + 4,
		H: cardH + bubbleTailH + 4,
	}
	return b.lastCardRect
}

func (b *BubbleRenderer) rebuildPath(x, y, w, h, tailCX float32) {
	r := min(bubbleRadius, min(w*0.45, h*0.45))
	const k float32 = 0.55228475
	kr := r * k

	x0, y0 := x, y
	x1, y1 := x+w, y+h

	// Clamp tail center safely between bottom corner arcs
	minTail := x0 + r + bubbleTailHalf + 2
	maxTail := x1 - r - bubbleTailHalf - 2
	tcx := tailCX
	if tcx < minTail {
		tcx = minTail
	}
	if tcx > maxTail {
		tcx = maxTail
	}

	p := b.cardPath.Reset()
	p.Cap(ui.RoundCap).Join(ui.RoundJoin)

	// Start top-left after corner arc, clockwise
	p.MoveTo(x0+r, y0)
	p.LineTo(x1-r, y0)
	p.CubeTo(x1-r+kr, y0, x1, y0+r-kr, x1, y0+r)
	p.LineTo(x1, y1-r)
	p.CubeTo(x1, y1-r+kr, x1-r+kr, y1, x1-r, y1)

	// Bottom edge with centered smooth pointer tail
	if maxTail >= minTail {
		p.LineTo(tcx+bubbleTailHalf, y1)
		p.QuadTo(tcx+bubbleTailHalf*0.35, y1+bubbleTailH*0.65, tcx, y1+bubbleTailH)
		p.QuadTo(tcx-bubbleTailHalf*0.35, y1+bubbleTailH*0.65, tcx-bubbleTailHalf, y1)
	}

	p.LineTo(x0+r, y1)
	p.CubeTo(x0+r-kr, y1, x0, y1-r+kr, x0, y1-r)
	p.LineTo(x0, y0+r)
	p.CubeTo(x0, y0+r-kr, x0+r-kr, y0, x0+r, y0)
	p.Close()
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 1 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= maxRunes-1 {
			b.WriteRune('…')
			break
		}
		b.WriteRune(r)
		count++
	}
	return b.String()
}
