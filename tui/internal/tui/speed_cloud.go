package tui

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

const (
	palSpeedCycle        paletteAction = "speed-cycle"
	palSpeedReset        paletteAction = "speed-reset"
	palCreateCloudPrefix               = "create-cloud:"
)

var playbackSpeedPresets = []float64{1.0, 1.25, 1.5, 1.75, 2.0, 0.5, 0.75}

type daemonSpeedResultMsg struct {
	speed  float64
	notice string
	err    error
}

func normalizePlaybackSpeed(v float64) float64 {
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 1.0
	}
	if v < 0.5 {
		return 0.5
	}
	if v > 2.0 {
		return 2.0
	}
	return math.Round(v*100) / 100
}

func isDefaultPlaybackSpeed(v float64) bool {
	return math.Abs(normalizePlaybackSpeed(v)-1.0) <= 1e-4
}

func formatSpeedBadge(v float64) string {
	n := normalizePlaybackSpeed(v)
	return strconv.FormatFloat(n, 'f', -1, 64) + "x"
}

func formatSpeedLabel(v float64) string {
	if isDefaultPlaybackSpeed(v) {
		return "1.0x"
	}
	return formatSpeedBadge(v)
}

func nextPlaybackSpeed(cur float64) float64 {
	cur = normalizePlaybackSpeed(cur)
	for i, p := range playbackSpeedPresets {
		if math.Abs(p-cur) <= 1e-3 {
			return playbackSpeedPresets[(i+1)%len(playbackSpeedPresets)]
		}
	}
	best := 0.0
	for _, p := range playbackSpeedPresets {
		if p > cur+1e-3 && (best == 0 || p < best) {
			best = p
		}
	}
	if best > 0 {
		return best
	}
	return 0.5
}

func (m *Model) playbackSpeed() float64 {
	return normalizePlaybackSpeed(m.speed)
}

func (m *Model) speedBadge() string {
	sp := m.playbackSpeed()
	if isDefaultPlaybackSpeed(sp) {
		return ""
	}
	return formatSpeedBadge(sp)
}

func (m *Model) setPlaybackSpeed(target float64, notice string) tea.Cmd {
	target = normalizePlaybackSpeed(target)
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
			defer cancel()
			got, err := client.SetSpeed(ctx, target)
			return daemonSpeedResultMsg{speed: got, notice: notice, err: err}
		}
	}
	m.withController(func(c *player.Controller) { c.SetSpeed(target) })
	m.service().SaveSpeed(m.playbackSpeed())
	if notice != "" {
		m.setNotice(notice, false)
	}
	return nil
}

func (m *Model) cyclePlaybackSpeed() tea.Cmd {
	next := nextPlaybackSpeed(m.playbackSpeed())
	return m.setPlaybackSpeed(next, "已切换倍速："+formatSpeedLabel(next))
}

func (m *Model) resetPlaybackSpeed() tea.Cmd {
	return m.setPlaybackSpeed(1.0, "已重置倍速：1.0x")
}

func (m *Model) handleSpeedCloudMsg(msg tea.Msg) (tea.Cmd, bool) {
	switch v := msg.(type) {
	case daemonSpeedResultMsg:
		if v.err != nil {
			m.setError(v.err)
			return nil, true
		}
		m.reanchorDaemonPosition()
		m.speed = normalizePlaybackSpeed(v.speed)
		if v.notice != "" {
			m.setNotice(v.notice, false)
		}
		return nil, true
	}
	return nil, false
}

// ---- 云端歌单能力判断与提示文案 ----

func cloudCreatePromptPrefix(id source.ID, name string) string {
	if name = strings.TrimSpace(name); name == "" {
		name = string(id)
	}
	return "新建 " + name + " 云端歌单"
}

func (m *Model) cloudManageSources() []daemonSourceInfo {
	var out []daemonSourceInfo
	for _, info := range m.allSourceInfos() {
		if info.SupportsPlaylistManage {
			out = append(out, info)
		}
	}
	return out
}

func (m *Model) nonWritableRemoteID(id source.ID, remoteID string) bool {
	if !m.isDaemonClient() {
		return m.sources.IsNonWritableRemoteID(id, remoteID)
	}
	remoteID = strings.TrimSpace(remoteID)
	if app.IsReadOnlyRemoteID(remoteID) {
		return true
	}
	info, _ := m.sourceInfo(id)
	for _, prefix := range info.NonWritableRemotePrefixes {
		if prefix != "" && strings.HasPrefix(remoteID, prefix) {
			return true
		}
	}
	return false
}

