package app

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sheyiyuan/zero-beat/core/store"
)

// ActivityEventType 枚举全量播放与操作行为事件类型。
type ActivityEventType string

const (
	// 生命周期事件
	EventSessionStart       ActivityEventType = "session_start"
	EventSessionStop        ActivityEventType = "session_stop"
	EventSessionInterrupted ActivityEventType = "session_interrupted"
	EventSessionRestore     ActivityEventType = "session_restore"

	// 播放流转事件
	EventPlayStart     ActivityEventType = "play_start"
	EventPause         ActivityEventType = "pause"
	EventResume        ActivityEventType = "resume"
	EventReplay        ActivityEventType = "replay"
	EventSeek          ActivityEventType = "seek"
	EventTrackComplete ActivityEventType = "track_complete"
	EventTrackSkip     ActivityEventType = "track_skip"
	EventPlayStop      ActivityEventType = "play_stop"
	EventPlayFailed    ActivityEventType = "play_failed"

	// 队列操作事件
	EventQueueAdd     ActivityEventType = "queue_add"
	EventQueueRemove  ActivityEventType = "queue_remove"
	EventQueueReorder ActivityEventType = "queue_reorder"
	EventQueueClear   ActivityEventType = "queue_clear"

	// 播控策略事件
	EventModeChange    ActivityEventType = "mode_change"
	EventQualityChange ActivityEventType = "quality_change"
	EventSleepTimerSet ActivityEventType = "sleep_timer_set"

	// 曲库偏好信号事件
	EventPlaylistAdd ActivityEventType = "playlist_add"
	EventSongHide    ActivityEventType = "song_hide"
	EventSongUnhide  ActivityEventType = "song_unhide"
	EventAliasSet    ActivityEventType = "alias_set"
	EventClipEdit    ActivityEventType = "clip_edit"
	EventTrackLike   ActivityEventType = "track_like"
	EventFMTrash     ActivityEventType = "fm_trash"
)

const (
	defaultHeartbeatInterval = 5 * time.Second
	seekCoalesceWindow       = 400 * time.Millisecond
)

var (
	activityIDMu   sync.Mutex
	activityLastMS int64
	activityLastLo uint64
)

// NewActivityID 生成单调递增、字典序近似时间序且跨设备唯一的事件/播放 ID。
// 格式为 12 位小写 hex 毫秒时间戳 + '-' + 16 位小写 hex 随机单调后缀。
func NewActivityID(ts time.Time) string {
	ms := ts.UnixMilli()
	if ms < 0 {
		ms = 0
	}
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	rnd := binary.BigEndian.Uint64(buf[:])

	activityIDMu.Lock()
	if ms < activityLastMS {
		ms = activityLastMS
	}
	if ms == activityLastMS {
		activityLastLo++
		rnd = activityLastLo
	} else {
		activityLastMS = ms
		activityLastLo = rnd
	}
	activityIDMu.Unlock()

	return fmt.Sprintf("%012x-%016x", ms&0xffffffffffff, rnd)
}

type activePlayState struct {
	playID            string
	song              store.Song
	playlistID        string
	origin            string
	state             string // idle / buffering / playing / paused
	startedAt         int64
	playingSince      time.Time
	playedMS          int64
	positionMS        int64
	durationMS        int64
	pauseCount        int
	replayCount       int
	seekCount         int
	switchedRepeatOne bool
	afterRestart      bool
}

type pendingSeekState struct {
	active     bool
	playID     string
	song       store.Song
	playlistID string
	fromMS     int64
	toMS       int64
	durationMS int64
	lastAt     time.Time
}

type recorderJob struct {
	event      *store.ActivityEvent
	run        *store.PlayRun
	checkpoint *store.SessionCheckpoint
	interrupt  *interruptJob
	flushCh    chan struct{}
}

type interruptJob struct {
	playID   string
	endedAt  int64
	playedMS int64
	fallback store.PlayRun
}

