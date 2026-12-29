package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

// tagsFilterState 管理「AI 标签筛选」浮层的交互状态。
type tagsFilterState struct {
	gen           int
	playlistID    string
	playlistTitle string
	returnMode    searchMode
	busy          bool
	err           string
	facets        tagFacetsData
	cursor        int
	selected      map[string]string // lower(tag) -> canonical tag
	selectedOrder []string          // 保留勾选顺序（存 lower(tag)）
	matchAny      bool
	energy        string
	instrumental  *bool
}

// trackTagsState 管理「单曲 AI 标签与摘要」浮层的交互状态。
type trackTagsState struct {
	gen    int
	song   store.Song
	busy   bool
	err    string
	detail trackTagsDetail
	cursor int
}

func (s *tagsFilterState) isSelected(tag string) bool {
	if s == nil {
		return false
	}
	_, ok := s.selected[strings.ToLower(strings.TrimSpace(tag))]
	return ok
}

func (s *tagsFilterState) toggleTag(tag string) {
	if s == nil {
		return
	}
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return
	}
	key := strings.ToLower(tag)
	if s.selected == nil {
		s.selected = map[string]string{}
	}
	if _, exists := s.selected[key]; exists {
		delete(s.selected, key)
		out := s.selectedOrder[:0]
		for _, k := range s.selectedOrder {
			if k != key {
				out = append(out, k)
			}
		}
		s.selectedOrder = out
		return
	}
	s.selected[key] = tag
	s.selectedOrder = append(s.selectedOrder, key)
}

func (s *tagsFilterState) clear() {
	if s == nil {
		return
	}
	s.selected = map[string]string{}
	s.selectedOrder = nil
	s.matchAny = false
	s.energy = ""
	s.instrumental = nil
}

func (s *tagsFilterState) selectedTags() []string {
	if s == nil || len(s.selectedOrder) == 0 {
		return nil
	}
	out := make([]string, 0, len(s.selectedOrder))
	for _, k := range s.selectedOrder {
		if label, ok := s.selected[k]; ok && label != "" {
			out = append(out, label)
		}
	}
	return out
}

func (s *tagsFilterState) toFilter() tagSearchFilter {
	return tagSearchFilter{
		Tags:         s.selectedTags(),
		MatchAnyTag:  s.matchAny,
		Energy:       s.energy,
		Instrumental: cloneBoolPtr(s.instrumental),
	}
}

func (s *tagsFilterState) cycleEnergy() {
	switch strings.ToLower(strings.TrimSpace(s.energy)) {
	case "":
		s.energy = "low"
	case "low":
		s.energy = "medium"
	case "medium":
		s.energy = "high"
	default:
		s.energy = ""
	}
}

func (s *tagsFilterState) cycleInstrumental() {
	if s.instrumental == nil {
		v := true
		s.instrumental = &v
		return
	}
	if *s.instrumental {
		v := false
		s.instrumental = &v
		return
	}
	s.instrumental = nil
}

// openTagsFilter 打开 AI 标签筛选浮层。scopeToCurrentPlaylist 为 true 且存在当前歌单时限定在当前歌单。
func (m *Model) openTagsFilter(scopeToCurrentPlaylist bool) tea.Cmd {
	m.tagsFilterGen++
	gen := m.tagsFilterGen
	playlistID := ""
	playlistTitle := ""
	returnMode := searchLocalAll
	if scopeToCurrentPlaylist {
		if p, ok := m.currentPlaylist(); ok && p.ID != "" {
			playlistID = p.ID
			playlistTitle = p.Title
			returnMode = searchLocalPlaylist
		}
	}
	state := &tagsFilterState{
		gen:           gen,
		playlistID:    playlistID,
		playlistTitle: playlistTitle,
		returnMode:    returnMode,
		busy:          true,
		selected:      map[string]string{},
		matchAny:      m.tagFilter.MatchAnyTag,
		energy:        m.tagFilter.Energy,
		instrumental:  cloneBoolPtr(m.tagFilter.Instrumental),
	}
	for _, t := range m.tagFilter.Tags {
		state.toggleTag(t)
	}
	m.tagsFilter = state
	return m.loadTagFacetsCmd(gen, playlistID)
}

// openTrackTags 打开单首曲目的 AI 标签与摘要详情浮层。
func (m *Model) openTrackTags(song store.Song) tea.Cmd {
	norm := store.NormalizeSong(song)
	if norm.ID == "" {
		m.setNotice("当前曲目缺少有效标识，无法查看 AI 标签", true)
		return nil
	}
	m.trackTagsGen++
	gen := m.trackTagsGen
	m.trackTags = &trackTagsState{
		gen:  gen,
		song: norm,
		busy: true,
	}
	return m.loadTrackTagsCmd(gen, norm.ID)
}

// openActionTrackTags 为当前选中或正在播放的曲目打开 AI 标签与摘要详情。
func (m *Model) openActionTrackTags() tea.Cmd {
	song, ok := m.actionSong()
	if !ok {
		m.setNotice("当前页面没有可查看标签的歌曲", true)
		return nil
	}
	return m.openTrackTags(song)
}

