package bili

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/netguard"
)

type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Unix(1_700_000_000, 0)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	c.mu.Unlock()
	return nil
}

func (c *fakeClock) Sleeps() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]time.Duration, len(c.sleeps))
	copy(out, c.sleeps)
	return out
}

func TestPriorityContextHelpers(t *testing.T) {
	if got := PriorityFromContext(nil); got != PriorityForeground {
		t.Fatalf("nil ctx priority = %v, want foreground", got)
	}
	if got := PriorityFromContext(context.Background()); got != PriorityForeground {
		t.Fatalf("default ctx priority = %v, want foreground", got)
	}
	bg := WithBackground(context.Background())
	if got := PriorityFromContext(bg); got != PriorityBackground {
		t.Fatalf("background ctx priority = %v, want background", got)
	}
	fg := WithPriority(bg, PriorityForeground)
	if got := PriorityFromContext(fg); got != PriorityForeground {
		t.Fatalf("overridden ctx priority = %v, want foreground", got)
	}
}

func TestSchedulerPacingIntervals(t *testing.T) {
	clk := newFakeClock()
	s := newRequestScheduler(SchedulerOptions{
		ForegroundInterval: 50 * time.Millisecond,
		BackgroundInterval: 300 * time.Millisecond,
		BackgroundJitter:   100 * time.Millisecond,
		Now:                clk.Now,
		Sleep:              clk.Sleep,
		RandInt63n:         func(int64) int64 { return int64(40 * time.Millisecond) },
	})

	if err := s.acquire(context.Background()); err != nil {
		t.Fatalf("first fg acquire failed: %v", err)
	}
	if err := s.acquire(context.Background()); err != nil {
		t.Fatalf("second fg acquire failed: %v", err)
	}
	if err := s.acquire(WithBackground(context.Background())); err != nil {
		t.Fatalf("bg acquire failed: %v", err)
	}

	sleeps := clk.Sleeps()
	if len(sleeps) != 2 {
		t.Fatalf("sleeps = %v, want 2 sleeps", sleeps)
	}
	if sleeps[0] != 50*time.Millisecond {
		t.Fatalf("fg sleep = %v, want 50ms", sleeps[0])
	}
	if sleeps[1] != 340*time.Millisecond {
		t.Fatalf("bg sleep = %v, want 340ms (300ms + 40ms jitter)", sleeps[1])
	}
}

func TestSchedulerForegroundPreemptsBackground(t *testing.T) {
	clk := newFakeClock()
	bgSleeping := make(chan struct{})
	releaseSleep := make(chan struct{})
	var orderMu sync.Mutex
	var order []string
	record := func(tag string) {
		orderMu.Lock()
		order = append(order, tag)
		orderMu.Unlock()
	}

	var firstSleep atomic.Bool
	s := newRequestScheduler(SchedulerOptions{
		ForegroundInterval: 50 * time.Millisecond,
		BackgroundInterval: 300 * time.Millisecond,
		Now:                clk.Now,
		Sleep: func(ctx context.Context, d time.Duration) error {
			if firstSleep.CompareAndSwap(false, true) {
				close(bgSleeping)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-releaseSleep:
					clk.Advance(d)
					return nil
				}
			}
			clk.Advance(d)
			return nil
		},
	})

	// 首次请求建立 lastReq 基准，使后续请求需要等待。
	if err := s.acquire(context.Background()); err != nil {
		t.Fatalf("seed acquire failed: %v", err)
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := s.acquire(WithBackground(context.Background())); err != nil {
			t.Errorf("bg1 acquire error: %v", err)
			return
		}
		record("bg1")
	}()

	<-bgSleeping
	// 前台请求到来时应唤醒正在等待长间隔的后台领跑者并优先获得许可。
	if err := s.acquire(context.Background()); err != nil {
		t.Fatalf("fg1 acquire error: %v", err)
	}
	record("fg1")

	close(releaseSleep)
	wg.Wait()

	if len(order) != 2 || order[0] != "fg1" || order[1] != "bg1" {
		t.Fatalf("execution order = %v, want [fg1 bg1]", order)
	}
}

