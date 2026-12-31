package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

const (
	rowHistoryMetaW = 22
	rowHistoryTimeW = 11
)

type historyHeaderSpan struct {
	start int
	width int
	valid bool
}

type historyHeaderInfo struct {
	line       string
	tabs       [historyTabCount]historyHeaderSpan
	filterSpan historyHeaderSpan
}

func (m *Model) historyHeader(mainW int) historyHeaderInfo {
	var info historyHeaderInfo
	var b strings.Builder
	col := 0

	writePlain := func(s string, rendered string) {
		b.WriteString(rendered)
		col += visWidth(s)
	}

	writePlain(" ", " ")
	for i := historyTab(0); i < historyTabCount; i++ {
		if i > 0 {
			writePlain(" · ", st.dim.Render(" · "))
		}
		label := i.label()
		if m.history.tab == i {
			text := "[" + label + "]"
			info.tabs[i] = historyHeaderSpan{start: col, width: visWidth(text), valid: col < mainW}
			style := st.accent
			if m.libraryFocus != focusSongs {
				style = st.text
			}
			writePlain(text, style.Render(text))
		} else {
			info.tabs[i] = historyHeaderSpan{start: col, width: visWidth(label), valid: col < mainW}
			writePlain(label, st.muted.Render(label))
		}
	}

	var pill string
	switch m.history.tab {
	case historyTabRecent:
		if m.historyDedupe() {
			pill = "[去重]"
		} else {
			pill = "[流水]"
		}
	case historyTabTimeline:
		pill = "[筛选:" + m.history.eventFilter.label() + "]"
	}
	if pill != "" && col+2+visWidth(pill) <= mainW {
		writePlain("  ", "  ")
		info.filterSpan = historyHeaderSpan{start: col, width: visWidth(pill), valid: true}
		writePlain(pill, st.accent.Render(pill))
	}

	suffix := ""
	switch {
	case m.history.busy:
		suffix = " · 载入中…"
	case m.history.tab == historyTabRecent:
		unit := "首"
		if m.history.dedupeOff {
			unit = "条"
		}
		suffix = fmt.Sprintf(" · %d %s", len(m.history.recent), unit)
		if n := m.selectionCount(); n > 0 {
			suffix += fmt.Sprintf(" · 已选 %d", n)
		}
	case m.history.tab == historyTabTimeline:
		suffix = fmt.Sprintf(" · %d 条", len(m.filteredHistoryEvents()))
	case m.history.tab == historyTabStats && m.history.statsLoaded:
		suffix = fmt.Sprintf(" · %d 次 · %s", m.history.stats.TotalPlays, formatHumanDuration(time.Duration(m.history.stats.TotalPlayedMS)*time.Millisecond))
	}
	if suffix != "" && col+visWidth(suffix) <= mainW {
		writePlain(suffix, st.muted.Render(suffix))
	}
	const keyHint = " · s/ctrl+e 切换"
	if col+visWidth(keyHint) <= mainW {
		writePlain(keyHint, st.dim.Render(keyHint))
	}

	info.line = truncate(b.String(), mainW)
	return info
}

func (m *Model) renderHistoryPane(h, mainW int) []string {
	out := make([]string, 0, h)
	header := m.historyHeader(mainW)
	out = append(out, header.line)
	listH := max(0, h-1)
	if listH == 0 {
		return out
	}

	if m.history.err != "" && !m.historyHasCurrentData() {
		out = append(out, "", st.err.Render(truncate(" 加载失败："+m.history.err, mainW)))
		out = append(out, st.dim.Render(truncate(" 按 r 重试", mainW)))
		return out
	}

	switch m.history.tab {
	case historyTabTimeline:
		return append(out, m.renderHistoryTimeline(listH, mainW)...)
	case historyTabStats:
		return append(out, m.renderHistoryStats(listH, mainW)...)
	default:
		return append(out, m.renderHistoryRecent(listH, mainW)...)
	}
}

