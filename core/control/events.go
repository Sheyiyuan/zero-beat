package control

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"
)

const eventLogCapacity = 256

const (
	// EventUIActivate 在托盘点击等场景下广播，用于唤起处于隐藏状态的 GUI 客户端。
	EventUIActivate = "ui.activate"
	// EventCoreShuttingDown 在 Core Daemon 优雅退出前广播，供前端区分主动退出与意外断连。
	EventCoreShuttingDown = "core.shutting_down"

	// EventPlaybackTrack 在当前曲目变更时广播。
	EventPlaybackTrack = "playback.track"
	// EventPlaybackCover 在当前曲目的本地封面缓存就绪时广播。
	EventPlaybackCover = "playback.cover"
	// EventPlaybackState 在播放状态跳变时广播。
	EventPlaybackState = "playback.state"
	// EventPlaybackSeeked 在播放器跳转进度时广播。
	EventPlaybackSeeked = "playback.seeked"
	// EventPlaybackMode 在播放模式变更时广播。
	EventPlaybackMode = "playback.mode"
	// EventPlaybackSettings 在播放设置项变更时广播。
	EventPlaybackSettings = "playback.settings"
	// EventPlaybackFailed 在播放器进入失败状态时广播。
	EventPlaybackFailed = "playback.failed"

	// EventTrackEnded 在当前曲目自然播完或片段播完时广播。
	EventTrackEnded = "track.ended"
	// EventQueueUpdated 在播放队列成员或顺序变化时广播。
	EventQueueUpdated = "queue.updated"
	// EventQueueEnded 在播完当前曲目且无下一首可续播（如顺序模式播到队尾）时广播。
	EventQueueEnded = "queue.ended"

	// EventLibraryChanged 在歌单或曲库变更时广播。
	EventLibraryChanged = "library.changed"
	// EventTaskChanged 在后台歌单/文件夹任务状态变更时广播。
	EventTaskChanged = "task.changed"
	// EventActivePlaylistChanged 在播放队列关联的歌单变更时广播（保留历史命名）。
	EventActivePlaylistChanged = "active_playlist_changed"
	// EventAuthChanged 在音源账号登录、登出、续期或热重载后广播。
	EventAuthChanged = "auth.changed"
	// EventLyricsChanged 在歌词绑定、解绑、偏移或片段保存变更后广播。
	EventLyricsChanged = "lyrics.changed"
	// EventDownloadChanged 在下载队列、进度、完成或记录变更后广播。
	EventDownloadChanged = "download.changed"
	// EventSyncChanged 在云同步配置、状态、冲突或任务结果变更后广播。
	EventSyncChanged = "sync.changed"
	// EventSettingsChanged 在通用客户端或偏好设置变更时广播。
	EventSettingsChanged = "settings.changed"
)

// Event 是运行中实例记录的一次播放器或控制面变化。
type Event struct {
	Seq  uint64          `json:"seq"`
	Type string          `json:"type"`
	Time time.Time       `json:"time"`
	Data json.RawMessage `json:"data"`
}

// EventBatch 包含游标之后的事件，以及下一次查询的游标。
type EventBatch struct {
	Events []Event `json:"events"`
	Cursor string  `json:"cursor"`
	Reset  string  `json:"reset,omitempty"`
}

// EventLog 保留当前实例最近的事件，可供多个客户端独立读取。
type EventLog struct {
	mu       sync.Mutex
	instance string
	tail     uint64
	events   [eventLogCapacity]Event
	changed  chan struct{}
}

// NewEventLog 为当前实例创建一份独立的事件日志。
func NewEventLog() *EventLog {
	var instance [16]byte
	rand.Read(instance[:])
	return &EventLog{
		instance: hex.EncodeToString(instance[:]),
		changed:  make(chan struct{}),
	}
}

// Append 记录可编码为 JSON 的数据，并唤醒所有等待者。
func (l *EventLog) Append(eventType string, data any) {
	encoded, err := json.Marshal(data)
	if err != nil {
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.tail++
	l.events[(l.tail-1)%eventLogCapacity] = Event{
		Seq:  l.tail,
		Type: eventType,
		Time: time.Now().UTC(),
		Data: encoded,
	}
	close(l.changed)
	l.changed = make(chan struct{})
}

// Read 原子读取事件和等待下一次 Append 的通道。空游标从当前末尾开始。
func (l *EventLog) Read(after string) (EventBatch, <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()

	batch := EventBatch{
		Events: []Event{},
		Cursor: l.instance + ":" + strconv.FormatUint(l.tail, 10),
	}
	if after == "" {
		return batch, l.changed
	}

	instance, position, ok := strings.Cut(after, ":")
	seq, seqErr := strconv.ParseUint(position, 10, 64)
	if !ok || len(instance) != len(l.instance) || seqErr != nil {
		batch.Reset = "invalid_cursor"
		return batch, l.changed
	}
	if _, err := hex.DecodeString(instance); err != nil {
		batch.Reset = "invalid_cursor"
		return batch, l.changed
	}
	if instance != l.instance {
		batch.Reset = "instance_changed"
		return batch, l.changed
	}
	if seq > l.tail {
		batch.Reset = "invalid_cursor"
		return batch, l.changed
	}
	if l.tail-seq > eventLogCapacity {
		batch.Reset = "cursor_expired"
		return batch, l.changed
	}
	if seq < l.tail {
		batch.Events = make([]Event, l.tail-seq)
		for i := range batch.Events {
			event := l.events[(seq+uint64(i))%eventLogCapacity]
			event.Data = bytes.Clone(event.Data)
			batch.Events[i] = event
		}
	}
	return batch, l.changed
}