// applyTagFilterAndSearch 应用筛选条件并跳转到本地搜索视图执行检索。
func (m *Model) applyTagFilterAndSearch(filter tagSearchFilter, mode searchMode, resetKeyword bool) tea.Cmd {
	if mode == searchSource {
		mode = searchLocalAll
	}
	m.tagFilter = filter.clone()
	m.searchMode = mode
	if resetKeyword {
		m.searchKeyword = ""
		m.searchInput = ""
	}
	_ = m.switchView(viewSearch)
	m.searchEditing = false
	m.searchIdx = 0
	m.searchResults = nil
	m.searchTypedEntries = nil
	m.searchTypedHasMore = false
	return m.runLocalSearch()
}

// clearTagFilter 清空本地搜索的 AI 标签筛选并刷新结果。
func (m *Model) clearTagFilter() tea.Cmd {
	if !m.tagFilter.active() {
		return nil
	}
	m.tagFilter.clear()
	m.setNotice("已清空 AI 标签筛选", false)
	if m.view == viewSearch && m.searchMode != searchSource {
		return m.runLocalSearch()
	}
	return nil
}

// applyLocalSemanticHits 将语义搜索命中列表同步写入 localSearchHits 与 localResults。
func (m *Model) applyLocalSemanticHits(hits []semanticSearchHit) {
	m.localSearchHits = hits
	songs := make([]store.Song, len(hits))
	for i := range hits {
		songs[i] = hits[i].Song
	}
	m.localResults = songs
	if m.searchIdx >= len(m.localResults) {
		m.searchIdx = max(0, len(m.localResults)-1)
	}
	if m.searchIdx < 0 {
		m.searchIdx = 0
	}
}

// handleTagsMsg 处理标签浮层与本地语义检索的异步消息。
func (m *Model) handleTagsMsg(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tagFacetsLoadedMsg:
		if m.tagsFilter == nil || msg.gen != m.tagsFilter.gen {
			return nil, true
		}
		m.tagsFilter.busy = false
		if msg.err != nil {
			m.tagsFilter.err = msg.err.Error()
			return nil, true
		}
		m.tagsFilter.err = ""
		m.tagsFilter.facets = msg.facets
		if m.tagsFilter.cursor >= len(msg.facets.Tags) {
			m.tagsFilter.cursor = max(0, len(msg.facets.Tags)-1)
		}
		return nil, true

	case trackTagsLoadedMsg:
		if m.trackTags == nil || msg.gen != m.trackTags.gen {
			return nil, true
		}
		m.trackTags.busy = false
		if msg.err != nil {
			m.trackTags.err = msg.err.Error()
			return nil, true
		}
		m.trackTags.err = ""
		m.trackTags.detail = msg.detail
		if m.trackTags.cursor >= len(msg.detail.Tags) {
			m.trackTags.cursor = max(0, len(msg.detail.Tags)-1)
		}
		return nil, true

	case localSemanticSearchMsg:
		if msg.gen != m.localSearchGen || m.searchMode != msg.mode {
			return nil, true
		}
		m.searchBusy = false
		if msg.err != nil {
			m.setError(msg.err)
			return nil, true
		}
		m.applyLocalSemanticHits(msg.hits)
		return nil, true
	}
	return nil, false
}

func (m *Model) handleTagsFilterKey(key tea.Key) (tea.Model, tea.Cmd) {
	f := m.tagsFilter
	if f == nil {
		return m, nil
	}
	switch {
	case isCtrl(key, 'c'):
		m.shutdown()
		return m, tea.Quit
	case key.Code == tea.KeyEscape || m.match(keymap.Quit, key) || m.match(keymap.Back, key):
		m.tagsFilter = nil
		return m, nil
	case m.match(keymap.Up, key):
		if f.cursor > 0 {
			f.cursor--
		}
		return m, nil
	case m.match(keymap.Down, key):
		if f.cursor < len(f.facets.Tags)-1 {
			f.cursor++
		}
		return m, nil
	case m.match(keymap.Top, key):
		f.cursor = 0
		return m, nil
	case m.match(keymap.Bottom, key):
		f.cursor = max(0, len(f.facets.Tags)-1)
		return m, nil
	case key.Code == tea.KeySpace || key.Text == " ":
		if f.cursor >= 0 && f.cursor < len(f.facets.Tags) {
			f.toggleTag(f.facets.Tags[f.cursor].Tag)
		}
		return m, nil
	case isKey(key, "a"):
		f.matchAny = !f.matchAny
		return m, nil
	case isKey(key, "e"):
		f.cycleEnergy()
		return m, nil
	case isKey(key, "i"):
		f.cycleInstrumental()
		return m, nil
	case isKey(key, "c"):
		f.clear()
		return m, nil
	case isKey(key, "r"):
		return m, m.toggleTagsFilterScope()
	case key.Code == tea.KeyEnter:
		filter := f.toFilter()
		mode := f.returnMode
		m.tagsFilter = nil
		return m, m.applyTagFilterAndSearch(filter, mode, false)
	}
	return m, nil
}

