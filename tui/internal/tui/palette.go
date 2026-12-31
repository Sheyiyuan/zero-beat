package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

type paletteMode int

const (
	paletteCommands paletteMode = iota
	paletteName
)

type paletteAction string

const (
	palBlank                paletteAction = "blank"
	palLocalOnly            paletteAction = "local-only"
	palAddFolder            paletteAction = "add-folder"
	palRescanFolder         paletteAction = "rescan-folder"
	palSetFolderRoot        paletteAction = "set-folder-root"
	palImport               paletteAction = "import"
	palMix                  paletteAction = "mix"
	palNewMix               paletteAction = "new-mix"
	palEditMix              paletteAction = "edit-mix"
	palUnlock               paletteAction = "unlock"
	palAddCurrent           paletteAction = "add-current"
	palRestart              paletteAction = "restart"
	palLocalFirst           paletteAction = "local-first"
	palAutoGain             paletteAction = "auto-gain"
	palDesktopNotifications paletteAction = "desktop-notifications"
	palNotifySound          paletteAction = "notify-sound"
	palNotifyPetBubble      paletteAction = "notify-pet-bubble"
	palNotifyMusicCard      paletteAction = "notify-music-card"
	palAbout                paletteAction = "about"
	palSync                 paletteAction = "sync"
	palBrowseLink           paletteAction = "browse-link"
	palProfiles             paletteAction = "profiles"
	palSelectedProfiles     paletteAction = "selected-profiles"
	palComments             paletteAction = "comments"
	palRelated              paletteAction = "related"
	palEditAlias            paletteAction = "edit-alias"
	palOpenSource           paletteAction = "open-source"
	palVideoParts           paletteAction = "video-parts"
	palManagePlaylist       paletteAction = "manage-playlist"
	palDiscover             paletteAction = "discover"
	palHistory              paletteAction = "history"
	palTagsFilter           paletteAction = "tags-filter"
	palTrackTags            paletteAction = "track-tags"
	palLikeTrack            paletteAction = "like-track"
	palFMTrash              paletteAction = "fm-trash"
	palStartFM              paletteAction = "start-fm"
)

type paletteItem struct {
	action    paletteAction
	label     string
	desc      string
	browseRef *source.BrowseRef
	navIdx    int
	hasNav    bool
}

type paletteState struct {
	mode   paletteMode
	input  string
	idx    int
	action paletteAction
}

func (m *Model) openPalette() {
	m.palette = &paletteState{mode: paletteCommands}
}

