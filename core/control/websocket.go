package control

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const webSocketDiscoveryFile = "control-ws.json"

type webSocketDiscovery struct {
	URL          string `json:"url"`
	QueryToken   string `json:"query_token"`
	CommandToken string `json:"command_token"`
}

// WebSocketServer 提供当前实例的可选本机 WebSocket 入口。
type WebSocketServer struct {
	http      *http.Server
	cancel    context.CancelFunc
	discovery string
	addr      string
	url       string
	info      os.FileInfo
	once      sync.Once
}

// WebSocketOptions 配置本机 WebSocket 控制入口。
type WebSocketOptions struct {
	// Addr 指定监听地址（例如 "127.0.0.1:0" 或 "127.0.0.1:18420"）；为空或 "auto" 时默认使用 "127.0.0.1:0"。
	Addr string
	// Origin 允许直接连接的浏览器 Origin；为空时不放行带 Origin 头的跨站请求。
	Origin string
	// CommandToken 可选的写操作令牌；为空时自动随机生成。
	CommandToken string
	// QueryToken 可选的只读令牌；为空时自动随机生成。
	QueryToken string
}

// ListenWebSocket 在随机回环端口启动 RPC，并以私有文件发布地址和访问令牌。
// origin 可以为空，或指定一个允许直接连接的浏览器 Origin。
func ListenWebSocket(dir, origin string, rpc *RPC) (*WebSocketServer, error) {
	return ListenWebSocketWithOptions(dir, WebSocketOptions{Origin: origin}, rpc)
}

// ListenWebSocketWithOptions 按指定选项启动本机 WebSocket RPC 入口，并写入发现文件。
func ListenWebSocketWithOptions(dir string, opts WebSocketOptions, rpc *RPC) (*WebSocketServer, error) {
	if rpc == nil {
		return nil, errors.New("control: 缺少 WebSocket RPC 分派器")
	}
	origin := opts.Origin
	if origin != "" && !validWebSocketOrigin(origin) {
		return nil, errors.New("control: WebSocket Origin 必须是无路径的 HTTP 或 HTTPS Origin")
	}
	listenAddr := opts.Addr
	if listenAddr == "" || listenAddr == "auto" {
		listenAddr = "127.0.0.1:0"
	}
	listener, err := net.Listen("tcp4", listenAddr)
	if err != nil {
		return nil, fmt.Errorf("control: 监听本机 WebSocket: %w", err)
	}
	addr := listener.Addr().String()
	queryToken := opts.QueryToken
	if queryToken == "" {
		queryToken = rand.Text()
	}
	commandToken := opts.CommandToken
	if commandToken == "" {
		commandToken = rand.Text()
	}
	discovery := webSocketDiscovery{
		URL:          "ws://" + addr + "/rpc",
		QueryToken:   queryToken,
		CommandToken: commandToken,
	}
	path := filepath.Join(dir, webSocketDiscoveryFile)
	info, err := writeWebSocketDiscovery(path, discovery)
	if err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("control: 写入 WebSocket 发现文件: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	upgrader := websocket.Upgrader{
		HandshakeTimeout: DefaultTimeout,
		CheckOrigin: func(r *http.Request) bool {
			origins := r.Header.Values("Origin")
			return len(origins) == 0 || (len(origins) == 1 && origin != "" && origins[0] == origin)
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/rpc", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		serveWebSocket(ctx, conn, rpc, discovery)
	})
	server := &WebSocketServer{
		http: &http.Server{
			Handler:           mux,
			MaxHeaderBytes:    16 << 10,
			ReadHeaderTimeout: DefaultTimeout,
			IdleTimeout:       DefaultTimeout,
		},
		cancel:    cancel,
		discovery: path,
		addr:      addr,
		url:       discovery.URL,
		info:      info,
	}
	go func() { _ = server.http.Serve(listener) }()
	return server, nil
}

// Addr 返回监听地址（host:port）。
func (s *WebSocketServer) Addr() string {
	if s == nil {
		return ""
	}
	return s.addr
}

// URL 返回完整的 WebSocket RPC 地址。
func (s *WebSocketServer) URL() string {
	if s == nil {
		return ""
	}
	return s.url
}

// Close 关闭监听和已升级的连接，并删除本实例写入的发现文件。
func (s *WebSocketServer) Close() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		s.cancel()
		_ = s.http.Close()
		if info, err := os.Lstat(s.discovery); err == nil && os.SameFile(s.info, info) {
			_ = os.Remove(s.discovery)
		}
	})
}

