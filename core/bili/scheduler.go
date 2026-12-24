package bili

import (
	"context"
	"errors"
	"math/rand"
	"sync"
	"time"
)

// Priority 表示 B 站请求调度优先级。
type Priority int

const (
	// PriorityForeground 是默认前台优先级，用于点播、取流、搜索和详情页加载。
	PriorityForeground Priority = iota
	// PriorityBackground 是后台优先级，用于批量翻页同步等非交互任务。
	PriorityBackground
)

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

// SchedulerOptions 配置请求调度器与风控退避行为。
//
// 数值字段传 0 表示使用默认值，传负数表示显式设为 0（关闭对应间隔或重试）。
type SchedulerOptions struct {
	Disabled           bool
	ForegroundInterval time.Duration // 默认 50ms；<0 表示 0
	BackgroundInterval time.Duration // 默认 300ms；<0 表示 0
	BackgroundJitter   time.Duration // 后台附加随机抖动上限；0 或 <0 表示不抖动
	CooldownBase       time.Duration // 默认 2s；<0 表示 0
	CooldownMax        time.Duration // 默认 30s；<0 表示 0
	ForegroundRetries  int           // 默认 1；<0 表示 0
	BackgroundRetries  int           // 默认 2；<0 表示 0
	Now                func() time.Time
	Sleep              func(ctx context.Context, d time.Duration) error
	RandInt63n         func(n int64) int64
}

// DefaultSchedulerOptions 返回生产环境默认调度配置。
func DefaultSchedulerOptions() SchedulerOptions {
	return SchedulerOptions{
		ForegroundInterval: 50 * time.Millisecond,
		BackgroundInterval: 300 * time.Millisecond,
		BackgroundJitter:   100 * time.Millisecond,
		CooldownBase:       2 * time.Second,
		CooldownMax:        30 * time.Second,
		ForegroundRetries:  1,
		BackgroundRetries:  2,
	}
}

type normalizedSchedulerOptions struct {
	disabled           bool
	foregroundInterval time.Duration
	backgroundInterval time.Duration
	backgroundJitter   time.Duration
	cooldownBase       time.Duration
	cooldownMax        time.Duration
	foregroundRetries  int
	backgroundRetries  int
	now                func() time.Time
	customSleep        func(ctx context.Context, d time.Duration) error
	randInt63n         func(n int64) int64
}

func normalizeSchedulerOptions(opts SchedulerOptions) normalizedSchedulerOptions {
	n := normalizedSchedulerOptions{
		disabled:           opts.Disabled,
		foregroundInterval: opts.ForegroundInterval,
		backgroundInterval: opts.BackgroundInterval,
		backgroundJitter:   opts.BackgroundJitter,
		cooldownBase:       opts.CooldownBase,
		cooldownMax:        opts.CooldownMax,
		foregroundRetries:  opts.ForegroundRetries,
		backgroundRetries:  opts.BackgroundRetries,
		now:                opts.Now,
		customSleep:        opts.Sleep,
		randInt63n:         opts.RandInt63n,
	}
	if n.foregroundInterval == 0 {
		n.foregroundInterval = 50 * time.Millisecond
	} else if n.foregroundInterval < 0 {
		n.foregroundInterval = 0
	}
	if n.backgroundInterval == 0 {
		n.backgroundInterval = 300 * time.Millisecond
	} else if n.backgroundInterval < 0 {
		n.backgroundInterval = 0
	}
	if n.backgroundJitter < 0 {
		n.backgroundJitter = 0
	}
	if n.cooldownBase == 0 {
		n.cooldownBase = 2 * time.Second
	} else if n.cooldownBase < 0 {
		n.cooldownBase = 0
	}
	if n.cooldownMax == 0 {
		n.cooldownMax = 30 * time.Second
	} else if n.cooldownMax < 0 {
		n.cooldownMax = 0
	}
	if n.cooldownMax > 0 && n.cooldownMax < n.cooldownBase {
		n.cooldownMax = n.cooldownBase
	}
	if n.foregroundRetries == 0 {
		n.foregroundRetries = 1
	} else if n.foregroundRetries < 0 {
		n.foregroundRetries = 0
	}
	if n.backgroundRetries == 0 {
		n.backgroundRetries = 2
	} else if n.backgroundRetries < 0 {
		n.backgroundRetries = 0
	}
	if n.now == nil {
		n.now = time.Now
	}
	return n
}

