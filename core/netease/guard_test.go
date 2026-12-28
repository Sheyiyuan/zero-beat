package netease

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/netguard"
	"github.com/sheyiyuan/zero-beat/core/source"
)

type guardFakeClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func newGuardFakeClock() *guardFakeClock {
	return &guardFakeClock{now: time.Unix(1_700_000_000, 0)}
}

func (c *guardFakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *guardFakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	c.mu.Unlock()
	return nil
}

func (c *guardFakeClock) Sleeps() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]time.Duration, len(c.sleeps))
	copy(out, c.sleeps)
	return out
}

func TestNeteaseRiskControlBackoffAndCircuitBreaker(t *testing.T) {
	t.Run("business codes -460 and 406 retry with backoff", func(t *testing.T) {
		clk := newGuardFakeClock()
		var calls atomic.Int32
		mockBrowseHTTP(t, func(r *http.Request) string {
			switch calls.Add(1) {
			case 1:
				return `{"code":-460,"message":"Cheating"}`
			case 2:
				return `{"code":406,"message":"Risk Control"}`
			default:
				return `{"code":200,"songs":[{"id":1,"name":"夜航星","ar":[{"id":2,"name":"不才"}]}]}`
			}
		})

		c := New()
		c.SetPoolOptions(netguard.Options{
			MaxInFlight:        2,
			ForegroundInterval: -1,
			BackgroundInterval: -1,
			CooldownBase:       2 * time.Second,
			CooldownMax:        10 * time.Second,
			BackgroundRetries:  2,
			Now:                clk.Now,
			Sleep:              clk.Sleep,
		})

		tr, err := c.Track(netguard.WithBackground(context.Background()), source.Ref{Source: source.NetEase, ExternalID: "1"})
		if err != nil {
			t.Fatalf("expected retry to recover from -460/406, got %v", err)
		}
		if tr.Title != "夜航星" || calls.Load() != 3 {
			t.Fatalf("track=%+v calls=%d, want 夜航星 calls=3", tr, calls.Load())
		}
		sleeps := clk.Sleeps()
		if len(sleeps) != 2 || sleeps[0] != 2*time.Second || sleeps[1] != 4*time.Second {
			t.Fatalf("sleeps = %v, want [2s 4s]", sleeps)
		}
	})

	t.Run("lyrics HTTP 429 and 412 retry with backoff", func(t *testing.T) {
		clk := newGuardFakeClock()
		var calls atomic.Int32
		old := http.DefaultTransport
		t.Cleanup(func() { http.DefaultTransport = old })
		http.DefaultTransport = browseTransport(func(r *http.Request) (*http.Response, error) {
			switch calls.Add(1) {
			case 1:
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     http.Header{"Content-Type": []string{"text/plain"}},
					Body:       io.NopCloser(strings.NewReader("too many requests")),
					Request:    r,
				}, nil
			case 2:
				return &http.Response{
					StatusCode: http.StatusPreconditionFailed,
					Header:     http.Header{"Content-Type": []string{"text/plain"}},
					Body:       io.NopCloser(strings.NewReader("precondition failed")),
					Request:    r,
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"code":200,"lrc":{"lyric":"[00:01.00]恢复成功"}}`)),
					Request:    r,
				}, nil
			}
		})

		c := New()
		c.SetPoolOptions(netguard.Options{
			MaxInFlight:        2,
			ForegroundInterval: -1,
			BackgroundInterval: -1,
			CooldownBase:       1 * time.Second,
			CooldownMax:        8 * time.Second,
			BackgroundRetries:  2,
			Now:                clk.Now,
			Sleep:              clk.Sleep,
		})

		lines, _, err := c.Lyrics(netguard.WithBackground(context.Background()), source.Ref{Source: source.NetEase, ExternalID: "1"})
		if err != nil {
			t.Fatalf("expected lyrics retry to succeed, got %v", err)
		}
		if len(lines) != 1 || lines[0].Text != "恢复成功" || calls.Load() != 3 {
			t.Fatalf("lines=%+v calls=%d", lines, calls.Load())
		}
		sleeps := clk.Sleeps()
		if len(sleeps) != 2 || sleeps[0] != 1*time.Second || sleeps[1] != 2*time.Second {
			t.Fatalf("sleeps = %v, want [1s 2s]", sleeps)
		}
	})

	t.Run("protocol HTTP 412 and 429 retry with backoff", func(t *testing.T) {
		clk := newGuardFakeClock()
		var calls atomic.Int32
		old := http.DefaultTransport
		t.Cleanup(func() { http.DefaultTransport = old })
		http.DefaultTransport = browseTransport(func(r *http.Request) (*http.Response, error) {
			switch calls.Add(1) {
			case 1:
				return &http.Response{
					StatusCode: http.StatusPreconditionFailed,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"code":412}`)),
					Request:    r,
				}, nil
			case 2:
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"code":429}`)),
					Request:    r,
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"code":200,"songs":[{"id":1,"name":"限流恢复","ar":[{"id":2,"name":"歌手"}]}]}`)),
					Request:    r,
				}, nil
			}
		})

		c := New()
		c.SetPoolOptions(netguard.Options{
			MaxInFlight:        2,
			ForegroundInterval: -1,
			BackgroundInterval: -1,
			CooldownBase:       1 * time.Second,
			CooldownMax:        8 * time.Second,
			BackgroundRetries:  2,
			Now:                clk.Now,
			Sleep:              clk.Sleep,
		})

		tr, err := c.Track(netguard.WithBackground(context.Background()), source.Ref{Source: source.NetEase, ExternalID: "1"})
		if err != nil {
			t.Fatalf("expected protocol retry on 412/429 to succeed, got %v", err)
		}
		if tr.Title != "限流恢复" || calls.Load() != 3 {
			t.Fatalf("track=%+v calls=%d", tr, calls.Load())
		}
	})

	t.Run("background circuit breaker trips and recovers on foreground success", func(t *testing.T) {
		clk := newGuardFakeClock()
		var ok atomic.Bool
		mockBrowseHTTP(t, func(r *http.Request) string {
			if !ok.Load() {
				return `{"code":-460,"message":"Cheating"}`
			}
			return `{"code":200,"songs":[{"id":1,"name":"恢复曲","ar":[{"id":2,"name":"歌手"}]}]}`
		})

		c := New()
		c.SetPoolOptions(netguard.Options{
			MaxInFlight:        2,
			ForegroundInterval: -1,
			BackgroundInterval: -1,
			CooldownBase:       1 * time.Second,
			CooldownMax:        4 * time.Second,
			ForegroundRetries:  -1,
			BackgroundRetries:  -1,
			CircuitThreshold:   3,
			CircuitCooldown:    5 * time.Minute,
			Now:                clk.Now,
			Sleep:              clk.Sleep,
		})

		ref := source.Ref{Source: source.NetEase, ExternalID: "1"}
		for i := 0; i < 3; i++ {
			_, _ = c.Track(context.Background(), ref)
		}
		if _, err := c.Track(netguard.WithBackground(context.Background()), ref); !netguard.IsBackgroundCircuitOpen(err) {
			t.Fatalf("expected ErrBackgroundCircuitOpen, got %v", err)
		}

		ok.Store(true)
		if _, err := c.Track(context.Background(), ref); err != nil {
			t.Fatalf("foreground recovery failed: %v", err)
		}
		if _, err := c.Track(netguard.WithBackground(context.Background()), ref); err != nil {
			t.Fatalf("background after recovery failed: %v", err)
		}
	})
}
