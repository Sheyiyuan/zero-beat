//go:build !unix

package control

import (
	"context"
	"encoding/json"
	"time"
)

func SocketPath(dir string) string { return "" }

// Server 在非 Unix 平台没有实现；保留空壳让调用方无需分支。
type Server struct{}

// Listen 在非 Unix 平台返回 ErrUnsupported。
func Listen(dir string, send func(any), events *EventLog) (*Server, error) {
	return nil, ErrUnsupported
}

func ListenRPC(dir string, rpc *RPC) (*Server, error) {
	return nil, ErrUnsupported
}

// Serve 是空实现。
func (s *Server) Serve() {}

// Close 是空实现。
func (s *Server) Close() {}

// Call 在非 Unix 平台返回 ErrUnsupported。
func Call(dir string, req Request, timeout time.Duration) (Reply, error) {
	return Reply{}, ErrUnsupported
}

// ReadEvents 在非 Unix 平台返回 ErrUnsupported。
func ReadEvents(ctx context.Context, dir, after string, follow bool, receive func(EventBatch) error) error {
	return ErrUnsupported
}

func CallRPC(ctx context.Context, dir, method string, params json.RawMessage, receive func(json.RawMessage) error) error {
	return ErrUnsupported
}
