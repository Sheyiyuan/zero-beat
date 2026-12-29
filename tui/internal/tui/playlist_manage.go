package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

type manageRowKind int

const (
	manageRowSingle manageRowKind = iota
	manageRowGroup
	manageRowPart
	manageRowLoading
)

type manageRow struct {
	kind     manageRowKind
	entryIdx int
	partIdx  int
	isLast   bool
	groupKey string
}

type manageCursorAnchor struct {
	valid    bool
	kind     manageRowKind
	songID   string
	groupKey string
	page     int
}

type playlistManageState struct {
	playlistID string
	view       app.PlaylistManageView
	busy       bool
	err        string
	cursor     int
	expanded   map[string]bool
	loading    map[string]bool
	rows       []manageRow
}

type playlistManageLoadedMsg struct {
	gen        int
	playlistID string
	view       app.PlaylistManageView
	err        error
}

type playlistManageMutatedMsg struct {
	gen        int
	playlistID string
	view       app.PlaylistManageView
	hasView    bool
	notice     string
	err        error
}

type playlistManagePartsMsg struct {
	gen        int
	playlistID string
	groupKey   string
	view       app.PlaylistManageView
	hasView    bool
	err        error
}

func (m *Model) inPlaylistManage() bool {
	return m.view == viewLibrary && m.manage != nil
}

func (m *Model) closePlaylistManage() {
	if m.manage == nil {
		return
	}
	m.manage = nil
	m.manageGen++
}

func (m *Model) enterPlaylistManage() tea.Cmd {
	if m.inHistoryPlaylist() {
		m.setNotice("「最近播放」不支持歌单管理树", true)
		return nil
	}
	p, ok := m.currentPlaylist()
	if !ok {
		m.setNotice("没有选中的歌单", true)
		return nil
	}
	if m.view != viewLibrary {
		_ = m.switchView(viewLibrary)
	}
	m.clearSelection()
	m.libraryFocus = focusSongs
	m.manageGen++
	m.manage = &playlistManageState{
		playlistID: p.ID,
		view:       app.PlaylistManageView{Playlist: p},
		busy:       true,
		expanded:   map[string]bool{},
		loading:    map[string]bool{},
	}
	return m.loadPlaylistManageCmd(p.ID, m.manageGen)
}

func (m *Model) enterPlaylistManageAt(idx int) tea.Cmd {
	if idx < 0 || idx >= len(m.playlists) {
		return nil
	}
	var songsCmd tea.Cmd
	if idx != m.playlistIdx {
		m.clearSelection()
		m.playlistIdx = idx
		m.songIdx = 0
		m.songs = nil
		m.songsBusy = true
		songsCmd = m.loadSongsCmd(false)
	}
	manageCmd := m.enterPlaylistManage()
	return tea.Batch(songsCmd, manageCmd)
}

func (m *Model) exitPlaylistManage() tea.Cmd {
	if m.manage == nil {
		return nil
	}
	m.closePlaylistManage()
	if _, ok := m.currentPlaylist(); ok {
		return m.loadSongsCmd(false)
	}
	return nil
}

func (m *Model) togglePlaylistManage() tea.Cmd {
	if m.inPlaylistManage() {
		return m.exitPlaylistManage()
	}
	return m.enterPlaylistManage()
}

func (m *Model) reloadPlaylistManageCmd() tea.Cmd {
	if m.manage == nil || m.manage.playlistID == "" {
		return nil
	}
	m.manageGen++
	return m.loadPlaylistManageCmd(m.manage.playlistID, m.manageGen)
}

func manageGroupKey(song store.Song) string {
	song = store.NormalizeSong(song)
	if song.Source != "" && song.ExternalID() != "" {
		return song.Source + ":" + song.ExternalID()
	}
	return song.ID
}

