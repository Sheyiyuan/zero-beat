package app

import (
	"time"

	"github.com/sheyiyuan/zero-beat/core/store"
)

// StartPlay 开启一轮新的播放实例（若上一首尚未结算则自动补记 track_skip）。
func (r *ActivityRecorder) StartPlay(song store.Song, playlistID, origin string, startPosMS, durationMS int64) string {
	if r == nil || r.store == nil {
		return ""
	}
	song = store.NormalizeSong(song)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ""
	}
	now := r.nowLocked()
	nowMS := now.UnixMilli()
	r.flushPendingSeekLocked(now)

	if r.active != nil {
		r.finishActiveLocked(now, EventTrackSkip, "skipped", r.active.positionMS, map[string]any{
			"direction": "switch",
			"reason":    "switch",
		})
	}

	afterRestart := false
	var pausedGapMS int64
	if r.lastPausedSongID != "" && r.lastPausedSongID == song.ID {
		afterRestart = true
		if r.lastPausedAt > 0 && nowMS >= r.lastPausedAt {
			pausedGapMS = nowMS - r.lastPausedAt
		}
	}
	// 一旦发生新的起播（无论是否同一首），消费掉上次暂停退出上下文。
	r.lastPausedSongID = ""
	r.lastPausedAt = 0
	r.lastPausedPosMS = 0

	durMS := songDurationMS(song, durationMS)
	playID := NewActivityID(now)
	r.active = &activePlayState{
		playID:       playID,
		song:         song,
		playlistID:   playlistID,
		origin:       origin,
		state:        "buffering",
		startedAt:    nowMS,
		positionMS:   max(0, startPosMS),
		durationMS:   durMS,
		afterRestart: afterRestart,
	}

	payload := map[string]any{}
	if origin != "" {
		payload["origin"] = origin
	}
	if afterRestart {
		payload["after_restart"] = true
		payload["paused_gap_ms"] = pausedGapMS
	}
	ev := r.newSongEventLocked(now, EventPlayStart, playID, song, playlistID, max(0, startPosMS), durMS, payload)
	run := r.buildPlayRunLocked("playing", 0)
	cp := r.buildCheckpointLocked(nowMS, false)
	r.lastHeartbeatAt = now
	r.enqueueLocked(recorderJob{event: &ev, run: &run, checkpoint: &cp})
	return playID
}

// MarkPlaying 在引擎真正开始出声时调用，启动真实播放时长累加。
func (r *ActivityRecorder) MarkPlaying(posMS, durationMS int64) {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.active == nil {
		return
	}
	now := r.nowLocked()
	if posMS >= 0 {
		r.active.positionMS = posMS
	}
	if durationMS > r.active.durationMS {
		r.active.durationMS = durationMS
	}
	if r.active.state == "playing" && !r.active.playingSince.IsZero() {
		return
	}
	r.active.state = "playing"
	r.active.playingSince = now
	run := r.buildPlayRunLocked("playing", 0)
	cp := r.buildCheckpointLocked(now.UnixMilli(), false)
	r.lastHeartbeatAt = now
	r.enqueueLocked(recorderJob{run: &run, checkpoint: &cp})
}

// RecordPause 记录暂停并停止真实出声时长累加。
func (r *ActivityRecorder) RecordPause(posMS int64, reason string) {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.active == nil {
		return
	}
	now := r.nowLocked()
	r.flushPendingSeekLocked(now)
	r.settlePlayingLocked(now)
	if posMS >= 0 {
		r.active.positionMS = posMS
	}
	if r.active.state != "paused" {
		r.active.pauseCount++
	}
	r.active.state = "paused"

	payload := map[string]any{"played_ms": r.active.playedMS}
	if reason != "" {
		payload["reason"] = reason
	}
	ev := r.newSongEventLocked(now, EventPause, r.active.playID, r.active.song, r.active.playlistID, r.active.positionMS, r.active.durationMS, payload)
	run := r.buildPlayRunLocked("playing", 0)
	cp := r.buildCheckpointLocked(now.UnixMilli(), false)
	r.lastHeartbeatAt = now
	r.enqueueLocked(recorderJob{event: &ev, run: &run, checkpoint: &cp})
}

// RecordResume 记录从暂停继续播放。
func (r *ActivityRecorder) RecordResume(posMS int64) {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.active == nil {
		return
	}
	now := r.nowLocked()
	r.flushPendingSeekLocked(now)
	if posMS >= 0 {
		r.active.positionMS = posMS
	}
	r.active.state = "playing"
	r.active.playingSince = now

	payload := map[string]any{"played_ms": r.active.playedMS}
	if r.active.afterRestart {
		payload["after_restart"] = true
	}
	ev := r.newSongEventLocked(now, EventResume, r.active.playID, r.active.song, r.active.playlistID, r.active.positionMS, r.active.durationMS, payload)
	run := r.buildPlayRunLocked("playing", 0)
	cp := r.buildCheckpointLocked(now.UnixMilli(), false)
	r.lastHeartbeatAt = now
	r.enqueueLocked(recorderJob{event: &ev, run: &run, checkpoint: &cp})
}

