package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/audio"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

// isKey 判断按键是否为某个可打印字符。
func isKey(key tea.Key, s string) bool {
	if len(s) == 1 {
		return key.Text == s
	}
	return key.Keystroke() == s
}

// isCtrl 判断是否按下了 ctrl+某键。
func isCtrl(key tea.Key, r rune) bool {
	return key.Mod.Contains(tea.ModCtrl) && key.Code == r
}

func (m *Model) helpKeys(actions ...keymap.Action) string {
	parts := make([]string, 0, len(actions))
	for _, a := range actions {
		if label := m.keyLabel(a); label != "" {
			parts = append(parts, label)
		}
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, " / ")
}

func (m *Model) firstKey(a keymap.Action) string {
	var keys []string
	if m.keys == nil {
		keys = defaultKeys.Keys(a)
	} else {
		keys = m.keys.Keys(a)
	}
	if len(keys) == 0 {
		return "—"
	}
	return keys[0]
}

func joinKeys(parts ...string) string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if strings.TrimSpace(p) != "" && p != "—" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return "—"
	}
	return strings.Join(out, " / ")
}

// helpRow 是帮助页的一行：section 非空表示分节标题，否则为按键 + 说明。
type helpRow struct {
	section string
	keys    string
	desc    string
}

// helpLines 按给定正文宽度返回帮助内容，超宽说明自动换行；
// 由 renderHelp（整页）与 helpPopupLines（弹窗）按各自的宽度调用。
//
// 按键列宽按最长组合自适应（下限 12、上限 26），说明列至少保留 16 列；
// 窄终端放不下两列时改成「按键一行、说明缩进换行」的竖排，
// 保证任何宽度下都不会把文字截成省略号。
func (m *Model) helpLines(width int) []string {
	var rows []helpRow
	add := func(keys, desc string) {
		rows = append(rows, helpRow{keys: keys, desc: desc})
	}
	section := func(title string) {
		rows = append(rows, helpRow{section: title})
	}

	section("播放")
	add(joinKeys(m.helpKeys(keymap.PlaySelected), "enter"), "播放选中项（曲库/搜索/队列）")
	add(m.helpKeys(keymap.PlayPause), "暂停 / 继续；混合歌单内为勾选引用")
	add(joinKeys(m.helpKeys(keymap.Previous), m.helpKeys(keymap.Next)), "上一首 / 下一首")
	add(m.helpKeys(keymap.Restart), "从头播放当前曲目（有片段时回到片段起点，暂停时保持暂停）")
	add(joinKeys(m.helpKeys(keymap.SeekBack1), m.helpKeys(keymap.SeekBack5)), "快退 1 秒 / 5 秒")
	add(joinKeys(m.helpKeys(keymap.SeekFwd5), m.helpKeys(keymap.SeekFwd10)), "快进 5 秒 / 10 秒")
	add(m.helpKeys(keymap.EditClip), "编辑当前歌曲片段（{ / } 设起止，enter 保存）")
	add(joinKeys(m.helpKeys(keymap.VolumeDown), m.helpKeys(keymap.VolumeUp)), "音量 ∓5%")
	add(joinKeys(m.helpKeys(keymap.CompDown), m.helpKeys(keymap.CompUp)), "全局音量补偿 ∓1 dB")
	add(joinKeys(m.helpKeys(keymap.SongCompDown), m.helpKeys(keymap.SongCompUp)), "单曲音量补偿 ∓1 dB（叠加全局）")
	add(m.helpKeys(keymap.New), "命令面板 → 自动响度均衡（-16 LUFS）")
	add(joinKeys(m.helpKeys(keymap.Mode), m.helpKeys(keymap.Mute)), "播放模式 / 静音")
	add(joinKeys(m.helpKeys(keymap.Quality), m.helpKeys(keymap.Sleep)), "音质偏好 / 睡眠定时")
	add(m.helpKeys(keymap.LikeTrack), "红心喜欢 / 取消红心（网易云单曲；优先选中曲目，无选中时作用于当前播放）")
	add(m.helpKeys(keymap.FMTrash), "私人漫游：不喜欢并跳过（移出私人 FM 并切到下一首）")

	section("歌词")
	add(m.helpKeys(keymap.LyricsView), "打开歌词，↑/↓ 或滚轮移动焦点，enter 跳到该句")
	add("ctrl+t", "隐藏 / 显示歌词翻译")
	add(m.helpKeys(keymap.Select), "标记 / 取消标记当前句，可多选")
	add("Y", "按顺序复制标记的歌词，未标记时复制当前句，包含可见的译文")
	add("esc", "先取消标记，再回到播放行，最后返回曲库")
	add(joinKeys(m.helpKeys(keymap.OffsetDown), m.helpKeys(keymap.OffsetUp), m.helpKeys(keymap.OffsetReset)), "歌词偏移 0.5 秒 / 归零（任意视图；偏移随当前歌词来源）")
	add(m.helpKeys(keymap.BindLyrics), "歌词来源：绑定平台歌曲 / LRCLIB / 本地 LRC / 本机曲目，x 解除")

	section("浏览")
	navNames := make([]string, 0, len(m.activeNavPages()))
	for _, p := range m.activeNavPages() {
		navNames = append(navNames, p.name)
	}
	add("Tab / Shift+Tab", "正向 / 反向轮转视图（"+strings.Join(navNames, " → ")+"）；也可点页头页面名或用命令面板直达")
	add(joinKeys(m.helpKeys(keymap.Down), m.helpKeys(keymap.Up)), "上下移动")
	add(joinKeys(m.helpKeys(keymap.Top), m.helpKeys(keymap.Bottom)), "跳到列表顶部 / 底部")
	add(joinKeys(m.helpKeys(keymap.PageUp), m.helpKeys(keymap.PageDown)), "向上 / 向下翻页")
	add(joinKeys(m.helpKeys(keymap.Left), m.helpKeys(keymap.Right)), "切换歌单 / 歌曲操作焦点（曲库）")
	add(m.helpKeys(keymap.QueueView), "打开播放列表")
	add(m.helpKeys(keymap.New), "打开命令面板（直达各页面、新建本地/仅本机/混合歌单、添加本地文件夹、自动响度均衡、在来源打开、查看分 P、跨设备同步、关于）")
	add(m.helpKeys(keymap.EditAlias), "为选中或当前播放曲目设置 / 清除歌名别名")
	add(m.helpKeys(keymap.OpenSource), "在来源打开（B 站 / 网易云网页自动暂停播放，本地文件在文件管理器定位）")
	add(m.helpKeys(keymap.VideoParts), "查看 B 站视频全部分 P（曲库 / 队列 / 搜索 / 下载 / 歌词 / 发现 / 推荐通用；播中多 P 底栏徽标可点击切集）")
	add(m.helpKeys(keymap.ManagePlaylist), "切换当前歌单管理树视图（显示隐藏歌曲与多 P 目录树；space 隐藏/解锁，→/enter 展开，a 全解锁，1 仅留 P1，x 全隐藏，esc 退出）；在「最近播放」中一键切换子视图")
	add("[历] 最近播放", "曲库左侧内置入口（也可在命令面板直达）：支持最近播放（o 切去重/流水）、完整操作时间线（o 筛选全部/播放/队列/曲库信号）、听歌统计；s/ctrl+e/Z 或 1/2/3 切子视图，r 刷新")
	add("文件夹歌单", "只读：只扫描当前层，子文件夹不进入；r 重新扫描，R 改名，D 移除（不删音频）；仅本机歌单不进同步")
	add(m.helpKeys(keymap.Folders), "浏览并导入远端歌单")
	add(m.helpKeys(keymap.Downloads), "打开下载管理（播放/重新下载/取消/删除/查看缺失文件）")
	add(joinKeys(m.helpKeys(keymap.MixEdit), m.helpKeys(keymap.Unlock)), "编辑混合歌单引用 / 解锁同步歌单（歌单焦点）")
	add(m.helpKeys(keymap.MergePlaylist), "把当前歌单以引用混入混合歌单（曲库）")
	add(joinKeys(m.helpKeys(keymap.PlayNext), m.helpKeys(keymap.Enqueue)), "插到下一首播放 / 追加到队列末尾（歌曲焦点，多选时批量）")
	add(joinKeys(m.helpKeys(keymap.Select), m.helpKeys(keymap.SelectAll)), "标记/取消标记当前歌曲 · 全选/取消全选（歌曲焦点）；esc 取消选择")
	add(joinKeys(m.helpKeys(keymap.AddPlaylist), m.helpKeys(keymap.Remove)), "加入指定歌单（本地/混合/同源云端）/ 移除；多选时批量")
	add(joinKeys(m.helpKeys(keymap.Download), m.helpKeys(keymap.DownloadSelected)), "下载正在播放 / 下载选中（多选时批量；歌单焦点下载整个歌单）")
	add(joinKeys(m.helpKeys(keymap.QueueUp), m.helpKeys(keymap.QueueDown)), "队列内上移 / 下移")
	add(m.helpKeys(keymap.Delete), "清空队列；歌单焦点删除当前歌单（同步歌单只删本地副本）")
	add(joinKeys(m.helpKeys(keymap.Rename), m.helpKeys(keymap.Refresh)), "重命名歌单（歌单焦点）/ 刷新当前歌单（远端歌单会重新同步）")

	section("同步")
	add(m.helpKeys(keymap.Sync), "打开同步页；右下角同步状态也可点击")
	add("↑/↓ + enter", "选择操作；在地址/分支/口令/令牌行直接打字即可编辑")
	add("space", "勾选「歌单会以明文托管」；初始化前必须确认")
	add("同步口令", "至少 12 个字符；输入不回显，确认后显示「已输入」")
	add("连接方式", "在 SSH 与 HTTPS 之间切换，本机密钥与登录态不失效")
	add("冲突页 l/r/b", "逐项保留本地/远程/两者；L/R 全部；enter 应用；esc 返回")
	add("粘贴", "编辑地址/口令/令牌时可用终端粘贴（ctrl+shift+v / cmd+v / 中键）")

	section("鼠标")
	add("左键", "点击按钮、页头或列表项；点底部音质档位切换音质（等同 y）；双击歌曲播放；Ctrl+左键勾选、Shift+左键连选；单击歌词移动焦点、双击跳转")
	add("右键", "歌曲 / 歌单 / 歌词上下文菜单（菜单项旁标注快捷键）；勾选多首后右键选中行打开批量菜单；歌单右键可同步刷新，歌单栏标题或空白处右键打开命令面板（新建/导入歌单，与 N 同一入口）")
	add("滚轮", "列表 / 歌词 / 帮助页滚动；在底部播放状态行上调节音量")

	section("发现与播客")
	add(m.helpKeys(keymap.Profiles), "当前播放歌曲的作者：多位时选择，只有一位直接进入主页")
	add(m.helpKeys(keymap.New), "发现 / 电台与热门是一级视图（Tab 或页头菜单可直达），也可在命令面板打开主页或粘贴链接")
	add("enter / 双击 / backspace", "发现页与浏览浮层中打开栏目或播放整页 / 返回上层；esc 返回或关闭")
	add("p / S", "播放整页或开启私人漫游 FM / 将可导入栏目加入曲库")
	add("[ / ]", "主页与节目列表翻页；r 刷新、重试或 FM 换一批")
	section("评论与推荐")
	add(m.helpKeys(keymap.Comments), "打开选中曲目的评论区；歌词页使用当前播放曲目")
	add(m.helpKeys(keymap.Related), "打开选中曲目的相关推荐；歌词页使用当前播放曲目")
	add(m.helpKeys(keymap.New), "也可在命令面板搜索评论区或相关推荐")
	add("Tab", "曲目同时支持评论和推荐时，在两个面板之间切换")
	add(m.helpKeys(keymap.CommentAuthor), "评论区：打开屏幕顶部评论的作者主页")
	section("其它")
	add(m.helpKeys(keymap.LocalSearch), "本地语义搜索当前歌单（支持歌名、标签、摘要与缓存歌词）；r 切到本地全部")
	add("ctrl+t / #", "打开 AI 标签筛选（曲库/本地搜索）；本地搜索下 ctrl+x 清空筛选")
	add(m.helpKeys(keymap.Search), "搜索音源")
	add(m.helpKeys(keymap.Source), "音源搜索换源；登录页切换登录源")
	add("ctrl+g", "音源搜索切换类型：歌曲 / 播客 / 声音")
	add(joinKeys(m.helpKeys(keymap.Login), m.helpKeys(keymap.Logout)), "登录管理 / 退出登录（登录页，W 仍兼容）")
	add(m.helpKeys(keymap.LoginImage), "打开二维码图片（登录页）")
	add(m.helpKeys(keymap.HelpPopup), "打开/关闭快捷键弹窗")
	add("媒体键", "Linux 下经 MPRIS 控制播放/暂停/上下首/进度/音量；ZERO_SYSMEDIA=0 关闭")
	add(joinKeys(m.helpKeys(keymap.Back), "esc"), "返回曲库 / 取消输入")
	add(joinKeys(m.helpKeys(keymap.Quit), "ctrl+c"), "退出")

	width = max(1, width)
	keyW := 12
	for _, row := range rows {
		if w := visWidth(row.keys); w > keyW {
			keyW = w
		}
	}
	if keyW > 26 {
		keyW = 26
	}

	// 说明列至少留 16 列；再窄就竖排，避免说明被挤成一两个字的窄条。
	const minDescW = 16
	stacked := width < 2+keyW+minDescW
	descW := width - 2 - keyW
	if stacked {
		descW = width - 2
	}
	if descW < 1 {
		descW = 1
	}

	var out []string
	header := " 快捷键 · " + m.firstKey(keymap.Down) + " / " + m.firstKey(keymap.Up) + " 滚动 · 配置 ~/.config/zero-beat/keymap.toml"
	for _, line := range wrapText(header, width) {
		out = append(out, st.muted.Render(line))
	}
	for _, row := range rows {
		if row.section != "" {
			out = append(out, "")
			for _, line := range wrapText(" "+row.section, width) {
				out = append(out, st.accent.Render(line))
			}
			continue
		}
		desc := wrapText(row.desc, descW)
		if stacked {
			for _, line := range wrapText("  "+row.keys, width) {
				out = append(out, st.text.Render(line))
			}
			for _, line := range desc {
				out = append(out, st.muted.Render("  "+line))
			}
			continue
		}
		keys := wrapText(row.keys, keyW)
		total := max(len(keys), len(desc))
		for i := 0; i < total; i++ {
			var k, d string
			if i < len(keys) {
				k = keys[i]
			}
			if i < len(desc) {
				d = desc[i]
			}
			out = append(out, "  "+st.text.Render(padRight(k, keyW))+st.muted.Render(d))
		}
	}

	out = append(out, "")
	for _, line := range wrapText(" 配置文件与数据库在 ~/.config/zero-beat/", width) {
		out = append(out, st.dim.Render(line))
	}
	return out
}