// ActivityRecorder 是线程安全的统一行为事件记录器：
// 追踪真实出声时长、合并连续 Seek、管理单行会话心跳哨兵并异步顺序落盘。
type ActivityRecorder struct {
	store    *store.Store
	deviceID string
	client   string

	mu                sync.Mutex
	nowFn             func() time.Time
	heartbeatInterval time.Duration
	lastHeartbeatAt   time.Time

	sessionID        string
	started          bool
	closed           bool
	active           *activePlayState
	pendingSeek      pendingSeekState
	lastPausedSongID string
	lastPausedAt     int64
	lastPausedPosMS  int64

	jobs chan recorderJob
	wg   sync.WaitGroup
}

// NewActivityRecorder 创建事件记录器；st 为 nil 时所有记录安全退化为无操作。
func NewActivityRecorder(st *store.Store, deviceID, client string) *ActivityRecorder {
	r := &ActivityRecorder{
		store:             st,
		deviceID:          strings.TrimSpace(deviceID),
		client:            strings.TrimSpace(client),
		nowFn:             time.Now,
		heartbeatInterval: defaultHeartbeatInterval,
	}
	if st != nil {
		r.jobs = make(chan recorderJob, 1024)
		r.wg.Add(1)
		go r.writeLoop()
	}
	return r
}

// SetClock 注入自定义时钟（用于确定性测试）。
func (r *ActivityRecorder) SetClock(fn func() time.Time) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if fn != nil {
		r.nowFn = fn
	} else {
		r.nowFn = time.Now
	}
	r.mu.Unlock()
}

// SetHeartbeatInterval 调整检查点心跳节流间隔。
func (r *ActivityRecorder) SetHeartbeatInterval(d time.Duration) {
	if r == nil || d <= 0 {
		return
	}
	r.mu.Lock()
	r.heartbeatInterval = d
	r.mu.Unlock()
}

func (r *ActivityRecorder) nowLocked() time.Time {
	if r.nowFn != nil {
		return r.nowFn()
	}
	return time.Now()
}

func (r *ActivityRecorder) writeLoop() {
	defer r.wg.Done()
	const maxBatch = 128
	const coalesceWindow = 150 * time.Millisecond
	batch := make([]recorderJob, 0, maxBatch)
	for first := range r.jobs {
		batch = append(batch[:0], first)
		urgent := first.isUrgent()
	drainNow:
		for len(batch) < maxBatch {
			select {
			case next, ok := <-r.jobs:
				if !ok {
					break drainNow
				}
				batch = append(batch, next)
				if next.isUrgent() {
					urgent = true
				}
			default:
				break drainNow
			}
		}
		if !urgent && len(batch) < maxBatch {
			timer := time.NewTimer(coalesceWindow)
		waitMore:
			for len(batch) < maxBatch {
				select {
				case next, ok := <-r.jobs:
					if !ok {
						break waitMore
					}
					batch = append(batch, next)
					if next.isUrgent() {
						break waitMore
					}
				case <-timer.C:
					break waitMore
				}
			}
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
		r.processBatch(batch)
	}
}

func (j recorderJob) isUrgent() bool {
	return j.flushCh != nil || j.checkpoint != nil || j.run != nil || j.interrupt != nil
}

func (r *ActivityRecorder) processBatch(batch []recorderJob) {
	var pendingEvents []store.ActivityEvent
	flushEvents := func() {
		if len(pendingEvents) == 0 {
			return
		}
		_, _ = r.store.AppendActivityEvents(pendingEvents)
		pendingEvents = pendingEvents[:0]
	}

	// 同批内多个 checkpoint 只需保留最后一个（若中间无 flushCh 屏障），避免重复覆盖同一单行。
	var lastCP *store.SessionCheckpoint
	flushCP := func() {
		if lastCP == nil {
			return
		}
		_ = r.store.SaveSessionCheckpoint(*lastCP)
		lastCP = nil
	}

	for _, job := range batch {
		if job.event != nil {
			pendingEvents = append(pendingEvents, *job.event)
		}
		if job.interrupt != nil {
			flushEvents()
			_ = r.store.MarkPlayRunInterrupted(job.interrupt.playID, job.interrupt.endedAt, job.interrupt.playedMS, job.interrupt.fallback)
		}
		if job.run != nil {
			flushEvents()
			_ = r.store.UpsertPlayRun(*job.run)
		}
		if job.checkpoint != nil {
			cp := *job.checkpoint
			lastCP = &cp
		}
		if job.flushCh != nil {
			flushEvents()
			flushCP()
			close(job.flushCh)
		}
	}
	flushEvents()
	flushCP()
}

func (r *ActivityRecorder) enqueueLocked(job recorderJob) {
	if r.store == nil || r.closed || r.jobs == nil {
		return
	}
	r.jobs <- job
}

// Flush 冲刷未落盘的连续 Seek 并等待此前所有异步写入落入 SQLite。
func (r *ActivityRecorder) Flush() {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	if r.closed || r.jobs == nil {
		r.mu.Unlock()
		return
	}
	r.flushPendingSeekLocked(r.nowLocked())
	ch := make(chan struct{})
	r.jobs <- recorderJob{flushCh: ch}
	r.mu.Unlock()
	<-ch
}

// Close 刷新并停止后台写入协程；重复调用幂等安全。
func (r *ActivityRecorder) Close() {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.flushPendingSeekLocked(r.nowLocked())
	r.closed = true
	if r.jobs != nil {
		close(r.jobs)
	}
	r.mu.Unlock()
	r.wg.Wait()
}

// SessionID 返回当前会话 ID。
func (r *ActivityRecorder) SessionID() string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sessionID
}

