package tui

import (
	"fmt"
	"strings"

	syncpkg "github.com/sheyiyuan/zero-beat/core/sync"
)

func (m *Model) syncRows() []syncRow {
	rows := make([]syncRow, 0, 12)
	if m.syncNeedsInit() {
		ack := "[ ] 我已知晓：歌单会以明文推送到仓库"
		if m.syncAck {
			ack = "[x] 我已知晓：歌单会以明文推送到仓库"
		}
		rows = append(rows, syncRow{action: syncActAck, label: ack, hint: "space 切换"})
	}
	remote := m.syncStatus.Remote
	if remote == "" {
		remote = "未设置"
	}
	rows = append(rows, syncRow{action: syncActRemote, label: "仓库地址 · " + truncate(remote, 48), hint: "enter 编辑"})
	if m.syncStatus.Remote != "" {
		mode := syncpkg.RemoteMode(m.syncStatus.Remote)
		next, convertible := syncpkg.ToggleRemoteScheme(m.syncStatus.Remote)
		hint := ""
		if convertible {
			hint = "enter 切换为 " + syncModeLabel(syncpkg.RemoteMode(next))
		}
		rows = append(rows, syncRow{
			action:   syncActMode,
			label:    "连接方式 · " + syncModeLabel(mode),
			hint:     hint,
			disabled: !convertible,
		})
	}
	if m.syncStatus.Remote != "" {
		rows = append(rows, syncRow{action: syncActTest, label: "测试连接", hint: "enter 执行"})
	}
	rows = append(rows, syncRow{action: syncActBranch, label: "分支 · " + m.syncStatus.Branch, hint: "enter 编辑"})
	accounts := "关闭（默认）"
	if m.syncStatus.SyncAccounts {
		accounts = "开启"
	}
	rows = append(rows, syncRow{action: syncActAccounts, label: "登录态同步 · " + accounts, hint: "enter 切换"})
	if m.syncStatus.SyncAccounts {
		pass := "未输入"
		if m.syncPass != "" {
			pass = "已输入（提交后清除）"
		}
		rows = append(rows, syncRow{action: syncActPass, label: "同步口令 · " + pass, hint: "enter 输入（至少 12 字符）"})
	}
	if m.syncNeedsInit() {
		hint := "enter 执行"
		switch {
		case !m.syncAck:
			hint = "先按 space 确认明文提示"
		case m.syncStatus.SyncAccounts && m.syncPass == "":
			hint = "先输入同步口令"
		}
		rows = append(rows, syncRow{action: syncActInit, label: "初始化 / 加入仓库", hint: hint})
	}
	rows = append(rows, syncRow{action: syncActNow, label: "立即同步", hint: "enter 执行", disabled: !m.syncConfigured()})
	if m.syncStatus.Conflicts > 0 || m.syncStatus.ConflictTx != "" {
		rows = append(rows, syncRow{action: syncActConflicts,
			label: fmt.Sprintf("处理冲突 · %d 项", m.syncStatus.Conflicts), hint: "enter 打开"})
		rows = append(rows, syncRow{action: syncActDiscard, label: "放弃本轮冲突并重新拉取", hint: "enter 执行"})
	}
	if m.syncConfigured() && m.syncStatus.SyncAccounts {
		rows = append(rows, syncRow{action: syncActRotate, label: "更换口令并推送", hint: "enter 执行"})
	}
	if m.syncStatus.SyncAccounts && m.syncStatus.KeyCached {
		rows = append(rows, syncRow{action: syncActForget, label: "忘记本机密钥", hint: "enter 执行"})
	}
	auto := "开"
	if !m.syncStatus.Auto {
		auto = "关"
	}
	rows = append(rows, syncRow{action: syncActAuto, label: "自动同步 · " + auto, hint: "enter 切换", disabled: !m.syncConfigured()})
	if strings.HasPrefix(m.syncStatus.Remote, "http://") || strings.HasPrefix(m.syncStatus.Remote, "https://") {
		rows = append(rows, syncRow{action: syncActToken, label: "配置 HTTPS 令牌（0600 兜底）", hint: "enter 输入"})
	}
	rows = append(rows, syncRow{action: syncActArchive, label: "打开归档目录", hint: "enter 打开"})
	return rows
}

