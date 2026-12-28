package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

type browseState struct {
	ref                 source.BrowseRef
	isRoots             bool        // 聚合全部音源的发现与电台入口选择层
	song                *store.Song // 首层为歌曲关联的歌手/UP 主列表
	authorsOnly         bool        // 当前播放作者入口仅包含人物，不把所属电台计为作者
	result              source.BrowsePage
	cursor, requestPage int
	busy                bool
	err, feedback       string
	request             int
	cancel              context.CancelFunc
	history             []*browseState
}
type browseMsg struct {
	request int
	result  source.BrowsePage
	err     error
}
type browseImportMsg struct {
	title    string
	playlist store.Playlist
	err      error
}
type personalFMMsg struct {
	source source.ID
	songs  []store.Song
	err    error
}

func (m *Model) closeBrowse() {
	if m.browse != nil && m.browse.cancel != nil {
		m.browse.cancel()
	}
	m.browse = nil
}

func (m *Model) activeBrowseState() *browseState {
	if m.browse != nil {
		return m.browse
	}
	if m.view == viewDiscover {
		return m.discover
	}
	return nil
}

func (m *Model) browseSource(id source.ID) source.Browser {
	if m.sources == nil {
		return nil
	}
	s := m.sources.Get(id)
	if s == nil || !s.Caps().Has(source.CapBrowse) {
		return nil
	}
	b, _ := s.(source.Browser)
	return b
}

func (m *Model) allBrowseRoots() []source.BrowseEntry {
	if m.sources == nil {
		return nil
	}
	var out []source.BrowseEntry
	for _, src := range m.sources.All() {
		if browser := m.browseSource(src.ID()); browser != nil {
			out = append(out, browser.BrowseRoots()...)
			if src.ID() == source.Bilibili && src.LoggedIn() {
				out = append(out,
					source.BrowseEntry{
						Title:    "B 站 · 订阅的收藏夹与合集",
						Subtitle: "浏览订阅的他人收藏夹与合集",
						Ref:      source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseCollected},
					},
					source.BrowseEntry{
						Title:    "B 站 · 稍后再看",
						Subtitle: "浏览 B 站稍后再看列表，支持加入曲库",
						Ref:      source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseWatchLater},
					},
				)
			}
		}
	}
	return out
}

// openLink 解析单曲或浏览页面链接（与 session.OpenLink 口径一致）：
// 优先匹配单曲引用直接播放，未命中时回退识别 BrowseRef 并打开浏览浮层。
func (m *Model) openLink(raw string) (tea.Cmd, bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return nil, false
	}
	if m.sources != nil {
		if ref, matched, err := m.sources.ParseTarget(text, 0); matched && err == nil {
			song := store.NormalizeSong(store.Song{
				Source:   string(ref.Source),
				RemoteID: ref.ExternalID,
				Page:     ref.Page,
				CID:      ref.CID,
			})
			return m.playSong(song), true
		}
	}
	if browseRef, err := source.ParseBrowseTarget(text); err == nil {
		return m.openBrowse(browseRef), true
	}
	return nil, false
}

func (m *Model) openProfiles(song store.Song) tea.Cmd {
	m.closeBrowse()
	return m.enterProfiles(song)
}
func (m *Model) enterProfiles(song store.Song) tea.Cmd {
	return m.pushBrowseIn(&m.browse, &browseState{song: &song, ref: source.BrowseRef{Source: source.ID(song.Source)}, result: source.BrowsePage{Title: "歌手 / 用户主页"}})
}

