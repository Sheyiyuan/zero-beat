//go:build linux && !android

package notify

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/godbus/dbus/v5"
)

const (
	notifyBusName    = "org.freedesktop.Notifications"
	notifyObjectPath = dbus.ObjectPath("/org/freedesktop/Notifications")
	notifyMethod     = "org.freedesktop.Notifications.Notify"

	defaultAppName = "Zero Beat"
	defaultAppIcon = "zero-beat"
)

var errServiceClosed = errors.New("notify: service closed")

// busCaller 抽象底层 D-Bus 方法调用，便于在无会话总线的单元测试中注入桩实现。
type busCaller interface {
	CallWithContext(ctx context.Context, dest string, path dbus.ObjectPath, method string, flags dbus.Flags, args ...any) (uint32, error)
	Close() error
}

type dbusConnCaller struct {
	conn *dbus.Conn
}

func (c *dbusConnCaller) CallWithContext(ctx context.Context, dest string, path dbus.ObjectPath, method string, flags dbus.Flags, args ...any) (uint32, error) {
	obj := c.conn.Object(dest, path)
	call := obj.CallWithContext(ctx, method, flags, args...)
	var id uint32
	if err := call.Store(&id); err != nil {
		return 0, err
	}
	return id, nil
}

func (c *dbusConnCaller) Close() error {
	return c.conn.Close()
}

type linuxService struct {
	caller    busCaller
	closed    atomic.Bool
	closeOnce sync.Once
}

// New 连接会话总线并返回基于 org.freedesktop.Notifications 的桌面通知服务。
// 当会话总线不可用时返回错误，调用方可按需静默降级。
func New() (Service, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("notify: 连接会话总线: %w", err)
	}
	return newWithCaller(&dbusConnCaller{conn: conn}), nil
}

func newWithCaller(caller busCaller) *linuxService {
	return &linuxService{caller: caller}
}

func (s *linuxService) Notify(ctx context.Context, msg Message) (uint32, error) {
	if s == nil || s.caller == nil || s.closed.Load() {
		return 0, errServiceClosed
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	appName := strings.TrimSpace(msg.AppName)
	if appName == "" {
		appName = defaultAppName
	}
	appIcon := strings.TrimSpace(msg.AppIcon)
	if appIcon == "" {
		appIcon = defaultAppIcon
	}

	hints := buildHints(msg)
	actions := []string{}

	id, err := s.caller.CallWithContext(
		ctx,
		notifyBusName,
		notifyObjectPath,
		notifyMethod,
		0,
		appName,
		msg.ReplacesID,
		appIcon,
		msg.Summary,
		msg.Body,
		actions,
		hints,
		msg.ExpireMS,
	)
	if err != nil {
		return 0, fmt.Errorf("notify: 发送桌面通知失败: %w", err)
	}
	return id, nil
}

func (s *linuxService) Close() error {
	if s == nil {
		return nil
	}
	var err error
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		if s.caller != nil {
			err = s.caller.Close()
		}
	})
	return err
}

func buildHints(msg Message) map[string]dbus.Variant {
	urgency := msg.Urgency
	if urgency > UrgencyCritical {
		urgency = UrgencyCritical
	}
	hints := map[string]dbus.Variant{
		"urgency": dbus.MakeVariant(byte(urgency)),
	}
	if imagePath := strings.TrimSpace(msg.ImagePath); imagePath != "" {
		hints["image-path"] = dbus.MakeVariant(imagePath)
	}
	if category := strings.TrimSpace(msg.Category); category != "" {
		hints["category"] = dbus.MakeVariant(category)
	}
	if msg.Transient {
		hints["transient"] = dbus.MakeVariant(true)
	}
	if msg.SuppressSound {
		hints["suppress-sound"] = dbus.MakeVariant(true)
	}
	return hints
}