func (m *Model) historyHasCurrentData() bool {
	switch m.history.tab {
	case historyTabTimeline:
		return len(m.history.events) > 0
	case historyTabStats:
		return m.history.statsLoaded
	default:
		return len(m.history.recent) > 0
	}
}

func (m *Model) renderHistoryRecent(listH, mainW int) []string {
	if len(m.history.recent) == 0 {
		if m.history.busy {
			return []string{"", st.dim.Render(" 正在读取最近播放…")}
		}
		return []string{
			"",
			st.dim.Render(" 还没有播放记录"),
			st.dim.Render(" 播放任意歌曲后会自动记录最近播放、操作时间线与听歌统计"),
		}
	}
	now := time.Now()
	start, end := m.windowRangeKeep(scrollHistoryRecent, len(m.history.recent), m.songIdx, listH)
	rows := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		e := m.history.recent[i]
		s := e.Song
		playing := m.current != nil && s.ID != "" && s.ID == m.current.ID
		selected := m.libraryFocus == focusSongs && i == m.songIdx
		rows = append(rows, m.renderSongRow(songRowSpec{
			Playing:    playing,
			Selected:   selected,
			Marked:     m.isSongSelected(s),
			Downloaded: m.isDownloaded(s),
			Tag:        m.sourceMark(source.ID(s.Source)),
			Index:      i + 1,
			Title:      formatSongTitle(s),
			Artist:     s.Artist,
			Meta:       formatRecentPlayMeta(e),
			MetaW:      rowHistoryMetaW,
			Extra:      formatHistoryTimestamp(e.StartedAt, now),
			ExtraW:     rowHistoryTimeW,
			MetaErr:    e.EndReason == "interrupted" || e.EndReason == "failed",
			Marquee:    selected,
		}, mainW))
	}
	return rows
}

func (m *Model) renderHistoryTimeline(listH, mainW int) []string {
	events := m.filteredHistoryEvents()
	if len(events) == 0 {
		if m.history.busy {
			return []string{"", st.dim.Render(" 正在读取完整操作时间线…")}
		}
		if len(m.history.events) > 0 {
			return []string{
				"",
				st.dim.Render(" 当前筛选「" + m.history.eventFilter.label() + "」下暂无记录"),
				st.dim.Render(" 按 o 切换筛选（全部 / 仅播放 / 仅队列 / 仅曲库信号）"),
			}
		}
		return []string{
			"",
			st.dim.Render(" 还没有操作时间线记录"),
			st.dim.Render(" 播控、切模式、调整队列与曲库偏好信号都会按时间记录在这里"),
		}
	}
	now := time.Now()
	m.history.eventIdx = clampInt(m.history.eventIdx, 0, len(events)-1)
	start, end := m.windowRangeKeep(scrollHistoryEvents, len(events), m.history.eventIdx, listH)
	rows := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		rows = append(rows, m.renderHistoryEventRow(events[i], i == m.history.eventIdx && m.libraryFocus == focusSongs, mainW, now))
	}
	return rows
}

