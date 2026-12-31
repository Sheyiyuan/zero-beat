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

	"github.com/sheyiyuan/zero-beat/core/app"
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

// 终端只把音源返回的网页交给浏览器，本地文件路径另行解析。
func webOpenTarget(link source.ExternalLink) sourceOpenTarget {
	raw := strings.TrimSpace(link.WebURL)
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return sourceOpenTarget{}
	}
	label := strings.TrimSpace(link.Label)
	if label == "" {
		label = "来源页面"
	}
	return sourceOpenTarget{kind: sourceOpenURL, target: raw, label: label}
}

func localOpenTarget(song store.Song, path string) sourceOpenTarget {
	path = strings.TrimSpace(path)
	if path == "" && song.Source == string(source.Local) {
		if ext := strings.TrimSpace(song.ExternalID()); filepath.IsAbs(ext) {
			path = ext
		}
	}
	if path == "" {
		return sourceOpenTarget{}
	}
	return sourceOpenTarget{kind: sourceOpenLocalFile, target: path}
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
	return ""
}

func (m *Model) canOpenInSource(song store.Song) bool {
	if m.isDaemonClient() {
		// 清单没有逐曲链接能力，菜单只检查引用，执行时由 daemon 解析。
		if song.Source == string(source.Local) {
			return song.ID != "" || filepath.IsAbs(song.ExternalID())
		}
		_, registered := m.sourceInfo(source.ID(song.Source))
		return registered && strings.TrimSpace(song.ExternalID()) != ""
	}
	if link, ok := m.sources.OpenTrackLink(app.RefFromSong(store.NormalizeSong(song)), 0); ok && webOpenTarget(link).kind == sourceOpenURL {
		return true
	}
	return localOpenTarget(song, m.localFilePathForSong(song)).kind == sourceOpenLocalFile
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
		if target := localOpenTarget(song, ""); target.kind == sourceOpenLocalFile {
			return m.executeOpenSourceTarget(target, isCurrent)
		}
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
			defer cancel()
			target, err := client.resolveSourceTarget(ctx, song, posSec)
			return daemonOpenSourceResolvedMsg{song: song, target: target, err: err}
		}
	}
	if m.store != nil && song.ExternalID() == "" {
		if stored, err := m.store.Song(song.ID); err == nil {
			song = store.NormalizeSong(stored)
		}
	}
	if link, ok := m.sources.OpenTrackLink(app.RefFromSong(song), posSec); ok {
		if target := webOpenTarget(link); target.kind == sourceOpenURL {
			return m.executeOpenSourceTarget(target, isCurrent)
		}
	}
	return m.executeOpenSourceTarget(localOpenTarget(song, m.localFilePathForSong(song)), isCurrent)
}

func (c *DaemonClient) resolveSourceTarget(ctx context.Context, song store.Song, posSec int) (sourceOpenTarget, error) {
	var path string
	needDetail := song.Source == "" || song.Source == string(source.Local) || song.ExternalID() == ""
	if needDetail {
		detail, err := c.SongDetail(ctx, song.ID)
		if err != nil {
			return sourceOpenTarget{}, err
		}
		path = detail.LocalPath
		if detail.Song != nil {
			song = mergeDaemonSongFields(store.Song{ID: song.ID}, detail.Song)
		} else if detail.Track.ID != "" {
			song = detail.Track.toSong()
		}
	}
	if song.Source == string(source.Local) || song.ExternalID() == "" {
		return localOpenTarget(song, path), nil
	}
	link, err := c.OpenTrackLink(ctx, app.RefFromSong(song), posSec)
	if target := webOpenTarget(link); err == nil && target.kind == sourceOpenURL {
		return target, nil
	}
	// 没有可用网页时，仍可定位已下载的曲目。
	if !needDetail && ctx.Err() == nil {
		if detail, detailErr := c.SongDetail(ctx, song.ID); detailErr == nil {
			path = detail.LocalPath
		}
	}
	if path != "" {
		return localOpenTarget(song, path), nil
	}
	return sourceOpenTarget{}, err
}

func (m *Model) executeOpenSourceTarget(target sourceOpenTarget, isCurrent bool) tea.Cmd {
	if target.kind == sourceOpenNone {
		m.setNotice("当前曲目不支持在来源打开", true)
		return nil
	}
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

func (m *Model) canOpenVideoParts(song store.Song) bool {
	id := source.ID(song.Source)
	info, ok := m.sourceInfo(id)
	return ok && strings.TrimSpace(song.ExternalID()) != "" &&
		(info.SupportsMultiPart || info.CapsMask.Has(source.CapMultiPart)) && m.sourceSupportsBrowse(id)
}

func (m *Model) videoPartsLabel(song store.Song) string {
	if song.PartCount > 1 {
		return fmt.Sprintf("查看全部 %d 个分 P", song.PartCount)
	}
	return "查看视频分 P"
}

// openVideoParts 在浏览浮层或发现页内保留返回栈，其他页面走浏览浮层。
func (m *Model) openVideoParts(song store.Song) tea.Cmd {
	if !m.canOpenVideoParts(song) {
		m.setNotice("当前曲目不支持查看分 P", true)
		return nil
	}
	ref := source.BrowseRef{
		Source: source.ID(song.Source),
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
