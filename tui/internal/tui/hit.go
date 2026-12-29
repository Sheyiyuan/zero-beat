package tui

// hitTarget 是点击命中的语义目标，鼠标处理只按目标分派，不按坐标猜功能。
type hitTarget int

const (
	hitNone hitTarget = iota
	hitAbout
	hitPageMenu
	hitAccount
	hitPlayPause
	hitNowPlayingPart
	hitMode
	hitQuality
	hitLyricStrip
	hitLibraryPlaylist
	hitLibraryPlaylistPane
	hitLibrarySong
	hitManageRow
	hitDiscoverRow
	hitQueueSong
	hitSearchResult
	hitDownloadRow
	hitFolderRow
	hitLyricRow
	hitSyncStatus
	hitBrowseRow
	hitContentRow
	hitMixRow
	hitSyncRow
	hitConflictRow
	hitHistoryTab
	hitHistoryFilter
	hitHistoryEvent
	hitHistoryStatsRow
	hitHistoryPane
)

type hitZone struct {
	target hitTarget
	x, y   int
	w, h   int
	index  int
}

func (z hitZone) contains(x, y int) bool {
	return x >= z.x && x < z.x+z.w && y >= z.y && y < z.y+z.h
}

// frameFits 判断底部栏是否完整渲染；终端过矮时坐标不可信。
func (m *Model) frameFits() bool {
	if m.currentViewSpec().chromeless {
		return m.height >= 2
	}
	total := 2 + m.bodyHeight() + 1 + 3
	if _, ok := m.downloadLineText(); ok {
		total++
	}
	if _, _, ok := m.lyricStripText(); ok {
		total++
	}
	return total == m.height
}

func (m *Model) headerAccountStart() int {
	_, right := m.headerParts()
	x := m.width - 1 - visWidth(right)
	if x < 0 {
		x = 0
	}
	return x
}

// metaZone 把 nowPlayingMeta 的某个片段换算成屏幕列；meta 被截断时返回 ok=false。
func (m *Model) metaZone(meta string, seg metaSegment) (x, w int, ok bool) {
	if seg.start < 0 || seg.width <= 0 {
		return 0, 0, false
	}
	if maxMeta := m.width - 6; maxMeta > 0 && visWidth(meta) > maxMeta {
		return 0, 0, false
	}
	_, _, _, _, _, leftW := m.nowPlayingLeftLayout(meta)
	gap := m.width - leftW - visWidth(meta) - 2
	if gap < 1 {
		gap = 1
	}
	start := leftW + gap + seg.start
	if start < 0 || start+seg.width > m.width {
		return 0, 0, false
	}
	return start, seg.width, true
}

// modeZone 返回底部播放模式片段的位置；meta 被截断时返回 ok=false。
func (m *Model) modeZone() (x, w int, ok bool) {
	meta, mode, _ := m.nowPlayingMeta()
	return m.metaZone(meta, mode)
}

// qualityZone 返回底部音质档位片段的位置；点击等同按 y 切换音质偏好。
func (m *Model) qualityZone() (x, w int, ok bool) {
	meta, _, quality := m.nowPlayingMeta()
	return m.metaZone(meta, quality)
}

// partBadgeZone 返回底部多 P 徽标（如 [P1/2]）的位置；点击直接呼出当前视频的分 P 切集浏览。
func (m *Model) partBadgeZone() (x, w int, ok bool) {
	meta, _, _ := m.nowPlayingMeta()
	if maxMeta := m.width - 6; maxMeta > 0 && visWidth(meta) > maxMeta {
		meta = truncate(meta, maxMeta)
	}
	_, badge, _, bx, bw, _ := m.nowPlayingLeftLayout(meta)
	if badge == "" || bw <= 0 || bx+bw > m.width {
		return 0, 0, false
	}
	return bx, bw, true
}

func (m *Model) hitAt(x, y int) (hitZone, bool) {
	for _, zone := range m.hitZones() {
		if zone.contains(x, y) {
			return zone, true
		}
	}
	return hitZone{}, false
}