func (m *Model) isWritableCloudPlaylist(p store.Playlist) bool {
	return p.Kind == store.PlaylistKindRemote && !p.Frozen && strings.TrimSpace(p.RemoteID) != "" &&
		!m.nonWritableRemoteID(source.ID(p.Source), p.RemoteID)
}

func (m *Model) canManageCloudPlaylist(p store.Playlist) bool {
	info, ok := m.sourceInfo(source.ID(p.Source))
	return ok && info.SupportsPlaylistManage && m.isWritableCloudPlaylist(p)
}

func (m *Model) canWriteTrack(song store.Song) bool {
	ref := app.RefFromSong(store.NormalizeSong(song))
	if m.isDaemonClient() && m.sources.Get(ref.Source) == nil {
		return strings.TrimSpace(ref.ExternalID) != "" && !m.sources.IsEpisode(ref)
	}
	return m.sources.CanWriteTrack(ref)
}

func (m *Model) canCloudRemoveSong(p store.Playlist, song store.Song) bool {
	if song.Source != p.Source || !m.isWritableCloudPlaylist(p) || !m.canWriteTrack(song) {
		return false
	}
	if m.isDaemonClient() {
		return m.sourceCaps(source.ID(p.Source)).Has(source.CapPlaylistWrite)
	}
	_, ok := source.AsPlaylistRemover(m.sources.GetString(p.Source))
	return ok
}

// ---- 命令面板与右键菜单项装配 ----

func (m *Model) speedCloudPaletteItems() []paletteItem {
	spLabel := formatSpeedLabel(m.playbackSpeed())
	items := []paletteItem{
		{
			action: palSpeedCycle,
			label:  "播放倍速：切换档位（当前 " + spLabel + "）",
			desc:   "循环切换 1.0x / 1.25x / 1.5x / 1.75x / 2x / 0.5x / 0.75x",
		},
		{
			action: palSpeedReset,
			label:  "重置播放倍速为 1.0x",
			desc:   "恢复标准 1.0x 播放速度",
		},
	}
	for _, info := range m.cloudManageSources() {
		desc := "在平台创建新云端歌单并导入本地曲库"
		if info.SupportsLogin && !m.sourceLoggedIn(info.ID) {
			desc = "需先按 L 登录 " + m.sourceName(info.ID)
		}
		items = append(items, paletteItem{
			action: paletteAction(palCreateCloudPrefix + string(info.ID)),
			label:  cloudCreatePromptPrefix(info.ID, info.Name) + "…",
			desc:   desc,
		})
	}
	return items
}

func (m *Model) runSpeedCloudPaletteAction(action paletteAction) (tea.Cmd, bool) {
	switch action {
	case palSpeedCycle:
		return m.cyclePlaybackSpeed(), true
	case palSpeedReset:
		return m.resetPlaybackSpeed(), true
	}
	if strings.HasPrefix(string(action), palCreateCloudPrefix) {
		srcID := source.ID(strings.TrimPrefix(string(action), palCreateCloudPrefix))
		m.beginCreateCloudPlaylistPrompt(srcID)
		return nil, true
	}
	return nil, false
}

func (m *Model) speedMenuItems() []menuItem {
	sp := m.playbackSpeed()
	items := []menuItem{
		{label: "切换播放倍速（当前 " + formatSpeedLabel(sp) + "）", act: actSpeedCycle},
	}
	if !isDefaultPlaybackSpeed(sp) {
		items = append(items, menuItem{label: "重置倍速为 1.0x", act: actSpeedReset})
	}
	return items
}

func (m *Model) cloudCreateMenuItems() []menuItem {
	sources := m.cloudManageSources()
	items := make([]menuItem, 0, len(sources))
	for _, info := range sources {
		item := menuItem{
			label:    cloudCreatePromptPrefix(info.ID, info.Name) + "…",
			act:      actCreateCloudPlaylist,
			sourceID: info.ID,
		}
		if info.SupportsLogin && !m.sourceLoggedIn(info.ID) {
			item.hint = "需登录"
		}
		items = append(items, item)
	}
	return items
}