func (m *Model) paletteItems() []paletteItem {
	localState := "开启"
	if !m.localFirst {
		localState = "关闭"
	}
	autoLabel := "自动响度均衡：关闭"
	autoDesc := "按 -16 LUFS 目标自动拉平曲目响度"
	if m.autoGain {
		autoLabel = "自动响度均衡：开启"
	}
	if !m.autoGainSupported() {
		autoLabel = "自动响度均衡：不可用"
		autoDesc = "当前 ffmpeg 缺少 loudnorm 滤镜"
	}
	items := []paletteItem{
		{action: palBlank, label: "新建本地歌单", desc: "创建参与同步的歌单"},
		{action: palLocalOnly, label: "新建仅本机歌单", desc: "不进同步仓库，只在本机存在"},
		{action: palAddFolder, label: "添加本地文件夹", desc: "目录即只读歌单，只扫描当前层"},
		{action: palMix, label: "新建混合歌单", desc: "引用多个歌单，自己加歌不影响源歌单"},
		{action: palAddCurrent, label: "将正在播放加入歌单", desc: "选择本地、混合或同源云端歌单"},
		{action: palLocalFirst, label: "本地优先：" + localState, desc: "已下载歌曲优先播放本地文件"},
		{action: palAutoGain, label: autoLabel, desc: autoDesc},
		{action: palAbout, label: "关于 zero-beat", desc: "版本、许可证与项目地址"},
		{action: palProfiles, label: "当前播放的作者主页", desc: "多位作者先选择，只有一位直接进入"},
		{action: palSelectedProfiles, label: "选中歌曲的歌手 / 用户主页", desc: "浏览选中歌曲的关联主页、分 P 或合集"},
		{action: palEditAlias, label: "设置歌名别名", desc: "为选中或当前播放曲目设置/清除自定义歌名"},
		{action: palTagsFilter, label: "标签筛选", desc: "按标签、能量等级与纯音乐筛选曲库（ctrl+t / #）"},
		{action: palTrackTags, label: "查看当前曲目标签与摘要", desc: "查看选中或正在播放曲目的标签、摘要与属性"},
		{action: palHistory, label: "打开播放记录与听歌统计", desc: "切到曲库「最近播放」，查看播放流水、操作时间线与听歌统计"},
		{action: palBrowseLink, label: "打开主页 / 电台 / 合集链接", desc: "粘贴已注册音源的曲目、歌手主页、电台或合集链接"},
	}
	if m.current != nil {
		items = append(items, paletteItem{action: palRestart, label: "从头播放当前曲目", desc: "回到曲目或片段起点，保持播放或暂停状态"})
	}
	if song, ok := m.selectedContentSong(); ok {
		if m.supportsContent(song, contentComments) {
			items = append(items, paletteItem{action: palComments, label: "选中曲目的评论区", desc: "浏览并翻页"})
		}
		if m.supportsContent(song, contentRelated) {
			items = append(items, paletteItem{action: palRelated, label: "选中曲目的相关推荐", desc: "播放、加入队列或歌单"})
		}
	}
	if song, ok := m.actionSong(); ok {
		if m.canOpenVideoParts(song) {
			items = append(items, paletteItem{action: palVideoParts, label: m.videoPartsLabel(song), desc: "浏览并播放该曲目的全部分集"})
		}
		if m.canOpenInSource(song) {
			items = append(items, paletteItem{action: palOpenSource, label: "在来源打开", desc: "在浏览器打开来源页面，或在文件管理器定位本地文件"})
		}
	}
	for _, root := range m.allBrowseRoots() {
		desc := strings.TrimSpace(root.Subtitle)
		if desc == "" {
			desc = "浏览公开内容"
		}
		ref := root.Ref
		items = append(items, paletteItem{
			action:    paletteAction("browse-root:" + ref.String()),
			label:     root.Title,
			desc:      desc,
			browseRef: &ref,
		})
	}
	for _, info := range m.allSourceInfos() {
		if m.sourceSupportsBrowse(info.ID) {
			if u, logged := m.userFor(info.ID); logged && u.ID != "" {
				items = append(items, paletteItem{
					action: paletteAction("browse-user:" + string(info.ID)),
					label:  info.Name + " · 我的主页",
					desc:   "公开内容",
				})
			}
		}
		if !info.CapsMask.Has(source.CapRemotePlaylists) {
			continue
		}
		items = append(items, paletteItem{
			action: paletteAction("import:" + string(info.ID)),
			label:  "同步 " + info.Name + " 歌单/收藏夹",
			desc:   "按需加入并保持同步",
		})
	}

	items = append(items, m.speedCloudPaletteItems()...)
	notifyToggleLabel := func(name string, on bool) string {
		if on {
			return name + "：已开启（点击关闭）"
		}
		return name + "：已关闭（点击开启）"
	}
	items = append(items,
		paletteItem{action: palDesktopNotifications, label: notifyToggleLabel("桌面通知", m.desktopNotifications), desc: "切歌与播放失败时发送系统桌面通知"},
		paletteItem{action: palNotifySound, label: notifyToggleLabel("通知提示音", m.notifySound), desc: "系统桌面通知是否播放提示音（默认静音）"},
		paletteItem{action: palNotifyPetBubble, label: notifyToggleLabel("桌宠切歌气泡", m.notifyPetBubble), desc: "切歌时在桌宠气泡展示当前曲目"},
		paletteItem{action: palNotifyMusicCard, label: notifyToggleLabel("桌宠音乐卡片", m.notifyMusicCard), desc: "切歌时展示桌宠音乐卡片与封面"},
	)
	if m.firstFMSource() != "" {
		items = append(items, paletteItem{action: palStartFM, label: "开启私人漫游 FM", desc: "按口味持续推荐并自动续播"})
	}
	if m.current != nil {
		like, trash := m.feedbackCapabilities(*m.current)
		if like {
			items = append(items, paletteItem{action: palLikeTrack, label: "红心喜欢 / 取消红心当前曲目", desc: "切换当前曲目的红心喜欢状态（" + m.firstKey(keymap.LikeTrack) + "）"})
		}
		if trash {
			items = append(items, paletteItem{action: palFMTrash, label: "私人漫游：不喜欢并跳过", desc: "将当前曲目标记为不喜欢并切到下一首（" + m.firstKey(keymap.FMTrash) + "）"})
		}
	}

	if m.view == viewLibrary {
		if p, ok := m.currentPlaylist(); ok {
			items = append(items, paletteItem{
				action: palManagePlaylist,
				label:  "管理当前歌单曲目与分 P（含隐藏）",
				desc:   "切换歌单管理树视图，展开多 P 目录与本地隐藏/解锁（不回源）",
			})
			switch p.Kind {
			case "remote":
				if !app.IsDailyPlaylist(p) {
					items = append(items, paletteItem{action: palUnlock, label: "解锁当前同步歌单", desc: "保留曲目，断开远端同步"})
				}
			case "mixin":
				items = append(items, paletteItem{action: palEditMix, label: "编辑当前混合歌单", desc: "增删引用的歌单"})
			case "folder":
				items = append(items,
					paletteItem{action: palRescanFolder, label: "重新扫描当前文件夹", desc: "磁盘变化后手动刷新"},
					paletteItem{action: palSetFolderRoot, label: "更换当前文件夹", desc: "换一个目录并重新扫描"})
			}
		}
	}
	for i, nav := range m.activeNavPages() {
		act := nav.palAction
		if act == "" {
			act = paletteAction("nav:" + nav.name)
		}
		label := nav.palLabel
		if label == "" {
			label = "前往 · " + nav.name
		}
		items = append(items, paletteItem{
			action: act,
			label:  label,
			desc:   nav.palDesc,
			navIdx: i,
			hasNav: true,
		})
	}
	return items
}