// openCurrentProfiles 固定使用按键时的当前播放曲目，不随列表焦点变化。
func (m *Model) openCurrentProfiles() tea.Cmd {
	if m.current == nil {
		message := "当前没有正在播放的歌曲"
		m.setNotice(message, true)
		if m.content != nil {
			m.content.feedback = message
		}
		if b := m.activeBrowseState(); b != nil {
			b.feedback = message
		}
		return nil
	}
	song := *m.current
	m.closeContent()
	return m.pushBrowseIn(&m.browse, &browseState{song: &song, authorsOnly: true, ref: source.BrowseRef{Source: source.ID(song.Source)}, result: source.BrowsePage{Title: "当前播放 · 作者"}})
}
func (m *Model) openSelectedProfiles() tea.Cmd {
	song, ok := m.selectedViewSong()
	if !ok {
		m.setNotice("当前页面没有选中的歌曲", true)
		return nil
	}
	return m.openProfiles(song)
}
func (m *Model) openBrowse(ref source.BrowseRef) tea.Cmd {
	m.closeBrowse()
	m.browse = &browseState{ref: ref, result: source.BrowsePage{Title: "内容浏览"}}
	return m.requestBrowseIn(&m.browse, 1)
}
func (m *Model) enterBrowse(ref source.BrowseRef) tea.Cmd {
	return m.enterBrowseIn(&m.browse, ref)
}
func (m *Model) enterBrowseIn(slot **browseState, ref source.BrowseRef) tea.Cmd {
	return m.pushBrowseIn(slot, &browseState{ref: ref, result: source.BrowsePage{Title: "内容浏览"}})
}
func (m *Model) pushBrowseIn(slot **browseState, next *browseState) tea.Cmd {
	if old := *slot; old != nil {
		if old.cancel != nil {
			old.cancel()
		}
		next.history = append(append([]*browseState{}, old.history...), old)
	}
	*slot = next
	return m.requestBrowseIn(slot, 1)
}
func (m *Model) requestBrowse(page int) tea.Cmd {
	return m.requestBrowseIn(&m.browse, page)
}
func (m *Model) requestBrowseIn(slot **browseState, page int) tea.Cmd {
	b := *slot
	if b == nil {
		return nil
	}
	if b.cancel != nil {
		b.cancel()
	}
	m.browseRequest++
	b.request = m.browseRequest
	b.requestPage = max(1, page)
	b.err = ""
	b.feedback = ""
	src := m.browseSource(b.ref.Source)
	if src == nil {
		b.err = "此音源不支持主页浏览"
		b.busy = false
		return nil
	}
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 50*time.Second)
	b.cancel = cancel
	b.busy = true
	ref, request, p, authorsOnly := b.ref, b.request, b.requestPage, b.authorsOnly
	var song *store.Song
	if b.song != nil {
		cp := *b.song
		song = &cp
	}
	return func() tea.Msg {
		defer cancel()
		var result source.BrowsePage
		var err error
		if song != nil {
			displayTitle := song.DisplayTitle()
			result.Title = "歌手 / 用户主页 · " + displayTitle
			result.Page = 1
			result.Entries, err = src.TrackProfiles(ctx, app.RefFromSong(*song))
			if authorsOnly {
				result.Title = "当前播放 · 作者 · " + displayTitle
				var authors []source.BrowseEntry
				seen := map[source.BrowseRef]bool{}
				for _, entry := range result.Entries {
					if entry.Track == nil && entry.Ref.ID != "" && (entry.Ref.Kind == source.BrowseArtist || entry.Ref.Kind == source.BrowseUser) && !seen[entry.Ref] {
						authors = append(authors, entry)
						seen[entry.Ref] = true
					}
				}
				result.Entries = authors
			}
		} else {
			result, err = src.Browse(ctx, ref, p)
		}
		return browseMsg{request: request, result: result, err: err}
	}
}