type schedWaiter struct {
	priority Priority
	ready    chan struct{}
}

// requestScheduler 是零常驻 goroutine 的双优先级请求调度器与共享冷却退避控制器。
type requestScheduler struct {
	mu            sync.Mutex
	opts          normalizedSchedulerOptions
	fgQueue       []*schedWaiter
	bgQueue       []*schedWaiter
	leader        *schedWaiter
	leaderWake    chan struct{}
	lastReq       time.Time
	cooldownUntil time.Time
	riskLevel     int
	rng           *rand.Rand
}

func newRequestScheduler(opts SchedulerOptions) *requestScheduler {
	return &requestScheduler{
		opts: normalizeSchedulerOptions(opts),
		rng:  rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

func (s *requestScheduler) setOptions(opts SchedulerOptions) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.opts = normalizeSchedulerOptions(opts)
	s.lastReq = time.Time{}
	s.cooldownUntil = time.Time{}
	s.riskLevel = 0
	if s.leaderWake != nil {
		select {
		case s.leaderWake <- struct{}{}:
		default:
		}
	}
	s.mu.Unlock()
}

func (s *requestScheduler) maxRetries(ctx context.Context) int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	opts := s.opts
	s.mu.Unlock()
	if opts.disabled {
		return 0
	}
	if PriorityFromContext(ctx) == PriorityBackground {
		return opts.backgroundRetries
	}
	return opts.foregroundRetries
}

func (s *requestScheduler) isDisabled() bool {
	if s == nil {
		return true
	}
	s.mu.Lock()
	disabled := s.opts.disabled
	s.mu.Unlock()
	return disabled
}

func (s *requestScheduler) recordRiskControl() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.opts.disabled {
		return
	}
	s.riskLevel++
	delay := s.opts.cooldownBase
	if delay > 0 {
		for i := 1; i < s.riskLevel; i++ {
			if s.opts.cooldownMax > 0 && delay >= s.opts.cooldownMax {
				delay = s.opts.cooldownMax
				break
			}
			delay *= 2
		}
		if s.opts.cooldownMax > 0 && delay > s.opts.cooldownMax {
			delay = s.opts.cooldownMax
		}
		until := s.opts.now().Add(delay)
		if until.After(s.cooldownUntil) {
			s.cooldownUntil = until
		}
	}
}

func (s *requestScheduler) recordSuccess() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.riskLevel = 0
	s.mu.Unlock()
}

func (s *requestScheduler) acquire(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	p := PriorityFromContext(ctx)
	w := &schedWaiter{
		priority: p,
		ready:    make(chan struct{}, 1),
	}

	s.mu.Lock()
	if s.opts.disabled {
		s.mu.Unlock()
		return nil
	}
	var jitter time.Duration
	if p == PriorityBackground && s.opts.backgroundJitter > 0 {
		jitter = s.jitterLocked(s.opts.backgroundJitter)
	}
	if s.leader == nil {
		s.leader = w
	} else {
		if p == PriorityForeground {
			s.fgQueue = append(s.fgQueue, w)
			if s.leader.priority == PriorityBackground && s.leaderWake != nil {
				select {
				case s.leaderWake <- struct{}{}:
				default:
				}
			}
		} else {
			s.bgQueue = append(s.bgQueue, w)
		}
	}
	isLeader := s.leader == w
	s.mu.Unlock()

	for {
		if !isLeader {
			select {
			case <-w.ready:
				isLeader = true
			case <-ctx.Done():
				s.mu.Lock()
				if s.leader == w {
					s.leader = nil
					s.leaderWake = nil
					s.promoteLocked()
				} else {
					s.removeWaiterLocked(w)
				}
				s.mu.Unlock()
				return ctx.Err()
			}
		}

		s.mu.Lock()
		if s.opts.disabled {
			if s.leader == w {
				s.leader = nil
				s.leaderWake = nil
				s.promoteLocked()
			}
			s.mu.Unlock()
			return nil
		}
		if err := ctx.Err(); err != nil {
			if s.leader == w {
				s.leader = nil
				s.leaderWake = nil
				s.promoteLocked()
			}
			s.mu.Unlock()
			return err
		}

		// 若自己是后台请求且有前台请求排队，让出领跑权。
		if p == PriorityBackground && len(s.fgQueue) > 0 {
			s.bgQueue = append([]*schedWaiter{w}, s.bgQueue...)
			s.leader = nil
			s.leaderWake = nil
			s.promoteLocked()
			isLeader = false
			s.mu.Unlock()
			continue
		}

		now := s.opts.now()
		waitDur := s.waitDurationLocked(now, p, jitter)
		if waitDur <= 0 {
			s.lastReq = now
			s.leader = nil
			s.leaderWake = nil
			s.promoteLocked()
			s.mu.Unlock()
			return nil
		}

		wake := make(chan struct{}, 1)
		s.leaderWake = wake
		customSleep := s.opts.customSleep
		s.mu.Unlock()

		err := waitInterruptible(ctx, waitDur, wake, customSleep)
		s.mu.Lock()
		if s.leader == w {
			s.leaderWake = nil
		}
		if err != nil {
			if s.leader == w {
				s.leader = nil
				s.promoteLocked()
			}
			s.mu.Unlock()
			return err
		}
		s.mu.Unlock()
	}
}

