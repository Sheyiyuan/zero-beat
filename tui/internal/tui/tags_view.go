package tui

import (
	"fmt"
	"strings"
	"time"
)

func energyLabel(energy string) string {
	switch strings.ToLower(strings.TrimSpace(energy)) {
	case "low":
		return "低能量"
	case "medium":
		return "中能量"
	case "high":
		return "高能量"
	default:
		return "全部"
	}
}

func instrumentalLabel(v *bool) string {
	if v == nil {
		return "全部"
	}
	if *v {
		return "纯音乐"
	}
	return "人声"
}

func formatTagUpdatedAt(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts.Local().Format("2006-01-02 15:04")
	}
	return raw
}

// ---- 搜索页内联筛选条与底部 AI 语义预览 ----

func (m *Model) renderSearchFilterBar(width int) string {
	if m.searchMode == searchSource {
		return ""
	}
	if !m.tagFilter.active() {
		hint := " AI 标签筛选：ctrl+t / #（支持标签、能量、纯音乐与歌词语义检索）"
		return padRight(st.dim.Render(truncate(hint, width)), width)
	}
	parts := make([]string, 0, len(m.tagFilter.Tags)+3)
	if len(m.tagFilter.Tags) > 0 {
		pills := make([]string, 0, len(m.tagFilter.Tags))
		for _, t := range m.tagFilter.Tags {
			pills = append(pills, "#"+t)
		}
		modeTag := "AND"
		if m.tagFilter.MatchAnyTag {
			modeTag = "OR"
		}
		parts = append(parts, strings.Join(pills, " ")+" ("+modeTag+")")
	}
	if strings.TrimSpace(m.tagFilter.Energy) != "" {
		parts = append(parts, energyLabel(m.tagFilter.Energy))
	}
	if m.tagFilter.Instrumental != nil {
		parts = append(parts, instrumentalLabel(m.tagFilter.Instrumental))
	}
	left := " 筛选：" + strings.Join(parts, " · ")
	right := "ctrl+t 调整 · ctrl+x 清空"
	if m.searchEditing {
		right = "ctrl+t 调整"
	}
	maxLeft := max(8, width-visWidth(right)-3)
	leftText := truncate(left, maxLeft)
	gap := width - visWidth(leftText) - visWidth(right) - 1
	if gap < 2 {
		return padRight(st.accent.Render(truncate(left+" · "+right, width)), width)
	}
	line := st.accent.Render(leftText) + strings.Repeat(" ", gap) + st.dim.Render(right)
	return padRight(line, width)
}

func (m *Model) searchSemanticFooterLines(width, bodyH int) []string {
	if m.searchMode == searchSource || m.searchBusy || bodyH < 6 {
		return nil
	}
	if len(m.localResults) == 0 || m.searchIdx < 0 || m.searchIdx >= len(m.localSearchHits) {
		return nil
	}
	hit := m.localSearchHits[m.searchIdx]
	var lines []string

	// 第 1 行：AI 标签 + 能量/纯音乐属性
	var metaParts []string
	if len(hit.Tags) > 0 {
		pills := make([]string, 0, len(hit.Tags))
		for _, t := range hit.Tags {
			pills = append(pills, "#"+t)
		}
		metaParts = append(metaParts, strings.Join(pills, " "))
	}
	if strings.TrimSpace(hit.Energy) != "" {
		metaParts = append(metaParts, energyLabel(hit.Energy))
	}
	if hit.Instrumental != nil {
		metaParts = append(metaParts, instrumentalLabel(hit.Instrumental))
	}
	if len(metaParts) > 0 {
		text := " AI 标签：" + strings.Join(metaParts, " · ")
		lines = append(lines, padRight(st.accent.Render(truncate(text, width)), width))
	}

	// 第 2 行：优先展示命中歌词片段，其次展示 AI 摘要
	snippet := strings.TrimSpace(strings.ReplaceAll(hit.LyricSnippet, "\n", " / "))
	summary := strings.TrimSpace(strings.ReplaceAll(hit.Summary, "\n", " "))
	switch {
	case snippet != "" && summary != "":
		text := fmt.Sprintf(" 歌词命中：「%s」 · 摘要：%s", snippet, summary)
		lines = append(lines, padRight(st.muted.Render(truncate(text, width)), width))
	case snippet != "":
		text := fmt.Sprintf(" 歌词命中：「%s」", snippet)
		lines = append(lines, padRight(st.muted.Render(truncate(text, width)), width))
	case summary != "":
		text := " 摘要：" + summary
		lines = append(lines, padRight(st.muted.Render(truncate(text, width)), width))
	}

	if len(lines) > 2 {
		lines = lines[:2]
	}
	if bodyH-2-len(lines) < 1 {
		return nil
	}
	return lines
}

