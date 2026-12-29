package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// ---- 核心断开策略与冻结重连弹窗 ----

func (m *Model) shouldQuitOnDisconnect(graceful bool) bool {
	switch ParseCoreDisconnectPolicy(string(m.disconnectPolicy)) {
	case DisconnectQuit:
		return true
	case DisconnectPrompt:
		return false
	default:
		return graceful
	}
}

func formatDisconnectReason(msg daemonDisconnectedMsg) string {
	switch strings.ToLower(strings.TrimSpace(msg.Reason)) {
	case "rpc":
		return "收到核心关闭指令（core.shutdown）"
	case "tray":
		return "已通过系统托盘退出核心"
	case "signal":
		return "后台核心收到系统退出信号"
	}
	if r := strings.TrimSpace(msg.Reason); r != "" {
		return r
	}
	if msg.Err != nil {
		return msg.Err.Error()
	}
	if msg.Graceful {
		return "后台核心已主动退出"
	}
	return "无法连接到后台核心进程"
}

func (m *Model) handleDaemonDisconnected(msg daemonDisconnectedMsg) (tea.Model, tea.Cmd) {
	if m.shouldQuitOnDisconnect(msg.Graceful) {
		m.shutdown()
		return m, tea.Quit
	}
	m.daemonDisconnected = true
	m.daemonDisconnectGraceful = msg.Graceful
	m.daemonDisconnectReason = formatDisconnectReason(msg)
	m.daemonDisconnectCursor = 0
	m.daemonReconnecting = false
	m.daemonReconnectErr = ""
	return m, nil
}

func (m *Model) daemonReconnectCmd() tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		snap, err := client.reconnectWithSnapshot(ctx)
		return daemonReconnectedMsg{snapshot: snap, err: err}
	}
}

func (m *Model) startDaemonReconnect() (tea.Model, tea.Cmd) {
	if m.daemonReconnecting {
		return m, nil
	}
	m.daemonReconnecting = true
	m.daemonReconnectErr = ""
	return m, m.daemonReconnectCmd()
}

func (m *Model) handleDaemonReconnected(msg daemonReconnectedMsg) (tea.Model, tea.Cmd) {
	m.daemonReconnecting = false
	if msg.err != nil {
		m.daemonReconnectErr = msg.err.Error()
		return m, nil
	}
	m.daemonDisconnected = false
	m.daemonDisconnectGraceful = false
	m.daemonDisconnectReason = ""
	m.daemonDisconnectCursor = 0
	m.daemonReconnectErr = ""
	m.setNotice("已重新连接后台核心", false)

	var cmds []tea.Cmd
	if cmd := m.applyDaemonSnapshot(msg.snapshot); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if m.daemon != nil {
		cmds = append(cmds,
			m.daemonFetchSourcesCmd(),
			m.loadLocalPlaylistsCmd(),
			m.daemonFetchDownloadTasksCmd(),
			m.syncStatusCmd(),
			waitDaemonEventCmd(m.daemon),
		)
	}
	return m, tea.Batch(cmds...)
}

func (m *Model) handleDaemonDisconnectKey(key tea.Key) (tea.Model, tea.Cmd) {
	switch {
	case isCtrl(key, 'c'), key.Code == tea.KeyEscape, isKey(key, "q"), isKey(key, "Q"):
		m.shutdown()
		return m, tea.Quit
	}
	if m.daemonReconnecting {
		return m, nil
	}
	switch {
	case key.Code == tea.KeyUp, isKey(key, "k"):
		if m.daemonDisconnectCursor > 0 {
			m.daemonDisconnectCursor--
		} else {
			m.daemonDisconnectCursor = 1
		}
	case key.Code == tea.KeyDown, isKey(key, "j"):
		if m.daemonDisconnectCursor < 1 {
			m.daemonDisconnectCursor++
		} else {
			m.daemonDisconnectCursor = 0
		}
	case key.Code == tea.KeyTab:
		m.daemonDisconnectCursor = (m.daemonDisconnectCursor + 1) % 2
	case isKey(key, "r"), isKey(key, "R"):
		return m.startDaemonReconnect()
	case key.Code == tea.KeyEnter:
		if m.daemonDisconnectCursor == 0 {
			return m.startDaemonReconnect()
		}
		m.shutdown()
		return m, tea.Quit
	}
	return m, nil
}

func (m *Model) daemonDisconnectLines() []string {
	lines, _ := m.daemonDisconnectLayout()
	return lines
}

// daemonDisconnectLayout 返回断连弹窗渲染行及首个选项按钮在 box 内的行号（0-based）。
func (m *Model) daemonDisconnectLayout() ([]string, int) {
	width := m.width - 4
	if width > 58 {
		width = 58
	}
	if width < 28 {
		width = max(16, m.width-2)
	}
	inner := width - 2
	textW := max(8, inner-2)

	title := "核心连接已断开"
	summary := "与后台核心的连接已断开，当前页面已冻结。"
	if m.daemonDisconnectGraceful {
		title = "核心已关闭"
		summary = "后台核心已关闭，当前页面已冻结。"
	}

	var rows []string
	if m.daemonReconnecting {
		rows = append(rows, st.warn.Render("正在重启核心..."))
		rows = append(rows, st.dim.Render("请稍候，重连成功后将自动恢复界面"))
	} else {
		rows = append(rows, st.text.Render(truncate(summary, textW)))
		if m.daemonDisconnectReason != "" {
			wrapped := wrapText("原因："+m.daemonDisconnectReason, textW)
			for i, line := range wrapped {
				if i >= 2 {
					break
				}
				rows = append(rows, st.muted.Render(line))
			}
		}
		if m.daemonReconnectErr != "" {
			wrapped := wrapText("重连失败："+m.daemonReconnectErr, textW)
			for i, line := range wrapped {
				if i >= 2 {
					break
				}
				rows = append(rows, st.err.Render(line))
			}
		}
	}

	rows = append(rows, "")
	optStart := 1 + len(rows) // 行 0 是 boxTop

	options := []struct {
		label string
		hint  string
	}{
		{label: "重启核心并重连", hint: "r"},
		{label: "关闭窗口", hint: "q / Esc"},
	}
	for i, opt := range options {
		prefix := "  "
		if i == m.daemonDisconnectCursor && !m.daemonReconnecting {
			prefix = "▸ "
		}
		text := fmt.Sprintf("%s%s  (%s)", prefix, opt.label, opt.hint)
		switch {
		case m.daemonReconnecting && i == 0:
			rows = append(rows, st.dim.Render(truncate("  正在重启核心...", textW)))
		case i == m.daemonDisconnectCursor && !m.daemonReconnecting:
			rows = append(rows, st.selected.Render(padRight(truncate(text, inner-1), inner-1)))
		default:
			rows = append(rows, st.text.Render(truncate(text, textW)))
		}
	}

	rows = append(rows, "")
	if m.daemonReconnecting {
		rows = append(rows, st.dim.Render(truncate("q / Esc / Ctrl+C 关闭窗口", textW)))
	} else {
		rows = append(rows, st.dim.Render(truncate("↑/↓ / j/k / Tab 切换 · Enter 确认", textW)))
	}

	out := []string{boxTop(title, width)}
	for _, line := range rows {
		out = append(out, boxLine(line, inner))
	}
	out = append(out, boxBottom(width))
	return out, optStart
}
