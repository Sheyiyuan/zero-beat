package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

func (m *Model) renderPlaylistManagePane(h, width int) []string {
	s := m.manage
	if s == nil {
		return nil
	}
	main := make([]string, 0, h)
	title := strings.TrimSpace(s.view.Playlist.Title)
	if title == "" {
		if cur, ok := m.currentPlaylist(); ok {
			title = strings.TrimSpace(cur.Title)
		}
	}
	if title == "" {
		title = "歌单"
	}
	header := fmt.Sprintf(" %s · 管理视图（可见 %d · 隐藏 %d）", title, s.view.TotalVisible, s.view.TotalHidden)
	if s.busy {
		header = fmt.Sprintf(" %s · 管理视图（载入中…）", title)
	}
	headerStyle := st.muted
	if m.libraryFocus == focusSongs {
		headerStyle = st.accent
	}
	main = append(main, headerStyle.Render(truncate(header, width)))

	if s.busy && len(s.rows) == 0 {
		main = append(main, "", st.dim.Render(" 正在加载管理视图…"))
		return main
	}
	if s.err != "" && len(s.rows) == 0 {
		main = append(main, "", st.err.Render(" 加载失败："+truncate(s.err, max(1, width-12))))
		main = append(main, st.dim.Render(" 按 r 重试，esc 返回常规视图"))
		return main
	}
	if len(s.rows) == 0 {
		main = append(main, "", st.dim.Render(" 这个歌单里还没有曲目"))
		main = append(main, st.dim.Render(" 按 esc 返回常规歌单视图"))
		return main
	}

	start, end := m.windowRangeKeep(scrollLibraryManage, len(s.rows), s.cursor, h-1)
	for i := start; i < end; i++ {
		main = append(main, m.renderManageRow(i, width))
	}
	return main
}

func (m *Model) renderManageRow(idx, width int) string {
	s := m.manage
	if s == nil || idx < 0 || idx >= len(s.rows) || width <= 0 {
		return ""
	}
	row := s.rows[idx]
	selected := m.libraryFocus == focusSongs && idx == s.cursor
	if row.entryIdx < 0 || row.entryIdx >= len(s.view.Entries) {
		return padRight("", width)
	}
	entry := s.view.Entries[row.entryIdx]

	switch row.kind {
	case manageRowSingle:
		return m.renderManageSingleRow(entry, selected, width)
	case manageRowGroup:
		return m.renderManageGroupRow(entry, s.expanded[row.groupKey], selected, width)
	case manageRowPart:
		if row.partIdx < 0 || row.partIdx >= len(entry.Parts) {
			return padRight("", width)
		}
		return m.renderManagePartRow(entry.Parts[row.partIdx], row.isLast, selected, width)
	case manageRowLoading:
		plain := padRight(truncate("  └─ 加载分 P 中…", width), width)
		if selected {
			return st.selected.Render(plain)
		}
		return st.dim.Render(plain)
	}
	return padRight("", width)
}

