package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

type searchMode int

const (
	searchLocalPlaylist searchMode = iota
	searchLocalAll
	searchSource
)

func (s searchMode) String() string {
	switch s {
	case searchLocalAll:
		return "本地全部"
	case searchSource:
		return "音源搜索"
	default:
		return "当前歌单"
	}
}

func (m *Model) openLocalSearch(mode searchMode) {
	m.searchMode = mode
	_ = m.switchView(viewSearch)
	m.searchEditing = true
	m.searchInput = m.searchKeyword
	m.searchIdx = 0
	m.searchBusy = false
	m.searchResults = nil
	m.searchTypedEntries = nil
	m.searchTypedHasMore = false
	m.searchPage = 1
	m.searchPages = 0
}

func (m *Model) openSourceSearch() {
	m.searchMode = searchSource
	_ = m.switchView(viewSearch)
	m.searchEditing = true
	m.searchInput = m.searchKeyword
	m.searchIdx = 0
}

func (m *Model) handleSearchKey(key tea.Key) (tea.Model, tea.Cmd) {
	switch {
	case m.match(keymap.LocalSearch, key):
		m.openLocalSearch(searchLocalPlaylist)
		return m, nil
	case m.match(keymap.Search, key):
		m.openSourceSearch()
		return m, nil
	case m.match(keymap.Up, key):
		if m.searchIdx > 0 {
			m.searchIdx--
		}
		return m, nil
	case m.match(keymap.Down, key):
		if m.searchIdx < m.currentSearchLen()-1 {
			m.searchIdx++
		}
		return m, nil
	case key.Code == tea.KeyEnter || m.match(keymap.PlaySelected, key):
		if m.searchMode == searchSource {
			return m, m.playSearchResult(m.searchIdx)
		}
		return m, m.playLocalResult(m.searchIdx)
	case m.match(keymap.Enqueue, key):
		if m.searchMode == searchSource {
			return m, m.enqueueSearchResult(m.searchIdx)
		}
		return m, m.enqueueLocalResult(m.searchIdx)
	case m.match(keymap.PlayNext, key):
		if m.searchMode == searchSource {
			if song, ok := m.selectedSearchSong(m.searchIdx); ok {
				return m, m.insertNext(song)
			}
			return m, nil
		}
		return m, m.insertNextLocalResult(m.searchIdx)
	case m.match(keymap.Refresh, key):
		return m, m.toggleSearchScope()
	case m.match(keymap.Source, key):
		if m.searchMode != searchSource {
			m.setNotice("r 切换当前歌单/本地全部；s 仅用于音源搜索", false)
			return m, nil
		}
		return m, m.cycleSearchSource()
	case isCtrl(key, 'g'):
		return m, m.cycleSearchKind()
	case (isCtrl(key, 't') || isKey(key, "#")) && m.searchMode != searchSource:
		return m, m.openTagsFilter(m.searchMode == searchLocalPlaylist)
	case isCtrl(key, 'x') && m.searchMode != searchSource && m.tagFilter.active():
		return m, m.clearTagFilter()
	}
	return m.handleCommonPlaybackKey(key)
}

func (m *Model) activeSearchKind() source.SearchKind {
	if m.searchMode != searchSource {
		return source.SearchTracks
	}
	return source.ParseSearchKind(string(m.searchKind))
}

func searchKindLabel(kind source.SearchKind) string {
	switch source.ParseSearchKind(string(kind)) {
	case source.SearchRadios:
		return "播客"
	case source.SearchPrograms:
		return "声音"
	default:
		return "歌曲"
	}
}

func (m *Model) supportsTypedSearch() bool {
	if m.sources == nil {
		return false
	}
	if m.searchSource != "" {
		_, ok := m.sources.Get(m.searchSource).(source.TypedSearcher)
		return ok
	}
	for _, src := range m.sources.All() {
		if _, ok := src.(source.TypedSearcher); ok {
			return true
		}
	}
	return false
}

