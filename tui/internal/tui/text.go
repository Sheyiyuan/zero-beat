package tui

import (
	"fmt"
	"image/color"
	"strings"
	"time"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
)

// visWidth 返回含 ANSI 转义序列的可见宽度。
func visWidth(s string) int { return ansi.StringWidth(s) }

// truncate 按可见宽度截断，保留 ANSI 样式。
func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if visWidth(s) <= w {
		return s
	}
	return ansi.Truncate(s, w, "…")
}

// padRight 补空格到指定宽度；超出则截断。
func padRight(s string, w int) string {
	s = truncate(s, w)
	gap := w - visWidth(s)
	if gap <= 0 {
		return s
	}
	return s + strings.Repeat(" ", gap)
}

// 换行避头尾用到的字符集：收尾标点不落在行首，起始括号不落在行尾。
const (
	wrapClosers    = "）】》」』，。；、：！？"
	wrapOpeners    = "（【《「『"
	wrapBreakAfter = "，。；、：！？/"
)

// wrapText 按显示宽度把纯文本拆成多行；优先在空格、「·」或中文标点处断行，
// 并做最基本的避头尾：行首不留收尾标点，行尾不留起始括号。
func wrapText(s string, width int) []string {
	if s == "" {
		return nil
	}
	if width < 1 {
		width = 1
	}
	var out []string
	rest := []rune(s)
	for len(rest) > 0 {
		w := 0
		cut := 0
		for i, r := range rest {
			rw := visWidth(string(r))
			if w+rw > width {
				break
			}
			w += rw
			cut = i + 1
		}
		if cut == 0 {
			cut = 1
		}
		if cut < len(rest) {
			// 断点按类型区分门槛：空格/「·」离行尾太远宁可硬切，
			// 免得中文说明被一个早出现的分隔符挤成只剩几个字的短行；
			// 标点和括号本身就是语义断点，可以更早一些。
			minFill := width * 2 / 3
			minPunctFill := width / 2
			minOpenFill := width / 3
			best := 0
			fill := 0
			for i := 0; i < cut; i++ {
				fill += visWidth(string(rest[i]))
				switch {
				case rest[i] == ' ' || rest[i] == '·':
					if fill >= minFill {
						best = i + 1
					}
				case strings.ContainsRune(wrapBreakAfter, rest[i]):
					if fill >= minPunctFill {
						best = i + 1
					}
				case strings.ContainsRune(wrapOpeners, rest[i]):
					// 起始括号留在下一行开头，不挂在行尾。
					if fill >= minOpenFill {
						best = i
					}
				}
			}
			if best > 0 {
				cut = best
			}
		}
		// 避头尾：能塞下就把行首的收尾标点拉回本行，否则连前一个字一起下移。
		if cut > 1 && cut < len(rest) && strings.ContainsRune(wrapClosers, rest[cut]) {
			if visWidth(string(rest[:cut+1])) <= width {
				cut++
			} else {
				cut--
			}
		}
		if cut > 1 && strings.ContainsRune(wrapOpeners, rest[cut-1]) {
			cut--
		}
		if line := strings.TrimRight(string(rest[:cut]), " "); line != "" {
			out = append(out, line)
		}
		rest = rest[cut:]
		for len(rest) > 0 && rest[0] == ' ' {
			rest = rest[1:]
		}
	}
	return out
}

// padLeft 左补空格到指定宽度。
func padLeft(s string, w int) string {
	s = truncate(s, w)
	gap := w - visWidth(s)
	if gap <= 0 {
		return s
	}
	return strings.Repeat(" ", gap) + s
}

// formatDuration 输出 m:ss 或 h:mm:ss。
func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int(d.Round(time.Second) / time.Second)
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// progressFill 返回已播放部分的字符宽度；总时长未知时整条按未播放处理。
func progressFill(width int, pos, total time.Duration) int {
	if width <= 0 || total <= 0 {
		return 0
	}
	ratio := float64(pos) / float64(total)
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := int(ratio * float64(width))
	if filled > width {
		filled = width
	}
	return filled
}

// centerText 在给定宽度内居中（按可见宽度）。
func centerText(s string, w int) string {
	pad := (w - visWidth(s)) / 2
	if pad <= 0 {
		return truncate(s, w)
	}
	return strings.Repeat(" ", pad) + truncate(s, w-pad)
}

// gradientText 按播放进度把整行歌词从 base 色平滑过渡到 highlight 色。
// 整行同一个颜色，不做逐字卡拉 OK 填充。
func gradientText(s string, progress float64, base, highlight color.Color) string {
	if s == "" {
		return ""
	}
	c := blendColor(base, highlight, clamp01(progress))
	return lipgloss.NewStyle().Foreground(c).Render(s)
}

