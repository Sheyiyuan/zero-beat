package netguard

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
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
		t.Fatalf("nil ctx = %v, want foreground", got)
	}
	if got := PriorityFromContext(context.Background()); got != PriorityForeground {
		t.Fatalf("default ctx = %v, want foreground", got)
	}
	bg := WithBackground(context.Background())
	if got := PriorityFromContext(bg); got != PriorityBackground {
		t.Fatalf("background ctx = %v, want background", got)
	}
	fg := WithPriority(bg, PriorityForeground)
	if got := PriorityFromContext(fg); got != PriorityForeground {
		t.Fatalf("override ctx = %v, want foreground", got)
	}
}

func TestPoolStrictSerialInFlightAndPostReleasePacing(t *testing.T) {
	clk := newFakeClock()
	pool := NewPool(Options{
		MaxInFlight:        1,
		ForegroundInterval: 50 * time.Millisecond,
		BackgroundInterval: 300 * time.Millisecond,
		Now:                clk.Now,
		Sleep:              clk.Sleep,
	})

	var inFlight atomic.Int32
	var maxSeen atomic.Int32
	var wg sync.WaitGroup

	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ctx := context.Background()
			if idx%2 == 0 {
				ctx = WithBackground(ctx)
			}
			_, err := Do(pool, ctx, "", func(ctx context.Context) (int, bool, error) {
				cur := inFlight.Add(1)
				for {
					prev := maxSeen.Load()
					if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
						break
					}
				}
				time.Sleep(5 * time.Millisecond)
				clk.Advance(100 * time.Millisecond)
				inFlight.Add(-1)
				return idx, false, nil
			})
			if err != nil {
				t.Errorf("worker %d failed: %v", idx, err)
			}
		}(i)
	}
	wg.Wait()

	if maxSeen.Load() != 1 {
		t.Fatalf("max inFlight = %d, want 1", maxSeen.Load())
	}
	// Each subsequent request after the first must have slept its full interval AFTER release.
	sleeps := clk.Sleeps()
	if len(sleeps) != 7 {
		t.Fatalf("sleeps count = %d (%v), want 7", len(sleeps), sleeps)
	}
	for _, s := range sleeps {
		if s != 50*time.Millisecond && s != 300*time.Millisecond {
			t.Fatalf("unexpected sleep duration %v in %v", s, sleeps)
		}
	}
}

func TestPoolMaxInFlightTwoKeepsBackgroundStrictlySerial(t *testing.T) {
	pool := NewPool(Options{
		MaxInFlight:        2,
		ForegroundInterval: -1,
		BackgroundInterval: -1,
	})

	var totalInFlight, maxTotal atomic.Int32
	var bgInFlight, maxBg atomic.Int32

	updateMax := func(target *atomic.Int32, val int32) {
		for {
			prev := target.Load()
			if val <= prev || target.CompareAndSwap(prev, val) {
				break
			}
		}
	}

	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			isBg := idx%2 == 0
			ctx := context.Background()
			if isBg {
				ctx = WithBackground(ctx)
			}
			rel, err := pool.Acquire(ctx)
			if err != nil {
				t.Errorf("acquire %d failed: %v", idx, err)
				return
			}
			defer rel()
			updateMax(&maxTotal, totalInFlight.Add(1))
			if isBg {
				updateMax(&maxBg, bgInFlight.Add(1))
			}
			time.Sleep(8 * time.Millisecond)
			if isBg {
				bgInFlight.Add(-1)
			}
			totalInFlight.Add(-1)
		}(i)
	}
	wg.Wait()

	if maxTotal.Load() > 2 {
		t.Fatalf("max total inFlight = %d, want <= 2", maxTotal.Load())
	}
	if maxBg.Load() != 1 {
		t.Fatalf("max background inFlight = %d, want 1", maxBg.Load())
	}
}

