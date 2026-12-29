package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

func (m *Model) newDiscoverRootsState() *browseState {
	return &browseState{
		isRoots: true,
		result: source.BrowsePage{
			Title:       "发现 / 电台与热门",
			Description: "聚合全部音源的推荐、榜单、电台与热门分区",
			Entries:     m.allBrowseRoots(),
			Page:        1,
		},
	}
}

// ensureDiscover 确保一级发现视图状态已初始化；若停留在根层则同步最新音源根入口，保留已深入层级与光标。
func (m *Model) ensureDiscover() {
	if m.discover == nil {
		m.discover = m.newDiscoverRootsState()
		return
	}
	if m.discover.isRoots {
		m.discover.result.Entries = m.allBrowseRoots()
		m.discover.cursor = clampInt(m.discover.cursor, 0, max(0, len(m.discover.result.Entries)-1))
	}
}

// openBrowseRoots 切入一级「发现 / 电台与热门」视图（兼容旧调用入口）。
func (m *Model) openBrowseRoots() tea.Cmd {
	m.closeBrowse()
	m.discover = m.newDiscoverRootsState()
	return m.switchView(viewDiscover)
}

func (m *Model) scrollDiscover(n int) {
	if m.discover != nil {
		m.discover.cursor = clampInt(m.discover.cursor+n, 0, max(0, len(m.discover.result.Entries)-1))
	}
}

func (m *Model) discoverSelectedSong() (store.Song, bool) {
	b := m.discover
	if b == nil || b.busy || b.err != "" || b.cursor < 0 || b.cursor >= len(b.result.Entries) {
		return store.Song{}, false
	}
	entry := b.result.Entries[b.cursor]
	if entry.Track == nil {
		return store.Song{}, false
	}
	return app.SongFromTrack(*entry.Track), true
}

func (m *Model) activateDiscoverEntry() tea.Cmd {
	return m.activateBrowseEntryIn(&m.discover, false)
}

func (m *Model) handleDiscoverKey(key tea.Key) (tea.Model, tea.Cmd) {
	m.ensureDiscover()
	return m.handleBrowseKeyIn(&m.discover, false, key)
}

func (m *Model) renderDiscover(h int) []string {
	m.ensureDiscover()
	b := m.discover
	out := make([]string, 0, h)
	title := contentOneLine(b.result.Title)
	if title == "" {
		title = "发现 / 电台与热门"
	}
	header := " " + title
	if b.busy {
		header += " · 加载中…"
	} else if b.err != "" {
		header += " · 加载失败：" + contentOneLine(b.err)
	} else if b.isRoots {
		if b.result.Description != "" {
			header += " · " + contentOneLine(b.result.Description)
		}
	} else {
		header += " · " + m.browseStatusLine(b)
	}
	out = append(out, st.muted.Render(truncate(header, m.width)))
	if b.busy {
		out = append(out, "", st.dim.Render(" 正在加载内容…"))
		return out
	}
	if b.err != "" {
		out = append(out, "",
			st.err.Render(" "+truncate("加载失败："+contentOneLine(b.err), max(1, m.width-2))),
			st.dim.Render(" 按 "+m.firstKey(keymap.Refresh)+" 重试，或 backspace 返回"))
		return out
	}
	if len(b.result.Entries) == 0 {
		if b.isRoots {
			out = append(out, "",
				st.dim.Render(" 当前没有支持发现与浏览的音源"),
				st.dim.Render(" 启用网易云或 B 站音源后按 "+m.firstKey(keymap.Refresh)+" 刷新"))
			return out
		}
		out = append(out, "", st.dim.Render(" 暂无公开内容"))
		return out
	}
	listH := max(1, h-1)
	b.cursor = clampInt(b.cursor, 0, len(b.result.Entries)-1)
	start, end := m.windowRangeKeep(scrollDiscover, len(b.result.Entries), b.cursor, listH)
	tw := max(1, m.width-2)
	for i := start; i < end; i++ {
		out = append(out, " "+m.formatBrowseEntryLine(b.result.Entries[i], tw, i == b.cursor))
	}
	return out
}

func (m *Model) discoverHintLine() string {
	b := m.discover
	if b == nil {
		return "enter 进入栏目 · " + m.firstKey(keymap.Refresh) + " 刷新 · " + m.firstKey(keymap.HelpPopup) + " 帮助"
	}
	var parts []string
	switch {
	case b.ref.Kind == source.BrowseFM:
		parts = append(parts, "enter/p 开启漫游", m.firstKey(keymap.LikeTrack)+" 红心", m.firstKey(keymap.FMTrash)+" 不喜欢")
	case b.isRoots:
		parts = append(parts, "enter 进入栏目")
		if b.cursor >= 0 && b.cursor < len(b.result.Entries) && b.result.Entries[b.cursor].Track == nil && b.result.Entries[b.cursor].Ref.Kind == source.BrowseFM {
			parts = append(parts, "p 开启漫游")
		}
	default:
		parts = append(parts, "enter 打开/播放")
		if pageSongs, _ := browsePageTracks(b.result.Entries); len(pageSongs) > 0 {
			parts = append(parts, "p 播整页", m.firstKey(keymap.Enqueue)+" 队列", m.firstKey(keymap.PlayNext)+" 下一首", m.firstKey(keymap.AddPlaylist)+" 歌单")
		}
		if b.cursor >= 0 && b.cursor < len(b.result.Entries) && b.result.Entries[b.cursor].Track != nil {
			song := app.SongFromTrack(*b.result.Entries[b.cursor].Track)
			if m.canOpenVideoParts(song) {
				parts = append(parts, m.firstKey(keymap.VideoParts)+" 分P")
			}
		}
		if len(b.history) > 0 {
			parts = append(parts, "backspace 返回")
		}
	}
	if _, _, ok := m.browseImportTargetOf(b); ok {
		parts = append(parts, "S 加入曲库")
	}
	parts = append(parts, m.firstKey(keymap.Refresh)+" 刷新", m.firstKey(keymap.HelpPopup)+" 帮助")
	return strings.Join(parts, " · ")
}
