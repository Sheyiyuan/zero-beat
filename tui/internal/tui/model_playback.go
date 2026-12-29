package tui

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/audio"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

type playMode = player.Mode

const (
	modeListLoop = player.ModeListLoop
	modeLoopOne  = player.ModeLoopOne
	modeShuffle  = player.ModeShuffle
	modeOrdered  = player.ModeOrdered
)

// modeCount 是 p 键循环的模式数量，跟着最后一个枚举值走。
const modeCount = modeOrdered + 1

func (m *Model) handleEngineEvent(ev audio.Event) (tea.Model, tea.Cmd) {
	if m.engine != nil && (ev.State == audio.StateEnded || ev.State == audio.StateFailed) && m.engine.State() != ev.State {
		return m, waitEngineCmd(m.engine.Events())
	}
	current := m.current
	var res player.EventResult
	m.withController(func(c *player.Controller) { res = c.HandleEvent(ev) })
	switch {
	case res.Retry:
		m.setNotice("播放中断，正在重新解析并重试…", true)
		return m, tea.Batch(
			m.playSongCmdAt(res.Song, res.StartAt, m.retryCount),
			waitEngineCmd(m.engine.Events()),
		)
	case res.Ended:
		if m.clip != nil {
			return m, waitEngineCmd(m.engine.Events())
		}
		if m.recordPlaybackEnd() && m.mode == modeOrdered && len(m.queue) > 0 && m.queueIdx == len(m.queue)-1 {
			m.appendTrackEvent("queue_ended", "")
		}
		return m, tea.Batch(m.advance(), waitEngineCmd(m.engine.Events()))
	case res.Err != nil:
		m.recordPlaybackFailure(current, "stream_failed", res.Err)
		m.setError(res.Err)
	}
	return m, waitEngineCmd(m.engine.Events())
}

func (m *Model) handleStream(msg streamMsg) (tea.Model, tea.Cmd) {
	if !m.awaitingStream || msg.request != m.playRequest {
		return m, nil
	}
	m.releasePlaybackResolver()
	song := store.NormalizeSong(msg.song)
	m.syncSongComp(song.ID)
	duration := msg.stream.Duration
	if duration == 0 && song.Duration > 0 {
		duration = time.Duration(song.Duration) * time.Second
	}
	clip, preview := m.playbackClip(song, duration)
	startAt := clampClipStart(msg.startAt, clip, duration)

	var res player.PlayResult
	m.withController(func(c *player.Controller) {
		res = c.CompletePlay(m.ctx, msg.request, song, msg.stream, startAt, msg.retry, clip, preview, msg.err)
	})
	switch {
	case res.Stale:
		return m, nil
	case res.Retry:
		m.setNotice("解析播放地址失败，正在重试…", true)
		return m, m.playSongCmdAt(res.Song, res.StartAt, res.RetryCount)
	case res.Err != nil:
		code := "start_failed"
		if msg.err != nil {
			code = "resolve_failed"
		}
		m.recordPlaybackFailure(&song, code, res.Err)
		m.setNotice("解析播放地址失败："+res.Err.Error(), true)
		return m, nil
	}
	return m, m.finishStart(res.Song, res.Stream, clip)
}

// playbackClip 返回当前曲目应使用的片段；编辑器打开时用整首预览。
func (m *Model) playbackClip(song store.Song, duration time.Duration) (store.Clip, bool) {
	clip := sanitizeClip(m.loadClip(song.ID), duration)
	preview := false
	if m.clip != nil && m.clip.songID == song.ID {
		m.clip.previewing = true
		clip = store.Clip{}
		preview = true
	}
	return clip, preview
}

