package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/store"
)

// overlaySpec 声明一个浮层的激活判定、输入态判定、渲染与全部交互路由。
// overlaySpecs 按从顶到底的唯一顺序排列：
//   - View() 逆序绘制（底层先画，顶层覆盖）；
//   - Key / MouseClick / MouseWheel / Paste / textInputFocused 正序拦截。
type overlaySpec struct {
	name        string
	active      func(*Model) bool
	textInput   func(*Model) bool
	render      func(*Model, []string) []string
	handleKey   func(*Model, tea.Key) (tea.Model, tea.Cmd)
	handleClick func(*Model, tea.Mouse) (tea.Model, tea.Cmd)
	handleWheel func(*Model, tea.Mouse, int) (tea.Model, tea.Cmd)
	handlePaste func(*Model, string, string) tea.Cmd
}

var overlaySpecs = []overlaySpec{
	{
		name:      "daemonDisconnected",
		active:    func(m *Model) bool { return m.daemonDisconnected },
		textInput: func(*Model) bool { return false },
		render: func(m *Model, frame []string) []string {
			return overlayBox(frame, m.daemonDisconnectLines(), m.width, m.height)
		},
		handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
			return m.handleDaemonDisconnectKey(key)
		},
		handleClick: func(m *Model, mouse tea.Mouse) (tea.Model, tea.Cmd) {
			return m.handleDaemonDisconnectClick(mouse)
		},
		handleWheel: func(m *Model, _ tea.Mouse, dir int) (tea.Model, tea.Cmd) {
			if !m.daemonReconnecting {
				if dir > 0 {
					m.daemonDisconnectCursor = (m.daemonDisconnectCursor + 1) % 2
				} else {
					m.daemonDisconnectCursor = (m.daemonDisconnectCursor + 1) % 2
				}
			}
			return m, nil
		},
	},
	{
		name:      "menu",
		active:    func(m *Model) bool { return m.menu != nil },
		textInput: func(*Model) bool { return false },
		render: func(m *Model, frame []string) []string {
			return m.overlayMenu(frame)
		},
		handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
			return m.handleMenuKey(key)
		},
		handleClick: func(m *Model, mouse tea.Mouse) (tea.Model, tea.Cmd) {
			return m.handleMenuClick(mouse)
		},
		handleWheel: func(m *Model, _ tea.Mouse, dir int) (tea.Model, tea.Cmd) {
			if m.menu != nil && len(m.menu.items) > 0 {
				m.menu.idx = clampInt(m.menu.idx+dir, 0, len(m.menu.items)-1)
			}
			return m, nil
		},
	},
	{
		name:      "content",
		active:    func(m *Model) bool { return m.content != nil },
		textInput: func(*Model) bool { return false },
		render: func(m *Model, frame []string) []string {
			return overlayBox(frame, m.contentLines(), m.width, m.height)
		},
		handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
			return m.handleContentKey(key)
		},
		handleClick: func(m *Model, mouse tea.Mouse) (tea.Model, tea.Cmd) {
			return m.handleContentOverlayClick(mouse)
		},
		handleWheel: func(m *Model, _ tea.Mouse, dir int) (tea.Model, tea.Cmd) {
			m.scrollContent(dir * 3)
			return m, nil
		},
	},
	{
		name:      "browse",
		active:    func(m *Model) bool { return m.browse != nil },
		textInput: func(*Model) bool { return false },
		render: func(m *Model, frame []string) []string {
			return overlayBox(frame, m.browseLines(), m.width, m.height)
		},
		handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
			return m.handleBrowseKey(key)
		},
		handleClick: func(m *Model, mouse tea.Mouse) (tea.Model, tea.Cmd) {
			return m.handleBrowseOverlayClick(mouse)
		},
		handleWheel: func(m *Model, _ tea.Mouse, dir int) (tea.Model, tea.Cmd) {
			m.scrollBrowse(dir * 3)
			return m, nil
		},
	},
	{
		name:      "tagsFilter",
		active:    func(m *Model) bool { return m.tagsFilter != nil },
		textInput: func(*Model) bool { return false },
		render: func(m *Model, frame []string) []string {
			return overlayBox(frame, m.tagsFilterLines(), m.width, m.height)
		},
		handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
			return m.handleTagsFilterKey(key)
		},
		handleClick: func(m *Model, mouse tea.Mouse) (tea.Model, tea.Cmd) {
			return m.handleTagsFilterClick(mouse)
		},
		handleWheel: func(m *Model, _ tea.Mouse, dir int) (tea.Model, tea.Cmd) {
			m.scrollTagsFilter(dir)
			return m, nil
		},
	},
	{
		name:      "trackTags",
		active:    func(m *Model) bool { return m.trackTags != nil },
		textInput: func(*Model) bool { return false },
		render: func(m *Model, frame []string) []string {
			return overlayBox(frame, m.trackTagsLines(), m.width, m.height)
		},
		handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
			return m.handleTrackTagsKey(key)
		},
		handleClick: func(m *Model, mouse tea.Mouse) (tea.Model, tea.Cmd) {
			return m.handleTrackTagsClick(mouse)
		},
		handleWheel: func(m *Model, _ tea.Mouse, dir int) (tea.Model, tea.Cmd) {
			m.scrollTrackTags(dir)
			return m, nil
		},
	},
	{
		name:      "aliasEdit",
		active:    func(m *Model) bool { return m.aliasEdit != nil },
		textInput: func(*Model) bool { return true },
		render: func(m *Model, frame []string) []string {
			return overlayBox(frame, m.aliasEditLines(), m.width, m.height)
		},
		handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
			return m.handleAliasEditKey(key)
		},
		handleClick: func(m *Model, mouse tea.Mouse) (tea.Model, tea.Cmd) {
			return m.handleBoxOverlayClick(mouse, m.aliasEditLines(), func() tea.Cmd {
				m.aliasEdit = nil
				return nil
			})
		},
		handlePaste: func(m *Model, _, text string) tea.Cmd {
			m.aliasEdit.input = appendInput(m.aliasEdit.input, text)
			return nil
		},
	},
	{
		name:      "clip",
		active:    func(m *Model) bool { return m.clip != nil },
		textInput: func(*Model) bool { return false },
		render: func(m *Model, frame []string) []string {
			return overlayBox(frame, m.clipLines(), m.width, m.height)
		},
		handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
			return m.handleClipKey(key)
		},
		handleClick: func(m *Model, mouse tea.Mouse) (tea.Model, tea.Cmd) {
			return m.handleBoxOverlayClick(mouse, m.clipLines(), m.cancelClipEditor)
		},
	},
	{
		name:   "lyricBind",
		active: func(m *Model) bool { return m.lyricBind != nil },
		textInput: func(m *Model) bool {
			if m.lyricBind == nil {
				return false
			}
			return m.lyricBind.stage == bindStageInput || (m.lyricBind.stage == bindStageSearch && m.lyricBind.editing)
		},
		render: func(m *Model, frame []string) []string {
			return overlayBox(frame, m.lyricBindLines(), m.width, m.height)
		},
		handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
			return m.handleLyricBindKey(key)
		},
		handleClick: func(m *Model, mouse tea.Mouse) (tea.Model, tea.Cmd) {
			return m.handleLyricBindClick(mouse)
		},
		handleWheel: func(m *Model, _ tea.Mouse, dir int) (tea.Model, tea.Cmd) {
			m.scrollLyricBind(dir)
			return m, nil
		},
		handlePaste: func(m *Model, _, text string) tea.Cmd {
			m.pasteLyricBind(text)
			return nil
		},
	},
	{
		name:      "picker",
		active:    func(m *Model) bool { return m.picker != nil },
		textInput: func(*Model) bool { return true },
		render: func(m *Model, frame []string) []string {
			return overlayBox(frame, m.targetPickerLines(), m.width, m.height)
		},
		handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
			return m.handlePickerKey(key)
		},
		handleClick: func(m *Model, mouse tea.Mouse) (tea.Model, tea.Cmd) {
			return m.handlePickerClick(mouse)
		},
		handleWheel: func(m *Model, _ tea.Mouse, dir int) (tea.Model, tea.Cmd) {
			items := m.filteredTargets()
			if len(items) > 0 && m.picker != nil {
				m.picker.idx = clampInt(m.picker.idx+dir, 0, len(items)-1)
			}
			return m, nil
		},
		handlePaste: func(m *Model, _, text string) tea.Cmd {
			m.picker.filter = appendInput(m.picker.filter, text)
			m.picker.idx = 0
			return nil
		},
	},
	{
		name:      "helpPopup",
		active:    func(m *Model) bool { return m.helpPopup },
		textInput: func(*Model) bool { return false },
		render: func(m *Model, frame []string) []string {
			return overlayBox(frame, m.helpPopupLines(), m.width, m.height)
		},
		handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
			return m.handleHelpPopupKey(key)
		},
		handleClick: func(m *Model, mouse tea.Mouse) (tea.Model, tea.Cmd) {
			return m.handleBoxOverlayClick(mouse, m.helpPopupLines(), func() tea.Cmd {
				m.helpPopup = false
				return nil
			})
		},
		handleWheel: func(m *Model, _ tea.Mouse, dir int) (tea.Model, tea.Cmd) {
			m.scrollHelp(dir * 3)
			return m, nil
		},
	},
	{
		name:      "aboutPopup",
		active:    func(m *Model) bool { return m.aboutPopup },
		textInput: func(*Model) bool { return false },
		render: func(m *Model, frame []string) []string {
			return overlayBox(frame, m.aboutLines(), m.width, m.height)
		},
		handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
			return m.handleAboutKey(key)
		},
		handleClick: func(m *Model, mouse tea.Mouse) (tea.Model, tea.Cmd) {
			return m.handleBoxOverlayClick(mouse, m.aboutLines(), func() tea.Cmd {
				m.aboutPopup = false
				return nil
			})
		},
	},
	{
		name:      "palette",
		active:    func(m *Model) bool { return m.palette != nil },
		textInput: func(*Model) bool { return true },
		render: func(m *Model, frame []string) []string {
			return m.overlayPalette(frame)
		},
		handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
			return m.handlePaletteKey(key)
		},
		handleClick: func(m *Model, mouse tea.Mouse) (tea.Model, tea.Cmd) {
			return m.handlePaletteClick(mouse)
		},
		handleWheel: func(m *Model, _ tea.Mouse, dir int) (tea.Model, tea.Cmd) {
			m.scrollPalette(dir)
			return m, nil
		},
		handlePaste: func(m *Model, _, text string) tea.Cmd {
			m.palette.input = appendInput(m.palette.input, text)
			m.palette.idx = 0
			return nil
		},
	},
	{
		name:      "prompt",
		active:    func(m *Model) bool { return m.prompt != promptNone },
		textInput: func(*Model) bool { return true },
		handleKey: func(m *Model, key tea.Key) (tea.Model, tea.Cmd) {
			return m.handlePromptKey(key)
		},
		handleClick: func(m *Model, _ tea.Mouse) (tea.Model, tea.Cmd) {
			return m, nil
		},
		handlePaste: func(m *Model, _, text string) tea.Cmd {
			m.promptInput = appendInput(m.promptInput, text)
			return nil
		},
	},
}