func (m *Model) renderManageSingleRow(entry app.ManagedEntry, selected bool, width int) string {
	song := entry.Song
	playing := m.current != nil && song.ID != "" && song.ID == m.current.ID
	marker := "  "
	if playing {
		marker = "▶ "
	}
	status := "[可见]"
	if entry.Hidden {
		status = "[隐藏]"
	}
	tag := "[" + m.sourceMark(source.ID(song.Source)) + "]"
	title := song.DisplayTitle()
	if entry.Inherited {
		title += " · 继承"
	}
	dur := ""
	if song.Duration > 0 {
		dur = formatDuration(time.Duration(song.Duration) * time.Second)
	}
	artist := ""
	if width >= 54 && strings.TrimSpace(song.Artist) != "" {
		artist = truncate(song.Artist, 12)
	}

	leftPrefix := marker + status + " " + tag + " "
	rightPart := ""
	if artist != "" && dur != "" {
		rightPart = padRight(artist, 12) + " " + padLeft(dur, rowDurW)
	} else if dur != "" {
		rightPart = padLeft(dur, rowDurW)
	} else if artist != "" {
		rightPart = padRight(artist, 12)
	}
	titleW := width - visWidth(leftPrefix)
	if rightPart != "" {
		titleW -= visWidth(rightPart) + 1
	}
	if titleW < 4 {
		rightPart = ""
		titleW = max(1, width-visWidth(leftPrefix))
	}
	titleText := padRight(truncate(title, titleW), titleW)
	plain := leftPrefix + titleText
	if rightPart != "" {
		plain += " " + rightPart
	}
	plain = padRight(truncate(plain, width), width)

	switch {
	case selected:
		return st.selected.Render(plain)
	case entry.Hidden:
		return st.dim.Render(plain)
	case playing:
		return st.playing.Render(plain)
	}
	var b strings.Builder
	b.WriteString(marker)
	b.WriteString(st.ok.Render(status))
	b.WriteString(" ")
	b.WriteString(st.dim.Render(tag))
	b.WriteString(" ")
	b.WriteString(titleText)
	if rightPart != "" {
		b.WriteString(" ")
		b.WriteString(st.muted.Render(rightPart))
	}
	return padRight(b.String(), width)
}

func (m *Model) renderManageGroupRow(entry app.ManagedEntry, expanded, selected bool, width int) string {
	arrow := "▸"
	if expanded {
		arrow = "▾"
	}
	tag := "[" + m.sourceMark(source.ID(entry.Song.Source)) + "]"
	groupTitle := strings.TrimSpace(entry.GroupTitle)
	if groupTitle == "" {
		groupTitle = entry.Song.DisplayTitle()
	}
	if !strings.HasSuffix(groupTitle, "/") {
		groupTitle += "/"
	}
	if entry.Inherited {
		groupTitle += " · 继承"
	}
	total := max(entry.PartCount, len(entry.Parts))
	if total <= 0 {
		total = 1
	}
	badge := fmt.Sprintf("[%dP · %d/%d]", total, entry.VisibleCount, total)
	prefix := " " + arrow + " " + tag + " "
	badgeSep := "  "
	badgePart := badgeSep + badge
	titleW := width - visWidth(prefix) - visWidth(badgePart)
	if titleW < 6 {
		badgeSep = " "
		badgePart = badgeSep + badge
		titleW = max(1, width-visWidth(prefix)-visWidth(badgePart))
	}
	titleText := padRight(truncate(groupTitle, titleW), titleW)
	plain := padRight(truncate(prefix+titleText+badgePart, width), width)

	switch {
	case selected:
		return st.selected.Render(plain)
	case entry.VisibleCount == 0:
		return st.dim.Render(plain)
	}
	var b strings.Builder
	b.WriteString(" ")
	b.WriteString(st.accent.Render(arrow))
	b.WriteString(" ")
	b.WriteString(st.dim.Render(tag))
	b.WriteString(" ")
	b.WriteString(st.text.Render(titleText))
	b.WriteString(badgeSep)
	b.WriteString(st.accent.Render(badge))
	return padRight(b.String(), width)
}