func TestSchedulerCancelWhileWaiting(t *testing.T) {
	clk := newFakeClock()
	entered := make(chan struct{})
	unblock := make(chan struct{})

	s := newRequestScheduler(SchedulerOptions{
		ForegroundInterval: 50 * time.Millisecond,
		BackgroundInterval: 300 * time.Millisecond,
		Now:                clk.Now,
		Sleep: func(ctx context.Context, d time.Duration) error {
			select {
			case <-entered:
			default:
				close(entered)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-unblock:
				clk.Advance(d)
				return nil
			}
		},
	})

	if err := s.acquire(context.Background()); err != nil {
		t.Fatalf("seed acquire failed: %v", err)
	}

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderErr := make(chan error, 1)
	go func() {
		leaderErr <- s.acquire(leaderCtx)
	}()
	<-entered

	queuedCtx, cancelQueued := context.WithCancel(WithBackground(context.Background()))
	queuedErr := make(chan error, 1)
	go func() {
		queuedErr <- s.acquire(queuedCtx)
	}()

	// 先取消排队中的后台等待者。
	cancelQueued()
	if err := <-queuedErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("queued err = %v, want context.Canceled", err)
	}

	// 再启动另一个正常等待者，然后取消领跑者，确认后续等待者能顺利接棒。
	nextDone := make(chan error, 1)
	go func() {
		nextDone <- s.acquire(context.Background())
	}()

	cancelLeader()
	if err := <-leaderErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("leader err = %v, want context.Canceled", err)
	}
	close(unblock)
	if err := <-nextDone; err != nil {
		t.Fatalf("next waiter should succeed after leader canceled, got %v", err)
	}
}