func (m *Model) activeOverlay() *overlaySpec {
	for i := range overlaySpecs {
		if overlaySpecs[i].active(m) {
			return &overlaySpecs[i]
		}
	}
	return nil
}

// renderOverlays 逆序绘制所有激活浮层，保证列表顶部浮层始终在最前景。
func (m *Model) renderOverlays(frame []string) []string {
	for i := len(overlaySpecs) - 1; i >= 0; i-- {
		spec := &overlaySpecs[i]
		if spec.active(m) && spec.render != nil {
			frame = spec.render(m, frame)
		}
	}
	return frame
}

func (m *Model) handleOverlayKey(key tea.Key) (tea.Model, tea.Cmd, bool) {
	spec := m.activeOverlay()
	if spec == nil {
		return m, nil, false
	}
	if spec.handleKey != nil {
		nm, cmd := spec.handleKey(m, key)
		return nm, cmd, true
	}
	return m, nil, true
}

func (m *Model) handleOverlayClick(mouse tea.Mouse) (tea.Model, tea.Cmd, bool) {
	spec := m.activeOverlay()
	if spec == nil {
		return m, nil, false
	}
	if mouse.Button != tea.MouseLeft && mouse.Button != tea.MouseRight {
		return m, nil, true
	}
	if spec.handleClick != nil {
		nm, cmd := spec.handleClick(m, mouse)
		return nm, cmd, true
	}
	return m, nil, true
}

