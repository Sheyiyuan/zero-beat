package netguard

import (
	"context"
	"sync"
)

type flightCall struct {
	done    chan struct{}
	val     any
	err     error
	waiters int
	cancel  context.CancelFunc
}

// FlightGroup 实现支持上下文隔离取消的同键在途去重（singleflight）：
// 单个调用方取消仅取消自身等待，所有等待者全部取消后才会取消底层请求。
type FlightGroup struct {
	mu    sync.Mutex
	calls map[string]*flightCall
}

// Do 按 key 合并并发请求；key 为空时直接执行 fn。
func (g *FlightGroup) Do(ctx context.Context, key string, fn func(context.Context) (any, error)) (any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if key == "" {
		return fn(ctx)
	}

	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[string]*flightCall)
	}
	if c, ok := g.calls[key]; ok {
		c.waiters++
		g.mu.Unlock()
		return g.wait(ctx, key, c)
	}

	flightCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	c := &flightCall{
		done:    make(chan struct{}),
		waiters: 1,
		cancel:  cancel,
	}
	g.calls[key] = c
	g.mu.Unlock()

	go func() {
		defer func() {
			cancel()
			g.mu.Lock()
			if g.calls[key] == c {
				delete(g.calls, key)
			}
			g.mu.Unlock()
			close(c.done)
		}()
		c.val, c.err = fn(flightCtx)
	}()

	return g.wait(ctx, key, c)
}

func (g *FlightGroup) wait(ctx context.Context, key string, c *flightCall) (any, error) {
	select {
	case <-c.done:
		return c.val, c.err
	case <-ctx.Done():
		g.mu.Lock()
		c.waiters--
		if c.waiters == 0 {
			if g.calls[key] == c {
				delete(g.calls, key)
			}
			c.cancel()
		}
		g.mu.Unlock()
		return nil, ctx.Err()
	}
}

// AttemptFn 表示受 Pool 保护的单次执行逻辑。
// riskHit 为 true 时记录风控并按重试预算退避重试；
// riskHit 为 false 且 err == nil 时记录成功并重置风控退避与后台熔断。
type AttemptFn[T any] func(ctx context.Context) (val T, riskHit bool, err error)

// Do 在池控、分级风控退避、后台熔断与同键去重（key != ""）保护下执行 fn。
func Do[T any](p *Pool, ctx context.Context, key string, fn AttemptFn[T]) (T, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if p == nil {
		val, _, err := fn(ctx)
		return val, err
	}
	run := func(runCtx context.Context) (T, error) {
		maxRetries := p.MaxRetries(runCtx)
		for attempt := 0; ; attempt++ {
			release, err := p.Acquire(runCtx)
			if err != nil {
				var zero T
				return zero, err
			}
			val, riskHit, err := func() (T, bool, error) {
				defer release()
				v, risk, e := fn(runCtx)
				if risk {
					p.RecordRiskControl()
				} else if e == nil {
					p.RecordSuccess()
				}
				return v, risk, e
			}()
			if riskHit {
				if attempt < maxRetries {
					continue
				}
				return val, err
			}
			return val, err
		}
	}
	if key == "" {
		return run(ctx)
	}
	raw, err := p.flights.Do(ctx, key, func(flightCtx context.Context) (any, error) {
		return run(flightCtx)
	})
	if err != nil {
		var zero T
		return zero, err
	}
	if raw == nil {
		var zero T
		return zero, nil
	}
	return raw.(T), nil
}

// Execute 使用 RiskClassifier 判定风控并执行 fn（支持可选 key 在途去重）。
// isRisk 为 nil 时默认使用 DefaultIsRiskControl。
func (p *Pool) Execute(ctx context.Context, key string, fn func(context.Context) (any, int, error), isRisk RiskClassifier) (any, error) {
	if isRisk == nil {
		isRisk = DefaultIsRiskControl
	}
	return Do(p, ctx, key, func(runCtx context.Context) (any, bool, error) {
		val, status, err := fn(runCtx)
		return val, isRisk(err, status), err
	})
}