func (m *Model) cycleSearchKind() tea.Cmd {
	if m.searchMode != searchSource {
		m.setNotice("ctrl+g 仅用于音源搜索切换歌曲/播客/声音", false)
		return nil
	}
	if !m.supportsTypedSearch() {
		m.searchKind = source.SearchTracks
		m.searchTypedEntries = nil
		m.searchTypedHasMore = false
		label := "当前音源"
		if m.searchSource != "" {
			label = m.sourceName(m.searchSource)
		}
		m.setNotice(label+"仅支持歌曲搜索", false)
		return nil
	}
	switch m.activeSearchKind() {
	case source.SearchTracks:
		m.searchKind = source.SearchRadios
	case source.SearchRadios:
		m.searchKind = source.SearchPrograms
	default:
		m.searchKind = source.SearchTracks
	}
	m.searchPage = 1
	m.searchPages = 0
	m.searchResults = nil
	m.searchTypedEntries = nil
	m.searchTypedHasMore = false
	m.searchIdx = 0
	if !m.searchEditing && strings.TrimSpace(m.searchKeyword) != "" {
		m.searchBusy = true
		return m.searchCmd(m.searchKeyword, 1)
	}
	m.setNotice("搜索类型："+searchKindLabel(m.searchKind), false)
	return nil
}

func (m *Model) currentSearchLen() int {
	if m.searchMode == searchSource {
		if m.activeSearchKind() != source.SearchTracks {
			return len(m.searchTypedEntries)
		}
		return len(m.searchResults)
	}
	return len(m.localResults)
}

func (m *Model) toggleSearchScope() tea.Cmd {
	if m.searchMode == searchSource {
		if strings.TrimSpace(m.searchKeyword) == "" {
			return nil
		}
		m.searchPage = 1
		m.searchPages = 0
		m.searchResults = nil
		m.searchTypedEntries = nil
		m.searchTypedHasMore = false
		m.searchIdx = 0
		m.searchBusy = true
		return m.searchCmd(m.searchKeyword, 1)
	}
	if m.searchMode == searchLocalPlaylist {
		m.searchMode = searchLocalAll
	} else {
		m.searchMode = searchLocalPlaylist
	}
	m.searchIdx = 0
	m.searchBusy = false
	return m.runLocalSearch()
}

func (m *Model) runLocalSearch() tea.Cmd {
	query := strings.TrimSpace(m.searchKeyword)
	m.searchIdx = 0
	m.localSearchGen++
	gen := m.localSearchGen
	if query == "" && !m.tagFilter.active() {
		m.searchBusy = false
		m.localResults = nil
		m.localSearchHits = nil
		return nil
	}
	playlistID := ""
	if m.searchMode == searchLocalPlaylist {
		playlistID = m.currentPlaylistID()
	}
	if m.isDaemonClient() {
		var restrictIDs map[string]bool
		if m.searchMode == searchLocalPlaylist && playlistID == "" {
			restrictIDs = make(map[string]bool, len(m.songs))
			for _, song := range m.songs {
				norm := store.NormalizeSong(song)
				if norm.ID != "" {
					restrictIDs[norm.ID] = true
				}
			}
			if len(restrictIDs) == 0 {
				m.searchBusy = false
				m.localResults = nil
				m.localSearchHits = nil
				return nil
			}
		}
		m.searchBusy = true
		return m.runDaemonSemanticSearchCmd(gen, m.searchMode, query, m.tagFilter, playlistID, restrictIDs)
	}
	m.searchBusy = false
	hits, err := m.searchLocalStoreSemantic(m.searchMode, query, m.tagFilter, playlistID)
	if err != nil {
		m.setError(err)
		return nil
	}
	m.applyLocalSemanticHits(hits)
	return nil
}

func songMatches(song store.Song, lowerQuery string) bool {
	return strings.Contains(strings.ToLower(song.Title), lowerQuery) ||
		strings.Contains(strings.ToLower(song.CustomTitle), lowerQuery) ||
		strings.Contains(strings.ToLower(song.Artist), lowerQuery) ||
		strings.Contains(strings.ToLower(song.Album), lowerQuery)
}