func (m *Model) filteredPaletteItems() []paletteItem {
	items := m.paletteItems()
	q := strings.ToLower(strings.TrimSpace(m.palette.input))
	if q == "" {
		return items
	}
	out := make([]paletteItem, 0, len(items))
	for _, item := range items {
		if strings.Contains(strings.ToLower(item.label+" "+item.desc), q) {
			out = append(out, item)
		}
	}
	return out
}

func (m *Model) handlePaletteKey(key tea.Key) (tea.Model, tea.Cmd) {
	p := m.palette
	if p == nil {
		return m, nil
	}
	if isCtrl(key, 'c') {
		m.shutdown()
		return m, tea.Quit
	}
	switch key.Code {
	case tea.KeyEscape:
		if p.mode == paletteName {
			p.mode = paletteCommands
			p.input = ""
			p.idx = 0
			return m, nil
		}
		m.palette = nil
		return m, nil
	case tea.KeyEnter:
		if p.mode == paletteName {
			return m, m.commitPaletteName()
		}
		return m, m.commitPaletteSelection()
	case tea.KeyUp:
		if p.mode == paletteCommands {
			items := m.filteredPaletteItems()
			if len(items) > 0 {
				p.idx = (p.idx + len(items) - 1) % len(items)
			}
		}
		return m, nil
	case tea.KeyDown:
		if p.mode == paletteCommands {
			items := m.filteredPaletteItems()
			if len(items) > 0 {
				p.idx = (p.idx + 1) % len(items)
			}
		}
		return m, nil
	case tea.KeyBackspace:
		if r := []rune(p.input); len(r) > 0 {
			p.input = string(r[:len(r)-1])
		}
		p.idx = 0
		return m, nil
	}
	if isCtrl(key, 'u') {
		p.input = ""
		p.idx = 0
		return m, nil
	}
	if key.Text != "" && key.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) == 0 {
		p.input += key.Text
		p.idx = 0
	}
	return m, nil
}

func (m *Model) scrollPalette(dir int) {
	if m.palette == nil || m.palette.mode != paletteCommands {
		return
	}
	items := m.filteredPaletteItems()
	if len(items) == 0 {
		return
	}
	m.palette.idx = clampInt(m.palette.idx+dir, 0, len(items)-1)
}

func (m *Model) commitPaletteSelection() tea.Cmd {
	p := m.palette
	if p == nil || p.mode != paletteCommands {
		return nil
	}
	items := m.filteredPaletteItems()
	if len(items) == 0 {
		return nil
	}
	p.idx = clampInt(p.idx, 0, len(items)-1)
	chosen := items[p.idx]
	if chosen.browseRef != nil {
		m.palette = nil
		return m.openBrowse(*chosen.browseRef)
	}
	if chosen.hasNav && chosen.action != palDiscover && chosen.action != palSync {
		m.palette = nil
		_, cmd := m.openPage(chosen.navIdx)
		return cmd
	}
	return m.runPaletteAction(chosen.action)
}