func (m *Model) renderSync(h int) []string {
	out := make([]string, 0, h)
	add := func(line string) { out = append(out, truncate(line, m.width)) }

	status := m.syncStatus
	if !m.syncAvailable() && !status.Configured {
		add(" " + st.warn.Render("同步不可用：未能初始化同步管理器。"))
	} else if !status.Configured {
		add(" " + st.muted.Render("同步尚未配置。填写仓库地址，确认明文提示后初始化；登录态同步默认关闭。"))
		add(" " + st.dim.Render(truncate("地址可直接填 SSH（git@host:owner/repo.git）或 HTTPS。", max(1, m.width-4))))
	} else {
		line := " " + st.muted.Render("状态 ") + st.text.Render(status.Summary())
		if status.Conflicts > 0 {
			line += st.dim.Render(" · ") + st.warn.Render(fmt.Sprintf("%d 个冲突", status.Conflicts))
		}
		add(line)
		backend := string(status.RequestedBackend)
		if backend == "" {
			backend = "auto"
		}
		if status.ActualBackend != "" {
			backend += "（上次 " + string(status.ActualBackend) + "）"
		}
		add(" " + st.muted.Render("同步后端 ") + st.text.Render(backend))
		add(" " + st.muted.Render("仓库 ") + st.text.Render(truncate(status.Remote, max(1, m.width-10))))
		keyline := "未保存"
		if status.KeyCached {
			keyline = fmt.Sprintf("已保存（版本 %d）", status.KeyVersion)
			if !status.KeyMatchesRepo {
				keyline = fmt.Sprintf("版本 %d，属于另一个仓库", status.KeyVersion)
			}
		}
		line = fmt.Sprintf(" %s %s · %s %s", st.muted.Render("分支"), st.text.Render(status.Branch), st.muted.Render("认证"), st.text.Render(status.Auth))
		if status.SyncAccounts {
			line += " · " + st.muted.Render("密钥 ") + st.text.Render(keyline)
		}
		add(line)
		if status.AuthHint != "" {
			add(" " + st.dim.Render(status.AuthHint))
		}
	}
	if m.localOnly > 0 || m.localAnnotation > 0 {
		add(fmt.Sprintf(" %s %s · %s %s", st.muted.Render("仅本机"),
			st.text.Render(fmt.Sprintf("%d 个歌单", m.localOnly)),
			st.muted.Render("本机注释"), st.text.Render(fmt.Sprintf("%d 条", m.localAnnotation))))
		add(" " + st.dim.Render(truncate("仅本机数据不进仓库，其它设备不会看到，也不会被同步删除。", max(1, m.width-4))))
	}
	if status.SyncAccounts && status.KeyIssue != "" {
		add(" " + st.warn.Render(truncate("密钥："+status.KeyIssue, max(1, m.width-4))))
	}
	if status.LastError != "" {
		add(" " + st.err.Render(truncate("上次失败："+status.LastError, max(1, m.width-4))))
	}
	switch syncpkg.RemoteMode(status.Remote) {
	case syncpkg.ModeSSH:
		add(" " + st.dim.Render(truncate("SSH 使用 ssh-agent / ~/.ssh/config；22 端口不通时可切 HTTPS。", max(1, m.width-4))))
	case syncpkg.ModeHTTPS:
		add(" " + st.dim.Render(truncate("HTTPS 使用系统 credential helper；也可配置 0600 令牌。", max(1, m.width-4))))
	}

	if m.syncEdit != "" {
		add("")
		input := m.syncInput
		if syncEditMasked(m.syncEdit) {
			// 用 ASCII 星号而不是圆点：极简终端/字体里 • 可能宽度异常或显示为空白。
			input = strings.Repeat("*", len([]rune(input)))
		}
		cursor := st.accent.Render("▏")
		add(" " + st.accent.Render(syncEditLabel(m.syncEdit)) + st.text.Render(truncate(input, max(1, m.width-16))) + cursor)
		add(" " + st.dim.Render("enter 确认 · esc 取消"+(syncEditSecret(m.syncEdit)+"")))
		return padLines(out, h)
	}

	add("")
	rows := m.syncRows()
	_, start, end := m.syncRowLayout(h)
	for i := start; i < end; i++ {
		row := rows[i]
		marker := "  "
		style := st.text
		if i == m.syncCursor {
			marker = st.accent.Render("› ")
			style = st.accent
		}
		line := " " + marker + style.Render(truncate(row.label, max(1, m.width-6)))
		if row.hint != "" && !row.disabled && m.width > visWidth(line)+len(row.hint)+4 {
			line += st.dim.Render("  " + row.hint)
		}
		if row.disabled {
			line = " " + marker + st.dim.Render(truncate(row.label, max(1, m.width-6)))
		}
		add(line)
	}
	if m.syncBusy {
		add("")
		add(" " + st.warn.Render("同步进行中…"))
	} else if len(status.Warnings) > 0 {
		add("")
		add(" " + st.warn.Render(truncate("提示："+status.Warnings[0], max(1, m.width-4))))
	}
	if status.Configured && status.SyncAccounts {
		add("")
		add(" " + st.dim.Render(truncate("私有仓库只提供访问控制；登录态同步可能被平台风控失效。", max(1, m.width-4))))
	}
	return padLines(out, h)
}

