package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

// ---- 曲库 ----

func (m *Model) librarySideWidth() int {
	sideW := 22
	if m.width < 76 {
		sideW = 14
	}
	if m.width-sideW-1 < 24 {
		sideW = 0
	}
	return sideW
}

func (m *Model) renderLibrary(h int) []string {
	sideW := m.librarySideWidth()
	mainW := m.width - sideW - 1

	side := make([]string, h)
	if sideW > 0 {
		side[0] = st.muted.Render(padRight("   歌单", sideW))
		if m.libraryFocus == focusPlaylists {
			side[0] = st.accent.Render(padRight("   歌单", sideW))
		}
		total := m.sidebarPlaylistCount()
		cursor := max(0, m.sidebarPlaylistCursor())
		start, end := m.windowRangeKeep(scrollLibraryPlaylists, total, cursor, h-1)
		for i := start; i < end; i++ {
			if i == m.historySidebarIndex() {
				side[1+i-start] = m.renderPlaylistRow(playlistRowSpec{
					Selected: m.libraryFocus == focusPlaylists && m.historySelected,
					Tag:      "历",
					Title:    "最近播放",
				}, sideW)
				continue
			}
			p := m.playlists[i]
			side[1+i-start] = m.renderPlaylistRow(playlistRowSpec{
				Playing:  m.current != nil && m.playingPlaylistID != "" && p.ID == m.playingPlaylistID,
				Selected: m.libraryFocus == focusPlaylists && !m.historySelected && i == m.playlistIdx,
				Tag:      m.playlistTag(p),
				Title:    p.Title,
				Count:    p.Count,
			}, sideW)
		}
	}

	var main []string
	if m.inPlaylistManage() {
		main = m.renderPlaylistManagePane(h, mainW)
	} else if m.inHistoryPlaylist() {
		main = m.renderHistoryPane(h, mainW)
	} else {
		main = make([]string, 0, h)
		cur, hasCur := m.currentPlaylist()
		header := fmt.Sprintf(" 曲目 · %d 首", len(m.songs))
		if hasCur && strings.TrimSpace(cur.Title) != "" {
			header = fmt.Sprintf(" %s · %d 首", cur.Title, len(m.songs))
			if cur.Frozen && cur.Kind == "remote" {
				header += " · 已冻结"
			}
			if cur.Kind == "remote" && m.nonWritableRemoteID(source.ID(cur.Source), cur.RemoteID) {
				header += " · 只读"
			}
			if cur.Kind == store.PlaylistKindFolder {
				header += " · 文件夹 · 只读"
				if cur.ScanStatus == "missing" || cur.ScanStatus == "error" {
					header += " · 不可用"
				}
			}
			if cur.SyncExcluded && cur.Kind != store.PlaylistKindFolder {
				header += " · 仅本机"
			}
			if pr := m.remoteSyncProgress; pr != nil && pr.PlaylistID == cur.ID && pr.HasMore {
				if pr.TotalCount > 0 {
					header += fmt.Sprintf(" · 同步中 %d/%d", pr.FetchedCount, pr.TotalCount)
				} else {
					header += fmt.Sprintf(" · 同步中 第 %d 页", pr.Page)
				}
			}
		}
		if n := m.selectionCount(); n > 0 {
			header += fmt.Sprintf(" · 已选 %d 首", n)
		}
		if m.songsBusy {
			header = " 载入中…"
		}
		headerStyle := st.muted
		if m.libraryFocus == focusSongs {
			headerStyle = st.accent
		}
		main = append(main, headerStyle.Render(truncate(header, mainW)))

		if len(m.songs) == 0 && !m.songsBusy {
			main = append(main, "")
			switch {
			case hasCur && cur.Kind == store.PlaylistKindFolder:
				main = append(main, st.dim.Render(" 文件夹里没有可用的音频文件"))
				main = append(main, st.dim.Render(" 按 r 重新扫描；子文件夹不会被扫描"))
			case hasCur && cur.Kind == "remote" && cur.Frozen:
				main = append(main, st.dim.Render(" 登录失效或已退出，这个歌单已冻结"))
				main = append(main, st.dim.Render(" 缓存曲目仍保留；重新登录后自动恢复同步"))
			case len(m.playlists) == 0:
				main = append(main, st.dim.Render(" 还没有歌单"))
				main = append(main, st.dim.Render(" 按 N 新建歌单；搜索后按 a 会自动建一个"))
			default:
				main = append(main, st.dim.Render(" 这个歌单还是空的"))
				main = append(main, st.dim.Render(" 按 ? 搜索音源，选中后按 a 加入歌单"))
			}
		} else {
			start, end := m.windowRangeKeep(scrollLibrarySongs, len(m.songs), m.songIdx, h-1)
			for i := start; i < end; i++ {
				main = append(main, m.songRow(i, mainW))
			}
		}
	}

	out := make([]string, h)
	for i := 0; i < h; i++ {
		left := ""
		if i < len(side) {
			left = side[i]
		}
		right := ""
		if i < len(main) {
			right = main[i]
		}
		if sideW > 0 {
			out[i] = padRight(left, sideW) + st.dim.Render("│") + padRight(right, mainW)
		} else {
			out[i] = padRight(right, m.width)
		}
	}
	return out
}