func (m *Model) renderManagePartRow(part app.ManagedPartItem, isLast, selected bool, width int) string {
	playing := m.current != nil && part.Song.ID != "" && part.Song.ID == m.current.ID
	marker := "  "
	if playing {
		marker = "▶ "
	}
	branch := "├─ "
	if isLast {
		branch = "└─ "
	}
	status := "[可见]"
	if part.Hidden {
		status = "[隐藏]"
	}
	page := max(1, part.Page)
	label := fmt.Sprintf("P%d", page)
	if pt := strings.TrimSpace(part.PartTitle); pt != "" && pt != label {
		label += " " + pt
	}
	dur := ""
	if part.Song.Duration > 0 {
		dur = formatDuration(time.Duration(part.Song.Duration) * time.Second)
	}
	prefix := marker + branch + status + " "
	durPart := ""
	if dur != "" {
		durPart = padLeft(dur, rowDurW)
	}
	titleW := width - visWidth(prefix)
	if durPart != "" {
		titleW -= visWidth(durPart) + 1
	}
	if titleW < 4 {
		durPart = ""
		titleW = max(1, width-visWidth(prefix))
	}
	titleText := padRight(truncate(label, titleW), titleW)
	plain := prefix + titleText
	if durPart != "" {
		plain += " " + durPart
	}
	plain = padRight(truncate(plain, width), width)

	switch {
	case selected:
		return st.selected.Render(plain)
	case part.Hidden:
		return st.dim.Render(plain)
	case playing:
		return st.playing.Render(plain)
	}
	var b strings.Builder
	b.WriteString(marker)
	b.WriteString(st.dim.Render(branch))
	b.WriteString(st.ok.Render(status))
	b.WriteString(" ")
	b.WriteString(titleText)
	if durPart != "" {
		b.WriteString(" ")
		b.WriteString(st.muted.Render(durPart))
	}
	return padRight(b.String(), width)
}

func (m *Model) manageHitZones(top, bodyH, x, w int) []hitZone {
	s := m.manage
	if s == nil || len(s.rows) == 0 {
		return nil
	}
	start, end := m.windowRangeKeep(scrollLibraryManage, len(s.rows), s.cursor, bodyH-1)
	zones := make([]hitZone, 0, end-start)
	for i := start; i < end; i++ {
		zones = append(zones, hitZone{
			target: hitManageRow, x: x, y: top + 1 + (i - start), w: w, h: 1, index: i,
		})
	}
	return zones
}

func (m *Model) playlistManageHintLine() string {
	if m.manageOnGroupRow() {
		return "管理视图 · ↑/↓ 选择 · →/enter 展开/折叠 · a 全解锁 · 1 仅P1 · x 全隐藏 · esc 退出"
	}
	return "管理视图 · ↑/↓ 选择 · space 隐藏/解锁 · enter 试播 · ← 折叠 · esc 退出"
}

func (m *Model) openManageMenu(zone hitZone, x, y int) (tea.Model, tea.Cmd) {
	s := m.manage
	if s == nil || zone.index < 0 || zone.index >= len(s.rows) {
		return m, nil
	}
	m.libraryFocus = focusSongs
	s.cursor = zone.index
	row := s.rows[zone.index]
	if row.entryIdx < 0 || row.entryIdx >= len(s.view.Entries) {
		return m, nil
	}
	entry := s.view.Entries[row.entryIdx]
	var items []menuItem
	var title string
	var song store.Song

	switch row.kind {
	case manageRowSingle:
		song = entry.Song
		title = "管理 · " + song.DisplayTitle()
		items = append(items, menuItem{label: "试播", hint: "enter", act: actManagePlay})
		if entry.Hidden {
			items = append(items, menuItem{label: "解锁显示（不回源）", hint: "space", act: actManageToggleHide})
		} else {
			items = append(items, menuItem{label: "本地隐藏（不回源）", hint: "space", act: actManageToggleHide})
		}
	case manageRowGroup:
		song = entry.Song
		gTitle := strings.TrimSpace(entry.GroupTitle)
		if gTitle == "" {
			gTitle = song.DisplayTitle()
		}
		title = "多 P · " + gTitle
		if s.expanded[row.groupKey] {
			items = append(items, menuItem{label: "折叠分 P", hint: "enter", act: actManageExpand})
		} else {
			items = append(items, menuItem{label: "展开分 P", hint: "enter", act: actManageExpand})
		}
		items = append(items,
			menuItem{label: "全部解锁（不回源）", hint: "a", act: actManagePartsAll},
			menuItem{label: "仅保留 P1（不回源）", hint: "1", act: actManagePartsFirst},
			menuItem{label: "全部隐藏（不回源）", hint: "x", act: actManagePartsNone},
		)
	case manageRowPart:
		if row.partIdx < 0 || row.partIdx >= len(entry.Parts) {
			return m, nil
		}
		part := entry.Parts[row.partIdx]
		song = part.Song
		title = fmt.Sprintf("P%d · %s", max(1, part.Page), part.PartTitle)
		items = append(items, menuItem{label: "试播此分 P", hint: "enter", act: actManagePlay})
		if part.Hidden {
			items = append(items, menuItem{label: "解锁此分 P（不回源）", hint: "space", act: actManageToggleHide})
		} else {
			items = append(items, menuItem{label: "隐藏此分 P（不回源）", hint: "space", act: actManageToggleHide})
		}
		items = append(items, menuItem{label: "折叠回父目录", hint: "←", act: actManageExpand})
	default:
		return m, nil
	}

	menu := newMenu(menuSong, title, items, x, y, m.width)
	menu.song = song
	menu.songIdx = zone.index
	menu.origin = viewLibrary
	m.menu = menu
	return m, nil
}

