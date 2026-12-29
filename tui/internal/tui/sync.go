package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/config"
	"github.com/sheyiyuan/zero-beat/core/source"
	syncpkg "github.com/sheyiyuan/zero-beat/core/sync"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

// 同步相关的 tea.Msg。
type syncEventMsg struct{ ev syncpkg.Event }

type syncStatusMsg struct {
	status          syncpkg.Status
	localOnly       int
	localAnnotation int
	archiveDir      string
	busy            bool
	latestWork      *daemonSyncWork
	fromDaemon      bool
	err             error
}

type syncConflictsMsg struct {
	index   syncpkg.ConflictIndex
	choices map[string]syncpkg.Choice
	err     error
}

type syncResultMsg struct {
	kind      string
	joined    bool
	reusedKey bool
	result    syncpkg.Result
	err       error
}

type sessionsAppliedMsg struct{ sources []source.ID }

// 同步页的动作 ID。
const (
	syncActAck       = "ack"
	syncActRemote    = "remote"
	syncActBranch    = "branch"
	syncActPass      = "pass"
	syncActInit      = "init"
	syncActNow       = "now"
	syncActConflicts = "conflicts"
	syncActRotate    = "rotate"
	syncActForget    = "forget"
	syncActAuto      = "auto"
	syncActAccounts  = "accounts"
	syncActToken     = "token"
	syncActArchive   = "archive"
	syncActTest      = "test"
	syncActDiscard   = "discard"
	syncActMode      = "mode"
)

type syncRow struct {
	action   string
	label    string
	hint     string
	disabled bool
}

func (m *Model) emptySyncStatus() syncpkg.Status {
	return syncpkg.Status{}
}

// leaveSyncPage 离开同步页时经 switchView 自动触发 onLeave 清掉口令缓冲。
func (m *Model) leaveSyncPage() {
	_ = m.switchView(viewLibrary)
}

// openSyncPage 打开同步页并刷新状态。
func (m *Model) openSyncPage() tea.Cmd {
	return m.switchView(viewSync)
}

// waitSyncCmd 把 Manager 事件桥接成 tea.Msg；每处理一次都要重新挂上。
func waitSyncCmd(m *syncpkg.Manager) tea.Cmd {
	if m == nil {
		return nil
	}
	return func() tea.Msg {
		ev, ok := <-m.Events()
		if !ok {
			return nil
		}
		return syncEventMsg{ev: ev}
	}
}

func (m *Model) syncAvailable() bool {
	return m.isDaemonClient() || m.syncMgr != nil
}

func (m *Model) syncConfigured() bool { return m.syncStatus.Configured }

func (m *Model) syncNeedsInit() bool {
	return !m.syncConfigured() || m.syncStatus.LastSyncAt.IsZero() ||
		(m.syncStatus.SyncAccounts && (!m.syncStatus.KeyMatchesRepo || m.syncStatus.KeyIssue != ""))
}