func (m *Model) searchListHeight(bodyH int) int {
	footer := m.searchSemanticFooterLines(m.width, bodyH)
	return max(1, bodyH-2-len(footer))
}

// ---- AI 标签筛选浮层 ----

func (m *Model) tagsFilterLines() []string {
	lines, _, _ := m.tagsFilterLayout()
	return lines
}

func (m *Model) tagsFilterLayout() (lines []string, listStart int, maxRows int) {
	f := m.tagsFilter
	if f == nil {
		return nil, -1, 0
	}
	width := clampInt(m.width-6, 36, 72)
	if width > m.width-2 && m.width > 18 {
		width = m.width - 2
	}
	inner := max(16, width-2)

	title := "AI 标签筛选 · 全部曲库"
	if f.playlistID != "" {
		name := strings.TrimSpace(f.playlistTitle)
		if name == "" {
			name = "当前歌单"
		}
		title = "AI 标签筛选 · " + truncate(name, max(8, inner-16))
	}
	out := []string{boxTop(title, width)}

	// 范围覆盖率 + 属性条件栏
	matchLabel := "AND"
	if f.matchAny {
		matchLabel = "OR"
	}
	metaLine := fmt.Sprintf("匹配(a): %s · 能量(e): %s · 类型(i): %s",
		matchLabel, energyLabel(f.energy), instrumentalLabel(f.instrumental))
	out = append(out, boxLine(st.accent.Render(truncate(metaLine, inner-1)), inner))

	if !f.busy && f.err == "" && f.facets.TotalCount > 0 {
		cov := fmt.Sprintf("已打标 %d/%d 首 · 纯音乐 %d · 人声 %d",
			f.facets.TaggedCount, f.facets.TotalCount, f.facets.InstrumentalCount, f.facets.VocalCount)
		out = append(out, boxLine(st.dim.Render(truncate(cov, inner-1)), inner))
	}

	if chosen := f.selectedTags(); len(chosen) > 0 {
		pills := make([]string, 0, len(chosen))
		for _, t := range chosen {
			pills = append(pills, "#"+t)
		}
		out = append(out, boxLine(st.ok.Render(truncate("已选："+strings.Join(pills, " "), inner-1)), inner))
	}

	maxRows = clampInt(m.height-11, 4, 14)
	listStart = -1
	switch {
	case f.busy:
		out = append(out, boxLine(st.muted.Render("正在加载 AI 语义标签…"), inner))
	case f.err != "":
		out = append(out, boxLine(st.err.Render(truncate("加载失败："+f.err, inner-1)), inner))
	case len(f.facets.Tags) == 0 && f.facets.TaggedCount == 0:
		out = append(out, boxLine(st.dim.Render("暂无 AI 语义标签，可通过 MCP 为曲库打标"), inner))
	case len(f.facets.Tags) == 0:
		out = append(out, boxLine(st.dim.Render("当前范围内暂无可用标签，可按 e/i 筛选能量或纯音乐"), inner))
	default:
		if f.cursor >= len(f.facets.Tags) {
			f.cursor = max(0, len(f.facets.Tags)-1)
		}
		listStart = len(out)
		start, end := windowRange(len(f.facets.Tags), f.cursor, maxRows)
		for i := start; i < end; i++ {
			item := f.facets.Tags[i]
			mark := "[ ]"
			if f.isSelected(item.Tag) {
				mark = "[x]"
			}
			countText := fmt.Sprintf("%d 首", item.Count)
			contentW := inner - 1
			tagMaxW := max(6, contentW-visWidth(mark)-visWidth(countText)-3)
			left := mark + " " + truncate("#"+item.Tag, tagMaxW)
			gap := max(1, contentW-visWidth(left)-visWidth(countText))
			row := left + strings.Repeat(" ", gap) + countText
			if i == f.cursor {
				out = append(out, boxLine(st.selected.Render(padRight(row, contentW)), inner))
			} else if f.isSelected(item.Tag) {
				out = append(out, boxLine(st.accent.Render(row), inner))
			} else {
				out = append(out, boxLine(row, inner))
			}
		}
	}

	hint := "space 勾选 · a AND/OR · e 能量 · i 纯音乐 · c 清空 · enter 应用 · esc 关闭"
	if _, hasPl := m.currentPlaylist(); hasPl {
		hint = "space 勾选 · a/e/i 条件 · r 切范围 · c 清空 · enter 应用 · esc 关闭"
	}
	out = append(out, boxLine(st.dim.Render(truncate(hint, inner-1)), inner))
	out = append(out, boxBottom(width))
	return out, listStart, maxRows
}