// startStream 把已解析的音频流交给控制器并刷新界面状态。
func (m *Model) startStream(song store.Song, stream source.Stream, startAt time.Duration) tea.Cmd {
	song = store.NormalizeSong(song)
	m.syncSongComp(song.ID)
	if m.clip != nil && m.clip.songID != song.ID {
		m.clip = nil
	}
	duration := stream.Duration
	if duration == 0 && song.Duration > 0 {
		duration = time.Duration(song.Duration) * time.Second
	}
	m.activityStartPlay(song, startAt, duration.Milliseconds())
	clip, preview := m.playbackClip(song, duration)
	startAt = clampClipStart(startAt, clip, duration)

	m.cancelPlaybackRequest("superseded")
	m.beginPlaybackRequest(song, m.playRequest+1, 0, false)
	var res player.PlayResult
	m.withController(func(c *player.Controller) {
		res = c.PlayResolved(m.ctx, song, stream, startAt, clip, preview)
	})
	if res.Err != nil {
		m.recordPlaybackFailure(&song, "start_failed", res.Err)
		m.setError(res.Err)
		return nil
	}
	return m.finishStart(res.Song, res.Stream, clip)
}

func (m *Model) clearLyrics() {
	m.lyricBase = nil
	m.lyricLines = nil
	m.lyricSelection = nil
	m.lyricIdx = -1
	m.lyricSource = ""
	m.lyricLoaded = false
	m.lyricOffsetMS = 0
	m.lyricOffsetKey = store.BindingAuto
	m.lyricBound = false
	m.lyricDegraded = false
	m.lyricWarning = ""
	m.followLyricLine()
}

func (m *Model) finishStart(song store.Song, stream source.Stream, clip store.Clip) tea.Cmd {
	m.recordPlaybackStart(song)
	durMS := stream.Duration.Milliseconds()
	if durMS <= 0 && song.Duration > 0 {
		durMS = int64(song.Duration) * 1000
	}
	m.activityMarkPlaying(song, durMS)
	// 自动切歌（队列推进、预解析）也要收起上一首的歌词来源浮层。
	if m.lyricBind != nil && m.lyricBind.song.ID != song.ID {
		m.lyricBind = nil
	}
	m.setActiveClip(song.ID, clip)
	m.clearLyrics()
	quality := stream.Quality
	if quality == "" {
		quality = "未知音质"
	}
	m.setNotice("正在播放 · "+quality, false)
	cmds := []tea.Cmd{m.lyricsCmd(song), m.prefetchNextCmd(), m.playingTrackDetailsCmd(song)}
	if likeCmd := m.refreshLikeStatusCmd(song); likeCmd != nil {
		cmds = append(cmds, likeCmd)
	}
	if m.inHistoryPlaylist() {
		cmds = append(cmds, m.loadHistoryCmd(true))
	}
	return tea.Batch(cmds...)
}

func (m *Model) playSong(song store.Song) tea.Cmd {
	return m.playSongAt(song, 0)
}

func (m *Model) playSongAt(song store.Song, startAt time.Duration) tea.Cmd {
	song = store.NormalizeSong(song)
	if m.isDaemonClient() {
		return m.daemonPlaySong(song, startAt)
	}
	// 绑定浮层只服务打开时那首歌；切歌后关掉，避免误绑。
	if m.lyricBind != nil && m.lyricBind.song.ID != song.ID {
		m.lyricBind = nil
	}
	m.clip = nil
	m.clipSongID = ""
	m.clipCache = store.Clip{}
	m.clearLyrics()
	m.activityStartPlay(song, startAt, int64(song.Duration)*1000)
	cmd := m.playSongCmdAt(song, startAt, 0)
	m.persistQueue()
	return cmd
}