func (m *Model) songRow(i, width int) string {
	s := m.songs[i]
	playing := m.current != nil && s.ID != "" && s.ID == m.current.ID
	selected := m.libraryFocus == focusSongs && i == m.songIdx
	return m.renderSongRow(songRowSpec{
		Playing:    playing,
		Selected:   selected,
		Marked:     m.isSongSelected(s),
		Downloaded: m.isDownloaded(s),
		Tag:        m.sourceMark(source.ID(s.Source)),
		Index:      i + 1,
		Title:      formatSongTitle(s),
		Artist:     s.Artist,
		Meta:       formatDuration(time.Duration(s.Duration) * time.Second),
		MetaW:      rowDurW,
		Marquee:    selected,
	}, width)
}

func (m *Model) resetMarquee() {
	m.marqueeSong = ""
	m.marqueeOffset = 0
	m.lastMarqueeAt = time.Time{}
}

func (m *Model) advanceMarquee() {
	m.advanceMarqueeAt(time.Now())
}

func (m *Model) advanceMarqueeAt(now time.Time) {
	if m.view != viewLibrary || len(m.songs) == 0 {
		return
	}
	idx := clampInt(m.songIdx, 0, len(m.songs)-1)
	id := m.songs[idx].ID
	if id != m.marqueeSong {
		m.marqueeSong = id
		m.marqueeOffset = 0
		m.lastMarqueeAt = now
		return
	}
	if !m.lastMarqueeAt.IsZero() && now.Sub(m.lastMarqueeAt) < marqueeTickInterval {
		return
	}
	m.lastMarqueeAt = now
	// 按 250ms 墙钟节流，每次前进 2 列（约 8 列/秒），YRC 75ms tick 下滚动速度不变。
	m.marqueeOffset += 2
}

// ---- 搜索 ----