func TestRiskControlBackoffAndRetries(t *testing.T) {
	clk := newFakeClock()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		switch r.URL.Path {
		case "/x/risk-http-412":
			if n <= 2 {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"ok":true}}`))
		case "/x/risk-799":
			if n == 1 {
				_, _ = w.Write([]byte(`{"code":-799,"message":"请求过于频繁"}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"ok":true}}`))
		case "/x/risk-always-352":
			_, _ = w.Write([]byte(`{"code":-352,"message":"风控校验失败"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New()
	c.SetBaseURL(srv.URL)
	c.SetSchedulerOptions(SchedulerOptions{
		ForegroundInterval: -1,
		BackgroundInterval: -1,
		CooldownBase:       2 * time.Second,
		CooldownMax:        6 * time.Second,
		ForegroundRetries:  1,
		BackgroundRetries:  2,
		Now:                clk.Now,
		Sleep:              clk.Sleep,
	})

	// 后台请求最多重试 2 次（共 3 次尝试），前 2 次 HTTP 412 触发指数退避 2s -> 4s，第 3 次成功并重置退避级别。
	var out struct {
		OK bool `json:"ok"`
	}
	if err := c.getJSON(WithBackground(context.Background()), srv.URL+"/x/risk-http-412", "https://www.bilibili.com", &out); err != nil {
		t.Fatalf("expected background retry to succeed, got %v", err)
	}
	if !out.OK || calls.Load() != 3 {
		t.Fatalf("out=%+v calls=%d, want ok=true calls=3", out, calls.Load())
	}
	sleeps := clk.Sleeps()
	if len(sleeps) != 2 || sleeps[0] != 2*time.Second || sleeps[1] != 4*time.Second {
		t.Fatalf("backoff sleeps = %v, want [2s 4s]", sleeps)
	}

	// 成功后退避级别应已重置，再次命中 -799 应从基数 2s 重新开始。
	calls.Store(0)
	out.OK = false
	if err := c.getJSON(context.Background(), srv.URL+"/x/risk-799", "https://www.bilibili.com", &out); err != nil {
		t.Fatalf("expected foreground retry on -799 to succeed, got %v", err)
	}
	if !out.OK || calls.Load() != 2 {
		t.Fatalf("out=%+v calls=%d, want ok=true calls=2", out, calls.Load())
	}
	sleeps = clk.Sleeps()
	if sleeps[len(sleeps)-1] != 2*time.Second {
		t.Fatalf("expected backoff reset to 2s, got %v", sleeps)
	}

	// 前台最多重试 1 次（共 2 次尝试），持续 -352 应返回 APIError(-352)。
	calls.Store(0)
	err := c.getJSON(context.Background(), srv.URL+"/x/risk-always-352", "https://www.bilibili.com", &out)
	var apiErr *APIError
	if !asAPIError(err, &apiErr) || apiErr.Code != -352 {
		t.Fatalf("expected APIError(-352), got %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("foreground calls = %d, want 2 (1 initial + 1 retry)", calls.Load())
	}
}

func TestPostFormRiskControlRetryPreservesBody(t *testing.T) {
	clk := newFakeClock()
	var calls atomic.Int32
	var seenBodies []string
	var bodyMu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodyMu.Lock()
		seenBodies = append(seenBodies, string(raw))
		bodyMu.Unlock()
		if calls.Add(1) == 1 {
			_, _ = w.Write([]byte(`{"code":-412,"message":"风控拦截"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
	}))
	defer srv.Close()

	c := New()
	c.SetBaseURL(srv.URL)
	c.SetSchedulerOptions(SchedulerOptions{
		ForegroundInterval: -1,
		BackgroundInterval: -1,
		CooldownBase:       2 * time.Second,
		CooldownMax:        30 * time.Second,
		ForegroundRetries:  1,
		Now:                clk.Now,
		Sleep:              clk.Sleep,
	})

	form := url.Values{"rid": {"123"}, "csrf": {"tok"}}
	if err := c.postForm(context.Background(), srv.URL+"/x/post", "https://www.bilibili.com", form, nil); err != nil {
		t.Fatalf("postForm retry failed: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}
	if len(seenBodies) != 2 || seenBodies[0] != form.Encode() || seenBodies[1] != form.Encode() {
		t.Fatalf("retry bodies mismatch: %v", seenBodies)
	}
}

func TestSchedulerConcurrentRaceSafety(t *testing.T) {
	clk := newFakeClock()
	s := newRequestScheduler(SchedulerOptions{
		ForegroundInterval: 10 * time.Millisecond,
		BackgroundInterval: 30 * time.Millisecond,
		BackgroundJitter:   5 * time.Millisecond,
		CooldownBase:       50 * time.Millisecond,
		CooldownMax:        200 * time.Millisecond,
		Now:                clk.Now,
		Sleep:              clk.Sleep,
	})

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ctx := context.Background()
			if idx%2 == 0 {
				ctx = WithBackground(ctx)
			}
			if idx%7 == 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			err := s.acquire(ctx)
			if idx%7 == 0 {
				if !errors.Is(err, context.Canceled) {
					t.Errorf("canceled worker %d got %v", idx, err)
				}
				return
			}
			if err != nil {
				t.Errorf("worker %d failed: %v", idx, err)
				return
			}
			if idx%5 == 0 {
				s.recordRiskControl()
			} else {
				s.recordSuccess()
			}
		}(i)
	}
	wg.Wait()
}

func TestVideoInfoSingleflightDedup(t *testing.T) {
	var hits atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/web-interface/view" {
			http.NotFound(w, r)
			return
		}
		if hits.Add(1) == 1 {
			close(started)
			<-release
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"aid":1,"bvid":"BV1xx411c7mD","videos":1,"title":"测试视频","owner":{"name":"UP","mid":9},"pages":[{"cid":100,"page":1,"part":"P1","duration":60}]}}`))
	}))
	defer srv.Close()

	c := New()
	c.SetBaseURL(srv.URL)
	c.SetSchedulerOptions(SchedulerOptions{
		MaxInFlight:        1,
		ForegroundInterval: -1,
		BackgroundInterval: -1,
	})

	const callers = 4
	results := make([]Video, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		results[0], errs[0] = c.VideoInfo(context.Background(), "BV1xx411c7mD")
	}()
	<-started

	for i := 1; i < callers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = c.VideoInfo(context.Background(), "BV1xx411c7mD")
		}(i)
	}
	time.Sleep(15 * time.Millisecond)
	close(release)
	wg.Wait()

	if hits.Load() != 1 {
		t.Fatalf("view endpoint hits = %d, want 1 (singleflight dedup)", hits.Load())
	}
	for i := 0; i < callers; i++ {
		if errs[i] != nil {
			t.Fatalf("caller %d err = %v", i, errs[i])
		}
		if results[i].BVID != "BV1xx411c7mD" || len(results[i].Pages) != 1 || results[i].Pages[0].CID != 100 {
			t.Fatalf("caller %d video = %+v", i, results[i])
		}
	}
}