// setMode 切换播放模式；进入/离开随机模式时重建队列顺序。
func (m *Model) setMode(next playMode) tea.Cmd {
	if next == m.mode {
		return nil
	}
	if m.isDaemonClient() {
		return m.daemonRPCCmd("player.mode", map[string]string{
			"mode": eventPlayMode(next),
		}, "播放模式："+next.String())
	}
	previous := m.mode
	if next == modeShuffle {
		m.modeBeforeShuffle = m.mode
	}
	var shuffled, restored bool
	m.withQueueChange("reorder", func(c *player.Controller) {
		shuffled, restored = c.SetMode(next)
	})
	m.service().SaveMode(int(m.mode))
	if previous != m.mode {
		m.activityModeChange(previous, m.mode)
		m.PlaybackEvents().Append("play_mode_changed", struct {
			PreviousMode string `json:"previous_mode"`
			Mode         string `json:"mode"`
		}{PreviousMode: eventPlayMode(previous), Mode: eventPlayMode(m.mode)})
	}
	label := m.mode.String()
	if shuffled {
		label += "（队列已洗牌）"
	}
	if restored {
		label += "（队列已恢复）"
	}
	if shuffled || restored {
		m.persistQueue()
	}
	m.setNotice("播放模式："+label, false)
	// 面板打开时立刻同步图标；sysCommandMsg 之后还会再发布一次，第二次是空操作。
	m.publishNowPlaying()
	return nil
}

// advance 按播放模式前进到下一首；列表循环/顺序模式优先使用预解析结果。
func (m *Model) advance() tea.Cmd {
	if m.isDaemonClient() {
		return m.daemonRPCCmd("player.next", nil, "")
	}
	wasEnded := m.state == audio.StateEnded
	var song store.Song
	var ok bool
	m.withController(func(c *player.Controller) { song, _, ok = c.Next() })
	if !ok {
		// 只有自然播完才提示；手动在队尾按下一首保持安静。
		if m.mode == modeOrdered && len(m.queue) > 0 && m.state == audio.StateEnded {
			m.setNotice("已播放到队尾", false)
		}
		return nil
	}
	if !wasEnded {
		m.activitySkip("next", "user")
	}
	// 队列页游标跟随播放索引，避免切歌后「正在播放」与选中行错位。
	m.queueCursor = m.queueIdx
	if m.mode == modeListLoop || m.mode == modeOrdered {
		if s, has := m.takePrefetch(song); has {
			return m.startStream(song, s, 0)
		}
	}
	return m.playSong(song)
}

// rewind 回到上一首。
func (m *Model) rewind() tea.Cmd {
	if m.isDaemonClient() {
		return m.daemonRPCCmd("player.prev", nil, "")
	}
	var song store.Song
	var ok bool
	m.withController(func(c *player.Controller) { song, _, ok = c.Prev() })
	if !ok {
		return nil
	}
	m.activitySkip("prev", "user")
	m.queueCursor = m.queueIdx
	return m.playSong(song)
}

// togglePlayback 统一处理「起播 / 暂停 / 继续」。恢复出来的会话在第一次 space 时才起播。
func (m *Model) togglePlayback() tea.Cmd {
	if m.isDaemonClient() {
		return m.daemonRPCCmd("player.toggle", nil, "")
	}
	wasPaused := m.state == audio.StatePaused
	var res player.ToggleResult
	m.withController(func(c *player.Controller) { res = c.Toggle() })
	switch res.Action {
	case player.ToggleNone:
		return nil
	case player.ToggleBusy:
		m.setNotice("正在缓冲，请稍候…", false)
		return nil
	case player.TogglePaused:
		m.recordPlaybackPause("user")
		return nil
	case player.ToggleResumed:
		m.recordPlaybackResume()
		return nil
	case player.ToggleNeedPlay:
		if res.Song.ID == "" {
			return nil
		}
		m.activityStartPlay(res.Song, res.StartAt, int64(res.Song.Duration)*1000)
		cmd := m.playSongCmdAt(res.Song, res.StartAt, 0)
		if wasPaused {
			m.playbackRequest.reason = "resumed"
		}
		return cmd
	}
	return nil
}