// HasActivePlay 返回当前是否存在未结算的活跃播放实例。
func (r *ActivityRecorder) HasActivePlay() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active != nil && r.active.playID != ""
}

// ActiveSongID 返回当前活跃播放的曲目 ID（无活跃播放返回空串）。
func (r *ActivityRecorder) ActiveSongID() string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active == nil {
		return ""
	}
	return r.active.song.ID
}

// StartSession 开启会话并检查上次心跳哨兵：
// 若上次未优雅退出且处于 playing/buffering，则自动补录 session_interrupted 并结算 play_runs；
// 若上次优雅退出且处于 paused，则记住曲目以便重启后续播打标 after_restart。
func (r *ActivityRecorder) StartSession() error {
	if r == nil || r.store == nil {
		return nil
	}
	cp, hasCP, err := r.store.LoadSessionCheckpoint()
	if err != nil {
		return err
	}

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	now := r.nowLocked()
	nowMS := now.UnixMilli()
	r.sessionID = NewActivityID(now)
	r.started = true
	r.lastHeartbeatAt = now

	if hasCP {
		if !cp.CleanShutdown && (cp.State == "playing" || cp.State == "buffering") {
			intTS := cp.UpdatedAt
			if intTS <= 0 {
				intTS = nowMS
			}
			intTime := time.UnixMilli(intTS)
			ev := store.ActivityEvent{
				ID:         NewActivityID(intTime),
				TS:         intTS,
				SessionID:  cp.SessionID,
				PlayID:     cp.PlayID,
				DeviceID:   r.deviceID,
				Client:     r.client,
				EventType:  string(EventSessionInterrupted),
				SongID:     cp.SongID,
				PlaylistID: cp.PlaylistID,
				PositionMS: cp.PositionMS,
				DurationMS: cp.DurationMS,
				SongTitle:  cp.SongTitle,
				SongArtist: cp.SongArtist,
				SongSource: cp.SongSource,
				Payload: encodePayload(map[string]any{
					"reason":    "hard_exit",
					"state":     cp.State,
					"played_ms": cp.PlayedMS,
				}),
			}
			var ij *interruptJob
			if cp.PlayID != "" {
				ij = &interruptJob{
					playID:   cp.PlayID,
					endedAt:  intTS,
					playedMS: cp.PlayedMS,
					fallback: store.PlayRun{
						PlayID:     cp.PlayID,
						SessionID:  cp.SessionID,
						DeviceID:   r.deviceID,
						SongID:     cp.SongID,
						PlaylistID: cp.PlaylistID,
						StartedAt:  intTS,
						EndedAt:    intTS,
						PlayedMS:   cp.PlayedMS,
						DurationMS: cp.DurationMS,
						EndReason:  "interrupted",
						SongTitle:  cp.SongTitle,
						SongArtist: cp.SongArtist,
						SongSource: cp.SongSource,
					},
				}
			}
			r.enqueueLocked(recorderJob{event: &ev, interrupt: ij})
		} else if cp.CleanShutdown && cp.State == "paused" && cp.SongID != "" {
			r.lastPausedSongID = cp.SongID
			r.lastPausedAt = cp.UpdatedAt
			r.lastPausedPosMS = cp.PositionMS
		}
	}

	startEv := store.ActivityEvent{
		ID:        NewActivityID(now),
		TS:        nowMS,
		SessionID: r.sessionID,
		DeviceID:  r.deviceID,
		Client:    r.client,
		EventType: string(EventSessionStart),
	}
	nextCP := store.SessionCheckpoint{
		SessionID:     r.sessionID,
		State:         "idle",
		UpdatedAt:     nowMS,
		CleanShutdown: false,
	}
	r.enqueueLocked(recorderJob{event: &startEv, checkpoint: &nextCP})
	r.mu.Unlock()
	r.Flush()
	return nil
}