func (m *Model) handleBrowseMsg(msg tea.Msg) (tea.Cmd, bool) {
	switch v := msg.(type) {
	case browseImportMsg:
		if v.err != nil {
			m.setError(v.err)
			if b := m.activeBrowseState(); b != nil {
				b.feedback = "加入曲库失败：" + contentOneLine(v.err.Error())
			}
			return nil, true
		}
		label := strings.TrimSpace(v.title)
		if label == "" {
			label = strings.TrimSpace(v.playlist.Title)
		}
		if label == "" {
			label = "浏览歌单"
		}
		m.setNotice("已加入曲库："+label, false)
		if b := m.activeBrowseState(); b != nil {
			b.feedback = "已加入曲库：" + label
		}
		if m.store != nil {
			return m.loadLocalPlaylistsCmd(), true
		}
		return nil, true
	case personalFMMsg:
		if v.err != nil {
			m.setError(v.err)
			if b := m.activeBrowseState(); b != nil {
				b.feedback = contentOneLine(v.err.Error())
			}
			return nil, true
		}
		if len(v.songs) == 0 {
			m.setNotice("私人漫游暂无推荐曲目", true)
			if b := m.activeBrowseState(); b != nil {
				b.feedback = "私人漫游暂无推荐曲目"
			}
			return nil, true
		}
		return m.playBrowseTracksIn(v.songs, 0, "已开启私人漫游 FM", m.browse != nil), true
	case browseMsg:
		var slot **browseState
		switch {
		case m.browse != nil && m.browse.busy && m.browse.request == v.request:
			slot = &m.browse
		case m.discover != nil && m.discover.busy && m.discover.request == v.request:
			slot = &m.discover
		default:
			return nil, true
		}
		b := *slot
		b.busy = false
		if v.err != nil {
			b.err = v.err.Error()
			if v.result.Title != "" {
				b.result.Title = v.result.Title
			}
			return nil, true
		}
		b.result, b.cursor, b.err = v.result, 0, ""
		if b.song != nil && len(v.result.Entries) == 1 {
			entry := v.result.Entries[0]
			if entry.Track == nil && (entry.Ref.ID != "" || source.ValidateBrowseRef(entry.Ref) == nil) {
				*slot = &browseState{ref: entry.Ref, history: b.history, result: source.BrowsePage{Title: entry.Title}}
				return m.requestBrowseIn(slot, 1), true
			}
		}
		return nil, true
	default:
		return nil, false
	}
}

func (m *Model) scrollBrowse(n int) {
	if m.browse != nil {
		m.browse.cursor = clampInt(m.browse.cursor+n, 0, max(0, len(m.browse.result.Entries)-1))
	}
}

func browsePageTracks(entries []source.BrowseEntry) ([]store.Song, map[int]int) {
	var songs []store.Song
	idxMap := make(map[int]int)
	for i, entry := range entries {
		if entry.Track != nil {
			idxMap[i] = len(songs)
			songs = append(songs, app.SongFromTrack(*entry.Track))
		}
	}
	return songs, idxMap
}

func (m *Model) browseImportTargetOf(b *browseState) (source.BrowseRef, string, bool) {
	if b == nil || b.busy {
		return source.BrowseRef{}, "", false
	}
	if !b.isRoots && b.song == nil && source.CanImportBrowseRef(b.ref) {
		return b.ref, b.result.Title, true
	}
	if b.cursor >= 0 && b.cursor < len(b.result.Entries) {
		entry := b.result.Entries[b.cursor]
		if entry.Track == nil && source.CanImportBrowseRef(entry.Ref) {
			return entry.Ref, entry.Title, true
		}
	}
	return source.BrowseRef{}, "", false
}

func (m *Model) browseImportTarget() (source.BrowseRef, string, bool) {
	return m.browseImportTargetOf(m.browse)
}

func (m *Model) playBrowseTracks(songs []store.Song, startIdx int, notice string) tea.Cmd {
	return m.playBrowseTracksIn(songs, startIdx, notice, true)
}

