package tui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

// currentPage 返回当前页面在 activeNavPages() 中的下标；非导航视图（如混合编辑器/冲突页）返回 -1。
func (m *Model) currentPage() int {
	pages := m.activeNavPages()
	for i, p := range pages {
		if p.view != m.view {
			continue
		}
		if m.view != viewSearch {
			return i
		}
		if (p.mode == searchSource) == (m.searchMode == searchSource) {
			return i
		}
	}
	return -1
}

// openPage 打开导航表中的一项；所有切页统一经 switchView，保证 onLeave/onEnter 完整执行。
func (m *Model) openPage(idx int) (tea.Model, tea.Cmd) {
	pages := m.activeNavPages()
	if idx < 0 || idx >= len(pages) {
		return m, nil
	}
	m.menu = nil
	p := pages[idx]
	if p.view == viewSearch {
		if p.mode == searchSource {
			m.openSourceSearch()
		} else {
			m.openLocalSearch(searchLocalPlaylist)
		}
		return m, nil
	}
	return m, m.switchView(p.view)
}

// cyclePage 返回轮转 step 步后的页面下标；非导航视图按曲库处理。
func (m *Model) cyclePage(step int) int {
	pages := m.activeNavPages()
	n := len(pages)
	if n == 0 {
		return 0
	}
	idx := m.currentPage()
	if idx < 0 {
		idx = 0
	}
	return ((idx+step)%n + n) % n
}

// isShiftTab 判断是否为 Shift+Tab（终端发送 CSI Z，解码为 Tab + Shift）。
func isShiftTab(key tea.Key) bool {
	return key.Code == tea.KeyTab && key.Mod&tea.ModShift != 0
}

func (m *Model) nextView() view {
	pages := m.activeNavPages()
	if len(pages) == 0 {
		return viewLibrary
	}
	idx := m.currentPage()
	if idx < 0 {
		return viewLibrary
	}
	return pages[(idx+1)%len(pages)].view
}

func (m *Model) navHint(action keymap.Action) string {
	if action == "" {
		return ""
	}
	k := m.firstKey(action)
	if k == "—" {
		return ""
	}
	return k
}

// openPageMenu 在页头下方打开页面菜单，条目严格与 activeNavPages() / Tab 轮转一致。
func (m *Model) openPageMenu(x, y int) {
	pages := m.activeNavPages()
	items := make([]menuItem, 0, len(pages))
	current := m.currentPage()
	for i, p := range pages {
		items = append(items, menuItem{
			label:   p.name,
			hint:    m.navHint(p.keyAction),
			act:     actPage,
			index:   i,
			current: i == current,
		})
	}
	m.menu = newMenu(menuPage, "页面", items, x, y, m.width)
}