func (s *requestScheduler) jitterLocked(maxJitter time.Duration) time.Duration {
	if maxJitter <= 0 {
		return 0
	}
	n := int64(maxJitter)
	if s.opts.randInt63n != nil {
		v := s.opts.randInt63n(n)
		if v < 0 {
			v = 0
		}
		if v > n {
			v = n
		}
		return time.Duration(v)
	}
	if s.rng == nil {
		s.rng = rand.New(rand.NewSource(time.Now().UnixNano()))
	}
	return time.Duration(s.rng.Int63n(n))
}

func (s *requestScheduler) waitDurationLocked(now time.Time, p Priority, jitter time.Duration) time.Duration {
	earliest := now
	if !s.cooldownUntil.IsZero() && s.cooldownUntil.After(earliest) {
		earliest = s.cooldownUntil
	}
	interval := s.opts.foregroundInterval
	if p == PriorityBackground {
		interval = s.opts.backgroundInterval + jitter
	}
	if !s.lastReq.IsZero() && interval > 0 {
		paceAt := s.lastReq.Add(interval)
		if paceAt.After(earliest) {
			earliest = paceAt
		}
	}
	return earliest.Sub(now)
}

func (s *requestScheduler) promoteLocked() {
	if s.leader != nil {
		return
	}
	var next *schedWaiter
	if len(s.fgQueue) > 0 {
		next = s.fgQueue[0]
		s.fgQueue = s.fgQueue[1:]
	} else if len(s.bgQueue) > 0 {
		next = s.bgQueue[0]
		s.bgQueue = s.bgQueue[1:]
	}
	if next == nil {
		return
	}
	s.leader = next
	select {
	case next.ready <- struct{}{}:
	default:
	}
}

func (s *requestScheduler) removeWaiterLocked(target *schedWaiter) {
	if target.priority == PriorityForeground {
		s.fgQueue = removeFromQueue(s.fgQueue, target)
	} else {
		s.bgQueue = removeFromQueue(s.bgQueue, target)
	}
}

func removeFromQueue(q []*schedWaiter, target *schedWaiter) []*schedWaiter {
	for i, w := range q {
		if w == target {
			return append(q[:i], q[i+1:]...)
		}
	}
	return q
}

func waitInterruptible(ctx context.Context, d time.Duration, wake <-chan struct{}, customSleep func(context.Context, time.Duration) error) error {
	if d <= 0 {
		return ctx.Err()
	}
	if customSleep == nil {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-timer.C:
			return nil
		case <-wake:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	sleepCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		select {
		case <-wake:
			cancel()
		case <-done:
		}
	}()
	err := customSleep(sleepCtx, d)
	close(done)
	<-watcherDone
	cancel()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