func (m *Model) playLocalResult(idx int) tea.Cmd {
	if idx < 0 || idx >= len(m.localResults) {
		return nil
	}
	song := store.NormalizeSong(m.localResults[idx])
	queue := append([]store.Song(nil), m.localResults...)
	queueIdx := idx
	if m.searchMode == searchLocalPlaylist {
		queue = append([]store.Song(nil), m.songs...)
		queueIdx = -1
		for i := range queue {
			if queue[i].ID == song.ID {
				queueIdx = i
				break
			}
		}
		if queueIdx < 0 {
			queue = []store.Song{song}
			queueIdx = 0
		}
	}
	if m.isDaemonClient() {
		playlistID := ""
		if m.searchMode == searchLocalPlaylist {
			playlistID = m.currentPlaylistID()
		}
		randomStart := false
		return m.daemonPlayBatchOpts("play", playlistID, queue, queueIdx, "", &randomStart)
	}
	if m.searchMode == searchLocalPlaylist {
		m.setPlayingPlaylist(m.currentPlaylistID())
	} else {
		m.setPlayingPlaylist("")
	}
	m.loadQueue(queue, queueIdx)
	return m.playSong(m.queue[m.queueIdx])
}

func (m *Model) addLocalResultToPlaylist(idx int) tea.Cmd {
	if idx < 0 || idx >= len(m.localResults) {
		return nil
	}
	return m.openAddSongPicker(m.localResults[idx])
}

func (m *Model) enqueueLocalResult(idx int) tea.Cmd {
	if idx < 0 || idx >= len(m.localResults) {
		return nil
	}
	return m.enqueueSong(m.localResults[idx])
}

func (m *Model) insertNextLocalResult(idx int) tea.Cmd {
	if idx < 0 || idx >= len(m.localResults) {
		return nil
	}
	return m.insertNext(m.localResults[idx])
}

// cycleSearchSource 在「全部 / 各音源」之间切换搜索范围。
func (m *Model) cycleSearchSource() tea.Cmd {
	if m.sources == nil {
		return nil
	}
	order := []source.ID{""}
	for _, src := range m.sources.All() {
		if src.Caps().Has(source.CapSearch) {
			order = append(order, src.ID())
		}
	}
	idx := 0
	for i, id := range order {
		if id == m.searchSource {
			idx = i
			break
		}
	}
	m.searchSource = order[(idx+1)%len(order)]
	if !m.supportsTypedSearch() {
		m.searchKind = source.SearchTracks
	}
	label := "全部音源"
	if m.searchSource != "" {
		label = m.sourceName(m.searchSource)
	}
	m.searchPage = 1
	m.searchPages = 0
	m.searchResults = nil
	m.searchTypedEntries = nil
	m.searchTypedHasMore = false
	m.searchIdx = 0
	if m.searchKeyword != "" {
		m.searchBusy = true
		return m.searchCmd(m.searchKeyword, 1)
	}
	m.setNotice("搜索源："+label, false)
	return nil
}

// changeSearchPage 在搜索结果里翻页；page 结果返回前忽略重复按键。
func (m *Model) changeSearchPage(delta int) tea.Cmd {
	if m.searchKeyword == "" || m.searchBusy {
		return nil
	}
	target := m.searchPage + delta
	if target < 1 {
		m.setNotice("已经是第一页", false)
		return nil
	}
	if m.activeSearchKind() != source.SearchTracks {
		if delta > 0 && !m.searchTypedHasMore {
			m.setNotice("已经是最后一页", false)
			return nil
		}
	} else if m.searchPages > 0 && target > m.searchPages {
		m.setNotice("已经是最后一页", false)
		return nil
	}
	m.searchPage = target
	m.searchBusy = true
	return m.searchCmd(m.searchKeyword, target)
}

