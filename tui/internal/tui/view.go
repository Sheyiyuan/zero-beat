package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

// View 渲染整屏。
func (m *Model) View() tea.View {
	if m.width <= 0 || m.height <= 0 {
		v := tea.NewView("正在启动 zero-beat…")
		v.AltScreen = true
		return v
	}
	frame := m.render()
	frame = m.renderOverlays(frame)
	v := tea.NewView(strings.Join(frame, "\n"))
	v.AltScreen = true
	if !m.mouseOff {
		v.MouseMode = tea.MouseModeCellMotion
	}
	v.WindowTitle = m.windowTitle()
	return v
}

func (m *Model) windowTitle() string {
	if m.current != nil && m.current.DisplayTitle() != "" {
		return "zero · " + m.current.DisplayTitle()
	}
	return "zero · " + m.viewTitle()
}

func (m *Model) viewTitle() string {
	spec := m.currentViewSpec()
	if spec.title != nil {
		return spec.title(m)
	}
	return spec.name
}

func (m *Model) render() []string {
	w, h := m.width, m.height
	if spec := m.currentViewSpec(); spec.chromeless {
		// 登录页等无底栏视图保留顶栏与分隔线，但右侧不显示账户摘要。
		left, _ := m.headerParts()
		lines := []string{
			padRight(truncate(left, w), w),
			st.dim.Render(strings.Repeat("─", w)),
		}
		bodyH := h - len(lines)
		if bodyH > 0 && spec.renderBody != nil {
			body := spec.renderBody(m, bodyH)
			for _, line := range body {
				if len(lines) >= h {
					break
				}
				lines = append(lines, padRight(line, w))
			}
		}
		for len(lines) < h {
			lines = append(lines, padRight("", w))
		}
		return lines
	}
	bodyH := m.bodyHeight()

	lines := []string{
		padRight(m.renderHeader(), w),
		st.dim.Render(strings.Repeat("─", w)),
	}

	body := m.renderBody(bodyH)
	if len(body) > bodyH {
		body = body[:bodyH]
	}
	for len(body) < bodyH {
		body = append(body, "")
	}
	for _, line := range body {
		lines = append(lines, padRight(line, w))
	}

	lines = append(lines, st.dim.Render(strings.Repeat("─", w)))
	if dl, ok := m.downloadLineText(); ok {
		lines = append(lines, padRight(dl, w))
	}
	if lyric, ok := m.lyricStripLine(); ok {
		lines = append(lines, padRight(lyric, w))
	}
	lines = append(lines,
		padRight(m.renderNowPlaying(), w),
		padRight(m.renderProgress(), w),
		padRight(m.renderHintLine(), w),
	)

	for len(lines) < h {
		lines = append(lines, "")
	}
	if len(lines) > h {
		lines = lines[:h]
	}
	return lines
}

func (m *Model) headerParts() (left, right string) {
	left = st.title.Render(" zero ") + st.dim.Render("│") + " " + st.text.Render(m.viewTitle()) +
		st.dim.Render(" · ") + st.accent.Render("Tab") + st.dim.Render(" 切换")
	// 始终保留右上角的 L 账户入口；空间不足时优先截短账户名。
	loginKey := m.firstKey(keymap.Login)
	suffix := st.muted.Render(" · ") + st.accent.Render(loginKey) + st.muted.Render(" 账户")
	maxAccount := m.width - visWidth(left) - visWidth(suffix) - 1
	if maxAccount < 0 {
		maxAccount = 0
	}
	right = suffix
	if maxAccount > 0 {
		right = st.muted.Render(truncate(m.accountSummary(), maxAccount)) + suffix
	}
	return left, right
}

func (m *Model) renderHeader() string {
	left, right := m.headerParts()
	gap := m.width - visWidth(left) - visWidth(right) - 1
	if gap < 1 {
		gap = 1
	}
	return truncate(left+strings.Repeat(" ", gap)+right, m.width)
}

// bodyHeight 返回正文可用行数；底部常驻歌词条会占用一行。
func (m *Model) bodyHeight() int {
	h := m.height - 6
	if _, _, ok := m.lyricStripText(); ok {
		h--
	}
	if _, ok := m.downloadLineText(); ok {
		h--
	}
	if h < 3 {
		h = 3
	}
	return h
}

// lyricStripLine 渲染底部常驻歌词条；第二个返回值表示这一行是否存在。
func (m *Model) lyricStripLine() (string, bool) {
	text, placeholder, ok := m.lyricStripText()
	if !ok {
		return "", false
	}
	maxW := m.width - 4
	if placeholder {
		return st.accent.Render(" ♪ ") + st.dim.Render(truncate(text, maxW)), true
	}
	if line, _, found := currentLyricLine(m.lyricLines, m.lyricIdx); found && len(line.Words) > 0 {
		if styled := renderYRCLine(line.Words, int64(m.position/time.Millisecond), curPalette.text, curPalette.accent); styled != "" {
			return st.accent.Render(" ♪ ") + truncate(styled, maxW), true
		}
	}
	text = truncate(text, maxW)
	progress := lyricProgress(m.lyricLines, m.lyricIdx,
		int(m.position/time.Millisecond), int(m.duration/time.Millisecond))
	return st.accent.Render(" ♪ ") + gradientText(text, progress, curPalette.text, curPalette.accent), true
}

