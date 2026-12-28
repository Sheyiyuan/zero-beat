package netguard

import (
	"context"
	"errors"
	"math/rand"
	"net/http"
	"sync"
	"time"
)

// RiskClassifier 判断单次执行结果是否命中风控或限流。
// statusCode 为 HTTP 状态码（非 HTTP 场景可传 0）。
type RiskClassifier func(err error, statusCode int) bool

// DefaultIsRiskControl 识别常见 HTTP 风控/限流状态码（412、429）。
func DefaultIsRiskControl(_ error, statusCode int) bool {
	return statusCode == http.StatusPreconditionFailed || statusCode == http.StatusTooManyRequests
}

// Options 配置请求池化调度器、风控退避与后台熔断器行为。
//
// 数值字段传 0 表示使用默认值，传负数表示显式设为 0（关闭对应间隔、重试或熔断）。
type Options struct {
	Disabled           bool
	MaxInFlight        int           // 最大在途并发数；<=0 默认 1（严格串行）；后台请求在途始终严格串行（最多 1 个）
	ForegroundInterval time.Duration // 默认 50ms；<0 表示 0
	BackgroundInterval time.Duration // 默认 300ms；<0 表示 0
	BackgroundJitter   time.Duration // 后台附加随机抖动上限；0 或 <0 表示不抖动
	CooldownBase       time.Duration // 默认 2s；<0 表示 0
	CooldownMax        time.Duration // 默认 30s；<0 表示 0
	ForegroundRetries  int           // 默认 1；<0 表示 0
	BackgroundRetries  int           // 默认 2；<0 表示 0
	CircuitThreshold   int           // 连续风控达到阈值触发后台熔断；0 默认 4；<0 关闭熔断
	CircuitCooldown    time.Duration // 后台熔断持续时间；0 默认 5m；<0 关闭熔断
	Now                func() time.Time
	Sleep              func(ctx context.Context, d time.Duration) error
	RandInt63n         func(n int64) int64
}

// DefaultOptions 返回生产环境默认池配置。
func DefaultOptions() Options {
	return Options{
		MaxInFlight:        1,
		ForegroundInterval: 50 * time.Millisecond,
		BackgroundInterval: 300 * time.Millisecond,
		BackgroundJitter:   100 * time.Millisecond,
		CooldownBase:       2 * time.Second,
		CooldownMax:        30 * time.Second,
		ForegroundRetries:  1,
		BackgroundRetries:  2,
		CircuitThreshold:   4,
		CircuitCooldown:    5 * time.Minute,
	}
}

type normalizedOptions struct {
	disabled           bool
	maxInFlight        int
	foregroundInterval time.Duration
	backgroundInterval time.Duration
	backgroundJitter   time.Duration
	cooldownBase       time.Duration
	cooldownMax        time.Duration
	foregroundRetries  int
	backgroundRetries  int
	circuitThreshold   int
	circuitCooldown    time.Duration
	now                func() time.Time
	customSleep        func(ctx context.Context, d time.Duration) error
	randInt63n         func(n int64) int64
}