// RecordReplay 记录在当前播放实例内从头重播。
func (r *ActivityRecorder) RecordReplay(posMS int64) {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.active == nil {
		return
	}
	now := r.nowLocked()
	r.flushPendingSeekLocked(now)
	wasPlaying := r.active.state == "playing" && !r.active.playingSince.IsZero()
	r.settlePlayingLocked(now)
	r.active.replayCount++
	r.active.positionMS = 0
	if wasPlaying {
		r.active.playingSince = now
	}
	payload := map[string]any{
		"from_ms":      max(0, posMS),
		"replay_count": r.active.replayCount,
		"played_ms":    r.active.playedMS,
	}
	ev := r.newSongEventLocked(now, EventReplay, r.active.playID, r.active.song, r.active.playlistID, 0, r.active.durationMS, payload)
	run := r.buildPlayRunLocked("playing", 0)
	cp := r.buildCheckpointLocked(now.UnixMilli(), false)
	r.lastHeartbeatAt = now
	r.enqueueLocked(recorderJob{event: &ev, run: &run, checkpoint: &cp})
}

// RecordSeek 记录进度拖拽，400ms 内的连续拖拽合并为单条事件（保留最初 from_ms 与最终 to_ms）。
// Seek 本身不把跳跃的进度差算进真实播放时长。
func (r *ActivityRecorder) RecordSeek(fromMS, toMS int64) {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.active == nil {
		return
	}
	now := r.nowLocked()
	wasPlaying := r.active.state == "playing" && !r.active.playingSince.IsZero()
	r.settlePlayingLocked(now)
	if wasPlaying {
		r.active.playingSince = now
	}
	fromMS = max(0, fromMS)
	toMS = max(0, toMS)
	r.active.positionMS = toMS

	if r.pendingSeek.active && r.pendingSeek.playID == r.active.playID && now.Sub(r.pendingSeek.lastAt) <= seekCoalesceWindow {
		r.pendingSeek.toMS = toMS
		r.pendingSeek.lastAt = now
		r.pendingSeek.durationMS = r.active.durationMS
		return
	}
	r.flushPendingSeekLocked(now)
	r.pendingSeek = pendingSeekState{
		active:     true,
		playID:     r.active.playID,
		song:       r.active.song,
		playlistID: r.active.playlistID,
		fromMS:     fromMS,
		toMS:       toMS,
		durationMS: r.active.durationMS,
		lastAt:     now,
	}
}

// CompletePlay 结算自然播完（或片段播完）的当前播放。
func (r *ActivityRecorder) CompletePlay(posMS int64, reason string) {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.active == nil {
		return
	}
	now := r.nowLocked()
	r.flushPendingSeekLocked(now)
	payload := map[string]any{}
	if reason != "" {
		payload["reason"] = reason
	}
	r.finishActiveLocked(now, EventTrackComplete, "completed", posMS, payload)
}

// SkipPlay 结算因切歌（next/prev/switch）中止的当前播放。
func (r *ActivityRecorder) SkipPlay(direction, reason string, posMS int64) {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.active == nil {
		return
	}
	now := r.nowLocked()
	r.flushPendingSeekLocked(now)
	payload := map[string]any{}
	if direction != "" {
		payload["direction"] = direction
	}
	if reason != "" {
		payload["reason"] = reason
	}
	r.finishActiveLocked(now, EventTrackSkip, "skipped", posMS, payload)
}

// StopPlay 结算显式停止的当前播放。
func (r *ActivityRecorder) StopPlay(posMS int64, reason string) {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.active == nil {
		return
	}
	now := r.nowLocked()
	r.flushPendingSeekLocked(now)
	payload := map[string]any{}
	if reason != "" {
		payload["reason"] = reason
	}
	r.finishActiveLocked(now, EventPlayStop, "stopped", posMS, payload)
}

// FailPlay 结算播放失败的当前播放。
func (r *ActivityRecorder) FailPlay(posMS int64, errMsg string) {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.active == nil {
		return
	}
	now := r.nowLocked()
	r.flushPendingSeekLocked(now)
	payload := map[string]any{}
	if errMsg != "" {
		payload["error"] = errMsg
	}
	r.finishActiveLocked(now, EventPlayFailed, "failed", posMS, payload)
}