func TestClientSerialInFlightAndBackgroundCircuitBreaker(t *testing.T) {
	clk := newFakeClock()
	var inFlight, maxInFlight atomic.Int32
	var allowOK atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)
		if r.URL.Path == "/x/slow" {
			time.Sleep(10 * time.Millisecond)
			_, _ = w.Write([]byte(`{"code":0,"data":{"ok":true}}`))
			return
		}
		if !allowOK.Load() {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"ok":true}}`))
	}))
	defer srv.Close()

	c := New()
	c.SetBaseURL(srv.URL)
	c.SetSchedulerOptions(SchedulerOptions{
		MaxInFlight:        1,
		ForegroundInterval: -1,
		BackgroundInterval: -1,
		CooldownBase:       2 * time.Second,
		CooldownMax:        8 * time.Second,
		ForegroundRetries:  -1,
		BackgroundRetries:  -1,
		CircuitThreshold:   4,
		CircuitCooldown:    5 * time.Minute,
		Now:                clk.Now,
		Sleep:              clk.Sleep,
	})

	// 并发慢请求必须严格串行（maxInFlight == 1）。
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var out map[string]any
			if err := c.getJSON(context.Background(), srv.URL+"/x/slow", "https://www.bilibili.com", &out); err != nil {
				t.Errorf("slow req failed: %v", err)
			}
		}()
	}
	wg.Wait()
	if maxInFlight.Load() != 1 {
		t.Fatalf("max inFlight = %d, want 1", maxInFlight.Load())
	}

	// 连续 4 次 HTTP 429 触发后台熔断，第 5 次后台请求立即返回 ErrBackgroundCircuitOpen。
	for i := 0; i < 4; i++ {
		var out map[string]any
		_ = c.getJSON(context.Background(), srv.URL+"/x/risk", "https://www.bilibili.com", &out)
	}
	var out map[string]any
	err := c.getJSON(WithBackground(context.Background()), srv.URL+"/x/risk", "https://www.bilibili.com", &out)
	if !netguard.IsBackgroundCircuitOpen(err) {
		t.Fatalf("background err = %v, want ErrBackgroundCircuitOpen", err)
	}

	// 前台成功后自动重置风控和熔断态。
	allowOK.Store(true)
	if err := c.getJSON(context.Background(), srv.URL+"/x/risk", "https://www.bilibili.com", &out); err != nil {
		t.Fatalf("foreground recovery failed: %v", err)
	}
	if err := c.getJSON(WithBackground(context.Background()), srv.URL+"/x/risk", "https://www.bilibili.com", &out); err != nil {
		t.Fatalf("background after recovery failed: %v", err)
	}
}
