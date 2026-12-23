//go:build !linux || android

package tray

import "context"

type noopService struct{}

// New 在非 Linux 平台返回 no-op 托盘实现。
func New(_ Callbacks) Service {
	return &noopService{}
}

func (*noopService) Start(_ context.Context) error { return nil }
func (*noopService) Update(_ State)                {}
func (*noopService) Close() error                  { return nil }
