package tui

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type sourceOpenKind int

const (
	sourceOpenNone sourceOpenKind = iota
	sourceOpenURL
	sourceOpenLocalFile
)

type sourceOpenTarget struct {
	kind   sourceOpenKind
	target string
	label  string
}

var (
	openExternalURL = openLocalFile
	revealLocalFile = defaultRevealLocalFile
)

func defaultRevealLocalFile(path string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", "-R", path)
	case "windows":
		cmd = exec.Command("explorer", "/select,"+path)
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(path))
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("打开文件管理器失败：%w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// formatSongTitle 为多 P 歌曲附加 [NP] 徽标。
func formatSongTitle(song store.Song) string {
	title := song.DisplayTitle()
	if song.PartCount > 1 {
		return fmt.Sprintf("[%dP] %s", song.PartCount, title)
	}
	return title
}

// bilibiliVideoURL 构造 B 站视频观看链接；多 P 附带 p 参数，当前曲目附带播放秒数 t。
func bilibiliVideoURL(song store.Song, positionSec int) (string, bool) {
	song = store.NormalizeSong(song)
	if source.ID(song.Source) != source.Bilibili {
		return "", false
	}
	bvid := strings.TrimSpace(song.ExternalID())
	if bvid == "" {
		return "", false
	}
	q := url.Values{}
	if song.Page > 1 {
		q.Set("p", fmt.Sprintf("%d", song.Page))
	}
	if positionSec > 0 {
		q.Set("t", fmt.Sprintf("%d", positionSec))
	}
	raw := "https://www.bilibili.com/video/" + url.PathEscape(bvid)
	if encoded := q.Encode(); encoded != "" {
		raw += "?" + encoded
	}
	return raw, true
}

// songSourceOpenTarget 解析曲目「在来源打开」的目标（B 站视频 / 网易云歌曲或播客 / 本地文件定位）。
func songSourceOpenTarget(song store.Song, posSec int) (sourceOpenTarget, bool) {
	return songSourceOpenTargetWithLocal(song, "", posSec)
}

func songSourceOpenTargetWithLocal(song store.Song, localPath string, posSec int) (sourceOpenTarget, bool) {
	song = store.NormalizeSong(song)
	switch source.ID(song.Source) {
	case source.Bilibili:
		if raw, ok := bilibiliVideoURL(song, posSec); ok {
			return sourceOpenTarget{kind: sourceOpenURL, target: raw, label: "B 站视频"}, true
		}
	case source.NetEase:
		extID := strings.TrimSpace(song.ExternalID())
		if extID == "" {
			break
		}
		if strings.HasPrefix(extID, "program:") {
			id := strings.TrimSpace(strings.TrimPrefix(extID, "program:"))
			if id != "" {
				return sourceOpenTarget{
					kind:   sourceOpenURL,
					target: "https://music.163.com/#/program?id=" + url.QueryEscape(id),
					label:  "网易云播客",
				}, true
			}
		} else {
			return sourceOpenTarget{
				kind:   sourceOpenURL,
				target: "https://music.163.com/#/song?id=" + url.QueryEscape(extID),
				label:  "网易云歌曲",
			}, true
		}
	}
	if lp := strings.TrimSpace(localPath); lp != "" {
		return sourceOpenTarget{kind: sourceOpenLocalFile, target: lp, label: "本地文件"}, true
	}
	if song.Source == "local" {
		if ext := strings.TrimSpace(song.ExternalID()); ext != "" && filepath.IsAbs(ext) {
			return sourceOpenTarget{kind: sourceOpenLocalFile, target: ext, label: "本地文件"}, true
		}
	}
	return sourceOpenTarget{}, false
}

func (m *Model) localFilePathForSong(song store.Song) string {
	song = store.NormalizeSong(song)
	if !m.isDaemonClient() && m.store != nil && song.ID != "" {
		if files, err := m.store.LibraryFilesBySong(song.ID); err == nil {
			for _, f := range files {
				if p := strings.TrimSpace(f.Path); p != "" {
					return p
				}
			}
		}
		if files, err := m.store.LibraryFilesBySongAll(song.ID); err == nil {
			for _, f := range files {
				if p := strings.TrimSpace(f.Path); p != "" {
					return p
				}
			}
		}
		if d, err := m.store.Download(song.ID); err == nil {
			if p := strings.TrimSpace(d.Path); p != "" {
				return p
			}
		}
	}
	if song.Source == "local" {
		if ext := strings.TrimSpace(song.ExternalID()); ext != "" && filepath.IsAbs(ext) {
			return ext
		}
	}
	return ""
}

func (m *Model) canOpenInSource(song store.Song) bool {
	if _, ok := songSourceOpenTarget(song, 0); ok {
		return true
	}
	if m.isDaemonClient() && song.Source == "local" && song.ID != "" {
		return true
	}
	if lp := m.localFilePathForSong(song); lp != "" {
		_, ok := songSourceOpenTargetWithLocal(song, lp, 0)
		return ok
	}
	return false
}

// actionSong 返回当前曲目级动作的目标歌曲：当前页选中曲目优先，无选中时回退正在播放。
func (m *Model) actionSong() (store.Song, bool) {
	if song, ok := m.selectedViewSong(); ok {
		return song, true
	}
	if m.current != nil {
		return *m.current, true
	}
	return store.Song{}, false
}

// openInSource 统一执行「在来源打开」：在线曲目打开来源网页（播放中自动暂停），本地曲目定位到文件管理器。
func (m *Model) openInSource(song store.Song) tea.Cmd {
	song = store.NormalizeSong(song)
	isCurrent := m.current != nil && song.ID != "" && m.current.ID == song.ID
	posSec := 0
	if isCurrent {
		posSec = int(m.clipPosition() / time.Second)
	}
	if m.isDaemonClient() {
		localPath := m.localFilePathForSong(song)
		if target, ok := songSourceOpenTargetWithLocal(song, localPath, posSec); ok {
			return m.executeOpenSourceTarget(target, isCurrent)
		}
		if song.ID == "" {
			m.setNotice("当前曲目不支持在来源打开", true)
			return nil
		}
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
			defer cancel()
			detail, err := client.SongDetail(ctx, song.ID)
			resolved := song
			if err == nil {
				if detail.Song != nil {
					resolved = mergeDaemonSongFields(resolved, detail.Song)
				} else if detail.Track.ID != "" {
					resolved = detail.Track.toSong()
				}
			}
			return daemonOpenSourceResolvedMsg{
				song:      resolved,
				localPath: detail.LocalPath,
				posSec:    posSec,
				err:       err,
			}
		}
	}
	if m.store != nil && song.ID != "" && song.ExternalID() == "" {
		if stored, err := m.store.Song(song.ID); err == nil {
			stored = store.NormalizeSong(stored)
			if song.RemoteID == "" {
				song.RemoteID = stored.RemoteID
			}
			if song.BVID == "" {
				song.BVID = stored.BVID
			}
			if song.Page == 0 {
				song.Page = stored.Page
			}
			if song.Source == "" {
				song.Source = stored.Source
			}
		}
	}
	localPath := m.localFilePathForSong(song)
	target, ok := songSourceOpenTargetWithLocal(song, localPath, posSec)
	if !ok {
		m.setNotice("当前曲目不支持在来源打开", true)
		return nil
	}
	return m.executeOpenSourceTarget(target, isCurrent)
}