func (m *Model) handleOverlayWheel(mouse tea.Mouse, dir int) (tea.Model, tea.Cmd, bool) {
	spec := m.activeOverlay()
	if spec == nil {
		return m, nil, false
	}
	if spec.handleWheel != nil {
		nm, cmd := spec.handleWheel(m, mouse, dir)
		return nm, cmd, true
	}
	return m, nil, true
}

func (m *Model) handleOverlayPaste(raw, text string) (tea.Cmd, bool) {
	spec := m.activeOverlay()
	if spec == nil {
		return nil, false
	}
	if spec.handlePaste != nil {
		return spec.handlePaste(m, raw, text), true
	}
	return nil, true
}

func (m *Model) handleBoxOverlayClick(mouse tea.Mouse, lines []string, cancel func() tea.Cmd) (tea.Model, tea.Cmd) {
	left, top, w, h, ok := overlayBoxBounds(lines, m.width, m.height)
	if !ok {
		return m, nil
	}
	if mouse.X >= left && mouse.X < left+w && mouse.Y >= top && mouse.Y < top+h {
		return m, nil
	}
	if cancel != nil {
		return m, cancel()
	}
	return m, nil
}

func (m *Model) handleDaemonDisconnectClick(mouse tea.Mouse) (tea.Model, tea.Cmd) {
	if mouse.Button != tea.MouseLeft || m.daemonReconnecting {
		return m, nil
	}
	lines, optStart := m.daemonDisconnectLayout()
	left, top, w, _, ok := overlayBoxBounds(lines, m.width, m.height)
	if !ok {
		return m, nil
	}
	if mouse.X > left && mouse.X < left+w-1 {
		row := mouse.Y - top
		if row == optStart {
			m.daemonDisconnectCursor = 0
			return m.startDaemonReconnect()
		}
		if row == optStart+1 {
			m.daemonDisconnectCursor = 1
			m.shutdown()
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *Model) handleContentOverlayClick(mouse tea.Mouse) (tea.Model, tea.Cmd) {
	lines := m.contentLines()
	left, top, w, h, ok := overlayBoxBounds(lines, m.width, m.height)
	if !ok {
		return m, nil
	}
	if mouse.X < left || mouse.X >= left+w || mouse.Y < top || mouse.Y >= top+h {
		m.closeContent()
		return m, nil
	}
	if m.content != nil && m.content.kind == contentRelated && mouse.Button == tea.MouseLeft &&
		mouse.X > left && mouse.X < left+w-1 && mouse.Y >= top+2 && mouse.Y < top+2+m.contentBodyHeight() {
		start := max(0, m.content.cursor-m.contentBodyHeight()+1)
		idx := start + mouse.Y - top - 2
		if idx >= 0 && idx < len(m.content.related) {
			zone := hitZone{target: hitContentRow, index: idx}
			m.content.cursor = idx
			if m.isDoubleClick(mouse, zone) {
				m.lastClickAt = time.Time{}
				return m, m.playRelatedIndex(idx)
			}
		} else {
			m.lastClickAt = time.Time{}
		}
	}
	return m, nil
}

func (m *Model) handleBrowseOverlayClick(mouse tea.Mouse) (tea.Model, tea.Cmd) {
	lines := m.browseLines()
	left, top, w, h, ok := overlayBoxBounds(lines, m.width, m.height)
	if !ok {
		return m, nil
	}
	if mouse.X < left || mouse.X >= left+w || mouse.Y < top || mouse.Y >= top+h {
		m.closeBrowse()
		return m, nil
	}
	if m.browse != nil && mouse.X > left && mouse.X < left+w-1 && mouse.Y >= top+3 && mouse.Y < top+3+m.browseBodyHeight() {
		start := max(0, m.browse.cursor-m.browseBodyHeight()+1)
		idx := start + mouse.Y - top - 3
		if idx >= 0 && idx < len(m.browse.result.Entries) {
			if mouse.Button == tea.MouseRight {
				entry := m.browse.result.Entries[idx]
				if entry.Track != nil {
					m.browse.cursor = idx
					return m.openBrowseSongMenu(app.SongFromTrack(*entry.Track), idx, mouse.X, mouse.Y, true)
				}
				return m, nil
			}
			if mouse.Button == tea.MouseLeft {
				now := time.Now()
				isDbl := !m.lastClickAt.IsZero() &&
					now.Sub(m.lastClickAt) <= doubleClickWindow &&
					mouse.X == m.lastClickX && mouse.Y == m.lastClickY &&
					m.lastClickTarget == hitBrowseRow && m.lastClickIndex == idx
				if isDbl {
					m.lastClickAt = time.Time{}
					return m, m.activateBrowseEntry()
				}
				m.browse.cursor = idx
				m.lastClickAt = now
				m.lastClickX = mouse.X
				m.lastClickY = mouse.Y
				m.lastClickTarget = hitBrowseRow
				m.lastClickIndex = idx
			}
		} else {
			m.lastClickAt = time.Time{}
		}
	}
	return m, nil
}

func (m *Model) handlePaletteClick(mouse tea.Mouse) (tea.Model, tea.Cmd) {
	lines := m.paletteLines()
	left, top, w, h, ok := overlayBoxBounds(lines, m.width, m.height)
	if !ok {
		return m, nil
	}
	if mouse.X < left || mouse.X >= left+w || mouse.Y < top || mouse.Y >= top+h {
		m.palette = nil
		return m, nil
	}
	if m.palette != nil && m.palette.mode == paletteCommands && mouse.Button == tea.MouseLeft &&
		mouse.X > left && mouse.X < left+w-1 {
		items := m.filteredPaletteItems()
		if len(items) > 0 {
			start, end := m.paletteWindow(len(items))
			// 行 0 是 top 边框，行 1 是输入框，行 2 开始是命令列表。
			rel := mouse.Y - (top + 2)
			if rel >= 0 && start+rel < end {
				m.palette.idx = start + rel
				return m, m.commitPaletteSelection()
			}
		}
	}
	return m, nil
}

func (m *Model) handlePickerClick(mouse tea.Mouse) (tea.Model, tea.Cmd) {
	lines := m.targetPickerLines()
	left, top, w, h, ok := overlayBoxBounds(lines, m.width, m.height)
	if !ok {
		return m, nil
	}
	if mouse.X < left || mouse.X >= left+w || mouse.Y < top || mouse.Y >= top+h {
		m.picker = nil
		return m, nil
	}
	if m.picker != nil && mouse.Button == tea.MouseLeft && mouse.X > left && mouse.X < left+w-1 {
		items := m.filteredTargets()
		if len(items) > 0 {
			start, end := windowRange(len(items), m.picker.idx, m.pickerMaxRows())
			// 行 0 是 top 边框，行 1 是过滤输入框，行 2 开始是歌单行。
			rel := mouse.Y - (top + 2)
			if rel >= 0 && start+rel < end {
				m.picker.idx = start + rel
				return m, m.chooseTarget()
			}
		}
	}
	return m, nil
}

func (m *Model) handleLyricBindClick(mouse tea.Mouse) (tea.Model, tea.Cmd) {
	lines, listStart := m.lyricBindLayout()
	left, top, w, h, ok := overlayBoxBounds(lines, m.width, m.height)
	if !ok {
		return m, nil
	}
	if mouse.X < left || mouse.X >= left+w || mouse.Y < top || mouse.Y >= top+h {
		m.lyricBind = nil
		return m, nil
	}
	b := m.lyricBind
	if b == nil || mouse.Button != tea.MouseLeft || mouse.X <= left || mouse.X >= left+w-1 {
		return m, nil
	}
	row := mouse.Y - top
	switch b.stage {
	case bindStageSearch:
		if row == 2 {
			b.editing = true
			b.cursor = len([]rune(b.query))
			return m, nil
		}
		if row == 3 {
			return m.cycleLyricBindFilter()
		}
		if listStart > 0 && len(b.cands) > 0 {
			start, end := windowAround(len(b.cands), b.idx, 8)
			rel := row - listStart
			if rel >= 0 && start+rel < end {
				b.idx = start + rel
				b.editing = false
				if b.busy {
					return m, nil
				}
				cand := b.cands[b.idx]
				if cand.Kind == store.BindingKindLRCLIB && cand.Known && !cand.HasSynced {
					b.err = "这条 LRCLIB 记录没有时间轴，不能绑定"
					return m, nil
				}
				return m, m.previewLyricBindingCmd(b.song, cand)
			}
		}
	case bindStageLocalSongs:
		if listStart > 0 && len(b.localSongs) > 0 {
			start, end := windowAround(len(b.localSongs), b.localIdx, 8)
			rel := row - listStart
			if rel >= 0 && start+rel < end {
				b.localIdx = start + rel
				target := b.localSongs[b.localIdx]
				cand := app.LyricCandidate{
					Kind:   store.BindingKindLocalSong,
					SongID: target.ID,
					Title:  target.Title,
					Artist: target.Artist,
				}
				return m, m.previewLyricBindingCmd(b.song, cand)
			}
		}
	case bindStagePreview:
		// 点击底部确认提示行直接确认绑定。
		if row == len(lines)-2 && !b.busy {
			if cand, ok := b.selected(); ok {
				return m, m.bindLyricsCmd(b.song, cand)
			}
		}
	}
	return m, nil
}

// textInputFocused 报告当前是否有文本框会消费字符；判断顺序与 overlaySpecs / viewSpecs 完全一致。
func (m *Model) textInputFocused() bool {
	if spec := m.activeOverlay(); spec != nil {
		return spec.textInput != nil && spec.textInput(m)
	}
	return m.viewInputActive()
}