// RecordModeChange 记录播放模式切换；切到 repeat_one 时同步标记当前活跃 play_run。
func (r *ActivityRecorder) RecordModeChange(fromMode, toMode string) {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	now := r.nowLocked()
	payload := map[string]any{"from": fromMode, "to": toMode}
	var (
		playID string
		song   store.Song
		plID   string
		posMS  int64
		durMS  int64
		run    *store.PlayRun
	)
	if r.active != nil {
		playID = r.active.playID
		song = r.active.song
		plID = r.active.playlistID
		posMS = r.active.positionMS
		durMS = r.active.durationMS
		if toMode == "repeat_one" && !r.active.switchedRepeatOne {
			r.active.switchedRepeatOne = true
			updated := r.buildPlayRunLocked("playing", 0)
			run = &updated
		}
	}
	ev := r.newSongEventLocked(now, EventModeChange, playID, song, plID, posMS, durMS, payload)
	r.enqueueLocked(recorderJob{event: &ev, run: run})
}

// RecordQualityChange 记录音质偏好切换。
func (r *ActivityRecorder) RecordQualityChange(fromQuality, toQuality string) {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	now := r.nowLocked()
	var (
		playID string
		song   store.Song
		plID   string
		posMS  int64
		durMS  int64
	)
	if r.active != nil {
		playID = r.active.playID
		song = r.active.song
		plID = r.active.playlistID
		posMS = r.active.positionMS
		durMS = r.active.durationMS
	}
	ev := r.newSongEventLocked(now, EventQualityChange, playID, song, plID, posMS, durMS, map[string]any{
		"from": fromQuality,
		"to":   toQuality,
	})
	r.enqueueLocked(recorderJob{event: &ev})
}

// RecordSleepTimerSet 记录睡眠定时器设置（minutes=0 表示取消）。
func (r *ActivityRecorder) RecordSleepTimerSet(minutes float64) {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	now := r.nowLocked()
	var (
		playID string
		song   store.Song
		plID   string
		posMS  int64
		durMS  int64
	)
	if r.active != nil {
		playID = r.active.playID
		song = r.active.song
		plID = r.active.playlistID
		posMS = r.active.positionMS
		durMS = r.active.durationMS
	}
	ev := r.newSongEventLocked(now, EventSleepTimerSet, playID, song, plID, posMS, durMS, map[string]any{
		"minutes": minutes,
	})
	r.enqueueLocked(recorderJob{event: &ev})
}

// RecordQueueEvent 记录队列操作事件（add / remove / reorder / clear）。
func (r *ActivityRecorder) RecordQueueEvent(evType ActivityEventType, song *store.Song, payload map[string]any) {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	now := r.nowLocked()
	var target store.Song
	if song != nil {
		target = store.NormalizeSong(*song)
	}
	ev := r.newSongEventLocked(now, evType, "", target, "", 0, songDurationMS(target, 0), payload)
	r.enqueueLocked(recorderJob{event: &ev})
}

// RecordLibraryEvent 记录曲库偏好信号事件（playlist_add / song_hide / song_unhide / alias_set / clip_edit）。
func (r *ActivityRecorder) RecordLibraryEvent(evType ActivityEventType, song store.Song, playlistID string, payload map[string]any) {
	if r == nil || r.store == nil {
		return
	}
	song = store.NormalizeSong(song)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	now := r.nowLocked()
	ev := r.newSongEventLocked(now, evType, "", song, playlistID, 0, songDurationMS(song, 0), payload)
	r.enqueueLocked(recorderJob{event: &ev})
}

// Heartbeat 节流刷新 session_checkpoint（默认至少间隔 5s），避免高频写放大。
func (r *ActivityRecorder) Heartbeat(posMS int64) {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	now := r.nowLocked()
	if r.pendingSeek.active && now.Sub(r.pendingSeek.lastAt) > seekCoalesceWindow {
		r.flushPendingSeekLocked(now)
	}
	if r.active == nil {
		return
	}
	if posMS >= 0 {
		r.active.positionMS = posMS
	}
	if !r.lastHeartbeatAt.IsZero() && now.Sub(r.lastHeartbeatAt) < r.heartbeatInterval {
		return
	}
	if r.active.state == "playing" && !r.active.playingSince.IsZero() {
		r.settlePlayingLocked(now)
		r.active.playingSince = now
	}
	r.lastHeartbeatAt = now
	run := r.buildPlayRunLocked("playing", 0)
	cp := r.buildCheckpointLocked(now.UnixMilli(), false)
	r.enqueueLocked(recorderJob{run: &run, checkpoint: &cp})
}

func (r *ActivityRecorder) settlePlayingLocked(now time.Time) {
	if r.active == nil || r.active.playingSince.IsZero() {
		return
	}
	if delta := now.Sub(r.active.playingSince).Milliseconds(); delta > 0 {
		r.active.playedMS += delta
	}
	r.active.playingSince = time.Time{}
}