// hintLine 返回底部快捷键提示；统一由 viewSpecs 分发，完整列表交给 H 弹窗。
func (m *Model) hintLine() string {
	if fn := m.currentViewSpec().hintLine; fn != nil {
		return fn(m)
	}
	return m.firstKey(keymap.HelpPopup) + " 帮助 · " + m.firstKey(keymap.Login) + " 账户 · " + m.firstKey(keymap.New) + " 新建"
}

func (m *Model) searchHintLine() string {
	if m.searchEditing {
		if m.searchMode == searchSource && m.supportsTypedSearch() {
			return "enter 搜索 · ctrl+g 切类型 · esc 取消"
		}
		if m.searchMode != searchSource {
			return "enter 搜索 · ctrl+t 标签筛选 · esc 取消"
		}
		return "enter 搜索 · esc 取消"
	}
	if m.searchMode == searchSource {
		if m.activeSearchKind() == source.SearchRadios {
			return "enter 打开电台 · " + m.firstKey(keymap.Search) + " 编辑 · " + m.firstKey(keymap.Source) + " 换源 · ctrl+g 切类型 · " + m.firstKey(keymap.HelpPopup) + " 帮助"
		}
		kindHint := ""
		if m.supportsTypedSearch() {
			kindHint = "ctrl+g 切类型 · "
		}
		return "enter 播放 · " + m.firstKey(keymap.Search) + " 编辑 · " + m.firstKey(keymap.DownloadSelected) + " 下载选中 · " + m.firstKey(keymap.Download) + " 下载当前 · " + m.firstKey(keymap.Source) + " 换源 · " + kindHint + m.firstKey(keymap.HelpPopup) + " 帮助"
	}
	clearHint := ""
	if m.tagFilter.active() {
		clearHint = "ctrl+x 清空筛选 · "
	}
	return "enter 播放 · " + m.firstKey(keymap.LocalSearch) + " 编辑 · ctrl+t 标签筛选 · " + clearHint + "r 切换歌单/全部 · " + m.firstKey(keymap.HelpPopup) + " 帮助"
}