func TestPoolForegroundPreemptsBackground(t *testing.T) {
	clk := newFakeClock()
	bgSleeping := make(chan struct{})
	releaseSleep := make(chan struct{})
	var firstSleep atomic.Bool
	var orderMu sync.Mutex
	var order []string
	record := func(tag string) {
		orderMu.Lock()
		order = append(order, tag)
		orderMu.Unlock()
	}

	pool := NewPool(Options{
		MaxInFlight:        1,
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

	rel, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatalf("seed acquire: %v", err)
	}
	rel()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		r, err := pool.Acquire(WithBackground(context.Background()))
		if err != nil {
			t.Errorf("bg acquire: %v", err)
			return
		}
		defer r()
		record("bg1")
	}()

	<-bgSleeping
	r, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatalf("fg acquire: %v", err)
	}
	record("fg1")
	r()

	close(releaseSleep)
	wg.Wait()

	if len(order) != 2 || order[0] != "fg1" || order[1] != "bg1" {
		t.Fatalf("order = %v, want [fg1 bg1]", order)
	}
}

func TestPoolCancelWhileWaitingDoesNotLeakSlot(t *testing.T) {
	pool := NewPool(Options{
		MaxInFlight:        1,
		ForegroundInterval: -1,
		BackgroundInterval: -1,
	})

	// Hold the sole slot.
	rel, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatalf("initial acquire: %v", err)
	}

	// Leader waiting on slot is canceled.
	waiterCtx, cancelWaiter := context.WithCancel(context.Background())
	waiterErr := make(chan error, 1)
	go func() {
		_, err := pool.Acquire(waiterCtx)
		waiterErr <- err
	}()
	time.Sleep(10 * time.Millisecond)

	// Second waiter queued behind it.
	nextErr := make(chan error, 1)
	go func() {
		r, err := pool.Acquire(context.Background())
		if err == nil {
			r()
		}
		nextErr <- err
	}()
	time.Sleep(10 * time.Millisecond)

	cancelWaiter()
	if err := <-waiterErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled waiter err = %v, want context.Canceled", err)
	}

	// Release original slot; next waiter must acquire and release cleanly.
	rel()
	if err := <-nextErr; err != nil {
		t.Fatalf("next waiter failed: %v", err)
	}

	// Verify slot is completely free after next waiter released.
	rel2, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatalf("post-cancel acquire failed: %v", err)
	}
	rel2()
}

func TestSingleflightDedupAndPartialVsFullCancel(t *testing.T) {
	pool := NewPool(Options{
		MaxInFlight:        2,
		ForegroundInterval: -1,
		BackgroundInterval: -1,
	})

	t.Run("dedup and partial cancel", func(t *testing.T) {
		var calls atomic.Int32
		started := make(chan struct{})
		release := make(chan struct{})

		ctx1, cancel1 := context.WithCancel(context.Background())
		defer cancel1()

		res1 := make(chan error, 1)
		go func() {
			_, err := Do(pool, ctx1, "view:BV1test", func(ctx context.Context) (string, bool, error) {
				calls.Add(1)
				close(started)
				select {
				case <-release:
					return "video-ok", false, nil
				case <-ctx.Done():
					return "", false, ctx.Err()
				}
			})
			res1 <- err
		}()

		<-started
		res2 := make(chan string, 1)
		err2 := make(chan error, 1)
		go func() {
			v, err := Do(pool, context.Background(), "view:BV1test", func(ctx context.Context) (string, bool, error) {
				calls.Add(1)
				return "should-not-run", false, nil
			})
			res2 <- v
			err2 <- err
		}()

		// Give waiter 2 time to attach to the in-flight call.
		time.Sleep(15 * time.Millisecond)
		// Cancel caller 1 only; caller 2 must still receive the result!
		cancel1()
		if err := <-res1; !errors.Is(err, context.Canceled) {
			t.Fatalf("caller 1 err = %v, want context.Canceled", err)
		}
		close(release)
		if err := <-err2; err != nil {
			t.Fatalf("caller 2 failed after caller 1 canceled: %v", err)
		}
		if got := <-res2; got != "video-ok" {
			t.Fatalf("caller 2 got %q, want video-ok", got)
		}
		if calls.Load() != 1 {
			t.Fatalf("underlying fn calls = %d, want 1", calls.Load())
		}
	})

	t.Run("full cancel aborts underlying call", func(t *testing.T) {
		started := make(chan struct{})
		underlyingCanceled := make(chan struct{})

		ctx1, cancel1 := context.WithCancel(context.Background())
		ctx2, cancel2 := context.WithCancel(context.Background())

		err1 := make(chan error, 1)
		go func() {
			_, err := Do(pool, ctx1, "view:BV1cancel", func(ctx context.Context) (string, bool, error) {
				close(started)
				<-ctx.Done()
				close(underlyingCanceled)
				return "", false, ctx.Err()
			})
			err1 <- err
		}()

		<-started
		err2 := make(chan error, 1)
		go func() {
			_, err := Do(pool, ctx2, "view:BV1cancel", func(ctx context.Context) (string, bool, error) {
				t.Error("duplicate execution should not occur")
				return "", false, nil
			})
			err2 <- err
		}()
		time.Sleep(15 * time.Millisecond)

		cancel1()
		if err := <-err1; !errors.Is(err, context.Canceled) {
			t.Fatalf("err1 = %v, want context.Canceled", err)
		}
		select {
		case <-underlyingCanceled:
			t.Fatal("underlying call canceled while caller 2 was still waiting")
		case <-time.After(15 * time.Millisecond):
		}

		cancel2()
		if err := <-err2; !errors.Is(err, context.Canceled) {
			t.Fatalf("err2 = %v, want context.Canceled", err)
		}
		select {
		case <-underlyingCanceled:
		case <-time.After(time.Second):
			t.Fatal("underlying call was not canceled after all waiters canceled")
		}
	})
}