// lyricStripText 选出一句用于底部常驻显示：优先当前行，LRC 空行时回溯最近一句。
// 歌词页整屏都是歌词，帮助页用于阅读，登录页没有底栏，都不重复显示。
func (m *Model) lyricStripText() (text string, placeholder, ok bool) {
	if m.current == nil || m.currentViewSpec().hideLyricBar {
		return "", false, false
	}
	if text := currentLyricText(m.lyricLines, m.lyricIdx); text != "" {
		return text, false, true
	}
	if !m.lyricLoaded {
		return "歌词加载中…", true, true
	}
	return "暂无歌词", true, true
}

// currentLyricLine 返回当前用于展示的歌词行及其下标；前奏时预告第一句，空行/间奏保留最近一句。
func currentLyricLine(lines []lyrics.Line, idx int) (lyrics.Line, int, bool) {
	if len(lines) == 0 {
		return lyrics.Line{}, -1, false
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= len(lines) {
		idx = len(lines) - 1
	}
	for i := idx; i >= 0; i-- {
		if strings.TrimSpace(lines[i].Text) != "" {
			return lines[i], i, true
		}
	}
	for i := idx + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i].Text) != "" {
			return lines[i], i, true
		}
	}
	return lyrics.Line{}, -1, false
}

// currentLyricText 返回当前歌词行；前奏时预告第一句，空行/间奏保留最近一句。
func currentLyricText(lines []lyrics.Line, idx int) string {
	line, _, ok := currentLyricLine(lines, idx)
	if !ok {
		return ""
	}
	return strings.TrimSpace(line.Text)
}

// lyricProgress 返回当前行已唱比例；下一行开始时间作为本行结束，最后一行用歌曲时长。
// 没有有效区间（单行歌词/时长未知）时返回 1，让整句保持高亮而不是停在半截。
func lyricProgress(lines []lyrics.Line, idx, posMS, durationMS int) float64 {
	if idx < 0 || idx >= len(lines) {
		return 0
	}
	start := lines[idx].StartMS
	end := 0
	if idx+1 < len(lines) {
		end = lines[idx+1].StartMS
	}
	if end <= start && durationMS > start {
		end = durationMS
	}
	if end <= start {
		return 1
	}
	return clamp01(float64(posMS-start) / float64(end-start))
}

// platformLyricName 返回当前歌曲所在平台提供的歌词名称，用于空状态提示。
func (m *Model) platformLyricName() string {
	if m.current != nil {
		return m.sourceLyricName(source.ID(m.current.Source))
	}
	return "平台歌词"
}

// playbackIcon 返回左侧播放/暂停按钮的图标：显示的是点击后执行的动作。
func (m *Model) playbackIcon() string {
	switch m.state {
	case media.StatePlaying:
		return "⏸"
	case media.StatePaused:
		return "▶"
	case media.StateBuffering:
		return "…"
	case media.StateFailed:
		return "✕"
	}
	return "■"
}

// nowPlayingMeta 拼出底部状态行右侧的元信息，并返回播放模式片段的位置。
// modeStart/modeWidth 以显示宽度计；没有模式片段时返回 -1。
// metaSegment 表示底部播放状态行里某个可点击片段的位置与宽度；start<0 表示不存在。
type metaSegment struct {
	start int
	width int
}

func (m *Model) nowPlayingMeta() (text string, mode, quality metaSegment) {
	volume := fmt.Sprintf("音量 %d%%", int(m.volume*100))
	if m.muted {
		volume = "静音"
	}
	qualityText := m.qualityLabel()
	if qualityText == "—" {
		qualityText = "音质 " + m.qualityPrefLabel()
	}

	parts := make([]string, 0, 8)
	modeIdx, qualityIdx := -1, -1
	add := func(s string, isMode bool) {
		if isMode {
			modeIdx = len(parts)
		}
		parts = append(parts, s)
	}
	if m.current != nil && m.isSongLiked(*m.current) {
		add("♥", false)
	}
	if m.fmSource != "" {
		add("私人漫游", false)
	}
	if m.current != nil && m.current.Source != "" {
		add(m.sourceName(source.ID(m.current.Source)), false)
	}
	qualityIdx = len(parts)
	add(qualityText, false)
	add(m.mode.String(), true)
	add(volume, false)
	if badge := m.speedBadge(); badge != "" {
		add(badge, false)
	}
	if tag := m.clipTag(); tag != "" {
		add(tag, false)
	}
	if m.compDB != 0 {
		add(fmt.Sprintf("补偿 %+.0f dB", m.compDB), false)
	}
	if m.current != nil && m.songCompDB != 0 {
		add(fmt.Sprintf("单曲 %+.0f dB", m.songCompDB), false)
	}
	if m.autoGain {
		add("自动均衡", false)
	}
	if !m.sleepUntil.IsZero() {
		if left := time.Until(m.sleepUntil); left > 0 {
			add("睡眠 "+formatDuration(left), false)
		}
	}
	if m.resumeAt > 0 && m.state == media.StatePaused {
		add("断点 "+formatDuration(m.resumeAt), false)
	}

	mode.start, quality.start = -1, -1
	offset := 0
	for i, part := range parts {
		if i > 0 {
			offset += 3
		}
		if i == modeIdx {
			mode.start, mode.width = offset, visWidth(part)
		}
		if i == qualityIdx {
			quality.start, quality.width = offset, visWidth(part)
		}
		offset += visWidth(part)
	}
	return strings.Join(parts, " · "), mode, quality
}