func (m *Model) runPaletteAction(action paletteAction) tea.Cmd {
	m.palette = nil
	if cmd, ok := m.browsePaletteAction(action); ok {
		return cmd
	}
	if cmd, ok := m.runSpeedCloudPaletteAction(action); ok {
		return cmd
	}
	if strings.HasPrefix(string(action), string(palImport)+":") {
		return m.openFolders(source.ID(strings.TrimPrefix(string(action), string(palImport)+":")))
	}
	switch action {
	case palDiscover:
		return m.openBrowseRoots()
	case palProfiles:
		return m.openCurrentProfiles()
	case palSelectedProfiles:
		return m.openSelectedProfiles()
	case palComments:
		return m.openSelectedContent(contentComments)
	case palRelated:
		return m.openSelectedContent(contentRelated)
	case palEditAlias:
		if song, ok := m.actionSong(); ok {
			return m.openAliasEditor(song)
		}
		m.setNotice("当前页面没有选中的歌曲", true)
		return nil
	case palOpenSource:
		if song, ok := m.actionSong(); ok {
			return m.openInSource(song)
		}
		m.setNotice("当前页面没有可打开的歌曲", true)
		return nil
	case palVideoParts:
		if song, ok := m.actionSong(); ok {
			return m.openVideoParts(song)
		}
		m.setNotice("当前页面没有选中的曲目", true)
		return nil
	case palManagePlaylist:
		return m.togglePlaylistManage()
	case palHistory:
		return m.openHistoryView(historyTabRecent)
	case palTagsFilter:
		return m.openTagsFilter(m.view == viewSearch && m.searchMode == searchLocalPlaylist)
	case palTrackTags:
		return m.openActionTrackTags()
	case palStartFM:
		return m.startPersonalFMIn("", false)
	case palLikeTrack:
		if m.current == nil {
			m.setNotice("当前没有正在播放的歌曲", true)
			return nil
		}
		return m.toggleLikeSong(*m.current)
	case palFMTrash:
		if m.current == nil {
			m.setNotice("当前没有正在播放的歌曲", true)
			return nil
		}
		return m.trashFMSong(m.current, true)
	case palBrowseLink, palBlank, palLocalOnly, palAddFolder, palSetFolderRoot:
		m.palette = &paletteState{mode: paletteName, action: action}
		return nil
	case palMix:
		return m.openMixEditor("")
	case palEditMix:
		if p, ok := m.currentPlaylist(); ok {
			return m.openMixEditor(p.ID)
		}
		return nil
	case palUnlock:
		if p, ok := m.currentPlaylist(); ok && p.Kind == "remote" {
			m.beginPrompt(promptUnlockPlaylist)
		}
		return nil
	case palRescanFolder:
		if p, ok := m.currentPlaylist(); ok && p.Kind == "folder" {
			return m.rescanFolderCmd(p.ID)
		}
		return nil
	case palAddCurrent:
		if m.current == nil {
			m.setNotice("当前没有正在播放的歌曲", true)
			return nil
		}
		return m.openAddSongPicker(*m.current)
	case palRestart:
		return m.restartCurrentTrack()
	case palLocalFirst:
		if m.isDaemonClient() {
			next := !m.localFirst
			state := "关闭"
			if next {
				state = "开启"
			}
			return m.daemonSetSetting("local_first", next, "本地优先已"+state+"（下一首生效）")
		}
		m.localFirst = !m.localFirst
		m.service().SaveLocalFirst(m.localFirst)
		state := "关闭"
		if m.localFirst {
			state = "开启"
		}
		m.setNotice("本地优先已"+state+"（下一首生效）", false)
		return nil
	case palAutoGain:
		return m.toggleAutoGain()
	case palDesktopNotifications:
		return m.toggleDesktopNotifications()
	case palNotifySound:
		return m.toggleNotifySound()
	case palNotifyPetBubble:
		return m.toggleNotifyPetBubble()
	case palNotifyMusicCard:
		return m.toggleNotifyMusicCard()
	case palAbout:
		m.aboutPopup = true
		return nil
	case palSync:
		return m.openSyncPage()
	}
	return nil
}