func (m *Model) executeOpenSourceTarget(target sourceOpenTarget, isCurrent bool) tea.Cmd {
	if target.kind == sourceOpenLocalFile {
		if err := revealLocalFile(target.target); err != nil {
			m.setNotice(fmt.Sprintf("打开文件管理器失败：%v", err), true)
			return nil
		}
		m.setNotice("已在文件管理器中定位本地文件", false)
		return nil
	}
	var pauseCmd tea.Cmd
	if isCurrent && (m.state == media.StatePlaying || m.state == media.StateBuffering) {
		if m.isDaemonClient() {
			pauseCmd = m.daemonRPCCmd("player.pause", nil, "")
		} else {
			pauseCmd = m.togglePlayback()
		}
	}
	if err := openExternalURL(target.target); err != nil {
		m.setNotice(fmt.Sprintf("打开%s失败：%v", target.label, err), true)
		return pauseCmd
	}
	m.setNotice("已在浏览器打开 "+target.label, false)
	return pauseCmd
}

// openBilibiliVideo 保留为兼容包装，内部走统一的 openInSource。
func (m *Model) openBilibiliVideo(song store.Song) tea.Cmd {
	if _, ok := bilibiliVideoURL(song, 0); !ok {
		m.setNotice("当前曲目不是 B 站视频", true)
		return nil
	}
	return m.openInSource(song)
}

func (m *Model) canOpenVideoParts(song store.Song) bool {
	song = store.NormalizeSong(song)
	return source.ID(song.Source) == source.Bilibili &&
		strings.TrimSpace(song.ExternalID()) != "" &&
		m.sourceSupportsBrowse(source.Bilibili)
}

func (m *Model) videoPartsLabel(song store.Song) string {
	if song.PartCount > 1 {
		return fmt.Sprintf("查看全部 %d 个分 P", song.PartCount)
	}
	return "查看视频分 P"
}

// openVideoParts 打开 B 站视频的全部分 P 列表；在浏览浮层/发现页内保留返回栈，其他页面走浏览浮层。
func (m *Model) openVideoParts(song store.Song) tea.Cmd {
	song = store.NormalizeSong(song)
	if source.ID(song.Source) != source.Bilibili || strings.TrimSpace(song.ExternalID()) == "" {
		m.setNotice("当前曲目不是 B 站视频", true)
		return nil
	}
	if !m.sourceSupportsBrowse(source.Bilibili) {
		m.setNotice("B 站音源暂不支持查看分 P", true)
		return nil
	}
	ref := source.BrowseRef{
		Source: source.Bilibili,
		Kind:   source.BrowseVideoParts,
		ID:     song.ExternalID(),
	}
	if m.content != nil {
		m.closeContent()
	}
	if m.browse != nil {
		return m.enterBrowseIn(&m.browse, ref)
	}
	if m.view == viewDiscover && m.discover != nil {
		return m.enterBrowseIn(&m.discover, ref)
	}
	return m.openBrowse(ref)
}
