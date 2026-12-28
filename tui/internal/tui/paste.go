package tui

import (
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// maxPasteRunes 限制粘贴写入输入框的长度，避免误贴整篇文章把界面和歌单名撑坏。
const maxPasteRunes = 512

// handlePaste 把终端粘贴内容写入当前激活的输入框；
// 在非输入状态下粘贴受支持的平台链接（如合集/收藏夹/稍后再看/视频链接）时直接解析并打开。
func (m *Model) handlePaste(content string) tea.Cmd {
	text := sanitizePastedText(content)
	if text == "" {
		return nil
	}
	switch {
	case m.palette != nil:
		m.palette.input = appendInput(m.palette.input, text)
		m.palette.idx = 0
	case m.aliasEdit != nil:
		m.aliasEdit.input = appendInput(m.aliasEdit.input, text)
	case m.prompt != promptNone:
		m.promptInput = appendInput(m.promptInput, text)
	case m.view == viewSearch && m.searchEditing:
		m.searchInput = appendInput(m.searchInput, text)
	case m.view == viewSync && m.syncEdit != "":
		if m.syncEdit == "pass" || m.syncEdit == "token" {
			// 口令/令牌原样保留空格，只去掉换行与控制字符。
			m.syncInput = appendInput(m.syncInput, sanitizePastedSecret(content))
		} else {
			m.syncInput = appendInput(m.syncInput, text)
		}
	case !m.hardModal() && m.menu == nil && m.view != viewSync && m.view != viewConflicts && m.view != viewLogin:
		if strings.HasPrefix(text, "http://") || strings.HasPrefix(text, "https://") {
			if cmd, matched := m.openLink(text); matched {
				return cmd
			}
		}
	}
	return nil
}

// sanitizePastedSecret 用于口令与 token：保留空格（不合并、不裁剪），
// 只移除换行与其他控制字符，避免密码管理器粘贴的内容被静默改写。
func sanitizePastedSecret(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\n' || r == '\r' || unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// sanitizePastedText 把多行粘贴压成单行，并剔掉控制字符（包括 ESC），
// 防止粘贴内容破坏整屏渲染。
func sanitizePastedText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			// 连续空白合并成一个空格；开头不写，结尾由循环自然丢掉。
			space = b.Len() > 0
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// appendInput 在不超过 maxPasteRunes 的前提下追加粘贴文本。
func appendInput(current, add string) string {
	if add == "" {
		return current
	}
	cur := []rune(current)
	if len(cur) >= maxPasteRunes {
		return current
	}
	next := []rune(add)
	if room := maxPasteRunes - len(cur); len(next) > room {
		next = next[:room]
	}
	return current + string(next)
}