func (m *Model) commitPaletteName() tea.Cmd {
	if m.palette == nil || (!m.isDaemonClient() && m.store == nil && m.palette.action != palBrowseLink) {
		m.palette = nil
		return nil
	}
	title := strings.TrimSpace(m.palette.input)
	action := m.palette.action
	m.palette = nil
	if title == "" {
		if action == palBrowseLink {
			m.setNotice("主页 / 电台链接不能为空", true)
		} else if action == palAddFolder {
			m.setNotice("路径不能为空", true)
		} else {
			m.setNotice("歌单名不能为空", true)
		}
		return nil
	}
	switch action {
	case palBrowseLink:
		if cmd, matched := m.openLink(title); matched {
			return cmd
		}
		if m.isDaemonClient() {
			return m.daemonOpenLinkCmd(title, true)
		}
		ref, err := m.sources.ParseBrowseTarget(title)
		if err != nil {
			m.setError(err)
			return nil
		}
		return m.openBrowse(ref)
	case palAddFolder:
		m.pendingPlaylistID = ""
		return m.addFolderCmd(title)
	case palSetFolderRoot:
		if p, ok := m.currentPlaylist(); ok && p.Kind == "folder" {
			return m.setFolderRootCmd(p.ID, title)
		}
		return nil
	case palLocalOnly:
		if m.isDaemonClient() {
			return m.daemonCreatePlaylistCmd(title, "local", true, nil, nil, true)
		}
		p, err := m.service().CreateLocalOnlyPlaylist(title)
		if err != nil {
			m.setError(err)
			return nil
		}
		m.pendingPlaylistID = p.ID
		m.switchView(viewLibrary)
		m.setNotice("已新建仅本机歌单："+p.Title, false)
		return m.loadLocalPlaylistsCmd()
	case palBlank:
		if m.isDaemonClient() {
			return m.daemonCreatePlaylistCmd(title, "local", false, nil, nil, true)
		}
		p, err := m.service().CreatePlaylist(title)
		if err != nil {
			m.setError(err)
			return nil
		}
		m.pendingPlaylistID = p.ID
		m.switchView(viewLibrary)
		m.setNotice("已新建本地歌单："+p.Title, false)
		return m.loadLocalPlaylistsCmd()
	case palNewMix:
		if m.mix == nil {
			m.setNotice("混合歌单编辑状态已丢失", true)
			return nil
		}
		refs := m.mixSelectedIDs()
		if len(refs) == 0 {
			m.setNotice("至少选择一个要引用的歌单", true)
			return nil
		}
		if m.isDaemonClient() {
			return m.daemonCreatePlaylistCmd(title, "mixin", false, refs, nil, true)
		}
		p, err := m.service().CreateMixin(title, refs)
		if err != nil {
			m.setError(err)
			return nil
		}
		m.pendingPlaylistID = p.ID
		m.switchView(viewLibrary)
		m.setNotice("已新建混合歌单："+p.Title, false)
		return m.loadLocalPlaylistsCmd()
	}
	return nil
}

func (m *Model) paletteMaxVisible() int {
	maxRows := m.height - 6
	if maxRows < 4 {
		maxRows = 4
	}
	if maxRows > 18 {
		maxRows = 18
	}
	return maxRows
}

func (m *Model) paletteWindow(total int) (int, int) {
	if total <= 0 {
		return 0, 0
	}
	idx := 0
	if m.palette != nil {
		idx = clampInt(m.palette.idx, 0, total-1)
	}
	return windowRange(total, idx, m.paletteMaxVisible())
}