func (m *Model) nowPlayingTitle() string {
	title := "未在播放"
	if m.current != nil && m.current.DisplayTitle() != "" {
		title = m.current.DisplayTitle()
		if m.current.Artist != "" {
			title += " — " + m.current.Artist
		}
	}
	return title
}

func (m *Model) nowPlayingPartBadge() string {
	if m.current == nil || m.current.PartCount <= 1 {
		return ""
	}
	page := m.current.Page
	if page <= 0 {
		page = 1
	}
	return fmt.Sprintf("[P%d/%d]", page, m.current.PartCount)
}

func (m *Model) nowPlayingLeftLayout(meta string) (iconPart, badge, titlePart string, badgeX, badgeW, leftW int) {
	iconPart = " " + m.playbackIcon() + " "
	iconW := visWidth(iconPart)
	badge = m.nowPlayingPartBadge()
	badgeExtra := 0
	if badge != "" {
		bw := visWidth(badge)
		if iconW+bw+2 <= m.width {
			badgeX = iconW
			badgeW = bw
			badgeExtra = bw + 1
		} else {
			badge = ""
		}
	}
	titleMax := m.width - visWidth(meta) - 6 - badgeExtra
	if titleMax < 0 {
		titleMax = 0
	}
	titlePart = truncate(m.nowPlayingTitle(), titleMax)
	leftW = iconW + badgeExtra + visWidth(titlePart)
	return iconPart, badge, titlePart, badgeX, badgeW, leftW
}

func (m *Model) renderNowPlaying() string {
	meta, _, _ := m.nowPlayingMeta()
	if maxMeta := m.width - 6; maxMeta > 0 && visWidth(meta) > maxMeta {
		meta = truncate(meta, maxMeta)
	}
	iconPart, badge, titlePart, _, _, leftW := m.nowPlayingLeftLayout(meta)

	var left strings.Builder
	left.WriteString(st.accent.Render(iconPart))
	if badge != "" {
		left.WriteString(st.accent.Render(badge))
		left.WriteString(" ")
	}
	left.WriteString(st.text.Render(titlePart))
	gap := m.width - leftW - visWidth(meta) - 2
	if gap < 1 {
		gap = 1
	}
	return left.String() + strings.Repeat(" ", gap) + st.muted.Render(meta) + " "
}

func (m *Model) renderProgress() string {
	timeText := fmt.Sprintf("%s / %s", formatDuration(m.position), formatDuration(m.duration))
	barW := m.width - visWidth(timeText) - 4
	if barW < 10 {
		barW = 10
	}
	filled := progressFill(barW, m.position, m.duration)
	bar := st.accent.Render(strings.Repeat("─", filled)) +
		st.dim.Render(strings.Repeat("─", barW-filled))
	if startCol, endCol, ok := m.clipProgressSegments(barW); ok {
		var b strings.Builder
		for i := 0; i < barW; i++ {
			ch := "─"
			if i < startCol || i >= endCol {
				ch = "╌"
			}
			switch {
			case i == startCol:
				ch = "["
			case i == endCol-1:
				ch = "]"
			}
			if i < filled {
				b.WriteString(st.accent.Render(ch))
			} else {
				b.WriteString(st.dim.Render(ch))
			}
		}
		bar = b.String()
	}
	return " " + bar + "  " + st.muted.Render(timeText)
}

func (m *Model) renderHintLine() string {
	if m.prompt != promptNone {
		return st.warn.Render(truncate(" "+m.promptLine(), m.width))
	}
	left := st.dim.Render(" " + m.hintLine())
	right := ""
	switch {
	case m.note.text != "" && m.note.isErr:
		right = st.err.Render(m.note.text)
	case m.note.text != "" && m.note.isWarn:
		right = st.warn.Render(m.note.text)
	case m.note.text != "":
		right = st.ok.Render(m.note.text)
	case m.songsBusy:
		right = st.muted.Render("载入中…")
	case m.searchBusy:
		right = st.muted.Render("搜索中…")
	case m.syncStatusText() != "":
		right = st.muted.Render(m.syncStatusText())
	}
	if right == "" {
		return left
	}
	if m.view == viewLyrics {
		// 窄屏先保留复制结果等短提示。
		left = truncate(left, m.width-visWidth(right)-2)
	}
	gap := m.width - visWidth(left) - visWidth(right) - 1
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m *Model) renderBody(h int) []string {
	if fn := m.currentViewSpec().renderBody; fn != nil {
		return fn(m, h)
	}
	return nil
}