func (m *Model) cloudPlaylistMenuItems(p store.Playlist) []menuItem {
	if !m.canManageCloudPlaylist(p) {
		return nil
	}
	return []menuItem{
		{label: "重命名云端歌单（同步平台）…", act: actPlaylistCloudRename},
		{label: "删除云端歌单（同步平台）…", act: actPlaylistCloudDelete},
		{label: "取消平台收藏并移除…", act: actPlaylistCloudUnsubscribe},
	}
}

func (m *Model) cloudSongMenuItems(song store.Song) []menuItem {
	p, ok := m.currentPlaylist()
	if !ok || !m.canCloudRemoveSong(p, song) {
		return nil
	}
	return []menuItem{
		{label: "从云端歌单移出（同步平台）", act: actCloudRemoveSong},
	}
}

func (m *Model) runSpeedCloudMenuAction(menu menuState, item menuItem) (tea.Cmd, bool) {
	switch item.act {
	case actSpeedCycle:
		return m.cyclePlaybackSpeed(), true
	case actSpeedReset:
		return m.resetPlaybackSpeed(), true
	case actCreateCloudPlaylist:
		m.beginCreateCloudPlaylistPrompt(item.sourceID)
		return nil, true
	case actPlaylistCloudRename:
		m.libraryFocus = focusPlaylists
		m.playlistIdx = menu.playlistIdx
		if m.canManageCloudPlaylist(menu.playlist) {
			m.beginPrompt(promptRenameCloudPlaylist)
		} else {
			m.setNotice("该远端歌单不支持云端重命名", true)
		}
		return nil, true
	case actPlaylistCloudDelete:
		m.libraryFocus = focusPlaylists
		m.playlistIdx = menu.playlistIdx
		if m.canManageCloudPlaylist(menu.playlist) {
			m.beginPrompt(promptDeleteCloudPlaylist)
		} else {
			m.setNotice("该远端歌单不支持云端删除", true)
		}
		return nil, true
	case actPlaylistCloudUnsubscribe:
		m.libraryFocus = focusPlaylists
		m.playlistIdx = menu.playlistIdx
		if m.canManageCloudPlaylist(menu.playlist) {
			m.beginPrompt(promptUnsubscribeCloudPlaylist)
		} else {
			m.setNotice("该远端歌单不支持取消平台收藏", true)
		}
		return nil, true
	case actCloudRemoveSong:
		m.libraryFocus = focusSongs
		m.songIdx = menu.songIdx
		return m.removeSongFromCloudPlaylist(menu.song), true
	}
	return nil, false
}

// ---- 云端歌单提示框与执行命令 ----

func (m *Model) beginCreateCloudPlaylistPrompt(srcID source.ID) {
	info, ok := m.sourceInfo(srcID)
	if !ok || !info.SupportsPlaylistManage {
		m.setNotice("该音源不支持创建云端歌单", true)
		return
	}
	if info.SupportsLogin && !m.sourceLoggedIn(srcID) {
		m.setNotice("请先按 L 登录 "+m.sourceName(srcID)+" 后再创建云端歌单", true)
		return
	}
	m.pendingCloudSource = srcID
	m.beginPrompt(promptCreateCloudPlaylist)
}

func (m *Model) cloudPromptLine() string {
	switch m.prompt {
	case promptCreateCloudPlaylist:
		prefix := cloudCreatePromptPrefix(m.pendingCloudSource, m.sourceName(m.pendingCloudSource))
		return prefix + "：" + m.promptInput + "▏  enter 确认 · esc 取消"
	case promptRenameCloudPlaylist:
		return "重命名云端歌单（同步平台）：" + m.promptInput + "▏  enter 确认 · esc 取消"
	case promptDeleteCloudPlaylist:
		if p, ok := m.currentPlaylist(); ok {
			return "警告：永久删除平台云端歌单「" + p.Title + "」及本地镜像？不可撤销 · enter 确认 · esc 取消"
		}
		return "警告：永久删除平台云端歌单及本地镜像？enter 确认 · esc 取消"
	case promptUnsubscribeCloudPlaylist:
		if p, ok := m.currentPlaylist(); ok {
			return "取消平台收藏「" + p.Title + "」并移除本地镜像？enter 确认 · esc 取消"
		}
		return "取消平台收藏并移除本地镜像？enter 确认 · esc 取消"
	}
	return ""
}