func (m *Model) restartCurrentTrack() tea.Cmd {
	clip := m.activeClip()
	if m.isDaemonClient() && m.current != nil {
		// 后台的 playback.seeked 广播请求位置，直接发送片段起点以免进度和歌词跳到 0。
		clip = sanitizeClip(m.loadClip(m.current.ID), m.duration)
	}
	start := clipStart(clip)
	notice := "已回到曲目开头"
	if start > 0 {
		notice = "已回到片段起点"
	}
	if !m.isDaemonClient() && m.current != nil {
		fromMS := m.position.Milliseconds()
		cmd := m.seekPositionMode(start, true, notice, true)
		m.activityReplay(fromMS)
		return cmd
	}
	return m.seekPosition(start, true, notice)
}

// seekTo 跳到绝对位置；沿用 seekBy 的片段限制与过期续签逻辑。
func (m *Model) seekTo(target time.Duration) tea.Cmd {
	return m.seekPosition(target, true, "")
}

// seekBy 跳转；地址临近过期时顺手续签，避免 seek 触发 403。
func (m *Model) seekBy(delta time.Duration) tea.Cmd {
	return m.seekPosition(delta, false, "")
}

func (m *Model) seekPosition(position time.Duration, absolute bool, notice string) tea.Cmd {
	return m.seekPositionMode(position, absolute, notice, false)
}

func (m *Model) seekPositionMode(position time.Duration, absolute bool, notice string, isReplay bool) tea.Cmd {
	if m.current == nil {
		return nil
	}
	if m.awaitingStream {
		m.setNotice("正在缓冲，暂时不能跳转", false)
		return nil
	}
	if m.isDaemonClient() {
		return m.daemonSeek(position, absolute, notice)
	}
	// 片段编辑时的整首预览属于编辑器交互，先交给 clip 逻辑处理。
	if m.clip != nil {
		target := position
		if !absolute {
			target += m.clipPosition()
		}
		if handled, cmd := m.previewForSeek(target); handled {
			return cmd
		}
	}
	wasPaused := m.state == audio.StatePaused
	var previous time.Duration
	var res player.SeekResult
	m.withController(func(c *player.Controller) {
		previous = c.LivePosition()
		delta := position
		if absolute {
			delta -= previous
		}
		res = c.Seek(m.ctx, delta, m.clipCache, m.clip != nil)
	})
	switch res.Action {
	case player.ToggleBusy:
		m.setNotice("正在缓冲，暂时不能跳转", false)
		return nil
	case player.ToggleNeedPlay:
		if wasPaused {
			// Keep an expired paused stream silent. Explicit resume resolves it
			// again from the updated queue position.
			if m.engine != nil {
				m.engine.Stop()
			}
			m.state, m.resumeAt = audio.StatePaused, res.StartAt
			m.persistQueue()
			break
		}
		m.setNotice("播放地址即将过期或跳转失败，正在重新解析…", true)
		cmd := m.playSongCmdAt(res.Song, res.StartAt, 0)
		m.playbackRequest.seekFrom = &previous
		return cmd
	}
	if !isReplay {
		m.recordPlaybackSeek(previous, 0)
	}
	m.syncLyricIndex()
	if res.Clamped {
		m.setNotice("已限制在当前片段内", false)
	} else if notice != "" {
		m.setNotice(notice, false)
	}
	return nil
}

func (m *Model) changeVolume(delta float64) tea.Cmd {
	if m.isDaemonClient() {
		v := clamp01(m.volume + delta)
		m.volume = v
		return m.daemonRPCCmd("player.volume", map[string]float64{"volume": v}, fmt.Sprintf("音量 %d%%", int(v*100)))
	}
	m.setPlaybackVolume(m.volume + delta)
	m.setNotice(fmt.Sprintf("音量 %d%%", int(m.volume*100)), false)
	return nil
}