func (s *playlistManageState) rebuildRows() {
	if s == nil {
		return
	}
	if s.expanded == nil {
		s.expanded = map[string]bool{}
	}
	if s.loading == nil {
		s.loading = map[string]bool{}
	}
	rows := make([]manageRow, 0, len(s.view.Entries))
	for i, entry := range s.view.Entries {
		if !entry.IsMultiPart {
			rows = append(rows, manageRow{
				kind:     manageRowSingle,
				entryIdx: i,
				partIdx:  -1,
			})
			continue
		}
		gk := manageGroupKey(entry.Song)
		rows = append(rows, manageRow{
			kind:     manageRowGroup,
			entryIdx: i,
			partIdx:  -1,
			groupKey: gk,
		})
		if !s.expanded[gk] {
			continue
		}
		if s.loading[gk] {
			rows = append(rows, manageRow{
				kind:     manageRowLoading,
				entryIdx: i,
				partIdx:  -1,
				isLast:   true,
				groupKey: gk,
			})
			continue
		}
		for j := range entry.Parts {
			rows = append(rows, manageRow{
				kind:     manageRowPart,
				entryIdx: i,
				partIdx:  j,
				isLast:   j == len(entry.Parts)-1,
				groupKey: gk,
			})
		}
	}
	s.rows = rows
	if len(s.rows) == 0 {
		s.cursor = 0
		return
	}
	s.cursor = clampInt(s.cursor, 0, len(s.rows)-1)
}

func (s *playlistManageState) currentRow() (manageRow, bool) {
	if s == nil || len(s.rows) == 0 || s.cursor < 0 || s.cursor >= len(s.rows) {
		return manageRow{}, false
	}
	return s.rows[s.cursor], true
}

func (s *playlistManageState) captureAnchor() manageCursorAnchor {
	row, ok := s.currentRow()
	if !ok || row.entryIdx < 0 || row.entryIdx >= len(s.view.Entries) {
		return manageCursorAnchor{}
	}
	entry := s.view.Entries[row.entryIdx]
	switch row.kind {
	case manageRowSingle:
		return manageCursorAnchor{valid: true, kind: manageRowSingle, songID: entry.Song.ID}
	case manageRowGroup, manageRowLoading:
		return manageCursorAnchor{valid: true, kind: manageRowGroup, groupKey: row.groupKey}
	case manageRowPart:
		page := 0
		songID := ""
		if row.partIdx >= 0 && row.partIdx < len(entry.Parts) {
			page = entry.Parts[row.partIdx].Page
			songID = entry.Parts[row.partIdx].Song.ID
		}
		return manageCursorAnchor{valid: true, kind: manageRowPart, songID: songID, groupKey: row.groupKey, page: page}
	}
	return manageCursorAnchor{}
}

func (s *playlistManageState) restoreAnchor(a manageCursorAnchor) {
	if !a.valid || len(s.rows) == 0 {
		return
	}
	for i, row := range s.rows {
		if row.entryIdx < 0 || row.entryIdx >= len(s.view.Entries) {
			continue
		}
		entry := s.view.Entries[row.entryIdx]
		switch a.kind {
		case manageRowSingle:
			if row.kind == manageRowSingle && entry.Song.ID == a.songID {
				s.cursor = i
				return
			}
		case manageRowGroup:
			if row.kind == manageRowGroup && row.groupKey == a.groupKey {
				s.cursor = i
				return
			}
		case manageRowPart:
			if row.kind == manageRowPart && row.groupKey == a.groupKey && row.partIdx >= 0 && row.partIdx < len(entry.Parts) {
				part := entry.Parts[row.partIdx]
				if (a.songID != "" && part.Song.ID == a.songID) || (a.page > 0 && part.Page == a.page) {
					s.cursor = i
					return
				}
			}
		}
	}
	if a.groupKey != "" {
		for i, row := range s.rows {
			if row.kind == manageRowGroup && row.groupKey == a.groupKey {
				s.cursor = i
				return
			}
		}
	}
}

func (m *Model) applyManageView(view app.PlaylistManageView) {
	if m.manage == nil {
		return
	}
	anchor := m.manage.captureAnchor()
	m.manage.view = view
	m.manage.busy = false
	m.manage.err = ""
	m.manage.rebuildRows()
	m.manage.restoreAnchor(anchor)
	m.syncPlaylistCount(view.Playlist.ID, view.TotalVisible)
}

