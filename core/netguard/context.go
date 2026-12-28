// Package netguard 提供零外部依赖、零常驻 goroutine 的请求串行池化、
// 双优先级抢占、同键在途去重（singleflight）、分级风控退避与后台熔断中间件。
package netguard

import (
	"context"
	"errors"
)

// Priority 表示请求调度优先级。
type Priority int

const (
	// PriorityForeground 是默认前台优先级，用于点播、取流、搜索和详情页加载。
	PriorityForeground Priority = iota
	// PriorityBackground 是后台优先级，用于批量翻页同步、静默补全等非交互任务。
	PriorityBackground
)

// ErrBackgroundCircuitOpen 表示连续命中风控已触发后台长冷却熔断，
// 后台请求被快速拒绝以保护 IP/账号；前台请求仍可在普通退避后尝试，任意请求成功即自动恢复。
var ErrBackgroundCircuitOpen = errors.New("netguard: background circuit breaker open")

// IsBackgroundCircuitOpen 判断错误是否由后台熔断触发。
func IsBackgroundCircuitOpen(err error) bool {
	return errors.Is(err, ErrBackgroundCircuitOpen)
}

type priorityContextKey struct{}

// WithPriority 返回附带指定请求优先级的 context。
func WithPriority(ctx context.Context, p Priority) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, priorityContextKey{}, p)
}

// WithBackground 返回附带后台优先级的 context。
func WithBackground(ctx context.Context) context.Context {
	return WithPriority(ctx, PriorityBackground)
}

// PriorityFromContext 读取 context 中的请求优先级，未设置时返回 PriorityForeground。
func PriorityFromContext(ctx context.Context) Priority {
	if ctx == nil {
		return PriorityForeground
	}
	if p, ok := ctx.Value(priorityContextKey{}).(Priority); ok {
		return p
	}
	return PriorityForeground
}