func (m *Model) renderHistoryEventRow(ev historyEventItem, selected bool, width int, now time.Time) string {
	if width <= 0 {
		return ""
	}
	clock := formatEventClock(ev.TS, now)
	label := "[" + historyEventLabel(ev) + "]"
	detail := historyEventDetail(ev)
	title := strings.TrimSpace(ev.SongTitle)
	if ev.SongID != "" {
		if s, ok := m.resolveHistorySong(ev.SongID, ev.SongTitle, ev.SongArtist, ev.SongSource, ev.DurationMS); ok && s.DisplayTitle() != "" {
			title = s.DisplayTitle()
		}
	}
	if title != "" && ev.SongSource != "" {
		title = "[" + m.sourceMark(source.ID(ev.SongSource)) + "] " + title
	}
	if title != "" && strings.TrimSpace(ev.SongArtist) != "" {
		title += " — " + strings.TrimSpace(ev.SongArtist)
	}

	const clockW = 11
	const labelW = 12
	body := title
	if detail != "" {
		if body != "" {
			body += " · " + detail
		} else {
			body = detail
		}
	}

	if selected {
		plain := " " + padRight(clock, clockW) + " " + padRight(label, labelW) + " " + body
		return st.selected.Render(padRight(plain, width))
	}

	labelStyle := st.muted
	switch app.ActivityEventType(ev.EventType) {
	case app.EventSessionInterrupted, app.EventPlayFailed:
		labelStyle = st.err
	case app.EventPlayStart, app.EventTrackComplete, app.EventReplay, app.EventSessionRestore:
		labelStyle = st.accent
	case app.EventModeChange:
		if to := payloadStr(ev.Payload, "to"); to == "repeat_one" || to == "loop_one" {
			labelStyle = st.accent
		}
	case app.EventPause, app.EventTrackSkip, app.EventSeek:
		labelStyle = st.warn
	case app.EventPlaylistAdd, app.EventAliasSet, app.EventSongHide, app.EventSongUnhide, app.EventClipEdit:
		labelStyle = st.ok
	}

	var b strings.Builder
	b.WriteString(" ")
	b.WriteString(st.dim.Render(padRight(clock, clockW)))
	b.WriteString(" ")
	b.WriteString(labelStyle.Render(padRight(label, labelW)))
	b.WriteString(" ")
	rem := width - 1 - clockW - 1 - labelW - 1
	if rem > 0 {
		if title != "" && detail != "" {
			titlePart := truncate(title, rem)
			b.WriteString(st.text.Render(titlePart))
			left := rem - visWidth(titlePart)
			if left > 3 {
				b.WriteString(st.dim.Render(truncate(" · "+detail, left)))
			}
		} else if title != "" {
			b.WriteString(st.text.Render(truncate(title, rem)))
		} else {
			b.WriteString(st.muted.Render(truncate(detail, rem)))
		}
	}
	return padRight(b.String(), width)
}

type historyStatsRow struct {
	plain    string
	styled   string
	song     *store.Song
	songIdx  int
	isHeader bool
}