func (m *Model) handleSearchInput(key tea.Key) (tea.Model, tea.Cmd) {
	if isCtrl(key, 'c') {
		m.shutdown()
		return m, tea.Quit
	}
	if isCtrl(key, 'g') && m.searchMode == searchSource {
		return m, m.cycleSearchKind()
	}
	if isCtrl(key, 't') && m.searchMode != searchSource {
		m.searchEditing = false
		return m, m.openTagsFilter(m.searchMode == searchLocalPlaylist)
	}
	if key.Code == tea.KeyTab {
		m.searchEditing = false
		return m.handleKey(key)
	}
	switch key.Code {
	case tea.KeyEnter:
		m.searchEditing = false
		keyword := strings.TrimSpace(m.searchInput)
		m.searchKeyword = keyword
		m.searchIdx = 0
		if m.searchMode == searchSource {
			m.searchPage = 1
			m.searchPages = 0
			m.searchResults = nil
			m.searchTypedEntries = nil
			m.searchTypedHasMore = false
			if keyword == "" {
				m.searchBusy = false
				return m, nil
			}
			if cmd, matched := m.openLink(keyword); matched {
				m.searchBusy = false
				return m, cmd
			}
			m.searchBusy = true
			return m, m.searchCmd(keyword, 1)
		}
		m.searchBusy = false
		m.searchResults = nil
		m.searchTypedEntries = nil
		m.searchTypedHasMore = false
		return m, m.runLocalSearch()
	case tea.KeyEscape:
		m.searchEditing = false
		return m, nil
	case tea.KeyBackspace:
		if r := []rune(m.searchInput); len(r) > 0 {
			m.searchInput = string(r[:len(r)-1])
		}
		return m, nil
	}
	if isCtrl(key, 'u') {
		m.searchInput = ""
		return m, nil
	}
	if key.Text != "" && key.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) == 0 {
		m.searchInput += key.Text
	}
	return m, nil
}

func (m *Model) searchResultSong(idx int) store.Song {
	return app.SongFromTrack(m.searchResults[idx].Track)
}

func (m *Model) selectedSearchSong(idx int) (store.Song, bool) {
	if m.activeSearchKind() != source.SearchTracks {
		if idx < 0 || idx >= len(m.searchTypedEntries) {
			return store.Song{}, false
		}
		entry := m.searchTypedEntries[idx]
		if entry.Track == nil {
			return store.Song{}, false
		}
		return app.SongFromTrack(*entry.Track), true
	}
	if idx < 0 || idx >= len(m.searchResults) {
		return store.Song{}, false
	}
	return m.searchResultSong(idx), true
}

func (m *Model) playSearchResult(idx int) tea.Cmd {
	if m.activeSearchKind() != source.SearchTracks {
		if idx < 0 || idx >= len(m.searchTypedEntries) {
			return nil
		}
		entry := m.searchTypedEntries[idx]
		if entry.Track == nil {
			if entry.Ref.Source != "" && entry.Ref.Kind != "" {
				return m.enterBrowse(entry.Ref)
			}
			return nil
		}
		song := app.SongFromTrack(*entry.Track)
		if m.isDaemonClient() {
			return m.daemonPlaySong(song, 0)
		}
		song = m.ensureStored(song)
		m.withQueueChange("enqueue", func(c *player.Controller) {
			c.SetIndex(c.Enqueue(song))
		})
		m.queueCursor = m.queueIdx
		m.setPlayingPlaylist("")
		m.persistQueue()
		return m.playSong(song)
	}
	if idx < 0 || idx >= len(m.searchResults) {
		return nil
	}
	if m.isDaemonClient() {
		return m.daemonPlaySong(m.searchResultSong(idx), 0)
	}
	song := m.ensureStored(m.searchResultSong(idx))
	m.withQueueChange("enqueue", func(c *player.Controller) {
		// Enqueue 返回追加位置；不要读 m.queue（闭包执行时它还是旧长度）。
		c.SetIndex(c.Enqueue(song))
	})
	m.queueCursor = m.queueIdx
	m.setPlayingPlaylist("")
	m.persistQueue()
	return m.playSong(song)
}

func (m *Model) addSearchResultToPlaylist(idx int) tea.Cmd {
	song, ok := m.selectedSearchSong(idx)
	if !ok {
		return nil
	}
	return m.openAddSongPicker(song)
}

func (m *Model) enqueueSearchResult(idx int) tea.Cmd {
	song, ok := m.selectedSearchSong(idx)
	if !ok {
		return nil
	}
	return m.enqueueSong(song)
}
