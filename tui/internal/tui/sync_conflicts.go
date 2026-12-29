package tui

import (
	"context"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	syncpkg "github.com/sheyiyuan/zero-beat/core/sync"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

func (m *Model) loadConflictsCmd() tea.Cmd {
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
			defer cancel()
			res, err := client.SyncConflicts(ctx)
			if err != nil {
				return syncConflictsMsg{err: err}
			}
			if !res.HasConflicts || len(res.Entities) == 0 {
				return syncConflictsMsg{err: os.ErrNotExist}
			}
			idx, choices := res.toConflictIndex()
			return syncConflictsMsg{index: idx, choices: choices}
		}
	}
	mgr := m.syncMgr
	return func() tea.Msg {
		index, err := mgr.Client().Conflicts()
		return syncConflictsMsg{index: index, err: err}
	}
}

func (m *Model) applyConflictsCmd() tea.Cmd {
	if m.syncConflicts.TxID == "" {
		return nil
	}
	if m.isDaemonClient() {
		m.syncBusy = true
		return m.daemonResolveConflictsCmd(m.syncConflicts.TxID, m.syncConflicts.Entities, m.syncChoices)
	}
	if m.syncMgr == nil {
		return nil
	}
	choices := make(map[string]syncpkg.Choice, len(m.syncChoices))
	for k, v := range m.syncChoices {
		choices[k] = v
	}
	txid := m.syncConflicts.TxID
	mgr := m.syncMgr
	m.syncBusy = true
	return func() tea.Msg {
		res, err := mgr.Client().Resolve(context.Background(), txid, choices)
		return syncResultMsg{kind: "resolve", result: res, err: err}
	}
}

// conflictsComplete 判断是否每个实体都做了选择。
func (m *Model) conflictsComplete() bool {
	for _, entity := range m.syncConflicts.Entities {
		if _, ok := m.syncChoices[entity.Entity]; !ok {
			return false
		}
	}
	return len(m.syncConflicts.Entities) > 0
}

func (m *Model) conflictMissing() int {
	n := 0
	for _, entity := range m.syncConflicts.Entities {
		if _, ok := m.syncChoices[entity.Entity]; !ok {
			n++
		}
	}
	return n
}

func (m *Model) renderConflicts(h int) []string {
	out := make([]string, 0, h)
	add := func(line string) { out = append(out, truncate(line, m.width)) }
	index := m.syncConflicts
	add(fmt.Sprintf(" %s %s · %s", st.muted.Render("冲突事务"), index.TxID,
		st.muted.Render(fmt.Sprintf("共 %d 项", len(index.Entities)))))
	add(" " + st.dim.Render("逐项选择；全部选完后按 enter 应用并推送。"))
	add("")
	entities := index.Entities
	visible := max(1, (h-5)/2)
	if m.syncConflictIdx >= len(entities) {
		m.syncConflictIdx = len(entities) - 1
	}
	if m.syncConflictIdx < 0 {
		m.syncConflictIdx = 0
	}
	start := 0
	if m.syncConflictIdx >= visible {
		start = m.syncConflictIdx - visible + 1
	}
	for i := start; i < len(entities) && i < start+visible; i++ {
		entity := entities[i]
		marker := "  "
		if i == m.syncConflictIdx {
			marker = st.accent.Render("› ")
		}
		choice, ok := m.syncChoices[entity.Entity]
		choiceText := st.warn.Render("未选择")
		if ok {
			choiceText = st.ok.Render(syncChoiceLabel(choice))
		}
		line := " " + marker + st.text.Render(truncate(syncpkg.DescribeEntity(entity), max(1, m.width-20))) +
			st.dim.Render(" · ") + choiceText
		add(line)
		add("    " + st.dim.Render(truncate(syncpkg.SummarizeConflict(entity), max(1, m.width-6))))
	}
	if len(entities) > visible {
		add(" " + st.dim.Render(fmt.Sprintf("%d/%d", m.syncConflictIdx+1, len(entities))))
	}
	add("")
	add(" " + st.dim.Render("↑/↓ 选择 · ←/→ 或 l/r 本地/远程 · b 保留两者 · L/R 全部 · enter 应用 · esc 返回"))
	if missing := m.conflictMissing(); missing > 0 {
		add(" " + st.warn.Render(fmt.Sprintf("还有 %d 项未选择，应用不可用", missing)))
	}
	return padLines(out, h)
}

func syncChoiceLabel(choice syncpkg.Choice) string {
	switch choice {
	case syncpkg.KeepLocal:
		return "保留本地"
	case syncpkg.KeepRemote:
		return "保留远程"
	case syncpkg.KeepBoth:
		return "保留两者"
	}
	return "未选择"
}

func (m *Model) handleConflictKey(key tea.Key) (tea.Model, tea.Cmd) {
	if isCtrl(key, 'c') {
		m.shutdown()
		return m, tea.Quit
	}
	entities := m.syncConflicts.Entities
	switch {
	case key.Code == tea.KeyTab:
		return m, m.switchView(viewSync)
	// b 在冲突页是「保留两者」，优先于可配置的返回键；返回用 esc。
	case isKey(key, "b"):
		m.setConflictChoice(syncpkg.KeepBoth)
		return m, nil
	case m.match(keymap.Back, key), key.Code == tea.KeyEscape:
		return m, m.switchView(viewSync)
	case m.match(keymap.Up, key):
		if m.syncConflictIdx > 0 {
			m.syncConflictIdx--
		}
		return m, nil
	case m.match(keymap.Down, key):
		if m.syncConflictIdx < len(entities)-1 {
			m.syncConflictIdx++
		}
		return m, nil
	case m.match(keymap.PageUp, key):
		return m, m.pageMove(-1)
	case m.match(keymap.PageDown, key):
		return m, m.pageMove(1)
	case m.match(keymap.Top, key):
		return m, m.moveTopCmd()
	case m.match(keymap.Bottom, key):
		return m, m.moveBottomCmd()
	case isKey(key, "l"), m.match(keymap.Left, key):
		m.setConflictChoice(syncpkg.KeepLocal)
		return m, nil
	case isKey(key, "r"), m.match(keymap.Right, key):
		m.setConflictChoice(syncpkg.KeepRemote)
		return m, nil
	case isKey(key, "L"):
		for _, entity := range entities {
			m.syncChoices[entity.Entity] = syncpkg.KeepLocal
		}
		return m, nil
	case isKey(key, "R"):
		for _, entity := range entities {
			m.syncChoices[entity.Entity] = syncpkg.KeepRemote
		}
		return m, nil
	case isEnterKey(key):
		if !m.conflictsComplete() {
			m.setNotice("还有冲突未选择", true)
			return m, nil
		}
		return m, m.applyConflictsCmd()
	}
	return m, nil
}

func (m *Model) setConflictChoice(choice syncpkg.Choice) {
	if m.syncConflictIdx < 0 || m.syncConflictIdx >= len(m.syncConflicts.Entities) {
		return
	}
	entity := m.syncConflicts.Entities[m.syncConflictIdx]
	if choice == syncpkg.KeepBoth && !entity.SupportsBoth() {
		m.setNotice("这个实体不支持「保留两者」", true)
		return
	}
	if m.syncChoices == nil {
		m.syncChoices = map[string]syncpkg.Choice{}
	}
	m.syncChoices[entity.Entity] = choice
}