func (m *Model) playBrowseTracksIn(songs []store.Song, startIdx int, notice string, closeOverlay bool) tea.Cmd {
	if len(songs) == 0 {
		return nil
	}
	startIdx = clampInt(startIdx, 0, len(songs)-1)
	if m.isDaemonClient() {
		if closeOverlay {
			m.closeBrowse()
		}
		if cmd := m.daemonPlayBatch("play", "", songs, startIdx, notice); cmd != nil {
			return cmd
		}
		return m.daemonPlaySong(songs[startIdx], 0)
	}
	stored := make([]store.Song, len(songs))
	for i, song := range songs {
		stored[i] = m.ensureStored(song)
	}
	m.setPlayingPlaylist("")
	m.loadQueue(stored, startIdx)
	m.persistQueue()
	if closeOverlay {
		m.closeBrowse()
	}
	if notice != "" {
		m.setNotice(notice, false)
	}
	return m.playSong(m.queue[m.queueIdx])
}

func (m *Model) startPersonalFMIn(srcID source.ID, closeOverlay bool) tea.Cmd {
	if m.isDaemonClient() {
		if closeOverlay {
			m.closeBrowse()
		}
		return m.daemonStartFM(srcID)
	}
	svc := m.service()
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	if b := m.activeBrowseState(); b != nil {
		b.feedback = "正在开启私人漫游…"
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, 30*time.Second)
		defer cancel()
		songs, err := svc.PersonalFM(ctx, srcID)
		return personalFMMsg{source: srcID, songs: songs, err: err}
	}
}

func (m *Model) importBrowseTargetIn(b *browseState, ref source.BrowseRef, title string) tea.Cmd {
	if m.isDaemonClient() {
		if b != nil {
			b.feedback = "正在加入曲库…"
		}
		return m.daemonImportBrowse(ref, title)
	}
	svc := m.service()
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	if b != nil {
		b.feedback = "正在加入曲库…"
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, 45*time.Second)
		defer cancel()
		imported, err := svc.ImportBrowsePlaylist(ctx, ref, title)
		if err == nil {
			_, _ = svc.PreparePlaylist(ctx, imported, true)
		}
		return browseImportMsg{title: imported.Title, playlist: imported, err: err}
	}
}

func (m *Model) activateBrowseEntry() tea.Cmd {
	return m.activateBrowseEntryIn(&m.browse, true)
}

func (m *Model) activateBrowseEntryIn(slot **browseState, isOverlay bool) tea.Cmd {
	b := *slot
	if b == nil || b.busy || b.err != "" {
		return nil
	}
	if b.ref.Kind == source.BrowseFM {
		return m.startPersonalFMIn(b.ref.Source, isOverlay)
	}
	if b.cursor < 0 || b.cursor >= len(b.result.Entries) {
		return nil
	}
	item := b.result.Entries[b.cursor]
	if item.Track == nil {
		return m.enterBrowseIn(slot, item.Ref)
	}
	songs, idxMap := browsePageTracks(b.result.Entries)
	return m.playBrowseTracksIn(songs, idxMap[b.cursor], "", isOverlay)
}

func (m *Model) popBrowseHistory(slot **browseState) (tea.Cmd, bool) {
	b := *slot
	if b == nil || len(b.history) == 0 {
		return nil, false
	}
	if b.cancel != nil {
		b.cancel()
	}
	*slot = b.history[len(b.history)-1]
	if (*slot).busy {
		return m.requestBrowseIn(slot, (*slot).requestPage), true
	}
	return nil, true
}

func (m *Model) handleBrowseKey(key tea.Key) (tea.Model, tea.Cmd) {
	return m.handleBrowseKeyIn(&m.browse, true, key)
}