func (m *Model) toggleTagsFilterScope() tea.Cmd {
	f := m.tagsFilter
	if f == nil {
		return nil
	}
	if f.playlistID != "" {
		f.playlistID = ""
		f.playlistTitle = ""
		f.returnMode = searchLocalAll
	} else if p, ok := m.currentPlaylist(); ok && p.ID != "" {
		f.playlistID = p.ID
		f.playlistTitle = p.Title
		f.returnMode = searchLocalPlaylist
	} else {
		return nil
	}
	m.tagsFilterGen++
	f.gen = m.tagsFilterGen
	f.busy = true
	f.err = ""
	f.cursor = 0
	return m.loadTagFacetsCmd(f.gen, f.playlistID)
}

func (m *Model) scrollTagsFilter(dir int) {
	f := m.tagsFilter
	if f == nil || len(f.facets.Tags) == 0 {
		return
	}
	f.cursor = clampInt(f.cursor+dir, 0, len(f.facets.Tags)-1)
}

func (m *Model) handleTagsFilterClick(mouse tea.Mouse) (tea.Model, tea.Cmd) {
	lines, listStart, maxRows := m.tagsFilterLayout()
	left, top, w, h, ok := overlayBoxBounds(lines, m.width, m.height)
	if !ok {
		return m, nil
	}
	if mouse.X < left || mouse.X >= left+w || mouse.Y < top || mouse.Y >= top+h {
		m.tagsFilter = nil
		return m, nil
	}
	f := m.tagsFilter
	if f == nil || mouse.Button != tea.MouseLeft || listStart < 0 || len(f.facets.Tags) == 0 {
		return m, nil
	}
	if mouse.X > left && mouse.X < left+w-1 {
		row := mouse.Y - top
		start, end := windowRange(len(f.facets.Tags), f.cursor, maxRows)
		rel := row - listStart
		if rel >= 0 && start+rel < end {
			idx := start + rel
			f.cursor = idx
			f.toggleTag(f.facets.Tags[idx].Tag)
		}
	}
	return m, nil
}

func (m *Model) handleTrackTagsKey(key tea.Key) (tea.Model, tea.Cmd) {
	t := m.trackTags
	if t == nil {
		return m, nil
	}
	switch {
	case isCtrl(key, 'c'):
		m.shutdown()
		return m, tea.Quit
	case key.Code == tea.KeyEscape || m.match(keymap.Quit, key) || m.match(keymap.Back, key):
		m.trackTags = nil
		return m, nil
	case m.match(keymap.Up, key):
		if t.cursor > 0 {
			t.cursor--
		}
		return m, nil
	case m.match(keymap.Down, key):
		if t.cursor < len(t.detail.Tags)-1 {
			t.cursor++
		}
		return m, nil
	case m.match(keymap.Top, key):
		t.cursor = 0
		return m, nil
	case m.match(keymap.Bottom, key):
		t.cursor = max(0, len(t.detail.Tags)-1)
		return m, nil
	case key.Code == tea.KeyEnter:
		if !t.busy && t.detail.Found && t.cursor >= 0 && t.cursor < len(t.detail.Tags) {
			chosen := t.detail.Tags[t.cursor]
			m.trackTags = nil
			return m, m.applyTagFilterAndSearch(tagSearchFilter{Tags: []string{chosen}}, searchLocalAll, true)
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) scrollTrackTags(dir int) {
	t := m.trackTags
	if t == nil || len(t.detail.Tags) == 0 {
		return
	}
	t.cursor = clampInt(t.cursor+dir, 0, len(t.detail.Tags)-1)
}

func (m *Model) handleTrackTagsClick(mouse tea.Mouse) (tea.Model, tea.Cmd) {
	lines, listStart, maxRows := m.trackTagsLayout()
	left, top, w, h, ok := overlayBoxBounds(lines, m.width, m.height)
	if !ok {
		return m, nil
	}
	if mouse.X < left || mouse.X >= left+w || mouse.Y < top || mouse.Y >= top+h {
		m.trackTags = nil
		return m, nil
	}
	t := m.trackTags
	if t == nil || mouse.Button != tea.MouseLeft || listStart < 0 || !t.detail.Found || len(t.detail.Tags) == 0 {
		return m, nil
	}
	if mouse.X > left && mouse.X < left+w-1 {
		row := mouse.Y - top
		start, end := windowRange(len(t.detail.Tags), t.cursor, maxRows)
		rel := row - listStart
		if rel >= 0 && start+rel < end {
			idx := start + rel
			t.cursor = idx
			chosen := t.detail.Tags[idx]
			m.trackTags = nil
			return m, m.applyTagFilterAndSearch(tagSearchFilter{Tags: []string{chosen}}, searchLocalAll, true)
		}
	}
	return m, nil
}