func (m *Model) handlePlaylistManageMsg(msg tea.Msg) (tea.Cmd, bool) {
	switch v := msg.(type) {
	case playlistManageLoadedMsg:
		if m.manage == nil || v.playlistID != m.manage.playlistID || (v.gen != 0 && v.gen != m.manageGen) {
			return nil, true
		}
		m.manage.busy = false
		if v.err != nil {
			m.manage.err = v.err.Error()
			m.setError(v.err)
			return nil, true
		}
		m.applyManageView(v.view)
		return nil, true

	case playlistManagePartsMsg:
		if m.manage == nil || v.playlistID != m.manage.playlistID || (v.gen != 0 && v.gen != m.manageGen) {
			return nil, true
		}
		delete(m.manage.loading, v.groupKey)
		if v.err != nil {
			m.setError(v.err)
			m.manage.rebuildRows()
			return nil, true
		}
		m.manage.expanded[v.groupKey] = true
		if v.hasView {
			m.applyManageView(v.view)
		} else {
			m.manage.rebuildRows()
		}
		return nil, true

	case playlistManageMutatedMsg:
		if v.err != nil {
			m.setError(v.err)
			return nil, true
		}
		if v.notice != "" {
			m.setNotice(v.notice, false)
		}
		if m.manage != nil && v.playlistID == m.manage.playlistID && v.hasView {
			m.applyManageView(v.view)
		}
		if v.playlistID == m.currentPlaylistID() {
			return m.loadSongsCmd(false), true
		}
		return nil, true
	}
	return nil, false
}

func (m *Model) loadPlaylistManageCmd(playlistID string, gen int) tea.Cmd {
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
			defer cancel()
			view, err := client.PlaylistManage(ctx, playlistID)
			return playlistManageLoadedMsg{gen: gen, playlistID: playlistID, view: view, err: err}
		}
	}
	svc := m.service()
	return func() tea.Msg {
		view, err := svc.PlaylistManage(playlistID)
		return playlistManageLoadedMsg{gen: gen, playlistID: playlistID, view: view, err: err}
	}
}

func (m *Model) loadManageVideoPartsCmd(playlistID, src, externalID, groupKey string, gen int) tea.Cmd {
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			if err := client.EnsureVideoParts(ctx, src, externalID, false); err != nil {
				return playlistManagePartsMsg{gen: gen, playlistID: playlistID, groupKey: groupKey, err: err}
			}
			view, err := client.PlaylistManage(ctx, playlistID)
			return playlistManagePartsMsg{gen: gen, playlistID: playlistID, groupKey: groupKey, view: view, hasView: err == nil, err: err}
		}
	}
	svc := m.service()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if _, err := svc.EnsureVideoParts(ctx, source.ID(src), externalID, false, true); err != nil {
			return playlistManagePartsMsg{gen: gen, playlistID: playlistID, groupKey: groupKey, err: err}
		}
		view, err := svc.PlaylistManage(playlistID)
		return playlistManagePartsMsg{gen: gen, playlistID: playlistID, groupKey: groupKey, view: view, hasView: err == nil, err: err}
	}
}

func (m *Model) setPlaylistSongHiddenCmd(playlistID string, song store.Song, hidden, reloadManage bool) tea.Cmd {
	song = store.NormalizeSong(song)
	notice := "已解锁显示：" + song.DisplayTitle()
	if hidden {
		notice = "已本地隐藏（不回源）：" + song.DisplayTitle()
	}
	gen := m.manageGen
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
			defer cancel()
			if err := client.SetPlaylistSongHidden(ctx, playlistID, song, hidden); err != nil {
				return playlistManageMutatedMsg{gen: gen, playlistID: playlistID, err: err}
			}
			var view app.PlaylistManageView
			hasView := false
			if reloadManage {
				if loaded, err := client.PlaylistManage(ctx, playlistID); err == nil {
					view = loaded
					hasView = true
				}
			}
			return playlistManageMutatedMsg{gen: gen, playlistID: playlistID, view: view, hasView: hasView, notice: notice}
		}
	}
	svc := m.service()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := svc.SetPlaylistSongHidden(ctx, playlistID, song, hidden); err != nil {
			return playlistManageMutatedMsg{gen: gen, playlistID: playlistID, err: err}
		}
		var view app.PlaylistManageView
		hasView := false
		if reloadManage {
			if loaded, err := svc.PlaylistManage(playlistID); err == nil {
				view = loaded
				hasView = true
			}
		}
		return playlistManageMutatedMsg{gen: gen, playlistID: playlistID, view: view, hasView: hasView, notice: notice}
	}
}