func (r *ActivityRecorder) flushPendingSeekLocked(now time.Time) {
	if !r.pendingSeek.active {
		return
	}
	ps := r.pendingSeek
	r.pendingSeek = pendingSeekState{}

	ts := ps.lastAt
	if ts.IsZero() {
		ts = now
	}
	var run *store.PlayRun
	if r.active != nil && r.active.playID == ps.playID {
		r.active.seekCount++
		updated := r.buildPlayRunLocked("playing", 0)
		run = &updated
	}
	ev := r.newSongEventLocked(ts, EventSeek, ps.playID, ps.song, ps.playlistID, ps.toMS, ps.durationMS, map[string]any{
		"from_ms": ps.fromMS,
		"to_ms":   ps.toMS,
	})
	r.enqueueLocked(recorderJob{event: &ev, run: run})
}

func (r *ActivityRecorder) finishActiveLocked(now time.Time, evType ActivityEventType, endReason string, posMS int64, payload map[string]any) {
	r.settlePlayingLocked(now)
	if posMS >= 0 {
		r.active.positionMS = posMS
	}
	if payload == nil {
		payload = map[string]any{}
	}
	payload["played_ms"] = r.active.playedMS

	nowMS := now.UnixMilli()
	ev := r.newSongEventLocked(now, evType, r.active.playID, r.active.song, r.active.playlistID, r.active.positionMS, r.active.durationMS, payload)
	run := r.buildPlayRunLocked(endReason, nowMS)
	r.active = nil
	cp := store.SessionCheckpoint{
		SessionID:     r.sessionID,
		State:         "idle",
		UpdatedAt:     nowMS,
		CleanShutdown: false,
	}
	r.lastHeartbeatAt = now
	r.enqueueLocked(recorderJob{event: &ev, run: &run, checkpoint: &cp})
}

func (r *ActivityRecorder) buildPlayRunLocked(endReason string, endedAt int64) store.PlayRun {
	a := r.active
	return store.PlayRun{
		PlayID:            a.playID,
		SessionID:         r.sessionID,
		DeviceID:          r.deviceID,
		SongID:            a.song.ID,
		PlaylistID:        a.playlistID,
		Origin:            a.origin,
		StartedAt:         a.startedAt,
		EndedAt:           endedAt,
		PlayedMS:          a.playedMS,
		DurationMS:        a.durationMS,
		EndReason:         endReason,
		PauseCount:        a.pauseCount,
		ReplayCount:       a.replayCount,
		SeekCount:         a.seekCount,
		SwitchedRepeatOne: a.switchedRepeatOne,
		AfterRestart:      a.afterRestart,
		SongTitle:         a.song.Title,
		SongArtist:        a.song.Artist,
		SongSource:        a.song.Source,
	}
}

func (r *ActivityRecorder) buildCheckpointLocked(nowMS int64, clean bool) store.SessionCheckpoint {
	cp := store.SessionCheckpoint{
		SessionID:     r.sessionID,
		State:         "idle",
		UpdatedAt:     nowMS,
		CleanShutdown: clean,
	}
	if r.active != nil {
		cp.PlayID = r.active.playID
		cp.SongID = r.active.song.ID
		cp.PlaylistID = r.active.playlistID
		cp.State = r.active.state
		cp.PositionMS = r.active.positionMS
		cp.DurationMS = r.active.durationMS
		cp.PlayedMS = r.active.playedMS
		cp.SongTitle = r.active.song.Title
		cp.SongArtist = r.active.song.Artist
		cp.SongSource = r.active.song.Source
	}
	return cp
}

func (r *ActivityRecorder) newSongEventLocked(ts time.Time, evType ActivityEventType, playID string, song store.Song, playlistID string, posMS, durMS int64, payload map[string]any) store.ActivityEvent {
	return store.ActivityEvent{
		ID:         NewActivityID(ts),
		TS:         ts.UnixMilli(),
		SessionID:  r.sessionID,
		PlayID:     playID,
		DeviceID:   r.deviceID,
		Client:     r.client,
		EventType:  string(evType),
		SongID:     song.ID,
		PlaylistID: playlistID,
		PositionMS: max(0, posMS),
		DurationMS: max(0, durMS),
		SongTitle:  song.Title,
		SongArtist: song.Artist,
		SongSource: song.Source,
		Payload:    encodePayload(payload),
	}
}

func (s *Service) recordLibraryEvent(evType ActivityEventType, song store.Song, playlistID string, payload map[string]any) {
	if s == nil {
		return
	}
	rec := s.Activity()
	if rec == nil {
		return
	}
	song = store.NormalizeSong(song)
	if song.ID != "" && (song.Title == "" || song.Source == "") && s.store != nil {
		if loaded, err := s.store.Song(song.ID); err == nil {
			song = loaded
		}
	}
	rec.RecordLibraryEvent(evType, song, playlistID, payload)
}
