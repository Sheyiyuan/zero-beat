//go:build unix

package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
)

const socketName = "control.sock"

// SocketPath 返回数据目录下的控制端点路径。
func SocketPath(dir string) string {
	return filepath.Join(dir, socketName)
}

// Server 是 TUI 进程内的控制端点。
type Server struct {
	ln   net.Listener
	path string
	rpc  *RPC
	ctx  context.Context
	stop context.CancelFunc
	once sync.Once
}

// Listen 在 dir 下监听控制端点；send 通常是 tea.Program.Send。
func Listen(dir string, send func(tea.Msg), events *EventLog) (*Server, error) {
	return ListenRPC(dir, NewRPC(send, events))
}

// ListenRPC shares a dispatcher with the other local transports.
func ListenRPC(dir string, rpc *RPC) (*Server, error) {
	path := SocketPath(dir)
	// 崩溃或强杀会留下 socket 文件，监听前先清掉。
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("control: 监听控制端点: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("control: 设置控制端点权限: %w", err)
	}
	ctx, stop := context.WithCancel(context.Background())
	return &Server{ln: ln, path: path, rpc: rpc, ctx: ctx, stop: stop}, nil
}

// Serve 接受控制连接；只有实时事件请求会保持连接。
func (s *Server) Serve() {
	if s == nil {
		return
	}
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *Server) handle(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(DefaultTimeout))

	var message json.RawMessage
	if err := json.NewDecoder(io.LimitReader(conn, MaxRPCMessage)).Decode(&message); err != nil {
		writeResponse(conn, Reply{Err: "请求格式错误: " + err.Error()})
		return
	}
	var header struct {
		JSONRPC json.RawMessage `json:"jsonrpc"`
		Method  json.RawMessage `json:"method"`
	}
	if err := json.Unmarshal(message, &header); err == nil && (len(header.JSONRPC) != 0 || len(header.Method) != 0) {
		s.serveRPC(conn, message)
		return
	}
	var wr wireRequest
	if err := json.Unmarshal(message, &wr); err != nil {
		writeResponse(conn, Reply{Err: "请求格式错误: " + err.Error()})
		return
	}
	kind := Kind(wr.Kind)
	if kind == KindEvents {
		s.serveEvents(conn, wr.After, wr.Follow)
		return
	}
	if !validKind(kind) {
		writeResponse(conn, Reply{Err: fmt.Sprintf("未知控制请求 %q", wr.Kind)})
		return
	}

	req := Request{
		Kind:       kind,
		Key:        wr.Key,
		Text:       wr.Text,
		Force:      wr.Force,
		PlaylistID: wr.PlaylistID,
		Reply:      make(chan Reply, 1),
	}
	if s.ctx.Err() != nil {
		writeResponse(conn, Reply{Err: "实例已退出"})
		return
	}
	if s.rpc.send == nil {
		writeResponse(conn, Reply{Err: "播放会话不可用"})
		return
	}
	// Program.Send 在 Run 开始前会阻塞，所以放到 goroutine 里。
	go s.rpc.send(req)

	var reply Reply
	select {
	case reply = <-req.Reply:
	case <-time.After(replyTimeout):
		reply.Err = "TUI 未响应（可能正在处理其它操作）"
	case <-s.ctx.Done():
		reply.Err = "实例已退出"
	}
	writeResponse(conn, reply)
}

func writeResponse(conn net.Conn, reply Reply) {
	_ = conn.SetWriteDeadline(time.Now().Add(DefaultTimeout))
	resp := Response{
		OK:    reply.Err == "",
		Error: reply.Err,
		Frame: reply.Frame,
		State: reply.State,
	}
	_ = json.NewEncoder(conn).Encode(resp)
}

// Close 停止监听并删除端点文件。
func (s *Server) Close() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		s.stop()
		_ = s.ln.Close()
		_ = os.Remove(s.path)
	})
}

// Call 向运行中的实例发一个请求并等待回应。
func Call(dir string, req Request, timeout time.Duration) (Reply, error) {
	conn, err := dialControl(context.Background(), dir, timeout)
	if err != nil {
		return Reply{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	if err := json.NewEncoder(conn).Encode(req.wire()); err != nil {
		return Reply{}, fmt.Errorf("control: 发送请求: %w", err)
	}
	var resp Response
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return Reply{}, fmt.Errorf("control: 读取回应: %w", err)
	}
	reply := Reply{Frame: resp.Frame, State: resp.State, Err: resp.Error}
	if !resp.OK && reply.Err == "" {
		reply.Err = "实例拒绝了请求"
	}
	return reply, nil
}

func dialControl(ctx context.Context, dir string, timeout time.Duration) (net.Conn, error) {
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "unix", SocketPath(dir))
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
		return nil, ErrNotRunning
	}
	if err != nil {
		return nil, fmt.Errorf("control: 连接实例: %w", err)
	}
	return conn, nil
}