func (m *Model) hitZones() []hitZone {
	if m.width <= 0 || m.height <= 0 {
		return nil
	}
	spec := m.currentViewSpec()
	var zones []hitZone
	// 页头：zero / 页面菜单 / 账户。登录页无右侧账户区，仅保留左侧 zero 与页面菜单可点击。
	zones = append(zones, hitZone{target: hitAbout, x: 0, y: 0, w: min(6, m.width), h: 1})
	if spec.chromeless {
		if m.width > 6 {
			zones = append(zones, hitZone{target: hitPageMenu, x: 6, y: 0, w: m.width - 6, h: 1})
		}
		return zones
	}
	accountX := m.headerAccountStart()
	if accountX > 6 {
		zones = append(zones, hitZone{target: hitPageMenu, x: 6, y: 0, w: accountX - 6, h: 1})
	}
	if accountX < m.width {
		zones = append(zones, hitZone{target: hitAccount, x: accountX, y: 0, w: m.width - accountX, h: 1})
	}
	if !m.frameFits() {
		return zones
	}

	bodyH := m.bodyHeight()
	top := 2
	if spec.hitZones != nil {
		zones = append(zones, spec.hitZones(m, top, bodyH)...)
	}

	// 底部常驻区。
	if _, _, ok := m.lyricStripText(); ok && m.height >= 4 {
		zones = append(zones, hitZone{target: hitLyricStrip, x: 0, y: m.height - 4, w: m.width, h: 1})
	}
	if m.syncStatusLineVisible() {
		text := m.syncStatusText()
		w := visWidth(text)
		if w > 0 && w < m.width {
			zones = append(zones, hitZone{target: hitSyncStatus, x: m.width - w, y: m.height - 1, w: w, h: 1})
		}
	}
	if m.height >= 3 {
		zones = append(zones, hitZone{
			target: hitPlayPause, x: 0, y: m.height - 3, w: visWidth(" " + m.playbackIcon() + " "), h: 1,
		})
		if x, w, ok := m.partBadgeZone(); ok {
			zones = append(zones, hitZone{target: hitNowPlayingPart, x: x, y: m.height - 3, w: w, h: 1})
		}
		if x, w, ok := m.qualityZone(); ok {
			zones = append(zones, hitZone{target: hitQuality, x: x, y: m.height - 3, w: w, h: 1})
		}
		if x, w, ok := m.modeZone(); ok {
			zones = append(zones, hitZone{target: hitMode, x: x, y: m.height - 3, w: w, h: 1})
		}
	}
	return zones
}

func (m *Model) libraryHitZones(top, bodyH int) []hitZone {
	var zones []hitZone
	sideW := m.librarySideWidth()
	if sideW > 0 {
		start, end := m.windowRangeKeep(scrollLibraryPlaylists, m.sidebarPlaylistCount(), max(0, m.sidebarPlaylistCursor()), bodyH-1)
		for i := start; i < end; i++ {
			zones = append(zones, hitZone{
				target: hitLibraryPlaylist, x: 0, y: top + 1 + (i - start), w: sideW, h: 1, index: i,
			})
		}
	}
	x := 0
	if sideW > 0 {
		x = sideW + 1
	}
	if m.inPlaylistManage() {
		zones = append(zones, m.manageHitZones(top, bodyH, x, m.width-x)...)
	} else if m.inHistoryPlaylist() {
		zones = append(zones, m.historyHitZones(top, bodyH, x, m.width-x)...)
	} else {
		start, end := m.windowRangeKeep(scrollLibrarySongs, len(m.songs), m.songIdx, bodyH-1)
		for i := start; i < end; i++ {
			zones = append(zones, hitZone{
				target: hitLibrarySong, x: x, y: top + 1 + (i - start), w: m.width - x, h: 1, index: i,
			})
		}
	}
	if sideW > 0 {
		zones = append(zones, hitZone{
			target: hitLibraryPlaylistPane, x: 0, y: top, w: sideW, h: bodyH,
		})
	}
	return zones
}

func (m *Model) discoverHitZones(top, bodyH int) []hitZone {
	b := m.discover
	if b == nil || b.busy || len(b.result.Entries) == 0 {
		return nil
	}
	listH := max(1, bodyH-1)
	start, end := m.windowRangeKeep(scrollDiscover, len(b.result.Entries), b.cursor, listH)
	zones := make([]hitZone, 0, end-start)
	for i := start; i < end; i++ {
		zones = append(zones, hitZone{
			target: hitDiscoverRow, x: 0, y: top + 1 + (i - start), w: m.width, h: 1, index: i,
		})
	}
	return zones
}

