//go:build unix

package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"
)

func (s *Server) serveEvents(conn net.Conn, after string, follow bool) {
	if s.rpc.events == nil {
		writeResponse(conn, Reply{Err: "当前实例未启用播放事件"})
		return
	}

	encoder := json.NewEncoder(conn)
	send := func(batch EventBatch) error {
		_ = conn.SetWriteDeadline(time.Now().Add(DefaultTimeout))
		return encoder.Encode(Response{OK: true, Batch: &batch})
	}
	if !follow {
		batch, _ := s.rpc.events.Read(after)
		_ = send(batch)
		return
	}
	ctx, cancel := s.subscriptionContext(conn)
	defer cancel()
	_ = s.rpc.Follow(ctx, after, send)
}

// ReadEvents 读取一批事件，或持续接收事件直到取消、断开或 receive 返回错误。
func ReadEvents(ctx context.Context, dir, after string, follow bool, receive func(EventBatch) error) error {
	conn, err := dialControl(ctx, dir, DefaultTimeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	_ = conn.SetDeadline(time.Now().Add(DefaultTimeout))
	request := wireRequest{Kind: string(KindEvents), After: after, Follow: follow}
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return fmt.Errorf("control: 发送事件请求: %w", err)
	}
	decoder := json.NewDecoder(conn)
	for first := true; ; first = false {
		var response Response
		if err := decoder.Decode(&response); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("control: 读取播放事件: %w", err)
		}
		if !response.OK {
			return errors.New(response.Error)
		}
		if response.Batch == nil {
			return errors.New("control: 缺少播放事件回应")
		}
		if first && follow {
			_ = conn.SetDeadline(time.Time{})
		}
		if err := receive(*response.Batch); err != nil || !follow {
			return err
		}
	}
}