func (m *Model) renderSearch(h int) []string {
	out := make([]string, 0, h)
	promptText := " / "
	if m.searchMode == searchSource {
		promptText = " ? [" + searchKindLabel(m.activeSearchKind()) + "] "
	}
	prompt := st.accent.Render(promptText)
	input := m.searchInput
	if !m.searchEditing {
		input = m.searchKeyword
	}
	if input == "" {
		if m.searchMode == searchSource {
			if m.supportsTypedSearch() {
				input = "输入关键词搜索音源（s 切换音源，ctrl+g 切类型）"
			} else {
				input = "输入关键词搜索音源（s 切换音源）"
			}
		} else if !m.searchEditing && m.tagFilter.active() {
			input = "（按标签筛选中，按 / 追加关键词）"
		} else if m.searchMode == searchLocalAll {
			input = "输入关键词搜索本地全部（r 切换当前歌单，ctrl+t 标签筛选）"
		} else {
			input = "输入关键词搜索当前歌单（r 切换本地全部，ctrl+t 标签筛选）"
		}
	}
	cursor := ""
	if m.searchEditing {
		cursor = st.accent.Render("▏")
	}
	maxInputW := max(1, m.width-visWidth(promptText)-2)
	line := prompt + st.text.Render(truncate(input, maxInputW)) + cursor

	meta := ""
	if m.searchMode == searchSource {
		sourceName := "全部"
		if m.searchSource != "" {
			sourceName = m.sourceName(m.searchSource)
		}
		meta = sourceName
		if m.activeSearchKind() != source.SearchTracks {
			meta = fmt.Sprintf("%s · 第 %d 页", sourceName, max(1, m.searchPage))
			if m.searchTypedHasMore {
				meta += " · ctrl+u/d 翻页"
			} else {
				meta += " · s 换源 · ctrl+g 切类型"
			}
		} else if m.searchPages > 1 {
			meta = fmt.Sprintf("%s · %d/%d 页 · ctrl+u/d 翻页", sourceName, m.searchPage, m.searchPages)
		} else {
			meta += " · s 换源"
			if m.supportsTypedSearch() {
				meta += " · ctrl+g 切类型"
			}
		}
	} else if m.searchMode == searchLocalAll {
		meta = fmt.Sprintf("本地全部 · %d 条结果 · r 切换当前歌单", len(m.localResults))
	} else {
		meta = fmt.Sprintf("当前歌单 · %d 条结果 · r 切换本地全部", len(m.localResults))
	}
	if (m.searchKeyword != "" || (m.searchMode != searchSource && m.tagFilter.active())) && meta != "" {
		gap := m.width - visWidth(line) - visWidth(meta) - 1
		if gap > 0 {
			line += strings.Repeat(" ", gap)
		} else {
			line += " "
		}
		line += st.muted.Render(meta)
	}
	out = append(out, padRight(line, m.width))
	if m.searchMode != searchSource {
		out = append(out, m.renderSearchFilterBar(m.width))
	} else {
		out = append(out, "")
	}

	if m.searchBusy {
		out = append(out, st.muted.Render(" 搜索中…"))
		return out
	}
	if m.searchMode == searchSource {
		if kind := m.activeSearchKind(); kind != source.SearchTracks {
			if len(m.searchTypedEntries) == 0 {
				out = append(out, st.dim.Render(" 按 ? 输入关键词，enter 搜索"+searchKindLabel(kind)))
				if kind == source.SearchRadios {
					out = append(out, st.dim.Render(" 结果里 enter 打开播客电台，ctrl+g 切换歌曲/播客/声音"))
				} else {
					out = append(out, st.dim.Render(" 结果里 enter 播放声音，a 加入歌单，E 加入队列，ctrl+g 切类型"))
				}
				return out
			}
			start, end := m.windowRangeKeep(scrollSearchSource, len(m.searchTypedEntries), m.searchIdx, h-2)
			for i := start; i < end; i++ {
				entry := m.searchTypedEntries[i]
				if entry.Track != nil {
					song := app.SongFromTrack(*entry.Track)
					title := entry.Title
					if title == "" {
						title = entry.Track.Title
					}
					if entry.Track.PartCount > 1 {
						title = fmt.Sprintf("[%dP] %s", entry.Track.PartCount, title)
					}
					artist := entry.Subtitle
					if artist == "" {
						artist = entry.Track.Artist
					}
					out = append(out, m.renderSongRow(songRowSpec{
						Playing:    m.current != nil && song.ID != "" && song.ID == m.current.ID,
						Selected:   i == m.searchIdx,
						Downloaded: m.isDownloaded(song),
						Tag:        m.sourceMark(entry.Track.Source),
						Index:      i + 1,
						Title:      title,
						Artist:     artist,
						Meta:       formatDuration(time.Duration(entry.Track.Duration) * time.Second),
						MetaW:      rowDurW,
						Marquee:    i == m.searchIdx,
					}, m.width))
				} else {
					out = append(out, m.renderSongRow(songRowSpec{
						Selected: i == m.searchIdx,
						Tag:      m.sourceMark(entry.Ref.Source),
						Index:    i + 1,
						Title:    "› " + entry.Title,
						Artist:   entry.Subtitle,
						Meta:     "播客",
						MetaW:    rowDurW,
						Marquee:  i == m.searchIdx,
					}, m.width))
				}
			}
			return out
		}
		if len(m.searchResults) == 0 {
			out = append(out, st.dim.Render(" 按 ? 输入关键词，enter 搜索音源"))
			out = append(out, st.dim.Render(" 结果里 enter 直接播放，a 加入歌单，E 加入队列，ctrl+g 切换歌曲/播客/声音"))
			return out
		}
		start, end := m.windowRangeKeep(scrollSearchSource, len(m.searchResults), m.searchIdx, h-2)
		for i := start; i < end; i++ {
			item := m.searchResults[i]
			extra := ""
			if item.Play > 0 {
				extra = fmt.Sprintf("%s 播放", comma(item.Play))
			}
			if item.VIP {
				extra = strings.TrimSpace("VIP " + extra)
			}
			if extra == "" && item.Album != "" {
				extra = "《" + item.Album + "》"
			}
			song := m.searchResultSong(i)
			title := item.Title
			if item.PartCount > 1 {
				title = fmt.Sprintf("[%dP] %s", item.PartCount, title)
			}
			out = append(out, m.renderSongRow(songRowSpec{
				Playing:    m.current != nil && song.ID != "" && song.ID == m.current.ID,
				Selected:   i == m.searchIdx,
				Downloaded: m.isDownloaded(song),
				Tag:        m.sourceMark(item.Source),
				Index:      i + 1,
				Title:      title,
				Artist:     item.Artist,
				Meta:       formatDuration(time.Duration(item.Duration) * time.Second),
				MetaW:      rowDurW,
				Extra:      extra,
				ExtraW:     rowExtraW,
				Marquee:    i == m.searchIdx,
			}, m.width))
		}
		return out
	}

	if len(m.localResults) == 0 {
		if m.tagFilter.active() {
			out = append(out, st.dim.Render(" 当前筛选条件下没有匹配的本地歌曲"))
			out = append(out, st.dim.Render(" ctrl+t 调整标签筛选 · ctrl+x 清空筛选 · r 切换当前歌单/本地全部"))
			return out
		}
		out = append(out, st.dim.Render(" 按 / 输入关键词，enter 搜索本地歌曲，ctrl+t / # 打开标签筛选"))
		out = append(out, st.dim.Render(" r 切换当前歌单/本地全部；enter 播放，a 加入歌单"))
		return out
	}
	footerLines := m.searchSemanticFooterLines(m.width, h)
	listH := max(1, h-2-len(footerLines))
	start, end := m.windowRangeKeep(scrollSearchLocal, len(m.localResults), m.searchIdx, listH)
	for i := start; i < end; i++ {
		song := m.localResults[i]
		out = append(out, m.renderSongRow(songRowSpec{
			Playing:    m.current != nil && song.ID != "" && song.ID == m.current.ID,
			Selected:   i == m.searchIdx,
			Downloaded: m.isDownloaded(song),
			Tag:        m.sourceMark(source.ID(song.Source)),
			Index:      i + 1,
			Title:      formatSongTitle(song),
			Artist:     song.Artist,
			Meta:       formatDuration(time.Duration(song.Duration) * time.Second),
			MetaW:      rowDurW,
			Marquee:    i == m.searchIdx,
		}, m.width))
	}
	if len(footerLines) > 0 {
		for len(out) < h-len(footerLines) {
			out = append(out, "")
		}
		out = append(out, footerLines...)
	}
	return out
}

