package bili

import (
	"context"
	"time"

	"github.com/sheyiyuan/zero-beat/core/netguard"
)

// Priority 表示 B 站请求调度优先级。
type Priority = netguard.Priority

const (
	// PriorityForeground 是默认前台优先级，用于点播、取流、搜索和详情页加载。
	PriorityForeground = netguard.PriorityForeground
	// PriorityBackground 是后台优先级，用于批量翻页同步等非交互任务。
	PriorityBackground = netguard.PriorityBackground
)

// WithPriority 返回附带指定请求优先级的 context。
func WithPriority(ctx context.Context, p Priority) context.Context {
	return netguard.WithPriority(ctx, p)
}

// WithBackground 返回附带后台优先级的 context。
func WithBackground(ctx context.Context) context.Context {
	return netguard.WithBackground(ctx)
}

// PriorityFromContext 读取 context 中的请求优先级，未设置时返回 PriorityForeground。
func PriorityFromContext(ctx context.Context) Priority {
	return netguard.PriorityFromContext(ctx)
}

// SchedulerOptions 配置请求调度器与风控退避行为。
//
// 数值字段传 0 表示使用默认值，传负数表示显式设为 0（关闭对应间隔、重试或熔断）。
type SchedulerOptions = netguard.Options

// DefaultSchedulerOptions 返回 B 站生产环境默认请求池配置。
func DefaultSchedulerOptions() SchedulerOptions {
	return SchedulerOptions{
		MaxInFlight:        1,
		ForegroundInterval: 50 * time.Millisecond,
		BackgroundInterval: 350 * time.Millisecond,
		BackgroundJitter:   150 * time.Millisecond,
		CooldownBase:       2 * time.Second,
		CooldownMax:        30 * time.Second,
		ForegroundRetries:  1,
		BackgroundRetries:  2,
		CircuitThreshold:   4,
		CircuitCooldown:    5 * time.Minute,
	}
}

type requestScheduler struct {
	pool *netguard.Pool
}

func newRequestScheduler(opts SchedulerOptions) *requestScheduler {
	return &requestScheduler{pool: netguard.NewPool(opts)}
}

func (s *requestScheduler) setOptions(opts SchedulerOptions) {
	if s == nil {
		return
	}
	s.pool.SetOptions(opts)
}

func (s *requestScheduler) acquire(ctx context.Context) error {
	if s == nil {
		return nil
	}
	release, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	release()
	return nil
}

func (s *requestScheduler) recordRiskControl() {
	if s == nil {
		return
	}
	s.pool.RecordRiskControl()
}

func (s *requestScheduler) recordSuccess() {
	if s == nil {
		return
	}
	s.pool.RecordSuccess()
}