func (m *Model) searchHitZones(top, bodyH int) []hitZone {
	if m.searchBusy {
		return nil
	}
	n := len(m.localResults)
	searchKey := scrollSearchLocal
	listH := m.searchListHeight(bodyH)
	if m.searchMode == searchSource {
		n = m.currentSearchLen()
		searchKey = scrollSearchSource
		listH = bodyH - 2
	}
	start, end := m.windowRangeKeep(searchKey, n, m.searchIdx, listH)
	zones := make([]hitZone, 0, end-start)
	for i := start; i < end; i++ {
		zones = append(zones, hitZone{
			target: hitSearchResult, x: 0, y: top + 2 + (i - start), w: m.width, h: 1, index: i,
		})
	}
	return zones
}

func (m *Model) queueHitZones(top, bodyH int) []hitZone {
	start, end := m.windowRangeKeep(scrollQueue, len(m.queue), m.queueCursor, bodyH-1)
	zones := make([]hitZone, 0, end-start)
	for i := start; i < end; i++ {
		zones = append(zones, hitZone{
			target: hitQueueSong, x: 0, y: top + 1 + (i - start), w: m.width, h: 1, index: i,
		})
	}
	return zones
}

func (m *Model) downloadsHitZones(top, bodyH int) []hitZone {
	if m.downloadsBusy {
		return nil
	}
	failed := m.failedDownloadTasks()
	visible := m.downloadsVisibleRows(failed, bodyH-1)
	zones := make([]hitZone, 0, len(visible))
	for i, row := range visible {
		if row.selectIdx < 0 {
			continue
		}
		zones = append(zones, hitZone{
			target: hitDownloadRow, x: 0, y: top + 1 + i, w: m.width, h: 1, index: row.selectIdx,
		})
	}
	return zones
}

func (m *Model) foldersHitZones(top, bodyH int) []hitZone {
	start, end := m.windowRangeKeep(scrollFolders, len(m.folderItems), m.folderIdx, bodyH-1)
	zones := make([]hitZone, 0, end-start)
	for i := start; i < end; i++ {
		zones = append(zones, hitZone{
			target: hitFolderRow, x: 0, y: top + 1 + (i - start), w: m.width, h: 1, index: i,
		})
	}
	return zones
}

func (m *Model) lyricsHitZones(top, bodyH int) []hitZone {
	contentH := bodyH - 1
	rows, start := m.lyricWindow(contentH)
	var zones []hitZone
	for pos := 0; pos < contentH; pos++ {
		idx := start + pos
		if idx < 0 || idx >= len(rows) {
			continue
		}
		zones = append(zones, hitZone{
			target: hitLyricRow, x: 0, y: top + pos, w: m.width, h: 1, index: rows[idx].lineIdx,
		})
	}
	return zones
}

func (m *Model) mixHitZones(top, bodyH int) []hitZone {
	if m.mix == nil || len(m.mix.items) == 0 {
		return nil
	}
	start, end := windowRange(len(m.mix.items), m.mix.idx, max(1, bodyH-2))
	zones := make([]hitZone, 0, end-start)
	for i := start; i < end; i++ {
		zones = append(zones, hitZone{
			target: hitMixRow, x: 0, y: top + 1 + (i - start), w: m.width, h: 1, index: i,
		})
	}
	return zones
}

func (m *Model) syncHitZones(top, bodyH int) []hitZone {
	if m.syncEdit != "" {
		return nil
	}
	rowTop, start, end := m.syncRowLayout(bodyH)
	if end <= start {
		return nil
	}
	zones := make([]hitZone, 0, end-start)
	for i := start; i < end; i++ {
		zones = append(zones, hitZone{
			target: hitSyncRow, x: 0, y: top + rowTop + (i - start), w: m.width, h: 1, index: i,
		})
	}
	return zones
}

func (m *Model) conflictsHitZones(top, bodyH int) []hitZone {
	entities := m.syncConflicts.Entities
	if len(entities) == 0 {
		return nil
	}
	visible := max(1, (bodyH-5)/2)
	cursor := clampInt(m.syncConflictIdx, 0, len(entities)-1)
	start := 0
	if cursor >= visible {
		start = cursor - visible + 1
	}
	var zones []hitZone
	for i := start; i < len(entities) && i < start+visible; i++ {
		y := top + 3 + (i-start)*2
		if y >= top+bodyH {
			break
		}
		h := 2
		if y+h > top+bodyH {
			h = 1
		}
		zones = append(zones, hitZone{
			target: hitConflictRow, x: 0, y: y, w: m.width, h: h, index: i,
		})
	}
	return zones
}