// syncRowLayout 计算同步页操作列表在 body 中的起始行号和可见范围，供渲染与点击命中区共用。
func (m *Model) syncRowLayout(h int) (rowTop, start, end int) {
	status := m.syncStatus
	headerCount := 0
	if !m.syncAvailable() && !status.Configured {
		headerCount = 1
	} else if !status.Configured {
		headerCount = 2
	} else {
		headerCount = 4
		if status.AuthHint != "" {
			headerCount++
		}
	}
	if m.localOnly > 0 || m.localAnnotation > 0 {
		headerCount += 2
	}
	if status.SyncAccounts && status.KeyIssue != "" {
		headerCount++
	}
	if status.LastError != "" {
		headerCount++
	}
	switch syncpkg.RemoteMode(status.Remote) {
	case syncpkg.ModeSSH, syncpkg.ModeHTTPS:
		headerCount++
	}
	rowTop = headerCount + 1 // 空行之后开始渲染操作行
	rows := m.syncRows()
	if len(rows) == 0 {
		return rowTop, 0, 0
	}
	if m.syncCursor >= len(rows) {
		m.syncCursor = len(rows) - 1
	}
	if m.syncCursor < 0 {
		m.syncCursor = 0
	}
	visible := h - rowTop - 1
	if visible < 1 {
		visible = 1
	}
	start = 0
	if m.syncCursor >= visible {
		start = m.syncCursor - visible + 1
	}
	end = min(len(rows), start+visible)
	return rowTop, start, end
}

func syncModeLabel(mode string) string {
	switch mode {
	case syncpkg.ModeSSH:
		return "SSH"
	case syncpkg.ModeHTTPS:
		return "HTTPS"
	case syncpkg.ModeLocal:
		return "本地仓库"
	}
	return "其他"
}

func syncEditLabel(edit string) string {
	switch edit {
	case "remote":
		return "仓库地址："
	case "branch":
		return "分支："
	case "pass":
		return "同步口令："
	case "token":
		return "HTTPS 令牌："
	}
	return "输入："
}

func syncEditMasked(edit string) bool {
	return edit == "pass" || edit == "token"
}

func syncEditSecret(edit string) string {
	if edit == "pass" || edit == "token" {
		return "（输入不回显，保存后立即从界面清除）"
	}
	return ""
}

func padLines(lines []string, h int) []string {
	for len(lines) < h {
		lines = append(lines, "")
	}
	if len(lines) > h {
		lines = lines[:h]
	}
	return lines
}