func (m *Model) historyStatsRows(width int) []historyStatsRow {
	s := m.history.stats
	if !m.history.statsLoaded || (s.TotalPlays == 0 && len(s.TopSongs) == 0 && len(s.ByEventType) == 0) {
		return nil
	}
	rows := make([]historyStatsRow, 0, 32)
	addHeader := func(title string) {
		rows = append(rows, historyStatsRow{
			plain:    " " + title,
			styled:   st.accent.Render(" " + title),
			songIdx:  -1,
			isHeader: true,
		})
	}
	addLine := func(plain, styled string) {
		rows = append(rows, historyStatsRow{plain: plain, styled: styled, songIdx: -1})
	}
	addBlank := func() {
		rows = append(rows, historyStatsRow{plain: "", styled: "", songIdx: -1})
	}

	addHeader("听歌概览")
	overview1 := fmt.Sprintf("   总收听时长 %s  ·  总播放 %d 次  ·  独立曲目 %d 首",
		formatHumanDuration(time.Duration(s.TotalPlayedMS)*time.Millisecond),
		s.TotalPlays,
		s.UniqueSongs,
	)
	addLine(overview1, st.text.Render(truncate(overview1, width)))

	overview2 := fmt.Sprintf("   完播 %d  ·  切歌 %d  ·  硬退出 %d  ·  重播 %d  ·  切单曲循环 %d",
		s.CompletedCount,
		s.SkippedCount,
		s.InterruptedCount,
		s.ReplayCount,
		s.RepeatOneSwitches,
	)
	addLine(overview2, st.muted.Render(truncate(overview2, width)))

	if len(s.TopSongs) > 0 {
		addBlank()
		addHeader("热门曲目（Enter / 双击直接播放）")
		for i, item := range s.TopSongs {
			song, _ := m.resolveHistorySong(item.SongID, item.Title, item.Artist, item.Source, 0)
			if item.CustomTitle != "" {
				song.CustomTitle = item.CustomTitle
			}
			playing := m.current != nil && song.ID != "" && song.ID == m.current.ID
			marker := "  "
			if playing {
				marker = "▶ "
			}
			tag := "[" + m.sourceMark(source.ID(song.Source)) + "]"
			title := song.DisplayTitle()
			if title == "" {
				title = item.Title
			}
			meta := fmt.Sprintf("×%d · %s", item.PlayCount, formatHumanDuration(time.Duration(item.PlayedMS)*time.Millisecond))
			if item.Completed > 0 {
				meta += fmt.Sprintf(" · 完播 %d", item.Completed)
			}
			artist := strings.TrimSpace(item.Artist)
			lineTitle := title
			if artist != "" {
				lineTitle += " — " + artist
			}
			plain := fmt.Sprintf(" %s%2d. %s %s  %s", marker, i+1, tag, lineTitle, meta)
			styled := m.renderSongRow(songRowSpec{
				Playing:    playing,
				Downloaded: m.isDownloaded(song),
				Tag:        m.sourceMark(source.ID(song.Source)),
				Index:      i + 1,
				Title:      title,
				Artist:     artist,
				Meta:       meta,
				MetaW:      22,
			}, width)
			songCopy := song
			rows = append(rows, historyStatsRow{
				plain:   plain,
				styled:  styled,
				song:    &songCopy,
				songIdx: i,
			})
		}
	}

	if len(s.TopArtists) > 0 {
		addBlank()
		addHeader("热门歌手 / UP 主")
		for i, a := range s.TopArtists {
			plain := fmt.Sprintf("   %2d. %s  ·  %d 次  ·  %s",
				i+1, a.Artist, a.PlayCount, formatHumanDuration(time.Duration(a.PlayedMS)*time.Millisecond))
			addLine(plain, st.text.Render(truncate(plain, width)))
		}
	}

	if len(s.BySource) > 0 {
		addBlank()
		addHeader("来源占比")
		type srcEntry struct {
			key, label string
			count      int
		}
		entries := make([]srcEntry, 0, len(s.BySource))
		total, labelWidth := 0, 8
		for k, v := range s.BySource {
			if v <= 0 {
				continue
			}
			label := m.historySourceLabel(k)
			labelWidth = max(labelWidth, visWidth(label))
			entries = append(entries, srcEntry{key: k, label: label, count: v})
			total += v
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].count != entries[j].count {
				return entries[i].count > entries[j].count
			}
			return entries[i].key < entries[j].key
		})
		labelWidth = min(labelWidth, max(8, width-38))
		for _, e := range entries {
			pct := 0.0
			if total > 0 {
				pct = float64(e.count) * 100 / float64(total)
			}
			barW := 16
			filled := int(pct/100*float64(barW) + 0.5)
			filled = clampInt(filled, 0, barW)
			bar := strings.Repeat("█", filled) + strings.Repeat("░", barW-filled)
			label := padRight(e.label, labelWidth)
			plain := fmt.Sprintf("   %s %s %4.1f%% (%d 次)", label, bar, pct, e.count)
			styled := "   " + st.text.Render(label) + " " + st.accent.Render(strings.Repeat("█", filled)) +
				st.dim.Render(strings.Repeat("░", barW-filled)) +
				st.muted.Render(fmt.Sprintf(" %4.1f%% (%d 次)", pct, e.count))
			addLine(plain, truncate(styled, width))
		}
	}

	return rows
}

func (m *Model) renderHistoryStats(listH, mainW int) []string {
	rows := m.historyStatsRows(mainW)
	if len(rows) == 0 {
		if m.history.busy {
			return []string{"", st.dim.Render(" 正在聚合听歌统计…")}
		}
		return []string{
			"",
			st.dim.Render(" 还没有听歌统计数据"),
			st.dim.Render(" 播放歌曲后将自动统计总收听时长、热门曲目、热门歌手与来源占比"),
		}
	}
	m.history.statsIdx = clampInt(m.history.statsIdx, 0, len(rows)-1)
	start, end := m.windowRangeKeep(scrollHistoryStats, len(rows), m.history.statsIdx, listH)
	out := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		r := rows[i]
		if m.libraryFocus == focusSongs && i == m.history.statsIdx {
			out = append(out, st.selected.Render(padRight(r.plain, mainW)))
			continue
		}
		out = append(out, padRight(r.styled, mainW))
	}
	return out
}

