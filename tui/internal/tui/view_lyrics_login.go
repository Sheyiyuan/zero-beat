package tui

import (
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

// ---- 歌词 ----

// lyricRow 是歌词页的一行显示单元；译文紧跟在原文下一行，滚动时保持同步。
type lyricRow struct {
	text        string
	lineIdx     int
	translation bool
}

func (m *Model) lyricRows() ([]lyricRow, int) {
	capacity := len(m.lyricLines)
	if !m.lyricHideTranslation {
		capacity *= 2
	}
	rows := make([]lyricRow, 0, capacity)
	current := -1
	for i, line := range m.lyricLines {
		if i == m.lyricIdx {
			current = len(rows)
		}
		rows = append(rows, lyricRow{text: line.Text, lineIdx: i})
		if m.lyricHideTranslation {
			continue
		}
		if t := lyricTranslation(line); t != "" {
			rows = append(rows, lyricRow{text: t, lineIdx: i, translation: true})
		}
	}
	return rows, current
}

// lyricWindow 返回当前高度下可见的歌词行与起始下标。
// 焦点行固定居中，两端允许负起点/超出（渲染成留白行），不再有视口偏移。
func (m *Model) lyricWindow(h int) ([]lyricRow, int) {
	rows, _ := m.lyricRows()
	if len(rows) == 0 {
		return nil, 0
	}
	line := m.lyricFocusLine()
	focusRow := 0
	for i, row := range rows {
		if row.lineIdx == line && !row.translation {
			focusRow = i
			break
		}
	}
	return rows, focusRow - h/2
}

func (m *Model) renderLyricsView(h int) []string {
	out := make([]string, 0, h)
	if len(m.lyricLines) == 0 {
		hint := m.platformLyricName() + "与 LRCLIB 都没有收录"
		if m.lyricSource != "" {
			hint = "歌词来源：" + m.lyricSource
		}
		out = append(out, "", "", centerText(st.dim.Render("暂无歌词"), m.width), "",
			centerText(st.dim.Render(hint), m.width), "",
			centerText(st.dim.Render(m.firstKey(keymap.BindLyrics)+" 可手动指定歌词来源，< > 可调整偏移"), m.width))
		return out
	}

	// 最后一行留给来源/偏移；歌词本身少显示一行。
	contentH := h - 1
	if contentH < 1 {
		contentH = 1
	}
	rows, start := m.lyricWindow(contentH)
	progress := lyricProgress(m.lyricLines, m.lyricIdx,
		int(m.position/time.Millisecond), int(m.duration/time.Millisecond))
	focusLine := m.lyricFocusLine()
	textW := max(1, m.width-rowMarkerW)
	for i := 0; i < contentH; i++ {
		idx := start + i
		if idx < 0 || idx >= len(rows) {
			out = append(out, "")
			continue
		}
		row := rows[idx]
		text := truncate(row.text, textW)
		focused := row.lineIdx == focusLine && !row.translation
		playing := row.lineIdx == m.lyricIdx && !row.translation
		gutter := rowMarker(!row.translation && m.lyricSelection[row.lineIdx], playing)
		switch {
		case playing:
			// 逐字歌词走 renderYRCLine，普通 LRC 回退整行渐变；焦点与播放行重合时保持高亮（不做灰底）。
			var styled string
			if row.lineIdx >= 0 && row.lineIdx < len(m.lyricLines) && len(m.lyricLines[row.lineIdx].Words) > 0 {
				styled = renderYRCLine(
					m.lyricLines[row.lineIdx].Words,
					int64(m.position/time.Millisecond),
					curPalette.text,
					curPalette.accent,
				)
			}
			if styled == "" {
				styled = gradientText(text, progress, curPalette.text, curPalette.accent)
			} else {
				styled = truncate(styled, textW)
			}
			out = append(out, gutter+centerText(styled, textW))
		case focused:
			// 浏览态：中央焦点行用灰底，蓝色只留给「正在播放」。
			line := padRight(gutter+centerText(text, textW), m.width)
			out = append(out, st.playing.Render(line))
		case row.translation:
			out = append(out, gutter+centerText(st.dim.Render(text), textW))
		case row.lineIdx < m.lyricIdx:
			out = append(out, gutter+centerText(st.dim.Render(text), textW))
		default:
			out = append(out, gutter+centerText(st.muted.Render(text), textW))
		}
	}
	out = append(out, m.lyricSourceLine())
	return out
}

// lyricSourceLine 是歌词页底部的来源与偏移状态行。
func (m *Model) lyricSourceLine() string {
	label := m.lyricSource
	if label == "" {
		label = "未找到歌词"
	}
	if m.lyricBound {
		label = "已绑定 · " + strings.TrimPrefix(label, "绑定 · ")
	}
	offset := ""
	if m.lyricOffsetMS != 0 {
		offset = " · 偏移 " + signedSeconds(m.lyricOffsetMS)
	}
	if m.lyricDegraded {
		label += "（已回退）"
	}
	origNote := ""
	if m.current != nil && strings.TrimSpace(m.current.CustomTitle) != "" && strings.TrimSpace(m.current.Title) != "" {
		origNote = " · 原标题：" + contentOneLine(m.current.Title)
	}
	left := st.dim.Render(" " + label + offset + origNote)
	right := st.dim.Render(m.firstKey(keymap.BindLyrics) + " 歌词来源 ")
	gap := m.width - visWidth(left) - visWidth(right)
	if gap < 1 {
		gap = 1
	}
	return truncate(left+strings.Repeat(" ", gap)+right, m.width)
}

// ---- 帮助 ----

func (m *Model) renderHelp(h int) []string {
	lines := m.helpLines(m.width)
	if h <= 0 {
		return nil
	}
	maxOffset := len(lines) - h
	if maxOffset < 0 {
		maxOffset = 0
	}
	offset := m.helpOffset
	if offset < 0 {
		offset = 0
	}
	if offset > maxOffset {
		offset = maxOffset
	}
	end := offset + h
	if end > len(lines) {
		end = len(lines)
	}
	return lines[offset:end]
}

// ---- 登录 ----

// qrLinesFor 选出当前终端高度放得下的二维码（优先完整链接，其次去掉跟踪参数）。
func (m *Model) qrLinesFor(h int) []string {
	split := func(art string) []string {
		if art == "" {
			return nil
		}
		return strings.Split(strings.TrimRight(art, "\n"), "\n")
	}
	for _, art := range []string{m.qrASCII, m.qrASCIICompact} {
		lines := split(art)
		if len(lines) > 0 && len(lines) <= h {
			return lines
		}
	}
	return nil
}

func (m *Model) renderLogin(h int) []string {
	name := m.sourceName(m.loginSource)
	accounts := m.accountStatusLines()
	panelTitle := st.muted.Render(" 账户 · 多音源 · " + m.firstKey(keymap.Source) + " 切换登录源")

	if u, ok := m.userFor(m.loginSource); ok {
		return m.renderLoggedIn(h, u, name)
	}

	if m.qrASCII == "" && m.qrASCIICompact == "" {
		out := []string{panelTitle}
		out = append(out, accounts...)
		out = append(out, "", st.dim.Render(" 正在获取二维码…"), st.dim.Render(" s 切换登录源 · r 重新获取"))
		return out
	}

	qrLines := m.qrLinesFor(h)
	if len(qrLines) == 0 {
		out := []string{panelTitle}
		out = append(out, accounts...)
		out = append(out, "", st.warn.Render(" 终端放不下二维码，按 "+m.firstKey(keymap.LoginImage)+" 打开二维码图片扫码"))
		if m.qrPath != "" {
			out = append(out, st.dim.Render(" 图片："+m.qrPath))
		}
		if m.qr != nil && m.qr.URL != "" {
			out = append(out, "", st.text.Render(" 也可以把链接复制到浏览器打开："), st.accent.Render(" "+m.qr.URL))
		}
		return out
	}

	qrW := 0
	for _, line := range qrLines {
		if w := visWidth(line); w > qrW {
			qrW = w
		}
	}

	status := m.qrStatus
	if status == "" {
		status = "等待扫码"
	}
	// 右侧留给文字的空间；底部快捷键提示较长，按实际宽度换行，避免被截断。
	rightW := m.width - (qrW + 2)
	textW := rightW - 2
	if textW < 1 {
		textW = 1
	}
	right := []string{panelTitle}
	right = append(right, accounts...)
	right = append(right,
		"",
		"  "+st.accent.Render("扫码登录 "+name),
		"  "+st.accent.Render(status),
		"",
		"  "+st.text.Render("1. 打开 "+m.loginAppName(m.loginSource)),
		"  "+st.text.Render("2. 右上角「扫一扫」"),
		"  "+st.text.Render("3. 确认登录"),
		"",
	)
	for _, line := range wrapText("登录后可读取歌单/收藏夹与高音质音轨", textW) {
		right = append(right, "  "+st.dim.Render(line))
	}
	hint := m.firstKey(keymap.Refresh) + " 重新获取 · " +
		m.firstKey(keymap.Source) + " 切换音源 · " +
		m.firstKey(keymap.LoginImage) + " 二维码图片 · " +
		m.firstKey(keymap.Logout) + " 退出当前源"
	for _, line := range wrapText(hint, textW) {
		right = append(right, "  "+st.dim.Render(line))
	}

	out := make([]string, 0, h)
	rows := max(len(qrLines), len(right))
	for i := 0; i < rows && len(out) < h; i++ {
		left := ""
		if i < len(qrLines) {
			left = "  " + st.text.Render(qrLines[i])
		}
		r := ""
		if i < len(right) {
			r = right[i]
		}
		out = append(out, padRight(left, qrW+2)+r)
	}
	return out
}

func (m *Model) renderLoggedIn(h int, u source.User, sourceName string) []string {
	name := strings.TrimSpace(u.Name)
	if name == "" {
		name = "（未命名账号）"
	}
	uid := strings.TrimSpace(u.ID)
	if uid == "" {
		uid = "—"
	}
	leftW := 36
	if leftW > m.width/2 {
		leftW = m.width / 2
	}
	if leftW < 24 {
		leftW = 24
	}
	left := []string{
		"  " + st.ok.Render("已登录"),
		"",
		"  " + st.muted.Render("用户名"),
		"  " + st.title.Render(name),
		"",
		"  " + st.muted.Render("UID"),
		"  " + st.text.Render(uid),
		"",
		"  " + st.muted.Render("登录源"),
		"  " + st.text.Render(sourceName),
		"",
		"  " + st.dim.Render(m.firstKey(keymap.Logout)+" 退出当前账号 · "+m.firstKey(keymap.Up)+"/"+m.firstKey(keymap.Down)+" 切换账号"),
	}
	right := []string{st.muted.Render(" 账户 · 多音源 · " + m.firstKey(keymap.Source) + " 切换登录源")}
	right = append(right, m.accountStatusLines()...)
	right = append(right,
		"",
		"  "+st.muted.Render("当前账号"),
		"  "+st.text.Render(name),
		"",
		"  "+st.text.Render(m.firstKey(keymap.Up)+"/"+m.firstKey(keymap.Down)+" 切换登录源"),
		"  "+st.text.Render(m.firstKey(keymap.Refresh)+" 刷新账号信息"),
		"  "+st.text.Render(m.firstKey(keymap.Logout)+" 退出当前账号"),
		"  "+st.text.Render(m.firstKey(keymap.HelpPopup)+" 快捷键"),
	)
	out := make([]string, 0, h)
	rows := max(len(left), len(right))
	for i := 0; i < rows && len(out) < h; i++ {
		l := ""
		if i < len(left) {
			l = "  " + left[i]
		}
		r := ""
		if i < len(right) {
			r = right[i]
		}
		out = append(out, padRight(l, leftW+2)+r)
	}
	return out
}

// accountStatusLines 同时列出两个平台的登录状态，不随当前扫码源切换而隐藏。
func (m *Model) accountStatusLines() []string {
	ids := m.accountSourceIDs()
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		name := m.sourceName(id)
		u, logged := m.userFor(id)
		marker := "  "
		if id == m.loginSource {
			marker = "▶ "
		}
		state := st.dim.Render("未登录")
		if logged {
			who := u.Name
			if who == "" {
				who = "已登录"
			}
			state = st.ok.Render("已登录") + st.dim.Render(" · "+who)
		}
		out = append(out, "  "+st.accent.Render(marker)+st.text.Render(padRight(name, 10))+state)
	}
	return out
}
