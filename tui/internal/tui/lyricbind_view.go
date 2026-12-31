package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
)

// lyricBindLines 渲染歌词来源浮层。
func (m *Model) lyricBindLines() []string {
	lines, _ := m.lyricBindLayout()
	return lines
}

// lyricBindLayout 返回渲染行及候选/本机曲目列表首行在 box 内的行号（0-based）。
func (m *Model) lyricBindLayout() ([]string, int) {
	b := m.lyricBind
	if b == nil {
		return nil, -1
	}
	listStart := -1
	width := m.width - 6
	if width > 72 {
		width = 72
	}
	if width < 24 {
		width = max(16, m.width-2)
	}
	inner := width - 2
	title := "歌词来源 · " + truncate(b.song.DisplayTitle()+" · "+b.song.Artist, width-12)
	out := []string{boxTop(title, width)}

	current := "自动"
	if m.current != nil && m.current.ID == b.song.ID {
		if m.lyricSource != "" {
			current = m.lyricSource
		}
	}
	out = append(out, boxLine(st.muted.Render(truncate(
		fmt.Sprintf("当前：%s · 偏移 %s", current, signedSeconds(m.lyricOffsetMS)), inner-1)), inner))

	switch b.stage {
	case bindStagePreview:
		label := b.preview.Label
		if label == "" {
			label = "歌词预览"
		}
		out = append(out, boxLine(st.accent.Render(truncate(
			fmt.Sprintf("%s · 共 %d 行", label, b.preview.Count), inner-1)), inner))
		out = append(out, boxLine(st.dim.Render(strings.Repeat("─", max(1, inner-1))), inner))
		for i, line := range b.preview.Lines {
			if i >= 3 {
				break
			}
			out = append(out, boxLine(truncate(formatLyricLine(line), inner-1), inner))
		}
		if b.busy {
			out = append(out, boxLine(st.muted.Render("正在绑定…"), inner))
		}
		if b.err != "" {
			out = append(out, boxLine(st.err.Render(truncate(b.err, inner-1)), inner))
		}
		out = append(out, boxLine(st.dim.Render("enter 确认绑定 · esc 返回候选项"), inner))
	case bindStageInput:
		out = append(out, boxLine(st.dim.Render(b.inputHint), inner))
		out = append(out, boxLine(st.text.Render("> "+b.input+"▏"), inner))
		if b.err != "" {
			out = append(out, boxLine(st.err.Render(truncate(b.err, inner-1)), inner))
		}
		if b.previewPending {
			out = append(out, boxLine(st.muted.Render("正在获取预览… · esc 返回"), inner))
		} else {
			out = append(out, boxLine(st.dim.Render("enter 预览 · esc 返回"), inner))
		}
	case bindStageLocalSongs:
		out = append(out, boxLine(st.dim.Render("选择本机曲目：用它旁边的 .lrc 或内嵌歌词"), inner))
		if len(b.localSongs) == 0 {
			out = append(out, boxLine(st.muted.Render("曲库里还没有本地曲目，先添加文件夹歌单"), inner))
		} else {
			listStart = len(out)
		}
		start, end := windowAround(len(b.localSongs), b.localIdx, 8)
		for i := start; i < end; i++ {
			song := b.localSongs[i]
			line := truncate(song.DisplayTitle()+" · "+song.Artist, inner-1)
			if i == b.localIdx {
				out = append(out, boxLine(st.selected.Render(padRight(line, inner-1)), inner))
			} else {
				out = append(out, boxLine(line, inner))
			}
		}
		out = append(out, boxLine(st.dim.Render("↑/↓ 选择 · enter 预览 · u 输入路径 · esc 返回"), inner))
	default:
		// 编辑态把光标按真实位置插进搜索词中间，而不是永远追加在末尾。
		input := "搜索 " + b.query
		if b.editing {
			runes := []rune(b.query)
			pos := clampInt(b.cursor, 0, len(runes))
			input = "搜索 " + string(runes[:pos]) + "▏" + string(runes[pos:])
			out = append(out, boxLine(st.text.Render(truncate(input, inner-1)), inner))
		} else {
			out = append(out, boxLine(st.muted.Render(truncate(input+"  ·  / 编辑", inner-1)), inner))
		}
		out = append(out, boxLine(st.dim.Render(m.filterTabs(inner)), inner))
		out = append(out, boxLine(st.dim.Render(strings.Repeat("─", max(1, inner-1))), inner))
		if b.busy {
			out = append(out, boxLine(st.muted.Render("搜索中…"), inner))
		}
		if b.err != "" {
			out = append(out, boxLine(st.err.Render(truncate(b.err, inner-1)), inner))
		}
		if len(b.cands) == 0 && !b.busy {
			out = append(out, boxLine(st.muted.Render("没有候选；改用 / 改搜索词，或按 l / u 指定本地文件"), inner))
		} else if len(b.cands) > 0 {
			listStart = len(out)
		}
		start, end := windowAround(len(b.cands), b.idx, 8)
		for i := start; i < end; i++ {
			out = append(out, boxLine(m.renderLyricCandidate(b.cands[i], i == b.idx, inner), inner))
		}
		if b.editing {
			out = append(out, boxLine(st.dim.Render(truncate("enter 搜索 · ←/→ 移动 · ctrl+u 清空 · esc 退出编辑", inner-1)), inner))
		} else {
			out = append(out, boxLine(st.dim.Render(truncate("enter 绑定并预览 · / 改搜索词 · tab 切源 · l 本地 · u 链接/ID · n 关闭 · x 解除", inner-1)), inner))
		}
	}
	out = append(out, boxBottom(width))
	return out, listStart
}

