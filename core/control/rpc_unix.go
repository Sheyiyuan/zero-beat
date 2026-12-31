//go:build unix

package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"time"
)

func (s *Server) serveRPC(conn net.Conn, message json.RawMessage) {
	response, follow := s.rpc.handle(s.ctx, message, AccessCommand, true)
	if follow.release != nil {
		defer follow.release()
	}
	encoder := json.NewEncoder(conn)
	_ = conn.SetWriteDeadline(time.Now().Add(DefaultTimeout))
	if err := encoder.Encode(response); err != nil {
		return
	}
	if follow.release != nil {
		// 持久租约连接：清除读超时并阻塞等待对端断开或服务关闭，退出时 defer 立即归还租约。
		_ = conn.SetReadDeadline(time.Time{})
		stop := context.AfterFunc(s.ctx, func() { _ = conn.Close() })
		defer stop()
		var buf [64]byte
		for {
			if _, err := conn.Read(buf[:]); err != nil {
				return
			}
		}
	}
	if follow.eventsAfter == nil {
		return
	}

	ctx, cancel := s.subscriptionContext(conn)
	defer cancel()
	_ = s.rpc.Follow(ctx, *follow.eventsAfter, func(batch EventBatch) error {
		_ = conn.SetWriteDeadline(time.Now().Add(DefaultTimeout))
		return encoder.Encode(EventNotification(batch))
	})
}

func (s *Server) subscriptionContext(conn net.Conn) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(s.ctx)
	_ = conn.SetReadDeadline(time.Time{})
	go func() {
		// A subscription uses a dedicated connection. Detect disconnect while idle.
		var b [1]byte
		_, _ = conn.Read(b[:])
		cancel()
	}()
	return ctx, cancel
}

// CallRPC sends one structured request and forwards the reply and subscription notifications.
func CallRPC(ctx context.Context, dir, method string, params json.RawMessage, receive func(json.RawMessage) error) error {
	conn, err := dialControl(ctx, dir, DefaultTimeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	_ = conn.SetDeadline(time.Now().Add(25 * time.Second))
	request := rpcRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: method, Params: params}
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return fmt.Errorf("发送 RPC 请求: %w", err)
	}
	decoder := json.NewDecoder(conn)
	var reply json.RawMessage
	if err := decoder.Decode(&reply); err != nil {
		return rpcReadError(ctx, err)
	}
	var response RPCResponse
	if err := json.Unmarshal(reply, &response); err != nil || response.JSONRPC != "2.0" || string(response.ID) != "1" {
		return fmt.Errorf("实例没有返回匹配的 JSON-RPC 响应")
	}
	if err := receive(reply); err != nil {
		return err
	}
	if response.Error != nil {
		return response.Error
	}
	if method != "events.subscribe" {
		return nil
	}
	_ = conn.SetDeadline(time.Time{})
	for {
		var message json.RawMessage
		if err := decoder.Decode(&message); err != nil {
			return rpcReadError(ctx, err)
		}
		if err := receive(message); err != nil {
			return err
		}
	}
}

func rpcReadError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("读取 RPC 响应: %w", err)
}