func (m *Model) commitCloudPrompt(kind promptKind, input string, srcID source.ID) tea.Cmd {
	switch kind {
	case promptCreateCloudPlaylist:
		if input == "" {
			m.setNotice("歌单名不能为空", true)
			return nil
		}
		if srcID == "" {
			m.setNotice("未指定云端音源", true)
			return nil
		}
		if m.isDaemonClient() {
			client := m.daemon
			return func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				p, err := client.CreateCloudPlaylist(ctx, string(srcID), input, false)
				return daemonPlaylistMutatedMsg{
					playlistID:      p.ID,
					notice:          "已新建云端歌单：" + p.Title,
					switchToLibrary: true,
					reloadPlaylists: true,
					err:             err,
				}
			}
		}
		svc := m.service()
		ctx := m.ctx
		return func() tea.Msg {
			p, err := svc.CreateCloudPlaylist(ctx, srcID, input, false)
			return daemonPlaylistMutatedMsg{
				playlistID:      p.ID,
				notice:          "已新建云端歌单：" + p.Title,
				switchToLibrary: true,
				reloadPlaylists: true,
				err:             err,
			}
		}

	case promptRenameCloudPlaylist:
		p, ok := m.currentPlaylist()
		if !ok {
			return nil
		}
		if input == "" {
			m.setNotice("歌单名不能为空", true)
			return nil
		}
		if m.isDaemonClient() {
			client := m.daemon
			return func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				err := client.RenamePlaylistWithCloud(ctx, p.ID, input, true)
				return daemonPlaylistMutatedMsg{
					playlistID:      p.ID,
					notice:          "已同步重命名云端歌单：" + input,
					reloadPlaylists: true,
					err:             err,
				}
			}
		}
		svc := m.service()
		ctx := m.ctx
		return func() tea.Msg {
			_, err := svc.RenameCloudPlaylist(ctx, p.ID, input)
			return daemonPlaylistMutatedMsg{
				playlistID:      p.ID,
				notice:          "已同步重命名云端歌单：" + input,
				reloadPlaylists: true,
				err:             err,
			}
		}

	case promptDeleteCloudPlaylist, promptUnsubscribeCloudPlaylist:
		p, ok := m.currentPlaylist()
		if !ok {
			return nil
		}
		unsubscribe := kind == promptUnsubscribeCloudPlaylist
		notice := "已删除云端歌单：" + p.Title
		if unsubscribe {
			notice = "已取消收藏并移除歌单：" + p.Title
		}
		if m.isDaemonClient() {
			client := m.daemon
			return func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				err := client.DeletePlaylistWithCloud(ctx, p.ID, true, unsubscribe)
				return daemonPlaylistMutatedMsg{
					notice:          notice,
					clearSelection:  true,
					reloadPlaylists: true,
					err:             err,
				}
			}
		}
		svc := m.service()
		ctx := m.ctx
		return func() tea.Msg {
			err := svc.DeleteCloudPlaylist(ctx, p.ID, unsubscribe)
			return daemonPlaylistMutatedMsg{
				notice:          notice,
				clearSelection:  true,
				reloadPlaylists: true,
				err:             err,
			}
		}
	}
	return nil
}

func (m *Model) removeSongFromCloudPlaylist(song store.Song) tea.Cmd {
	p, ok := m.currentPlaylist()
	if !ok {
		return nil
	}
	song = store.NormalizeSong(song)
	if !m.canCloudRemoveSong(p, song) {
		m.setNotice("该曲目不支持从当前云端歌单同步移出", true)
		return nil
	}
	notice := fmt.Sprintf("已从云端歌单移出（已同步平台）：%s", song.DisplayTitle())
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			err := client.RemoveSongFromPlaylistWithCloud(ctx, p.ID, song.ID, true)
			return daemonPlaylistMutatedMsg{
				notice:         notice,
				clearSelection: err == nil,
				reloadSongs:    err == nil,
				err:            err,
			}
		}
	}
	svc := m.service()
	ctx := m.ctx
	return func() tea.Msg {
		err := svc.RemoveSongFromCloudMirror(ctx, p.ID, song)
		return daemonPlaylistMutatedMsg{
			notice:         notice,
			clearSelection: err == nil,
			reloadSongs:    err == nil,
			err:            err,
		}
	}
}