func (m *Model) historyHitZones(top, bodyH, x, w int) []hitZone {
	var zones []hitZone
	hdr := m.historyHeader(w)
	for i := historyTab(0); i < historyTabCount; i++ {
		sp := hdr.tabs[i]
		if sp.valid && sp.width > 0 {
			zones = append(zones, hitZone{
				target: hitHistoryTab, x: x + sp.start, y: top, w: sp.width, h: 1, index: int(i),
			})
		}
	}
	if hdr.filterSpan.valid && hdr.filterSpan.width > 0 {
		zones = append(zones, hitZone{
			target: hitHistoryFilter, x: x + hdr.filterSpan.start, y: top, w: hdr.filterSpan.width, h: 1,
		})
	}

	listH := max(0, bodyH-1)
	if listH > 0 {
		switch m.history.tab {
		case historyTabRecent:
			start, end := m.windowRangeKeep(scrollHistoryRecent, len(m.history.recent), m.songIdx, listH)
			for i := start; i < end; i++ {
				zones = append(zones, hitZone{
					target: hitLibrarySong, x: x, y: top + 1 + (i - start), w: w, h: 1, index: i,
				})
			}
		case historyTabTimeline:
			events := m.filteredHistoryEvents()
			start, end := m.windowRangeKeep(scrollHistoryEvents, len(events), m.history.eventIdx, listH)
			for i := start; i < end; i++ {
				zones = append(zones, hitZone{
					target: hitHistoryEvent, x: x, y: top + 1 + (i - start), w: w, h: 1, index: i,
				})
			}
		case historyTabStats:
			rows := m.historyStatsRows(w)
			start, end := m.windowRangeKeep(scrollHistoryStats, len(rows), m.history.statsIdx, listH)
			for i := start; i < end; i++ {
				zones = append(zones, hitZone{
					target: hitHistoryStatsRow, x: x, y: top + 1 + (i - start), w: w, h: 1, index: i,
				})
			}
		}
	}
	zones = append(zones, hitZone{
		target: hitHistoryPane, x: x, y: top, w: w, h: bodyH,
	})
	return zones
}

func (m *Model) historyHintLine() string {
	if m.libraryFocus == focusPlaylists {
		return "↑/↓ 选歌单 · → 进入播放记录 · s/ctrl+e 切子视图 · " + m.firstKey(keymap.Refresh) + " 刷新 · " + m.firstKey(keymap.HelpPopup) + " 帮助"
	}
	switch m.history.tab {
	case historyTabTimeline:
		return "enter 播放曲目 · s/ctrl+e 切视图(最近/时间线/统计) · o 筛选(" + m.history.eventFilter.label() + ") · " + m.firstKey(keymap.Refresh) + " 刷新 · " + m.firstKey(keymap.HelpPopup) + " 帮助"
	case historyTabStats:
		return "enter 播热门曲目 · s/ctrl+e 切视图(最近/时间线/统计) · ↑/↓ 滚动 · " + m.firstKey(keymap.Refresh) + " 刷新 · " + m.firstKey(keymap.HelpPopup) + " 帮助"
	default:
		if n := m.selectionCount(); n > 0 {
			return fmt.Sprintf("已选 %d 首 · enter 播放 · %s 加入歌单 · %s 下载 · %s 下一首 · %s 队列 · esc 取消",
				n, m.firstKey(keymap.AddPlaylist), m.firstKey(keymap.DownloadSelected),
				m.firstKey(keymap.PlayNext), m.firstKey(keymap.Enqueue))
		}
		toggle := "流水"
		if m.history.dedupeOff {
			toggle = "去重"
		}
		return "enter 播放 · s/ctrl+e 切视图(时间线/统计) · o 切" + toggle + " · " + m.firstKey(keymap.AddPlaylist) + " 加歌单 · " + m.firstKey(keymap.Refresh) + " 刷新 · " + m.firstKey(keymap.HelpPopup) + " 帮助"
	}
}
