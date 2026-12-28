package tui

import (
	"context"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/sysmedia"
	"github.com/sheyiyuan/zero-beat/tui/internal/audio"
)

// loopForMode 返回模式对应的 MPRIS 循环语义。
func loopForMode(m playMode) sysmedia.LoopStatus {
	switch m {
	case modeLoopOne:
		return sysmedia.LoopTrack
	case modeOrdered:
		return sysmedia.LoopNone
	default:
		return sysmedia.LoopPlaylist
	}
}

// modeForLoop 把面板写入的循环目标值映射回播放模式；未知值返回 false。
func modeForLoop(l sysmedia.LoopStatus) (playMode, bool) {
	switch l {
	case sysmedia.LoopNone:
		return modeOrdered, true
	case sysmedia.LoopTrack:
		return modeLoopOne, true
	case sysmedia.LoopPlaylist:
		return modeListLoop, true
	default:
		return modeListLoop, false
	}
}

// canGoNext / canGoPrev 决定面板按钮是否可用；顺序模式在队首/队尾没有下一首或上一首。
func canGoNext(m playMode, idx, n int) bool {
	if n < 2 {
		return false
	}
	if m == modeOrdered {
		return idx < n-1
	}
	return true
}

func canGoPrev(m playMode, idx, n int) bool {
	if n < 2 {
		return false
	}
	if m == modeOrdered {
		return idx > 0
	}
	return true
}

// startSysmedia 启动系统媒体集成；失败或显式关闭时保持 nil，不影响播放。
func (m *Model) startSysmedia() bool {
	if os.Getenv("ZERO_SYSMEDIA") == "0" {
		return false
	}
	svc, err := sysmedia.New()
	if err != nil {
		m.setWarn("系统媒体控制不可用：" + err.Error())
		return false
	}
	if svc == nil {
		return false
	}
	m.sys = svc
	return true
}

// applySysCommand 把系统媒体面板的操作映射到现有播放动作。
func (m *Model) applySysCommand(cmd sysmedia.Command) tea.Cmd {
	switch cmd.Kind {
	case sysmedia.CommandToggle:
		return m.togglePlayback()
	case sysmedia.CommandPlay:
		if m.state == audio.StatePaused || m.state == audio.StateEnded || m.state == audio.StateIdle {
			return m.togglePlayback()
		}
	case sysmedia.CommandPause:
		if m.state == audio.StatePlaying {
			return m.togglePlayback()
		}
	case sysmedia.CommandNext:
		return m.advance()
	case sysmedia.CommandPrevious:
		return m.rewind()
	case sysmedia.CommandStop:
		m.stopPlayback("user")
	case sysmedia.CommandSeekTo:
		if m.current != nil && (cmd.TrackID == "" || cmd.TrackID == m.current.ID) {
			return m.seekTo(cmd.Position)
		}
	case sysmedia.CommandSeekBy:
		if m.current != nil {
			return m.seekBy(cmd.Offset)
		}
	case sysmedia.CommandSetVolume:
		m.setPlaybackVolume(cmd.Volume)
	case sysmedia.CommandSetShuffle:
		if cmd.Shuffle {
			m.setMode(modeShuffle)
		} else if m.mode == modeShuffle {
			m.setMode(m.modeBeforeShuffle)
		}
	case sysmedia.CommandSetLoopStatus:
		if next, ok := modeForLoop(cmd.Loop); ok {
			m.setMode(next)
		}
	case sysmedia.CommandRestart:
		// 只回到 0；seekTo 会沿用当前播放/暂停状态。
		return m.seekTo(0)
	case sysmedia.CommandCycleMode:
		m.setMode(m.mode.Next())
	}
	return nil
}

// publishNowPlaying 把当前镜像推给系统媒体面板；未启用时是空操作。
func (m *Model) publishNowPlaying() {
	if m.sys == nil {
		return
	}
	snap := sysmedia.Snapshot{
		State:    m.state,
		Position: m.position,
		Duration: m.duration,
		Volume:   m.volume,
		Muted:    m.muted,
		Shuffle:  m.mode == modeShuffle,
		Loop:     loopForMode(m.mode),
		CanNext:  canGoNext(m.mode, m.queueIdx, len(m.queue)),
		CanPrev:  canGoPrev(m.mode, m.queueIdx, len(m.queue)),
	}
	if m.current != nil {
		snap.TrackID = m.current.ID
		snap.Title = m.current.DisplayTitle()
		snap.Artist = m.current.Artist
		snap.Album = m.current.Album
		if snap.Duration <= 0 && m.current.Duration > 0 {
			snap.Duration = time.Duration(m.current.Duration) * time.Second
		}
		if m.artworkSongID == m.current.ID {
			snap.Artwork = m.artwork
		}
	} else {
		snap.Position = 0
	}
	m.sys.Publish(snap)
}

// syncArtwork 让封面缓存跟上当前曲目；只在启用系统集成时下载。
func (m *Model) syncArtwork() tea.Cmd {
	if m.sys == nil {
		return nil
	}
	cur := m.current
	if cur == nil {
		m.artwork = ""
		m.artworkSongID = ""
		m.coverLoadingID = ""
		m.coverAttemptURL = ""
		return nil
	}
	if cur.Cover == "" {
		m.artwork = ""
		m.artworkSongID = cur.ID
		m.coverLoadingID = ""
		m.coverAttemptURL = ""
		return nil
	}
	if m.artworkSongID == cur.ID && (m.artwork != "" || m.coverAttemptURL == cur.Cover) {
		return nil
	}
	if m.coverLoadingID == cur.ID {
		return nil
	}
	m.artwork = ""
	m.artworkSongID = cur.ID
	m.coverLoadingID = cur.ID
	m.coverAttemptURL = cur.Cover
	svc := m.service()
	song := *cur
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		path, err := svc.CoverPath(ctx, song)
		return coverMsg{songID: song.ID, path: path, err: err}
	}
}