// filterTabs 渲染来源筛选页签。
func (m *Model) filterTabs(inner int) string {
	tabs := m.lyricFilters()
	parts := make([]string, 0, len(tabs))
	active := 0
	for i, tab := range tabs {
		if m.lyricBind.filter == tab.ID {
			active = i
			parts = append(parts, "["+tab.Name+"]")
		} else {
			parts = append(parts, " "+tab.Name+" ")
		}
	}
	// 来源多于一行时，至少让当前选中的页签可见。
	if visWidth("来源 "+strings.Join(parts[:active+1], " ")) > inner-1 {
		parts = parts[active:]
	}
	return truncate("来源 "+strings.Join(parts, " "), inner-1)
}

// renderLyricCandidate 渲染一条候选项：标记 + 标题·歌手 + 时长 + 状态。
func (m *Model) renderLyricCandidate(c app.LyricCandidate, focused bool, inner int) string {
	mark := c.Mark
	if mark == "" {
		mark = "·"
	}
	badge := ""
	if c.HasSynced {
		badge = "同步歌词"
	} else if c.Known {
		badge = "无时间轴"
	}
	left := fmt.Sprintf(" ● %-4s %s · %s", mark, c.Title, c.Artist)
	if c.Duration > 0 {
		left += "  " + formatDuration(time.Duration(c.Duration)*time.Second)
	}
	if badge != "" {
		left += "  [" + badge + "]"
	}
	line := truncate(left, inner-1)
	if focused {
		return st.selected.Render(padRight(line, inner-1))
	}
	if badge == "无时间轴" {
		return st.dim.Render(line)
	}
	return line
}

// formatLyricLine 把一行歌词渲染成预览文本。
func formatLyricLine(line lyrics.Line) string {
	ms := line.StartMS
	text := fmt.Sprintf("[%02d:%02d.%02d] %s", ms/60000, ms/1000%60, ms%1000/10, line.Text)
	if line.Translation != "" {
		text += " / " + line.Translation
	}
	return text
}

// windowAround 返回以 idx 为中心、最多 limit 行的窗口。
func windowAround(total, idx, limit int) (int, int) {
	if total <= limit {
		return 0, total
	}
	start := idx - limit/2
	if start < 0 {
		start = 0
	}
	if start+limit > total {
		start = total - limit
	}
	return start, start + limit
}