func normalizeOptions(opts Options) normalizedOptions {
	n := normalizedOptions{
		disabled:           opts.Disabled,
		maxInFlight:        opts.MaxInFlight,
		foregroundInterval: opts.ForegroundInterval,
		backgroundInterval: opts.BackgroundInterval,
		backgroundJitter:   opts.BackgroundJitter,
		cooldownBase:       opts.CooldownBase,
		cooldownMax:        opts.CooldownMax,
		foregroundRetries:  opts.ForegroundRetries,
		backgroundRetries:  opts.BackgroundRetries,
		circuitThreshold:   opts.CircuitThreshold,
		circuitCooldown:    opts.CircuitCooldown,
		now:                opts.Now,
		customSleep:        opts.Sleep,
		randInt63n:         opts.RandInt63n,
	}
	if n.maxInFlight <= 0 {
		n.maxInFlight = 1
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
	if n.circuitThreshold == 0 {
		n.circuitThreshold = 4
	} else if n.circuitThreshold < 0 {
		n.circuitThreshold = 0
	}
	if n.circuitCooldown == 0 {
		n.circuitCooldown = 5 * time.Minute
	} else if n.circuitCooldown < 0 {
		n.circuitCooldown = 0
	}
	if n.now == nil {
		n.now = time.Now
	}
	return n
}

type waiter struct {
	priority Priority
	ready    chan struct{}
	err      error
}

// Pool 是零常驻 goroutine 的双优先级并发槽位池、风控退避与后台熔断控制器。
type Pool struct {
	mu            sync.Mutex
	opts          normalizedOptions
	fgQueue       []*waiter
	bgQueue       []*waiter
	leader        *waiter
	leaderWake    chan struct{}
	inFlight      int
	bgInFlight    int
	lastReq       time.Time
	lastDone      time.Time
	cooldownUntil time.Time
	circuitUntil  time.Time
	riskLevel     int
	rng           *rand.Rand

	flights FlightGroup
}

// NewPool 创建新的请求防护池。
func NewPool(opts Options) *Pool {
	return &Pool{
		opts: normalizeOptions(opts),
		rng:  rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

// SetOptions 动态更新池配置并重置冷却、风控计数与熔断态（不影响当前在途请求槽位计数）。
func (p *Pool) SetOptions(opts Options) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.opts = normalizeOptions(opts)
	p.lastReq = time.Time{}
	p.lastDone = time.Time{}
	p.cooldownUntil = time.Time{}
	p.circuitUntil = time.Time{}
	p.riskLevel = 0
	p.wakeLeaderLocked()
	p.mu.Unlock()
}

// MaxRetries 返回当前上下文优先级对应的风控重试上限。
func (p *Pool) MaxRetries(ctx context.Context) int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	opts := p.opts
	p.mu.Unlock()
	if opts.disabled {
		return 0
	}
	if PriorityFromContext(ctx) == PriorityBackground {
		return opts.backgroundRetries
	}
	return opts.foregroundRetries
}

// IsDisabled 返回池是否处于禁用态。
func (p *Pool) IsDisabled() bool {
	if p == nil {
		return true
	}
	p.mu.Lock()
	disabled := p.opts.disabled
	p.mu.Unlock()
	return disabled
}

// BackgroundCircuitOpen 返回后台熔断器当前是否处于开启状态。
func (p *Pool) BackgroundCircuitOpen() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.opts.disabled {
		return false
	}
	return p.isCircuitOpenLocked(p.opts.now())
}

// RecordRiskControl 记录一次风控/限流命中，提升退避等级，达到阈值时触发后台长冷却熔断。
func (p *Pool) RecordRiskControl() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.opts.disabled {
		return
	}
	now := p.opts.now()
	p.riskLevel++
	delay := p.opts.cooldownBase
	if delay > 0 {
		for i := 1; i < p.riskLevel; i++ {
			if p.opts.cooldownMax > 0 && delay >= p.opts.cooldownMax {
				delay = p.opts.cooldownMax
				break
			}
			delay *= 2
		}
		if p.opts.cooldownMax > 0 && delay > p.opts.cooldownMax {
			delay = p.opts.cooldownMax
		}
		until := now.Add(delay)
		if until.After(p.cooldownUntil) {
			p.cooldownUntil = until
		}
	}
	if p.opts.circuitThreshold > 0 && p.opts.circuitCooldown > 0 && p.riskLevel >= p.opts.circuitThreshold {
		until := now.Add(p.opts.circuitCooldown)
		if until.After(p.circuitUntil) {
			p.circuitUntil = until
		}
		p.rejectQueuedBackgroundLocked(ErrBackgroundCircuitOpen)
		if p.leader != nil && p.leader.priority == PriorityBackground {
			p.wakeLeaderLocked()
		}
	}
}

// RecordSuccess 记录一次成功响应，立即重置风控退避等级与后台熔断状态。
func (p *Pool) RecordSuccess() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.riskLevel = 0
	p.cooldownUntil = time.Time{}
	p.circuitUntil = time.Time{}
	p.mu.Unlock()
}