// StopSession 优雅结算当前未结束的播放、写入 session_stop、标记 clean_shutdown=1 并关闭记录器。
func (r *ActivityRecorder) StopSession() {
	if r == nil || r.store == nil {
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	now := r.nowLocked()
	nowMS := now.UnixMilli()
	r.flushPendingSeekLocked(now)

	state := "idle"
	payload := map[string]any{}
	var (
		run    *store.PlayRun
		song   store.Song
		playID string
		plID   string
		posMS  int64
		durMS  int64
		played int64
	)
	if r.active != nil {
		r.settlePlayingLocked(now)
		state = r.active.state
		if state == "" {
			state = "idle"
		}
		song = r.active.song
		playID = r.active.playID
		plID = r.active.playlistID
		posMS = r.active.positionMS
		durMS = r.active.durationMS
		played = r.active.playedMS

		settled := r.buildPlayRunLocked("stopped", nowMS)
		run = &settled
		payload["played_ms"] = played
		r.active = nil
	}
	payload["state"] = state

	stopEv := store.ActivityEvent{
		ID:         NewActivityID(now),
		TS:         nowMS,
		SessionID:  r.sessionID,
		PlayID:     playID,
		DeviceID:   r.deviceID,
		Client:     r.client,
		EventType:  string(EventSessionStop),
		SongID:     song.ID,
		PlaylistID: plID,
		PositionMS: posMS,
		DurationMS: durMS,
		SongTitle:  song.Title,
		SongArtist: song.Artist,
		SongSource: song.Source,
		Payload:    encodePayload(payload),
	}

	cp := store.SessionCheckpoint{
		SessionID:     r.sessionID,
		State:         "idle",
		UpdatedAt:     nowMS,
		CleanShutdown: true,
	}
	if state == "paused" && song.ID != "" {
		cp.State = "paused"
		cp.PlayID = playID
		cp.SongID = song.ID
		cp.PlaylistID = plID
		cp.PositionMS = posMS
		cp.DurationMS = durMS
		cp.PlayedMS = played
		cp.SongTitle = song.Title
		cp.SongArtist = song.Artist
		cp.SongSource = song.Source
	}

	r.enqueueLocked(recorderJob{event: &stopEv, run: run, checkpoint: &cp})
	r.mu.Unlock()
	r.Close()
}

// RecordSessionRestore 记录启动时恢复上次队列/曲目。
func (r *ActivityRecorder) RecordSessionRestore(song store.Song, playlistID string, posMS int64) {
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
	nowMS := now.UnixMilli()
	payload := map[string]any{}
	if r.lastPausedSongID != "" && r.lastPausedSongID == song.ID {
		payload["after_restart"] = true
		if r.lastPausedAt > 0 && nowMS >= r.lastPausedAt {
			payload["paused_gap_ms"] = nowMS - r.lastPausedAt
		}
	}
	ev := r.newSongEventLocked(now, EventSessionRestore, "", song, playlistID, posMS, songDurationMS(song, 0), payload)
	r.enqueueLocked(recorderJob{event: &ev})
}

func songDurationMS(song store.Song, overrideMS int64) int64 {
	if overrideMS > 0 {
		return overrideMS
	}
	if song.Duration > 0 {
		return int64(song.Duration) * 1000
	}
	return 0
}

func encodePayload(m map[string]any) string {
	if len(m) == 0 {
		return ""
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(raw)
}
