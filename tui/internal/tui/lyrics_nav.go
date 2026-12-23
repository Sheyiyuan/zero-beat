package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

// 歌词页交互：中央一行固定为焦点行。
//
//   - 跟随态：焦点 = 正在播放的行，播放推进时自动滚动；
//   - 浏览态：↑/↓、翻页、滚轮、单击移动焦点，播放继续但不再抢焦点；
//   - Enter 跳到焦点行并回到跟随，Esc 先取消标记，再回到播放行；
//   - 双击歌词行 = 移动焦点并跳转。
func (m *Model) handleLyricsKey(key tea.Key) (tea.Model, tea.Cmd) {
	step := max(1, m.bodyHeight()/2)
	switch {
	case m.match(keymap.Up, key):
		m.moveLyricFocus(-1)
		return m, nil
	case m.match(keymap.Down, key):
		m.moveLyricFocus(1)
		return m, nil
	case m.match(keymap.PageUp, key):
		m.moveLyricFocus(-step)
		return m, nil
	case m.match(keymap.PageDown, key):
		m.moveLyricFocus(step)
		return m, nil
	case m.match(keymap.Top, key):
		m.focusLyricLine(0)
		return m, nil
	case m.match(keymap.Bottom, key):
		m.focusLyricLine(len(m.lyricLines) - 1)
		return m, nil
	case key.Code == tea.KeyEnter:
		return m, m.commitLyricFocus()
	case isCtrl(key, 't'):
		m.toggleLyricTranslation()
		return m, nil
	case isKey(key, "Y"):
		return m, m.copyLyrics()
	}
	return m.handleCommonPlaybackKey(key)
}

// 空白译文和重复原文不单独显示，也不重复复制。
func lyricTranslation(line lyrics.Line) string {
	t := strings.TrimSpace(line.Translation)
	if t == "" || t == strings.TrimSpace(line.Text) {
		return ""
	}
	return t
}

func (m *Model) toggleLyricTranslation() {
	for _, line := range m.lyricLines {
		if lyricTranslation(line) == "" {
			continue
		}
		m.lyricHideTranslation = !m.lyricHideTranslation
		if m.lyricHideTranslation {
			m.setNotice("已隐藏歌词翻译", false)
		} else {
			m.setNotice("已显示歌词翻译", false)
		}
		return
	}
	m.setNotice("当前歌词没有翻译", false)
}

func (m *Model) toggleLyricSelection() {
	idx, ok := m.focusedLyricLine()
	if !ok {
		m.setNotice("暂无可标记的歌词", false)
		return
	}
	if m.lyricSelection[idx] {
		delete(m.lyricSelection, idx)
		return
	}
	if m.lyricSelection == nil {
		m.lyricSelection = make(map[int]bool)
	}
	m.lyricSelection[idx] = true
}

func (m *Model) copyLyrics() tea.Cmd {
	// 按显示行的顺序取完整文本，译文与原文共用同一个歌词下标。
	focus := m.lyricFocusLine()
	n := len(m.lyricSelection)
	rows, _ := m.lyricRows()
	var parts []string
	for _, row := range rows {
		if m.lyricSelection[row.lineIdx] || (n == 0 && row.lineIdx == focus) {
			parts = append(parts, row.text)
		}
	}
	text := strings.Join(parts, "\n")
	if strings.TrimSpace(text) == "" {
		m.setNotice("暂无可复制的歌词", false)
		return nil
	}
	if n > 0 {
		m.lyricSelection = nil
		m.setNotice(fmt.Sprintf("已复制 %d 句歌词", n), false)
	} else {
		m.setNotice("已复制当前句歌词", false)
	}
	return clipboardCmd(text)
}

// lyricBrowsing 判断当前是否在浏览态（焦点停在非播放行）。
func (m *Model) lyricBrowsing() bool {
	return m.lyricFocus >= 0 && m.lyricFocus != m.lyricIdx
}

// followLyricLine 让焦点回到正在播放的行（切歌、Esc、重新加载歌词）。
func (m *Model) followLyricLine() {
	m.lyricFollow = true
	m.lyricFocus = m.lyricIdx
}

// moveLyricFocus 在浏览态里移动焦点；从跟随态开始移动时以播放行为基准。
func (m *Model) moveLyricFocus(delta int) {
	if len(m.lyricLines) == 0 {
		return
	}
	base := m.lyricFocus
	if base < 0 || base >= len(m.lyricLines) {
		base = m.lyricIdx
	}
	if base < 0 {
		base = 0
	}
	m.lyricFollow = false
	m.lyricFocus = clampInt(base+delta, 0, len(m.lyricLines)-1)
}

// focusLyricLine 把焦点移到指定行（单击歌词行、g/G）。
func (m *Model) focusLyricLine(line int) {
	if len(m.lyricLines) == 0 {
		return
	}
	m.lyricFollow = false
	m.lyricFocus = clampInt(line, 0, len(m.lyricLines)-1)
}

// commitLyricFocus 跳到焦点行并恢复跟随（Enter / 双击）。
func (m *Model) commitLyricFocus() tea.Cmd {
	line, ok := m.focusedLyricLine()
	if !ok {
		return nil
	}
	m.lyricFollow = true
	return m.seekTo(m.lyricStart(line))
}

// lyricFocusLine 返回当前焦点行号；焦点未设置时回落到正在播放的行。
func (m *Model) lyricFocusLine() int {
	if m.lyricFocus >= 0 && m.lyricFocus < len(m.lyricLines) {
		return m.lyricFocus
	}
	if m.lyricIdx >= 0 && m.lyricIdx < len(m.lyricLines) {
		return m.lyricIdx
	}
	return 0
}

// focusedLyricLine 返回焦点行号；没有歌词时 ok=false。
func (m *Model) focusedLyricLine() (int, bool) {
	if len(m.lyricLines) == 0 {
		return 0, false
	}
	line := m.lyricFocusLine()
	return line, true
}

// lyricStart 返回某句在音轨上的起始时间（已包含歌词偏移）。
func (m *Model) lyricStart(line int) time.Duration {
	return time.Duration(m.lyricLines[line].StartMS) * time.Millisecond
}