// renderYRCLine 按逐字时间轴渲染单行歌词：未唱用 base，已唱用 highlight，
// 正在唱的字按耗时线性插值；自动裁掉首词前导空白与尾词末尾空白以对齐 Line.Text。
func renderYRCLine(words []lyrics.Word, posMS int64, base, highlight color.Color) string {
	if len(words) == 0 {
		return ""
	}
	texts := make([]string, len(words))
	for i, w := range words {
		texts[i] = w.Text
	}
	for i := 0; i < len(texts); i++ {
		trimmed := strings.TrimLeftFunc(texts[i], unicode.IsSpace)
		texts[i] = trimmed
		if trimmed != "" {
			break
		}
	}
	for i := len(texts) - 1; i >= 0; i-- {
		trimmed := strings.TrimRightFunc(texts[i], unicode.IsSpace)
		texts[i] = trimmed
		if trimmed != "" {
			break
		}
	}

	var out strings.Builder
	var runText strings.Builder
	var runColor color.Color
	flush := func() {
		if runText.Len() == 0 {
			return
		}
		out.WriteString(lipgloss.NewStyle().Foreground(runColor).Render(runText.String()))
		runText.Reset()
		runColor = nil
	}
	for i, w := range words {
		txt := texts[i]
		if txt == "" {
			continue
		}
		var c color.Color
		switch {
		case posMS < w.StartMS:
			c = base
		case w.DurationMS <= 0 || posMS >= w.StartMS+w.DurationMS:
			c = highlight
		default:
			t := float64(posMS-w.StartMS) / float64(w.DurationMS)
			c = blendColor(base, highlight, t)
		}
		if runColor != nil && sameColor(runColor, c) {
			runText.WriteString(txt)
			continue
		}
		flush()
		runColor = c
		runText.WriteString(txt)
	}
	flush()
	return out.String()
}

func sameColor(a, b color.Color) bool {
	if a == nil || b == nil {
		return a == b
	}
	ar, ag, ab, aa := a.RGBA()
	br, bg, bb, ba := b.RGBA()
	return ar == br && ag == bg && ab == bb && aa == ba
}

// blendColor 在两种颜色之间线性插值；t=0 返回 a，t=1 返回 b。
func blendColor(a, b color.Color, t float64) color.Color {
	t = clamp01(t)
	if t == 0 {
		return a
	}
	if t == 1 {
		return b
	}
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()
	mix := func(x, y uint32) uint8 {
		// RGBA() 返回 16 位分量，除以 257 收回到 8 位。
		return uint8((float64(x)*(1-t) + float64(y)*t) / 257)
	}
	return color.RGBA{R: mix(ar, br), G: mix(ag, bg), B: mix(ab, bb), A: 255}
}

// comma 给播放量加千分位。
func comma(n int64) string {
	s := fmt.Sprint(n)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	pre := len(s) % 3
	if pre > 0 {
		b.WriteString(s[:pre])
	}
	for i := pre; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteString(",")
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

// windowRange 返回让 cursor 保持在可视区内的窗口区间。
// listScrollKey 区分每个可滚动列表，让它们各自记住滚动位置。
type listScrollKey string

const (
	scrollLibraryPlaylists listScrollKey = "library-playlists"
	scrollLibrarySongs     listScrollKey = "library-songs"
	scrollLibraryManage    listScrollKey = "library-manage"
	scrollHistoryRecent    listScrollKey = "history-recent"
	scrollHistoryEvents    listScrollKey = "history-events"
	scrollHistoryStats     listScrollKey = "history-stats"
	scrollQueue            listScrollKey = "queue"
	scrollSearchSource     listScrollKey = "search-source"
	scrollSearchLocal      listScrollKey = "search-local"
	scrollFolders          listScrollKey = "folders"
	scrollDownloads        listScrollKey = "downloads"
	scrollDiscover         listScrollKey = "discover"
)

// windowRangeKeep 返回列表可见窗口：只在光标移出当前窗口时才滚动，
// 不像 windowRange 那样始终把光标居中——点一行/右键一行不会让整屏重排。
func (m *Model) windowRangeKeep(key listScrollKey, total, cursor, height int) (int, int) {
	if height <= 0 || total <= 0 {
		return 0, 0
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= total {
		cursor = total - 1
	}
	if m.listScroll == nil {
		m.listScroll = map[listScrollKey]int{}
	}
	maxStart := max(0, total-height)
	start := clampInt(m.listScroll[key], 0, maxStart)
	if cursor < start {
		start = cursor
	}
	if cursor >= start+height {
		start = cursor - height + 1
	}
	m.listScroll[key] = start
	end := start + height
	if end > total {
		end = total
	}
	return start, end
}

func windowRange(total, cursor, height int) (int, int) {
	if height <= 0 || total <= 0 {
		return 0, 0
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= total {
		cursor = total - 1
	}
	start := cursor - height/2
	if start < 0 {
		start = 0
	}
	if start+height > total {
		start = total - height
	}
	if start < 0 {
		start = 0
	}
	end := start + height
	if end > total {
		end = total
	}
	return start, end
}

// scrollText 把超宽文本循环滚动；offset 以可见列计。
func scrollText(s string, width, offset int) string {
	if width <= 0 {
		return ""
	}
	if visWidth(s) <= width {
		return s
	}
	const gap = "   "
	period := visWidth(s) + visWidth(gap)
	if period <= 0 {
		return s
	}
	off := offset % period
	if off < 0 {
		off += period
	}
	full := s + gap + s
	for visWidth(full) < off+width {
		full += gap + s
	}
	return ansi.Cut(full, off, off+width)
}
