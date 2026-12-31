package main

import (
	"math"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// BubbleRenderer renders a compact native pointer-tail speech bubble above Zero's head.
type BubbleRenderer struct {
	cachedMain   string
	cachedSub    string
	cachedMaxW   float32
	cachedMaxH   float32
	mainLayout   *ui.TextLayout
	subLayout    *ui.TextLayout
	mainWrapW    float32 // layout width used when shaping mainLayout (0 => single-line Start aligned)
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
	bubbleSubGap   float32 = 3.0
)

type uiFont struct {
	Size       float32
	Weight     int
	LineHeight float32
}

func (f uiFont) attr() s.Attr {
	attrs := make([]s.Attr, 0, 3)
	if f.Size > 0 {
		attrs = append(attrs, s.FontSize(f.Size))
	}
	if f.Weight > 0 {
		attrs = append(attrs, s.FontWeight(s.Weight(f.Weight)))
	}
	if f.LineHeight > 0 {
		attrs = append(attrs, s.LineHeight(f.LineHeight))
	}
	return s.Of(attrs...)
}

var (
	bubbleMainFont = uiFont{Size: 12.5, Weight: 600, LineHeight: 1.28}
	bubbleSubFont  = uiFont{Size: 10.0, Weight: 400, LineHeight: 1.22}
)

// normalizeBubbleText collapses embedded newlines/tabs/runs of whitespace into single spaces
// so multi-line LRC strings or raw metadata never introduce unexpected line breaks.
func normalizeBubbleText(s string) string {
	if s == "" {
		return ""
	}
	return strings.Join(strings.Fields(s), " ")
}

// shapeSingleLineEllipsis shapes text strictly on a single line (Width: 0) and truncates
// by actual shaped pixel width with a trailing ellipsis ("…") if it exceeds maxW.
func shapeSingleLineEllipsis(text string, font uiFont, maxW float32) (lay *ui.TextLayout, w, h float32) {
	if text == "" || maxW <= 0 {
		return nil, 0, 0
	}
	shape := ui.TextShape{Width: 0, Align: s.Start}
	fAttr := font.attr()
	lay = ui.ShapeRichTextWith([]ui.Span{{Text: text}}, fAttr, shape)
	w, h = lay.Width, lay.Height
	if w <= maxW {
		return lay, w, h
	}

	runes := []rune(text)
	lo, hi := 0, len(runes)
	var bestLay *ui.TextLayout
	var bestW, bestH float32
	for lo < hi {
		mid := (lo + hi + 1) / 2
		cand := strings.TrimRight(string(runes[:mid]), " ·,，、") + "…"
		l := ui.ShapeRichTextWith([]ui.Span{{Text: cand}}, fAttr, shape)
		cw, ch := l.Width, l.Height
		if cw <= maxW {
			bestLay, bestW, bestH = l, cw, ch
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if bestLay != nil {
		return bestLay, bestW, bestH
	}
	ell := ui.ShapeRichTextWith([]ui.Span{{Text: "…"}}, fAttr, shape)
	return ell, ell.Width, ell.Height
}

// shapeBoundedBalancedLines shapes text into at most maxLines lines within maxW:
//   - If it fits on 1 line, returns a tight single-line layout (wrapW=0).
//   - If it fits within maxLines, tightens wrapW via binary search so wrapped lines split evenly
//     (preventing awkward 1-2 character orphan lines and hugging the bubble tightly around text).
//   - If it exceeds maxLines, binary-searches the longest rune prefix + "…" that fits cleanly
//     within maxLines so glyphs are never vertically clipped.
func shapeBoundedBalancedLines(text string, font uiFont, maxW float32, maxLines int) (lay *ui.TextLayout, wrapW, w, h float32) {
	if text == "" || maxW <= 0 {
		return nil, 0, 0, 0
	}
	if maxLines <= 1 {
		l, sw, sh := shapeSingleLineEllipsis(text, font, maxW)
		return l, 0, sw, sh
	}

	fAttr := font.attr()
	singleLay := ui.ShapeRichTextWith([]ui.Span{{Text: text}}, fAttr, ui.TextShape{Width: 0, Align: s.Start})
	singleW, singleH := singleLay.Width, singleLay.Height
	if singleW <= maxW || singleH <= 0 {
		return singleLay, 0, singleW, singleH
	}

	maxAllowedH := singleH * (float32(maxLines) + 0.35)
	fullLay := ui.ShapeRichTextWith([]ui.Span{{Text: text}}, fAttr, ui.TextShape{Width: maxW, Align: s.Center})
	fullW, fullH := fullLay.Width, fullLay.Height

	if fullH <= maxAllowedH {
		lines := int(math.Round(float64(fullH / singleH)))
		if lines < 2 {
			lines = 2
		} else if lines > maxLines {
			lines = maxLines
		}
		targetMaxH := singleH * (float32(lines) + 0.35)

		// Balance multi-line breaks by finding the tightest wrap width that keeps the same line count.
		lo := max(singleW/float32(lines), 48)
		hi := maxW
		bestW := maxW
		bestLay := fullLay
		bestActualW, bestActualH := fullW, fullH

		if lo < hi-4 {
			for i := 0; i < 8; i++ {
				mid := (lo + hi) * 0.5
				cand := ui.ShapeRichTextWith([]ui.Span{{Text: text}}, fAttr, ui.TextShape{Width: mid, Align: s.Center})
				cw, ch := cand.Width, cand.Height
				if ch <= targetMaxH {
					bestW = mid
					bestLay, bestActualW, bestActualH = cand, cw, ch
					hi = mid
				} else {
					lo = mid
				}
			}
			// Add tiny safety slack (<= maxW) so rounding never triggers an extra wrap.
			slackW := min(maxW, bestW+2)
			if slackW > bestW {
				cand := ui.ShapeRichTextWith([]ui.Span{{Text: text}}, fAttr, ui.TextShape{Width: slackW, Align: s.Center})
				cw, ch := cand.Width, cand.Height
				if ch <= targetMaxH {
					bestW = slackW
					bestLay, bestActualW, bestActualH = cand, cw, ch
				}
			}
		}
		return bestLay, bestW, min(bestW, max(bestActualW, bestW)), bestActualH
	}

	// Exceeds maxLines: binary-search the longest prefix + "…" that fits within maxLines lines.
	runes := []rune(text)
	lo, hi := 0, len(runes)
	var bestLay *ui.TextLayout
	var bestW, bestH float32
	for lo < hi {
		mid := (lo + hi + 1) / 2
		cand := strings.TrimRight(string(runes[:mid]), " ·,，、") + "…"
		l := ui.ShapeRichTextWith([]ui.Span{{Text: cand}}, fAttr, ui.TextShape{Width: maxW, Align: s.Center})
		cw, ch := l.Width, l.Height
		if ch <= maxAllowedH {
			bestLay, bestW, bestH = l, cw, ch
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if bestLay != nil {
		return bestLay, maxW, min(maxW, max(bestW, 42)), bestH
	}
	l, sw, sh := shapeSingleLineEllipsis(text, font, maxW)
	return l, 0, sw, sh
}

// Draw paints the pointer-tail bubble centered horizontally in area (anchored to bottom of area)
// and returns the actual interactive bounding rectangle of the bubble card in window DIPs.
func (b *BubbleRenderer) Draw(p *ui.Painter, area ui.Rect, mainText, subText string, isToast bool, accentDot bool, alpha float32) ui.Rect {
	mainText = normalizeBubbleText(mainText)
	subText = normalizeBubbleText(subText)
	if (mainText == "" && subText == "") || alpha <= 0.01 {
		b.lastCardRect = ui.Rect{}
		return ui.Rect{}
	}

	maxTextW := area.W - bubblePadX*2 - 8
	if maxTextW < 80 {
		maxTextW = 80
	}
	availCardH := area.H - bubbleTailH - 4
	if availCardH < 28 {
		availCardH = 28
	}

	if mainText != b.cachedMain || subText != b.cachedSub ||
		math.Abs(float64(maxTextW-b.cachedMaxW)) > 1 ||
		math.Abs(float64(availCardH-b.cachedMaxH)) > 1 {
		b.cachedMain = mainText
		b.cachedSub = subText
		b.cachedMaxW = maxTextW
		b.cachedMaxH = availCardH

		// Shape subText first as strictly 1 line with pixel-accurate ellipsis (never wraps/clips).
		b.subLayout = nil
		b.subW, b.subH = 0, 0
		if subText != "" {
			b.subLayout, b.subW, b.subH = shapeSingleLineEllipsis(subText, bubbleSubFont, maxTextW)
		}

		// Compute how many lines mainText can cleanly fit inside availCardH without any clipping.
		b.mainLayout = nil
		b.mainWrapW, b.mainW, b.mainH = 0, 0, 0
		if mainText != "" {
			maxMainLines := 2
			if b.subLayout == nil {
				maxMainLines = 3
			}
			lineProbe := ui.ShapeRichTextWith([]ui.Span{{Text: "测"}}, bubbleMainFont.attr(), ui.TextShape{Width: 0, Align: s.Start})
			singleLineH := lineProbe.Height
			if singleLineH <= 0 {
				singleLineH = 16
			}
			reservedSubH := float32(0)
			if b.subH > 0 {
				reservedSubH = b.subH + bubbleSubGap
			}
			budgetH := availCardH - bubblePadY*2 - reservedSubH
			fitLines := int(math.Floor(float64((budgetH + 1) / singleLineH)))
			if fitLines < 1 {
				fitLines = 1
			}
			if maxMainLines > fitLines {
				maxMainLines = fitLines
			}
			b.mainLayout, b.mainWrapW, b.mainW, b.mainH = shapeBoundedBalancedLines(mainText, bubbleMainFont, maxTextW, maxMainLines)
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
		subGap = bubbleSubGap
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
	p.Shadow(cardRect, bubbleRadius, 0, 3, 10, 0, s.RGBA(28, 24, 34, 0.22*alpha))

	// Build unified rounded-pill + smooth pointer-tail vector path (zero seam)
	b.rebuildPath(cardX, cardY, cardW, cardH, tailCX)

	fillCol := s.RGBA(252, 249, 247, 0.94*alpha)
	borderCol := s.RGBA(224, 212, 216, 0.88*alpha)
	mainCol := s.RGBA(38, 35, 44, 0.96*alpha)
	subCol := s.RGBA(120, 112, 126, 0.90*alpha)
	if isToast {
		fillCol = s.RGBA(36, 33, 42, 0.92*alpha)
		borderCol = s.RGBA(255, 107, 107, 0.55*alpha)
		mainCol = s.RGBA(252, 248, 246, 0.98*alpha)
		subCol = s.RGBA(205, 198, 210, 0.88*alpha)
	}

	p.FillPath(&b.cardPath, fillCol)
	p.StrokePath(&b.cardPath, 1.0, borderCol)

	textY := cardY + bubblePadY
	clipRect := ui.Rect{X: cardX + 4, Y: cardY + 2, W: cardW - 8, H: cardH - 4}
	if b.mainLayout != nil {
		layoutSpan := b.mainW
		if b.mainWrapW > 0 {
			layoutSpan = b.mainWrapW
		}
		tx := cardX + (cardW-layoutSpan)*0.5
		p.Clip(clipRect, 0, func() {
			p.Text(b.mainLayout, tx, textY, mainCol)
		})
		textY += b.mainH + subGap
	}
	if b.subLayout != nil {
		tx := cardX + (cardW-b.subW)*0.5
		p.Clip(clipRect, 0, func() {
			p.Text(b.subLayout, tx, textY, subCol)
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