// Acquire 按优先级排队、检查后台熔断、等待可用在途槽位与节流/冷却间隔。
// 返回的 release 函数必须在请求结束后调用（幂等），用于释放槽位并唤醒后续等待者。
func (p *Pool) Acquire(ctx context.Context) (func(), error) {
	if p == nil {
		return noopRelease, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	pr := PriorityFromContext(ctx)
	w := &waiter{
		priority: pr,
		ready:    make(chan struct{}, 1),
	}

	p.mu.Lock()
	if p.opts.disabled {
		p.mu.Unlock()
		return noopRelease, nil
	}
	if pr == PriorityBackground && p.isCircuitOpenLocked(p.opts.now()) {
		p.mu.Unlock()
		return nil, ErrBackgroundCircuitOpen
	}
	var jitter time.Duration
	if pr == PriorityBackground && p.opts.backgroundJitter > 0 {
		jitter = p.jitterLocked(p.opts.backgroundJitter)
	}
	if p.leader == nil {
		p.leader = w
	} else if pr == PriorityForeground {
		p.fgQueue = append(p.fgQueue, w)
		if p.leader.priority == PriorityBackground {
			p.wakeLeaderLocked()
		}
	} else {
		p.bgQueue = append(p.bgQueue, w)
	}
	isLeader := p.leader == w
	p.mu.Unlock()

	for {
		if !isLeader {
			select {
			case <-w.ready:
				p.mu.Lock()
				if w.err != nil {
					err := w.err
					p.mu.Unlock()
					return nil, err
				}
				isLeader = p.leader == w
				p.mu.Unlock()
				if !isLeader {
					continue
				}
			case <-ctx.Done():
				p.mu.Lock()
				if p.leader == w {
					p.leader = nil
					p.leaderWake = nil
					p.promoteLocked()
				} else {
					p.removeWaiterLocked(w)
				}
				p.mu.Unlock()
				return nil, ctx.Err()
			}
		}

		p.mu.Lock()
		if p.opts.disabled {
			if p.leader == w {
				p.leader = nil
				p.leaderWake = nil
				p.promoteLocked()
			}
			p.mu.Unlock()
			return noopRelease, nil
		}
		if err := ctx.Err(); err != nil {
			if p.leader == w {
				p.leader = nil
				p.leaderWake = nil
				p.promoteLocked()
			}
			p.mu.Unlock()
			return nil, err
		}

		now := p.opts.now()
		if pr == PriorityBackground && p.isCircuitOpenLocked(now) {
			if p.leader == w {
				p.leader = nil
				p.leaderWake = nil
				p.promoteLocked()
			}
			p.mu.Unlock()
			return nil, ErrBackgroundCircuitOpen
		}

		// 若自己是后台请求且有前台请求排队，立即让出领跑权。
		if pr == PriorityBackground && len(p.fgQueue) > 0 {
			p.bgQueue = append([]*waiter{w}, p.bgQueue...)
			p.leader = nil
			p.leaderWake = nil
			p.promoteLocked()
			isLeader = false
			p.mu.Unlock()
			continue
		}

		// 在途并发槽位已满（或后台请求已有在途）时，阻塞等待槽位释放或前台抢占。
		slotBlocked := p.inFlight >= p.opts.maxInFlight || (pr == PriorityBackground && p.bgInFlight >= 1)
		if slotBlocked {
			wake := make(chan struct{}, 1)
			p.leaderWake = wake
			p.mu.Unlock()

			select {
			case <-wake:
				p.mu.Lock()
				if p.leader == w {
					p.leaderWake = nil
				}
				p.mu.Unlock()
				continue
			case <-ctx.Done():
				p.mu.Lock()
				if p.leader == w {
					p.leader = nil
					p.leaderWake = nil
					p.promoteLocked()
				}
				p.mu.Unlock()
				return nil, ctx.Err()
			}
		}

		waitDur := p.waitDurationLocked(now, pr, jitter)
		if waitDur <= 0 {
			p.inFlight++
			if pr == PriorityBackground {
				p.bgInFlight++
			}
			p.lastReq = now
			p.leader = nil
			p.leaderWake = nil
			p.promoteLocked()
			p.mu.Unlock()

			var once sync.Once
			return func() {
				once.Do(func() {
					p.release(pr)
				})
			}, nil
		}

		wake := make(chan struct{}, 1)
		p.leaderWake = wake
		customSleep := p.opts.customSleep
		p.mu.Unlock()

		err := waitInterruptible(ctx, waitDur, wake, customSleep)
		p.mu.Lock()
		if p.leader == w {
			p.leaderWake = nil
		}
		if err != nil {
			if p.leader == w {
				p.leader = nil
				p.promoteLocked()
			}
			p.mu.Unlock()
			return nil, err
		}
		p.mu.Unlock()
	}
}

func noopRelease() {}

func (p *Pool) release(pr Priority) {
	p.mu.Lock()
	if p.inFlight > 0 {
		p.inFlight--
	}
	if pr == PriorityBackground && p.bgInFlight > 0 {
		p.bgInFlight--
	}
	now := p.opts.now()
	if p.lastDone.IsZero() || now.After(p.lastDone) {
		p.lastDone = now
	}
	p.wakeLeaderLocked()
	p.mu.Unlock()
}

func (p *Pool) isCircuitOpenLocked(now time.Time) bool {
	return !p.circuitUntil.IsZero() && now.Before(p.circuitUntil)
}

func (p *Pool) wakeLeaderLocked() {
	if p.leaderWake != nil {
		select {
		case p.leaderWake <- struct{}{}:
		default:
		}
	}
}

func (p *Pool) rejectQueuedBackgroundLocked(err error) {
	if len(p.bgQueue) == 0 {
		return
	}
	for _, w := range p.bgQueue {
		w.err = err
		select {
		case w.ready <- struct{}{}:
		default:
		}
	}
	p.bgQueue = nil
}

func (p *Pool) jitterLocked(maxJitter time.Duration) time.Duration {
	if maxJitter <= 0 {
		return 0
	}
	n := int64(maxJitter)
	if p.opts.randInt63n != nil {
		v := p.opts.randInt63n(n)
		if v < 0 {
			v = 0
		}
		if v > n {
			v = n
		}
		return time.Duration(v)
	}
	if p.rng == nil {
		p.rng = rand.New(rand.NewSource(time.Now().UnixNano()))
	}
	return time.Duration(p.rng.Int63n(n))
}

func (p *Pool) waitDurationLocked(now time.Time, pr Priority, jitter time.Duration) time.Duration {
	earliest := now
	if !p.cooldownUntil.IsZero() && p.cooldownUntil.After(earliest) {
		earliest = p.cooldownUntil
	}
	interval := p.opts.foregroundInterval
	if pr == PriorityBackground {
		interval = p.opts.backgroundInterval + jitter
	}
	lastTouch := p.lastReq
	if p.lastDone.After(lastTouch) {
		lastTouch = p.lastDone
	}
	if !lastTouch.IsZero() && interval > 0 {
		paceAt := lastTouch.Add(interval)
		if paceAt.After(earliest) {
			earliest = paceAt
		}
	}
	return earliest.Sub(now)
}

func (p *Pool) promoteLocked() {
	if p.leader != nil {
		return
	}
	var next *waiter
	if len(p.fgQueue) > 0 {
		next = p.fgQueue[0]
		p.fgQueue = p.fgQueue[1:]
	} else if len(p.bgQueue) > 0 {
		next = p.bgQueue[0]
		p.bgQueue = p.bgQueue[1:]
	}
	if next == nil {
		return
	}
	p.leader = next
	select {
	case next.ready <- struct{}{}:
	default:
	}
}

func (p *Pool) removeWaiterLocked(target *waiter) {
	if target.priority == PriorityForeground {
		p.fgQueue = removeFromQueue(p.fgQueue, target)
	} else {
		p.bgQueue = removeFromQueue(p.bgQueue, target)
	}
}

func removeFromQueue(q []*waiter, target *waiter) []*waiter {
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