func (m *Model) handleBrowseKeyIn(slot **browseState, isOverlay bool, key tea.Key) (tea.Model, tea.Cmd) {
	b := *slot
	if b == nil {
		return m, nil
	}
	if isOverlay {
		switch {
		case isCtrl(key, 'c'):
			m.closeBrowse()
			m.shutdown()
			return m, tea.Quit
		case m.match(keymap.Profiles, key):
			return m, m.openCurrentProfiles()
		case key.Code == tea.KeyEscape:
			m.closeBrowse()
			return m, nil
		case key.Code == tea.KeyBackspace || m.match(keymap.Back, key):
			if cmd, popped := m.popBrowseHistory(slot); popped {
				return m, cmd
			}
			m.closeBrowse()
			return m, nil
		}
	} else if key.Code == tea.KeyBackspace {
		if cmd, popped := m.popBrowseHistory(slot); popped {
			return m, cmd
		}
		return m, nil
	}
	if b.busy {
		if isOverlay {
			return m, nil
		}
		return m.handleCommonPlaybackKey(key)
	}
	pageStep := m.browseBodyHeight()
	if !isOverlay {
		pageStep = max(1, m.bodyHeight()-1)
	}
	switch {
	case m.match(keymap.Refresh, key):
		if b.isRoots {
			b.result.Entries = m.allBrowseRoots()
			b.cursor = clampInt(b.cursor, 0, max(0, len(b.result.Entries)-1))
			b.feedback = "已刷新发现入口"
			if !isOverlay {
				m.setNotice("已刷新发现入口", false)
			}
			return m, nil
		}
		return m, m.requestBrowseIn(slot, b.requestPage)
	case m.match(keymap.Up, key):
		b.cursor = clampInt(b.cursor-1, 0, max(0, len(b.result.Entries)-1))
		return m, nil
	case m.match(keymap.Down, key):
		b.cursor = clampInt(b.cursor+1, 0, max(0, len(b.result.Entries)-1))
		return m, nil
	case m.match(keymap.PageUp, key):
		b.cursor = clampInt(b.cursor-pageStep, 0, max(0, len(b.result.Entries)-1))
		return m, nil
	case m.match(keymap.PageDown, key):
		b.cursor = clampInt(b.cursor+pageStep, 0, max(0, len(b.result.Entries)-1))
		return m, nil
	case m.match(keymap.Top, key) || key.Code == tea.KeyHome:
		b.cursor = 0
		return m, nil
	case m.match(keymap.Bottom, key) || key.Code == tea.KeyEnd:
		b.cursor = max(0, len(b.result.Entries)-1)
		return m, nil
	case key.Text == "[" && b.result.Page > 1:
		return m, m.requestBrowseIn(slot, b.result.Page-1)
	case key.Text == "]" && b.result.HasMore:
		return m, m.requestBrowseIn(slot, b.result.Page+1)
	case isKey(key, "p"):
		if b.ref.Kind == source.BrowseFM {
			return m, m.startPersonalFMIn(b.ref.Source, isOverlay)
		}
		if b.cursor >= 0 && b.cursor < len(b.result.Entries) {
			entry := b.result.Entries[b.cursor]
			if entry.Track == nil && entry.Ref.Kind == source.BrowseFM {
				return m, m.startPersonalFMIn(entry.Ref.Source, isOverlay)
			}
		}
		if songs, _ := browsePageTracks(b.result.Entries); len(songs) > 0 {
			return m, m.playBrowseTracksIn(songs, 0, fmt.Sprintf("开始播放：%s（%d 首）", b.result.Title, len(songs)), isOverlay)
		}
		return m, nil
	case isKey(key, "S"):
		if ref, title, ok := m.browseImportTargetOf(b); ok {
			return m, m.importBrowseTargetIn(b, ref, title)
		}
		return m, nil
	}
	if b.err != "" {
		if isOverlay {
			return m, nil
		}
		return m.handleCommonPlaybackKey(key)
	}
	if b.ref.Kind == source.BrowseFM && (key.Code == tea.KeyEnter || m.match(keymap.PlaySelected, key)) {
		return m, m.startPersonalFMIn(b.ref.Source, isOverlay)
	}
	if len(b.result.Entries) == 0 {
		if isOverlay {
			return m, nil
		}
		return m.handleCommonPlaybackKey(key)
	}
	b.cursor = clampInt(b.cursor, 0, len(b.result.Entries)-1)
	item := b.result.Entries[b.cursor]
	if item.Track == nil {
		if key.Code == tea.KeyEnter || m.match(keymap.PlaySelected, key) {
			return m, m.enterBrowseIn(slot, item.Ref)
		}
		if isOverlay {
			return m, nil
		}
		return m.handleCommonPlaybackKey(key)
	}
	song := app.SongFromTrack(*item.Track)
	switch {
	case key.Code == tea.KeyEnter || m.match(keymap.PlaySelected, key):
		return m, m.activateBrowseEntryIn(slot, isOverlay)
	case m.match(keymap.Enqueue, key):
		cmd := m.enqueueSong(song)
		b.feedback = "已加入队列：" + song.DisplayTitle()
		return m, cmd
	case m.match(keymap.VideoParts, key) && m.canOpenVideoParts(song):
		return m, m.enterBrowseIn(slot, source.BrowseRef{
			Source: source.Bilibili,
			Kind:   source.BrowseVideoParts,
			ID:     song.ExternalID(),
		})
	case m.match(keymap.OpenSource, key):
		return m, m.openInSource(song)
	case m.match(keymap.EditAlias, key):
		m.openAliasEditor(song)
		return m, nil
	case m.match(keymap.PlayNext, key):
		cmd := m.insertNext(song)
		b.feedback = m.note.text
		return m, cmd
	case m.match(keymap.AddPlaylist, key):
		if isOverlay {
			m.closeBrowse()
		}
		return m, m.openAddSongPicker(song)
	case m.match(keymap.Comments, key):
		return m, m.openComments(song)
	case m.match(keymap.Related, key) && m.supportsContent(song, contentRelated):
		return m, m.openRelated(song)
	}
	if isOverlay {
		return m, nil
	}
	return m.handleCommonPlaybackKey(key)
}