func (m *Model) libraryHandleWheel(mouse tea.Mouse, dir int) tea.Cmd {
	step := dir * 3
	sideW := m.librarySideWidth()
	if sideW > 0 && mouse.X < sideW {
		m.libraryFocus = focusPlaylists
		return m.movePlaylist(step)
	}
	m.libraryFocus = focusSongs
	if m.inPlaylistManage() {
		m.manage.cursor = clampInt(m.manage.cursor+step, 0, max(0, len(m.manage.rows)-1))
		return nil
	}
	if m.inHistoryPlaylist() {
		m.moveHistoryCursor(step)
		return nil
	}
	m.songIdx = clampInt(m.songIdx+step, 0, max(0, len(m.songs)-1))
	m.resetMarquee()
	return nil
}

func (m *Model) libraryPageMove(delta int) tea.Cmd {
	page := m.bodyHeight()
	if m.libraryFocus == focusPlaylists {
		return m.movePlaylist(delta * page)
	}
	if m.inPlaylistManage() {
		m.manage.cursor = clampInt(m.manage.cursor+delta*page, 0, max(0, len(m.manage.rows)-1))
		return nil
	}
	if m.inHistoryPlaylist() {
		m.moveHistoryCursor(delta * page)
		return nil
	}
	m.songIdx = clampInt(m.songIdx+delta*page, 0, max(0, len(m.songs)-1))
	m.resetMarquee()
	return nil
}

func (m *Model) libraryMoveTop() tea.Cmd {
	if m.libraryFocus == focusPlaylists {
		return m.selectPlaylist(0)
	}
	if m.inPlaylistManage() {
		m.manage.cursor = 0
		return nil
	}
	if m.inHistoryPlaylist() {
		m.historyMoveTop()
		return nil
	}
	m.songIdx = 0
	m.resetMarquee()
	return nil
}

func (m *Model) libraryMoveBottom() tea.Cmd {
	if m.libraryFocus == focusPlaylists {
		return m.selectPlaylist(m.sidebarPlaylistCount() - 1)
	}
	if m.inPlaylistManage() {
		m.manage.cursor = max(0, len(m.manage.rows)-1)
		return nil
	}
	if m.inHistoryPlaylist() {
		m.historyMoveBottom()
		return nil
	}
	m.songIdx = max(0, len(m.songs)-1)
	m.resetMarquee()
	return nil
}

func (m *Model) librarySelectedSong() (store.Song, bool) {
	if m.libraryFocus == focusPlaylists {
		return store.Song{}, false
	}
	if m.inPlaylistManage() {
		return m.manageSelectedSong()
	}
	if m.inHistoryPlaylist() {
		return m.historySelectedSong()
	}
	if m.songIdx >= 0 && m.songIdx < len(m.songs) {
		return m.songs[m.songIdx], true
	}
	return store.Song{}, false
}

func (m *Model) openCurrentVideoParts() tea.Cmd {
	if m.current == nil {
		return nil
	}
	return m.openVideoParts(*m.current)
}