func (m *Model) libraryHintLine() string {
	if m.inPlaylistManage() {
		return m.playlistManageHintLine()
	}
	if m.inHistoryPlaylist() {
		return m.historyHintLine()
	}
	if n := m.selectionCount(); n > 0 && m.libraryFocus == focusSongs {
		return fmt.Sprintf("已选 %d 首 · enter 播放 · %s 加入歌单 · %s 下载 · %s 下一首 · %s 队列 · %s 移除 · esc 取消",
			n, m.firstKey(keymap.AddPlaylist), m.firstKey(keymap.DownloadSelected),
			m.firstKey(keymap.PlayNext), m.firstKey(keymap.Enqueue), m.firstKey(keymap.Remove))
	}
	if m.resumeAt > 0 && m.state == audio.StatePaused {
		return m.firstKey(keymap.PlayPause) + " 继续 · enter 播放 · " + m.firstKey(keymap.HelpPopup) + " 帮助"
	}
	if m.libraryFocus == focusPlaylists {
		if p, ok := m.currentPlaylist(); ok && p.Kind == store.PlaylistKindFolder {
			return "↑/↓ 选歌单 · → 切到歌曲 · enter 播放 · " + m.firstKey(keymap.Refresh) + " 重新扫描 · " + m.firstKey(keymap.Rename) + " 改名 · " + m.firstKey(keymap.HelpPopup) + " 帮助"
		}
		return "↑/↓ 选歌单 · " + m.firstKey(keymap.New) + " 新建歌单 · → 切到歌曲 · enter 播放歌单 · " + m.firstKey(keymap.DownloadSelected) + " 下载歌单 · " + m.firstKey(keymap.HelpPopup) + " 帮助"
	}
	return "↑/↓ 选歌曲 · " + m.firstKey(keymap.Select) + " 标记 · " + m.firstKey(keymap.SelectAll) + " 全选 · ← 切到歌单 · enter 播放 · " + m.firstKey(keymap.Download) + " 下载当前 · " + m.firstKey(keymap.HelpPopup) + " 帮助"
}

func (m *Model) lyricsHintLine() string {
	translation := "ctrl+t 翻译"
	if m.lyricHideTranslation {
		translation = "ctrl+t 显示翻译"
	}
	mark := m.firstKey(keymap.Select) + " 标记"
	if n := len(m.lyricSelection); n > 0 {
		return fmt.Sprintf("已选 %d 句 · Y 复制 · esc 取消 · %s · %s · ↑/↓ 选句", n, mark, translation)
	}
	return mark + " · Y 复制 · " + translation + " · ↑/↓ 选句 · enter 跳转 · esc 回播放 · " + m.firstKey(keymap.HelpPopup) + " 帮助"
}

func signedSeconds(ms int) string {
	return fmt.Sprintf("%+.1fs", float64(ms)/1000)
}
