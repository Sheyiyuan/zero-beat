package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/store"
)

type promptKind int

const (
	promptNone promptKind = iota
	promptNewPlaylist
	promptRenamePlaylist
	promptDeletePlaylist
	promptClearQueue
	promptUnlockPlaylist
	promptRemoveDownload
	promptDeleteDownload
	promptAddFolder
	promptNewLocalOnly
	promptSetFolderRoot
	promptCreateCloudPlaylist
	promptRenameCloudPlaylist
	promptDeleteCloudPlaylist
	promptUnsubscribeCloudPlaylist
)

func (m *Model) beginPrompt(kind promptKind) {
	m.prompt = kind
	m.promptInput = ""
	if kind == promptRenamePlaylist || kind == promptRenameCloudPlaylist {
		if p, ok := m.currentPlaylist(); ok {
			m.promptInput = p.Title
		}
	}
	if kind == promptSetFolderRoot {
		if p, ok := m.currentPlaylist(); ok {
			m.promptInput = p.RootPath
		}
	}
}

func (m *Model) handlePromptKey(key tea.Key) (tea.Model, tea.Cmd) {
	if isCtrl(key, 'c') {
		m.shutdown()
		return m, tea.Quit
	}
	switch key.Code {
	case tea.KeyEscape:
		m.prompt = promptNone
		m.promptInput = ""
		m.pendingAddSongs = nil
		m.pendingDownloadID = ""
		m.pendingCloudSource = ""
		return m, nil
	case tea.KeyEnter:
		return m, m.commitPrompt()
	case tea.KeyBackspace:
		if r := []rune(m.promptInput); len(r) > 0 {
			m.promptInput = string(r[:len(r)-1])
		}
		return m, nil
	}
	if isCtrl(key, 'u') {
		m.promptInput = ""
		return m, nil
	}
	if key.Text != "" && key.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) == 0 {
		m.promptInput += key.Text
	}
	return m, nil
}

func (m *Model) commitPrompt() tea.Cmd {
	kind := m.prompt
	input := strings.TrimSpace(m.promptInput)
	m.prompt = promptNone
	m.promptInput = ""
	downloadID := m.pendingDownloadID
	m.pendingDownloadID = ""
	cloudSrc := m.pendingCloudSource
	m.pendingCloudSource = ""
	if !m.isDaemonClient() && m.store == nil {
		return nil
	}
	switch kind {
	case promptNewPlaylist, promptNewLocalOnly:
		if input == "" {
			m.setNotice("歌单名不能为空", true)
			return nil
		}
		pending := m.pendingAddSongs
		// 有本地曲目时必须落到仅本机歌单，否则同步会把它当成可导出的条目。
		localOnly := kind == promptNewLocalOnly || requiresLocalOnly(pending)
		if m.isDaemonClient() {
			m.pendingAddSongs = nil
			return m.daemonCreatePlaylistCmd(input, "local", localOnly, nil, pending, false)
		}
		var p store.Playlist
		var err error
		switch {
		case len(pending) > 0 && localOnly:
			p, err = m.service().CreateLocalOnlyPlaylistWithSongs(input, pending)
		case len(pending) > 0:
			p, err = m.service().CreatePlaylistWithSongs(input, pending)
		case localOnly:
			p, err = m.service().CreateLocalOnlyPlaylist(input)
		default:
			p, err = m.service().CreatePlaylist(input)
		}
		if err != nil {
			m.setError(err)
			return nil
		}
		m.pendingPlaylistID = p.ID
		playlistName := "本地歌单"
		if localOnly {
			playlistName = "仅本机歌单"
		}
		if len(pending) > 0 {
			m.pendingAddSongs = nil
			if len(pending) == 1 {
				m.setNotice("已新建"+playlistName+"并加入："+p.Title, false)
			} else {
				m.setNotice(fmt.Sprintf("已新建%s并加入：%s（%d 首）", playlistName, p.Title, len(pending)), false)
			}
		} else {
			m.setNotice("已新建"+playlistName+"："+p.Title, false)
		}
		return m.loadLocalPlaylistsCmd()
	case promptAddFolder:
		if input == "" {
			m.setNotice("路径不能为空", true)
			return nil
		}
		return m.addFolderCmd(input)
	case promptSetFolderRoot:
		p, ok := m.currentPlaylist()
		if !ok {
			return nil
		}
		if input == "" {
			m.setNotice("路径不能为空", true)
			return nil
		}
		return m.setFolderRootCmd(p.ID, input)
	case promptRenamePlaylist:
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
				ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
				defer cancel()
				_, err := client.RenamePlaylist(ctx, p.ID, input)
				return daemonPlaylistMutatedMsg{
					playlistID:      p.ID,
					notice:          "已重命名歌单：" + input,
					reloadPlaylists: true,
					err:             err,
				}
			}
		}
		if err := m.service().RenamePlaylist(p.ID, input); err != nil {
			m.setError(err)
			return nil
		}
		m.pendingPlaylistID = p.ID
		m.setNotice("已重命名歌单："+input, false)
		return m.loadLocalPlaylistsCmd()
	case promptDeletePlaylist:
		p, ok := m.currentPlaylist()
		if !ok {
			return nil
		}
		if m.isDaemonClient() {
			client := m.daemon
			return func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
				defer cancel()
				err := client.DeletePlaylist(ctx, p.ID)
				return daemonPlaylistMutatedMsg{
					notice:          "已删除歌单：" + p.Title,
					clearSelection:  true,
					reloadPlaylists: true,
					err:             err,
				}
			}
		}
		if err := m.service().DeletePlaylistCompletely(p.ID); err != nil {
			m.setError(err)
			return nil
		}
		m.clearSelection()
		m.pendingPlaylistID = ""
		m.setNotice("已删除歌单："+p.Title, false)
		return m.loadLocalPlaylistsCmd()
	case promptClearQueue:
		return m.clearQueue()
	case promptUnlockPlaylist:
		p, ok := m.currentPlaylist()
		if !ok {
			return nil
		}
		if m.isDaemonClient() {
			client := m.daemon
			return func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
				defer cancel()
				unlocked, err := client.UnlockPlaylist(ctx, p.ID)
				return daemonPlaylistMutatedMsg{
					playlistID:      unlocked.ID,
					notice:          "已解锁为本地歌单：" + unlocked.Title,
					reloadPlaylists: true,
					err:             err,
				}
			}
		}
		unlocked, err := m.service().UnlockPlaylist(p.ID)
		if err != nil {
			m.setError(err)
			return nil
		}
		m.pendingPlaylistID = unlocked.ID
		m.setNotice("已解锁为本地歌单："+unlocked.Title, false)
		return m.loadLocalPlaylistsCmd()
	case promptRemoveDownload:
		return m.removeDownloadRecord(downloadID)
	case promptDeleteDownload:
		return m.deleteDownloadFile(downloadID)
	case promptCreateCloudPlaylist, promptRenameCloudPlaylist, promptDeleteCloudPlaylist, promptUnsubscribeCloudPlaylist:
		return m.commitCloudPrompt(kind, input, cloudSrc)
	}
	return nil
}