func (m *Model) handleSyncKey(key tea.Key) (tea.Model, tea.Cmd) {
	if isCtrl(key, 'c') {
		m.shutdown()
		return m, tea.Quit
	}
	if m.syncEdit != "" {
		switch key.Code {
		case tea.KeyEscape:
			m.syncEdit = ""
			m.syncInput = ""
			return m, nil
		case tea.KeyEnter, tea.KeyKpEnter:
			return m, m.commitSyncEdit()
		case tea.KeyBackspace:
			if r := []rune(m.syncInput); len(r) > 0 {
				m.syncInput = string(r[:len(r)-1])
			}
			return m, nil
		case tea.KeySpace:
			m.syncInput += " "
			return m, nil
		}
		if key.Text != "" && !hasControlModifier(key) {
			m.syncInput += key.Text
		}
		return m, nil
	}
	// 直接打字即可开始编辑当前行，不必先按 enter；导航/返回/同步键仍优先。
	if key.Text != "" && key.Text != " " && !hasControlModifier(key) && !m.syncNavigationKey(key) {
		if rows := m.syncRows(); m.syncCursor >= 0 && m.syncCursor < len(rows) {
			switch rows[m.syncCursor].action {
			case syncActRemote, syncActBranch, syncActPass, syncActToken:
				m.syncEdit = rows[m.syncCursor].action
				m.syncInput = key.Text
				return m, nil
			}
		}
	}
	switch {
	case key.Code == tea.KeyTab:
		step := 1
		if isShiftTab(key) {
			step = -1
		}
		return m.openPage(m.cyclePage(step))
	case m.match(keymap.Sync, key), m.match(keymap.Back, key):
		m.leaveSyncPage()
		return m, nil
	case key.Code == tea.KeyEscape:
		m.leaveSyncPage()
		return m, nil
	case m.match(keymap.Up, key):
		if m.syncCursor > 0 {
			m.syncCursor--
		}
		return m, nil
	case m.match(keymap.Down, key):
		if m.syncCursor < len(m.syncRows())-1 {
			m.syncCursor++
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
	case key.Code == tea.KeySpace || key.Text == " ":
		rows := m.syncRows()
		if m.syncCursor >= 0 && m.syncCursor < len(rows) && rows[m.syncCursor].action == syncActAck {
			m.syncAck = !m.syncAck
		}
		return m, nil
	case isEnterKey(key):
		rows := m.syncRows()
		if m.syncCursor < 0 || m.syncCursor >= len(rows) {
			return m, nil
		}
		return m, m.runSyncRow(rows[m.syncCursor])
	}
	return m, nil
}

func (m *Model) runSyncRow(row syncRow) tea.Cmd {
	if !m.syncAvailable() {
		m.setNotice("同步不可用", true)
		return nil
	}
	switch row.action {
	case syncActAck:
		m.syncAck = !m.syncAck
	case syncActRemote:
		m.syncEdit = "remote"
		m.syncInput = m.syncStatus.Remote
	case syncActBranch:
		m.syncEdit = "branch"
		m.syncInput = m.syncStatus.Branch
	case syncActPass:
		m.syncEdit = "pass"
		m.syncInput = ""
	case syncActToken:
		m.syncEdit = "token"
		m.syncInput = ""
	case syncActInit:
		if !m.syncAck {
			m.focusSyncAction(syncActAck)
			m.setNotice("先按 space 确认「歌单会以明文推送」提示", true)
			return nil
		}
		if m.syncStatus.SyncAccounts && m.syncPass == "" {
			m.focusSyncAction(syncActPass)
			m.setNotice("先输入同步口令（至少 12 个字符）", true)
			return nil
		}
		return m.initSyncCmd()
	case syncActNow:
		if !m.syncStatus.Configured {
			m.setNotice("先配置仓库地址", true)
			return nil
		}
		m.syncBusy = true
		if m.isDaemonClient() {
			return m.daemonSyncActionCmd("now", daemonSyncActionInput{Action: "now"}, false)
		}
		m.syncMgr.SyncNow()
	case syncActConflicts:
		return m.loadConflictsCmd()
	case syncActMode:
		next, ok := syncpkg.ToggleRemoteScheme(m.syncStatus.Remote)
		if !ok {
			m.syncEdit = "remote"
			m.syncInput = m.syncStatus.Remote
			m.setNotice("当前地址无法自动转换，请手动填写 SSH 或 HTTPS 地址", true)
			return nil
		}
		if m.isDaemonClient() {
			return m.daemonSyncActionCmd("mode", daemonSyncActionInput{Action: "mode"}, true)
		}
		mgr := m.syncMgr
		branch := m.syncStatus.Branch
		auto := m.syncStatus.Auto
		return func() tea.Msg {
			err := mgr.Client().Configure(next, branch, auto)
			return syncResultMsg{kind: "mode", err: err}
		}
	case syncActTest:
		return m.testSyncConnectionCmd()
	case syncActDiscard:
		return m.discardSyncConflictCmd()
	case syncActRotate:
		if m.syncPass == "" {
			m.focusSyncAction(syncActPass)
			m.setNotice("先输入新口令", true)
			return nil
		}
		return m.rotateSyncCmd()
	case syncActForget:
		return m.forgetSyncKeyCmd()
	case syncActAuto:
		return m.toggleSyncAutoCmd()
	case syncActAccounts:
		return m.toggleSyncAccountsCmd()
	case syncActArchive:
		path := ""
		if m.isDaemonClient() {
			path = m.daemonSyncArchiveDir
		} else {
			path = m.syncMgr.Client().ArchiveDir()
		}
		if path == "" {
			m.setNotice("同步归档目录不可用", true)
			return nil
		}
		if err := openLocalFile(path); err != nil {
			m.setError(err)
		} else {
			m.setNotice("已打开归档目录："+path, false)
		}
	}
	return nil
}

// hasControlModifier 判断是否带 ctrl/alt/super；这些组合键不应写入文本框。
func hasControlModifier(key tea.Key) bool {
	return key.Mod.Contains(tea.ModCtrl) || key.Mod.Contains(tea.ModAlt) || key.Mod.Contains(tea.ModSuper)
}

// isEnterKey 同时接受主键盘与小键盘回车；Bubble Tea 把后者报成 KeyKpEnter。
func isEnterKey(key tea.Key) bool {
	return key.Code == tea.KeyEnter || key.Code == tea.KeyKpEnter
}

// syncNavigationKey 判断是否是可打印键位上的导航/返回/同步快捷键，
// 避免「直接打字进入编辑」把 j/k 或自定义的 b 抢走。
func (m *Model) syncNavigationKey(key tea.Key) bool {
	return m.match(keymap.Up, key) || m.match(keymap.Down, key) ||
		m.match(keymap.Back, key) || m.match(keymap.Sync, key)
}

// focusSyncAction 把光标移到指定动作行，让缺少的前置步骤可见。
func (m *Model) focusSyncAction(action string) {
	for i, row := range m.syncRows() {
		if row.action == action {
			m.syncCursor = i
			return
		}
	}
}

func (m *Model) commitSyncEdit() tea.Cmd {
	edit := m.syncEdit
	value := strings.TrimSpace(m.syncInput)
	switch edit {
	case "pass":
		// 口令按原样保存：不裁剪空格，也不在长度不足时退出编辑态，
		// 否则用户会以为「回车没反应」。
		raw := m.syncInput
		if len([]rune(raw)) < syncpkg.MinPassphraseRunes {
			m.setNotice(fmt.Sprintf("口令至少 %d 个字符，可继续输入", syncpkg.MinPassphraseRunes), true)
			return nil
		}
		m.syncPass = raw
		m.syncEdit = ""
		m.syncInput = ""
		m.setNotice("同步口令已输入（不会显示，提交后清除）", false)
		return nil
	case "token":
		m.syncEdit = ""
		m.syncInput = ""
		if m.isDaemonClient() {
			return m.daemonSyncActionCmd("token", daemonSyncActionInput{
				Action: "token",
				Token:  value,
			}, true)
		}
		mgr := m.syncMgr
		return func() tea.Msg {
			err := mgr.Client().SetToken(value)
			return syncResultMsg{kind: "token", err: err}
		}
	case "remote", "branch":
		if edit == "remote" && value == "" {
			m.setNotice("仓库地址不能为空，可继续输入或 esc 取消", true)
			return nil
		}
		remote, branch := m.syncStatus.Remote, m.syncStatus.Branch
		if edit == "remote" {
			remote = value
		} else {
			branch = value
		}
		if remote == "" {
			m.setNotice("仓库地址不能为空", true)
			return nil
		}
		m.syncEdit = ""
		m.syncInput = ""
		if m.isDaemonClient() {
			return m.daemonSyncActionCmd("configure", daemonSyncActionInput{
				Action: "configure",
				Remote: remote,
				Branch: branch,
				Auto:   m.syncStatus.Auto,
			}, true)
		}
		mgr := m.syncMgr
		return func() tea.Msg {
			err := mgr.Client().Configure(remote, branch, mgr.Status().Auto)
			return syncResultMsg{kind: "configure", err: err}
		}
	}
	m.syncEdit = ""
	m.syncInput = ""
	return nil
}

func (m *Model) initSyncCmd() tea.Cmd {
	if !m.syncAck {
		m.setNotice("先确认「歌单会以明文推送」提示", true)
		return nil
	}
	if m.syncStatus.Remote == "" {
		m.setNotice("先填写仓库地址", true)
		return nil
	}
	if m.syncStatus.SyncAccounts && m.syncPass == "" {
		m.setNotice("先输入同步口令", true)
		return nil
	}
	remote := m.syncStatus.Remote
	branch := m.syncStatus.Branch
	auto := m.syncStatus.Auto
	pass := m.syncPass
	m.syncPass = ""
	m.syncBusy = true
	if m.isDaemonClient() {
		return m.daemonSyncActionCmd("init", daemonSyncActionInput{
			Action:     "init",
			Remote:     remote,
			Branch:     branch,
			Auto:       auto,
			Passphrase: pass,
		}, false)
	}
	mgr := m.syncMgr
	return func() tea.Msg {
		out, err := mgr.Client().Init(context.Background(), remote, branch, auto, pass)
		return syncResultMsg{kind: "init", joined: out.Joined, reusedKey: out.ReusedKey, result: out.Synced, err: err}
	}
}

func (m *Model) rotateSyncCmd() tea.Cmd {
	if m.syncPass == "" {
		m.setNotice("先输入新口令", true)
		return nil
	}
	pass := m.syncPass
	m.syncPass = ""
	m.syncBusy = true
	if m.isDaemonClient() {
		return m.daemonSyncActionCmd("rotate", daemonSyncActionInput{
			Action:     "rotate",
			Passphrase: pass,
		}, false)
	}
	mgr := m.syncMgr
	return func() tea.Msg {
		res, err := mgr.Client().SetPassphrase(context.Background(), pass)
		return syncResultMsg{kind: "rotate", result: res, err: err}
	}
}

func (m *Model) forgetSyncKeyCmd() tea.Cmd {
	if m.isDaemonClient() {
		return m.daemonSyncActionCmd("forget", daemonSyncActionInput{Action: "forget"}, true)
	}
	mgr := m.syncMgr
	return func() tea.Msg {
		err := mgr.Client().ForgetKey()
		return syncResultMsg{kind: "forget", err: err}
	}
}

func (m *Model) toggleSyncAutoCmd() tea.Cmd {
	auto := !m.syncStatus.Auto
	if m.isDaemonClient() {
		return m.daemonSyncActionCmd("auto", daemonSyncActionInput{
			Action: "auto",
			Auto:   auto,
		}, true)
	}
	mgr := m.syncMgr
	return func() tea.Msg {
		err := mgr.Client().SetAuto(auto)
		return syncResultMsg{kind: "auto", err: err}
	}
}

func (m *Model) toggleSyncAccountsCmd() tea.Cmd {
	enabled := !m.syncStatus.SyncAccounts
	m.syncPass, m.syncInput = "", ""
	if m.isDaemonClient() {
		return m.daemonSyncActionCmd("accounts", daemonSyncActionInput{
			Action:   "accounts",
			Accounts: enabled,
		}, true)
	}
	mgr := m.syncMgr
	return func() tea.Msg {
		err := mgr.Client().SetSyncAccounts(enabled)
		return syncResultMsg{kind: "accounts", err: err}
	}
}

func (m *Model) syncStatusCmd() tea.Cmd {
	if m.isDaemonClient() {
		return m.daemonSyncStatusCmd()
	}
	mgr := m.syncMgr
	if mgr == nil {
		return nil
	}
	return func() tea.Msg {
		localOnly, localAnnotations := m.service().LocalOnlyCounts()
		return syncStatusMsg{status: mgr.Status(), localOnly: localOnly, localAnnotation: localAnnotations}
	}
}

func (m *Model) testSyncConnectionCmd() tea.Cmd {
	if m.isDaemonClient() {
		m.syncBusy = true
		return m.daemonSyncActionCmd("test", daemonSyncActionInput{Action: "probe"}, false)
	}
	mgr := m.syncMgr
	return func() tea.Msg {
		joined, err := mgr.Client().Probe(context.Background())
		return syncResultMsg{kind: "test", joined: joined, err: err}
	}
}

func (m *Model) discardSyncConflictCmd() tea.Cmd {
	txid := m.syncStatus.ConflictTx
	if txid == "" {
		m.setNotice("没有待处理的冲突", false)
		return nil
	}
	m.syncBusy = true
	if m.isDaemonClient() {
		return m.daemonSyncActionCmd("discard", daemonSyncActionInput{
			Action: "discard",
			TxID:   txid,
		}, false)
	}
	mgr := m.syncMgr
	return func() tea.Msg {
		if err := mgr.Client().DiscardConflict(context.Background(), txid); err != nil {
			return syncResultMsg{kind: "discard", err: err}
		}
		mgr.SyncNow()
		return syncResultMsg{kind: "discard"}
	}
}

// handleSyncResult 处理初始化、改口令、解冲突等长操作的结果。
func (m *Model) handleSyncResult(msg syncResultMsg) (tea.Model, tea.Cmd) {
	m.syncBusy = false
	var cmds []tea.Cmd
	if msg.err != nil {
		m.setError(msg.err)
		if errors.Is(msg.err, syncpkg.ErrConflict) {
			m.setWarn("有冲突待处理，打开同步页选择")
		}
		return m, tea.Batch(append(cmds, m.syncStatusCmd())...)
	}
	switch msg.kind {
	case "init":
		if msg.joined {
			m.setNotice("已加入同步仓库", false)
		} else if msg.reusedKey {
			m.setNotice("已创建同步仓库并复用本机密钥", false)
		} else {
			m.setNotice("已创建同步仓库并推送", false)
		}
		if len(msg.result.AccountsApplied) > 0 {
			cmds = append(cmds, m.applySessionsCmd())
		}
		if msg.result.KeymapUpdated {
			m.reloadKeymap()
		}
		cmds = append(cmds, m.loadPlaylistsCmd())
		m.syncAck = true
	case "resolve":
		m.view = viewSync
		m.syncConflicts = syncpkg.ConflictIndex{}
		m.syncChoices = map[string]syncpkg.Choice{}
		m.setNotice("冲突已解决并推送", false)
		cmds = append(cmds, m.loadPlaylistsCmd())
		if len(msg.result.AccountsApplied) > 0 {
			cmds = append(cmds, m.applySessionsCmd())
		}
		if msg.result.KeymapUpdated {
			m.reloadKeymap()
		}
	case "configure":
		m.setNotice("仓库配置已保存；换了仓库请重新初始化/加入", false)
	case "mode":
		m.setNotice("连接方式已切换；密钥与登录态保持不变", false)
	case "test":
		if msg.joined {
			m.setNotice("连接成功：远端已有同步数据，可加入仓库", false)
		} else {
			m.setNotice("连接成功：远端为空，可初始化", false)
		}
	case "discard":
		m.syncConflicts = syncpkg.ConflictIndex{}
		m.syncChoices = map[string]syncpkg.Choice{}
		m.view = viewSync
		m.setNotice("已放弃本轮冲突，正在重新拉取", false)
	case "token":
		m.setNotice("HTTPS 令牌已更新", false)
	case "forget":
		m.setNotice("已删除本机同步密钥", false)
	case "auto":
		m.setNotice("自动同步开关已更新", false)
	case "accounts":
		m.syncStatus = m.syncMgr.Status()
		m.focusSyncAction(syncActAccounts)
		if m.syncStatus.SyncAccounts {
			m.setNotice("已开启登录态同步；无可用密钥时请输入口令并初始化 / 加入", false)
		} else {
			m.setNotice("已关闭登录态同步；歌单等数据继续同步", false)
		}
	case "rotate":
		m.setNotice("口令已更换；其他设备需要重新输入", false)
		if len(msg.result.AccountsApplied) > 0 {
			cmds = append(cmds, m.applySessionsCmd())
		}
		cmds = append(cmds, m.loadPlaylistsCmd())
	}
	for _, warning := range msg.result.Warnings {
		m.setWarn(warning)
		break
	}
	cmds = append(cmds, m.syncStatusCmd())
	return m, tea.Batch(cmds...)
}

// handleSyncEvent 把后台事件折进界面状态。
func (m *Model) handleSyncEvent(ev syncpkg.Event) (tea.Model, tea.Cmd) {
	m.syncStatus = ev.Status
	cmds := []tea.Cmd{waitSyncCmd(m.syncMgr)}
	switch ev.Kind {
	case syncpkg.EventStarted:
		m.syncBusy = true
	case syncpkg.EventApplied, syncpkg.EventKeyIssue:
		m.syncBusy = false
		if len(ev.Result.AccountsApplied) > 0 {
			cmds = append(cmds, m.applySessionsCmd())
		}
		if ev.Result.KeymapUpdated {
			m.reloadKeymap()
		}
		cmds = append(cmds, m.loadPlaylistsCmd())
		for _, warning := range ev.Result.Warnings {
			m.setWarn(warning)
			break
		}
		if ev.Kind == syncpkg.EventKeyIssue && ev.Result.KeyIssue != nil {
			m.setWarn("同步跳过登录态：" + ev.Result.KeyIssue.Error())
		}
	case syncpkg.EventConflict:
		m.syncBusy = false
		m.setWarn(fmt.Sprintf("同步有 %d 个冲突待处理", ev.Status.Conflicts))
	case syncpkg.EventError:
		m.syncBusy = false
		if ev.Err != nil {
			m.setError(ev.Err)
		}
	case syncpkg.EventStatus:
	}
	return m, tea.Batch(cmds...)
}

func (m *Model) applySessionsCmd() tea.Cmd {
	if m.isDaemonClient() {
		return tea.Batch(m.daemonFetchSourcesCmd(), m.loadUsersCmd())
	}
	svc := m.service()
	return func() tea.Msg {
		return sessionsAppliedMsg{sources: svc.ApplyStoredSessions()}
	}
}

// reloadKeymap 在同步导入新键位后立即重载；失败时保留旧键位。
func (m *Model) reloadKeymap() {
	path, err := config.KeymapPath()
	if err != nil {
		return
	}
	km, warnings, err := keymap.LoadWithWarnings(path)
	if err != nil || km == nil {
		m.setWarn("同步的快捷键配置无效，继续使用旧键位")
		return
	}
	m.keys = km
	if len(warnings) > 0 {
		m.setWarn("快捷键配置部分降级：" + strings.Join(warnings, "；"))
	}
}

// syncStatusText 返回状态行右侧的同步摘要；未配置时不占位。
func (m *Model) syncStatusText() string {
	if !m.syncAvailable() {
		return ""
	}
	status := m.syncStatus
	if !status.Configured && status.ConflictTx == "" && status.LastError == "" {
		return ""
	}
	if m.syncBusy {
		return "同步中…"
	}
	return status.Summary()
}

// syncStatusLineVisible 判断右下角状态是否真的渲染出来了（被提示/载入覆盖时不可点击）。
func (m *Model) syncStatusLineVisible() bool {
	return m.syncStatusText() != "" && m.note.text == "" && !m.songsBusy && !m.searchBusy
}

// notifySyncIfChanged 用一个进程内计数器观察歌单/登录态变化，
// 变化后交给 Manager 做 debounce 推送。
func (m *Model) notifySyncIfChanged() {
	if m.isDaemonClient() || m.syncMgr == nil {
		return
	}
	rev := app.LibraryRevision()
	if m.syncRev == 0 {
		m.syncRev = rev
		return
	}
	if rev == m.syncRev {
		return
	}
	m.syncRev = rev
	m.syncMgr.NotifyChange()
}