func (m *Model) toggleMute() tea.Cmd {
	if m.isDaemonClient() {
		next := !m.muted
		m.muted = next
		notice := fmt.Sprintf("取消静音 · 音量 %d%%", int(m.volume*100))
		if next {
			notice = "已静音 · " + m.firstKey(keymap.Mute) + " 恢复"
		}
		return m.daemonSetSetting("muted", next, notice)
	}
	m.withController(func(c *player.Controller) { c.ToggleMute() })
	if m.muted {
		m.setNotice("已静音 · "+m.firstKey(keymap.Mute)+" 恢复", false)
	} else {
		m.setNotice(fmt.Sprintf("取消静音 · 音量 %d%%", int(m.volume*100)), false)
	}
	return nil
}

func (m *Model) cycleQuality() tea.Cmd {
	if m.isDaemonClient() {
		next := source.QualityAuto
		switch m.quality {
		case source.QualityAuto:
			next = source.QualityHigh
		case source.QualityHigh:
			next = source.QualityLossless
		default:
			next = source.QualityAuto
		}
		m.quality = next
		return m.daemonSetSetting("quality", qualityName(next), "音质偏好："+m.qualityPrefLabel()+"（下一首生效）")
	}
	prevQuality := m.quality
	m.withController(func(c *player.Controller) { c.CycleQuality() })
	m.service().SaveQuality(m.quality)
	m.activityQualityChange(prevQuality, m.quality)
	m.setNotice("音质偏好："+m.qualityPrefLabel()+"（下一首生效）", false)
	return nil
}

func (m *Model) cycleSleep() tea.Cmd {
	if m.isDaemonClient() {
		return m.daemonCycleSleep()
	}
	var until time.Time
	m.withController(func(c *player.Controller) { until = c.CycleSleep() })
	m.activitySleepTimerSet(until)
	if until.IsZero() {
		m.setNotice("睡眠定时已关闭", false)
		return nil
	}
	m.setNotice(fmt.Sprintf("睡眠定时：%d 分钟后暂停", int(time.Until(until).Minutes())), false)
	return nil
}

func (m *Model) changeComp(delta float64) tea.Cmd {
	if m.isDaemonClient() {
		next := clampFloat(m.compDB+delta, -20, 12)
		m.compDB = next
		return m.daemonSetSetting("comp_db", next, fmt.Sprintf("全局音量补偿 %+.0f dB", next))
	}
	next := m.compDB + delta
	m.withController(func(c *player.Controller) { c.SetCompDB(next) })
	m.service().SaveCompDB(m.compDB)
	m.setNotice(fmt.Sprintf("全局音量补偿 %+.0f dB", m.compDB), false)
	return nil
}

// changeSongComp 调整当前曲目的额外补偿；它叠加在全局补偿之上，只影响这首歌。
func (m *Model) changeSongComp(delta float64) tea.Cmd {
	if m.current == nil {
		m.setNotice("先播放一首歌，再调单曲音量补偿", true)
		return nil
	}
	if m.isDaemonClient() {
		next := clampFloat(m.songCompDB+delta, -12, 12)
		m.songCompDB = next
		notice := fmt.Sprintf("单曲音量补偿 %+.0f dB（全局 %+.0f dB）", next, m.compDB)
		if next == 0 {
			notice = fmt.Sprintf("单曲音量补偿 0 dB（跟随全局 %+.0f dB）", m.compDB)
		}
		return m.daemonSetSetting("song_comp_db", next, notice)
	}
	songID := m.current.ID
	next := m.songCompDB + delta
	m.withController(func(c *player.Controller) { c.SetSongCompDB(next) })
	m.service().SaveSongCompDB(songID, m.songCompDB)
	if m.songCompDB == 0 {
		m.setNotice(fmt.Sprintf("单曲音量补偿 0 dB（跟随全局 %+.0f dB）", m.compDB), false)
		return nil
	}
	m.setNotice(fmt.Sprintf("单曲音量补偿 %+.0f dB（全局 %+.0f dB）", m.songCompDB, m.compDB), false)
	return nil
}