func (m *Model) paletteLines() []string {
	p := m.palette
	if p == nil {
		return nil
	}
	width := m.width - 6
	if width > 64 {
		width = 64
	}
	if width < 24 {
		width = max(16, m.width-2)
	}
	inner := width - 2

	title := "命令"
	if p.mode == paletteName {
		title = "歌单名称"
		switch p.action {
		case palBrowseLink:
			title = "主页 / 电台链接或类型:ID"
		case palNewMix:
			title = "混合歌单名称"
		case palLocalOnly:
			title = "仅本机歌单名称"
		case palAddFolder:
			title = "本地文件夹路径"
		case palSetFolderRoot:
			title = "新文件夹路径"
		}
	}
	out := []string{boxTop(title, width)}
	input := "> " + p.input + "▏"
	out = append(out, boxLine(input, inner))
	if p.mode == paletteName {
		hint := "enter 创建 · esc 返回"
		if p.action == palBrowseLink {
			hint = "enter 打开 · esc 返回"
		}
		out = append(out, boxLine(st.dim.Render(hint), inner))
	} else {
		items := m.filteredPaletteItems()
		if len(items) == 0 {
			out = append(out, boxLine(st.dim.Render("没有匹配的命令"), inner))
		} else {
			if p.idx >= len(items) {
				p.idx = max(0, len(items)-1)
			}
			start, end := m.paletteWindow(len(items))
			for i := start; i < end; i++ {
				item := items[i]
				line := "▸ " + item.label
				if item.desc != "" {
					line += "  " + st.dim.Render(item.desc)
				}
				if i == p.idx {
					out = append(out, boxLine(st.selected.Render(padRight(line, inner-1)), inner))
				} else {
					out = append(out, boxLine(line, inner))
				}
			}
		}
		out = append(out, boxLine(st.dim.Render("↑/↓ / 滚轮 选择 · enter / 点击 确认 · esc 关闭"), inner))
	}
	out = append(out, boxBottom(width))
	return out
}

func boxTop(title string, width int) string {
	label := " " + title + " "
	dashes := width - 2 - visWidth(label)
	if dashes < 0 {
		dashes = 0
	}
	return st.accent.Render("╭" + label + strings.Repeat("─", dashes) + "╮")
}

func boxBottom(width int) string {
	n := width - 2
	if n < 0 {
		n = 0
	}
	return st.accent.Render("╰" + strings.Repeat("─", n) + "╯")
}

func boxLine(content string, inner int) string {
	return st.accent.Render("│") + padRight(" "+content, inner) + st.accent.Render("│")
}

func (m *Model) overlayPalette(frame []string) []string {
	return overlayBox(frame, m.paletteLines(), m.width, m.height)
}

// overlayBoxBounds 返回居中浮层的矩形，定位规则与 overlayBox 完全一致；
// 鼠标点击用它判断「点在浮层内还是浮层外」。
func overlayBoxBounds(box []string, width, height int) (left, top, w, h int, ok bool) {
	if len(box) == 0 {
		return 0, 0, 0, 0, false
	}
	bw := 0
	for _, line := range box {
		if lw := visWidth(line); lw > bw {
			bw = lw
		}
	}
	if bw > width {
		bw = width
	}
	left = (width - bw) / 2
	top = (height - len(box)) / 2
	if left < 0 {
		left = 0
	}
	if top < 0 {
		top = 0
	}
	return left, top, bw, len(box), true
}

func overlayBox(frame []string, box []string, width, height int) []string {
	if len(box) == 0 || len(frame) == 0 {
		return frame
	}
	bw := 0
	for _, line := range box {
		if w := visWidth(line); w > bw {
			bw = w
		}
	}
	if bw > width {
		bw = width
	}
	left := (width - bw) / 2
	top := (height - len(box)) / 2
	if left < 0 {
		left = 0
	}
	if top < 0 {
		top = 0
	}
	return overlayBoxAt(frame, box, left, top, width, height)
}

// overlayBoxAt 在指定左上角覆盖一个等宽浮层。
func overlayBoxAt(frame []string, box []string, left, top, width, height int) []string {
	if len(box) == 0 || len(frame) == 0 {
		return frame
	}
	bw := 0
	for _, line := range box {
		if w := visWidth(line); w > bw {
			bw = w
		}
	}
	if bw > width {
		bw = width
	}
	for i, line := range box {
		y := top + i
		if y < 0 || y >= len(frame) {
			continue
		}
		base := padRight(frame[y], width)
		before := padRight(ansi.Cut(base, 0, left), left)
		after := ""
		if right := left + bw; right < width {
			remaining := width - right
			after = ansi.Cut(base, right, width)
			// A wide character crossing the edge must be hidden behind the box.
			for visWidth(after) > remaining {
				right++
				after = ansi.Cut(base, right, width)
			}
			after = padLeft(after, remaining)
		}
		frame[y] = before + padRight(line, bw) + after
	}
	return frame
}
