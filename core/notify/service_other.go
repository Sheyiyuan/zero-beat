//go:build !linux || android

package notify

import "context"

type noopService struct{}

// New 在非 Linux 桌面平台返回 no-op 桌面通知实现。
func New() (Service, error) {
	return &noopService{}, nil
}

func (*noopService) Notify(_ context.Context, _ Message) (uint32, error) { return 0, nil }
func (*noopService) Close() error                                        { return nil }