// syncSongComp 在切歌时读取该曲目的额外补偿并应用；没有设置时回到 0。
func (m *Model) syncSongComp(songID string) {
	m.songCompDB = m.service().SongCompDB(songID)
	m.withController(func(c *player.Controller) { c.SetSongCompDB(m.songCompDB) })
}

func (m *Model) autoGainSupported() bool {
	if m.isDaemonClient() {
		if m.daemonAutoGainSupported != nil {
			return *m.daemonAutoGainSupported
		}
		return true
	}
	return m.engine == nil || m.engine.AutoGainSupported()
}

// toggleAutoGain 开关自动响度均衡；当前曲目在播放/暂停中时立即重新起播应用。
func (m *Model) toggleAutoGain() tea.Cmd {
	if !m.autoGainSupported() {
		m.setNotice("当前 ffmpeg 不提供 loudnorm，无法开启自动响度均衡", true)
		return nil
	}
	if m.isDaemonClient() {
		next := !m.autoGain
		state := "关闭"
		if next {
			state = "开启"
		}
		return m.daemonSetSetting("auto_gain", next, "自动响度均衡已"+state)
	}
	next := !m.autoGain
	ok := false
	m.withController(func(c *player.Controller) { ok = c.SetAutoGain(next) })
	if !ok {
		m.setNotice("当前 ffmpeg 不提供 loudnorm，无法开启自动响度均衡", true)
		return nil
	}
	m.service().SaveAutoGain(m.autoGain)
	state := "关闭"
	if m.autoGain {
		state = "开启"
	}
	if m.current != nil && (m.state == audio.StatePlaying || m.state == audio.StatePaused) {
		pos := m.position
		paused := m.state == audio.StatePaused
		clip := m.activeClip()
		restarted := false
		m.withController(func(c *player.Controller) {
			restarted = c.RestartWithClip(m.ctx, clip, pos, paused)
		})
		if restarted {
			m.setNotice("自动响度均衡已"+state+"（当前曲目已重新起播）", false)
			return nil
		}
	}
	m.setNotice("自动响度均衡已"+state+"（下一首生效）", false)
	return nil
}

func (m *Model) shiftLyrics(deltaMS int) tea.Cmd {
	if len(m.lyricBase) == 0 {
		m.setNotice("当前没有歌词可调整", true)
		return nil
	}
	offset := m.lyricOffsetMS + deltaMS
	if offset < -10000 {
		offset = -10000
	}
	if offset > 10000 {
		offset = 10000
	}
	m.lyricOffsetMS = offset
	m.lyricLines = lyrics.Clone(m.lyricBase, offset)
	m.lyricIdx = lyrics.ActiveIndex(m.lyricLines, int(m.position/time.Millisecond))
	if m.lyricFollow {
		m.lyricFocus = m.lyricIdx
	}
	if m.current != nil {
		key := m.lyricOffsetKey
		if key == "" {
			key = store.BindingAuto
		}
		m.service().SaveLyricOffset(m.current.ID, key, offset)
	}
	m.setNotice(fmt.Sprintf("歌词偏移 %+.1f 秒", float64(offset)/1000), false)
	return nil
}

func (m *Model) resetLyricOffset() tea.Cmd {
	if m.lyricOffsetMS == 0 {
		return nil
	}
	return m.shiftLyrics(-m.lyricOffsetMS)
}

// qualityLabel 返回当前音轨档位。
func (m *Model) qualityLabel() string {
	if m.awaitingStream {
		return "解析中"
	}
	var quality string
	m.withController(func(c *player.Controller) { quality = c.CurrentQuality() })
	if quality != "" {
		return quality
	}
	if m.demoQuality != "" {
		return m.demoQuality
	}
	return "—"
}

// qualityPrefLabel 返回音质偏好档位。
func (m *Model) qualityPrefLabel() string {
	return m.quality.Label()
}