func (m *Model) formatBrowseEntryLine(e source.BrowseEntry, tw int, selected bool) string {
	prefix := "› "
	srcID := e.Ref.Source
	if e.Track != nil {
		prefix = "♪ "
		srcID = e.Track.Source
	}
	if mark := m.sourceMark(srcID); mark != "" && mark != "?" {
		prefix += "[" + mark + "] "
	}
	if e.Track != nil && e.Track.PartCount > 1 {
		prefix += fmt.Sprintf("[%dP] ", e.Track.PartCount)
	}
	line := prefix + contentOneLine(e.Title)
	if e.Subtitle != "" {
		line += " · " + contentOneLine(e.Subtitle)
	} else if e.Track != nil && e.Track.Artist != "" {
		line += " · " + contentOneLine(e.Track.Artist)
	}
	line = truncate(line, tw)
	if selected {
		return st.selected.Render(padRight(line, tw))
	}
	return line
}

func (m *Model) browseStatusLine(b *browseState) string {
	status := fmt.Sprintf("第 %d 页 · %d 项", max(1, b.result.Page), len(b.result.Entries))
	if b.result.HasMore {
		status += " · ] 下一页"
	}
	if b.feedback != "" {
		status = b.feedback
	}
	if b.result.Notice != "" {
		status = b.result.Notice
	}
	if b.busy {
		status = "加载中…"
	}
	if b.err != "" {
		status = "加载失败：" + contentOneLine(b.err)
	}
	return status
}