func (m *Model) setManagePartsModeCmd(playlistID, src, externalID, mode string) tea.Cmd {
	notice := "已全部解锁分 P（不回源）"
	switch mode {
	case "first_only":
		notice = "已仅保留 P1（其余分 P 本地隐藏）"
	case "none":
		notice = "已全部隐藏分 P（不回源）"
	}
	gen := m.manageGen
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			if err := client.SetVideoPartsMode(ctx, playlistID, src, externalID, mode); err != nil {
				return playlistManageMutatedMsg{gen: gen, playlistID: playlistID, err: err}
			}
			view, err := client.PlaylistManage(ctx, playlistID)
			return playlistManageMutatedMsg{gen: gen, playlistID: playlistID, view: view, hasView: err == nil, notice: notice, err: err}
		}
	}
	svc := m.service()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if err := svc.SetVideoPartsMode(ctx, playlistID, src, externalID, mode); err != nil {
			return playlistManageMutatedMsg{gen: gen, playlistID: playlistID, err: err}
		}
		view, err := svc.PlaylistManage(playlistID)
		return playlistManageMutatedMsg{gen: gen, playlistID: playlistID, view: view, hasView: err == nil, notice: notice, err: err}
	}
}

func (m *Model) hideLibrarySong(song store.Song) tea.Cmd {
	p, ok := m.currentPlaylist()
	if !ok {
		m.setNotice("没有选中的歌单", true)
		return nil
	}
	return m.setPlaylistSongHiddenCmd(p.ID, song, true, m.inPlaylistManage())
}

func (m *Model) manageOnGroupRow() bool {
	if !m.inPlaylistManage() || m.libraryFocus != focusSongs {
		return false
	}
	row, ok := m.manage.currentRow()
	return ok && row.kind == manageRowGroup
}

func (m *Model) manageSelectedSong() (store.Song, bool) {
	if !m.inPlaylistManage() || m.libraryFocus != focusSongs {
		return store.Song{}, false
	}
	row, ok := m.manage.currentRow()
	if !ok || row.entryIdx < 0 || row.entryIdx >= len(m.manage.view.Entries) {
		return store.Song{}, false
	}
	entry := m.manage.view.Entries[row.entryIdx]
	switch row.kind {
	case manageRowSingle, manageRowGroup, manageRowLoading:
		return entry.Song, entry.Song.ID != "" || entry.Song.ExternalID() != ""
	case manageRowPart:
		if row.partIdx >= 0 && row.partIdx < len(entry.Parts) {
			return entry.Parts[row.partIdx].Song, true
		}
	}
	return store.Song{}, false
}

func (m *Model) toggleManageGroupExpand() tea.Cmd {
	s := m.manage
	row, ok := s.currentRow()
	if !ok || row.entryIdx < 0 || row.entryIdx >= len(s.view.Entries) {
		return nil
	}
	entry := s.view.Entries[row.entryIdx]
	if row.kind != manageRowGroup {
		return m.collapseManageGroupToParent()
	}
	gk := row.groupKey
	if s.expanded[gk] {
		delete(s.expanded, gk)
		delete(s.loading, gk)
		s.rebuildRows()
		return nil
	}
	s.expanded[gk] = true
	if !entry.PartsLoaded {
		if !s.loading[gk] {
			s.loading[gk] = true
			s.rebuildRows()
			return m.loadManageVideoPartsCmd(s.playlistID, entry.Song.Source, entry.Song.ExternalID(), gk, m.manageGen)
		}
	}
	s.rebuildRows()
	return nil
}

func (m *Model) collapseManageGroupToParent() tea.Cmd {
	s := m.manage
	row, ok := s.currentRow()
	if !ok {
		m.libraryFocus = focusPlaylists
		return nil
	}
	switch row.kind {
	case manageRowPart, manageRowLoading:
		gk := row.groupKey
		delete(s.expanded, gk)
		delete(s.loading, gk)
		s.rebuildRows()
		for i, r := range s.rows {
			if r.kind == manageRowGroup && r.groupKey == gk {
				s.cursor = i
				break
			}
		}
		return nil
	case manageRowGroup:
		if s.expanded[row.groupKey] {
			delete(s.expanded, row.groupKey)
			delete(s.loading, row.groupKey)
			s.rebuildRows()
			return nil
		}
		m.libraryFocus = focusPlaylists
		return nil
	default:
		m.libraryFocus = focusPlaylists
		return nil
	}
}