func validWebSocketOrigin(origin string) bool {
	u, err := url.Parse(origin)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" &&
		u.User == nil && u.Path == "" && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" &&
		u.Scheme+"://"+u.Host == origin
}

func writeWebSocketDiscovery(path string, discovery webSocketDiscovery) (os.FileInfo, error) {
	file, err := os.CreateTemp(filepath.Dir(path), ".control-ws-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	if err := json.NewEncoder(file).Encode(discovery); err != nil {
		_ = file.Close()
		return nil, err
	}
	info, statErr := file.Stat()
	if err := errors.Join(statErr, file.Close()); err != nil {
		return nil, err
	}
	return info, os.Rename(file.Name(), path)
}

type webSocketHello struct {
	JSONRPC string                     `json:"jsonrpc"`
	ID      json.RawMessage            `json:"id"`
	Method  string                     `json:"method"`
	Params  map[string]json.RawMessage `json:"params,omitempty"`
}

func authenticateWebSocket(data []byte, discovery webSocketDiscovery) (Access, []byte, json.RawMessage) {
	var hello webSocketHello
	if err := json.Unmarshal(data, &hello); err != nil {
		return AccessQuery, nil, nil
	}
	if !validRPCID(hello.ID) {
		return AccessQuery, nil, nil
	}
	if hello.JSONRPC != "2.0" || hello.Method != MethodCoreHello {
		return AccessQuery, nil, hello.ID
	}
	var token string
	if err := json.Unmarshal(hello.Params["token"], &token); err != nil {
		return AccessQuery, nil, hello.ID
	}
	access := AccessQuery
	switch {
	case subtle.ConstantTimeCompare([]byte(token), []byte(discovery.CommandToken)) == 1:
		access = AccessCommand
	case subtle.ConstantTimeCompare([]byte(token), []byte(discovery.QueryToken)) == 1:
	default:
		return AccessQuery, nil, hello.ID
	}

	// 令牌只在传输层使用，业务分派器只接收已认证的权限。
	delete(hello.Params, "token")
	sanitized, _ := json.Marshal(hello)
	return access, sanitized, hello.ID
}

func serveWebSocket(ctx context.Context, conn *websocket.Conn, rpc *RPC, discovery webSocketDiscovery) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() {
		_ = conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseGoingAway, ""), time.Now().Add(100*time.Millisecond))
		_ = conn.Close()
	})
	defer stop()

	var writeMu sync.Mutex
	write := func(value any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		if err := conn.SetWriteDeadline(time.Now().Add(DefaultTimeout)); err != nil {
			return err
		}
		return conn.WriteJSON(value)
	}
	read := func() ([]byte, error) {
		messageType, data, err := conn.ReadMessage()
		if err != nil {
			return nil, err
		}
		if messageType != websocket.TextMessage {
			return nil, errors.New("control: WebSocket RPC 仅接受文本消息")
		}
		return data, nil
	}

	conn.SetReadLimit(MaxRPCMessage)
	_ = conn.SetReadDeadline(time.Now().Add(DefaultTimeout))
	first, err := read()
	if err != nil {
		return
	}
	access, hello, id := authenticateWebSocket(first, discovery)
	if hello == nil {
		_ = write(RPCResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &RPCError{Code: -32001, Message: "鉴权失败"},
		})
		return
	}
	reply, _ := rpc.Handle(ctx, hello, access)
	if err := write(reply); err != nil || reply.Error != nil {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	var cancelFollow context.CancelFunc
	var followDone <-chan struct{}
	stopFollow := func() {
		if cancelFollow != nil {
			cancelFollow()
			<-followDone
			cancelFollow = nil
		}
	}
	defer func() {
		_ = conn.Close()
		stopFollow()
	}()
	for {
		data, err := read()
		if err != nil {
			return
		}
		reply, after := rpc.Handle(ctx, data, access)
		if after != nil {
			stopFollow()
		}
		if err := write(reply); err != nil {
			return
		}
		if after == nil {
			continue
		}

		followCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		cancelFollow = cancel
		followDone = done
		go func(after string) {
			defer close(done)
			err := rpc.Follow(followCtx, after, func(batch EventBatch) error {
				return write(EventNotification(batch))
			})
			if err != nil && followCtx.Err() == nil {
				_ = conn.Close()
			}
		}(*after)
	}
}
