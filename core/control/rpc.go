package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// MaxRPCMessage limits the size of one request on either transport.
const MaxRPCMessage = 1 << 20

const (
	// MethodCoreHello 返回服务端支持的 RPC 方法与 API 版本。
	MethodCoreHello = "core.hello"
	// MethodCoreInfo 返回运行中 Core Daemon 的基础信息。
	MethodCoreInfo = "core.info"
	// MethodCoreShutdown 请求 Core Daemon 优雅退出。
	MethodCoreShutdown = "core.shutdown"
	// MethodCoreTrayAcquire 请求在当前连接存活期间接管系统托盘展示权（连接断开即自动归还）。
	MethodCoreTrayAcquire = "core.tray.acquire"
	// MethodAuthReload 从本地持久化存储热重载各音源账号会话。
	MethodAuthReload = "auth.reload"
	// MethodPlayerSpeed 设置播放倍速（0.5–2.0）。
	MethodPlayerSpeed = "player.speed"
)

// CoreInfo 描述运行中的 Core Daemon 实例信息，由 core.info 返回。
type CoreInfo struct {
	Version      string   `json:"version"`
	PID          int      `json:"pid"`
	DataDir      string   `json:"data_dir"`
	SocketPath   string   `json:"socket_path"`
	WSAddr       string   `json:"ws_addr,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// Access describes the methods available to an authenticated connection.
type Access uint8

const (
	AccessQuery Access = iota
	AccessCommand
)

var queryMethods = []string{
	MethodCoreInfo,
	"auth.sources", "auth.accounts",
	"plugins.list",
	"player.state", "player.queue", "player.like_status", "events.read", "events.subscribe", "settings.get",
	"library.playlists", "library.songs", "library.song.get", "library.refs", "library.remote",
	"library.playlist.manage", "library.video_parts",
	"library.lyrics.get", "library.tags.get", "library.tags.untagged", "library.tags.list", "library.alias.get",
	"lyrics.get", "lyrics.candidates", "lyrics.preview", "lyrics.providers",
	"clip.get",
	"download.list", "download.tasks",
	"sync.status", "sync.conflicts", "sync.conflict_version", "sync.archives", "sync.archive_text",
	"search.local", "search.query", "search.semantic", "source.open_link",
	"content.comments", "content.related", "browse.roots", "browse.page", "browse.parse", "browse.profiles",
	"tasks.list", "tasks.batch_result", "tasks.folder_result",
	"history.recent", "history.events", "history.stats",
}

var commandMethods = []string{
	MethodCoreShutdown,
	MethodCoreTrayAcquire,
	MethodAuthReload,
	"auth.login.start", "auth.login.poll", "auth.login.cancel", "auth.logout",
	"plugins.install", "plugins.enable", "plugins.reload", "plugins.remove",
	"player.play", "player.pause", "player.resume", "player.toggle", "player.stop",
	"player.next", "player.prev", "player.seek", "player.volume", MethodPlayerSpeed, "player.mode", "player.fm", "player.like", "player.fm_trash", "settings.set",
	"player.enqueue", "player.insert_next", "player.queue_move", "player.queue_remove", "player.queue_clear",
	"library.batch", "library.create", "library.rename", "library.delete", "library.refresh", "library.remove_song",
	"library.batch.start", "library.refs.set", "library.import_remote", "library.import_browse", "library.unlock", "library.folder.start",
	"library.tags.set", "library.alias.set",
	"library.playlist.hide", "library.playlist.parts_mode",
	"lyrics.bind", "lyrics.unbind", "lyrics.offset",
	"clip.begin", "clip.edit",
	"download.start", "download.action",
	"sync.action",
	"tasks.cancel",
}

// RPCError is the JSON-RPC error returned to an external caller.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *RPCError) Error() string { return e.Message }

func InvalidParams(message string) *RPCError { return &RPCError{Code: -32602, Message: message} }
func Conflict(message string) *RPCError      { return &RPCError{Code: -32009, Message: message} }

func Failed(err error) *RPCError {
	if err == nil {
		return nil
	}
	return &RPCError{Code: -32000, Message: err.Error()}
}

// DecodeParams decodes an optional object. Callers validate required values.
func DecodeParams(raw json.RawMessage, target any) *RPCError {
	if len(raw) == 0 {
		return nil
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, target) != nil {
		return InvalidParams("参数必须是有效的 JSON 对象")
	}
	return nil
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type RPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type RPCNotification struct {
	JSONRPC string     `json:"jsonrpc"`
	Method  string     `json:"method"`
	Params  EventBatch `json:"params"`
}

func EventNotification(batch EventBatch) RPCNotification {
	return RPCNotification{JSONRPC: "2.0", Method: "events.batch", Params: batch}
}

// Invocation is handed to the running runtime. Reply has room for one outcome.
type Invocation struct {
	Context context.Context
	Method  string
	Params  json.RawMessage
	Reply   chan Outcome
}

type Outcome struct {
	Result any
	Error  *RPCError
}

func (i Invocation) Respond(result any, err *RPCError) {
	select {
	case i.Reply <- Outcome{Result: result, Error: err}:
	default:
	}
}

// TrayLeaseHandler acquires a tray ownership lease for the given owner name.
// It returns a release callback (invoked when the lease connection closes)
// and the resulting active lease count.
type TrayLeaseHandler func(owner string) (release func(), activeCount int, err *RPCError)

// RPC owns the shared method dispatch, access checks and event log.
type RPC struct {
	send      func(any)
	events    *EventLog
	trayLease TrayLeaseHandler
}

func NewRPC(send func(any), events *EventLog) *RPC {
	return &RPC{send: send, events: events}
}

// SetTrayLeaseHandler registers the handler for persistent core.tray.acquire leases.
func (r *RPC) SetTrayLeaseHandler(fn TrayLeaseHandler) {
	if r == nil {
		return
	}
	r.trayLease = fn
}

type rpcFollow struct {
	eventsAfter *string
	release     func()
}

// Handle processes one request. A non-nil cursor asks the transport to start a stream after the response.
func (r *RPC) Handle(ctx context.Context, data []byte, access Access) (RPCResponse, *string) {
	resp, follow := r.handle(ctx, data, access, false)
	return resp, follow.eventsAfter
}

func (r *RPC) handle(ctx context.Context, data []byte, access Access, allowLease bool) (RPCResponse, rpcFollow) {
	response := RPCResponse{JSONRPC: "2.0", ID: json.RawMessage("null")}
	if !json.Valid(data) {
		response.Error = &RPCError{Code: -32700, Message: "JSON 请求格式无效"}
		return response, rpcFollow{}
	}
	var request rpcRequest
	if err := json.Unmarshal(data, &request); err != nil || !validRPCID(request.ID) {
		response.Error = &RPCError{Code: -32600, Message: "需要带 id 的 JSON-RPC 请求"}
		return response, rpcFollow{}
	}
	response.ID = request.ID
	if request.JSONRPC != "2.0" || request.Method == "" {
		response.Error = &RPCError{Code: -32600, Message: "需要 JSON-RPC 2.0 和方法名"}
		return response, rpcFollow{}
	}
	var params map[string]json.RawMessage
	if err := DecodeParams(request.Params, &params); err != nil {
		response.Error = err
		return response, rpcFollow{}
	}
	if request.Method == MethodCoreHello {
		commands := []string{}
		if access == AccessCommand {
			commands = slices.Clone(commandMethods)
		}
		response.Result = struct {
			API     int      `json:"api"`
			Query   []string `json:"query"`
			Command []string `json:"command"`
		}{API: 1, Query: slices.Clone(queryMethods), Command: commands}
		return response, rpcFollow{}
	}
	if slices.Contains(commandMethods, request.Method) {
		if access != AccessCommand {
			response.Error = &RPCError{Code: -32001, Message: "当前连接只有查询权限"}
			return response, rpcFollow{}
		}
	} else if !slices.Contains(queryMethods, request.Method) {
		response.Error = &RPCError{Code: -32601, Message: "未知方法"}
		return response, rpcFollow{}
	}

	switch request.Method {
	case "events.read", "events.subscribe":
		resp, after := r.eventRequest(request, response)
		return resp, rpcFollow{eventsAfter: after}
	case MethodCoreTrayAcquire:
		return r.trayLeaseRequest(ctx, request, response, allowLease)
	default:
		timeout := methodTimeout(request.Method)
		callCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		outcome := r.invoke(callCtx, request)
		response.Result, response.Error = outcome.Result, outcome.Error
		if response.Error != nil {
			response.Result = nil
		} else if response.Result == nil {
			response.Result = struct{}{}
		}
		return response, rpcFollow{}
	}
}

func (r *RPC) trayLeaseRequest(ctx context.Context, request rpcRequest, response RPCResponse, allowLease bool) (RPCResponse, rpcFollow) {
	var params struct {
		Owner string `json:"owner"`
	}
	if err := DecodeParams(request.Params, &params); err != nil {
		response.Error = err
		return response, rpcFollow{}
	}
	if !allowLease {
		response.Error = &RPCError{Code: -32010, Message: "core.tray.acquire 仅支持本机 Unix socket 持久连接"}
		return response, rpcFollow{}
	}
	if r.trayLease == nil {
		response.Error = &RPCError{Code: -32010, Message: "当前实例不支持托盘接管租约"}
		return response, rpcFollow{}
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			response.Error = &RPCError{Code: -32010, Message: "请求已取消或服务正在关闭"}
			return response, rpcFollow{}
		}
	}
	release, activeCount, rpcErr := r.trayLease(strings.TrimSpace(params.Owner))
	if rpcErr != nil {
		response.Error = rpcErr
		return response, rpcFollow{}
	}
	response.Result = struct {
		Acquired     bool `json:"acquired"`
		ActiveLeases int  `json:"active_leases"`
	}{
		Acquired:     true,
		ActiveLeases: activeCount,
	}
	return response, rpcFollow{release: release}
}

func methodTimeout(method string) time.Duration {
	switch method {
	case "player.fm", "player.like", "player.fm_trash", "player.like_status":
		return 20 * time.Second
	}
	namespace, _, _ := strings.Cut(method, ".")
	switch namespace {
	case "library", "search", "content", "browse", "history", "auth", "plugins", "lyrics", "clip", "download", "sync":
		return 20 * time.Second
	}
	return DefaultTimeout
}

func validRPCID(id json.RawMessage) bool {
	return len(id) > 0 && (id[0] == '"' || id[0] == '-' || (id[0] >= '0' && id[0] <= '9'))
}

func (r *RPC) invoke(ctx context.Context, request rpcRequest) Outcome {
	if r.send == nil {
		return Outcome{Error: &RPCError{Code: -32010, Message: "播放会话不可用"}}
	}
	invocation := Invocation{
		Context: ctx, Method: request.Method, Params: request.Params, Reply: make(chan Outcome, 1),
	}
	go r.send(invocation)
	select {
	case outcome := <-invocation.Reply:
		return outcome
	case <-ctx.Done():
		return Outcome{Error: &RPCError{Code: -32010, Message: "请求已取消或等待会话响应超时"}}
	}
}

func (r *RPC) eventRequest(request rpcRequest, response RPCResponse) (RPCResponse, *string) {
	var params struct {
		After string `json:"after"`
	}
	if err := DecodeParams(request.Params, &params); err != nil {
		response.Error = err
		return response, nil
	}
	if r.events == nil {
		response.Error = &RPCError{Code: -32010, Message: "当前实例未启用播放事件"}
		return response, nil
	}
	if request.Method == "events.subscribe" {
		if params.After == "" {
			batch, _ := r.events.Read("")
			params.After = batch.Cursor
		}
		response.Result = struct{}{}
		return response, &params.After
	}
	batch, _ := r.events.Read(params.After)
	response.Result = batch
	return response, nil
}

// Follow emits the initial batch and subsequent updates until canceled.
func (r *RPC) Follow(ctx context.Context, after string, emit func(EventBatch) error) error {
	if r.events == nil {
		return errors.New("当前实例未启用播放事件")
	}
	for ctx.Err() == nil {
		batch, changed := r.events.Read(after)
		if err := emit(batch); err != nil {
			return err
		}
		after = batch.Cursor
		select {
		case <-changed:
		case <-ctx.Done():
		}
	}
	return ctx.Err()
}