func TestPoolBackoffCircuitBreakerAndForegroundRecovery(t *testing.T) {
	clk := newFakeClock()
	pool := NewPool(Options{
		MaxInFlight:        1,
		ForegroundInterval: -1,
		BackgroundInterval: -1,
		CooldownBase:       2 * time.Second,
		CooldownMax:        10 * time.Second,
		ForegroundRetries:  1,
		BackgroundRetries:  2,
		CircuitThreshold:   4,
		CircuitCooldown:    5 * time.Minute,
		Now:                clk.Now,
		Sleep:              clk.Sleep,
	})

	// Hit risk control 3 times: below threshold (4), background circuit still closed.
	for i := 0; i < 3; i++ {
		pool.RecordRiskControl()
	}
	if pool.BackgroundCircuitOpen() {
		t.Fatal("circuit should stay closed before reaching threshold")
	}

	// 4th hit trips background circuit breaker.
	pool.RecordRiskControl()
	if !pool.BackgroundCircuitOpen() {
		t.Fatal("circuit should be open after 4 consecutive risk hits")
	}

	// Background request fails fast with ErrBackgroundCircuitOpen without sleeping.
	sleepsBefore := len(clk.Sleeps())
	var bgRan atomic.Bool
	_, err := Do(pool, WithBackground(context.Background()), "", func(ctx context.Context) (int, bool, error) {
		bgRan.Store(true)
		return 1, false, nil
	})
	if !IsBackgroundCircuitOpen(err) {
		t.Fatalf("background err = %v, want ErrBackgroundCircuitOpen", err)
	}
	if bgRan.Load() {
		t.Fatal("background fn should not have run while circuit is open")
	}
	if len(clk.Sleeps()) != sleepsBefore {
		t.Fatalf("background circuit open should fail fast without sleeping, sleeps=%v", clk.Sleeps())
	}

	// Foreground request is still allowed after normal backoff (10s cap at riskLevel 4),
	// and once it succeeds it resets riskLevel & closes the background circuit!
	val, err := Do(pool, context.Background(), "", func(ctx context.Context) (string, bool, error) {
		return "fg-ok", false, nil
	})
	if err != nil || val != "fg-ok" {
		t.Fatalf("foreground request failed: val=%q err=%v", val, err)
	}
	if pool.BackgroundCircuitOpen() {
		t.Fatal("circuit should close immediately after foreground success")
	}

	// Background request succeeds again after recovery.
	val, err = Do(pool, WithBackground(context.Background()), "", func(ctx context.Context) (string, bool, error) {
		return "bg-ok", false, nil
	})
	if err != nil || val != "bg-ok" {
		t.Fatalf("background request after recovery failed: val=%q err=%v", val, err)
	}

	// Natural cooldown expiration test: trip circuit again, advance past CircuitCooldown.
	for i := 0; i < 4; i++ {
		pool.RecordRiskControl()
	}
	if !pool.BackgroundCircuitOpen() {
		t.Fatal("circuit should re-open")
	}
	clk.Advance(5*time.Minute + time.Second)
	if pool.BackgroundCircuitOpen() {
		t.Fatal("circuit should allow probe after CircuitCooldown elapses")
	}
}