func (m *Model) browseBodyHeight() int { return max(1, m.height-9) }
func (m *Model) browseLines() []string {
	b := m.browse
	if b == nil {
		return nil
	}
	w := m.contentWidth()
	inner, tw := w-2, max(1, w-3)
	h := m.browseBodyHeight()
	navHint := "↑/↓ 选择 · [ / ] 翻页 · backspace 返回"
	if b.isRoots {
		navHint = "↑/↓ 选择音源栏目 · enter / 双击进入 · esc 关闭"
	}
	out := []string{boxTop(truncate(contentOneLine(b.result.Title), max(1, w-4)), w), boxLine(truncate(contentOneLine(b.result.Description), tw), inner), boxLine(truncate(navHint, tw), inner)}
	cursor := clampInt(b.cursor, 0, max(0, len(b.result.Entries)-1))
	start := max(0, cursor-h+1)
	var rows []string
	for i := start; i < min(len(b.result.Entries), start+h); i++ {
		rows = append(rows, m.formatBrowseEntryLine(b.result.Entries[i], tw, i == cursor))
	}
	if len(rows) == 0 {
		empty := "暂无公开内容"
		if b.song != nil && b.authorsOnly {
			empty = "未找到可用的作者主页"
		}
		if b.busy {
			empty = "加载中…"
		} else if b.err != "" {
			empty = "加载失败，按 r 重试"
		}
		rows = []string{empty}
	}
	for len(rows) < h {
		rows = append(rows, "")
	}
	for _, line := range rows {
		out = append(out, boxLine(line, inner))
	}
	status := m.browseStatusLine(b)
	pageSongs, _ := browsePageTracks(b.result.Entries)
	var hintParts []string
	switch {
	case b.ref.Kind == source.BrowseFM:
		hintParts = append(hintParts, "enter/p 开启漫游")
	case b.isRoots:
		hintParts = append(hintParts, "enter 进入栏目")
		if cursor < len(b.result.Entries) && b.result.Entries[cursor].Track == nil && b.result.Entries[cursor].Ref.Kind == source.BrowseFM {
			hintParts = append(hintParts, "p 开启漫游")
		}
	default:
		hintParts = append(hintParts, "enter 打开/播放")
		if len(pageSongs) > 0 {
			hintParts = append(hintParts, "p 播放整页", m.firstKey(keymap.Enqueue)+" 队列", m.firstKey(keymap.PlayNext)+" 下一首", m.firstKey(keymap.AddPlaylist)+" 歌单")
		}
	}
	if _, _, ok := m.browseImportTarget(); ok {
		hintParts = append(hintParts, "S 加入曲库")
	}
	hint := strings.Join(hintParts, " · ")
	contentHint := m.firstKey(keymap.Profiles) + " 当前作者"
	if cursor < len(b.result.Entries) && b.result.Entries[cursor].Track != nil {
		track := b.result.Entries[cursor].Track
		song := app.SongFromTrack(*track)
		if m.canOpenVideoParts(song) {
			contentHint += " · " + m.firstKey(keymap.VideoParts) + " 分 P"
		}
		if m.supportsContent(song, contentComments) {
			contentHint += " · " + m.firstKey(keymap.Comments) + " 评论"
		}
		if m.supportsContent(song, contentRelated) {
			contentHint += " · " + m.firstKey(keymap.Related) + " 推荐"
		}
	}
	refreshLabel := " 重试/刷新"
	if b.ref.Kind == source.BrowseFM {
		refreshLabel = " 换一批"
	}
	contentHint += " · " + m.firstKey(keymap.Refresh) + refreshLabel + " · esc 关闭"
	out = append(out, boxLine(truncate(status, tw), inner), boxLine(truncate(hint, tw), inner), boxLine(truncate(contentHint, tw), inner), boxBottom(w))
	return out
}

func (m *Model) browsePaletteAction(action paletteAction) (tea.Cmd, bool) {
	raw := string(action)
	if strings.HasPrefix(raw, "browse-root:") {
		parts := strings.SplitN(strings.TrimPrefix(raw, "browse-root:"), ":", 3)
		if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
			ref := source.BrowseRef{Source: source.ID(parts[0]), Kind: source.BrowseKind(parts[1])}
			if len(parts) == 3 {
				ref.ID = parts[2]
			}
			return m.openBrowse(ref), true
		}
	}
	if strings.HasPrefix(raw, "browse-user:") {
		id := source.ID(strings.TrimPrefix(raw, "browse-user:"))
		s := m.sources.Get(id)
		if s != nil {
			return m.openBrowse(source.BrowseRef{Source: id, Kind: source.BrowseUser, ID: s.User().ID}), true
		}
	}
	return nil, false
}
