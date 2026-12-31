// Package notify 提供可选的桌面通知抽象（Linux D-Bus org.freedesktop.Notifications）。
// 平台实现放在同包的 build tag 文件里，调用方只依赖这里的契约。
package notify

import "context"

// Urgency 对应 freedesktop.org 通知规范的紧急级别（urgency hint，D-Bus 类型为 byte）。
type Urgency uint8

const (
	UrgencyLow      Urgency = 0
	UrgencyNormal   Urgency = 1
	UrgencyCritical Urgency = 2
)

// Message 描述一条待发送的桌面通知。
type Message struct {
	AppName       string
	Summary       string
	Body          string
	AppIcon       string
	ImagePath     string
	Category      string
	ReplacesID    uint32
	ExpireMS      int32
	Transient     bool
	SuppressSound bool
	Urgency       Urgency
}

// Service 定义桌面通知发送与资源释放接口。
type Service interface {
	Notify(ctx context.Context, msg Message) (uint32, error)
	Close() error
}
