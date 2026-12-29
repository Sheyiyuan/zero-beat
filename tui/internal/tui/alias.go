package tui

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/store"
)

type aliasEditState struct {
	song  store.Song
	input string
}

type aliasSavedMsg struct {
	songID      string
	customTitle string
	err         error
}

// openAliasEditor 打开「设置歌名别名」输入浮层，预填当前别名并保留原标题展示。
func (m *Model) openAliasEditor(song store.Song) tea.Cmd {
	song = store.NormalizeSong(song)
	if !m.isDaemonClient() && m.store != nil && song.ID != "" {
		if stored, err := m.store.Song(song.ID); err == nil {
			stored = store.NormalizeSong(stored)
			if stored.Title != "" {
				song.Title = stored.Title
			}
			song.CustomTitle = stored.CustomTitle
		} else if custom := m.store.CustomTitle(song.ID); custom != "" {
			song.CustomTitle = custom
		}
	}
	m.aliasEdit = &aliasEditState{
		song:  song,
		input: strings.TrimSpace(song.CustomTitle),
	}
	if m.isDaemonClient() && song.ID != "" {
		return m.daemonFetchAliasCmd(song.ID)
	}
	return nil
}

func (m *Model) daemonFetchAliasCmd(songID string) tea.Cmd {
	client := m.daemon
	if client == nil || strings.TrimSpace(songID) == "" {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		res, err := client.AliasGet(ctx, songID)
		return daemonAliasLoadedMsg{
			songID:        songID,
			originalTitle: res.OriginalTitle,
			customTitle:   res.CustomTitle,
			err:           err,
		}
	}
}

func (m *Model) handleAliasEditKey(key tea.Key) (tea.Model, tea.Cmd) {
	e := m.aliasEdit
	if e == nil {
		return m, nil
	}
	if isCtrl(key, 'c') {
		m.shutdown()
		return m, tea.Quit
	}
	switch key.Code {
	case tea.KeyEscape:
		m.aliasEdit = nil
		return m, nil
	case tea.KeyEnter:
		return m, m.commitAliasEdit()
	case tea.KeyBackspace:
		if r := []rune(e.input); len(r) > 0 {
			e.input = string(r[:len(r)-1])
		}
		return m, nil
	}
	if isCtrl(key, 'u') {
		e.input = ""
		return m, nil
	}
	if key.Text != "" && key.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) == 0 {
		e.input = appendInput(e.input, key.Text)
	}
	return m, nil
}

func (m *Model) commitAliasEdit() tea.Cmd {
	e := m.aliasEdit
	if e == nil {
		return nil
	}
	song := store.NormalizeSong(e.song)
	trimmed := strings.TrimSpace(e.input)
	m.aliasEdit = nil
	if song.ID == "" {
		m.setNotice("该曲目缺少标识，无法设置歌名别名", true)
		return nil
	}
	if m.isDaemonClient() {
		return m.daemonSetAliasCmd(song.ID, trimmed)
	}
	if m.store == nil {
		m.setNotice("没有可用的曲库存储", true)
		return nil
	}
	if err := m.service().SaveCustomTitle(song.ID, trimmed); err != nil {
		m.setError(err)
		return nil
	}
	return m.applySongAliasChange(song.ID, trimmed)
}

func (m *Model) applySongAliasChange(songID, customTitle string) tea.Cmd {
	customTitle = strings.TrimSpace(customTitle)
	var currentChanged bool
	if m.current != nil && m.current.ID == songID {
		cur := *m.current
		cur.CustomTitle = customTitle
		m.current = &cur
		currentChanged = true
	}
	for i := range m.songs {
		if m.songs[i].ID == songID {
			m.songs[i].CustomTitle = customTitle
		}
	}
	for i := range m.queue {
		if m.queue[i].ID == songID {
			m.queue[i].CustomTitle = customTitle
		}
	}
	for i := range m.shuffleBase {
		if m.shuffleBase[i].ID == songID {
			m.shuffleBase[i].CustomTitle = customTitle
		}
	}
	for i := range m.localResults {
		if m.localResults[i].ID == songID {
			m.localResults[i].CustomTitle = customTitle
		}
	}
	for i := range m.localSearchHits {
		if m.localSearchHits[i].Song.ID == songID {
			m.localSearchHits[i].Song.CustomTitle = customTitle
		}
	}
	for i := range m.downloadItems {
		if m.downloadItems[i].entry.Song.ID == songID {
			m.downloadItems[i].entry.Song.CustomTitle = customTitle
		}
	}
	m.syncHistoryAlias(songID, customTitle)
	if customTitle != "" {
		m.setNotice("已设置歌名别名："+customTitle, false)
	} else {
		m.setNotice("已清除歌名别名", false)
	}
	if currentChanged {
		return m.lyricsCmd(*m.current)
	}
	return nil
}

// refreshStoredAliases 从本机存储同步当前曲目与队列的最新别名，
// 以便外部客户端（如 MCP）通过 daemon 修改别名后立刻反映到界面。
func (m *Model) refreshStoredAliases() {
	if m.isDaemonClient() || m.store == nil {
		return
	}
	if m.current != nil && m.current.ID != "" {
		cur := *m.current
		cur.CustomTitle = m.store.CustomTitle(cur.ID)
		m.current = &cur
	}
	for i := range m.queue {
		if m.queue[i].ID != "" {
			m.queue[i].CustomTitle = m.store.CustomTitle(m.queue[i].ID)
		}
	}
	for i := range m.localResults {
		if m.localResults[i].ID != "" {
			m.localResults[i].CustomTitle = m.store.CustomTitle(m.localResults[i].ID)
		}
	}
	for i := range m.localSearchHits {
		if m.localSearchHits[i].Song.ID != "" {
			m.localSearchHits[i].Song.CustomTitle = m.store.CustomTitle(m.localSearchHits[i].Song.ID)
		}
	}
}

func (m *Model) aliasEditLines() []string {
	e := m.aliasEdit
	if e == nil {
		return nil
	}
	width := m.width - 6
	if width > 64 {
		width = 64
	}
	if width < 28 {
		width = max(18, m.width-2)
	}
	inner := width - 2
	textW := max(8, inner-1)

	out := []string{boxTop("设置歌名别名", width)}
	if orig := strings.TrimSpace(e.song.Title); orig != "" {
		out = append(out, boxLine(st.muted.Render(truncate("原标题："+orig, textW)), inner))
	}
	if cur := strings.TrimSpace(e.song.CustomTitle); cur != "" {
		out = append(out, boxLine(st.dim.Render(truncate("当前别名："+cur, textW)), inner))
	}
	input := "> " + e.input + "▏"
	out = append(out, boxLine(truncate(input, textW), inner))
	out = append(out, boxLine(st.dim.Render(truncate("enter 保存（留空清除别名） · ctrl+u 清空 · esc 取消", textW)), inner))
	out = append(out, boxBottom(width))
	return out
}