// promptLine 返回底部输入/确认提示。
func (m *Model) promptLine() string {
	switch m.prompt {
	case promptNewPlaylist:
		return "新建本地歌单：" + m.promptInput + "▏  enter 确认 · esc 取消"
	case promptAddFolder:
		return "添加本地文件夹：" + m.promptInput + "▏  enter 扫描 · esc 取消"
	case promptNewLocalOnly:
		return "新建仅本机歌单：" + m.promptInput + "▏  enter 确认 · esc 取消"
	case promptSetFolderRoot:
		return "更换文件夹：" + m.promptInput + "▏  enter 重扫 · esc 取消"
	case promptRenamePlaylist:
		return "重命名歌单：" + m.promptInput + "▏  enter 确认 · esc 取消"
	case promptDeletePlaylist:
		if p, ok := m.currentPlaylist(); ok {
			if p.Kind == "remote" {
				return "删除歌单「" + p.Title + "」的本地副本？停止同步，平台上的歌单不受影响 · enter 确认 · esc 取消"
			}
			return "删除歌单「" + p.Title + "」及其条目？enter 确认 · esc 取消"
		}
		return "删除歌单？enter 确认 · esc 取消"
	case promptClearQueue:
		return "清空播放队列？当前曲目会保留 · enter 确认 · esc 取消"
	case promptUnlockPlaylist:
		if p, ok := m.currentPlaylist(); ok {
			return "解锁「" + p.Title + "」为本地歌单？保留曲目并停止同步 · enter 确认 · esc 取消"
		}
		return "解锁为本地歌单？enter 确认 · esc 取消"
	case promptRemoveDownload:
		if item, ok := m.downloadByID(m.pendingDownloadID); ok {
			return "移除下载记录「" + downloadTitle(item) + "」？文件会保留 · enter 确认 · esc 取消"
		}
		return "移除下载记录？enter 确认 · esc 取消"
	case promptDeleteDownload:
		if item, ok := m.downloadByID(m.pendingDownloadID); ok {
			return "删除本地文件「" + downloadTitle(item) + "」？enter 确认 · esc 取消"
		}
		return "删除本地文件？enter 确认 · esc 取消"
	}
	return m.cloudPromptLine()
}
