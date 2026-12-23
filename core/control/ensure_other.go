//go:build !unix

package control

import "context"

// EnsureDaemon 在非 Unix 平台返回 ErrUnsupported。
func EnsureDaemon(ctx context.Context, dir string, opts EnsureOptions) error {
	return ErrUnsupported
}