func TestWrapTransportRetryAndSerialInFlight(t *testing.T) {
	clk := newFakeClock()
	var calls atomic.Int32
	var seenBodies []string
	var bodyMu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodyMu.Lock()
		seenBodies = append(seenBodies, string(b))
		bodyMu.Unlock()
		if calls.Add(1) <= 2 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("rate limited"))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	pool := NewPool(Options{
		MaxInFlight:        1,
		ForegroundInterval: -1,
		BackgroundInterval: -1,
		CooldownBase:       1 * time.Second,
		CooldownMax:        5 * time.Second,
		BackgroundRetries:  2,
		Now:                clk.Now,
		Sleep:              clk.Sleep,
	})

	client := &http.Client{
		Transport: WrapTransport(srv.Client().Transport, pool),
	}
	req, err := http.NewRequestWithContext(WithBackground(context.Background()), http.MethodPost, srv.URL, strings.NewReader("payload=1"))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("client.Do: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("got status=%d body=%q, want 200 ok", resp.StatusCode, string(body))
	}
	if calls.Load() != 3 {
		t.Fatalf("calls = %d, want 3", calls.Load())
	}
	if len(seenBodies) != 3 || seenBodies[0] != "payload=1" || seenBodies[2] != "payload=1" {
		t.Fatalf("retry bodies mismatch: %v", seenBodies)
	}
	sleeps := clk.Sleeps()
	if len(sleeps) != 2 || sleeps[0] != 1*time.Second || sleeps[1] != 2*time.Second {
		t.Fatalf("backoff sleeps = %v, want [1s 2s]", sleeps)
	}

	// Verify WrapTransport enforces MaxInFlight=1 across overlapping slow responses.
	var inFlight, maxSeen atomic.Int32
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		for {
			prev := maxSeen.Load()
			if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
		inFlight.Add(-1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("slow-ok"))
	}))
	defer slowSrv.Close()

	serialPool := NewPool(Options{
		MaxInFlight:        1,
		ForegroundInterval: -1,
		BackgroundInterval: -1,
	})
	serialClient := &http.Client{Transport: WrapTransport(slowSrv.Client().Transport, serialPool)}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := serialClient.Get(slowSrv.URL)
			if err != nil {
				t.Errorf("serial get failed: %v", err)
				return
			}
			_, _ = io.ReadAll(r.Body)
			r.Body.Close()
		}()
	}
	wg.Wait()
	if maxSeen.Load() != 1 {
		t.Fatalf("WrapTransport max inFlight = %d, want 1", maxSeen.Load())
	}
}

func TestPoolConcurrentRaceStress(t *testing.T) {
	clk := newFakeClock()
	pool := NewPool(Options{
		MaxInFlight:        2,
		ForegroundInterval: 5 * time.Millisecond,
		BackgroundInterval: 15 * time.Millisecond,
		BackgroundJitter:   5 * time.Millisecond,
		CooldownBase:       20 * time.Millisecond,
		CooldownMax:        100 * time.Millisecond,
		CircuitThreshold:   5,
		CircuitCooldown:    100 * time.Millisecond,
		Now:                clk.Now,
		Sleep:              clk.Sleep,
	})

	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ctx := context.Background()
			if idx%2 == 0 {
				ctx = WithBackground(ctx)
			}
			if idx%9 == 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			key := ""
			if idx%4 == 0 {
				key = "shared-key"
			}
			_, err := pool.Execute(ctx, key, func(runCtx context.Context) (any, int, error) {
				if idx%11 == 0 {
					return nil, http.StatusTooManyRequests, errors.New("429")
				}
				return idx, http.StatusOK, nil
			}, nil)
			if idx%9 == 0 && !errors.Is(err, context.Canceled) {
				t.Errorf("canceled worker %d got %v", idx, err)
			}
		}(i)
	}
	wg.Wait()
}