func (m *Model) toggleManageCurrentHidden() tea.Cmd {
	s := m.manage
	row, ok := s.currentRow()
	if !ok || row.entryIdx < 0 || row.entryIdx >= len(s.view.Entries) {
		return nil
	}
	entry := s.view.Entries[row.entryIdx]
	switch row.kind {
	case manageRowSingle:
		return m.setPlaylistSongHiddenCmd(s.playlistID, entry.Song, !entry.Hidden, true)
	case manageRowPart:
		if row.partIdx < 0 || row.partIdx >= len(entry.Parts) {
			return nil
		}
		part := entry.Parts[row.partIdx]
		return m.setPlaylistSongHiddenCmd(s.playlistID, part.Song, !part.Hidden, true)
	case manageRowGroup:
		return m.toggleManageGroupExpand()
	}
	return nil
}

func (m *Model) applyManageGroupMode(mode string) tea.Cmd {
	s := m.manage
	row, ok := s.currentRow()
	if !ok || row.entryIdx < 0 || row.entryIdx >= len(s.view.Entries) {
		return nil
	}
	entry := s.view.Entries[row.entryIdx]
	if !entry.IsMultiPart {
		return nil
	}
	song := store.NormalizeSong(entry.Song)
	return m.setManagePartsModeCmd(s.playlistID, song.Source, song.ExternalID(), mode)
}

func (m *Model) activateManageRow() tea.Cmd {
	s := m.manage
	row, ok := s.currentRow()
	if !ok || row.entryIdx < 0 || row.entryIdx >= len(s.view.Entries) {
		return nil
	}
	entry := s.view.Entries[row.entryIdx]
	switch row.kind {
	case manageRowGroup:
		return m.toggleManageGroupExpand()
	case manageRowSingle:
		return m.playManageSong(entry.Song)
	case manageRowPart:
		if row.partIdx >= 0 && row.partIdx < len(entry.Parts) {
			return m.playManageSong(entry.Parts[row.partIdx].Song)
		}
	}
	return nil
}

func (m *Model) playManageSong(song store.Song) tea.Cmd {
	song = store.NormalizeSong(song)
	if song.ID == "" && song.ExternalID() == "" {
		return nil
	}
	if m.isDaemonClient() {
		return m.daemonPlaySong(song, 0)
	}
	song = m.ensureStored(song)
	m.withQueueChange("enqueue", func(c *player.Controller) {
		c.SetIndex(c.Enqueue(song))
	})
	m.queueCursor = m.queueIdx
	return m.playSong(song)
}

func (m *Model) handlePlaylistManageKey(key tea.Key) (tea.Model, tea.Cmd) {
	s := m.manage
	if s == nil {
		return m, nil
	}
	switch {
	case key.Code == tea.KeyEscape || m.match(keymap.ManagePlaylist, key):
		return m, m.exitPlaylistManage()
	case m.match(keymap.Up, key):
		if s.cursor > 0 {
			s.cursor--
		}
		return m, nil
	case m.match(keymap.Down, key):
		if s.cursor < len(s.rows)-1 {
			s.cursor++
		}
		return m, nil
	case m.match(keymap.Right, key):
		if row, ok := s.currentRow(); ok && row.kind == manageRowGroup {
			return m, m.toggleManageGroupExpand()
		}
		return m, nil
	case m.match(keymap.Left, key):
		return m, m.collapseManageGroupToParent()
	case key.Code == tea.KeyEnter || m.match(keymap.PlaySelected, key):
		return m, m.activateManageRow()
	case key.Code == tea.KeySpace || key.Text == " ":
		return m, m.toggleManageCurrentHidden()
	case isKey(key, "a"):
		if m.manageOnGroupRow() {
			return m, m.applyManageGroupMode("all")
		}
		return m, nil
	case isKey(key, "1"):
		if m.manageOnGroupRow() {
			return m, m.applyManageGroupMode("first_only")
		}
		return m, nil
	case isKey(key, "x"):
		if m.manageOnGroupRow() {
			return m, m.applyManageGroupMode("none")
		}
		return m, nil
	case m.match(keymap.Refresh, key):
		s.busy = true
		return m, m.reloadPlaylistManageCmd()
	}
	return m.handleCommonPlaybackKey(key)
}