// ---- 队列 ----

func (m *Model) renderQueue(h int) []string {
	out := make([]string, 0, h)
	header := fmt.Sprintf(" 播放队列 · %d 首", len(m.queue))
	out = append(out, st.muted.Render(truncate(header, m.width)))
	if len(m.queue) == 0 {
		out = append(out, "", st.dim.Render(" 队列是空的：在曲库或搜索里按 enter 播放"))
		return out
	}
	start, end := m.windowRangeKeep(scrollQueue, len(m.queue), m.queueCursor, h-1)
	for i := start; i < end; i++ {
		s := m.queue[i]
		out = append(out, m.renderSongRow(songRowSpec{
			Playing:    m.current != nil && i == m.queueIdx,
			Selected:   i == m.queueCursor,
			Downloaded: m.isDownloaded(s),
			Tag:        m.sourceMark(source.ID(s.Source)),
			Index:      i + 1,
			Title:      formatSongTitle(s),
			Artist:     s.Artist,
			Meta:       formatDuration(time.Duration(s.Duration) * time.Second),
			MetaW:      rowDurW,
			Marquee:    i == m.queueCursor,
		}, m.width))
	}
	return out
}

// ---- 下载管理 ----

func (m *Model) renderDownloads(h int) []string {
	out := make([]string, 0, h)
	failed := m.failedDownloadTasks()
	total := int64(0)
	missing := 0
	for _, item := range m.downloadItems {
		total += item.entry.Download.Size
		if item.missing {
			missing++
		}
	}
	header := fmt.Sprintf(" 下载管理 · %d 首 · 占用 %s", len(m.downloadItems), humanSize(total))
	if missing > 0 {
		header += fmt.Sprintf(" · %d 个文件缺失", missing)
	}
	if len(failed) > 0 {
		header += fmt.Sprintf(" · %d 个失败", len(failed))
	}
	if m.downloadsBusy {
		header = " 正在读取下载记录…"
	}
	out = append(out, st.muted.Render(truncate(header, m.width)))
	if m.downloadsBusy {
		out = append(out, "", st.dim.Render(" 请稍候"))
		return out
	}
	if len(failed) == 0 && len(m.downloadItems) == 0 {
		out = append(out, "", st.dim.Render(" 还没有下载记录"))
		out = append(out, st.dim.Render(" 在曲库或搜索里按 w / W 下载后会自动出现在这里"))
		return out
	}
	visible := m.downloadsVisibleRows(failed, h-1)
	for _, row := range visible {
		switch row.kind {
		case downloadRowHeader:
			if row.isError {
				out = append(out, st.err.Render(truncate(row.headerText, m.width)))
			} else {
				out = append(out, st.muted.Render(truncate(row.headerText, m.width)))
			}
		case downloadRowFailed:
			out = append(out, m.failedDownloadRow(failed[row.failedIdx], row.failedIdx, row.selectIdx, m.width))
		case downloadRowItem:
			out = append(out, m.downloadRowAt(row.itemIdx, row.selectIdx, m.width))
		}
	}
	return out
}