// ---- 单曲 AI 标签与摘要详情浮层 ----

func (m *Model) trackTagsLines() []string {
	lines, _, _ := m.trackTagsLayout()
	return lines
}

func (m *Model) trackTagsLayout() (lines []string, listStart int, maxRows int) {
	t := m.trackTags
	if t == nil {
		return nil, -1, 0
	}
	width := clampInt(m.width-6, 36, 72)
	if width > m.width-2 && m.width > 18 {
		width = m.width - 2
	}
	inner := max(16, width-2)

	out := []string{boxTop("AI 标签与摘要", width)}
	songLine := t.song.DisplayTitle()
	if strings.TrimSpace(t.song.Artist) != "" {
		songLine += " · " + t.song.Artist
	}
	out = append(out, boxLine(st.accent.Render(truncate(songLine, inner-1)), inner))

	maxRows = clampInt(m.height-12, 3, 10)
	listStart = -1
	switch {
	case t.busy:
		out = append(out, boxLine(st.muted.Render("正在读取曲目 AI 标签…"), inner))
	case t.err != "":
		out = append(out, boxLine(st.err.Render(truncate("读取失败："+t.err, inner-1)), inner))
	case !t.detail.Found:
		out = append(out, boxLine(st.dim.Render("该曲目暂无 AI 语义标签，可通过 MCP 为曲库打标"), inner))
	default:
		var badges []string
		if t.detail.Instrumental != nil {
			badges = append(badges, instrumentalLabel(t.detail.Instrumental))
		}
		if strings.TrimSpace(t.detail.Energy) != "" {
			badges = append(badges, energyLabel(t.detail.Energy))
		}
		if ts := formatTagUpdatedAt(t.detail.UpdatedAt); ts != "" {
			badges = append(badges, "更新于 "+ts)
		}
		if len(badges) > 0 {
			out = append(out, boxLine(st.muted.Render(truncate(strings.Join(badges, " · "), inner-1)), inner))
		}
		if summary := strings.TrimSpace(t.detail.Summary); summary != "" {
			for _, wline := range wrapText("摘要："+summary, max(12, inner-1)) {
				out = append(out, boxLine(st.text.Render(wline), inner))
			}
		}
		if len(t.detail.Tags) == 0 {
			out = append(out, boxLine(st.dim.Render("未设置结构化标签"), inner))
		} else {
			out = append(out, boxLine(st.dim.Render("标签（按 enter 直接按该标签检索）："), inner))
			if t.cursor >= len(t.detail.Tags) {
				t.cursor = max(0, len(t.detail.Tags)-1)
			}
			listStart = len(out)
			start, end := windowRange(len(t.detail.Tags), t.cursor, maxRows)
			for i := start; i < end; i++ {
				row := "▸ #" + t.detail.Tags[i]
				if i == t.cursor {
					out = append(out, boxLine(st.selected.Render(padRight(truncate(row, inner-1), inner-1)), inner))
				} else {
					out = append(out, boxLine(st.accent.Render(truncate(row, inner-1)), inner))
				}
			}
		}
	}

	hint := "esc 关闭"
	if !t.busy && t.detail.Found && len(t.detail.Tags) > 0 {
		hint = "↑/↓ 选标签 · enter 按该标签检索 · esc 关闭"
	}
	out = append(out, boxLine(st.dim.Render(truncate(hint, inner-1)), inner))
	out = append(out, boxBottom(width))
	return out, listStart, maxRows
}
