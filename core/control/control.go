// Package control 提供运行中零拍（Zero Beat）实例的本地控制通道，供读帧、读事件、RPC 调用和注入按键使用。
//
// 通道在数据目录里开一个 Unix socket（以及可选的本机 WebSocket 入口）；实例锁保证同一数据目录只有一个实例，
// 所以控制端不需要在多个候选实例里做选择。
package control

import (
	"encoding/json"
	"errors"
	"time"
)

var (
	// ErrUnsupported 表示当前平台没有控制通道实现。
	ErrUnsupported = errors.New("control: 当前平台不支持控制通道")
	// ErrNotRunning 表示没有可连接的控制端点。
	ErrNotRunning = errors.New("control: 没有正在运行的 zero-beat 实例")
)

// Kind 是控制请求类型。
type Kind string

const (
	// KindFrame 只读取当前帧与状态。
	KindFrame Kind = "frame"
	// KindKey 注入一个按键，命名与 keymap.toml 一致。
	KindKey Kind = "key"
	// KindType 把一段文本逐字符送进当前输入态。
	KindType Kind = "type"
	// KindEvents 读取或持续订阅播放事件。
	KindEvents Kind = "events"
	// KindLibraryChanged 通知实例刷新另一个本机进程提交的歌单变更。
	KindLibraryChanged Kind = "library_changed"
)

// Request 由控制端投递给事件循环；Reply 必须带缓冲，避免服务端阻塞。
type Request struct {
	Kind       Kind
	Key        string
	Text       string
	Force      bool
	PlaylistID string
	Reply      chan Reply
}

// Reply 是实例对控制请求的回应。
type Reply struct {
	Frame string
	State json.RawMessage
	Err   string
}

// Response 是线上的响应体。
type Response struct {
	OK    bool            `json:"ok"`
	Error string          `json:"error,omitempty"`
	Frame string          `json:"frame,omitempty"`
	State json.RawMessage `json:"state,omitempty"`
	Batch *EventBatch     `json:"batch,omitempty"`
}

type wireRequest struct {
	Kind       string `json:"kind"`
	Key        string `json:"key,omitempty"`
	Text       string `json:"text,omitempty"`
	Force      bool   `json:"force,omitempty"`
	PlaylistID string `json:"playlist_id,omitempty"`
	After      string `json:"after,omitempty"`
	Follow     bool   `json:"follow,omitempty"`
}

func (r Request) wire() wireRequest {
	return wireRequest{Kind: string(r.Kind), Key: r.Key, Text: r.Text, Force: r.Force, PlaylistID: r.PlaylistID}
}

func validKind(k Kind) bool {
	switch k {
	case KindFrame, KindKey, KindType, KindLibraryChanged:
		return true
	}
	return false
}

// replyTimeout 是等待事件循环回应的上限。
const replyTimeout = 3 * time.Second

// DefaultTimeout 是控制端调用端点的默认超时。
//
// 必须大于 replyTimeout：服务端忙时会等到 replyTimeout 才回一条「未响应」，
// 客户端若在同一时刻超时，用户只会看到底层的 i/o timeout，看不到这条提示。
const DefaultTimeout = replyTimeout + 2*time.Second