func (m *Model) failedDownloadRow(f failedDownloadItem, failedIdx, selectIdx, width int) string {
	title := f.Title
	if f.Song.PartCount > 1 {
		title = fmt.Sprintf("[%dP] %s", f.Song.PartCount, title)
	}
	selected := selectIdx == m.downloadIdx
	return m.renderSongRow(songRowSpec{
		Failed:   true,
		Selected: selected,
		Tag:      m.sourceMark(source.ID(f.Song.Source)),
		Index:    failedIdx + 1,
		Title:    title,
		Artist:   f.Song.Artist,
		Meta:     conciseDownloadErr(f.Err),
		MetaW:    rowDownloadW,
		MetaErr:  true,
		Marquee:  selected,
	}, width)
}

func (m *Model) downloadRow(i, width int) string {
	return m.downloadRowAt(i, len(m.failedDownloadTasks())+i, width)
}

func (m *Model) downloadRowAt(i, selectIdx, width int) string {
	item := m.downloadItems[i]
	entry := item.entry
	playing := m.current != nil && entry.Song.ID != "" && entry.Song.ID == m.current.ID
	meta := humanSize(entry.Download.Size)
	if entry.Download.Codec != "" {
		meta += " · " + entry.Download.Codec
	}
	if item.missing {
		// 文件缺失时保留可读文案；颜色由 MetaErr 走 st.err。
		meta = "文件缺失"
	}
	title := downloadTitle(item)
	if entry.Song.PartCount > 1 {
		title = fmt.Sprintf("[%dP] %s", entry.Song.PartCount, title)
	}
	selected := selectIdx == m.downloadIdx
	return m.renderSongRow(songRowSpec{
		Playing:  playing,
		Selected: selected,
		Tag:      m.sourceMark(source.ID(entry.Song.Source)),
		Index:    i + 1,
		Title:    title,
		Artist:   entry.Song.Artist,
		Meta:     meta,
		MetaW:    rowDownloadW,
		MetaErr:  item.missing,
		Marquee:  selected,
	}, width)
}

// ---- 收藏夹选择 ----

func (m *Model) renderFolders(h int) []string {
	name := m.sourceName(m.folderSource)
	out := make([]string, 0, h)
	header := fmt.Sprintf(" 添加 %s 歌单/收藏夹 · %d 个可添加 · s 切换音源", name, len(m.folderItems))
	if m.folderBusy {
		header = " 正在读取 " + name + " 歌单/收藏夹…"
	}
	out = append(out, st.muted.Render(truncate(header, m.width)))
	if m.folderBusy {
		out = append(out, "", st.dim.Render(" 请稍候"))
		return out
	}
	if len(m.folderItems) == 0 {
		out = append(out, "", st.dim.Render(" 没有可添加的歌单/收藏夹"))
		out = append(out, st.dim.Render(" 已添加的不会重复出现；s 切换音源，r 重新读取"))
		return out
	}
	start, end := m.windowRangeKeep(scrollFolders, len(m.folderItems), m.folderIdx, h-1)
	for i := start; i < end; i++ {
		p := m.folderItems[i]
		title := p.Title
		if p.ReadOnly || m.nonWritableRemoteID(p.Source, p.RemoteID) {
			title += " [只读]"
		}
		// ▶ 只表示正在播放；导入页的光标只用蓝底。
		out = append(out, m.renderPlaylistRow(playlistRowSpec{
			Selected: i == m.folderIdx,
			Tag:      m.sourceMark(p.Source),
			Title:    title,
			Count:    p.Count,
		}, m.width))
	}
	return out
}
